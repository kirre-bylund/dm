//go:build !unix

package dev

import (
	"errors"
	"time"
)

// Stop has no signal to send on this platform: the registry refuses instead of
// claiming a run it cannot end.
func Stop(pid int, signal string, grace time.Duration) error {
	return errors.New("dev: signalling a process tree is not supported on this platform")
}
