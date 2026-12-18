package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestRunContextCancellationReportsCleanServiceStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := runContext(ctx, "127.0.0.1:0", filepath.Join(t.TempDir(), "config.json"), time.Millisecond, false, "")
	if !errors.Is(err, errSignalStop) {
		t.Fatalf("cancelled lifecycle returned %v, want signal stop", err)
	}
	if specific, code := serviceExitDecision(false, err); specific || code != 0 {
		t.Fatalf("signal before SCM shutdown returned (%v, %d)", specific, code)
	}
}

func TestLifecycleShutdownTakesPrecedenceOverRequestedRestart(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cancelled bool
		err       error
		want      error
	}{
		{"shutdown during restart", true, http.ErrServerClosed, errSignalStop},
		{"shutdown during restart with nil result", true, nil, errSignalStop},
		{"restart without shutdown", false, http.ErrServerClosed, errRestart},
		{"server failure during shutdown", true, http.ErrHandlerTimeout, http.ErrHandlerTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent, cancel := context.WithCancel(context.Background())
			defer cancel()
			restart := newRestartSignal()
			restart.ch <- struct{}{}
			if tc.cancelled {
				cancel()
			}
			err := restart.exitError(parent, tc.err)
			if !errors.Is(err, tc.want) {
				t.Fatalf("lifecycle returned %v, want %v", err, tc.want)
			}
			if errors.Is(err, errSignalStop) {
				if specific, code := serviceExitDecision(false, err); specific || code != 0 {
					t.Fatalf("shutdown with restart requested returned (%v, %d)", specific, code)
				}
			}
		})
	}
}

func TestServiceExitDecision(t *testing.T) {
	for _, tc := range []struct {
		name     string
		stopping bool
		err      error
		failure  bool
	}{
		{"signal before SCM shutdown", false, errSignalStop, false},
		{"wrapped signal", false, fmt.Errorf("run: %w", errSignalStop), false},
		{"SCM stop", true, http.ErrServerClosed, false},
		{"API restart", false, errRestart, true},
		{"unexpected HTTP end", false, http.ErrServerClosed, true},
		{"runtime failure", false, errors.New("listen failed"), true},
		{"normal completion", false, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			specific, code := serviceExitDecision(tc.stopping, tc.err)
			if specific != tc.failure || (code != 0) != tc.failure {
				t.Fatalf("exit = (%v, %d), failure wanted %v", specific, code, tc.failure)
			}
		})
	}
}
