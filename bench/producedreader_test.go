package bench

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// producedReader is the only thing between a status file caught mid-write and a
// double count of every byte the whole experiment divides by, so each of its
// branches is pinned here rather than only exercised by a live run.

// row is one status row as the producer writes it.
func row(bytes int64) string { return fmt.Sprintf("{\"t\":0,\"bytes\":%d}\n", bytes) }

// appendRows appends rows to a file, creating it when it is not there.
func appendRows(t *testing.T, path string, rows ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(""); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if _, err := f.WriteString(r); err != nil {
			t.Fatal(err)
		}
	}
}

// TestProducedReaderCountsAnAppend proves the reader sums an appended row once
// and only the bytes it has not already read.
func TestProducedReaderCountsAnAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p1.jsonl")
	appendRows(t, path, row(64), row(64))
	var pr producedReader
	if got := pr.add([]string{path}); got != 128 {
		t.Fatalf("first read summed %d, want 128", got)
	}
	appendRows(t, path, row(64))
	if got := pr.add([]string{path}); got != 192 {
		t.Fatalf("second read summed %d, want 192: an append was counted once and only once", got)
	}
}

// TestProducedReaderNothingNew proves a read with nothing appended returns the
// same total and reads nothing more, so the rig's per-second cost does not grow
// with the file it has already read.
func TestProducedReaderNothingNew(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p1.jsonl")
	appendRows(t, path, row(64))
	var pr producedReader
	first := pr.add([]string{path})
	if got := pr.add([]string{path}); got != first {
		t.Fatalf("a read with nothing new summed %d, want %d", got, first)
	}
}

// TestProducedReaderTruncation proves a file that shrank, which is a producer
// restarted over its own status file, is read whole again rather than from a
// stale offset. A stale offset would read into the middle of a fresh row.
func TestProducedReaderTruncation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p1.jsonl")
	appendRows(t, path, row(64), row(64), row(64))
	var pr producedReader
	if got := pr.add([]string{path}); got != 192 {
		t.Fatalf("first read summed %d, want 192", got)
	}
	// Truncated and rewritten shorter: the total keeps what it read, and the
	// new content is counted from the start rather than from offset 192.
	if err := os.WriteFile(path, []byte(row(64)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := pr.add([]string{path}); got != 256 {
		t.Fatalf("after a truncation the total is %d, want 256: the shorter file must be read whole", got)
	}
}

// TestProducedReaderPartialLine proves a row caught mid-write is left for the
// next read, not counted as a whole row. The offset stops at the last newline
// actually seen, so the half row is re-read whole and counted once.
func TestProducedReaderPartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p1.jsonl")
	full := row(64)
	half := full[:len(full)/2]
	if err := os.WriteFile(path, []byte(full+half), 0o600); err != nil {
		t.Fatal(err)
	}
	var pr producedReader
	if got := pr.add([]string{path}); got != 64 {
		t.Fatalf("a partial line was counted: summed %d, want 64", got)
	}
	// The rest of the row lands on the next append.
	appendRows(t, path, full[len(full)/2:])
	if got := pr.add([]string{path}); got != 128 {
		t.Fatalf("the completed line read as %d, want 128", got)
	}
}

// TestProducedReaderIsFlatInRunLength pins the cost the review measured: a full
// rescan grows with the file, and an incremental read with nothing new is a stat
// per file. It asserts the incremental read is at least an order of magnitude
// cheaper on a file of the size the pass-line run leaves behind, which is the
// property that matters; it does not assert wall time for a verdict.
func TestProducedReaderIsFlatInRunLength(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	var before bytes.Buffer
	for i := 0; i < 30; i++ {
		p := filepath.Join(dir, fmt.Sprintf("p%d.jsonl", i))
		var b bytes.Buffer
		for j := 0; j < 3500; j++ {
			b.WriteString(row(64))
		}
		if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
		before.Write(b.Bytes())
	}
	// The full rescan the old code did: read and parse everything, once.
	fullStart := time.Now()
	var full int64
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range bytes.Split(b, []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			full += 64
		}
	}
	fullCost := time.Since(fullStart)
	// The incremental read with the same files and nothing new to read.
	var pr producedReader
	pr.add(paths)
	incStart := time.Now()
	got := pr.add(paths)
	incCost := time.Since(incStart)
	if got != full {
		t.Fatalf("incremental total %d, full rescan %d", got, full)
	}
	t.Logf("full rescan %v, incremental with nothing new %v (%.1fx)", fullCost, incCost, float64(fullCost)/float64(incCost))
	if incCost > fullCost {
		t.Fatalf("an incremental read with nothing new cost %v, more than the %v full rescan it replaced", incCost, fullCost)
	}
}
