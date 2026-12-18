package transport

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/FtlC-ian/expert-amp-server/internal/serial"
)

type settlingWakeOpener struct {
	errors []error
	calls  int
	port   serial.Port
	onOpen func()
}

func (o *settlingWakeOpener) Open(string, int) (serial.Port, error) {
	o.calls++
	if o.onOpen != nil {
		o.onOpen()
	}
	if o.calls <= len(o.errors) {
		return nil, o.errors[o.calls-1]
	}
	return o.port, nil
}

func TestWakeOpenRetriesDriverSettling(t *testing.T) {
	port := &mockPort{}
	opener := &settlingWakeOpener{errors: []error{errors.New("Serial port busy"), errors.New("Access denied")}, port: port}
	got, err := openWakePort(context.Background(), opener, "COM3", 115200, 10, time.Millisecond)
	if err != nil || got != port || opener.calls != 3 {
		t.Fatalf("open = (%v, %v), calls=%d", got, err, opener.calls)
	}
}

func TestWakeOpenStopsAtRetryLimit(t *testing.T) {
	busy := errors.New("Serial port busy")
	opener := &settlingWakeOpener{errors: make([]error, 10)}
	for i := range opener.errors {
		opener.errors[i] = busy
	}
	if _, err := openWakePort(context.Background(), opener, "COM3", 115200, 10, time.Millisecond); !errors.Is(err, busy) || opener.calls != 10 {
		t.Fatalf("error=%v, calls=%d, want busy after ten attempts", err, opener.calls)
	}
}

func TestWakeOpenDoesNotRetryPermanentFailure(t *testing.T) {
	failure := errors.New("port does not exist")
	opener := &settlingWakeOpener{errors: []error{failure}}
	if _, err := openWakePort(context.Background(), opener, "COM3", 115200, 10, time.Millisecond); !errors.Is(err, failure) || opener.calls != 1 {
		t.Fatalf("error=%v, calls=%d, want original failure without retry", err, opener.calls)
	}
}

func TestWakeOpenCancellationPreventsFurtherAttempts(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	opener := &settlingWakeOpener{errors: []error{errors.New("Access denied")}, onOpen: cancel}
	if _, err := openWakePort(ctx, opener, "COM3", 115200, 10, time.Second); !errors.Is(err, context.Canceled) || opener.calls != 1 {
		t.Fatalf("error=%v, calls=%d, want cancellation after one attempt", err, opener.calls)
	}
}
