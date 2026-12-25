// SPDX-License-Identifier: Apache-2.0

//go:build !darwin && !linux

package lab

import (
	"context"
	"time"
)

// LockHome is a no-op where flock is unavailable.
func LockHome(context.Context, string, time.Duration) (func(), error) { return func() {}, nil }
