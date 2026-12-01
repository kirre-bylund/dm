package planview

// The frames a command runs, with the flags already parsed by the router. The
// flags, the usage text and the encounter refusal stay in internal/dungeon; this
// is the model and the program.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"dm/internal/plan"

	tea "github.com/charmbracelet/bubbletea"
)

// ViewOptions is one `dungeon view`: what the operator asked for, already
// parsed.
type ViewOptions struct {
	PlanPath    string
	StatePath   string
	Interval    time.Duration
	Backend     string
	Mode        string
	Detail      string
	Once        bool
	HideSettled bool
	Width       int
	Height      int
	// Choosing is every encounter under .dungeon when the operator named none:
	// the view opens a picker instead of guessing.
	Choosing []plan.Encounter
	// Session is the fleet and the focus, handed in by the router.
	Session Session
	Out     io.Writer
	ErrOut  io.Writer
}

// Run draws the plan view, once or live.
func Run(ctx context.Context, o ViewOptions) int {
	if len(o.Choosing) > 1 {
		pick := newViewModel(o.PlanPath, o.StatePath, o.Interval)
		pick.session = o.Session
		pick.backend = o.Backend
		pick.mode, pick.hideSettled = o.Mode, o.HideSettled
		pick.width, pick.height = o.Width, o.Height
		pick.choosing = o.Choosing
		prog := tea.NewProgram(pick, tea.WithAltScreen(), tea.WithContext(ctx))
		if _, err := prog.Run(); err != nil {
			fmt.Fprintf(o.ErrOut, "dungeon: %v\n", err)
			return 2
		}
		return 0
	}

	m := newViewModel(o.PlanPath, o.StatePath, o.Interval)
	m.backend = o.Backend
	m.session = o.Session
	m.mode, m.hideSettled = o.Mode, o.HideSettled
	m.width, m.height = o.Width, o.Height
	m = m.applyRefresh(loadSnapshotFor(o.Session, o.PlanPath, o.StatePath, o.Backend))
	if o.Detail != "" {
		for i, id := range m.order {
			if id != o.Detail {
				continue
			}
			m.cursor, m.artIdx, m.cardID = i, 0, ""
			if l := m.snapLoop(id); l != nil {
				m.overlay, m.roundIdx = "loop", m.currentRoundIndex(*l)
			} else {
				m.overlay = "detail"
			}
		}
		if m.overlay == "" {
			fmt.Fprintf(o.ErrOut, "dungeon: unit %q is not visible\n", o.Detail)
			return 2
		}
	}
	if m.err != nil {
		fmt.Fprintf(o.ErrOut, "dungeon: %v\n", m.err)
		return 1
	}

	if o.Once || !IsTerminal(o.Out) {
		fmt.Fprint(o.Out, m.View())
		return 0
	}
	prog := tea.NewProgram(m, tea.WithAltScreen(), tea.WithContext(ctx))
	if _, err := prog.Run(); err != nil {
		fmt.Fprintf(o.ErrOut, "dungeon: %v\n", err)
		return 2
	}
	return 0
}

// FleetOptionsVM is one `dungeon fleet`, with the flags already parsed.
type FleetOptionsVM struct {
	Interval time.Duration
	Backend  string
	Once     bool
	AsJSON   bool
	Width    int
	Height   int
	// Session is the fleet and the focus, handed in by the router.
	Session Session
	Out     io.Writer
	ErrOut  io.Writer
}

// RunFleet draws every encounter in one pane.
func RunFleet(ctx context.Context, o FleetOptionsVM) int {
	m := newFleetViewModel(o.Interval, o.Backend)
	m.session = o.Session
	m.width, m.height = o.Width, o.Height
	model := plan.BuildFleetModel(ctx, plan.FleetOptions{Cache: m.cache})
	if o.AsJSON {
		enc := json.NewEncoder(o.Out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(model); err != nil {
			fmt.Fprintf(o.ErrOut, "dungeon: %v\n", err)
			return 2
		}
		return 0
	}
	if o.Once || !IsTerminal(o.Out) {
		m.model = model
		m.modelAt = time.Now()
		keep := fleetFirstKey(model, m.expanded)
		m.rebuildOrder(keep)
		m.preview, m.previewFor, m.previewHeader, m.previewErr = fleetPreview(ctx, o.Session, o.Backend, model, keep)
		fmt.Fprint(o.Out, m.View())
		return 0
	}
	prog := tea.NewProgram(m, tea.WithAltScreen(), tea.WithContext(ctx))
	if _, err := prog.Run(); err != nil {
		fmt.Fprintf(o.ErrOut, "dungeon: %v\n", err)
		return 2
	}
	return 0
}

// Frame renders one frame of the plan view at the given size: the table the
// `view --once` verb prints, for a caller that wants the rows without running a
// program.
func Frame(planPath, statePath string, width, height int) string {
	m := newViewModel(planPath, statePath, time.Second)
	m.width, m.height = width, height
	m = m.applyRefresh(loadSnapshot(planPath, statePath))
	return m.View()
}
