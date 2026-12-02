package client

import (
	"bytes"
	"strconv"
	"strings"
	"time"

	"dm/internal/keymap"
	"dm/internal/rail"
	"dm/internal/wire"
)

// menu is one open context menu: where it sits, its title, its items and the
// selected row. pane is the pane the right click landed on.
type menu struct {
	x, y  int
	w     int
	title string
	pane  string
	items []menuItem
	sel   int
	// back is the mode the menu closes into. The shelf opens its own menu over
	// the float, so closing that menu must hand the keyboard back to it.
	back string
}

type menuItem struct {
	label  string
	key    string
	action string
	run    func()
}

// paneMenuItems is the item list for a pane menu: the actions that act on one
// pane. withFocus puts Focus first, as a sidebar pane row does.
func (t *tui) paneMenuItems(p *wire.PaneInfo, withFocus bool) []menuItem {
	items := make([]menuItem, 0, 8)
	if withFocus {
		items = append(items, menuItem{label: "Focus", action: "focus", run: func() {
			t.actionOn(p.ID, "focus", nil)
		}})
	}
	for _, split := range []struct{ label, action, dir string }{
		{"Split right", "split-right", "right"},
		{"Split down", "split-down", "down"},
		{"Split left", "split-left", "left"},
		{"Split up", "split-up", "up"},
	} {
		split := split
		items = append(items, menuItem{label: split.label, action: split.action, run: func() {
			t.actionOn(p.ID, "split", func(m *wire.Msg) { m.Dir = split.dir })
		}})
	}
	return append(items,
		menuItem{label: "Zoom", action: "zoom-pane", run: func() {
			t.actionOn(p.ID, "zoom-pane", nil)
		}},
		menuItem{label: "Close pane", action: "close-pane", run: func() {
			t.actionOn(p.ID, "close-pane", nil)
		}},
		menuItem{label: "Scrollback", action: "scrollback", run: func() { t.startScroll(p) }},
	)
}

// windowRank reports where a window sits among its workspace's windows, read
// from the snapshot's All list: workspaces in slice order, windows in slice
// order, so the first sight of a window id fixes its slot. A window with no
// live pane earns no slot and reports count 1, which hides both move items.
func windowRank(snap *wire.Snapshot, workspace, window string) (index, count int) {
	if snap == nil {
		return 0, 1
	}
	seen := map[string]bool{}
	for _, p := range snap.All {
		if p.Workspace != workspace || seen[p.Window] {
			continue
		}
		seen[p.Window] = true
		if p.Window == window {
			index = count
		}
		count++
	}
	return index, count
}

// workspaceRank reports where a workspace sits inside its project run, read
// from the snapshot's All list: workspaces in slice order, and a run is the
// stretch of neighbouring workspaces that share the target's project. Two
// untagged neighbours form one run; untagged workspaces separated by a
// project do not. A workspace with no live pane earns no slot and reports
// count 1, which hides both move items.
func workspaceRank(snap *wire.Snapshot, workspace string) (index, count int) {
	if snap == nil {
		return 0, 1
	}
	var order []string
	proj := map[string]string{}
	for _, p := range snap.All {
		if p.Workspace == "" {
			continue
		}
		if _, ok := proj[p.Workspace]; !ok {
			proj[p.Workspace] = p.Project
			order = append(order, p.Workspace)
		}
	}
	at := -1
	for i, id := range order {
		if id == workspace {
			at = i
			break
		}
	}
	if at < 0 {
		return 0, 1
	}
	start, end := at, at+1
	for start > 0 && proj[order[start-1]] == proj[workspace] {
		start--
	}
	for end < len(order) && proj[order[end]] == proj[workspace] {
		end++
	}
	return at - start, end - start
}

// windowMenuItems is the item list for a window row or its note row: the
// actions that act on one window. Focus goes to the window's first available
// pane, the same pane a left press on the row focuses.
func (t *tui) windowMenuItems(it rail.RailItem) []menuItem {
	items := []menuItem{
		{label: "Rename window", action: "rename-window", run: func() {
			t.closeMenu()
			t.openRenamePromptFor("window", it.Window, it.WindowName)
		}},
	}
	idx, count := windowRank(t.snap, it.Workspace, it.Window)
	if idx > 0 {
		items = append(items, menuItem{label: "Move window up", action: "move-window", run: func() {
			t.actionOn(it.Window, "move-window", func(m *wire.Msg) { m.Dir = "up" })
		}})
	}
	if idx+1 < count {
		items = append(items, menuItem{label: "Move window down", action: "move-window", run: func() {
			t.actionOn(it.Window, "move-window", func(m *wire.Msg) { m.Dir = "down" })
		}})
	}
	items = append(items,
		menuItem{label: "Close window", action: "close-window", run: func() {
			t.actionOn(it.Window, "close-window", nil)
		}},
		menuItem{label: "Fold/unfold", action: "toggle-fold", run: func() {
			t.actionOn(it.Window, "toggle-fold", nil)
		}},
		menuItem{label: "Focus", action: "focus", run: func() {
			if id := t.firstPaneInWindow(it.Window); id != "" {
				t.actionOn(id, "focus", nil)
			}
		}},
	)
	return items
}

// workspaceMenuItems is the item list for a workspace row: the actions that act
// on one workspace.
func (t *tui) workspaceMenuItems(it rail.RailItem) []menuItem {
	items := []menuItem{
		{label: "New window", action: "new-window", run: func() {
			t.actionOn(it.Workspace, "new-window", nil)
		}},
		{label: "Rename workspace", action: "rename-workspace", run: func() {
			t.closeMenu()
			t.openRenamePromptFor("workspace", it.Workspace, it.Text)
		}},
		{label: "Set project", action: "set-project", run: func() {
			t.closeMenu()
			t.openRenamePromptFor("project", it.Workspace, it.Project)
		}},
	}
	idx, count := workspaceRank(t.snap, it.Workspace)
	if idx > 0 {
		items = append(items, menuItem{label: "Move workspace up", action: "move-workspace", run: func() {
			t.actionOn(it.Workspace, "move-workspace", func(m *wire.Msg) { m.Dir = "up" })
		}})
	}
	if idx+1 < count {
		items = append(items, menuItem{label: "Move workspace down", action: "move-workspace", run: func() {
			t.actionOn(it.Workspace, "move-workspace", func(m *wire.Msg) { m.Dir = "down" })
		}})
	}
	items = append(items, menuItem{label: "Close workspace", action: "close-workspace", run: func() {
		t.actionOn(it.Workspace, "close-workspace", nil)
	}})
	return items
}

// sessionMenuItems is the item list for the rail's control row: the actions
// that act on the whole session.
func (t *tui) sessionMenuItems() []menuItem {
	return []menuItem{
		{label: "New workspace", action: "new-workspace", run: func() {
			t.action("new-workspace", nil)
		}},
		{label: "Switch session", action: "picker", run: func() { t.openPicker() }},
		{label: "Detach", action: "detach", run: func() { t.quit = true }},
	}
}

// hintedItems fills each row's key label from the configured main keymap, so
// the hint loop resolves the key that dispatches it. A row whose action is
// unbound keeps an empty hint.
func (t *tui) hintedItems(items []menuItem) []menuItem {
	km := t.km()
	for i := range items {
		if items[i].action != "" {
			items[i].key = km.Key("main", items[i].action)
		}
	}
	return items
}

// openMenuAt places a menu with its title and items at a zero-based terminal
// point, clamped to the screen, and takes over input. One surface at a time: a
// menu takes the desk like every other surface that owns it.
func (t *tui) openMenuAt(title string, items []menuItem, x, y int) {
	t.takeDesk()
	w := 34
	if w > t.snap.Cols-2 {
		w = t.snap.Cols - 2
	}
	h := len(items) + 2
	x = clampInt(x, 0, t.snap.Cols-w)
	y = clampInt(y, 0, t.snap.Rows-h)
	t.menu = &menu{x: x, y: y, w: w, title: title, items: items}
	t.mode = "menu"
	t.armed = false
	t.dirty = true
}

// openMenu builds the on-screen pane menu at a zero-based terminal point and
// takes over input.
func (t *tui) openMenu(p *wire.PaneInfo, x, y int) {
	if t.snap == nil {
		return
	}
	title := "pane " + p.ID
	if p.Name != "" {
		title += " " + p.Name
	}
	t.openMenuAt(title, t.hintedItems(t.paneMenuItems(p, false)), x, y)
	t.menu.pane = p.ID
}

// openRailMenu builds the sidebar menu for the row under a right press. Each
// kind offers only its own actions, its title names the kind, and every item
// carries the main keymap's hint for its action. A gap row opens nothing.
func (t *tui) openRailMenu(it rail.RailItem, x, y int) {
	if t.snap == nil {
		return
	}
	var title string
	var items []menuItem
	switch it.Kind {
	case rail.Workspace:
		title = "workspace " + it.Text
		items = t.workspaceMenuItems(it)
	case rail.Window, rail.WindowNote:
		title = "window " + it.WindowName
		items = t.windowMenuItems(it)
	case rail.Pane:
		p := t.paneByID(it.Pane)
		if p == nil {
			// A thin rail lists every pane in the snapshot's All set. A pane
			// row the Pane set has dropped still gets its menu.
			p = &wire.PaneInfo{ID: it.Pane}
		}
		title = "pane " + it.Text
		items = t.paneMenuItems(p, true)
		// A pane row offers its own rename, as the workspace row does. The
		// draft starts from the raw pane name the rail item carries.
		rename := menuItem{label: "Rename pane", action: "rename-pane", run: func() {
			t.closeMenu()
			t.openRenamePromptFor("pane", it.Pane, it.PaneName)
		}}
		if len(items) > 0 && items[0].action == "focus" {
			items = append(items[:1], append([]menuItem{rename}, items[1:]...)...)
		} else {
			items = append(items, rename)
		}
	case rail.Shelf:
		title = "pane " + it.Text
		items = t.shelfRowMenuItems(it)
	default:
		return
	}
	t.openMenuAt(title, t.hintedItems(items), x, y)
	t.menuPress = true
}

// shelfRowMenuItems is the rail shelf row's menu: the actions a shelved pane
// can take from the sidebar. A shelved pane sits in no tree, so the pane
// menu's splits, close and scrollback have nothing to act on. Focus is the
// row's own left press, so the menu offers the shelf's label and its place.
func (t *tui) shelfRowMenuItems(it rail.RailItem) []menuItem {
	return []menuItem{
		{label: "Rename pane", action: "rename-pane", run: func() {
			t.closeMenu()
			t.renameShelfMember(it.Pane)
		}},
		{label: "Pop pane", action: "pop-pane", run: func() {
			t.actionOn(it.Pane, "pop-pane", nil)
		}},
		{label: "Show shelf", action: "toggle-shelf", run: func() {
			if t.shelf == nil {
				t.shelfToggle()
			}
		}},
	}
}

// openSessionMenu builds the session menu for a right press on the rail's
// control row.
func (t *tui) openSessionMenu(x, y int) {
	if t.snap == nil {
		return
	}
	title := "session " + t.snap.Session
	t.openMenuAt(title, t.hintedItems(t.sessionMenuItems()), x, y)
	t.menuPress = true
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (t *tui) closeMenu() {
	m := t.menu
	t.menu = nil
	t.mode = ""
	if m != nil && m.back == "shelf" && t.shelf != nil {
		t.mode = "shelf"
	}
	t.inbuf = nil
	t.dirty = true
	t.openDeferredFloats()
}

// menuKey consumes one key while the menu is open. The menu's own bindings win
// first; an item's key label is the hint that dispatches it, as tmux does. It
// returns false when it needs more bytes for an escape sequence.
func (t *tui) menuKey() bool {
	if t.menu == nil {
		t.closeMenu()
		return true
	}
	if len(t.inbuf) == 0 {
		return true
	}
	action, n, state := t.km().Match("menu", t.inbuf)
	switch state {
	case keymap.Partial:
		if !t.pending {
			t.pending = true
			t.escAt = time.Now()
		}
		return false
	case keymap.Match:
		t.inbuf = append([]byte(nil), t.inbuf[n:]...)
		t.pending = false
	default:
		i, hintN, partial := t.menuHint()
		if partial {
			// The head is still arriving as part of a longer key.
			if !t.pending {
				t.pending = true
				t.escAt = time.Now()
			}
			return false
		}
		if i >= 0 {
			t.inbuf = append([]byte(nil), t.inbuf[hintN:]...)
			t.pending = false
			t.menuPick(i)
			return true
		}
		// An unbound key closes the menu, as it always has.
		t.inbuf = t.inbuf[1:]
		t.pending = false
		t.closeMenu()
		return true
	}
	switch action {
	case "down", "down-arrow":
		t.menuMove(1)
	case "up", "up-arrow":
		t.menuMove(-1)
	case "pick":
		t.menuPick(t.menu.sel)
	case "close", "close-esc":
		t.closeMenu()
	default:
		if i, ok := pickIndex(action); ok && i < len(t.menu.items) {
			t.menuPick(i)
			return true
		}
		t.closeMenu()
	}
	return true
}

// menuHint finds the first menu row whose key label matches the head of the
// input buffer. The first matching row in menu order wins. A row with no label
// or a label that names no key is skipped. A label that covers only the head of
// a longer escape sequence is not a complete key, so it does not match: the
// rest of the sequence would otherwise reach a pane. partial reports that the
// head is still arriving as part of some row's label.
func (t *tui) menuHint() (item, n int, partial bool) {
	if t.menu == nil || len(t.inbuf) == 0 {
		return -1, 0, false
	}
	prefix := t.km().PrefixBytes()
	seqs := make([][][]byte, len(t.menu.items))
	for i, it := range t.menu.items {
		if it.key == "" {
			continue
		}
		s, err := keymap.KeySequences(it.key, prefix)
		if err != nil {
			continue
		}
		seqs[i] = s
	}
	for _, s := range seqs {
		for _, seq := range s {
			if len(seq) > len(t.inbuf) && bytes.HasPrefix(seq, t.inbuf) {
				return -1, 0, true
			}
		}
	}
	run := escapeRun(t.inbuf)
	for i, s := range seqs {
		for _, seq := range s {
			if len(seq) == 0 || len(seq) < run {
				continue
			}
			if bytes.HasPrefix(t.inbuf, seq) {
				return i, len(seq), false
			}
		}
	}
	return -1, 0, false
}

// pickIndex reads a "pick-<n>" action's zero-based row. It reports false for
// any other action.
func pickIndex(action string) (int, bool) {
	rest := strings.TrimPrefix(action, "pick-")
	if rest == action || rest == "" {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 1 {
		return 0, false
	}
	return n - 1, true
}

func (t *tui) menuMove(step int) {
	if t.menu == nil || len(t.menu.items) == 0 {
		return
	}
	t.menu.sel = (t.menu.sel + step + len(t.menu.items)) % len(t.menu.items)
	t.dirty = true
}

func (t *tui) menuPick(i int) {
	if t.menu == nil || i < 0 || i >= len(t.menu.items) {
		t.closeMenu()
		return
	}
	item := t.menu.items[i]
	t.closeMenu()
	item.run()
}

// menuRow returns the item index at a zero-based point, or -1.
func (m *menu) itemAt(x, y int) int {
	if m == nil {
		return -1
	}
	if x < m.x+1 || x >= m.x+m.w-1 {
		return -1
	}
	i := y - (m.y + 1)
	if i < 0 || i >= len(m.items) {
		return -1
	}
	return i
}

// pickerKey consumes one key while the session picker is open. It returns false
// when it needs more bytes for an escape sequence.
func (t *tui) pickerKey() bool {
	if len(t.inbuf) == 0 {
		return true
	}
	action, n, state := t.km().Match("picker", t.inbuf)
	switch state {
	case keymap.Partial:
		if !t.pending {
			t.pending = true
			t.escAt = time.Now()
		}
		return false
	case keymap.Match:
		t.inbuf = append([]byte(nil), t.inbuf[n:]...)
		t.pending = false
	default:
		// An unbound key closes the picker.
		t.inbuf = t.inbuf[1:]
		t.pending = false
		t.closePicker()
		return true
	}
	switch action {
	case "down", "down-arrow":
		t.moveSel(1)
	case "up", "up-arrow":
		t.moveSel(-1)
	case "pick":
		t.pickSession()
	default:
		if i, ok := pickIndex(action); ok && i < len(t.sessions) {
			t.sel = i
			t.pickSession()
			return true
		}
		t.closePicker()
	}
	return true
}
