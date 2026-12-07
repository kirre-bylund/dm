package planview

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"time"

	"dm/internal/plan"
	"dm/internal/tui"
)

func (m *fleetViewModel) key(k tui.Key) []fleetCmd {
	if m.plan != nil && m.focus == "plan" {
		return m.planKey(k)
	}
	if k.Name == "ctrl+c" || k.Name == "q" {
		return []fleetCmd{{quit: true}}
	}
	if m.overlay == "actions" {
		return m.actionKey(k)
	}
	if m.overlay == "detail" {
		if k.Name == "esc" {
			m.overlay = ""
		}
		return nil
	}
	m.notice = ""
	switch k.Name {
	case "tab":
		if m.plan != nil {
			m.focus = "plan"
		}
		return nil
	case "esc":
		// esc backs out of nothing here and never quits: the fleet view is the
		// only window an operator has on detached lanes, so q is the quit key.
		return nil
	case "j", "down":
		m.cursor++
	case "k", "up":
		m.cursor--
	case "g", "home":
		m.cursor = 0
	case "G", "end":
		m.cursor = len(m.items()) - 1
	case "enter":
		if it, ok := m.selectedItem(); ok {
			return m.openPlan(it)
		}
	case "d":
		if _, ok := m.selectedItem(); ok {
			m.overlay = "detail"
		}
	case "r":
		return []fleetCmd{m.refresh()}
	case " ":
		if _, ok := m.selectedItem(); ok {
			m.overlay = "actions"
			m.action = 0
		}
	}
	m.clampCursor()
	return nil
}

// FleetAction is one row of a fleet's action box: the key that runs it and the
// label the box paints. Both fleet views offer a box of these.
type FleetAction struct {
	Key   string
	Label string
}

var fleetActions = []FleetAction{
	{"f", "jump to the lane"},
	{"h", "open the hunk session"},
	{"c", "copy the pane id"},
	{"e", "expand or fold failed and settled units"},
}

func (m *fleetViewModel) actionKey(k tui.Key) []fleetCmd {
	key := k.Name
	// The key printed in the box runs its action. Only j, k and enter move the
	// cursor, so a named shortcut needs no second keypress.
	for i, action := range fleetActions {
		if key == action.Key {
			m.action = i
			key = "enter"
			break
		}
	}
	switch key {
	case "esc", " ":
		m.overlay = ""
		return nil
	case "j", "down":
		m.action++
		if m.action >= len(fleetActions) {
			m.action = 0
		}
		return nil
	case "k", "up":
		m.action--
		if m.action < 0 {
			m.action = len(fleetActions) - 1
		}
		return nil
	case "enter":
		it, ok := m.selectedItem()
		m.overlay = ""
		if !ok {
			return nil
		}
		switch fleetActions[m.action].Key {
		case "f":
			return []fleetCmd{m.jumpCmd(it)}
		case "h":
			return []fleetCmd{m.hunkCmd(it)}
		case "c":
			return []fleetCmd{m.copyPaneCmd(it)}
		case "e":
			if it.fold == "" {
				m.notice = "not a folded row: failed and settled units fold"
				return nil
			}
			m.expanded[it.fold] = !m.expanded[it.fold]
			// The summary becomes its units, or the reverse. Follow the encounter
			// in the same section, so a fold never throws the cursor to the top.
			m.rebuildOrder(fleetFoldCursorKey(m.items(), it))
		}
	}
	if key != "enter" {
		m.notice = "no action on " + key
	}
	return nil
}

// planKey routes one key to the open plan while the split gives it the
// keyboard. The plan pane is a whole view and takes every key it can use except
// the two that move between the panes. What the plan asks the loop for comes
// back as the fleet's commands, so the loop has one vocabulary for both panes.
func (m *fleetViewModel) planKey(k tui.Key) []fleetCmd {
	p := m.plan
	switch k.Name {
	case "tab":
		m.focus = "fleet"
		return nil
	case "esc":
		if m.planAtRest() {
			m.closePlan()
			// The preview comes back the moment the split closes.
			return []fleetCmd{m.refresh()}
		}
	}
	next, action := p.key(k)
	*p = next
	switch action {
	case keyQuit:
		return []fleetCmd{{quit: true}}
	case keyReload:
		return []fleetCmd{m.planCmd()}
	case keyFocus:
		focus := *p
		return []fleetCmd{{read: func() fleetEvent { return fleetEvent{msg: focus.focus()} }}}
	}
	return nil
}

// planAtRest is true when the plan pane holds nothing of its own, so esc hands
// the keyboard back to the fleet instead of closing something inside the
func (m *fleetViewModel) planAtRest() bool {
	p := m.plan
	return p == nil || (p.overlay == "" && !p.help && !p.prefix && !p.choiceMode())
}

// openPlan shows one encounter under the fleet. A unit row lands the plan
// cursor on that unit, so the innards open where the operator was looking.
func (m *fleetViewModel) openPlan(it fleetItem) []fleetCmd {
	var enc *plan.FleetEncounter
	for i := range m.model.Encounters {
		if m.model.Encounters[i].Name == it.encounter {
			enc = &m.model.Encounters[i]
			break
		}
	}
	switch {
	case enc == nil:
		m.notice = "no plan for " + it.encounter
		return nil
	case enc.Err != "":
		m.notice = "the plan will not read: " + enc.Err
		return nil
	}
	if m.plan != nil && m.planName == it.encounter {
		if !it.summary && !it.broken && it.row.ID != "" {
			m.plan.rebuildOrder(it.row.ID)
		}
		m.focus = "plan"
		return nil
	}
	p := newViewModel(enc.Path, plan.StatePath(enc.Path), m.interval)
	p.backend = m.backend
	m.plan, m.planName, m.planLoading = &p, it.encounter, true
	m.focus = "plan"
	m.want = ""
	if !it.summary && !it.broken {
		m.want = it.row.ID
	}
	m.sizePlan()
	return []fleetCmd{m.planCmd()}
}

func (m *fleetViewModel) closePlan() {
	m.plan = nil
	m.planName = ""
	m.planLoading = false
	m.want = ""
	m.focus = "fleet"
}

// planCmd re-reads the open plan on the fleet's own tick. One ticker drives
// both panes, so the split never drifts against itself.
func (m *fleetViewModel) planCmd() fleetCmd {
	if m.plan == nil {
		return fleetCmd{}
	}
	run := *m.plan
	return fleetCmd{read: func() fleetEvent { return fleetEvent{msg: run.reload()} }}
}

// splitHeights gives the fleet the top third of the frame and the open plan
// the rest. The plan keeps at least four rows: it is why the split exists.
func (m fleetViewModel) splitHeights() (fleetH, planH int) {
	fleetH = max(6, min(14, m.height/3))
	fleetH = min(fleetH, max(3, m.height-9))
	planH = max(4, m.height-fleetH-2)
	return fleetH, planH
}

// sizePlan gives the plan pane the geometry it renders to. viewModel draws to
// its own width and height, so the split owns that pair, not the
func (m *fleetViewModel) sizePlan() {
	if m.plan == nil {
		return
	}
	_, planH := m.splitHeights()
	m.plan.width, m.plan.height = m.width, planH
}

func (m fleetViewModel) jumpCmd(it fleetItem) fleetCmd {
	row, backend := it.row, m.backend
	if row.Pane == "" {
		return fleetCmd{read: func() fleetEvent {
			return fleetEvent{msg: fleetNoticeMsg{text: "no pane on this row"}}
		}}
	}
	return fleetCmd{read: func() fleetEvent {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		h, err := m.session.open(backend)
		if err != nil {
			return fleetEvent{msg: fleetNoticeMsg{text: "cannot jump", err: err}}
		}
		agents, err := h.Agents(ctx)
		if err != nil {
			return fleetEvent{msg: fleetNoticeMsg{text: "cannot read the lanes", err: err}}
		}
		for name, agent := range agents {
			if agent.Pane == row.Pane {
				if err := m.session.focus(ctx, h, name, ""); err != nil {
					return fleetEvent{msg: fleetNoticeMsg{text: "cannot jump", err: err}}
				}
				return fleetEvent{msg: fleetNoticeMsg{text: "focused " + name}}
			}
		}
		// No agent answers to the pane, so the focus falls back to the pane's
		// tab: the same call with an empty name and the pane as its hint.
		if err := m.session.focus(ctx, h, "", row.Pane); err != nil {
			return fleetEvent{msg: fleetNoticeMsg{text: "pane is gone", err: err}}
		}
		return fleetEvent{msg: fleetNoticeMsg{text: "focused pane " + row.Pane}}
	}}
}

func (m fleetViewModel) hunkCmd(it fleetItem) fleetCmd {
	row := it.row
	if !m.model.Sources.Hunk.Available {
		why := m.model.Sources.Hunk.Err
		if why == "" {
			why = "no answer"
		}
		return fleetCmd{read: func() fleetEvent {
			return fleetEvent{msg: fleetNoticeMsg{text: "hunk could not be asked: " + why}}
		}}
	}
	if row.Review == nil || row.Review.Session == "" {
		return fleetCmd{read: func() fleetEvent {
			return fleetEvent{msg: fleetNoticeMsg{text: "no hunk session on this worktree"}}
		}}
	}
	dir := row.Worktree
	if dir == "" {
		return fleetCmd{read: func() fleetEvent {
			return fleetEvent{msg: fleetNoticeMsg{text: "no worktree for this row"}}
		}}
	}
	return fleetCmd{exec: &tui.Exec{
		Args: []string{"hunk", "diff"},
		Dir:  dir,
		Done: "closed the hunk session",
		Fail: "hunk",
	}}
}

func (m fleetViewModel) copyPaneCmd(it fleetItem) fleetCmd {
	if it.row.Pane == "" {
		return fleetCmd{read: func() fleetEvent {
			return fleetEvent{msg: fleetNoticeMsg{text: "no pane id on this row"}}
		}}
	}
	pane := it.row.Pane
	return fleetCmd{read: func() fleetEvent {
		// OSC 52 asks the terminal to copy, so no clipboard tool is needed and
		// the pane never leaves the fleet view.
		_, _ = fmt.Fprintf(os.Stdout, "\x1b]52;c;%s\a", base64.StdEncoding.EncodeToString([]byte(pane)))
		return fleetEvent{msg: fleetNoticeMsg{text: "asked the terminal to copy " + pane}}
	}}
}

func (m *fleetViewModel) clampCursor() {
	if m.cursor < 0 {
		m.cursor = 0
	}
	if n := len(m.items()); n > 0 && m.cursor >= n {
		m.cursor = n - 1
	}
}

func (m *fleetViewModel) rebuildOrder(keep string) {
	m.cursor = 0
	for i, it := range m.items() {
		if keep != "" && fleetItemKey(it) == keep {
			m.cursor = i
			break
		}
	}
	m.clampCursor()
}

func (m fleetViewModel) selectedItem() (fleetItem, bool) {
	items := m.items()
	if m.cursor < 0 || m.cursor >= len(items) {
		return fleetItem{}, false
	}
	return items[m.cursor], true
}

func (m fleetViewModel) selectedKey() string {
	it, ok := m.selectedItem()
	if !ok {
		return ""
	}
	return fleetItemKey(it)
}
