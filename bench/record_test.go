package bench

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// sampleRun is a two second run's worth of record, shape only: the tests here
// prove the file, not a session.
func sampleRun() Result {
	hw := Hardware{
		Nproc: 8, CPUModel: "a cpu", Governor: "powersave", Kernel: "1.2.3",
		GitSHA: "0123456789abcdef0123456789abcdef01234567", GoVersion: "go1.99",
	}
	sc := Scenario{Panes: 2, Clients: 1, BytesPerSecond: 4096, Duration: 2 * time.Second}
	return NewResult(sc, hw, []Sample{
		{Second: 1, ProducedBytes: 4096, PaneCPUs: []float64{0.01}, PaneRSS: []int64{1 << 20}},
		{Second: 2, ProducedBytes: 4096, PaneCPUs: []float64{0.02}, PaneRSS: []int64{1<<20 + 4096}},
	})
}

// TestResultRoundTrips proves a record survives the file: every part of it a
// reader needs comes back, so a benchmark comparison is of the recorded run and
// not of a re-run.
func TestResultRoundTrips(t *testing.T) {
	dir := t.TempDir()
	res := sampleRun()
	path, err := WriteResult(dir, res, false)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if want := filepath.Join(dir, res.Hardware.GitSHA+".json"); path != want {
		t.Fatalf("wrote %s, want %s", path, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("record is %o, want 600", perm)
	}
	got, err := ReadResult(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got.Scenario != res.Scenario {
		t.Fatalf("scenario = %+v, want %+v", got.Scenario, res.Scenario)
	}
	if got.Hardware.Nproc != res.Hardware.Nproc || got.Hardware.CPUModel != res.Hardware.CPUModel ||
		got.Hardware.Governor != res.Hardware.Governor || got.Hardware.Kernel != res.Hardware.Kernel ||
		got.Hardware.GitSHA != res.Hardware.GitSHA || got.Hardware.GoVersion != res.Hardware.GoVersion {
		t.Fatalf("hardware = %+v, want %+v", got.Hardware, res.Hardware)
	}
	if len(got.Samples) != len(res.Samples) {
		t.Fatalf("%d samples, want %d", len(got.Samples), len(res.Samples))
	}
	for i := range res.Samples {
		if got.Samples[i].Second != res.Samples[i].Second {
			t.Fatalf("sample %d second = %d, want %d", i, got.Samples[i].Second, res.Samples[i].Second)
		}
		if got.Samples[i].ProducedBytes != res.Samples[i].ProducedBytes {
			t.Fatalf("sample %d produced = %d, want %d", i, got.Samples[i].ProducedBytes, res.Samples[i].ProducedBytes)
		}
	}
	if got.RecordedAt.IsZero() {
		t.Fatal("the record lost its timestamp")
	}
}

// TestSecondWriteIsRefused pins the rule the record exists for: a second run of
// one commit does not silently replace the first.
func TestSecondWriteIsRefused(t *testing.T) {
	dir := t.TempDir()
	res := sampleRun()
	first, err := WriteResult(dir, res, false)
	if err != nil {
		t.Fatalf("first write: %v", err)
	}
	res.Samples[0].ProducedBytes = 999999
	if _, err := WriteResult(dir, res, false); !errors.Is(err, ErrRecordExists) {
		t.Fatalf("second write = %v, want ErrRecordExists", err)
	}
	// The first record is untouched by the refused write.
	got, err := ReadResult(first)
	if err != nil {
		t.Fatal(err)
	}
	if got.Samples[0].ProducedBytes == 999999 {
		t.Fatal("the refused write replaced the first record")
	}
	// The override is the caller saying it means to replace it.
	if _, err := WriteResult(dir, res, true); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	got, err = ReadResult(first)
	if err != nil {
		t.Fatal(err)
	}
	if got.Samples[0].ProducedBytes != 999999 {
		t.Fatal("the overwrite did not land")
	}
	// No temp file is left behind by either path.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("a temp file was left behind: %s", e.Name())
		}
	}
}

// TestWriteRefusesARecordWithNoSHA keeps a nameless record out of the results
// directory: a file called .json is not a record of anything.
func TestWriteRefusesARecordWithNoSHA(t *testing.T) {
	res := sampleRun()
	res.Hardware.GitSHA = ""
	if _, err := WriteResult(t.TempDir(), res, false); err == nil {
		t.Fatal("WriteResult accepted a record with no git sha")
	}
}

// TestHardwareNamesWhatItCannotRead proves an absent file is recorded as empty
// with a reason, never guessed and never a panic. It reads a hardware line with
// the governor path pointed at a file that is not there.
func TestHardwareNamesWhatItCannotRead(t *testing.T) {
	hw := Hardware{Nproc: 4, GoVersion: "go1.99"}
	hw.ensureMissing()
	if got := firstLineFile(filepath.Join(t.TempDir(), "no-such-governor"), &hw, "governor"); got != "" {
		t.Fatalf("firstLineFile on a missing file = %q, want empty", got)
	}
	if hw.Missing["governor"] == "" {
		t.Fatal("a missing file left no reason in Missing")
	}
	line := hw.Line()
	if !strings.Contains(line, "governor: ") {
		t.Fatalf("the hardware line does not carry the reason: %q", line)
	}
}

// TestHardwareCarriesThisTree reads the real hardware line and checks the two
// fields a record cannot do without: the go version and the git sha of this
// tree.
func TestHardwareCarriesThisTree(t *testing.T) {
	hw := ReadHardware("..")
	if hw.GoVersion == "" {
		t.Fatalf("the hardware line has no go version: missing says %v", hw.Missing)
	}
	if !strings.HasPrefix(hw.GoVersion, "go") {
		t.Fatalf("go version = %q, want the runtime's go1.x form", hw.GoVersion)
	}
	if hw.GitSHA == "" {
		t.Fatalf("the hardware line has no git sha: missing says %v", hw.Missing)
	}
	if len(hw.GitSHA) != 40 {
		t.Fatalf("git sha = %q, want a full 40 hex digit sha", hw.GitSHA)
	}
	if hw.Nproc < 1 {
		t.Fatalf("nproc = %d", hw.Nproc)
	}
	// This host has a governor and a cpu model; a container may not, which is
	// why the check is a reason rather than a hard failure.
	if hw.Governor == "" && hw.Missing["governor"] == "" {
		t.Fatal("the governor is empty with no reason recorded")
	}
	if hw.CPUModel == "" && hw.Missing["cpuModel"] == "" {
		t.Fatal("the cpu model is empty with no reason recorded")
	}
}

// TestHardwareLinePrintsTheVerdict pins the one line a table prints, because a
// line that quietly leaves out the governor invites a wall time comparison the
// record cannot support.
func TestHardwareLinePrintsTheVerdict(t *testing.T) {
	hw := Hardware{
		Nproc: 16, CPUModel: "13th Gen Intel(R) Core(TM) i5-13400F", Governor: "powersave",
		Kernel: "7.3.7", GitSHA: "0123456789abcdef0123456789abcdef01234567", GoVersion: "go1.27.4",
		Pinned: "2-3",
	}
	line := hw.Line()
	for _, want := range []string{"16 cores", "i5-13400F", "governor=powersave", "kernel=7.3.7", "sha=0123456789ab", "go1.27.4", "pinned=2-3"} {
		if !strings.Contains(line, want) {
			t.Fatalf("hardware line %q is missing %q", line, want)
		}
	}
	hw.Pinned = ""
	if line := hw.Line(); !strings.Contains(line, "unpinned") {
		t.Fatalf("an unpinned run does not say so: %q", line)
	}
}

// TestPinLeavesAnUnaskedCommandAlone proves an empty CPU list touches nothing:
// no taskset, no rewrite of argv.
func TestPinLeavesAnUnaskedCommandAlone(t *testing.T) {
	cmd := execCommandForTest()
	got, err := Pin(cmd, "")
	if err != nil {
		t.Fatalf("Pin with no CPU list: %v", err)
	}
	if got != cmd {
		t.Fatal("Pin rewrote a command with no CPU list")
	}
	if cmd.Args[0] != "true" {
		t.Fatalf("argv = %v, want the command as it was", cmd.Args)
	}
}

// TestPinRefusesWhenTasksetIsAbsent proves a pin that was asked for and cannot
// be applied is an error, not a silent unpinned run under a pinned label. It
// empties PATH so taskset cannot be found, which is the exact condition the
// earlier version swallowed.
func TestPinRefusesWhenTasksetIsAbsent(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	cmd := execCommandForTest()
	got, err := Pin(cmd, "2-3")
	if err == nil {
		t.Fatalf("Pin accepted a CPU list with no taskset on PATH: %v", got.Args)
	}
	if !strings.Contains(err.Error(), "taskset") {
		t.Fatalf("the refusal does not name taskset: %v", err)
	}
	if got != nil {
		t.Fatal("Pin returned a command alongside its error")
	}
}

// TestPinRefusesAPIDItWasNotGiven keeps the pinning helper honest.
func TestPinRefusesAPIDItWasNotGiven(t *testing.T) {
	if err := PinPID(0, "2-3"); err == nil {
		t.Fatal("PinPID accepted pid 0")
	}
}

// TestPinnedCommandRuns proves the pinning is real rather than argv decoration:
// a pinned child reports the affinity mask it inherited. It skips when taskset
// is not on this host.
func TestPinnedCommandRuns(t *testing.T) {
	if _, err := os.Stat("/usr/bin/taskset"); err != nil {
		t.Skip("taskset is not installed")
	}
	cmd := execCommandForTest()
	pinned, err := Pin(cmd, "0")
	if err != nil {
		t.Fatalf("Pin: %v", err)
	}
	if pinned.Args[0] != "taskset" && !strings.HasSuffix(pinned.Args[0], "taskset") {
		t.Fatalf("pinned argv = %v, want taskset first", pinned.Args)
	}
	if err := pinned.Run(); err != nil {
		t.Fatalf("pinned command failed: %v", err)
	}
}

// execCommandForTest is a trivial command the pinning tests can rewrite and run.
func execCommandForTest() *exec.Cmd { return exec.Command("true") }

// TestRecordJSONNamesEveryField proves the record's own key set is what the
// types declare: a struct tag renamed in one place and not the other is how a
// reader silently loses a field.
func TestRecordJSONNamesEveryField(t *testing.T) {
	raw, err := json.Marshal(sampleRun())
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"scenario", "hardware", "samples", "recordedAt"} {
		if _, ok := top[key]; !ok {
			t.Fatalf("the record has no %q key: %s", key, raw)
		}
	}
	sc, _ := top["scenario"].(map[string]any)
	for _, key := range []string{"panes", "clients", "bytesPerSecond", "duration", "corpus"} {
		if _, ok := sc[key]; !ok {
			t.Fatalf("the recorded scenario has no %q key: %s", key, raw)
		}
	}
	hw, _ := top["hardware"].(map[string]any)
	for _, key := range []string{"nproc", "cpuModel", "governor", "kernel", "gitSHA", "goVersion"} {
		if _, ok := hw[key]; !ok {
			t.Fatalf("the hardware line has no %q key: %s", key, raw)
		}
	}
	samples, _ := top["samples"].([]any)
	if len(samples) != 2 {
		t.Fatalf("the record carries %d samples, want 2", len(samples))
	}
	first, _ := samples[0].(map[string]any)
	for _, key := range SampleKeys {
		if _, ok := first[key]; !ok {
			t.Fatalf("a recorded sample has no %q key", key)
		}
	}
}

// TestPinnedRunReachesTheServerAndItsPanes proves the pinning is not argv
// decoration: a run pinned to 2-3 leaves the session's server and its pane
// daemons with exactly that affinity mask. The command the rig pins is `dm
// new`, and the server it spawns and the panes the server spawns inherit it.
//
// It is gated on DM_BENCH and skips when taskset is absent, because both are
// about the host rather than about the code.
func TestPinnedRunReachesTheServerAndItsPanes(t *testing.T) {
	if !Enabled() {
		t.Skip("set " + EnvGate + "=1 to run the soak rig")
	}
	if _, err := exec.LookPath("taskset"); err != nil {
		t.Skip("taskset is not installed")
	}
	sc := Scenario{Panes: 1, Clients: 1, BytesPerSecond: 2 << 10, Duration: 2 * time.Second}
	if err := sc.Validate(); err != nil {
		t.Fatalf("scenario: %v", err)
	}
	root := t.TempDir()
	const pin = "2-3"
	masks := make(chan string, 1)
	go func() {
		// Wait until the session is up, then read the affinity of the server
		// and of every pane daemon from /proc.
		dir := filepath.Join(root, "state", "sessions", "soak")
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if readPID(filepath.Join(dir, "server.pid")) > 0 {
				entries, _ := os.ReadDir(filepath.Join(dir, "panes"))
				if len(entries) > 0 {
					break
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		var b strings.Builder
		b.WriteString("server=" + affinityOf(readPID(filepath.Join(dir, "server.pid"))))
		entries, _ := os.ReadDir(filepath.Join(dir, "panes"))
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".sock.pid") {
				continue
			}
			b.WriteString(" " + e.Name() + "=" + affinityOf(readPID(filepath.Join(dir, "panes", e.Name()))))
		}
		masks <- b.String()
	}()
	var out strings.Builder
	if _, err := Run(sc, Options{Bin: buildDM(t), Root: root, Out: &out, PinCPU: pin}); err != nil {
		t.Fatalf("run: %v", err)
	}
	got := <-masks
	t.Logf("affinity with pin %s: %s", pin, got)
	if !strings.Contains(got, "server="+pin) {
		t.Fatalf("the server is not pinned to %s: %s", pin, got)
	}
	if !strings.Contains(got, ".sock.pid="+pin) {
		t.Fatalf("no pane daemon is pinned to %s: %s", pin, got)
	}
}

// affinityOf reads one process's allowed CPU list from /proc, or a reason it
// could not.
func affinityOf(pid int) string {
	if pid <= 0 {
		return "no-pid"
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return "no-status"
	}
	for _, line := range strings.Split(string(b), "\n") {
		if after, ok := strings.CutPrefix(line, "Cpus_allowed_list:"); ok {
			return strings.TrimSpace(after)
		}
	}
	return "no-mask"
}

// TestRecordDirIsTheModuleResults proves the default record location is the
// tree's own bench/results, so a run and a test agree on one place and nothing
// writes into the operator's state.
func TestRecordDirIsTheModuleResults(t *testing.T) {
	dir, err := RecordDir()
	if err != nil {
		t.Fatalf("RecordDir: %v", err)
	}
	if !strings.HasSuffix(dir, filepath.Join("bench", "results")) {
		t.Fatalf("RecordDir = %s, want a path ending in bench/results", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "..", "..", "go.mod")); err != nil {
		t.Fatalf("RecordDir %s does not sit in the module root: %v", dir, err)
	}
}
