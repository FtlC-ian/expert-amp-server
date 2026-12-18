package runtime

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FtlC-ian/expert-amp-server/internal/serial"
)

type failingLogOpener struct {
	calls  int
	cancel context.CancelFunc
}

func (o *failingLogOpener) Open(string, int) (serial.Port, error) {
	o.calls++
	if o.calls == 4 {
		o.cancel()
	}
	if o.calls <= 2 {
		return nil, errors.New("Serial port busy")
	}
	return nil, errors.New("Access denied")
}

func TestSerialReconnectLogsOnlyChangedErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "serial.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	previous := log.Writer()
	log.SetOutput(f)
	defer log.SetOutput(previous)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opener := &failingLogOpener{cancel: cancel}
	src := NewSerialSource(SerialSourceConfig{Port: "LOG-DEDUP-TEST", ReconnectBackoff: time.Millisecond}, opener, Update{})
	src.Start(ctx)
	select {
	case <-src.workersDone:
	case <-time.After(time.Second):
		t.Fatal("reconnect loop did not complete")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"open serial LOG-DEDUP-TEST: Serial port busy", "open serial LOG-DEDUP-TEST: Access denied"} {
		if count := strings.Count(string(data), text); count != 1 {
			t.Fatalf("logged %q %d times, want once; log:\n%s", text, count, data)
		}
	}
	if opener.calls != 4 {
		t.Fatalf("deduplication changed retries: %d calls", opener.calls)
	}
}
