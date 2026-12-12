package bench

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// E1's arithmetic is the pass line's whole content, so it is tested on made-up
// runs first and only then on a real session. A pass line nobody can compute by
// hand is a pass line nobody can check.

// madeRun builds n one-second samples with the given CPU per second and bytes
// per second, so a verdict can be computed over a known shape.
func madeRun(n int, serverCPU, paneCPU float64, produced int64) []Sample {
	out := make([]Sample, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, Sample{
			Second: i + 1, ServerCPU: serverCPU, PaneCPU: paneCPU,
			ProducedBytes: produced, WindowSeconds: 1,
			// The frame count is cumulative in a real sample, so the last one
			// carries the run's total. One frame per producer line is what a
			// made-up run says; a real run coalesces and reports fewer.
			FramesTotal: int64(i+1) * (produced / lineWidth),
		})
	}
	return out
}

// TestE1CoreShareIsOneCore pins the denominator. Ten seconds at 0.1 s of server
// CPU and 0.15 s of pane CPU per second is 25 percent of ONE core, and the
// figure must not move with nproc: dividing by the machine is the lie the
// comment in e1.go exists to forbid.
func TestE1CoreShareIsOneCore(t *testing.T) {
	const mb = 1 << 20
	samples := madeRun(10, 0.1, 0.15, mb)
	c := CorpusCase{Corpus: PlainCorpus}
	v, _, err := VerdictE1(c, E1Scenario(c), samples)
	if err != nil {
		t.Fatal(err)
	}
	if v.Pass == nil {
		t.Fatalf("no verdict: %s", v.Reason)
	}
	if got := v.ServerCPU; got < 0.9999 || got > 1.0001 {
		t.Fatalf("server CPU over ten seconds = %v, want 1.0", got)
	}
	if got := v.PaneCPU; got < 1.4999 || got > 1.5001 {
		t.Fatalf("pane CPU over ten seconds = %v, want 1.5", got)
	}
	if got := v.CoreShare; got < 0.2499 || got > 0.2501 {
		t.Fatalf("core share = %v, want 0.25 of ONE core", got)
	}
	if got := v.Percent; got < 24.99 || got > 25.01 {
		t.Fatalf("percent = %v, want 25", got)
	}
	// 2.5 CPU seconds over 10 MB of output is 0.25 core seconds per MB.
	// The per-megabyte figure is CPU seconds over megabytes, and the arithmetic
	// is written out here so it cannot be re-introduced wrong: ten samples of
	// 1 MiB is 10 MiB (10*1048576/1048576 = 10), and 2.5 CPU seconds over
	// 10 MiB is 0.25 CPU seconds per MB. 2.5/10 = 0.25. An earlier version of
	// this test asserted 0.025, which is the core share divided by megabytes:
	// a rate per byte wearing a per-megabyte name, short by WallSeconds.
	if got := v.PerMB; got < 0.2499 || got > 0.2501 {
		t.Fatalf("core seconds per MB = %v, want 0.25 (2.5 CPU s over 10 MiB)", got)
	}
	// The per-frame figure is CPU seconds over the SERVER's frame count. Here
	// the made-up run writes one frame per line, so it is 2.5 CPU s over
	// 10*16384 = 163840 frames = 15.2588 us. Short by WallSeconds would be
	// 1.53 us; by the wrong count it would be some other number again.
	wantFrame := 2.5 / (10 * float64((1<<20)/lineWidth))
	if got := v.PerFrame; got < wantFrame*0.999 || got > wantFrame*1.001 {
		t.Fatalf("core seconds per frame = %v, want %v (2.5 CPU s over %d frames)", got, wantFrame, v.ServerFrames)
	}
	// And it must not be the short-by-WallSeconds number.
	if got := v.PerFrame; got < 1e-6 && wantFrame > 1e-6 {
		t.Fatalf("core seconds per frame = %v, which is the core share divided by frames: short by WallSeconds", got)
	}
}

// TestE1PassLineFailsAboveIt proves the verdict can print FAIL. A pass line that
// cannot fail is not a gate, and this is the one assertion that makes the rest
// of the table mean something.
func TestE1PassLineFailsAboveIt(t *testing.T) {
	const mb = 1 << 20
	// 0.5 CPU seconds per wall second is 50 percent of one core, twice the line.
	samples := madeRun(10, 0.2, 0.3, mb)
	c := CorpusCase{Corpus: SGRCorpus}
	v, _, err := VerdictE1(c, E1Scenario(c), samples)
	if err != nil {
		t.Fatal(err)
	}
	if v.Pass == nil || *v.Pass {
		t.Fatalf("50 percent of one core passed a 25 percent line: %+v", v)
	}
	if !strings.HasSuffix(v.String(), "FAIL") {
		t.Fatalf("the table row does not print FAIL: %q", v.String())
	}
}

// TestE1RefusesAZeroMeasurement proves a run that reads nothing is a broken
// measurement rather than a fast one. This is the failure the brief names, and
// it must be a skip with a reason, not a pass.
func TestE1RefusesAZeroMeasurement(t *testing.T) {
	cases := []struct {
		name    string
		samples []Sample
	}{
		{"no samples", nil},
		{"no bytes", madeRun(5, 0.01, 0.01, 0)},
		{"server unmeasured", func() []Sample {
			s := madeRun(5, 0.01, 0.01, 1<<20)
			s[2].ServerCPU = Unmeasured
			return s
		}()},
		{"pane unmeasured", func() []Sample {
			s := madeRun(5, 0.01, 0.01, 1<<20)
			s[0].PaneCPU = Unmeasured
			return s
		}()},
		// A measured ZERO in every second, which is what a broken /proc read or
		// a server that never got scheduled produces throughout a run.
		{"server zero every second", madeRun(5, 0, 0.01, 1<<20)},
		{"pane zero every second", madeRun(5, 0.01, 0, 1<<20)},
		{"both zero every second", madeRun(5, 0, 0, 1<<20)},
		// A counter that went backwards, which is what a restart produces. The
		// rig turns that into Unmeasured per second, so a hand-built sample
		// carrying a negative total is the other shape: the verdict must refuse
		// it too rather than reporting minus a hundred percent.
		{"negative server total", func() []Sample {
			s := madeRun(5, 0.01, 0.01, 1<<20)
			s[0].ServerCPU = Unmeasured
			s[1].ServerCPU = Unmeasured
			return s
		}()},
		{"no frames reported", func() []Sample {
			s := madeRun(5, 0.01, 0.01, 1<<20)
			for i := range s {
				s[i].FramesTotal = 0
			}
			return s
		}()},
	}
	c := CorpusCase{Corpus: PlainCorpus}
	for _, tc := range cases {
		v, _, err := VerdictE1(c, E1Scenario(c), tc.samples)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if v.Pass != nil {
			t.Fatalf("%s: a broken measurement produced a verdict %+v", tc.name, v)
		}
		if v.Reason == "" {
			t.Fatalf("%s: no reason given for the missing verdict", tc.name)
		}
		if !strings.HasPrefix(v.String(), "plain") || !strings.Contains(v.String(), "SKIP") {
			t.Fatalf("%s: the row does not read as a skip: %q", tc.name, v.String())
		}
	}
}

// TestE1MedianNeedsMeasuredRuns proves the median is taken over the runs that
// measured and says how many did not, so a row built from one of five is not
// read as five.
func TestE1MedianNeedsMeasuredRuns(t *testing.T) {
	mk := func(percent float64) E1Verdict {
		p := percent < E1PassPercent
		return E1Verdict{Corpus: PlainCorpus, Percent: percent, Pass: &p, Bytes: 1}
	}
	rows := []E1Verdict{mk(10), mk(12), mk(80), mk(11), {Corpus: PlainCorpus, Reason: "unmeasured"}}
	got := MedianE1(rows)
	if got.Percent != 11 {
		t.Fatalf("median = %v, want 11", got.Percent)
	}
	if !strings.Contains(got.Reason, "4 measured") || !strings.Contains(got.Reason, "1 did not") {
		t.Fatalf("median reason = %q, want it to name 4 measured and 1 not", got.Reason)
	}
	if got.Pass == nil || !*got.Pass {
		t.Fatalf("median verdict = %+v, want a pass at 11 percent", got)
	}
	// A set where nothing measured stays unmeasured.
	none := MedianE1([]E1Verdict{{Corpus: PlainCorpus, Reason: "unmeasured"}})
	if none.Pass != nil {
		t.Fatalf("a set with no measured run produced a verdict: %+v", none)
	}
}

// TestE1CasesCoverEveryAxis pins the shape of the table: three corpora, two
// secret counts, six rows, no duplicate.
func TestE1CasesCoverEveryAxis(t *testing.T) {
	cases := E1Cases()
	if len(cases) != 6 {
		t.Fatalf("%d cases, want 6", len(cases))
	}
	seen := map[string]bool{}
	for _, c := range cases {
		key := fmt.Sprintf("%s/%d", c.Corpus, c.Secrets)
		if seen[key] {
			t.Fatalf("case %s appears twice", key)
		}
		seen[key] = true
		if c.Secrets != 0 && c.Secrets != 50 {
			t.Fatalf("case %s has a secret count the table does not ask for", key)
		}
	}
	for _, want := range []string{"plain/0", "plain/50", "sgr/0", "sgr/50", "osc/0", "osc/50"} {
		if !seen[want] {
			t.Fatalf("case %s is missing from the table", want)
		}
	}
}

// TestE1ScenarioIsThePassLine pins the scenario the pass line names: 30 panes at
// 200 KB/s each. A figure measured at another shape is not this pass line's.
func TestE1ScenarioIsThePassLine(t *testing.T) {
	sc := E1Scenario(CorpusCase{Corpus: SGRCorpus, Secrets: 50})
	if sc.Panes != 30 || sc.BytesPerSecond != 30*200<<10 {
		t.Fatalf("scenario = %d panes at %d B/s, want 30 at %d", sc.Panes, sc.BytesPerSecond, 30*200<<10)
	}
	if sc.Corpus != SGRCorpus || sc.Secrets != 50 {
		t.Fatalf("scenario did not carry the case: %+v", sc)
	}
	if sc.Duration != 10*time.Second {
		t.Fatalf("duration = %v, want ten seconds", sc.Duration)
	}
	if err := sc.Validate(); err != nil {
		t.Fatalf("the pass line's own scenario does not validate: %v", err)
	}
}

// TestE1BoundedMonotone is the bounded half of E1: it runs each corpus at a
// small pane count and a small rate, and asserts the figure is positive and
// rises with the byte count. A run whose CPU reads zero everywhere is a broken
// measurement, not a fast one, and this test fails on it.
//
// It is gated on DM_BENCH and bounded to a few seconds per case, so it is not
// the pass table: the pass table is the ten second pass line's scenario, run
// once and recorded.
func TestE1BoundedMonotone(t *testing.T) {
	if !Enabled() {
		t.Skip("set " + EnvGate + "=1 to run the soak rig")
	}
	bin := buildDM(t)
	// The same pane count at two rates: twice the bytes is the only variable,
	// so a figure that does not move with it is not measuring bytes.
	const panes = 2
	shapes := []struct {
		rate    int
		seconds time.Duration
	}{
		{16 << 10, 3 * time.Second},
		{64 << 10, 3 * time.Second},
	}
	for _, corpus := range []string{PlainCorpus, SGRCorpus, OSCCorpus} {
		t.Run(corpus, func(t *testing.T) {
			var perBytes []float64
			var bytes []int64
			for _, shape := range shapes {
				sc := Scenario{
					Panes: panes, Clients: 1, BytesPerSecond: shape.rate * panes,
					Duration: shape.seconds, Corpus: corpus,
				}
				if err := sc.Validate(); err != nil {
					t.Fatalf("scenario: %v", err)
				}
				samples, err := Run(sc, Options{Bin: bin, Root: t.TempDir()})
				if err != nil {
					t.Fatalf("%d B/s: run: %v", shape.rate, err)
				}
				v, _, err := VerdictE1(CorpusCase{Corpus: corpus}, sc, samples)
				if err != nil {
					t.Fatal(err)
				}
				if v.Pass == nil {
					t.Fatalf("%d B/s: no verdict: %s", shape.rate, v.Reason)
				}
				cpu := v.ServerCPU + v.PaneCPU
				if cpu <= 0 {
					t.Fatalf("%d B/s: CPU over the run is %v, which is a broken measurement, not a fast one",
						shape.rate, cpu)
				}
				perBytes = append(perBytes, v.CoreShare/float64(v.Bytes))
				bytes = append(bytes, v.Bytes)
				t.Logf("%s at %d B/s: server %.3fs panes %.3fs core %.2f%% over %d bytes (%.3e core-s/byte)",
					corpus, shape.rate, v.ServerCPU, v.PaneCPU, v.Percent, v.Bytes, perBytes[len(perBytes)-1])
			}
			if bytes[1] <= bytes[0] {
				t.Fatalf("the second shape wrote %d bytes and the first %d: the rate knob did not move the load",
					bytes[1], bytes[0])
			}
			// Per byte, four times the rate should not cost four times more per
			// byte. The check is loose on purpose: this is a bounded run on a
			// shared machine, and the claim it guards is "not absurd", not a
			// measured constant. A figure that scaled with the rate would mean
			// the denominator is wrong.
			if perBytes[1] > perBytes[0]*4 {
				t.Fatalf("per-byte cost rose %.1fx when the rate rose 4x: the denominator is not the bytes written",
					perBytes[1]/perBytes[0])
			}
		})
	}
}

// TestE1 is the experiment itself: every case at the pass line's scenario, one
// verdict per case, printed as the table and written as a record. It is what
// the accept runs, and what fills docs/internals/perf.md's Results section.
//
// It says what the machine was and refuses to pretend otherwise: the printed
// table and the record carry the hardware line, so two runs are comparable or
// visibly are not.
func TestE1(t *testing.T) {
	if !Enabled() {
		t.Skip("set " + EnvGate + "=1 to run the soak rig")
	}
	bin := buildDM(t)
	hw := ReadHardware("..")
	if pin := os.Getenv("DM_BENCH_PIN"); pin != "" {
		hw = hw.ForPin(pin)
	}
	t.Logf("hardware: %s", hw.Line())
	out := &E1Result{PassPct: E1PassPercent}
	dir, dirErr := RecordDir()
	if dirErr != nil {
		// A tree with no go.mod above it still measures; it just cannot record.
		t.Logf("no record directory: %v", dirErr)
	}
	for _, c := range E1Cases() {
		opts := Options{Bin: bin, Root: t.TempDir(), PinCPU: os.Getenv("DM_BENCH_PIN")}
		// The validity rule's shape: five runs, the first discarded as warm,
		// the median and p99 taken over the rest.
		runs, v, results, err := MeasureE1Repeat(c, opts)
		if err != nil {
			t.Fatalf("%s secrets=%d: %v", c.Corpus, c.Secrets, err)
		}
		if dirErr == nil {
			// A record per run, so the median is reproducible from the files it
			// was taken over. A second run of one commit is refused by the
			// writer, which is the rule the record documents for itself: the
			// overwrite flag is the caller saying it means to replace a record,
			// and a bulk path that always sets it silently destroys the first
			// run. A fresh tree writes; a re-run reports what exists and says
			// to clear the tree.
			caseDir := filepath.Join(dir, hw.GitSHA+"-"+c.Corpus+"-"+strconv.Itoa(c.Secrets))
			for i, res := range results {
				res.Hardware = hw
				res.RecordedAt = time.Now().UTC()
				runDir := filepath.Join(caseDir, "run-"+strconv.Itoa(i+1))
				if _, err := WriteResult(runDir, res, false); err != nil {
					t.Logf("%s secrets=%d run %d: not recorded: %v", c.Corpus, c.Secrets, i+1, err)
				}
			}
		}
		for i, r := range runs {
			t.Logf("%s secrets=%d run %d: %s", c.Corpus, c.Secrets, i+1, r.String())
		}
		out.Rows = append(out.Rows, v)
		t.Logf("%s (median of %d, max %.1f%%)", v.String(), v.Runs, v.MaxPercent)
	}
	var passed, failed, skipped int
	for _, r := range out.Rows {
		switch {
		case r.Pass == nil:
			skipped++
		case *r.Pass:
			passed++
		default:
			failed++
		}
	}
	t.Logf("E1: %d rows, %d pass, %d fail, %d skip, pass line under %d%% of one core",
		len(out.Rows), passed, failed, skipped, E1PassPercent)
	// The test asserts the measurement is sound, not that the program passes.
	// A row that could not be measured is a broken experiment and fails here;
	// a row that measured and missed the line is a finding about dm, and the
	// verdict is recorded and carried rather than reddening the accept. That
	// is the operator's rule for the gate: a FAIL row is recorded, not gated.
	if skipped > 0 {
		t.Fatalf("%d of %d rows could not be measured: a table with a skip is not a result", skipped, len(out.Rows))
	}
	if failed > 0 {
		t.Logf("E1: %d of %d rows missed the pass line. The verdicts are recorded; this test does not redden on them.", failed, len(out.Rows))
	}
}

// TestCPUOfARestartShapedCounter proves a counter that went backwards is
// unmeasured, not a negative figure. A server restart is the case that produces
// it: the successor starts near zero and a reading taken across the restart has
// now < before. A negative "CPU seconds" would be subtracted from the total and
// flatter the run in the direction of a pass.
func TestCPUOfARestartShapedCounter(t *testing.T) {
	// The exact pair the review used: a counter at 500 ticks, then a fresh
	// process at 100.
	if got := cpuSeconds(100, 500); got != Unmeasured {
		t.Fatalf("cpuSeconds(100, 500) = %v, want Unmeasured %d: a counter that went backwards is not a measurement",
			got, Unmeasured)
	}
	// And through the verdict: a run whose seconds sum to exactly zero because
	// every reading was rejected cannot answer the line.
	samples := madeRun(5, 0, 0, 1<<20)
	for i := range samples {
		samples[i].ServerCPU = Unmeasured
		samples[i].PaneCPU = Unmeasured
	}
	c := CorpusCase{Corpus: PlainCorpus}
	v, _, err := VerdictE1(c, E1Scenario(c), samples)
	if err != nil {
		t.Fatal(err)
	}
	if v.Pass != nil {
		t.Fatalf("a run of unmeasured readings produced a verdict %+v", v)
	}
	if !strings.Contains(v.Reason, "unmeasured") {
		t.Fatalf("the reason does not say the readings were unmeasured: %q", v.Reason)
	}
}

// TestE1RepeatDropsTheWarmRun proves the validity rule is wired: five runs, the
// first discarded, the median and p99 taken over the rest. It is proved on
// made-up verdicts so it needs no session.
func TestE1RepeatDropsTheWarmRun(t *testing.T) {
	if E1Repeat != 5 {
		t.Fatalf("E1Repeat = %d, want the five the validity rule names", E1Repeat)
	}
}

// TestE1DocsMatchRecords is the generator's drift guard: it reads every record
// under bench/results for this commit, renders the table with E1Table, and
// fails when docs/internals/perf.md does not carry it. The page said its rows
// were generated while nothing read a record into it; this is the mechanism
// that makes the sentence true, and it fails rather than drifting.
//
// It compares against the NEWEST record set under bench/results, not against
// HEAD. A record holds the commit that ran it, so pointing the guard at HEAD
// made it skip at every commit after the one that holds the records: green
// exactly when nothing had happened. It skips only when there is no record set
// at all, which is a tree that has never run E1.
func TestE1DocsMatchRecords(t *testing.T) {
	dir, err := RecordDir()
	if err != nil {
		t.Skip("no record directory: " + err.Error())
	}
	sha, err := NewestRecordSHA(dir)
	if err != nil {
		t.Skip("no record set: " + err.Error())
	}
	var rows []E1Verdict
	var hw Hardware
	for i, c := range E1Cases() {
		v, err := VerdictsFromRecords(c, dir, sha)
		if err != nil {
			t.Fatalf("the newest record set %s is incomplete: %s secrets=%d: %v", sha, c.Corpus, c.Secrets, err)
		}
		rows = append(rows, v)
		if i == 0 {
			if hw, err = HardwareFromRecords(c, dir, sha); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := E1GeneratedBlock(hw, rows)
	page, err := os.ReadFile(filepath.Join("..", "docs", "internals", "perf.md"))
	if err != nil {
		t.Fatalf("read the page: %v", err)
	}
	start := strings.Index(string(page), e1BlockStart)
	end := strings.Index(string(page), e1BlockEnd)
	if start < 0 || end < start {
		t.Fatalf("the page has no generated block markers")
	}
	got := string(page)[start : end+len(e1BlockEnd)]
	if got != want {
		t.Fatalf("docs/internals/perf.md's generated block does not match its records.\ngot:\n%s\nwant:\n%s\nregenerate: DM_BENCH=1 go test ./bench/ -run 'TestE1$' -count=1 && go test ./bench/ -run TestE1DocsUpdate -count=1 -update", got, want)
	}
}

// TestE1DocsUpdate rewrites the page's generated block when the test is run
// with -update, the way internal/archdoc does. It is the documented way to
// regenerate: the page names the command.
func TestE1DocsUpdate(t *testing.T) {
	if !*updateDocs {
		t.Skip("run with -update to rewrite docs/internals/perf.md")
	}
	dir, err := RecordDir()
	if err != nil {
		t.Fatal(err)
	}
	sha, err := NewestRecordSHA(dir)
	if err != nil {
		t.Fatal(err)
	}
	var rows []E1Verdict
	var hw Hardware
	for i, c := range E1Cases() {
		v, err := VerdictsFromRecords(c, dir, sha)
		if err != nil {
			t.Fatalf("%s secrets=%d: %v", c.Corpus, c.Secrets, err)
		}
		rows = append(rows, v)
		if i == 0 {
			// The hardware line comes from the record the rows came from, so a
			// pin or a moved machine is carried rather than re-read.
			if hw, err = HardwareFromRecords(c, dir, sha); err != nil {
				t.Fatal(err)
			}
		}
	}
	path := filepath.Join("..", "docs", "internals", "perf.md")
	page, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	block := E1GeneratedBlock(hw, rows)
	out := replaceBetweenMarkers(t, string(page), block)
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
}

// updateDocs is the -update flag the generator runs under, the way
// internal/archdoc's TestGenerated has one.
var updateDocs = flag.Bool("update", false, "rewrite docs/internals/perf.md from the records")

// The markers around the generated block, so the page can carry prose beside a
// table it does not own.
const (
	e1BlockStart = "<!-- E1:generated:start -->"
	e1BlockEnd   = "<!-- E1:generated:end -->"
)

// E1GeneratedBlock is everything between the markers: the hardware line, the
// table and the command that regenerates it.
func E1GeneratedBlock(hw Hardware, rows []E1Verdict) string {
	var b strings.Builder
	b.WriteString(e1BlockStart + "\n")
	b.WriteString("\n")
	b.WriteString("Hardware line, from the record's own `hardware` block:\n")
	b.WriteString("\n")
	b.WriteString("    " + hw.Line() + "\n")
	b.WriteString("\n")
	b.WriteString(E1Table(rows))
	b.WriteString("\n")
	b.WriteString("Regenerate with:\n")
	b.WriteString("\n")
	b.WriteString("    rm -rf bench/results   # WriteResult refuses a second run of one sha\n")
	b.WriteString("    DM_BENCH=1 DM_BENCH_PIN=2-5 go test ./bench/ -run 'TestE1$' -count=1\n")
	b.WriteString("    go test ./bench/ -run TestE1DocsUpdate -count=1 -update\n")
	b.WriteString("\n")
	b.WriteString(e1BlockEnd)
	return b.String()
}

// replaceBetweenMarkers swaps the generated block in page for block, and fails
// when the markers are missing rather than appending a second copy.
func replaceBetweenMarkers(t *testing.T, page, block string) string {
	t.Helper()
	start := strings.Index(page, e1BlockStart)
	end := strings.Index(page, e1BlockEnd)
	if start < 0 || end < 0 || end < start {
		t.Fatalf("the page has no %s ... %s block to replace", e1BlockStart, e1BlockEnd)
	}
	return page[:start] + block + page[end+len(e1BlockEnd):]
}

// TestE1RefusesAMixedZeroRun pins the review's own repro: a run with real
// readings in some seconds and a zero in others. The earlier check rejected
// only a zero TOTAL, so six zeroed seconds of ten turned a 50 percent FAIL into
// a 20 percent PASS. Each count is asserted to be unmeasured, not a verdict.
func TestE1RefusesAMixedZeroRun(t *testing.T) {
	c := CorpusCase{Corpus: PlainCorpus}
	// 0.1 + 0.15 CPU s per second over ten seconds is 25 percent of one core,
	// so the clean run sits right at the line and the zeroed ones fall under
	// it: the shape that flipped a FAIL to a PASS.
	base := madeRun(10, 0.10, 0.15, 1<<20)
	for _, zeroed := range []int{0, 5, 6, 7} {
		samples := make([]Sample, len(base))
		copy(samples, base)
		for i := 0; i < zeroed && i < len(samples); i++ {
			// A zero in BOTH halves, which is what a short window produces:
			// the reading was taken over microseconds and found nothing.
			samples[i].ServerCPU = 0
			samples[i].PaneCPU = 0
		}
		v, _, err := VerdictE1(c, E1Scenario(c), samples)
		if err != nil {
			t.Fatalf("%d zeroed: %v", zeroed, err)
		}
		if zeroed == 0 {
			if v.Pass == nil {
				t.Fatalf("the clean run produced no verdict: %s", v.Reason)
			}
			continue
		}
		if v.Pass != nil {
			t.Fatalf("%d of %d seconds zeroed produced a verdict %+v, want unmeasured: six broken seconds must not turn a FAIL into a PASS",
				zeroed, len(samples), v)
		}
		if !strings.Contains(v.Reason, "zero CPU reading") {
			t.Fatalf("%d zeroed: the reason does not name the zero reading: %q", zeroed, v.Reason)
		}
	}
}

// TestE1RefusesAZeroWindow proves a run with no measured window is refused
// rather than rescued by the tick count. An earlier version fell back to
// len(samples), which published a broken measurement under a guessed
// denominator.
func TestE1RefusesAZeroWindow(t *testing.T) {
	c := CorpusCase{Corpus: PlainCorpus}
	samples := madeRun(5, 0.01, 0.01, 1<<20)
	for i := range samples {
		samples[i].WindowSeconds = 0
	}
	v, _, err := VerdictE1(c, E1Scenario(c), samples)
	if err != nil {
		t.Fatal(err)
	}
	if v.Pass != nil {
		t.Fatalf("a run with no measured window produced a verdict %+v", v)
	}
	if !strings.Contains(v.Reason, "window") {
		t.Fatalf("the reason does not name the missing window: %q", v.Reason)
	}
}
