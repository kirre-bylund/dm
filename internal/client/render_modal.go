package client

import (
	"bytes"
	"fmt"

	"dm/internal/cells"
	"dm/internal/hintbar"
	"dm/internal/keymap"
	"dm/internal/layout"
	"dm/internal/panel"
	"dm/internal/theme"
	"dm/internal/transport"
	"dm/internal/ui"
	"dm/internal/wire"
)

// sessionsModal is the session picker's frame: the screen it centres on and the
// list it paints.
type sessionsModal struct {
	cols, rows int
	sessions   []transport.SessionInfo
	sel        int
	current    string
	km         *keymap.Config
}

// drawSessions paints the centred session picker. The panel owns the border,
// the title row, the interior clip and the key hint on the bottom border; the
// picker owns its rows and the selection highlight. The title row is a fill
// row: dim, and its trailing cells are spaces rather than the border rune, so
// the row is one write and its cells are the picker's. The hint rides the
// border, so the picker spends no interior row on it.
func drawSessions(buf *bytes.Buffer, th theme.Theme, m sessionsModal) {
	cols, rows, sessions, sel, current, km := m.cols, m.rows, m.sessions, m.sel, m.current, m.km
	g := th.Glyphs
	w := 46
	if w > cols-2 {
		w = cols - 2
	}
	h := len(sessions) + 3
	x := (cols - w) / 2
	y := (rows - h) / 2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	inner := layout.Rect{X: x + 1, Y: y + 1, W: w - 2, H: len(sessions) + 1}
	panel.PaintPanel(buf, panel.Box{
		Theme: th, Rect: inner, Hint: sessionsHint(km),
		Title: panel.PanelTitle{
			Text:  g.BorderHorizontal + " switch session ",
			Style: "\x1b[0m\x1b[90m",
			Fill:  " ",
		},
	}, func(b *bytes.Buffer, r layout.Rect) {
		for i, s := range sessions {
			mark := " "
			if i == sel {
				mark = ">"
			}
			state := "dead"
			if s.Live {
				state = "live"
			}
			now := ""
			if s.Name == current {
				now = "now"
			}
			colour := "\x1b[0m\x1b[90m"
			if i == sel {
				colour = "\x1b[0m\x1b[97m"
			}
			line := cells.Pad(mark+" "+cells.Pad(s.Name, 18)+" "+cells.Pad(state, 4)+" "+cells.Pad(now, 3), r.W)
			fmt.Fprintf(b, "\x1b[%d;%dH%s%s", r.Y+i+1, r.X+1, colour, line)
		}
	})
}

// sessionsHint is the picker's bottom border, named from the picker keymap so a
// rebind moves it.
func sessionsHint(km *keymap.Config) *hintbar.Bar {
	key := func(action string) string {
		if km == nil {
			return ""
		}
		return km.Key("picker", action)
	}
	return &hintbar.Bar{Hints: []hintbar.Hint{
		{Keys: []string{key("down"), key("up")}, Label: "move"},
		{Keys: []string{key("pick")}, Label: "switch"},
		{Keys: []string{key("close-esc")}, Label: "cancel"},
	}}
}

// renamePromptWidth is the inner width the rename float asks for. A narrower
// pane area wins, so the box grows only as far as the cells allow.
const renamePromptWidth = 40

// renameBoxGeometry places the rename prompt's float over the pane area. The
// interior is one input row; a border row sits above and below it. The box is
// centred over the pane area and clamped clear of the rail, the toast row and
// the status bar, so both borders own a row and no band under it is covered.
// It reports false when the screen cannot hold the box.
func renameBoxGeometry(cols, rows, rail int) (layout.Rect, bool) {
	if cols < 1 || rows < 5 {
		return layout.Rect{}, false
	}
	rail = layout.EffectiveRail(cols, rail)
	avail := cols - rail - 2
	if avail < 3 {
		return layout.Rect{}, false
	}
	w := renamePromptWidth
	if w > avail {
		w = avail
	}
	x := rail + (cols-rail-(w+2))/2
	if x < rail {
		x = rail
	}
	if x+w+2 > cols {
		x = cols - w - 2
	}
	// The box is three rows: a top border, the input row and a bottom border.
	// The toast row holds rows-2 and the bar rows-1, so the bottom border stops
	// at rows-3.
	top := (rows - 4) / 2
	if top < 0 {
		top = 0
	}
	if top > rows-5 {
		top = rows - 5
	}
	return layout.Rect{X: x + 1, Y: top + 1, W: w, H: 1}, true
}

// renameModal is the rename float's frame: the snapshot it is placed on and the
// draft it shows.
type renameModal struct {
	snap   *wire.Snapshot
	id     string
	draft  ui.Input
	shadow bool
	km     *keymap.Config
}

// drawRename paints the rename prompt as a floating pane over the pane area.
// The title names the action, the kind and the id: a project is set, not
// renamed, so that title reads "set project <id>", and the ask float's answer
// prompt reads "answer". The hint names the keys the
// rename keymap binds to submit and cancel, and the one input row holds the
// label, the draft and the caret. The row is the ui.Input component: the draft
// takes what is left and loses its head first, so a long name still shows its
// end and the caret stays on screen. The kind is optional: a call without it
// renames a workspace, as the frozen prompt test expects. A screen too small to
// hold the box paints nothing.
func drawRename(buf *bytes.Buffer, th theme.Theme, m renameModal, kind ...string) {
	snap, id, draft, shadow, km := m.snap, m.id, m.draft, m.shadow, m.km
	if snap == nil {
		return
	}
	k := "workspace"
	if len(kind) > 0 && kind[0] != "" {
		k = kind[0]
	}
	inner, ok := renameBoxGeometry(snap.Cols, snap.Rows, snap.Rail)
	if !ok {
		return
	}
	title := "rename " + k + " " + id
	switch k {
	case "project":
		title = "set project " + id
	case askPromptKind:
		// The answer prompt is not a rename: it names the question it
		// answers, and the ask float under it stays on screen.
		title = "answer"
	case askNoteKind:
		// A note is not a rename either: it rides the answer the float sends.
		title = "note"
	}
	f := &panel.FloatingPane{
		ID:    "rename",
		Rect:  inner,
		Title: title,
		Hint:  renameHint(km),
		Paint: func(b *bytes.Buffer, r layout.Rect) {
			renameInputRow(b, th, r, k, draft)
		},
	}
	// The shadow clips above the toast row and the bar: no float owns those
	// rows, so its shadow does not paint on them either.
	if shadow {
		panel.PaintShadow(buf, th, inner, snap.Cols, snap.Rows-2)
	}
	f.Draw(buf, th)
}

// renameHint is the prompt's bottom border: the keys the rename keymap binds to
// submit and cancel, so a rebind moves the hint with the keys the prompt
// dispatches on.
func renameHint(km *keymap.Config) *hintbar.Bar {
	key := func(action string) string {
		if km == nil {
			return ""
		}
		return km.Key("rename", action)
	}
	return &hintbar.Bar{Hints: []hintbar.Hint{
		{Keys: []string{key("submit")}},
		{Keys: []string{key("cancel")}},
	}}
}

// renameInputRow paints the rename float's one input row: the dim label, the
// draft and the caret. The label names the kind: a project prompt reads
// "project: ", an answer prompt "answer: ", every other kind " name: ".
func renameInputRow(buf *bytes.Buffer, th theme.Theme, r layout.Rect, kind string, draft ui.Input) {
	label := " name: "
	switch kind {
	case "project":
		label = "project: "
	case askPromptKind:
		label = "answer: "
	case askNoteKind:
		label = "note: "
	}
	ui.DrawInput(buf, th, ui.InputProps{
		Rect:   r,
		Prompt: label,
		Ground: th.Palette.RailBG,
		Dim:    th.Palette.RailDim,
		Text:   th.Palette.RailText,
		Caret:  th.Palette.BarAccent,
		Active: true,
	}, draft)
}

// drawSearchPrompt paints the scrollback query row, on the row above the status
// bar. It reads like the rename prompt's input row: the dim label, the draft
// and the caret, on the rail ground across the whole row.
func drawSearchPrompt(buf *bytes.Buffer, th theme.Theme, snap *wire.Snapshot, draft ui.Input) {
	if snap == nil || snap.Rows < 3 || snap.Cols < 1 {
		return
	}
	ui.DrawInput(buf, th, ui.InputProps{
		Rect:   layout.Rect{X: 0, Y: snap.Rows - 2, W: snap.Cols, H: 1},
		Prompt: " search: ",
		Ground: th.Palette.RailBG,
		Dim:    th.Palette.RailDim,
		Text:   th.Palette.RailText,
		Caret:  th.Palette.BarAccent,
		Active: true,
	}, draft)
}

// helpModal is the help box's frame: the screen it is placed on and the rows it
// lists.
type helpModal struct {
	cols, rows int
	shadow     bool
	hint       *hintbar.Bar
	keys       []keymap.HelpEntry
	notes      []string
}

// drawHelp paints the bottom-right action preview from the configured keymap
// rows. The box sizes to its widest row and is painted by the floating pane
// primitive, so the top border carries the word prefix and the bottom border
// names the key that closes it. A note paints as its own row under the
// columns. The box stays clear of the rail, the toast row and the status bar:
// it gives up columns, then its trailing rows, before it paints over any of
// them.
func drawHelp(buf *bytes.Buffer, th theme.Theme, m helpModal) {
	cols, rows, shadow, hint, keys, notes := m.cols, m.rows, m.shadow, m.hint, m.keys, m.notes
	g, ok := helpBoxGeometry(cols, rows, keys, notes)
	if !ok {
		return
	}
	f := &panel.FloatingPane{
		Rect:  layout.Rect{X: g.x, Y: g.y, W: g.inner, H: g.h},
		Title: "prefix",
		Hint:  hint,
		Paint: func(b *bytes.Buffer, inner layout.Rect) {
			helpBoxRows(b, inner, g)
		},
	}
	// The shadow clips above the toast row and the bar: no float owns those
	// rows, so its shadow does not paint on them either.
	if shadow {
		panel.PaintShadow(buf, th, f.Rect, cols, rows-2)
	}
	f.Draw(buf, th)
}

// helpBoxHint is the armed help box's bottom border: the key that closes it,
// then the shelf's keys. The armed box owns esc, and the keymap binds no action
// for it, so it stays literal.
//
// The shelf keeps no row of its own in the table: the whole default table has
// to fit a 100x40 screen, and one more row pushes the last section off it. The
// footer carries the three keys instead, so the overlay still names them.
func helpBoxHint(cfg *keymap.Config) *hintbar.Bar {
	hints := []hintbar.Hint{{Keys: []string{"esc"}}}
	var shelf []string
	for _, action := range []string{"shelve-pane", "toggle-shelf", "pop-pane"} {
		if k := cfg.Key("main", action); k != "" {
			shelf = append(shelf, k)
		}
	}
	if len(shelf) > 0 {
		hints = append(hints, hintbar.Hint{Keys: shelf, Label: "shelf"})
	}
	// The ask toggle rides here too: one more table row pushes the last
	// section off a 100x40 screen.
	if k := cfg.Key("main", "toggle-ask"); k != "" {
		hints = append(hints, hintbar.Hint{Keys: []string{k}, Label: "ask"})
	}
	return &hintbar.Bar{Hints: hints}
}
