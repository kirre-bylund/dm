package cli

// dm doctor reports whether this machine can run dm and its lanes. It answers
// as a table, or one object under --json, and it writes nothing: the verb
// that installs is provision.
//
// The checks are the ones a lane needs before it starts. Version, platform,
// backend and git are required, and a failure in one exits 1. The harnesses
// and the optional helpers are reported and never fail the run. A doctor that
// cannot gather the facts at all, such as one with no home directory, exits 2.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"

	"dm/internal/provision"
	"dm/internal/transport"
	"dm/internal/version"
)

// The verdicts a check reports. ok and the three harness states are passes;
// fail is a required check that did not pass; error is a check that could not
// be read, which fails only when the check is required.
const (
	doctorOK     = "ok"
	doctorFail   = "fail"
	doctorAbsent = "absent"
	doctorError  = "error"
)

// A check is required or optional. An optional check is reported and never
// changes the exit code, so an absent helper is a fact rather than a fault.
const (
	doctorRequired = "required"
	doctorOptional = "optional"
)

// doctorTargets names the platforms dm builds for, as the install guide states
// them. Windows is not a target: the binary does not compile there.
const doctorTargets = "linux, darwin"

// doctorHelpers are the tools doctor names when they are absent. Each one is
// useful beside dm and none is needed by it: hunk is the review handoff, and
// pi and claude are the harnesses dm installs into.
var doctorHelpers = []string{"hunk", "pi", "claude"}

// doctorCheck is one row of the report: what was asked, whether it matters,
// the verdict, and the one line of evidence. Name is the row's left column and
// carries the harness or helper it is about, such as "harness pi".
type doctorCheck struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// doctorReport is the whole answer. The build stamp and the platform are fields
// rather than checks because they cannot fail; Checks holds what doctor had to
// go and ask.
type doctorReport struct {
	Version   string        `json:"version"`
	Commit    string        `json:"commit"`
	OS        string        `json:"os"`
	Arch      string        `json:"arch"`
	Supported bool          `json:"supported"`
	Targets   string        `json:"targets"`
	Session   string        `json:"session"`
	Checks    []doctorCheck `json:"checks"`
}

// runDoctor gathers the facts, prints them, and returns the exit code the run
// deserves. A returned error is the doctor that could not run: the caller
// prints it and exits 2, which keeps it apart from a machine that failed a
// check.
func runDoctor(c *cmdFlags) (int, error) {
	rep, err := doctorFacts(c)
	if err != nil {
		return 0, err
	}
	if c.jsonOut {
		if err := writeDoctorJSON(os.Stdout, rep); err != nil {
			return 0, err
		}
		return rep.exitCode(), nil
	}
	writeDoctorTable(os.Stdout, rep)
	return rep.exitCode(), nil
}

// doctorFacts asks every question once and writes nothing. The home directory
// is the only lookup that can stop the report: everything else is a row.
func doctorFacts(c *cmdFlags) (doctorReport, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return doctorReport{}, fmt.Errorf("doctor: home directory: %w", err)
	}
	rep := doctorReport{
		Version:   version.String(),
		Commit:    version.Commit,
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		Supported: platformSupported(runtime.GOOS),
		Targets:   doctorTargets,
		Session:   c.session,
	}
	rep.Checks = append(rep.Checks, backendCheck(c.root, c.session), gitCheck())
	for _, h := range provision.Harnesses(home) {
		rep.Checks = append(rep.Checks, harnessCheck(h))
	}
	for _, name := range doctorHelpers {
		rep.Checks = append(rep.Checks, helperCheck(name))
	}
	return rep, nil
}

// exitCode is 1 when a required check did not pass, and 0 otherwise. An
// optional check never changes it: an absent harness or helper is reported,
// not judged.
func (r doctorReport) exitCode() int {
	if !r.Supported {
		return 1
	}
	for _, ch := range r.Checks {
		if ch.Kind == doctorRequired && ch.Status != doctorOK {
			return 1
		}
	}
	return 0
}

// platformSupported reports whether dm builds for goos. The release matrix
// builds linux and darwin only.
func platformSupported(goos string) bool {
	return goos == "linux" || goos == "darwin"
}

// backendCheck reports whether a server answers for the session. It dials
// rather than starting one, so a doctor run never spawns a server: the liveness
// check is the one dm ls uses.
func backendCheck(root, session string) doctorCheck {
	ch := doctorCheck{Name: "backend", Kind: doctorRequired}
	sessions, err := transport.ListSessionsAt(root)
	if err != nil {
		ch.Status, ch.Detail = doctorFail, fmt.Sprintf("state dir %s: %v", root, err)
		return ch
	}
	for _, s := range sessions {
		if s.Name != session {
			continue
		}
		if s.Live {
			ch.Status, ch.Detail = doctorOK, "session "+session+" reachable"
			return ch
		}
		ch.Status, ch.Detail = doctorFail, "session "+session+" has no server"
		return ch
	}
	ch.Status, ch.Detail = doctorFail, "session "+session+" does not exist"
	return ch
}

// gitCheck reports the git a lane needs for worktrees and the accept gate.
func gitCheck() doctorCheck {
	ch := doctorCheck{Name: "git", Kind: doctorRequired}
	path, err := exec.LookPath("git")
	if err != nil {
		ch.Status, ch.Detail = doctorFail, "not on PATH: lanes, worktrees and the accept gate need it"
		return ch
	}
	ch.Status, ch.Detail = doctorOK, path
	return ch
}

// harnessCheck reports what a harness directory holds, from the provision
// stamp. A harness that is absent is an answer too: dm installs into the ones
// that are there.
func harnessCheck(h provision.Harness) doctorCheck {
	ch := doctorCheck{Name: "harness " + h.Name, Kind: doctorOptional, Detail: h.Dir}
	state, err := provision.Installed(h)
	if err != nil {
		ch.Status, ch.Detail = doctorError, fmt.Sprintf("%s: %v", h.Dir, err)
		return ch
	}
	ch.Status = string(state)
	return ch
}

// helperCheck reports one optional tool. A tool that is absent is named and
// nothing more: doctor never asks the operator to install it.
func helperCheck(name string) doctorCheck {
	ch := doctorCheck{Name: "helper " + name, Kind: doctorOptional}
	path, err := exec.LookPath(name)
	if err != nil {
		ch.Status, ch.Detail = doctorAbsent, "not on PATH (optional)"
		return ch
	}
	ch.Status, ch.Detail = doctorOK, path
	return ch
}

// writeDoctorTable prints the report as a table: the verdict, the check, and
// the evidence. The platform row is the one place a fact and its verdict differ
// from the build stamp, so it is built here rather than stored.
func writeDoctorTable(w io.Writer, r doctorReport) {
	status, detail := doctorOK, r.OS+"/"+r.Arch
	if !r.Supported {
		status = doctorFail
		detail = fmt.Sprintf("%s/%s (dm targets %s)", r.OS, r.Arch, r.Targets)
	}
	rows := [][]string{
		{doctorOK, "version", r.Version},
		{status, "platform", detail},
	}
	for _, ch := range r.Checks {
		rows = append(rows, []string{ch.Status, ch.Name, ch.Detail})
	}
	writeTable(w, []string{"STATE", "CHECK", "DETAIL"}, rows)
}

// writeDoctorJSON prints the report as one object. The fields are stable so a
// typed surface reads them by name; Checks carries every verdict except the
// build stamp and the platform, which are fields of their own.
func writeDoctorJSON(w io.Writer, r doctorReport) error {
	out, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("doctor: %w", err)
	}
	if _, err := fmt.Fprintln(w, string(out)); err != nil {
		return fmt.Errorf("doctor: %w", err)
	}
	return nil
}
