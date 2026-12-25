// SPDX-License-Identifier: Apache-2.0

//go:build darwin || linux

package lab

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// LockHome takes an exclusive flock on home/state.lock so concurrent mira commands cannot corrupt what is under home.
// It polls, so it honours ctx and can tell the user why it is waiting. wait bounds that (0 = forever), then ErrBusy.
func LockHome(ctx context.Context, home string, wait time.Duration) (func(), error) {
	if err := os.MkdirAll(home, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(home, "state.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	told := false
	var deadline <-chan time.Time
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		deadline = t.C
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil // closing releases the lock
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, err
		}
		if !told && wait == 0 {
			fmt.Fprintln(os.Stderr, "waiting for another mira lab command...")
			told = true
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-deadline:
			_ = f.Close()
			return nil, ErrBusy
		case <-time.After(200 * time.Millisecond):
		}
	}
}
