//go:build unix

package dev

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// watchSignals sets the supervisor's signal policy for the child's lifetime and
// returns the function that ends it.
//
// The terminal delivered SIGINT and SIGQUIT to the child with the keystroke, so
// a handler here would signal it twice, or kill it where it meant to clean up.
// Ignore both. SIGTERM and SIGHUP arrive from outside the terminal, so forward
// them and let the child decide.
func watchSignals(cmd *exec.Cmd) func() {
	signal.Ignore(syscall.SIGINT, syscall.SIGQUIT)
	forwarded := make(chan os.Signal, 4)
	signal.Notify(forwarded, syscall.SIGTERM, syscall.SIGHUP)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-forwarded:
				_ = cmd.Process.Signal(sig)
			case <-stop:
				return
			}
		}
	}()
	return func() {
		signal.Stop(forwarded)
		close(stop)
		signal.Reset(syscall.SIGINT, syscall.SIGQUIT)
	}
}

// signalledCode is 128 plus the signal that ended the child, the number a shell
// returns for the same death.
func signalledCode(exitErr *exec.ExitError) int {
	if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return 1
}
