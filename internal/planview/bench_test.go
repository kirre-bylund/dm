package planview

import (
	"dm/internal/plan"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/glamour"
)

// A report the size of a real one: headings, lists, paragraphs and code.
func bigReport(lines int) string {
	var b strings.Builder
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "## Step %d\n\n- changed `file%d.go` and ran the build\n- left the rest alone\n\nSome prose about step %d, long enough to wrap at a normal panel width and prove the renderer is doing work.\n\n```sh\ngo test ./...\n```\n\n", i, i, i)
	}
	return b.String()
}

func BenchmarkRenderMarkdown(b *testing.B) {
	src := bigReport(40) // ~400 lines
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := renderMarkdown(src, 100); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

// BenchmarkSparseStyleRender measures the sparse style itself, without the
// renderer cache, so the cost of the style is not hidden by the cache.
func BenchmarkSparseStyleRender(b *testing.B) {
	src := bigReport(40)
	r, err := glamour.NewTermRenderer(
		glamour.WithStylesFromJSONBytes([]byte(sparseStyleJSON)),
		glamour.WithWordWrap(100),
	)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out, err := r.Render(src); err != nil || out == "" {
			b.Fatalf("render: %v", err)
		}
	}
}

// Scrolling calls View per keystroke. It must not render markdown at all.
func BenchmarkReaderViewScrolling(b *testing.B) {
	dir := b.TempDir()
	planPath := filepath.Join(dir, ".dungeon", "plan.yaml")
	if err := os.MkdirAll(filepath.Dir(planPath), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(planPath, []byte(statusPlan), 0o644); err != nil {
		b.Fatal(err)
	}
	report := filepath.Join(dir, ".dungeon", "reports", "A.md")
	if err := os.MkdirAll(filepath.Dir(report), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(report, []byte(bigReport(40)), 0o644); err != nil {
		b.Fatal(err)
	}
	st := plan.State{Encounter: "st", Units: map[string]plan.UnitState{}, Minions: map[string]plan.MinionState{}}
	if err := st.Attach("A", report); err != nil {
		b.Fatal(err)
	}
	state := filepath.Join(dir, ".dungeon", "state.json")
	if err := plan.SaveState(state, st); err != nil {
		b.Fatal(err)
	}

	m := newViewModel(planPath, state, 0)
	m.width, m.height = 120, 40
	m = m.applyRefresh(loadSnapshot(planPath, state))
	m.overlay, m.artIdx = "detail", 0
	m.openArtifact()
	if m.overlay != "reader" {
		b.Fatalf("overlay %q", m.overlay)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.readerTop = i % 20
		_ = m.View()
	}
}
