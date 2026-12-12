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
	// Runs is how many measured runs the median was taken over, and
	// P99Percent is the largest core share among them. A single run sets Runs
	// to one; a reduced row sets it above one.
	Runs       int     `json:"runs"`
	P99Percent float64 `json:"p99Percent"`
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
	zeros := 0
	for _, s := range samples {
		if s.ServerCPU == Unmeasured {
			unmeasured++
		} else {
			v.ServerCPU += s.ServerCPU
			if s.ServerCPU == 0 {
				zeros++
			}
		}
		if s.PaneCPU == Unmeasured {
			unmeasured++
		} else {
			v.PaneCPU += s.PaneCPU
			if s.PaneCPU == 0 {
				zeros++
			}
		}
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
	if v.WallSeconds <= 0 {
		// A run whose samples carry no window is a base that predates the
		// field. Fall back to the tick count rather than dividing by zero.
		v.WallSeconds = float64(len(samples))
	}
	if unmeasured > 0 {
		// A run with any unmeasured second cannot answer the pass line: the
		// figure would be a sum over part of the run and read as the whole.
		v.Reason = fmt.Sprintf("%d CPU readings were unmeasured over the run", unmeasured)
		return v, Result{}, nil
	}
	if v.Bytes <= 0 {
		v.Reason = "the producers wrote no bytes, so there is no per-byte figure"
		return v, Result{}, nil
	}
	// A measured zero is not a measurement. A server that never got scheduled,
	// or a /proc read that answered zero for a live process, produces exactly
	// the figure the pass line is supposed to catch, and letting it pass is the
	// one failure this experiment exists to prevent. It is rejected with the
	// same weight as a negative: unmeasured, with a reason.
	if v.ServerCPU <= 0 || v.PaneCPU <= 0 {
		v.Reason = fmt.Sprintf("a measured zero: server %.4f s and panes %.4f s over %d zero readings, which is a broken reading rather than a free run",
			v.ServerCPU, v.PaneCPU, zeros)
		return v, Result{}, nil
	}
	if v.ServerFrames <= 0 {
		v.Reason = "the server reported no written frames, so there is no per-frame figure"
		return v, Result{}, nil
	}
	// CoreShare is CPU seconds per wall second: the share of ONE core. It is
	// never divided by nproc.
	v.CoreShare = (v.ServerCPU + v.PaneCPU) / v.WallSeconds
	if v.CoreShare <= 0 {
		// A counter that went backwards, or a window that closed before it
		// opened, is not a measurement.
		v.Reason = fmt.Sprintf("a non-positive core share %.4f from %.3f CPU s over %.3f wall s", v.CoreShare, v.ServerCPU+v.PaneCPU, v.WallSeconds)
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
	v.P99Percent = v.Percent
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
	// The p99 of the core share across the runs, so a median that looks fine
	// cannot hide one slow run. With one run it is that run.
	out.P99Percent = measured[len(measured)-1].Percent
	if skipped > 0 {
		// The median is of the runs that measured; the count says how many did
		// not, so a row built from two of five runs is not read as five.
		out.Reason = fmt.Sprintf("median of %d measured runs; %d did not measure", len(measured), skipped)
	} else {
		out.Reason = ""
	}
	return out
}

// E1Repeat is the validity rule's shape: warm once, measure several times,
// report the median and the p99. The first run is discarded as the warm one.
const E1Repeat = 5

// MeasureE1Repeat runs one case E1Repeat times and reduces the runs after the
// first. It returns every run's verdict, so a record can carry what the median
// was taken over, and the reduced row the table prints.
func MeasureE1Repeat(c CorpusCase, opts Options) ([]E1Verdict, E1Verdict, []Result, error) {
	runs := make([]E1Verdict, 0, E1Repeat)
	results := make([]Result, 0, E1Repeat)
	for i := 0; i < E1Repeat; i++ {
		v, res, err := MeasureE1(c, opts)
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
	b.WriteString("| corpus | secrets | server CPU | pane CPU | core share | server frames | lines/frame | us/frame | verdict |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, v := range rows {
		verdict := "SKIP"
		if v.Pass != nil {
			verdict = "FAIL"
			if *v.Pass {
				verdict = "PASS"
			}
		}
		if v.Pass == nil {
			fmt.Fprintf(&b, "| %s | %d | - | - | - | - | - | - | %s: %s |\n",
				v.Corpus, v.Secrets, verdict, v.Reason)
			continue
		}
		fmt.Fprintf(&b, "| %s | %d | %.3f s | %.3f s | %.1f%% | %d | %.2f | %.2f | %s |\n",
			v.Corpus, v.Secrets, v.ServerCPU, v.PaneCPU, v.Percent,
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
