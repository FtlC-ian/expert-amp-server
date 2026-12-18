package runtime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FtlC-ian/expert-amp-server/internal/serial"
	"github.com/FtlC-ian/expert-amp-server/internal/transport"
)

type exclusiveOpener struct {
	mu       sync.Mutex
	active   bool
	opens    int
	busy     int
	failures int
	ports    []*handoffPort
}

func (o *exclusiveOpener) Open(string, int) (serial.Port, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.active {
		o.busy++
		return nil, errors.New("Serial port busy")
	}
	if o.opens == 2 && o.failures < 2 {
		o.failures++
		if o.failures == 1 {
			return nil, errors.New("Serial port busy")
		}
		return nil, errors.New("Access denied")
	}
	if o.opens >= len(o.ports) {
		return nil, errors.New("no test port")
	}
	p := o.ports[o.opens]
	p.owner = o
	o.opens++
	o.active = true
	return p, nil
}

type handoffPort struct {
	*mockSerialPort
	owner         *exclusiveOpener
	closed        chan struct{}
	readerRelease chan struct{}
	readStarted   chan struct{}
	readOnce      sync.Once
	closeOnce     sync.Once
}

func (p *handoffPort) Read(buf []byte) (int, error) {
	if p.readStarted != nil {
		p.readOnce.Do(func() { close(p.readStarted) })
	}
	if p.readerRelease != nil {
		<-p.readerRelease
		return p.mockSerialPort.Read(buf)
	}
	return p.mockSerialPort.Read(buf)
}

func (p *handoffPort) Close() error {
	p.closeOnce.Do(func() {
		_ = p.mockSerialPort.Close()
		p.owner.mu.Lock()
		p.owner.active = false
		p.owner.mu.Unlock()
		if p.closed != nil {
			close(p.closed)
		}
	})
	return nil
}

func TestExclusiveWakeWaitsForReaderAndRetriesIngestOpen(t *testing.T) {
	release := make(chan struct{})
	live := &handoffPort{
		mockSerialPort: &mockSerialPort{chunks: [][]byte{mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")}, readErr: errors.New("Port has been closed")},
		closed:         make(chan struct{}), readerRelease: release, readStarted: make(chan struct{}),
	}
	wake := &handoffPort{mockSerialPort: &mockSerialPort{}}
	reopened := &handoffPort{mockSerialPort: &mockSerialPort{chunks: [][]byte{displayStreamChunk(t)}}}
	opener := &exclusiveOpener{ports: []*handoffPort{live, wake, reopened}}
	src := NewSerialSource(SerialSourceConfig{
		Port: "COM3", ReadTimeout: 10 * time.Millisecond, ReadSize: 512,
		MinFrameLen: 64, MaxBuffer: 8192, IOTimeout: 2 * time.Second,
		ReconnectBackoff: 20 * time.Millisecond,
	}, opener, Update{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src.Start(ctx)
	defer func() {
		if err := src.Stop(); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-live.readStarted:
	case <-time.After(time.Second):
		t.Fatal("reader did not start")
	}
	done := make(chan error, 1)
	go func() { _, err := src.SendWake(ctx); done <- err }()
	select {
	case <-live.closed:
	case <-time.After(time.Second):
		t.Fatal("wake did not close live handle")
	}
	opener.mu.Lock()
	opens := opener.opens
	opener.mu.Unlock()
	if opens != 1 {
		t.Fatalf("wake opened before reader joined: %d", opens)
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("wake deadlocked waiting for reader")
	}
	waitForCondition(t, time.Second, func() bool { return src.Diagnostics().Connected })
	opener.mu.Lock()
	defer opener.mu.Unlock()
	if opener.opens != 3 || opener.busy != 0 || opener.failures != 2 {
		t.Fatalf("opens=%d overlapping opens=%d transient failures=%d", opener.opens, opener.busy, opener.failures)
	}
}

type wakeGateOpener struct {
	base        *exclusiveOpener
	calls       atomic.Int64
	wakeStarted chan struct{}
	release     chan struct{}
}

func (o *wakeGateOpener) Open(name string, baud int) (serial.Port, error) {
	if o.calls.Add(1) == 2 {
		close(o.wakeStarted)
		<-o.release
	}
	return o.base.Open(name, baud)
}

func TestGatedLiveWakeExcludesRacingIngestReopen(t *testing.T) {
	live := &handoffPort{mockSerialPort: &mockSerialPort{blockRead: true}, readStarted: make(chan struct{})}
	base := &exclusiveOpener{ports: []*handoffPort{live, {mockSerialPort: &mockSerialPort{}}, {mockSerialPort: &mockSerialPort{chunks: [][]byte{displayStreamChunk(t)}}}}}
	opener := &wakeGateOpener{base: base, wakeStarted: make(chan struct{}), release: make(chan struct{})}
	src := NewSerialSource(SerialSourceConfig{Port: "COM3", ReadSize: 512, ReadTimeout: time.Millisecond, ReconnectBackoff: time.Millisecond}, opener, Update{})
	src.Start(context.Background())
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(opener.release) }) }
	defer func() {
		release()
		if err := src.Stop(); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-live.readStarted:
	case <-time.After(time.Second):
		t.Fatal("reader did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	wake := transport.NewActuationCoordinator(src).GateWake(src)
	done := make(chan error, 1)
	go func() { _, err := wake.SendWake(ctx); done <- err }()
	select {
	case <-opener.wakeStarted:
	case <-ctx.Done():
		t.Fatal("wake did not reach open after retiring ingest")
	}
	for phase := 0; phase < 2; phase++ {
		for i := 0; i < 20; i++ {
			src.signalReconnect()
			time.Sleep(5 * time.Millisecond)
		}
		if calls := opener.calls.Load(); calls != 2 {
			t.Fatalf("ingest reopened during wake phase %d: %d opens", phase, calls)
		}
		release()
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("wake did not complete")
	}
	waitForCondition(t, time.Second, func() bool { return src.Diagnostics().Connected })
	base.mu.Lock()
	defer base.mu.Unlock()
	if base.busy != 0 {
		t.Fatalf("ingest competed with wake: %d busy opens", base.busy)
	}
}

func TestWakeJoinsTimedOutWriteBeforeOpening(t *testing.T) {
	release := make(chan struct{})
	live := &handoffPort{mockSerialPort: &mockSerialPort{blockRead: true, blockWrite: release}, readStarted: make(chan struct{})}
	opener := &exclusiveOpener{ports: []*handoffPort{live, {mockSerialPort: &mockSerialPort{}}}}
	src := NewSerialSource(SerialSourceConfig{Port: "COM3", ReadSize: 512, ReadTimeout: time.Millisecond, IOTimeout: 30 * time.Millisecond}, opener, Update{})
	src.Start(context.Background())
	defer func() {
		if err := src.Stop(); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-live.readStarted:
	case <-time.After(time.Second):
		t.Fatal("reader did not start")
	}
	if err := src.writeFrame(context.Background(), []byte{1}); err == nil {
		t.Fatal("blocked write did not time out")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := src.SendWake(ctx); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("wake returned before write joined: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	opener.mu.Lock()
	opens := opener.opens
	opener.mu.Unlock()
	close(release)
	if opens != 1 {
		t.Fatalf("opened wake with outstanding write: %d", opens)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("wake failed to finish after write joined")
	}
}

func TestWakeTimeoutDoesNotOpenCompetingHandle(t *testing.T) {
	release := make(chan struct{})
	live := &handoffPort{mockSerialPort: &mockSerialPort{readErr: errors.New("closed")}, readerRelease: release, readStarted: make(chan struct{})}
	opener := &exclusiveOpener{ports: []*handoffPort{live, {mockSerialPort: &mockSerialPort{}}}}
	src := NewSerialSource(SerialSourceConfig{Port: "COM3", ReadSize: 512, ReadTimeout: time.Millisecond}, opener, Update{})
	src.Start(context.Background())
	defer func() {
		close(release)
		if err := src.Stop(); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-live.readStarted:
	case <-time.After(time.Second):
		t.Fatal("reader did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := src.SendWake(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wake error = %v", err)
	}
	opener.mu.Lock()
	defer opener.mu.Unlock()
	if opener.opens != 1 {
		t.Fatalf("wake opened despite stalled reader: %d", opener.opens)
	}
}

func TestSerialStopClosesHandleAndJoinsWorkers(t *testing.T) {
	live := &handoffPort{mockSerialPort: &mockSerialPort{blockRead: true}}
	opener := &exclusiveOpener{ports: []*handoffPort{live}}
	src := NewSerialSource(SerialSourceConfig{Port: "COM3", ReadSize: 512, ReadTimeout: 10 * time.Millisecond}, opener, Update{})
	src.Start(context.Background())
	waitForCondition(t, time.Second, func() bool { return src.currentPort() != nil })
	if err := src.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-src.workersDone:
	default:
		t.Fatal("Stop returned before workers exited")
	}
	opener.mu.Lock()
	defer opener.mu.Unlock()
	if opener.active {
		t.Fatal("Stop left exclusive handle open")
	}
}

func TestStopBoundsPassthroughAndWriteLockWaits(t *testing.T) {
	for _, name := range []string{"lease", "write"} {
		t.Run(name, func(t *testing.T) {
			src := &SerialSource{cfg: SerialSourceConfig{IOTimeout: 30 * time.Millisecond}}
			mu := &src.lifecycleMu
			if name == "write" {
				mu = &src.writeMu
			}
			mu.Lock()
			defer mu.Unlock()
			done := make(chan error, 1)
			go func() { done <- src.Stop() }()
			select {
			case err := <-done:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("Stop: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("Stop blocked past ownership deadline")
			}
		})
	}
}
