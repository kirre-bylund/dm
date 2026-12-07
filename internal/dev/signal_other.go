//go:build !unix

package dev

import "os/exec"

// watchSignals has no signal to set: this platform does not report the
// supervisor's signals the way a terminal does.
func watchSignals(cmd *exec.Cmd) func() { return func() {} }

// signalledCode is 1: without a wait status the registry cannot tell a signal
// from any other abnormal death.
func signalledCode(exitErr *exec.ExitError) int { return 1 }
