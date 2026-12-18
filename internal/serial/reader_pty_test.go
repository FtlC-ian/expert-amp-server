//go:build darwin || linux

package serial

import (
	"errors"
	"testing"
	"time"

	goserial "go.bug.st/serial"
)

func TestOpenRealPortFallsBackForPTYModemBits(t *testing.T) {
	name := openTestPTY(t)
	original := openSerialPort
	t.Cleanup(func() { openSerialPort = original })
	calls := 0
	openSerialPort = func(port string, mode *goserial.Mode) (goserial.Port, error) {
		calls++
		if port != name || mode.BaudRate != 115200 {
			t.Fatalf("unexpected open arguments: %q %+v", port, mode)
		}
		if calls == 1 {
			if mode.InitialStatusBits == nil || mode.InitialStatusBits.DTR || mode.InitialStatusBits.RTS {
				t.Fatalf("first open must request idle-low: %+v", mode)
			}
		} else if calls != 2 || mode.InitialStatusBits != nil {
			t.Fatalf("fallback must open once without modem bits: call=%d mode=%+v", calls, mode)
		}
		p, err := original(port, mode)
		if calls == 1 {
			var portErr *goserial.PortError
			if !errors.As(err, &portErr) || portErr.Code() != goserial.InvalidSerialPort {
				t.Fatalf("PTY did not reproduce modem-bit failure: %v", err)
			}
		}
		return p, err
	}
	p, err := (OpenRealPort{}).Open(name, 115200)
	if err != nil {
		t.Fatalf("open PTY with fallback: %v", err)
	}
	defer p.Close()
	if calls != 2 {
		t.Fatalf("open calls=%d, want initial attempt and fallback", calls)
	}
	if err := p.SetReadTimeout(10 * time.Millisecond); err != nil {
		t.Fatalf("set timeout on fallback port: %v", err)
	}
	if _, err := p.Write([]byte("telemetry poll")); err != nil {
		t.Fatalf("write fallback port: %v", err)
	}
}

func TestOpenRealPortDoesNotRetryOtherInvalidSerialPorts(t *testing.T) {
	original := openSerialPort
	t.Cleanup(func() { openSerialPort = original })
	calls := 0
	openSerialPort = func(port string, mode *goserial.Mode) (goserial.Port, error) {
		calls++
		return original(port, mode)
	}
	p, err := (OpenRealPort{}).Open("/dev/null", 115200)
	var portErr *goserial.PortError
	if p != nil || !errors.As(err, &portErr) || portErr.Code() != goserial.InvalidSerialPort || calls != 1 {
		t.Fatalf("non-modem error must not retry: port=%v err=%v calls=%d", p, err, calls)
	}
}
