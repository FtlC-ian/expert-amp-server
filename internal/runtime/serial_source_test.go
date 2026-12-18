package runtime

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FtlC-ian/expert-amp-server/internal/api"
	"github.com/FtlC-ian/expert-amp-server/internal/display"
	"github.com/FtlC-ian/expert-amp-server/internal/fanpolicy"
	"github.com/FtlC-ian/expert-amp-server/internal/menudebug"
	"github.com/FtlC-ian/expert-amp-server/internal/monitoring"
	"github.com/FtlC-ian/expert-amp-server/internal/protocol"
	"github.com/FtlC-ian/expert-amp-server/internal/serial"
	"github.com/FtlC-ian/expert-amp-server/internal/transport"
)

// mockSerialPort implements serial.Port for testing.
type mockSerialPort struct {
	mu            sync.Mutex
	chunks        [][]byte
	chunkIdx      int
	closed        bool
	written       [][]byte
	blockWrite    chan struct{}
	setReadTimout []time.Duration
	writeStarted  chan struct{}
	readErr       error
	blockRead     bool
	closedCh      chan struct{}
	closeOnce     sync.Once
	dtr           []bool
	rts           []bool
}

func (m *mockSerialPort) Read(buf []byte) (int, error) {
	if m.blockRead {
		m.mu.Lock()
		if m.closedCh == nil {
			m.closedCh = make(chan struct{})
		}
		closedCh := m.closedCh
		m.mu.Unlock()
		<-closedCh
		return 0, errors.New("Port has been closed")
	}
	m.mu.Lock()
	if m.chunkIdx >= len(m.chunks) {
		if m.readErr != nil {
			err := m.readErr
			m.readErr = nil
			m.mu.Unlock()
			return 0, err
		}
		m.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
		return 0, nil
	}
	chunk := m.chunks[m.chunkIdx]
	m.chunkIdx++
	m.mu.Unlock()
	n := copy(buf, chunk)
	return n, nil
}

func (m *mockSerialPort) Write(buf []byte) (int, error) {
	if m.writeStarted != nil {
		select {
		case m.writeStarted <- struct{}{}:
		default:
		}
	}
	if m.blockWrite != nil {
		<-m.blockWrite
	}
	m.mu.Lock()
	m.written = append(m.written, append([]byte(nil), buf...))
	m.mu.Unlock()
	return len(buf), nil
}
func (m *mockSerialPort) writtenSnapshot() [][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([][]byte, len(m.written))
	for i := range m.written {
		out[i] = append([]byte(nil), m.written[i]...)
	}
	return out
}
func (m *mockSerialPort) Close() error {
	m.mu.Lock()
	m.closed = true
	if m.closedCh == nil {
		m.closedCh = make(chan struct{})
	}
	closedCh := m.closedCh
	m.mu.Unlock()
	m.closeOnce.Do(func() { close(closedCh) })
	return nil
}
func (m *mockSerialPort) SetReadTimeout(d time.Duration) error {
	m.setReadTimout = append(m.setReadTimout, d)
	return nil
}
func (m *mockSerialPort) SetDTR(value bool) error {
	m.mu.Lock()
	m.dtr = append(m.dtr, value)
	m.mu.Unlock()
	return nil
}
func (m *mockSerialPort) SetRTS(value bool) error {
	m.mu.Lock()
	m.rts = append(m.rts, value)
	m.mu.Unlock()
	return nil
}

func (m *mockSerialPort) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

type mockSerialOpener struct {
	port *mockSerialPort
}

func (m *mockSerialOpener) Open(string, int) (serial.Port, error) {
	return m.port, nil
}

type sequenceSerialOpener struct {
	mu     sync.Mutex
	ports  []serial.Port
	opens  int
	opened chan int
}

type deadlockGateOpener struct {
	port    serial.Port
	entered chan struct{}
	release chan struct{}

	mu    sync.Mutex
	opens int
}

func (g *deadlockGateOpener) Open(string, int) (serial.Port, error) {
	g.mu.Lock()
	g.opens++
	openNumber := g.opens
	g.mu.Unlock()
	if openNumber == 1 {
		close(g.entered)
		<-g.release
		return g.port, nil
	}
	return nil, errors.New("no further test serial ports")
}

type signalingWakeTransport struct {
	transport transport.WakeTransport
	entered   chan struct{}
	once      sync.Once
}

func (t *signalingWakeTransport) SendWake(ctx context.Context) (api.ActionResult, error) {
	t.once.Do(func() { close(t.entered) })
	return t.transport.SendWake(ctx)
}

type signalingLease struct {
	transport.LeaseButtonTransport
	acquireEntered chan struct{}
	once           sync.Once
}

func (l *signalingLease) Acquire() transport.ActuationLease {
	l.once.Do(func() { close(l.acquireEntered) })
	return l.LeaseButtonTransport.Acquire()
}

func (m *sequenceSerialOpener) Open(string, int) (serial.Port, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opens >= len(m.ports) {
		return nil, errors.New("no test serial port available")
	}
	port := m.ports[m.opens]
	m.opens++
	if m.opened != nil {
		select {
		case m.opened <- m.opens:
		default:
		}
	}
	return port, nil
}

func (m *sequenceSerialOpener) openCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.opens
}

func deadlockRegressionConfig() SerialSourceConfig {
	return SerialSourceConfig{
		Port:             "/dev/ttyDEADLOCK",
		BaudRate:         115200,
		ReadTimeout:      10 * time.Millisecond,
		ReadSize:         64,
		MinFrameLen:      64,
		MaxBuffer:        4096,
		IOTimeout:        500 * time.Millisecond,
		ReconnectBackoff: time.Second,
	}
}

func deadlockMenuPrerequisites() menudebug.Prerequisites {
	return menudebug.Prerequisites{
		DebugEnabled:         true,
		RecentProtocolStatus: true,
		ProtocolStandby:      true,
		ProtocolRX:           true,
		ChecksumValidDisplay: true,
		DisplayStandby:       true,
		DisplayRX:            true,
		HomeDisplay:          true,
		DisplayGeneration:    1,
		StatusGeneration:     1,
	}
}

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("DecodeString(%q): %v", s, err)
	}
	return b
}

func statusFrameWithState(t *testing.T, frame []byte, operatingCode, txrxCode byte) []byte {
	t.Helper()
	if len(frame) != 76 || frame[9] != 'S' || frame[11] != 'R' {
		t.Fatalf("unexpected status fixture shape")
	}
	out := append([]byte(nil), frame...)
	out[9] = operatingCode
	out[11] = txrxCode
	sum := 0
	for _, value := range out[4:71] {
		sum += int(value)
	}
	out[71] = byte(sum % 256)
	out[72] = byte(sum / 256)
	return out
}

func statusFrameWithPAIdentifier(t *testing.T, frame []byte, identifier string) []byte {
	t.Helper()
	if len(frame) != 76 || len(identifier) != 3 || frame[4] != ',' || frame[8] != ',' {
		t.Fatalf("unexpected status fixture shape or identifier %q", identifier)
	}
	out := append([]byte(nil), frame...)
	copy(out[5:8], identifier)
	sum := 0
	for _, value := range out[4:71] {
		sum += int(value)
	}
	out[71] = byte(sum % 256)
	out[72] = byte(sum / 256)
	return out
}

func displayStreamChunk(t *testing.T) []byte {
	t.Helper()
	rawFrame, err := os.ReadFile("../../fixtures/real_home_status_frame.bin")
	if err != nil {
		t.Fatalf("read display fixture: %v", err)
	}
	chunk := append([]byte{}, protocol.RadioDisplayPrefix...)
	chunk = append(chunk, rawFrame[len(protocol.RadioDisplayPrefix):]...)
	chunk = append(chunk, protocol.RadioDisplayPrefix...)
	return chunk
}

func waitForCondition(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition was not met before timeout")
}

func TestSerialSourcePollReturnsInitialUpdate(t *testing.T) {
	cfg := SerialSourceConfig{Port: "/dev/ttyTEST0", BaudRate: 115200, ReadTimeout: 10 * time.Millisecond, ReadSize: 512, MinFrameLen: 64, MaxBuffer: 8192}

	src := NewSerialSource(cfg, &mockSerialOpener{port: &mockSerialPort{}}, Update{
		State:     display.DemoState(),
		Telemetry: api.Telemetry{Band: "20m", Source: "fixture:home", TX: boolPtr(false)},
		Frame:     api.FrameInfo{Source: "fixture:home", Length: 371},
		FrameKind: "home",
		Source:    "fixture:home",
	})

	update, err := src.Poll(context.Background())
	if err != nil {
		t.Fatalf("Poll error: %v", err)
	}
	if update.Source != "fixture:home" {
		t.Fatalf("source = %q, want fixture:home", update.Source)
	}
}

func TestSerialSourceDiagnosticsInitialState(t *testing.T) {
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyUSB1"}, &mockSerialOpener{port: &mockSerialPort{}}, Update{
		Source: "fixture:home",
	})
	diag := src.Diagnostics()
	if diag.SerialPort != "/dev/ttyUSB1" {
		t.Fatalf("SerialPort = %q, want /dev/ttyUSB1", diag.SerialPort)
	}
	if diag.FramesSeen != 0 {
		t.Fatalf("FramesSeen = %d, want 0", diag.FramesSeen)
	}
	if diag.Connected {
		t.Fatal("should not be connected before start")
	}
}

func TestSerialSourceLiveIngestUpdatesPoll(t *testing.T) {
	// Build a complete frame from the real fixture file.
	rawFrame, err := protocol.ReadFixtureBytes("fixtures/real_home_status_frame.bin")
	if err != nil {
		t.Skipf("fixture not available: %v", err)
	}

	// Construct a serial stream chunk: prefix + padding + frame body + closing prefix.
	// This simulates what the stream decoder would see from the serial port.
	portChunk := append([]byte{}, protocol.RadioDisplayPrefix...)
	// The fixture already starts with the prefix, so the stream decoder
	// will see: prefix(from fixture start)...body...prefix(from closing boundary).
	// We add a closing boundary to complete the frame extraction.
	portChunk = append(portChunk, rawFrame[len(protocol.RadioDisplayPrefix):]...)
	portChunk = append(portChunk, protocol.RadioDisplayPrefix...)

	mockPort := &mockSerialPort{
		chunks: [][]byte{portChunk},
	}

	cfg := SerialSourceConfig{
		Port:        "/dev/ttyTEST0",
		BaudRate:    115200,
		ReadTimeout: 10 * time.Millisecond,
		ReadSize:    512,
		MinFrameLen: 64,
		MaxBuffer:   8192,
	}

	src := NewSerialSource(cfg, &mockSerialOpener{port: mockPort}, Update{
		State:     display.DemoState(),
		Telemetry: api.Telemetry{Source: "fixture:home", TX: boolPtr(false)},
		Frame:     api.FrameInfo{Source: "fixture:home"},
		FrameKind: "home",
		Source:    "fixture:home",
	})

	ctx, cancel := context.WithCancel(context.Background())
	src.Start(ctx)

	// Wait for the read loop to process the chunk.
	time.Sleep(200 * time.Millisecond)
	cancel()

	update, err := src.Poll(context.Background())
	if err != nil {
		t.Fatalf("Poll error: %v", err)
	}
	if update.Source != "serial" {
		t.Fatalf("source after ingest = %q, want serial", update.Source)
	}
	if update.FrameKind != "serial" {
		t.Fatalf("frameKind = %q, want serial", update.FrameKind)
	}

	diag := src.Diagnostics()
	if diag.FramesSeen < 1 {
		t.Fatalf("FramesSeen = %d, want >= 1", diag.FramesSeen)
	}
	if diag.LastFrameLength <= 0 {
		t.Fatalf("LastFrameLength = %d, want > 0", diag.LastFrameLength)
	}

	// Verify the decoded state matches what we'd get from the fixture directly.
	fixtureState, _, err := protocol.LoadFixtureState("fixtures/real_home_status_frame.bin")
	if err != nil {
		t.Skipf("fixture not available: %v", err)
	}
	if update.State != fixtureState {
		t.Fatal("live-decoded state does not match fixture state")
	}
}

func TestSerialSourceStopsOnCancel(t *testing.T) {
	mockPort := &mockSerialPort{chunks: [][]byte{}}
	cfg := SerialSourceConfig{Port: "/dev/ttyTEST0", ReadTimeout: 10 * time.Millisecond, ReadSize: 512, MinFrameLen: 64, MaxBuffer: 8192}

	src := NewSerialSource(cfg, &mockSerialOpener{port: mockPort}, Update{Source: "fixture:home"})

	ctx, cancel := context.WithCancel(context.Background())
	src.Start(ctx)

	time.Sleep(50 * time.Millisecond)
	cancel()
	time.Sleep(50 * time.Millisecond)

	diag := src.Diagnostics()
	if diag.Connected {
		t.Fatal("should not be connected after cancel")
	}
}

func TestSerialSourceDoesNotMarkConnectedForUndecodedBytes(t *testing.T) {
	mockPort := &mockSerialPort{chunks: [][]byte{{0x01, 0x02, 0x03}}}
	src := NewSerialSource(SerialSourceConfig{
		Port:             "/dev/ttyTEST0",
		ReadTimeout:      10 * time.Millisecond,
		ReadSize:         512,
		MinFrameLen:      64,
		MaxBuffer:        8192,
		ReconnectBackoff: time.Millisecond,
	}, &mockSerialOpener{port: mockPort}, Update{})

	ctx, cancel := context.WithCancel(context.Background())
	src.Start(ctx)
	defer cancel()
	time.Sleep(50 * time.Millisecond)

	if diag := src.Diagnostics(); diag.Connected {
		t.Fatalf("undecoded bytes incorrectly marked serial healthy: %+v", diag)
	}
}

func TestSerialSourceReconnectsWithFreshDecodersAndClearsTransportError(t *testing.T) {
	validChunk := displayStreamChunk(t)
	first := &mockSerialPort{
		chunks:  [][]byte{append([]byte(nil), validChunk[:100]...)},
		readErr: errors.New("Port has been closed"),
	}
	second := &mockSerialPort{chunks: [][]byte{validChunk}}
	opener := &sequenceSerialOpener{ports: []serial.Port{first, second}}
	src := NewSerialSource(SerialSourceConfig{
		Port:             "/dev/ttyTEST0",
		ReadTimeout:      10 * time.Millisecond,
		ReadSize:         512,
		MinFrameLen:      64,
		MaxBuffer:        8192,
		ReconnectBackoff: time.Millisecond,
	}, opener, Update{})

	ctx, cancel := context.WithCancel(context.Background())
	src.Start(ctx)
	defer cancel()
	waitForCondition(t, time.Second, func() bool {
		diag := src.Diagnostics()
		return diag.Connected && diag.FramesSeen >= 1 && diag.Reconnects == 1
	})

	diag := src.Diagnostics()
	if diag.LastError != "" || diag.LastErrorAt != "" {
		t.Fatalf("recovered connection retained active error: %+v", diag)
	}
	if diag.LastRecoveredAt == "" {
		t.Fatalf("recovery timestamp missing: %+v", diag)
	}
	if diag.DecodeErrors != 0 {
		t.Fatalf("decoder state leaked across serial sessions: %+v", diag)
	}
}

func TestSerialSourceWakeQuiescesLiveSessionAndReconnects(t *testing.T) {
	live := &mockSerialPort{blockRead: true}
	wakePort := &mockSerialPort{}
	reconnected := &mockSerialPort{chunks: [][]byte{displayStreamChunk(t)}}
	opener := &sequenceSerialOpener{
		ports:  []serial.Port{live, wakePort, reconnected},
		opened: make(chan int, 3),
	}
	cfg := DefaultSerialSourceConfig("/dev/ttyTEST0")
	if cfg.AssertDTR || cfg.AssertRTS {
		t.Fatal("serial source control lines must default off")
	}
	cfg.ReadTimeout = 10 * time.Millisecond
	cfg.IOTimeout = 2 * time.Second
	cfg.ReconnectBackoff = 100 * time.Millisecond
	src := NewSerialSource(cfg, opener, Update{})

	ctx, cancel := context.WithCancel(context.Background())
	src.Start(ctx)
	defer cancel()
	waitForCondition(t, time.Second, func() bool { return opener.openCount() == 1 })

	wakeCtx, wakeCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer wakeCancel()
	result, err := src.SendWake(wakeCtx)
	if err != nil {
		t.Fatalf("SendWake error: %v", err)
	}
	if !result.Sent || result.Transport != "serial-live-wake" {
		t.Fatalf("unexpected wake result: %+v", result)
	}
	if !live.isClosed() {
		t.Fatal("wake did not retire the live reader before opening wake transport")
	}

	waitForCondition(t, time.Second, func() bool {
		diag := src.Diagnostics()
		return opener.openCount() >= 3 && diag.Connected && diag.Reconnects == 1
	})
	wakePort.mu.Lock()
	dtr := append([]bool(nil), wakePort.dtr...)
	rts := append([]bool(nil), wakePort.rts...)
	wakePort.mu.Unlock()
	if len(dtr) != 3 || !dtr[0] || dtr[1] || !dtr[2] {
		t.Fatalf("unexpected wake DTR sequence: %v", dtr)
	}
	if len(rts) != 2 || !rts[0] || rts[1] {
		t.Fatalf("unexpected wake RTS sequence: %v", rts)
	}
	if !wakePort.isClosed() {
		t.Fatal("wake handle was not closed before ingest resumed")
	}
	for _, port := range []*mockSerialPort{live, reconnected} {
		port.mu.Lock()
		dtr := append([]bool(nil), port.dtr...)
		rts := append([]bool(nil), port.rts...)
		port.mu.Unlock()
		if len(dtr) != 0 || len(rts) != 0 {
			t.Fatalf("idle-low ingest asserted control lines: DTR=%v RTS=%v", dtr, rts)
		}
	}
	if err := src.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestSerialSourceWakeDoesNotDeadlockWithMenuDebugLeaseAcquire(t *testing.T) {
	live := &mockSerialPort{blockRead: true}
	opener := &deadlockGateOpener{port: live, entered: make(chan struct{}), release: make(chan struct{})}
	src := NewSerialSource(deadlockRegressionConfig(), opener, Update{})
	coordinator := transport.NewActuationCoordinator(src)
	wakeEntered := make(chan struct{})
	wake := coordinator.GateWake(&signalingWakeTransport{transport: src, entered: wakeEntered})
	acquireEntered := make(chan struct{})
	menuLease := &signalingLease{LeaseButtonTransport: coordinator.Owner(transport.ActuationOwnerMenuDebug, false), acquireEntered: acquireEntered}
	menuController := menudebug.NewController(menuLease)
	src.ConfigureMenuDebugController(menuController)

	view, token, err := menuController.Arm(menudebug.Acknowledgement, deadlockMenuPrerequisites())
	if err != nil {
		t.Fatalf("arm menu-debug session: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src.Start(ctx)
	select {
	case <-opener.entered:
	case <-time.After(time.Second):
		t.Fatal("read loop did not enter the blocked serial open")
	}

	wakeDone := make(chan error, 1)
	go func() {
		_, err := wake.SendWake(context.Background())
		wakeDone <- err
	}()
	select {
	case <-wakeEntered:
	case <-time.After(time.Second):
		t.Fatal("wake did not enter the serial transport")
	}

	beginDone := make(chan error, 1)
	go func() {
		_, err := menuController.Begin(token, view.Revision, menudebug.CapabilityFan)
		beginDone <- err
	}()
	select {
	case <-acquireEntered:
	case <-time.After(time.Second):
		t.Fatal("menu-debug begin did not attempt to acquire the actuator")
	}
	close(opener.release)

	select {
	case err := <-beginDone:
		if err == nil {
			t.Fatal("menu-debug acquired the actuator during wake")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("menu-debug begin deadlocked behind wake")
	}
	select {
	case <-wakeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("wake deadlocked with serial session activation and menu-debug begin")
	}
}

func TestSerialSourceWakeDoesNotDeadlockWithStaleMenuDebugLeaseRelease(t *testing.T) {
	live := &mockSerialPort{blockRead: true}
	opener := &deadlockGateOpener{port: live, entered: make(chan struct{}), release: make(chan struct{})}
	src := NewSerialSource(deadlockRegressionConfig(), opener, Update{})
	coordinator := transport.NewActuationCoordinator(src)
	wakeEntered := make(chan struct{})
	wake := coordinator.GateWake(&signalingWakeTransport{transport: src, entered: wakeEntered})
	menuController := menudebug.NewController(coordinator.Owner(transport.ActuationOwnerMenuDebug, false))
	src.ConfigureMenuDebugController(menuController)
	safetyController := monitoring.NewController(coordinator.Owner(transport.ActuationOwnerSafety, true))

	view, token, err := menuController.Arm(menudebug.Acknowledgement, deadlockMenuPrerequisites())
	if err != nil {
		t.Fatalf("arm menu-debug session: %v", err)
	}
	if _, err := menuController.Begin(token, view.Revision, menudebug.CapabilityFan); err != nil {
		t.Fatalf("begin menu-debug capability: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src.Start(ctx)
	select {
	case <-opener.entered:
	case <-time.After(time.Second):
		t.Fatal("read loop did not enter the blocked serial open")
	}

	temperature := 95.0
	tx := false
	safetyController.Observe(context.Background(), api.Status{
		Telemetry:     api.Telemetry{OperatingState: "operate", TX: &tx, TemperatureC: &temperature, Provenance: "status-poll"},
		RecentContact: true,
	}, monitoring.ControlSettings{
		Enabled:    true,
		Armed:      true,
		Thresholds: monitoring.Thresholds{TemperatureWarningC: 60, TemperatureTripC: 70, TemperatureResetC: 50},
	})

	wakeDone := make(chan error, 1)
	go func() {
		_, err := wake.SendWake(context.Background())
		wakeDone <- err
	}()
	select {
	case <-wakeEntered:
	case <-time.After(time.Second):
		t.Fatal("wake did not enter the serial transport after safety released its hold")
	}
	close(opener.release)

	select {
	case <-wakeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("wake deadlocked with stale menu-debug lease release")
	}
}

func TestSerialSourceAppliesToStore(t *testing.T) {
	// Verify that a SerialSource can be used as a runtime.Source with the
	// existing Poller and Store.
	rawFrame, err := protocol.ReadFixtureBytes("fixtures/real_home_status_frame.bin")
	if err != nil {
		t.Skipf("fixture not available: %v", err)
	}

	portChunk := append([]byte{}, protocol.RadioDisplayPrefix...)
	portChunk = append(portChunk, rawFrame[len(protocol.RadioDisplayPrefix):]...)
	portChunk = append(portChunk, protocol.RadioDisplayPrefix...)

	mockPort := &mockSerialPort{
		chunks: [][]byte{portChunk},
	}

	cfg := SerialSourceConfig{
		Port:        "/dev/ttyTEST0",
		ReadTimeout: 10 * time.Millisecond,
		ReadSize:    512,
		MinFrameLen: 64,
		MaxBuffer:   8192,
	}

	src := NewSerialSource(cfg, &mockSerialOpener{port: mockPort}, Update{
		State:     display.DemoState(),
		Telemetry: api.Telemetry{Source: "fixture:home", TX: boolPtr(false)},
		Frame:     api.FrameInfo{Source: "fixture:home"},
		FrameKind: "home",
		Source:    "fixture:home",
	})

	store := NewStore(Snapshot{
		State:     display.DemoState(),
		Telemetry: api.Telemetry{Source: "fixture:home", TX: boolPtr(false)},
		FrameKind: "home",
		Source:    "fixture:home",
		Sequence:  1,
	})

	ctx, cancel := context.WithCancel(context.Background())
	src.Start(ctx)
	defer cancel()

	// Wait for a frame to be decoded.
	time.Sleep(200 * time.Millisecond)

	// The poller should pick up the serial source update.
	poller := &Poller{Source: src, Store: store, Interval: 10 * time.Millisecond}
	pollerCtx, pollerCancel := context.WithCancel(context.Background())
	go func() {
		_ = poller.Run(pollerCtx)
	}()
	defer pollerCancel()

	time.Sleep(100 * time.Millisecond)

	snap := store.Current()
	if snap.Source != "serial" {
		t.Fatalf("snapshot source = %q, want serial", snap.Source)
	}
	if snap.Sequence < 2 {
		t.Fatalf("snapshot sequence = %d, want >= 2 (should have been updated from serial)", snap.Sequence)
	}
}

func TestSerialSourceSendButtonUsesHeldLivePort(t *testing.T) {
	rawFrame, err := protocol.ReadFixtureBytes("fixtures/real_home_status_frame.bin")
	if err != nil {
		t.Skipf("fixture not available: %v", err)
	}

	portChunk := append([]byte{}, protocol.RadioDisplayPrefix...)
	portChunk = append(portChunk, rawFrame[len(protocol.RadioDisplayPrefix):]...)
	portChunk = append(portChunk, protocol.RadioDisplayPrefix...)

	tests := []struct {
		name       string
		actionName string
		want       []byte
	}{
		{name: "input", actionName: "input", want: []byte{0x55, 0x55, 0x55, 0x01, 0x01, 0x01}},
		{name: "band-", actionName: "band-", want: []byte{0x55, 0x55, 0x55, 0x01, 0x02, 0x02}},
		{name: "band+", actionName: "band+", want: []byte{0x55, 0x55, 0x55, 0x01, 0x03, 0x03}},
		{name: "antenna", actionName: "antenna", want: []byte{0x55, 0x55, 0x55, 0x01, 0x04, 0x04}},
		{name: "l-", actionName: "l-", want: []byte{0x55, 0x55, 0x55, 0x01, 0x05, 0x05}},
		{name: "l+", actionName: "l+", want: []byte{0x55, 0x55, 0x55, 0x01, 0x06, 0x06}},
		{name: "c-", actionName: "c-", want: []byte{0x55, 0x55, 0x55, 0x01, 0x07, 0x07}},
		{name: "c+", actionName: "c+", want: []byte{0x55, 0x55, 0x55, 0x01, 0x08, 0x08}},
		{name: "tune", actionName: "tune", want: []byte{0x55, 0x55, 0x55, 0x01, 0x09, 0x09}},
		{name: "off", actionName: "off", want: []byte{0x55, 0x55, 0x55, 0x01, 0x0a, 0x0a}},
		{name: "power", actionName: "power", want: []byte{0x55, 0x55, 0x55, 0x01, 0x0b, 0x0b}},
		{name: "display", actionName: "display", want: []byte{0x55, 0x55, 0x55, 0x01, 0x0c, 0x0c}},
		{name: "operate", actionName: "operate", want: []byte{0x55, 0x55, 0x55, 0x01, 0x0d, 0x0d}},
		{name: "cat", actionName: "cat", want: []byte{0x55, 0x55, 0x55, 0x01, 0x0e, 0x0e}},
		{name: "set", actionName: "set", want: []byte{0x55, 0x55, 0x55, 0x01, 0x11, 0x11}},
		{name: "up alias", actionName: "up", want: []byte{0x55, 0x55, 0x55, 0x01, 0x0f, 0x0f}},
		{name: "down alias", actionName: "down", want: []byte{0x55, 0x55, 0x55, 0x01, 0x10, 0x10}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mockPort := &mockSerialPort{chunks: [][]byte{portChunk}}
			src := NewSerialSource(SerialSourceConfig{
				Port:        "/dev/ttyTEST0",
				ReadTimeout: 10 * time.Millisecond,
				ReadSize:    512,
				MinFrameLen: 64,
				MaxBuffer:   8192,
			}, &mockSerialOpener{port: mockPort}, Update{Source: "fixture:home"})

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			src.Start(ctx)
			time.Sleep(100 * time.Millisecond)

			result, err := src.SendButton(context.Background(), api.ButtonAction{Name: tc.actionName})
			if err != nil {
				t.Fatalf("SendButton error: %v", err)
			}
			if !result.Sent || result.Transport != "serial-live" {
				t.Fatalf("unexpected result: %+v", result)
			}
			written := mockPort.writtenSnapshot()
			if len(written) == 0 {
				t.Fatal("expected write through held live port")
			}
			got := written[len(written)-1]
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("frame[%d] = 0x%02x, want 0x%02x", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestSerialSourceSendButtonUnavailableWithoutHeldPort(t *testing.T) {
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0"}, &mockSerialOpener{port: &mockSerialPort{}}, Update{Source: "fixture:home"})
	_, err := src.SendButton(context.Background(), api.ButtonAction{Name: "set"})
	if err == nil || err.Error() != "button transport unavailable" {
		t.Fatalf("error = %v, want button transport unavailable", err)
	}
}

func TestSerialSourceSendButtonRejectsBlockedActionWithoutAliasTrap(t *testing.T) {
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0"}, &mockSerialOpener{port: &mockSerialPort{}}, Update{Source: "fixture:home"})
	for _, name := range []string{"back", "on", "standby"} {
		_, err := src.SendButton(context.Background(), api.ButtonAction{Name: name})
		if err == nil || err.Error() != "unsupported button action: "+name {
			t.Fatalf("%s error = %v, want unsupported button action", name, err)
		}
	}
}

func TestSerialSourceParsesDocumentedStatusFrame(t *testing.T) {
	statusFrame, err := os.ReadFile("../protocol/testdata/status_response_example.bin")
	if err != nil {
		t.Fatalf("ReadFile status fixture: %v", err)
	}
	mockPort := &mockSerialPort{chunks: [][]byte{statusFrame}}
	src := NewSerialSource(SerialSourceConfig{
		Port:        "/dev/ttyTEST0",
		ReadTimeout: 10 * time.Millisecond,
		ReadSize:    512,
		MinFrameLen: 64,
		MaxBuffer:   8192,
	}, &mockSerialOpener{port: mockPort}, Update{Source: "fixture:home"})

	ctx, cancel := context.WithCancel(context.Background())
	src.Start(ctx)
	time.Sleep(100 * time.Millisecond)
	cancel()

	status := src.StatusState().CurrentProtocolNative()
	if status.Provenance != "status-poll" {
		t.Fatalf("status provenance = %q, want status-poll", status.Provenance)
	}
	if status.ModelName != "EXPERT 2K-FA" || status.BandCode != "00" || status.BandText != "160m" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if status.PowerWatts == nil || *status.PowerWatts != 0 {
		t.Fatalf("powerWatts = %v, want 0", status.PowerWatts)
	}
}

func TestSerialSourceParsesLiveCapturedStatusFrame(t *testing.T) {
	statusFrame := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	mockPort := &mockSerialPort{chunks: [][]byte{statusFrame}}
	src := NewSerialSource(SerialSourceConfig{
		Port:        "/dev/ttyTEST0",
		ReadTimeout: 10 * time.Millisecond,
		ReadSize:    512,
		MinFrameLen: 64,
		MaxBuffer:   8192,
	}, &mockSerialOpener{port: mockPort}, Update{Source: "fixture:home"})

	ctx, cancel := context.WithCancel(context.Background())
	src.Start(ctx)
	time.Sleep(100 * time.Millisecond)
	cancel()

	status := src.StatusState().CurrentProtocolNative()
	if status.Provenance != "status-poll" {
		t.Fatalf("status provenance = %q, want status-poll", status.Provenance)
	}
	if status.ModelName != "EXPERT 1.3K-FA" || status.BandCode != "05" || status.BandText != "20m" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if status.AntennaBank != "A" || status.Input != "2" || status.Antenna != "4" {
		t.Fatalf("unexpected routing fields: %+v", status)
	}
}

func TestSerialSourceFeedsMenuDebugStatusAndDisplayEvidence(t *testing.T) {
	statusFrame := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	displayFrame, err := os.ReadFile("../../fixtures/real_home_status_frame.bin")
	if err != nil {
		t.Fatal(err)
	}
	controller := menudebug.NewController(nil)
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0"}, &mockSerialOpener{port: &mockSerialPort{}}, Update{})
	src.ConfigureMenuDebugController(controller)
	src.applyStatusFrame(statusFrame)
	src.applyFrame(displayFrame)
	runtime := controller.Runtime()
	if runtime.StatusGeneration != 1 || runtime.DisplayGeneration != 1 {
		t.Fatalf("runtime generations=%d/%d", runtime.StatusGeneration, runtime.DisplayGeneration)
	}
	if runtime.Status.ModelName != "EXPERT 1.3K-FA" || runtime.Screen.Fingerprint == "" || !runtime.ChecksumValid {
		t.Fatalf("runtime evidence=%+v", runtime)
	}
}

func TestSerialSourceBindsMenuDebugStatusAndWritesToOneSession(t *testing.T) {
	statusFrame := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	displayFrame, err := os.ReadFile("../../fixtures/real_home_status_frame.bin")
	if err != nil {
		t.Fatal(err)
	}
	firstPort := &mockSerialPort{}
	secondPort := &mockSerialPort{}
	controller := menudebug.NewController(nil)
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0", ReadTimeout: 25 * time.Millisecond}, &mockSerialOpener{port: firstPort}, Update{})
	src.ConfigureMenuDebugController(controller)
	firstGeneration, _ := src.beginSession(firstPort)
	src.applyStatusFrameFromSession(statusFrame, firstGeneration)
	src.applyFrameFromSession(displayFrame, firstGeneration)

	if evidence := src.SerialSessionEvidence(); !evidence.Active || evidence.Generation != firstGeneration || evidence.StatusGeneration != firstGeneration {
		t.Fatalf("first-session evidence = %+v", evidence)
	}
	if runtime := controller.Runtime(); runtime.SerialSessionGeneration != firstGeneration || runtime.StatusSerialSessionGeneration != firstGeneration || runtime.DisplaySerialSessionGeneration != firstGeneration {
		t.Fatalf("first controller session evidence = %+v", runtime)
	}

	secondGeneration, _ := src.beginSession(secondPort)
	if evidence := src.SerialSessionEvidence(); !evidence.Active || evidence.Generation != secondGeneration || evidence.StatusGeneration != 0 {
		t.Fatalf("replacement session retained status evidence: %+v", evidence)
	}
	if runtime := controller.Runtime(); runtime.SerialSessionGeneration != secondGeneration || runtime.StatusSerialSessionGeneration != firstGeneration || runtime.DisplaySerialSessionGeneration != 0 || !runtime.StatusObservedAt.IsZero() || !runtime.DisplayObservedAt.IsZero() || runtime.ChecksumValid {
		t.Fatalf("replacement session did not invalidate controller status: %+v", runtime)
	}
	firstAuthorization := transport.SerialSessionWriteAuthorization{SessionGeneration: firstGeneration, Model: "EXPERT 1.3K-FA"}
	if _, err := src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "set"}, firstAuthorization); err == nil || !strings.Contains(err.Error(), "serial session") {
		t.Fatalf("stale-session write error = %v", err)
	}
	if len(secondPort.writtenSnapshot()) != 0 {
		t.Fatalf("stale authorization wrote to replacement port: %v", secondPort.writtenSnapshot())
	}

	src.applyStatusFrameFromSession(statusFrame, firstGeneration)
	if evidence := src.SerialSessionEvidence(); evidence.StatusGeneration != 0 {
		t.Fatalf("retired session refreshed status evidence: %+v", evidence)
	}
	src.applyStatusFrameFromSession(statusFrame, secondGeneration)
	if runtime := controller.Runtime(); runtime.StatusSerialSessionGeneration != secondGeneration || runtime.DisplaySerialSessionGeneration != 0 || !runtime.DisplayObservedAt.IsZero() {
		t.Fatalf("status-only replacement session reused display evidence: %+v", runtime)
	}
	src.applyFrameFromSession(displayFrame, secondGeneration)
	secondAuthorization := transport.SerialSessionWriteAuthorization{SessionGeneration: secondGeneration, Model: "EXPERT 1.3K-FA"}
	if _, err := src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "set"}, secondAuthorization); err != nil {
		t.Fatalf("current-session write: %v", err)
	}
	if len(secondPort.writtenSnapshot()) != 1 {
		t.Fatalf("current-session writes = %v", secondPort.writtenSnapshot())
	}
}

func TestSerialSourceSerializesStatusIdentityChangesWithAuthorizedWrite(t *testing.T) {
	status13K := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	status2K, err := os.ReadFile("../protocol/testdata/status_response_example.bin")
	if err != nil {
		t.Fatal(err)
	}
	blocked := make(chan struct{})
	started := make(chan struct{}, 1)
	port := &mockSerialPort{blockWrite: blocked, writeStarted: started}
	controller := menudebug.NewController(nil)
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0", ReadTimeout: 25 * time.Millisecond}, &mockSerialOpener{port: port}, Update{})
	src.ConfigureMenuDebugController(controller)
	sessionGeneration, _ := src.beginSession(port)
	src.applyStatusFrameFromSession(status13K, sessionGeneration)
	runtimeSnapshot := controller.Runtime()
	authorization := transport.SerialSessionWriteAuthorization{
		SessionGeneration: sessionGeneration,
		Model:             runtimeSnapshot.Status.ModelName,
	}

	writeDone := make(chan error, 1)
	go func() {
		_, sendErr := src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "set"}, authorization)
		writeDone <- sendErr
	}()
	select {
	case <-started:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("authorized write did not reach the held serial port")
	}

	statusDone := make(chan struct{})
	go func() {
		src.applyStatusFrameFromSession(status2K, sessionGeneration)
		close(statusDone)
	}()
	select {
	case <-statusDone:
		t.Fatal("new status identity crossed the in-progress serial write")
	case <-time.After(20 * time.Millisecond):
	}
	close(blocked)
	if err = <-writeDone; err != nil {
		t.Fatalf("authorized write failed: %v", err)
	}
	select {
	case <-statusDone:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("status identity did not publish after the write completed")
	}
	if got := controller.Runtime().Status.ModelName; got != "EXPERT 2K-FA" {
		t.Fatalf("replacement status model = %q", got)
	}
	if _, err = src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "set"}, authorization); err == nil || !strings.Contains(err.Error(), "amplifier model") {
		t.Fatalf("stale model/status authorization error = %v", err)
	}
	if writes := port.writtenSnapshot(); len(writes) != 1 {
		t.Fatalf("stale authorization wrote after model change: %v", writes)
	}
}

func TestSerialSourceAllowsNewerSameModelStatusForAuthorizedWrite(t *testing.T) {
	status13K := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	port := &mockSerialPort{}
	controller := menudebug.NewController(nil)
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0", ReadTimeout: 25 * time.Millisecond}, &mockSerialOpener{port: port}, Update{})
	src.ConfigureMenuDebugController(controller)
	sessionGeneration, _ := src.beginSession(port)
	src.applyStatusFrameFromSession(status13K, sessionGeneration)
	authorization := transport.SerialSessionWriteAuthorization{SessionGeneration: sessionGeneration, Model: "EXPERT 1.3K-FA"}
	firstStatusGeneration := controller.Runtime().StatusGeneration

	src.applyStatusFrameFromSession(status13K, sessionGeneration)
	if got := controller.Runtime().StatusGeneration; got <= firstStatusGeneration {
		t.Fatalf("newer same-model status generation = %d, want > %d", got, firstStatusGeneration)
	}
	if _, err := src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "set"}, authorization); err != nil {
		t.Fatalf("newer same-model status rejected authorized write: %v", err)
	}
	if writes := port.writtenSnapshot(); len(writes) != 1 {
		t.Fatalf("same-model authorization writes = %v", writes)
	}
}

func TestSerialSourceAuthorizationSupportsExplicitOperateState(t *testing.T) {
	status13K := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	operateStatus := statusFrameWithState(t, status13K, 'O', 'R')
	port := &mockSerialPort{}
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0", ReadTimeout: 25 * time.Millisecond}, &mockSerialOpener{port: port}, Update{})
	sessionGeneration, _ := src.beginSession(port)
	src.applyStatusFrameFromSession(operateStatus, sessionGeneration)
	operateAuthorization := transport.SerialSessionWriteAuthorization{
		SessionGeneration:      sessionGeneration,
		Model:                  "EXPERT 1.3K-FA",
		ExpectedOperatingState: "operate",
	}
	if _, err := src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "operate"}, operateAuthorization); err != nil {
		t.Fatalf("explicit OPERATE authorization rejected: %v", err)
	}
	standbyAuthorization := operateAuthorization
	standbyAuthorization.ExpectedOperatingState = "standby"
	if _, err := src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "set"}, standbyAuthorization); err == nil || !strings.Contains(err.Error(), "STANDBY/RX") {
		t.Fatalf("standby authorization accepted OPERATE status: %v", err)
	}
	if writes := port.writtenSnapshot(); len(writes) != 1 {
		t.Fatalf("unexpected writes: %v", writes)
	}
}

func TestSerialSourceRejectsUnknownModelUntilSameModelRecovery(t *testing.T) {
	status13K := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	unknownModel := statusFrameWithPAIdentifier(t, status13K, "ZZZ")
	port := &mockSerialPort{}
	controller := menudebug.NewController(nil)
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0", ReadTimeout: 25 * time.Millisecond}, &mockSerialOpener{port: port}, Update{})
	src.ConfigureMenuDebugController(controller)
	sessionGeneration, _ := src.beginSession(port)
	src.applyStatusFrameFromSession(status13K, sessionGeneration)
	authorization := transport.SerialSessionWriteAuthorization{SessionGeneration: sessionGeneration, Model: "EXPERT 1.3K-FA"}

	src.applyStatusFrameFromSession(unknownModel, sessionGeneration)
	if got := controller.Runtime().Status.ModelName; got != "EXPERT 1.3K-FA" {
		t.Fatalf("controller attribution after unknown model = %q", got)
	}
	if _, err := src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "set"}, authorization); err == nil || !strings.Contains(err.Error(), "amplifier model") {
		t.Fatalf("unknown-model authorization error = %v", err)
	}
	if writes := port.writtenSnapshot(); len(writes) != 0 {
		t.Fatalf("unknown-model frame allowed write: %v", writes)
	}

	src.applyStatusFrameFromSession(status13K, sessionGeneration)
	if _, err := src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "set"}, authorization); err != nil {
		t.Fatalf("same-model recovery rejected write: %v", err)
	}
	if writes := port.writtenSnapshot(); len(writes) != 1 {
		t.Fatalf("same-model recovery writes = %v", writes)
	}
}

func TestSerialSourceSerializesUnsafeStatusChangesWithAuthorizedWrite(t *testing.T) {
	status13K := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	tests := []struct {
		name        string
		statusFrame []byte
	}{
		{name: "rx to tx", statusFrame: statusFrameWithState(t, status13K, 'S', 'T')},
		{name: "standby to operate", statusFrame: statusFrameWithState(t, status13K, 'O', 'R')},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			blocked := make(chan struct{})
			started := make(chan struct{}, 1)
			port := &mockSerialPort{blockWrite: blocked, writeStarted: started}
			controller := menudebug.NewController(nil)
			src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0", ReadTimeout: 25 * time.Millisecond}, &mockSerialOpener{port: port}, Update{})
			src.ConfigureMenuDebugController(controller)
			sessionGeneration, _ := src.beginSession(port)
			src.applyStatusFrameFromSession(status13K, sessionGeneration)
			authorization := transport.SerialSessionWriteAuthorization{SessionGeneration: sessionGeneration, Model: "EXPERT 1.3K-FA"}

			writeDone := make(chan error, 1)
			go func() {
				_, sendErr := src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "set"}, authorization)
				writeDone <- sendErr
			}()
			select {
			case <-started:
			case <-time.After(200 * time.Millisecond):
				t.Fatal("authorized write did not reach the held serial port")
			}

			statusDone := make(chan struct{})
			go func() {
				src.applyStatusFrameFromSession(tc.statusFrame, sessionGeneration)
				close(statusDone)
			}()
			select {
			case <-statusDone:
				t.Fatal("unsafe status crossed the in-progress serial write")
			case <-time.After(20 * time.Millisecond):
			}
			close(blocked)
			if err := <-writeDone; err != nil {
				t.Fatalf("authorized write failed: %v", err)
			}
			select {
			case <-statusDone:
			case <-time.After(200 * time.Millisecond):
				t.Fatal("unsafe status did not publish after the write completed")
			}
			if _, err := src.SendButtonForSerialSession(context.Background(), api.ButtonAction{Name: "set"}, authorization); err == nil || !strings.Contains(err.Error(), "STANDBY/RX") {
				t.Fatalf("unsafe status authorization error = %v", err)
			}
			if writes := port.writtenSnapshot(); len(writes) != 1 {
				t.Fatalf("unsafe status allowed another write: %v", writes)
			}
		})
	}
}

func TestSerialSourceUsesSeparateDisplayAndStatusPollFrames(t *testing.T) {
	mockPort := &mockSerialPort{}
	src := NewSerialSource(SerialSourceConfig{
		Port:                      "/dev/ttyTEST0",
		ReadTimeout:               10 * time.Millisecond,
		ReadSize:                  512,
		MinFrameLen:               64,
		MaxBuffer:                 8192,
		DisplayPollEnabled:        true,
		DisplayPollInterval:       25 * time.Millisecond,
		DisplayPollFrameHex:       "555555018080",
		StatusPollCommandEnabled:  true,
		StatusPollCommandInterval: 25 * time.Millisecond,
		StatusPollCommandFrameHex: "555555019090",
	}, &mockSerialOpener{port: mockPort}, Update{Telemetry: api.Telemetry{Band: "20m"}})

	ctx, cancel := context.WithCancel(context.Background())
	src.Start(ctx)
	time.Sleep(80 * time.Millisecond)
	cancel()
	time.Sleep(20 * time.Millisecond)

	seenDisplay := false
	seenStatus := false
	for _, frame := range mockPort.writtenSnapshot() {
		hexFrame := hex.EncodeToString(frame)
		if hexFrame == "555555018080" {
			seenDisplay = true
		}
		if hexFrame == "555555019090" {
			seenStatus = true
		}
	}
	if !seenDisplay || !seenStatus {
		t.Fatalf("separate poll frames not both observed, display=%v status=%v writes=%v", seenDisplay, seenStatus, mockPort.writtenSnapshot())
	}
}

func TestSerialSourceStatusFrameDoesNotOverwriteDisplaySnapshotTelemetry(t *testing.T) {
	statusFrame := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0"}, &mockSerialOpener{port: &mockSerialPort{}}, Update{
		Telemetry: api.Telemetry{Band: "6m", OperatingState: "operate", Source: "serial", Provenance: "display-frame"},
		Source:    "serial",
	})

	src.applyStatusFrame(statusFrame)
	update, err := src.Poll(context.Background())
	if err != nil {
		t.Fatalf("Poll error: %v", err)
	}
	if update.Telemetry.Band != "6m" || update.Telemetry.Provenance != "display-frame" {
		t.Fatalf("status frame clobbered display snapshot telemetry: %+v", update.Telemetry)
	}
	status := src.StatusState().CurrentProtocolNative()
	if status.Provenance != "status-poll" {
		t.Fatalf("status provenance = %q, want status-poll", status.Provenance)
	}
}

func TestSerialSourceStatusFrameDrivesFanPolicyFromProtocolTemperature(t *testing.T) {
	statusFrame := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	displayTemp := 99.0
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0"}, &mockSerialOpener{port: &mockSerialPort{}}, Update{
		Telemetry: api.Telemetry{
			TemperatureC: &displayTemp,
			Provenance:   "display-frame",
		},
	})
	controller := fanpolicy.NewController()
	src.ConfigureFanPolicyController(controller, func() fanpolicy.Settings {
		return fanpolicy.Settings{
			Enabled:            true,
			HighTemperatureC:   30,
			NormalTemperatureC: 20,
			DisplayProfile:     fanpolicy.SupportedDisplayProfile,
		}
	})

	src.applyStatusFrame(statusFrame)

	result := controller.Current()
	if result.Observations.MaximumTemperatureC == nil || *result.Observations.MaximumTemperatureC != 25 {
		t.Fatalf("fan-policy temperature = %v, want protocol-native 25 C", result.Observations.MaximumTemperatureC)
	}
	if result.DesiredPolicy != fanpolicy.PolicyUnknown {
		t.Fatalf("desired policy = %q, want unknown inside hysteresis without prior state", result.DesiredPolicy)
	}
	if result.Observations.Provenance != "status-poll" || !result.Observations.RecentContact {
		t.Fatalf("unexpected observations: %+v", result.Observations)
	}
}

func TestSerialSourceAppliesLiveConfiguredFahrenheitUnit(t *testing.T) {
	statusFrame := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	unit := "F"
	src := NewSerialSource(SerialSourceConfig{
		Port:              "/dev/ttyTEST0",
		TemperatureUnitFn: func() string { return unit },
	}, &mockSerialOpener{port: &mockSerialPort{}}, Update{})

	src.applyStatusFrame(statusFrame)
	status := src.StatusState().CurrentProtocolNative()
	if status.TemperatureC == nil || *status.TemperatureC > -3.88 || *status.TemperatureC < -3.89 ||
		status.TemperatureDisplay != "25 F" || status.TemperatureUnit != "F" {
		t.Fatalf("unexpected Fahrenheit status: %+v", status.Telemetry)
	}
}

func TestSerialSourcePassesOnlyChecksumValidLCDTXEvidenceToFanController(t *testing.T) {
	statusFrame := mustDecodeHex(t, "aaaaaa432c31334b2c532c522c412c322c30352c34622c30722c4c2c303030302c20302e30302c20302e30302c20302e302c20302e302c2032352c3030302c3030302c4e2c4e2c3b0d2c0d0a")
	displayFrame, err := os.ReadFile("../../fixtures/real_home_status_frame.bin")
	if err != nil {
		t.Fatalf("ReadFile fixture: %v", err)
	}
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0"}, &mockSerialOpener{port: &mockSerialPort{}}, Update{})
	controller := fanpolicy.NewController()
	src.ConfigureFanPolicyController(controller, func() fanpolicy.Settings {
		return fanpolicy.Settings{
			Enabled:            true,
			HighTemperatureC:   30,
			NormalTemperatureC: 20,
			DisplayProfile:     fanpolicy.SupportedDisplayProfile,
		}
	})
	src.applyStatusFrame(statusFrame)

	src.applyFrame(withLCDTX(t, displayFrame, false))
	if result := controller.Current(); containsString(result.BlockedBy, "known-lcd-rx") || containsString(result.BlockedBy, "rx") {
		t.Fatalf("checksum-valid LCD RX was not accepted: %+v", result)
	}
	src.applyFrame(withLCDTX(t, displayFrame, true))
	if result := controller.Current(); !containsString(result.BlockedBy, "rx") {
		t.Fatalf("checksum-valid LCD TX was not propagated: %+v", result)
	}

	invalid := withLCDTX(t, displayFrame, false)
	invalid[len(invalid)-1] ^= 0xff
	src.applyFrame(invalid)
	if result := controller.Current(); !containsString(result.BlockedBy, "known-lcd-rx") {
		t.Fatalf("invalid-checksum LCD frame incorrectly proved RX: %+v", result)
	}
}

func withLCDTX(t *testing.T, frame []byte, tx bool) []byte {
	t.Helper()
	out := append([]byte(nil), frame...)
	raw := binary.LittleEndian.Uint16(out[7:9])
	if tx {
		raw &^= protocol.LCDFlagTX
	} else {
		raw |= protocol.LCDFlagTX
	}
	binary.LittleEndian.PutUint16(out[7:9], raw)
	sum := 0
	for _, value := range out[7:369] {
		sum += int(value)
	}
	binary.LittleEndian.PutUint16(out[369:371], uint16(sum))
	return out
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func TestSerialSourceWriteFrameTimeoutRestoresReadTimeout(t *testing.T) {
	blocked := make(chan struct{})
	started := make(chan struct{}, 1)
	mockPort := &mockSerialPort{blockWrite: blocked, writeStarted: started}
	src := NewSerialSource(SerialSourceConfig{Port: "/dev/ttyTEST0", ReadTimeout: 25 * time.Millisecond}, &mockSerialOpener{port: mockPort}, Update{})
	src.beginSession(mockPort)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- src.writeFrame(ctx, []byte{0x55})
	}()

	select {
	case <-started:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("write did not start")
	}

	err := <-errCh
	close(blocked)
	if err == nil || !contains(err.Error(), "serial session retired") {
		t.Fatalf("writeFrame error = %v, want timeout note", err)
	}
	if !mockPort.isClosed() {
		t.Fatal("timed-out write did not close the failed serial session")
	}
	if len(mockPort.setReadTimout) < 2 {
		t.Fatalf("SetReadTimeout calls = %v, want deadline then restore", mockPort.setReadTimout)
	}
	if got := mockPort.setReadTimout[len(mockPort.setReadTimout)-1]; got != 25*time.Millisecond {
		t.Fatalf("final read timeout = %s, want restore to 25ms", got)
	}
}

func contains(s, substr string) bool { return strings.Contains(s, substr) }

func TestSerialPollSchedulerModes(t *testing.T) {
	start := time.Unix(100, 0)
	tests := []struct {
		name  string
		mode  string
		steps []struct {
			at   time.Duration
			want string
		}
	}{
		{name: "status", mode: "status", steps: []struct {
			at   time.Duration
			want string
		}{{0, "status"}, {50 * time.Millisecond, ""}, {100 * time.Millisecond, "status"}}},
		{name: "display", mode: "display", steps: []struct {
			at   time.Duration
			want string
		}{{0, "display"}, {50 * time.Millisecond, ""}, {100 * time.Millisecond, "display"}}},
		{name: "off", mode: "off", steps: []struct {
			at   time.Duration
			want string
		}{{0, ""}, {100 * time.Millisecond, ""}}},
		{name: "both", mode: "both", steps: []struct {
			at   time.Duration
			want string
		}{{0, "status"}, {49 * time.Millisecond, ""}, {50 * time.Millisecond, "display"}, {100 * time.Millisecond, "status"}, {150 * time.Millisecond, "display"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newSerialPollScheduler(start, tc.mode, 100*time.Millisecond, true, true)
			for _, step := range tc.steps {
				if got := s.nextDue(start.Add(step.at), tc.mode); got != step.want {
					t.Fatalf("nextDue(%s) = %q, want %q", step.at, got, step.want)
				}
			}
		})
	}
}

func TestSerialPollSchedulerGracefullyDegradesWhenPollFrameUnavailable(t *testing.T) {
	start := time.Unix(100, 0)
	tests := []struct {
		name       string
		hasDisplay bool
		hasStatus  bool
		want       string
	}{
		{name: "status only available", hasDisplay: false, hasStatus: true, want: "status"},
		{name: "display only available", hasDisplay: true, hasStatus: false, want: "display"},
		{name: "neither available", hasDisplay: false, hasStatus: false, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newSerialPollScheduler(start, "both", 100*time.Millisecond, tc.hasDisplay, tc.hasStatus)
			if got := s.nextDue(start, "both"); got != tc.want {
				t.Fatalf("nextDue() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSerialPollSchedulerResetsWhenModeChanges(t *testing.T) {
	start := time.Unix(100, 0)
	s := newSerialPollScheduler(start, "both", 100*time.Millisecond, true, true)
	if got := s.nextDue(start, "both"); got != "status" {
		t.Fatalf("initial due = %q, want status", got)
	}
	if got := s.nextDue(start.Add(10*time.Millisecond), "off"); got != "" {
		t.Fatalf("off mode due = %q, want none", got)
	}
	if got := s.nextDue(start.Add(20*time.Millisecond), "display"); got != "display" {
		t.Fatalf("display mode due = %q, want display", got)
	}
	if got := s.nextDue(start.Add(30*time.Millisecond), "status"); got != "status" {
		t.Fatalf("status mode due = %q, want status", got)
	}
}

func TestSerialSourceUnifiedBothModeAlternatesPollWrites(t *testing.T) {
	mockPort := &mockSerialPort{}
	src := NewSerialSource(SerialSourceConfig{
		Port:                      "/dev/ttyTEST0",
		ReadTimeout:               5 * time.Millisecond,
		ReadSize:                  512,
		MinFrameLen:               64,
		MaxBuffer:                 8192,
		PollingMode:               "both",
		PollInterval:              40 * time.Millisecond,
		DisplayPollEnabled:        true,
		DisplayPollFrameHex:       "555555018080",
		StatusPollCommandEnabled:  true,
		StatusPollCommandFrameHex: "555555019090",
	}, &mockSerialOpener{port: mockPort}, Update{Telemetry: api.Telemetry{Band: "20m"}})

	ctx, cancel := context.WithCancel(context.Background())
	src.Start(ctx)
	time.Sleep(130 * time.Millisecond)
	cancel()
	time.Sleep(20 * time.Millisecond)

	var got []string
	written := mockPort.writtenSnapshot()
	for _, frame := range written {
		switch hex.EncodeToString(frame) {
		case "555555019090":
			got = append(got, "status")
		case "555555018080":
			got = append(got, "display")
		}
		if len(got) >= 4 {
			break
		}
	}
	want := []string{"status", "display", "status", "display"}
	if len(got) < len(want) {
		t.Fatalf("writes = %v, want at least %v; raw=%v", got, want, written)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("writes = %v, want prefix %v", got, want)
		}
	}
}

func TestSerialPollSchedulerSkipsMissedSlotsWithoutDoubleFire(t *testing.T) {
	start := time.Unix(100, 0)
	s := newSerialPollScheduler(start, "both", 100*time.Millisecond, true, true)
	if got := s.nextDue(start, "both"); got != "status" {
		t.Fatalf("first due = %q, want status", got)
	}
	if got := s.nextDue(start.Add(275*time.Millisecond), "both"); got != "display" {
		t.Fatalf("late due = %q, want single display write", got)
	}
	if got := s.nextDue(start.Add(276*time.Millisecond), "both"); got != "" {
		t.Fatalf("immediate second due = %q, want no double-fire", got)
	}
}

func TestSerialPollSchedulerBothModeRemainsFairAfterRepeatedDelayedWakeups(t *testing.T) {
	start := time.Unix(100, 0)
	for _, tc := range []struct {
		name      string
		firstCall time.Duration
		wakeEvery time.Duration
	}{
		{name: "even half-interval multiples after initial poll", firstCall: 0, wakeEvery: 200 * time.Millisecond},
		{name: "even half-interval multiples from delayed initial poll", firstCall: 200 * time.Millisecond, wakeEvery: 200 * time.Millisecond},
		{name: "odd half-interval multiples", firstCall: 0, wakeEvery: 150 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSerialPollScheduler(start, "both", 100*time.Millisecond, true, true)
			want := []string{"status", "display", "status", "display", "status", "display"}
			for index, expected := range want {
				at := tc.firstCall + time.Duration(index)*tc.wakeEvery
				if got := s.nextDue(start.Add(at), "both"); got != expected {
					t.Fatalf("nextDue(%s) = %q, want %q at index %d", at, got, expected, index)
				}
				if got := s.nextDue(start.Add(at), "both"); got != "" {
					t.Fatalf("second nextDue(%s) = %q, want no catch-up poll", at, got)
				}
			}
		})
	}
}
