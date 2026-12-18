//go:build !windows

package main

import (
	"context"
	"errors"
)

func runPlatform(run func(context.Context) error) error {
	err := run(context.Background())
	if errors.Is(err, errRestart) {
		return nil
	}
	return err
}
