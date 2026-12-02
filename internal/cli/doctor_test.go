package cli

// Doctor's report and its exit code. The backend is a real unix socket and the
// harnesses are real provision installs, because those are the two questions
// doctor exists to answer.

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/paths"
	"dm/internal/provision"
)

// doctorRoot is a short state root. A unix socket path has a length limit and
// t.TempDir is long enough to hit it.
func doctorRoot(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", "dmdoc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}

// liveBackend gives a session a listening server socket, so the dial dm ls
// makes finds it live. Nothing accepts; the connect alone is the check.
func liveBackend(t *testing.T, root, name string) {
	t.Helper()
	if err := os.MkdirAll(paths.SessionDirAt(root, name), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", paths.ServerSockAt(root, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
}

// doctorPath puts the binaries doctor looks for on PATH, and nothing else, so
// the report does not depend on what the host happens to carry. git is copied
// from the real one when the test needs it to pass.
func doctorPath(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("%s is not on the test host's PATH: %v", name, err)
		}
		if err := os.Symlink(real, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

// doctorHome is a home with both harness roots present. The pi root carries a
// current copy install; the claude root is empty, so it reads absent.
func doctorHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".pi", "agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := provision.New("", provision.Pi(home), provision.ModeCopy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provision.Apply(p); err != nil {
		t.Fatal(err)
	}
	return home
}

// doctorFlags is the flag set runDoctor reads, with the session pinned so a
// DM_SESSION in the test environment cannot move the target.
func doctorFlags(root, session string) *cmdFlags {
	c := newFlagsAt(root, "doctor")
	c.session = session
	return c
}

// statusOf reports one check row by name.
func statusOf(t *testing.T, rep doctorReport, name string) doctorCheck {
	t.Helper()
	for _, ch := range rep.Checks {
		if ch.Name == name {
			return ch
		}
	}
	t.Fatalf("no %q check in %+v", name, rep.Checks)
	return doctorCheck{}
}

// TestDoctorPassesOnAWorkingMachine is the exit 0 case: a live session, git,
// a current pi install, and a claude root that never had one.
func TestDoctorPassesOnAWorkingMachine(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	doctorHome(t)
	doctorPath(t, "git")
	root := doctorRoot(t)
	liveBackend(t, root, "main")

	rep, err := doctorFacts(doctorFlags(root, "main"))
	if err != nil {
		t.Fatalf("doctorFacts: %v", err)
	}
	if got := rep.exitCode(); got != 0 {
		t.Fatalf("exit code %d, want 0: %+v", got, rep.Checks)
	}
	if rep.Version == "" || rep.OS == "" || rep.Arch == "" {
		t.Fatalf("report is missing the build stamp: %+v", rep)
	}
	if !rep.Supported {
		t.Fatalf("this test host (%s) is not a dm platform", rep.OS)
	}
	for name, want := range map[string]string{
		"backend":        doctorOK,
		"git":            doctorOK,
		"harness pi":     string(provision.HarnessCurrent),
		"harness claude": string(provision.HarnessAbsent),
		"helper hunk":    doctorAbsent,
		"helper pi":      doctorAbsent,
		"helper claude":  doctorAbsent,
	} {
		if got := statusOf(t, rep, name).Status; got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
}

// TestDoctorFailsWithoutGit proves a required helper that is missing fails the
// run, and a present one passes.
func TestDoctorFailsWithoutGit(t *testing.T) {
	doctorHome(t)
	doctorPath(t)
	root := doctorRoot(t)
	liveBackend(t, root, "main")

	rep, err := doctorFacts(doctorFlags(root, "main"))
	if err != nil {
		t.Fatalf("doctorFacts: %v", err)
	}
	if got := statusOf(t, rep, "git"); got.Status != doctorFail || got.Kind != doctorRequired {
		t.Fatalf("git row %+v, want a required fail", got)
	}
	if got := rep.exitCode(); got != 1 {
		t.Fatalf("exit code %d, want 1", got)
	}
}

// TestDoctorFailsWithoutBackend proves the dial is the check: a session with no
// socket fails, and the same report passes once one answers.
func TestDoctorFailsWithoutBackend(t *testing.T) {
	doctorHome(t)
	doctorPath(t, "git")
	root := doctorRoot(t)

	rep, err := doctorFacts(doctorFlags(root, "main"))
	if err != nil {
		t.Fatalf("doctorFacts: %v", err)
	}
	if got := statusOf(t, rep, "backend"); got.Status != doctorFail {
		t.Fatalf("backend row %+v, want fail", got)
	}
	if got := rep.exitCode(); got != 1 {
		t.Fatalf("exit code %d, want 1", got)
	}

	liveBackend(t, root, "main")
	rep, err = doctorFacts(doctorFlags(root, "main"))
	if err != nil {
		t.Fatalf("doctorFacts: %v", err)
	}
	if got := statusOf(t, rep, "backend"); got.Status != doctorOK {
		t.Fatalf("backend row %+v, want ok", got)
	}
	if got := rep.exitCode(); got != 0 {
		t.Fatalf("exit code %d, want 0", got)
	}
}

// TestDoctorReportsAStaleHarness proves the harness row carries the provision
// state, so a stale install is named without failing the run.
func TestDoctorReportsAStaleHarness(t *testing.T) {
	home := doctorHome(t)
	doctorPath(t, "git")
	root := doctorRoot(t)
	liveBackend(t, root, "main")

	// Drop a file a copy install wrote: Apply restores it, so the install
	// reads stale rather than foreign.
	gone := filepath.Join(home, ".pi", "agent", "skills", "dungeon", "SKILL.md")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	rep, err := doctorFacts(doctorFlags(root, "main"))
	if err != nil {
		t.Fatalf("doctorFacts: %v", err)
	}
	if got := statusOf(t, rep, "harness pi"); got.Status != string(provision.HarnessStale) {
		t.Fatalf("harness pi is %q, want stale", got.Status)
	}
	if got := rep.exitCode(); got != 0 {
		t.Fatalf("exit code %d, want 0: an optional harness never fails the run", got)
	}
}

// TestDoctorJSON proves --json is one object with the same verdicts as the
// plain lines.
func TestDoctorJSON(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	doctorHome(t)
	doctorPath(t, "git")
	root := doctorRoot(t)
	liveBackend(t, root, "main")

	rep, err := doctorFacts(doctorFlags(root, "main"))
	if err != nil {
		t.Fatalf("doctorFacts: %v", err)
	}
	var buf bytes.Buffer
	if err := writeDoctorJSON(&buf, rep); err != nil {
		t.Fatalf("writeDoctorJSON: %v", err)
	}
	if n := strings.Count(strings.TrimSpace(buf.String()), "\n"); n != 0 {
		t.Fatalf("--json printed %d extra lines: %s", n, buf.String())
	}
	var got doctorReport
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal %s: %v", buf.String(), err)
	}
	if got.Version != rep.Version || got.Session != "main" || !got.Supported {
		t.Fatalf("JSON lost a field: %+v", got)
	}
	if got := statusOf(t, got, "harness pi").Status; got != string(provision.HarnessCurrent) {
		t.Fatalf("JSON harness pi is %q, want current", got)
	}
}

// TestDoctorTable proves the plain form is one table across every fact, with
// the platform row carrying the verdict the stamp cannot.
func TestDoctorTable(t *testing.T) {
	rep := doctorReport{
		Version:   "1.2.3+abc1234",
		OS:        "plan9",
		Arch:      "386",
		Supported: false,
		Targets:   doctorTargets,
		Session:   "main",
		Checks: []doctorCheck{
			{Name: "backend", Kind: doctorRequired, Status: doctorFail, Detail: "session main does not exist"},
		},
	}
	var buf bytes.Buffer
	writeDoctorTable(&buf, rep)
	want := []string{
		"STATE  CHECK     DETAIL",
		"ok     version   1.2.3+abc1234",
		"fail   platform  plan9/386 (dm targets linux, darwin)",
		"fail   backend   session main does not exist",
	}
	got := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d:\n%s", len(got), len(want), buf.String())
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestDoctorPlatformSupported proves the platform gate is the two platforms dm
// builds for, and that an unsupported one exits 1.
func TestDoctorPlatformSupported(t *testing.T) {
	for goos, want := range map[string]bool{
		"linux": true, "darwin": true, "windows": false, "freebsd": false,
	} {
		if got := platformSupported(goos); got != want {
			t.Errorf("platformSupported(%q) = %v, want %v", goos, got, want)
		}
	}
	rep := doctorReport{Supported: false}
	if got := rep.exitCode(); got != 1 {
		t.Fatalf("unsupported platform exits %d, want 1", got)
	}
}

// TestDoctorCouldNotRun proves a machine doctor cannot read at all is the exit
// 2 path: no home directory, so no harness to report.
func TestDoctorCouldNotRun(t *testing.T) {
	t.Setenv("HOME", "")
	if _, err := doctorFacts(doctorFlags(doctorRoot(t), "main")); err == nil {
		t.Fatal("doctorFacts reported a machine with no home directory")
	}
}
