package bench

// This file is the run's own metadata: the machine it was measured on, the
// program it measured, and the one file a run is written into. It exists so a
// number is comparable to the next one or visibly is not, and so a second run
// of the same commit cannot quietly replace the first.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ResultsDir is where a run's record lands, relative to the module root.
const ResultsDir = "bench/results"

// Hardware is the machine a run was measured on. Every field is read from the
// host rather than chosen; a field the host cannot answer is empty and Missing
// names it with the reason, because a guessed hardware line makes two runs look
// comparable when they are not.
type Hardware struct {
	Nproc     int    `json:"nproc"`
	CPUModel  string `json:"cpuModel"`
	Governor  string `json:"governor"`
	Kernel    string `json:"kernel"`
	GitSHA    string `json:"gitSHA"`
	GoVersion string `json:"goVersion"`
	// Pinned is the CPU list the run was pinned to with taskset, empty when
	// the run was not pinned. It rides the hardware line because pinning only
	// means something beside the machine it was applied to.
	Pinned string `json:"pinned,omitempty"`
	// Missing names every field above the host could not answer, with the
	// reason. A field with an entry here is empty on purpose and never a
	// reading of zero.
	Missing map[string]string `json:"missing,omitempty"`
}

// ReadHardware reads this host's hardware line and the program's identity. git
// commands run in dir, which is the tree being measured, so a worktree reports
// its own commit rather than the checkout it was cut from.
func ReadHardware(dir string) Hardware {
	// The reason map is made before anything can note into it. note is a no-op
	// on a nil map, so a nil here silently dropped the dirty-tree warning and
	// every record named a commit that could not produce it.
	hw := Hardware{Nproc: runtime.NumCPU(), GoVersion: runtime.Version(), Missing: map[string]string{}}
	hw.CPUModel = cpuModel(&hw)
	hw.Governor = firstLineFile(governorPath, &hw, "governor")
	hw.Kernel = firstLineFile(kernelReleasePath, &hw, "kernel")
	hw.GitSHA = gitOutput(dir, &hw, "rev-parse", "HEAD")
	clean := gitOutput(dir, &hw, "status", "--porcelain")
	if clean != "" && hw.GitSHA != "" {
		// A dirty tree is not a commit, and a record that names a sha it does
		// not match is worse than one that says so.
		note(hw.Missing, "gitSHA", "the tree has uncommitted changes, so this is the commit it was cut from, not the program it measured")
	}
	return hw
}

// governorPath is the file the CPU governor is read from. It is one path for
// the whole machine: every core shares the policy file on the kernels dm runs
// on, and cpu0 is the one that always exists.
const governorPath = "/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor"

// kernelReleasePath is the file the kernel release is read from. It is the same
// string uname -r answers, without a process to fork.
const kernelReleasePath = "/proc/sys/kernel/osrelease"

// note records that a field could not be answered.
func note(missing map[string]string, field, reason string) {
	if missing != nil {
		missing[field] = reason
	}
}

// firstLineFile reads a one line file. A file the host does not have leaves the
// field empty and records why, which is the difference between "not measured"
// and "zero".
func firstLineFile(path string, hw *Hardware, field string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		hw.ensureMissing()
		note(hw.Missing, field, err.Error())
		return ""
	}
	return strings.TrimSpace(string(b))
}

// ensureMissing makes the reason map before the first note lands.
func (hw *Hardware) ensureMissing() {
	if hw.Missing == nil {
		hw.Missing = map[string]string{}
	}
}

// cpuModel reads the model name out of /proc/cpuinfo. Every core repeats the
// line, so the first one is the machine.
func cpuModel(hw *Hardware) string {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		hw.ensureMissing()
		note(hw.Missing, "cpuModel", err.Error())
		return ""
	}
	for _, line := range bytes.Split(b, []byte("\n")) {
		key, value, found := bytes.Cut(line, []byte(":"))
		if !found || strings.TrimSpace(string(key)) != "model name" {
			continue
		}
		return strings.TrimSpace(string(value))
	}
	hw.ensureMissing()
	note(hw.Missing, "cpuModel", "/proc/cpuinfo has no model name line")
	return ""
}

// gitOutput runs one git command in dir and returns its trimmed stdout. A
// failure leaves the field empty and records why; a missing git is not a panic
// and not a guess.
func gitOutput(dir string, hw *Hardware, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		hw.ensureMissing()
		note(hw.Missing, "git "+strings.Join(args, " "), err.Error())
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Result is one recorded run: the scenario it ran, the machine it ran on and
// the samples it emitted, one per whole second.
type Result struct {
	Scenario Scenario `json:"scenario"`
	Hardware Hardware `json:"hardware"`
	Samples  []Sample `json:"samples"`
	// RecordedAt is when the record was written, in UTC.
	RecordedAt time.Time `json:"recordedAt"`
}

// ErrRecordExists is the refusal a second write of one sha returns without the
// override. It is a sentinel so a caller can tell a refusal from a write that
// failed.
var ErrRecordExists = errors.New("bench: a record already exists for this commit")

// RecordPath is where one sha's record lands under dir.
func RecordPath(dir, sha string) string {
	return filepath.Join(dir, sha+".json")
}

// WriteResult writes r as one record under dir at 0600, creating dir on
// demand, and returns the path it wrote.
//
// A record for the same sha is refused unless overwrite is set: a second run of
// one commit is a second measurement of the same program, and silently
// replacing the first is how a record stops being a record. The refusal is
// atomic, through a hard link, so two writers racing one sha cannot both win.
//
// The record is named for Hardware.GitSHA, so a dirty tree is recorded under
// the commit it was cut from and Hardware.Missing says the tree moved.
func WriteResult(dir string, r Result, overwrite bool) (string, error) {
	if r.Hardware.GitSHA == "" {
		return "", errors.New("bench: a record needs the git sha it was measured from")
	}
	if r.RecordedAt.IsZero() {
		r.RecordedAt = time.Now().UTC()
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := RecordPath(dir, r.Hardware.GitSHA)
	// The bytes land in a temp file first, so a record is either whole or
	// absent. The temp name carries the pid, so two writers in one second do
	// not collide on it.
	tmp := path + ".tmp" + strconv.Itoa(os.Getpid())
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmp) }()

	if overwrite {
		if err := os.Rename(tmp, path); err != nil {
			return "", err
		}
		return path, nil
	}
	// Link, not rename: the link refuses an existing name atomically, so the
	// check and the write are one step and a racing writer cannot slip between
	// them.
	if err := os.Link(tmp, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("%w: %s", ErrRecordExists, path)
		}
		return "", err
	}
	return path, nil
}

// ReadResult reads one record back.
func ReadResult(path string) (Result, error) {
	var r Result
	b, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("bench: %s is not a record: %w", path, err)
	}
	return r, nil
}

// Pin wraps one command so it and everything it spawns runs on the given CPU
// list. It is the only pinning the rig does to a process it did not start: the
// command is one the rig runs itself, and a child inherits the affinity mask,
// so the server `dm new` spawns is pinned by pinning `dm new`.
//
// An empty cpuList returns cmd untouched, so a scenario that asks for no
// pinning costs nothing and touches nothing.
//
// A cpuList that is asked for and cannot be honoured is an error, not a silent
// unpinned run. The earlier version returned the command untouched when taskset
// was absent, which meant a published row could claim to be pinned while the
// hardware line said otherwise and nothing reddened. A measurement that asked
// for a pin and did not get one is not the measurement it claims to be.
func Pin(cmd *exec.Cmd, cpuList string) (*exec.Cmd, error) {
	if cpuList == "" {
		return cmd, nil
	}
	bin, err := exec.LookPath("taskset")
	if err != nil {
		return nil, fmt.Errorf("bench: pinning to %s was asked for, but taskset is not on PATH: %w", cpuList, err)
	}
	// The command is rewritten in place rather than copied: exec.Cmd carries
	// state from exec.Command, and a copy of that state is a subtle way to
	// lose the environment or the working directory.
	cmd.Path = bin
	cmd.Args = append([]string{bin, "-c", cpuList}, cmd.Args...)
	return cmd, nil
}

// PinPID pins a running process the rig itself started, by pid. It is used for
// a pid the rig learns from its own scratch session, never for a pid it did not
// create: pinning the operator's session would move the machine under the
// person typing in it, which is the one thing the rig must not do.
func PinPID(pid int, cpuList string) error {
	if cpuList == "" {
		return nil
	}
	if pid <= 0 {
		return fmt.Errorf("bench: cannot pin pid %d", pid)
	}
	cmd := exec.Command("taskset", "-pc", cpuList, strconv.Itoa(pid))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("bench: pin pid %d to %s: %w: %s", pid, cpuList, err, stderr.String())
	}
	return nil
}

// Result assembles a finished run's record. hw is passed in rather than read
// here, because the caller knows which tree it is measuring and a rig does not:
// a worktree measures its own commit.
func NewResult(sc Scenario, hw Hardware, samples []Sample) Result {
	return Result{Scenario: sc, Hardware: hw, Samples: samples, RecordedAt: time.Now().UTC()}
}

// HardwareLine is the one line a table prints: the machine, the program and
// whether it was pinned, so two rows are comparable or visibly are not.
func (hw Hardware) Line() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d cores", hw.Nproc)
	if hw.CPUModel != "" {
		fmt.Fprintf(&b, " %s", hw.CPUModel)
	}
	if hw.Governor != "" {
		fmt.Fprintf(&b, " governor=%s", hw.Governor)
	}
	if hw.Kernel != "" {
		fmt.Fprintf(&b, " kernel=%s", hw.Kernel)
	}
	if hw.GitSHA != "" {
		sha := hw.GitSHA
		if len(sha) > 12 {
			sha = sha[:12]
		}
		fmt.Fprintf(&b, " sha=%s", sha)
	}
	if hw.GoVersion != "" {
		fmt.Fprintf(&b, " %s", hw.GoVersion)
	}
	if hw.Pinned != "" {
		fmt.Fprintf(&b, " pinned=%s", hw.Pinned)
	} else {
		b.WriteString(" unpinned")
	}
	if len(hw.Missing) > 0 {
		keys := make([]string, 0, len(hw.Missing))
		for k := range hw.Missing {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "; %s: %s", k, hw.Missing[k])
		}
	}
	return b.String()
}

// ForPin returns hw carrying the CPU list the run is pinned to, so the record
// says what the run was held to rather than only what the machine was.
func (hw Hardware) ForPin(cpuList string) Hardware {
	hw.Pinned = cpuList
	return hw
}

// RecordDir is where a run's record lands: bench/results under the module root
// that holds this package. It is found by walking up from the working directory
// for go.mod, so a test and a hand run from anywhere in the tree agree on one
// place.
func RecordDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, ResultsDir), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("bench: no go.mod above the working directory, so there is no results directory")
		}
		dir = parent
	}
}

// WriteRecord writes r under this tree's bench/results. It is the one call a
// run makes to record itself, and it refuses a second record for the same sha
// unless overwrite is set.
func WriteRecord(r Result, overwrite bool) (string, error) {
	dir, err := RecordDir()
	if err != nil {
		return "", err
	}
	return WriteResult(dir, r, overwrite)
}
