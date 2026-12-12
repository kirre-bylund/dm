package bench

// E1 is the per-byte cost of a pane. It is the first experiment and it sets the
// shape the rest copy: one scenario, one figure, one pass line, and a record
// that carries the machine the figure came from.
//
// The pass line, from the draft and from docs/internals/perf.md: 30 panes at
// 200 KB/s each hold under 25 percent of one core. The figure is a share of ONE
// core, never of the machine. The arithmetic, spelled out because nproc is 16
// here and "25 percent" reading as 25 percent of 16 cores is how a pass line
// becomes a lie:
//
//	coreShare = (server CPU seconds + pane daemon CPU seconds) / wall seconds
//
// A run that spends 0.25 s of CPU per wall second is 25 percent of one core. A
// run that spends 4.0 s of CPU per wall second is 400 percent, which is four
// cores, and would be reported as 25 percent only by dividing by nproc. That
// division is what this file refuses to do.
//
// The denominator of the per-byte figure is what the producers wrote, summed
// from their own status files: the pane's cost per byte of program output, not
// per byte the server forwarded and not per line the producer fabricated.
//
// What the figure is: server CPU plus pane daemon CPU. What it is NOT: the
// producer's own CPU is excluded, and so are the rig's clients and the kernel's
// socket work. The producer is a real process the rig started and it does a
// write syscall and a JSON status row per line, so the machine cost of the
// scenario is higher than this figure by roughly the producer's share. The
// figure is named precisely so that omission is visible rather than argued:
// it answers "what does a pane cost", not "what does this host spend".

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// E1PassPercent is the pass line: CPU seconds per wall second, times 100. It is
// a share of one core.
const E1PassPercent = 25

// CorpusCase is one row of E1: a corpus and a secret count, which are its two
// independent variables.
type CorpusCase struct {
	Corpus  string
	Secrets int
}

// E1Cases is every row E1 runs. Three corpora, because the plain corpus
// allocates nothing and an SGR heavy program costs a pane about one allocation
// per 1.4 bytes of output, so a plain-only figure would hide the cost that
// matters. Two secret counts, because scrubbing is linear in the needle count
// and one count cannot show a slope.
func E1Cases() []CorpusCase {
	var out []CorpusCase
	for _, corpus := range []string{PlainCorpus, SGRCorpus, OSCCorpus} {
		for _, secrets := range []int{0, 50} {
			out = append(out, CorpusCase{Corpus: corpus, Secrets: secrets})
		}
	}
	return out
}

// E1Scenario is the pass line's scenario: 30 panes at 200 KB/s each.
func E1Scenario(c CorpusCase) Scenario {
	const perPane = 200 << 10
	return Scenario{
		Panes:          30,
		Clients:        1,
		BytesPerSecond: perPane * 30,
		Duration:       10 * time.Second,
		Corpus:         c.Corpus,
		Secrets:        c.Secrets,
	}
}

// E1Verdict is one row's outcome: the figure, the byte total it divides, and a
// pass or a fail against the line. Pass is a pointer so a row nobody could
// measure is neither a pass nor a fail, and an absent verdict cannot read as a
// pass.
type E1Verdict struct {
	Corpus  string `json:"corpus"`
	Secrets int    `json:"secrets"`
	// ServerCPU and PaneCPU are CPU seconds summed over the run, as the rig
	// read them from /proc per second.
	ServerCPU float64 `json:"serverCpuSeconds"`
	PaneCPU   float64 `json:"paneCpuSeconds"`
	// WallSeconds is the run's own length, so the core share divides by the
	// time the CPU was spent over rather than by the sample count.
	WallSeconds float64 `json:"wallSeconds"`
	// CoreShare is CPU seconds per wall second: the share of ONE core. Percent
	// is that times 100.
	CoreShare float64 `json:"coreShare"`
	Percent   float64 `json:"percent"`
	// Bytes is what the producers wrote, from their own status files, and
	// PerMB is the core share expressed per megabyte of it.
	Bytes int64   `json:"bytes"`
	PerMB float64 `json:"coreSecondsPerMB"`
	// ProducerLines is how many lines the producers wrote, and ServerFrames is
	// how many bytes frames the server's writers put on the socket. They are
	// not equal: at the pass line the server coalesces about two lines per
	// frame, so a cost expressed per line and a cost expressed per frame
	// differ by that ratio. Both are recorded, and PerFrame divides by the
	// server's own count, because the server's cost is per frame it wrote.
	ProducerLines int64   `json:"producerLines"`
	ServerFrames  int64   `json:"serverFrames"`
	LineToFrame   float64 `json:"lineToFrame"`
	// PerFrame is the CPU seconds one server frame cost. The E1 figure is
	// dominated by this rather than by Bytes: the producer flushes per line,
	// so 30 panes at 200 KB/s is 96000 lines a second and about half that many
	// frames.
	PerFrame float64 `json:"cpuSecondsPerFrame"`
	Pass     *bool   `json:"pass"`
	// Runs is how many measured runs the median was taken over, and MaxPercent
	// is the largest core share among them. It is named Max and not p99
	// deliberately: with four runs there is no p99 to compute, and a field
	// labelled p99 that holds the maximum is a statistic claiming a resolution
	// the sample cannot support.
	Runs       int     `json:"runs"`
	MaxPercent float64 `json:"maxPercent"`
	// FloorReadings is how many per-second CPU readings over the run sat below
	// one clock tick. A run whose total is mostly floors publishes a figure at
	// the measurement's resolution rather than an exact one, and this count is
	// what says so.
	FloorReadings int `json:"floorReadings"`
	// Reason says why a row could not be measured, or how the median was
	// reduced. Empty on a clean run.
	Reason string `json:"reason,omitempty"`
}

// E1Result is the whole experiment: one verdict per case and the record they
// came from, so a table and a file carry one shape.
type E1Result struct {
	Result  Result      `json:"result"`
	Rows    []E1Verdict `json:"rows"`
	PassPct float64     `json:"passPercent"`
}

// MeasureE1 runs one case at the pass line's scenario and returns its verdict.
// It refuses to answer on a run that measured nothing: a zero CPU figure on a
// run that delivered bytes is a broken measurement, and reporting it as a pass
// is the failure this whole plan exists to prevent.
func MeasureE1(c CorpusCase, opts Options) (E1Verdict, Result, error) {
	sc := E1Scenario(c)
	if err := sc.Validate(); err != nil {
		return E1Verdict{}, Result{}, err
	}
	samples, err := Run(sc, opts)
	if err != nil {
		return E1Verdict{}, Result{}, err
	}
	return VerdictE1(c, sc, samples)
}

// VerdictE1 turns one finished run's samples into its verdict. It is separate
// from MeasureE1 so the arithmetic is testable on a made-up run, and so a
// verdict can be recomputed from a record without booting a session.
func VerdictE1(c CorpusCase, sc Scenario, samples []Sample) (E1Verdict, Result, error) {
	v := E1Verdict{Corpus: c.Corpus, Secrets: c.Secrets}
	if len(samples) == 0 {
		v.Reason = "the run emitted no samples"
		return v, Result{}, nil
	}
	unmeasured := 0
	// A second where the producers wrote nothing is NOT evidence about the
	// program's cost, in either direction. It is counted and left out of the
	// arithmetic: it must not raise the share (the run was idle, not busy) and
	// it must not lower it (an idle second is not a cheap second of work). The
	// published figure is then the cost over the seconds the program actually
	// produced output in.
	noEvidence := 0
	for _, s := range samples {
		// Under the invariant in bench/rig.go: a reading is valid when the
		// process answered /proc at both ends of the window, and a zero from a
		// live process below one tick is a valid zero at the floor. Only
		// Unmeasured is broken.
		if s.ServerCPU == Unmeasured {
			unmeasured++
		}
		if s.PaneCPU == Unmeasured {
			unmeasured++
		}
		if s.ProducedBytes <= 0 {
			noEvidence++
			continue
		}
		if s.ServerCPU != Unmeasured {
			v.ServerCPU += s.ServerCPU
		}
		if s.PaneCPU != Unmeasured {
			v.PaneCPU += s.PaneCPU
		}
		v.FloorReadings += s.FloorReadings
		v.Bytes += s.ProducedBytes
		// The server frame count is cumulative in the sample, so the last one
		// is the run's total. A newer base that does not answer stats leaves
		// it zero, and the verdict then says so instead of dividing by it.
		if s.FramesTotal > v.ServerFrames {
			v.ServerFrames = s.FramesTotal
		}
		// The measured window is the span the CPU readings cover, which is
		// longer than the tick count: each tick overshoots by a few
		// milliseconds. Summing it makes the divisor the time actually spent,
		// not the time asked for.
		v.WallSeconds += s.WindowSeconds
	}
	// A window of zero is not a run of no duration: it is a rig that failed to
	// record one, and dividing by the tick count in its place would rescue a
	// broken measurement and publish it under a guessed denominator. It is
	// refused rather than guessed at.
	if v.WallSeconds <= 0 {
		v.Reason = "no measured window over the run: the samples carry no window, so the core share has no honest denominator"
		return v, Result{}, nil
	}
	if unmeasured > 0 {
		// A run with any unmeasured second cannot answer the pass line: the
		// figure would be a sum over part of the run and read as the whole.
		v.Reason = fmt.Sprintf("%d CPU readings were unmeasured over the run", unmeasured)
		return v, Result{}, nil
	}
	// A zero CPU total is not refused. Under the invariant a run of live
	// processes that each spent under a tick is a valid measurement of a
	// sub-tick cost, and refusing it made the pass line unanswerable at exactly
	// the cheap end where a reader wants the floor. What is refused is a run
	// that produced no bytes at all: there is nothing for a per-byte figure to
	// be about, and that is a different fact from "the cost was zero".
	if v.Bytes <= 0 {
		v.Reason = "the producers wrote no bytes in any second, so there is no per-byte figure and no evidence to measure"
		return v, Result{}, nil
	}
	if v.ServerFrames <= 0 {
		v.Reason = "the server reported no written frames, so there is no per-frame figure"
		return v, Result{}, nil
	}
	// CoreShare is CPU seconds per wall second: the share of ONE core. It is
	// never divided by nproc.
	v.CoreShare = (v.ServerCPU + v.PaneCPU) / v.WallSeconds
	if v.CoreShare < 0 {
		// A negative share is a counter that went backwards or a window that
		// closed before it opened: the rig's own arithmetic, not the program.
		// A zero share is not this case; it is a valid floor run and it
		// publishes as 0 percent with its floor count beside it.
		v.Reason = fmt.Sprintf("a negative core share %.4f from %.3f CPU s over %.3f wall s", v.CoreShare, v.ServerCPU+v.PaneCPU, v.WallSeconds)
		return v, Result{}, nil
	}
	v.Percent = v.CoreShare * 100
	// PerMB is CPU seconds per megabyte: the total CPU divided by the megabytes
	// the run wrote. It is NOT the core share divided by megabytes, which would
	// be a CPU-seconds-per-byte-per-second rate wearing a per-megabyte name.
	v.PerMB = (v.ServerCPU + v.PaneCPU) / (float64(v.Bytes) / (1 << 20))
	// PerFrame is CPU seconds per server frame, and it divides the CPU total by
	// the server's own frame count, not by the core share and not by the
	// producer's line count. Dividing the core share would leave it short by
	// WallSeconds; dividing the line count would charge each frame for two.
	v.ProducerLines = v.Bytes / lineWidth
	if v.ServerFrames > 0 {
		v.PerFrame = (v.ServerCPU + v.PaneCPU) / float64(v.ServerFrames)
	}
	if v.ProducerLines > 0 {
		v.LineToFrame = float64(v.ProducerLines) / float64(v.ServerFrames)
	}
	pass := v.Percent < E1PassPercent
	v.Pass = &pass
	v.Runs = 1
	v.MaxPercent = v.Percent
	// A run measured mostly at the floor is a valid verdict at the measurement's
	// resolution, and it says so. The figure is not refused and it is not
	// presented as exact.
	if v.FloorReadings > 0 && v.FloorReadings >= len(samples) {
		v.Reason = fmt.Sprintf("at the measurement floor: %d of %d samples had a CPU reading under one %.0f ms tick, so the share is a bound, not an exact figure",
			v.FloorReadings, len(samples)*2, ReadFloorSeconds*1000)
	}
	return v, Result{Scenario: sc, Samples: samples}, nil
}

// E1Measured reports whether the row carries a verdict at all.
func (v E1Verdict) E1Measured() bool { return v.Pass != nil }

// String is one table row: the corpus, the secret count, both CPU halves, the
// core share, the byte total and the verdict. A row with no verdict prints its
// reason, never a blank and never a zero.
func (v E1Verdict) String() string {
	verdict := "SKIP"
	if v.Pass != nil {
		verdict = "FAIL"
		if *v.Pass {
			verdict = "PASS"
		}
	}
	if v.Reason != "" && v.Pass == nil {
		return fmt.Sprintf("%-6s secrets=%-3d %-4s %s", v.Corpus, v.Secrets, verdict, v.Reason)
	}
	return fmt.Sprintf("%-6s secrets=%-3d server=%6.3fs panes=%6.3fs core=%.1f%% frames=%7d %.2fus/frame %-4s",
		v.Corpus, v.Secrets, v.ServerCPU, v.PaneCPU, v.Percent, v.ServerFrames, v.PerFrame*1e6, verdict)
}

// MedianE1 reduces several runs of one case to the median by core share, which
// is the figure the validity rules ask for: warm once, measure five, report the
// median. A row that failed to measure in any run is not medianed into one that
// did.
func MedianE1(rows []E1Verdict) E1Verdict {
	if len(rows) == 0 {
		return E1Verdict{Reason: "no runs"}
	}
	measured := make([]E1Verdict, 0, len(rows))
	skipped := 0
	for _, r := range rows {
		if r.Pass == nil {
			skipped++
			continue
		}
		measured = append(measured, r)
	}
	if len(measured) == 0 {
		out := rows[0]
		out.Reason = fmt.Sprintf("all %d runs failed to measure: %s", len(rows), rows[0].Reason)
		return out
	}
	sort.Slice(measured, func(i, j int) bool { return measured[i].Percent < measured[j].Percent })
	// The lower median on an even count: the run closest to the middle from
	// below, so a row is always one a run actually produced rather than an
	// average of two.
	out := measured[(len(measured)-1)/2]
	pass := out.Percent < E1PassPercent
	out.Pass = &pass
	out.Runs = len(measured)
	// The maximum core share across the runs, so a median that looks fine
	// cannot hide one slow run. With one run it is that run.
	out.MaxPercent = measured[len(measured)-1].Percent
	// The published reason always carries the run count, so a row never stands
	// as a bare number a reader has to take on trust: how many runs the median
	// was taken over, and how many did not measure, are on every reduced row.
	if skipped > 0 {
		out.Reason = fmt.Sprintf("median of %d measured runs; %d did not measure", len(measured), skipped)
	} else {
		out.Reason = fmt.Sprintf("median of %d measured runs", len(measured))
	}
	return out
}

// E1Repeat is the validity rule's shape: warm once, measure several times,
// report the median and the maximum. The first run is discarded as the warm one.
const E1Repeat = 5

// MeasureE1Repeat runs one case E1Repeat times and reduces the runs after the
// first. It returns every run's verdict, so a record can carry what the median
// was taken over, and the reduced row the table prints.
func MeasureE1Repeat(c CorpusCase, opts Options) ([]E1Verdict, E1Verdict, []Result, error) {
	runs := make([]E1Verdict, 0, E1Repeat)
	results := make([]Result, 0, E1Repeat)
	for i := 0; i < E1Repeat; i++ {
		// Each run owns a fresh root. Reusing one across five runs lets the
		// producers append to the same status files, so the next run's
		// baseline read grows with everything the earlier runs wrote: by run
		// five that read cost 1.4 seconds and the first sample's window
		// collapsed to half a millisecond. A run measured in a tree another run
		// has already filled is not the run the scenario describes.
		runOpts := opts
		if opts.Root != "" {
			runOpts.Root = filepath.Join(opts.Root, "run-"+strconv.Itoa(i+1))
		}
		v, res, err := MeasureE1(c, runOpts)
		if err != nil {
			return runs, E1Verdict{}, results, err
		}
		runs = append(runs, v)
		results = append(results, res)
	}
	measured := runs
	if len(measured) > 1 {
		measured = measured[1:]
	}
	return runs, MedianE1(measured), results, nil
}

// E1Table renders the markdown table docs/internals/perf.md carries, from the
// reduced rows a run or a set of records produced. It is the one source of the
// table: the page's rows are written by TestE1DocsMatchRecords from a record, so
// the table cannot drift from what was measured.
//
// The header names each column's unit. A column whose unit is not on the header
// is how "us/frame" came to mean seconds-per-frame-per-second in an earlier
// version of this file.
func E1Table(rows []E1Verdict) string {
	var b strings.Builder
	// The runs and floor columns are the invariant made visible: how many runs
	// the median was taken over, and how many readings sat under one clock tick.
	// A row whose figure rests on floors says so on its face rather than in a
	// log line, and a row built from fewer runs than the median needs is a
	// number a reader can see is thin.
	b.WriteString("| corpus | secrets | runs | floor readings | server CPU | pane CPU | core share | server frames | lines/frame | us/frame | verdict |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, v := range rows {
		verdict := "SKIP"
		if v.Pass != nil {
			verdict = "FAIL"
			if *v.Pass {
				verdict = "PASS"
			}
		}
		if v.Pass == nil {
			fmt.Fprintf(&b, "| %s | %d | - | - | - | - | - | - | - | - | %s: %s |\n",
				v.Corpus, v.Secrets, verdict, v.Reason)
			continue
		}
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %.3f s | %.3f s | %.1f%% | %d | %.2f | %.2f | %s |\n",
			v.Corpus, v.Secrets, v.Runs, v.FloorReadings, v.ServerCPU, v.PaneCPU, v.Percent,
			v.ServerFrames, v.LineToFrame, v.PerFrame*1e6, verdict)
	}
	return b.String()
}

// E1RecordsDir is where one case's runs live under a results directory: one
// subdirectory per run, each holding the record named for its sha.
func E1RecordsDir(resultsDir, sha string, c CorpusCase) string {
	return filepath.Join(resultsDir, fmt.Sprintf("%s-%s-%d", sha, c.Corpus, c.Secrets))
}

// HardwareFromRecords reads the hardware line out of the first record under one
// case's directory. The page's hardware line must come from the record the rows
// came from, not from a fresh read of the host: a pin, or a machine that moved,
// lives in the record and nowhere else.
func HardwareFromRecords(c CorpusCase, resultsDir, sha string) (Hardware, error) {
	base := E1RecordsDir(resultsDir, sha, c)
	entries, err := os.ReadDir(base)
	if err != nil {
		return Hardware{}, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return Hardware{}, fmt.Errorf("bench: no runs under %s", base)
	}
	res, err := ReadResult(filepath.Join(base, names[0], sha+".json"))
	if err != nil {
		return Hardware{}, err
	}
	return res.Hardware, nil
}

// VerdictsFromRecords reads every run under one case's directory and reduces
// them the way a live run does: the first is warm and dropped, the rest are
// medianed. It is what makes the doc's table reproducible from the files rather
// than from a re-run.
func VerdictsFromRecords(c CorpusCase, resultsDir, sha string) (E1Verdict, error) {
	base := E1RecordsDir(resultsDir, sha, c)
	entries, err := os.ReadDir(base)
	if err != nil {
		return E1Verdict{}, err
	}
	var runs []E1Verdict
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		path := filepath.Join(base, name, sha+".json")
		res, err := ReadResult(path)
		if err != nil {
			return E1Verdict{}, err
		}
		v, _, err := VerdictE1(c, res.Scenario, res.Samples)
		if err != nil {
			return E1Verdict{}, err
		}
		runs = append(runs, v)
	}
	if len(runs) == 0 {
		return E1Verdict{}, fmt.Errorf("bench: no runs under %s", base)
	}
	measured := runs
	if len(measured) > 1 {
		measured = measured[1:]
	}
	return MedianE1(measured), nil
}

// NewestRecordSHA is the sha the newest E1 record set under dir is named for.
// It is not HEAD: a record holds the commit that ran it, and every commit after
// that one would otherwise make a drift guard skip. The newest set is the one
// the page was last generated from, and the guard must compare against that.
//
// "Newest" is the lexically largest sha among the record directories' names,
// which for git shas of the same length is not chronological. The distinction
// does not matter here: what the guard needs is a set that exists in full, and
// the selector prefers a sha that has all six cases over one that has fewer.
func NewestRecordSHA(resultsDir string) (string, error) {
	entries, err := os.ReadDir(resultsDir)
	if err != nil {
		return "", err
	}
	// caseCount counts the cases each sha has a directory for, so a half-written
	// run cannot win.
	caseCount := map[string]int{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// A directory is named <sha>-<corpus>-<secrets> or, from an older
		// layout, just <sha>. Both are accepted.
		name := e.Name()
		if len(name) > 40 {
			caseCount[name[:40]]++
		}
	}
	best, bestCount := "", 0
	for sha, n := range caseCount {
		if n > bestCount || (n == bestCount && sha > best) {
			best, bestCount = sha, n
		}
	}
	if best == "" || bestCount == 0 {
		return "", fmt.Errorf("bench: no record set under %s", resultsDir)
	}
	return best, nil
}
