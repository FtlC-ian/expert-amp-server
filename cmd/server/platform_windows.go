//go:build windows

package main

import (
	"context"
	"errors"
	"golang.org/x/sys/windows/svc"
	"log"
	"os"
	"path/filepath"
)

const serviceName = "ExpertAmpServer"

func runPlatform(run func(context.Context) error) error {
	isService, err := svc.IsWindowsService()
	if err != nil {
		return err
	}
	if !isService {
		err = run(context.Background())
		if errors.Is(err, errRestart) {
			return nil
		}
		return err
	}
	dir := filepath.Join(os.Getenv("ProgramData"), "Expert Amp Server", "logs")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	w := &boundedLog{path: filepath.Join(dir, "server.log")}
	defer w.Close()
	log.SetOutput(w)
	return svc.Run(serviceName, &serviceHandler{run: run})
}

type serviceHandler struct{ run func(context.Context) error }

func (s *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.run(ctx) }()
	current := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	status <- current
	for {
		select {
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				status <- current
			case svc.Stop, svc.Shutdown:
				current = svc.Status{State: svc.StopPending, WaitHint: 10000}
				status <- current
				cancel()
			}
		case err := <-done:
			log.Printf("service lifecycle ended: %v", err)
			// A fresh process releases serial handles and all background workers.
			// SERVICE_CONFIG_FAILURE_ACTIONS_FLAG enables recovery for this exit.
			return serviceExitDecision(ctx.Err() != nil, err)
		}
	}
}

type boundedLog struct {
	path string
	file *os.File
	size int64
}

func (w *boundedLog) Write(p []byte) (int, error) {
	const limit = 5 * 1024 * 1024
	if w.file == nil {
		f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			return 0, err
		}
		w.file = f
		info, err := f.Stat()
		if err != nil {
			return 0, err
		}
		w.size = info.Size()
	}
	if w.size+int64(len(p)) > limit {
		if err := w.file.Close(); err != nil {
			return 0, err
		}
		w.file = nil
		if err := os.Remove(w.path + ".1"); err != nil && !os.IsNotExist(err) {
			return 0, err
		}
		if err := os.Rename(w.path, w.path+".1"); err != nil {
			return 0, err
		}
		return w.Write(p)
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *boundedLog) Close() error {
	if w.file != nil {
		return w.file.Close()
	}
	return nil
}
