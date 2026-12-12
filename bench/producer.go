package bench

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/term"
)

// ProducerFlag is the argument the rig passes to this package's own binary to
// run a producer instead of a test. A pane runs the rig's binary with it, so a
// rate write is one program and no shell sits in the path.
const ProducerFlag = "soak-produce"

// ProduceMain runs a producer when this process was started as one and reports
// whether it did. A test binary is a program like any other: it takes the flag,
// writes its bytes on stdout for the scenario's duration and exits without
// running a test. A shell script or `yes` under a rate limiter is rejected on
// purpose: a rate is the independent variable here, and a thundering herd
// measures the kernel pipe instead.
func ProduceMain(args []string) (bool, error) {
	for _, a := range args {
		if a == "-"+ProducerFlag || a == "--"+ProducerFlag {
			return true, produceFromFlags(args)
		}
	}
	return false, nil
}

// produceFromFlags parses a producer's command line and runs it.
func produceFromFlags(args []string) error {
	fs := flag.NewFlagSet(ProducerFlag, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	rate := fs.Int(ProducerFlag, 0, "bytes per second")
	out := fs.String("soak-out", "", "status file, one JSON row per line written")
	ns := fs.Int64("soak-ns", 0, "how long to produce, in nanoseconds")
	corpus := fs.String("soak-corpus", PlainCorpus, "byte shape of each line: plain, sgr or osc")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return Produce(os.Stdout, ProduceOpts{
		Rate: *rate, Status: *out, Duration: time.Duration(*ns), Corpus: *corpus,
	})
}

// ProduceOpts is one producer's settings.
type ProduceOpts struct {
	// Rate is bytes per second on stdout, spread evenly over the second.
	Rate int
	// Status is the file the producer appends one row per line to:
	// {"t": ms since start, "bytes": n}. The rig reads it as the produced
	// count, so that number is the producer's own, never the server's.
	Status string
	// Duration is how long to produce. Zero produces until the writer fails.
	Duration time.Duration
	// Corpus is the byte shape of each line: plain, sgr or osc. Empty is
	// plain, so a producer started without the flag writes what it always
	// did. Every corpus fills the line to lineWidth bytes and keeps the
	// stamp where the client reads it.
	Corpus string
}

// Produce writes fixed-width stamped lines to w at opts.Rate bytes per second.
//
// The schedule is absolute, not a sleep per line: line i is due at
// start + i*period, so a late line is caught up instead of pushing every later
// line back. That is what holds the rate to a few percent. A sleep per line
// accumulates the scheduler's overshoot; an absolute schedule does not.
//
// When w is a terminal, Produce puts it in raw mode first. A pane hands its
// program a pty, whose output processing would turn every newline into a CRLF
// and change the byte count the scenario asked for.
//
// Every line is lineWidth bytes whatever the corpus: the filler changes shape,
// the width and the stamp's offset do not.
func Produce(w io.Writer, opts ProduceOpts) error {
	if opts.Rate < lineWidth {
		return fmt.Errorf("bench: producer rate %d is under one %d byte line", opts.Rate, lineWidth)
	}
	shape, ok := corpusShapeFor(opts.Corpus)
	if !ok {
		return fmt.Errorf("bench: producer corpus %q is not one of %q, %q or %q",
			opts.Corpus, PlainCorpus, SGRCorpus, OSCCorpus)
	}
	if room := fillerWidth - len(shape.prefix) - len(shape.suffix); room < 1 {
		return fmt.Errorf("bench: the %q corpus does not fit in a %d byte line", opts.Corpus, lineWidth)
	}
	if f, ok := w.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		if old, err := term.MakeRaw(int(f.Fd())); err == nil {
			defer func() { _ = term.Restore(int(f.Fd()), old) }()
		}
	}
	var status io.Writer
	if opts.Status != "" {
		f, err := os.OpenFile(opts.Status, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		status = f
	}
	out := bufio.NewWriterSize(w, 64*1024)

	linesPerSec := opts.Rate / lineWidth
	period := time.Second / time.Duration(linesPerSec)
	start := time.Now()
	deadline := start.Add(opts.Duration)
	line := make([]byte, lineWidth)
	for i := 0; ; i++ {
		due := start.Add(time.Duration(i) * period)
		if opts.Duration > 0 && due.After(deadline) {
			break
		}
		if wait := time.Until(due); wait > 0 {
			time.Sleep(wait)
		} else if wait < -time.Second {
			// A second behind means the machine cannot hold this rate. Writing
			// the backlog at full speed would measure the catch-up instead of
			// the rate, so the producer reports the failure and stops.
			return fmt.Errorf("bench: producer is %s behind a %d byte per second schedule", -wait, opts.Rate)
		}
		stampWith(line, time.Now(), shape)
		if _, err := out.Write(line); err != nil {
			return err
		}
		if err := out.Flush(); err != nil {
			return err
		}
		if status != nil {
			row, err := json.Marshal(struct {
				T     int64 `json:"t"`
				Bytes int64 `json:"bytes"`
			}{T: time.Since(start).Milliseconds(), Bytes: int64(lineWidth)})
			if err != nil {
				return err
			}
			if _, err := status.Write(append(row, '\n')); err != nil {
				return err
			}
		}
	}
	return out.Flush()
}

// stampLine fills line with the plain corpus: the prefix, this write's
// nanosecond clock as 16 hex bytes and dots, so the line is exactly lineWidth
// bytes. The client reads the 16 bytes back as one big-endian count, which is
// what makes the produce-to-deliver stage measurable without a token on the
// wire.
func stampLine(line []byte, now time.Time) {
	stampWith(line, now, plainShape)
}

// stampWith is stampLine for one corpus shape. The layout is the prefix, the
// stamp and then the corpus: the shape's opening run, a run of payload bytes,
// the shape's closing run, and the newline. The stamp lands after the shared
// prefix in every shape, which is where lineAge reads it.
func stampWith(line []byte, now time.Time, shape corpusShape) {
	n := copy(line, linePrefix)
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], uint64(now.UnixNano()))
	hex.Encode(line[n:n+16], raw[:])
	n += 16
	n += copy(line[n:], shape.prefix)
	// The closing run keeps its room, so the filler never eats it: a line
	// whose suffix was cut short would leave an unterminated escape sequence
	// the pane's OSC filter holds forever.
	end := lineWidth - 1 - len(shape.suffix)
	for ; n < end; n++ {
		line[n] = shape.payload
	}
	copy(line[n:], shape.suffix)
	line[lineWidth-1] = '\n'
}

// corpusShape is one corpus's byte shape: the run of escape sequences that
// opens a line's filler, the one that closes it, and the byte the payload
// between them is made of.
type corpusShape struct {
	prefix  string
	suffix  string
	payload byte
}

// The plain shape is what the producer wrote before it had a corpus: no escape
// byte anywhere, and dots for the filler.
var plainShape = corpusShape{payload: '.'}

// The sgr shape is a realistic run of colour codes: bold coloured text, a
// colour change mid-line and a reset that closes it. An SGR-heavy program is
// what makes vt.Write allocate, so this shape exercises the stage the plain
// corpus skips.
var sgrShape = corpusShape{
	prefix:  "\x1b[1;38;5;203m",
	suffix:  "\x1b[0m\x1b[38;5;42m\x1b[0m",
	payload: 's',
}

// The osc shape is one OSC 8 hyperlink and one window-title sequence per line,
// each terminated with ST. termenv and the pane's own OSC filter both read
// these, and the filter holds a sequence that straddles two reads, so the
// shape survives the stage it is there to exercise.
var oscShape = corpusShape{
	prefix:  "\x1b]0;soak\x1b\\\x1b]8;;http://d\x1b\\",
	suffix:  "\x1b]8;;\x1b\\",
	payload: 'o',
}

// corpusShapes maps a corpus name to its shape. The empty name is plain, the
// same way Scenario.Corpus reads it.
var corpusShapes = map[string]corpusShape{
	"":          plainShape,
	PlainCorpus: plainShape,
	SGRCorpus:   sgrShape,
	OSCCorpus:   oscShape,
}

// corpusShapeFor returns the shape a producer writes for name, and reports
// whether the name is one the producer knows.
func corpusShapeFor(name string) (corpusShape, bool) {
	shape, ok := corpusShapes[name]
	return shape, ok
}

// fillerWidth is the room a corpus shape has for its filler: everything after
// the shared prefix and the 16 byte stamp, up to the newline.
const fillerWidth = lineWidth - len(linePrefix) - 16 - 1
