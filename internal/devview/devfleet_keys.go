package devview

// The dev fleet's keys: the ones `dm plan fleet` already taught the operator,
// so moving, opening a card and running an action need no second vocabulary.
// Nothing here writes to the registry or the panes: the two actions focus a
// pane and copy its id, and both are asks the operator makes.

import (
	"encoding/base64"
	"fmt"
	"io"

	"dm/internal/planview"
	"dm/internal/tui"
)

// devFleetActions is the action box's rows, in the order it paints them.
var devFleetActions = []planview.FleetAction{
	{Key: "f", Label: "focus the run's pane"},
	{Key: "c", Label: "copy the pane id"},
}

// key routes one key and returns the work it asks the loop for.
func (m *devFleetModel) key(k tui.Key) []tui.Cmd {
	if k.Name == "ctrl+c" || k.Name == "q" {
		return []tui.Cmd{{Quit: true}}
	}
	if m.overlay == "actions" {
		return m.actionKey(k)
	}
	if m.overlay == "detail" {
		// esc closes the card and never quits: the card is one page of the
		// same view, and q is the quit key.
		if k.Name == "esc" {
			m.overlay = ""
		}
		return nil
	}
	m.notice = ""
	before := m.selectedName()
	switch k.Name {
	case "esc":
		// esc backs out of nothing here and never quits.
		return nil
	case "j", "down":
		m.cursor++
	case "k", "up":
		m.cursor--
	case "g", "home":
		m.cursor = 0
	case "G", "end":
		m.cursor = len(m.rows) - 1
	case "enter", "d":
		if _, ok := m.selected(); ok {
			m.overlay = "detail"
		}
		return nil
	case " ":
		if _, ok := m.selected(); ok {
			m.overlay = "actions"
			m.action = 0
		}
		return nil
	}
	m.clampCursor()
	// The preview is read when the cursor lands on another run, never per
	// frame.
	if after := m.selectedName(); after != before && after != "" {
		return []tui.Cmd{m.previewCmd()}
	}
	return nil
}

func (m *devFleetModel) actionKey(k tui.Key) []tui.Cmd {
	key := k.Name
	// The key printed in the box runs its action. Only j, k and enter move the
	// cursor, so a named shortcut needs no second keypress.
	for i, action := range devFleetActions {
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
		if m.action >= len(devFleetActions) {
			m.action = 0
		}
		return nil
	case "k", "up":
		m.action--
		if m.action < 0 {
			m.action = len(devFleetActions) - 1
		}
		return nil
	case "enter":
		row, ok := m.selected()
		m.overlay = ""
		if !ok {
			return nil
		}
		switch devFleetActions[m.action].Key {
		case "f":
			return []tui.Cmd{m.focusCmd(row)}
		case "c":
			return []tui.Cmd{m.copyCmd(row)}
		}
	}
	if key != "enter" {
		m.notice = "no action on " + key
	}
	return nil
}

// focusCmd asks the session to move to the run's pane. A shelved pane has no
// window focus to take, so the server makes it the shelf's active member and
// the prefix's F then shows it.
func (m devFleetModel) focusCmd(row devFleetRow) tui.Cmd {
	pane, session := row.entry.Pane, m.session
	return tui.Cmd{Read: func() any {
		if pane == "" {
			return devFleetNotice{text: "no pane on this run"}
		}
		if session == nil {
			return devFleetNotice{text: "cannot focus " + pane, err: planview.ErrNoSession}
		}
		if err := session.Focus(pane); err != nil {
			return devFleetNotice{text: "cannot focus " + pane, err: err}
		}
		return devFleetNotice{text: "focused " + pane}
	}}
}

// copyCmd asks the terminal to copy the pane id. OSC 52 means no clipboard tool
// and no second window: the operator stays in the fleet view.
func (m devFleetModel) copyCmd(row devFleetRow) tui.Cmd {
	pane, out := row.entry.Pane, m.out
	return tui.Cmd{Read: func() any {
		if pane == "" {
			return devFleetNotice{text: "no pane id on this run"}
		}
		if out == nil {
			out = io.Discard
		}
		_, _ = fmt.Fprintf(out, "\x1b]52;c;%s\a", base64.StdEncoding.EncodeToString([]byte(pane)))
		return devFleetNotice{text: "asked the terminal to copy " + pane}
	}}
}
