package planview

import (
	"bytes"
	"context"
	"dm/internal/cells"
	"dm/internal/plan"
	"dm/internal/segment"
	"dm/internal/theme"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The fleet view is a renderer over FleetModel. The list reads no plan and no
// state of its own: every fact on screen is in the model, and the only live
// read is the selected lane's preview on the refresh tick. An opened encounter
// is the exception: it keeps a whole viewModel, refreshed on the same tick, so
// the split shows the encounter view's own facts and not a copy of them.
//
// The frame is the runtime's: the table paints segment runs into a Screen, the
// columns are measured by cells, and the keys are the runtime's decoded Key
// events. Deferred work is a fleetCmd, so the loop that runs it is not this
// file's business. frame.go carries the one bridge still left: the program's
// tea.Model entry points, which run.go needs and which run-port deletes.

const (
	fleetSectionWorking = iota
	fleetSectionBlocked
	fleetSectionReady
	fleetSectionFailed
	fleetSectionSettled
)

// Sections in screen order. WORKING leads because the live lane is what an
// operator is watching, and a failed verdict is history: the fix that answered
// it never rewrites the failed unit, so failures would otherwise own the screen.
// FAILED and SETTLED fold to one row per encounter.
var fleetSectionDefs = []struct {
	label    string
	status   string
	folded   bool
	foldStat string // the status a folded summary carries, empty when it never folds
}{
	{"WORKING", "working", false, ""},
	{"BLOCKED", "blocked", false, ""},
	{"READY", "ready", false, ""},
	{"FAILED", "failed", true, "failed"},
	{"SETTLED", "done", true, "done"},
}

type fleetItem struct {
	row       plan.FleetRow
	encounter string
	label     string
	status    string
	summary   bool
	fold      string // the fold key a summary toggles, empty on a unit row
	broken    bool
	live      bool
	count     int
	err       string
	lastTouch time.Time
}

func fleetRowKey(row plan.FleetRow) string {
	return "row\x00" + row.Encounter + "\x00" + row.ID
}

func fleetItemKey(it fleetItem) string {
	if it.summary {
		return "summary\x00" + it.fold
	}
	if it.broken {
		return "broken\x00" + it.encounter
	}
	return fleetRowKey(it.row)
}

type fleetMsg struct {
	model         plan.FleetModel
	keep          string
	preview       string
	previewFor    string
	previewHeader string
	previewErr    string
	at            time.Time
}

type fleetNoticeMsg struct {
	text string
	err  error
}

// fleetEvent is one read's answer, wrapped so a read can report any of the
// fleet's messages without the loop naming their types.
type fleetEvent struct{ msg any }

// fleetProcess is a program the loop runs with the terminal in its hands: the
// hunk session, which no renderer can own. The loop reports the two notices.
type fleetProcess struct {
	args       []string
	dir        string
	doneText   string // the notice when the program exits clean
	errorLabel string // the notice's label when it does not
}

// fleetCmd is what a key or a tick asks the loop to do. Exactly one field is
// set; the zero value is nothing to do. A read runs off the key path, a process
// runs on the terminal, and quit ends the view.
type fleetCmd struct {
	read func() fleetEvent
	exec *fleetProcess
	quit bool
}

type fleetViewModel struct {
	interval time.Duration
	backend  string
	session  Session
	cache    *plan.FleetCache
	run      plan.CommandRunner
	// roots is every repo the aggregate spans, called once per refresh so a repo
	// that starts a plan after the view opens appears without a restart. Nil
	// reads the working directory's nearest .dungeon.
	roots func() []string
	// running drops every encounter with no unit in play.
	running bool

	model  plan.FleetModel
	err    error
	notice string
	// loading is set while the scan that fills model is in flight: the frame
	// says so in one line rather than claiming an empty fleet.
	loading bool
	// modelAt is when the shown snapshot was built. It is the only clock the
	// view holds, and the honest age of every fact the model carries.
	modelAt time.Time

	overlay string // "", "detail" or "actions"
	action  int

	expanded map[string]bool

	// plan is the encounter opened under the fleet, nil when closed. focus is
	// "fleet" or "plan": the plan keeps the whole viewModel, so the innards of
	// a running encounter are one enter away and need no second process.
	plan        *viewModel
	planName    string
	planLoading bool
	want        string
	focus       string

	cursor int

	preview       string
	previewFor    string
	previewHeader string
	previewErr    string

	width  int
	height int
}

// fleetViewSpec is how the fleet view is opened: its tick, its backend, and the
// roots and filter the aggregate reads. A nil Roots is the model's default.
type fleetViewSpec struct {
	Interval time.Duration
	Backend  string
	Roots    func() []string
	Running  bool
}

func newFleetViewModel(spec fleetViewSpec) fleetViewModel {
	return fleetViewModel{
		interval: spec.Interval,
		backend:  spec.Backend,
		roots:    spec.Roots,
		running:  spec.Running,
		cache:    &plan.FleetCache{},
		expanded: map[string]bool{},
		width:    120,
		height:   30,
	}
}

// callRoots calls a roots function, nil-safe: a nil one is the model's own
// default, the working directory's nearest .dungeon. A roots read that fails is
// the caller's to answer with an empty, non-nil slice, which the model reads as
// no plans.
func callRoots(roots func() []string) []string {
	if roots == nil {
		return nil
	}
	return roots()
}

// refresh builds the snapshot read. The loop runs it off the key path and hands
// the fleetMsg back through update: this file starts no goroutine.
func (m fleetViewModel) refresh() fleetCmd {
	backend, keep := m.backend, m.selectedKey()
	expanded := m.expanded
	cache, run := m.cache, m.run
	roots, running := m.roots, m.running
	return fleetCmd{read: func() fleetEvent {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		// The roots are read per scan, not at open: a repo that starts a plan
		// while the view is up appears on the next tick.
		model := plan.BuildFleetModel(ctx, plan.FleetOptions{
			Roots:       callRoots(roots),
			RunningOnly: running,
			Run:         run,
			Cache:       cache,
		})
		at := time.Now()
		if keep == "" {
			keep = fleetFirstKey(model, expanded)
		}
		var preview, forKey, header, previewErr string
		// The plan pane owns the rows the preview would use, so skip the pane
		// capture while it is open and pay for it again once the split closes.
		if m.plan == nil {
			preview, forKey, header, previewErr = fleetPreview(ctx, m.session, backend, model, keep)
		}
		return fleetEvent{msg: fleetMsg{
			model:         model,
			keep:          keep,
			preview:       preview,
			previewFor:    forKey,
			previewHeader: header,
			previewErr:    previewErr,
			at:            at,
		}}
	}}
}

// update applies one message the loop feeds back and returns the work that
// message asks for.
func (m fleetViewModel) update(msg any) (fleetViewModel, []fleetCmd) {
	switch msg := msg.(type) {
	case fleetEvent:
		return m.update(msg.msg)

	case fleetMsg:
		m.loading = false
		m.model = msg.model
		if msg.keep == "" {
			msg.keep = fleetFirstKey(msg.model, m.expanded)
		}
		m.rebuildOrder(msg.keep)
		m.preview = msg.preview
		m.previewFor = msg.previewFor
		m.previewHeader = msg.previewHeader
		m.previewErr = msg.previewErr
		m.modelAt = msg.at
		m.err = nil
		return m, nil

	case refreshedMsg:
		// The plan pane's own loads arrive here. The fleet model sends fleetMsg,
		// so the two never mix.
		if m.plan == nil {
			return m, nil
		}
		*m.plan = m.plan.applyRefresh(msg)
		m.planLoading = false
		if m.want != "" {
			m.plan.rebuildOrder(m.want)
			m.want = ""
		}
		return m, nil

	case fleetNoticeMsg:
		if msg.err != nil {
			m.notice = msg.text + ": " + msg.err.Error()
		} else {
			m.notice = msg.text
		}
		return m, nil

	case Key:
		return m, m.key(msg)
	}
	return m, nil
}

// onTick is one refresh tick: the fleet's snapshot and the open plan's, on the
// same tick so the split never drifts against itself. The loop owns the timer.
func (m fleetViewModel) onTick() (fleetViewModel, []fleetCmd) {
	cmds := []fleetCmd{m.refresh()}
	if cmd := m.planCmd(); cmd.read != nil {
		cmds = append(cmds, cmd)
	}
	return m, cmds
}

func (m *fleetViewModel) key(k Key) []fleetCmd {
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

type fleetAction struct {
	key   string
	label string
}

var fleetActions = []fleetAction{
	{"f", "jump to the lane"},
	{"h", "open the hunk session"},
	{"c", "copy the pane id"},
	{"e", "expand or fold failed and settled units"},
}

func (m *fleetViewModel) actionKey(k Key) []fleetCmd {
	key := k.Name
	// The key printed in the box runs its action. Only j, k and enter move the
	// cursor, so a named shortcut needs no second keypress.
	for i, action := range fleetActions {
		if key == action.key {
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
		switch fleetActions[m.action].key {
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
func (m *fleetViewModel) planKey(k Key) []fleetCmd {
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
	return fleetCmd{exec: &fleetProcess{
		args:       []string{"hunk", "diff"},
		dir:        dir,
		doneText:   "closed the hunk session",
		errorLabel: "hunk",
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

type fleetGroup struct {
	name  string
	touch time.Time
	err   string
}

func fleetGroups(model plan.FleetModel) []fleetGroup {
	groups := map[string]fleetGroup{}
	for _, enc := range model.Encounters {
		g := groups[enc.Name]
		g.name = enc.Name
		if enc.LastTouch.After(g.touch) {
			g.touch = enc.LastTouch
		}
		if enc.Err != "" {
			g.err = enc.Err
		}
		groups[enc.Name] = g
	}
	for _, row := range model.Rows {
		g := groups[row.Encounter]
		g.name = row.Encounter
		if row.LastTouch.After(g.touch) {
			g.touch = row.LastTouch
		}
		groups[row.Encounter] = g
	}
	out := make([]fleetGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].touch.Equal(out[j].touch) {
			return out[i].touch.After(out[j].touch)
		}
		return out[i].name < out[j].name
	})
	return out
}

// fleetSectionCounts totals the units behind each section. A folded row stands
// for every unit it hides, so the count is the work, not the line count.
func fleetSectionCounts(items []fleetItem) map[int]int {
	counts := map[int]int{}
	for _, it := range items {
		n := 1
		if it.summary {
			n = it.count
		}
		counts[fleetSectionOf(it.status)] += n
	}
	return counts
}

func fleetSectionOf(status string) int {
	switch status {
	case "working":
		return fleetSectionWorking
	case "blocked", "unreadable":
		return fleetSectionBlocked
	case "failed":
		return fleetSectionFailed
	case "done", "canceled":
		return fleetSectionSettled
	default:
		return fleetSectionReady
	}
}

// fleetItems orders the screen: sections top to bottom, and inside a section the
// freshest unit first, so the newest work of every encounter leads together.
func fleetItems(model plan.FleetModel, expanded map[string]bool) []fleetItem {
	var items []fleetItem
	for section, def := range fleetSectionDefs {
		var in []fleetItem
		if def.folded {
			in = fleetFoldedItems(model, section, expanded)
		} else {
			for _, row := range model.Rows {
				if fleetSectionOf(row.Status) == section {
					in = append(in, fleetRowItem(row))
				}
			}
			if section == fleetSectionBlocked {
				in = append(in, fleetBrokenItems(model)...)
			}
		}
		sort.SliceStable(in, func(i, j int) bool {
			if in[i].lastTouch.Equal(in[j].lastTouch) {
				return in[i].encounter < in[j].encounter
			}
			return in[i].lastTouch.After(in[j].lastTouch)
		})
		items = append(items, in...)
	}
	return items
}

func fleetRowItem(row plan.FleetRow) fleetItem {
	return fleetItem{
		row:       row,
		encounter: row.Encounter,
		label:     row.ID,
		status:    row.Status,
		lastTouch: fleetRowTouch(row),
	}
}

// fleetRowTouch is when the unit itself moved. A state that recorded no
// timestamp falls back to the encounter's touch, which is the newest it can know.
func fleetRowTouch(row plan.FleetRow) time.Time {
	if row.UnitTouch.IsZero() {
		return row.LastTouch
	}
	return row.UnitTouch
}

// fleetFoldKey names one encounter's fold in one section, so FAILED and SETTLED
// open and close independently.
func fleetFoldKey(encounter string, section int) string {
	return fmt.Sprintf("%s\x00%d", encounter, section)
}

// fleetFoldCursorKey names the row the cursor lands on after a fold toggle: the
// first item of the same encounter in the same section, which is the summary
// that replaced the units or the first unit it revealed.
func fleetFoldCursorKey(items []fleetItem, it fleetItem) string {
	section := fleetSectionOf(it.status)
	for _, other := range items {
		if other.encounter == it.encounter && fleetSectionOf(other.status) == section {
			return fleetItemKey(other)
		}
	}
	return ""
}

// fleetFoldedItems folds one encounter's units of a section into one row. A
// failed round keeps its verdict in the state forever: the fix that answers it
// is a later unit, so a listed failure would read as work still outstanding.
func fleetFoldedItems(model plan.FleetModel, section int, expanded map[string]bool) []fleetItem {
	byEncounter := map[string][]plan.FleetRow{}
	var order []string
	for _, row := range model.Rows {
		if fleetSectionOf(row.Status) != section {
			continue
		}
		if _, ok := byEncounter[row.Encounter]; !ok {
			order = append(order, row.Encounter)
		}
		byEncounter[row.Encounter] = append(byEncounter[row.Encounter], row)
	}
	var items []fleetItem
	for _, name := range order {
		rows := byEncounter[name]
		if expanded[fleetFoldKey(name, section)] {
			for _, row := range rows {
				items = append(items, fleetRowItem(row))
			}
			continue
		}
		items = append(items, fleetItem{
			encounter: name,
			label:     name,
			status:    fleetSectionDefs[section].foldStat,
			summary:   true,
			fold:      fleetFoldKey(name, section),
			live:      fleetEncounterLive(model, name),
			count:     len(rows),
			lastTouch: fleetNewestTouch(rows),
		})
	}
	return items
}

// fleetBrokenItems names every encounter the fleet could not read. There is no
// unit to hang the error on, so the row carries the encounter's name.
func fleetBrokenItems(model plan.FleetModel) []fleetItem {
	var items []fleetItem
	for _, g := range fleetGroups(model) {
		if g.err == "" {
			continue
		}
		items = append(items, fleetItem{
			encounter: g.name,
			label:     g.name,
			status:    "unreadable",
			broken:    true,
			err:       g.err,
			lastTouch: g.touch,
		})
	}
	return items
}

// fleetEncounterLive reports whether the encounter still has a unit in play: a
// lane running, a blocked unit, or a unit ready to start. Settled and failed
// units are neither, so a fold over them can say nothing is live.
func fleetEncounterLive(model plan.FleetModel, encounter string) bool {
	for _, row := range model.Rows {
		if row.Encounter != encounter {
			continue
		}
		switch fleetSectionOf(row.Status) {
		case fleetSectionWorking, fleetSectionBlocked, fleetSectionReady:
			return true
		}
	}
	return false
}

func fleetNewestTouch(rows []plan.FleetRow) time.Time {
	var newest time.Time
	for _, row := range rows {
		if at := fleetRowTouch(row); at.After(newest) {
			newest = at
		}
	}
	return newest
}

func (m fleetViewModel) items() []fleetItem {
	return fleetItems(m.model, m.expanded)
}

func fleetFirstKey(model plan.FleetModel, expanded map[string]bool) string {
	for _, it := range fleetItems(model, expanded) {
		if !it.summary {
			return fleetItemKey(it)
		}
	}
	if items := fleetItems(model, expanded); len(items) > 0 {
		return fleetItemKey(items[0])
	}
	return ""
}

// fleetPreview reads the selected lane's pane, or its report when the lane is
// gone. It is called once per refresh tick, never from a key handler.
func fleetPreview(ctx context.Context, session Session, backend string, model plan.FleetModel, key string) (text, forKey, header, errText string) {
	row, ok := fleetRowByKey(model, key)
	if !ok {
		return "", "", "", ""
	}
	forKey = key
	report := fleetReportText(model, row)
	if row.Pane == "" {
		if report != "" {
			return report, forKey, "report " + row.ID + " · not live",
				"no live lane: the report stands in for the pane"
		}
		return "", forKey, "no live lane", "no live lane and no report"
	}
	h, err := session.open(backend)
	if err == nil {
		readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		out, readErr := h.Read(readCtx, row.Pane)
		cancel()
		if readErr == nil {
			return out, forKey, "lane " + row.Pane, ""
		}
		err = readErr
	}
	if report != "" {
		return report, forKey, "report " + row.ID + " · not live",
			"lane unreadable, the report stands in for the pane: " + err.Error()
	}
	return "", forKey, "lane " + row.Pane, err.Error()
}

func fleetRowByKey(model plan.FleetModel, key string) (plan.FleetRow, bool) {
	for _, row := range model.Rows {
		if fleetRowKey(row) == key {
			return row, true
		}
	}
	return plan.FleetRow{}, false
}

func fleetReportText(model plan.FleetModel, row plan.FleetRow) string {
	path := fleetReportPath(model, row)
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func fleetReportPath(model plan.FleetModel, row plan.FleetRow) string {
	for _, enc := range model.Encounters {
		if enc.Name == row.Encounter || filepath.Base(filepath.Dir(enc.Path)) == row.Encounter {
			return filepath.Join(filepath.Dir(enc.Path), "reports", row.ID+".md")
		}
	}
	return ""
}

func fleetLane(row plan.FleetRow) string {
	lane := row.Minion
	if row.Role != "" {
		if lane != "" {
			lane += " "
		}
		lane += row.Role
	}
	if lane == "" {
		return "-"
	}
	return lane
}

// The view draws two different nothings. fleetNone means the row never carried
// the field: a unit with no worktree has no diff to measure. fleetUnknown means
// the fact should exist and was not read, because a source failed or the state
// never recorded it. A zero is neither.
const (
	fleetUnknown = "?"
	fleetNone    = "-"
)

func orUnknown(s string) string {
	if s == "" {
		return fleetUnknown
	}
	return s
}

func fleetPane(row plan.FleetRow) string { return orUnknown(row.Pane) }

func fleetBranch(row plan.FleetRow) string { return orUnknown(row.Branch) }

// fleetChanged is the uncommitted diff worktrunk reports, never the branch's
// own commits. A row with a worktree and no worktrunk fact has an unknown
// diff, not a zero one.
func fleetChanged(row plan.FleetRow) string {
	if row.WT == nil {
		if row.Worktree == "" {
			return fleetNone
		}
		return fleetUnknown
	}
	added, deleted := fleetUnknown, fleetUnknown
	if row.WT.Added != nil {
		added = fmt.Sprint(*row.WT.Added)
	}
	if row.WT.Deleted != nil {
		deleted = fmt.Sprint(*row.WT.Deleted)
	}
	return "+" + added + "/-" + deleted
}

// A folded summary names an encounter, not a unit. It never carried a pane, a
// branch, a lane or a diff, so it must not draw the unknown glyph for them.
func fleetItemLane(it fleetItem) string {
	if it.summary {
		return ""
	}
	return fleetLane(it.row)
}

func fleetItemPane(it fleetItem) string {
	if it.summary {
		return ""
	}
	return fleetPane(it.row)
}

func fleetItemBranch(it fleetItem) string {
	if it.summary {
		return ""
	}
	return fleetBranch(it.row)
}

func fleetItemChanged(it fleetItem) string {
	if it.summary {
		return ""
	}
	return fleetChanged(it.row)
}

// A folded summary and a broken plan are one encounter each, so neither draws
// the repo of a unit it does not have.
func fleetItemRepo(model plan.FleetModel, it fleetItem) string {
	if it.summary || it.broken {
		return ""
	}
	return fleetRepoLabel(model, it.row)
}

// fleetAheadDirty is written once, at spawn, and never refreshed. A row with no
// worktree recorded neither, so it knows neither.
func fleetAheadDirty(row plan.FleetRow) string {
	if row.Worktree == "" {
		return "unknown, never recorded"
	}
	return fmt.Sprintf("%d / %d, recorded at spawn, never refreshed, no timestamp", row.Ahead, row.Dirty)
}

func fleetChecks(checks *plan.FleetChecks) string {
	if checks == nil {
		return "no result"
	}
	status := checks.Status
	if status == "" {
		status = "unknown"
	}
	if checks.Stale {
		status += " (stale, not the current head)"
	}
	return status
}

func fleetPR(pr *plan.FleetPR) string {
	if pr == nil {
		return fleetNone
	}
	out := fmt.Sprintf("#%d %s", pr.Number, orUnknown(pr.Review))
	switch {
	case pr.Mergeable == nil:
		out += " · mergeable unknown"
	case *pr.Mergeable:
		out += " · mergeable"
	default:
		out += " · not mergeable"
	}
	return out
}

// fleetSourceLine names every source and whether it answered. A source that
// failed feeds no column, so the header must say which one and why. The age is
// the snapshot's: it is the only clock the view holds.
func fleetSourceLine(model plan.FleetModel, at time.Time) string {
	if at.IsZero() {
		// No scan has landed: the empty model's sources say nothing about the
		// tools, so the row claims nothing rather than calling them dead.
		return "sources  not read yet"
	}
	parts := []string{
		fleetSourceState("wt", model.Sources.Worktrunk, fmt.Sprintf("cached up to %s", plan.FleetWTCacheTTL)),
		fleetSourceState("hunk", model.Sources.Hunk, ""),
	}
	if !at.IsZero() {
		parts = append(parts, "snapshot "+fleetAge(at))
	}
	parts = append(parts, "changed is the uncommitted diff")
	return "sources  " + strings.Join(parts, " · ")
}

func fleetSourceState(name string, src plan.FleetSource, note string) string {
	if src.Available {
		if note != "" {
			return name + " ok (" + note + ")"
		}
		return name + " ok"
	}
	why := src.Err
	if why == "" {
		why = "no answer"
	}
	return name + " unavailable: " + why
}

// fleetMissingState names encounters with no state.json. LoadState answers an
// empty state with no error and UnitStatus then answers "planned", so without
// this the view would claim a state that was never written.
func fleetMissingState(model plan.FleetModel) []string {
	var missing []string
	for _, enc := range model.Encounters {
		if enc.Path == "" || enc.Err != "" {
			continue
		}
		if _, err := os.Stat(plan.StatePath(enc.Path)); os.IsNotExist(err) {
			missing = append(missing, enc.Name)
		}
	}
	return missing
}

func fleetStateMissing(model plan.FleetModel, encounter string) bool {
	for _, enc := range model.Encounters {
		if enc.Name != encounter || enc.Path == "" || enc.Err != "" {
			continue
		}
		_, err := os.Stat(plan.StatePath(enc.Path))
		return os.IsNotExist(err)
	}
	return false
}

func fleetAge(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return plan.Age(t.UTC().Format(time.RFC3339))
}

func fleetDid(row plan.FleetRow) string {
	if row.LastReport != nil {
		return "report " + fleetAge(*row.LastReport)
	}
	if row.Status != "" {
		return "status " + row.Status
	}
	return "-"
}

func fleetItemDid(it fleetItem) string {
	if it.broken {
		return plan.Truncate(collapseSpace(it.err), 60)
	}
	if it.summary {
		if it.live {
			return fmt.Sprintf("%d %s", it.count, fleetFoldedNoun(it))
		}
		return fmt.Sprintf("%d %s, nothing live", it.count, fleetFoldedNoun(it))
	}
	return fleetDid(it.row)
}

// fleetFoldedNoun names what a folded row counts. A failure is a recorded
// verdict, not a queue: the units it folded have already had their say.
func fleetFoldedNoun(it fleetItem) string {
	if fleetSectionOf(it.status) == fleetSectionFailed {
		return "failed"
	}
	return "settled"
}

// --- the runs the table paints ---------------------------------------------

// fleetTheme is the palette every run carries. The fleet view is one of the
// renderers stage 3 moved off the old style layer: its colours are the theme's
// now, so a
// theme file restyles the table with the rail and the client.
var fleetTheme = theme.DefaultTheme()

// Every run carries a foreground and a ground: segment.Write paints both, so a
// run that named neither would inherit whatever the last one left.

func fleetPlain(text string) segment.Seg {
	return segment.Seg{Text: text, FG: fleetTheme.Palette.RailText, BG: fleetTheme.Palette.RailBG}
}

func fleetDim(text string) segment.Seg {
	return segment.Seg{Text: text, FG: fleetTheme.Palette.RailDim, BG: fleetTheme.Palette.RailBG}
}

func fleetBold(text string) segment.Seg {
	return segment.Seg{Text: text, FG: fleetTheme.Palette.RailText, BG: fleetTheme.Palette.RailBG, Bold: true}
}

// fleetSection is the section chip and the PREVIEW head: bold and quiet, so it
// names a group without competing with the rows under it.
func fleetSection(text string) segment.Seg {
	return segment.Seg{Text: text, FG: fleetTheme.Palette.RailHeader, BG: fleetTheme.Palette.RailBG, Bold: true}
}

// fleetSelected is the row under the cursor: the theme's focus ground, which is
// the rail's own selected-row idiom. segment has no reverse attribute.
func fleetSelected(text string) segment.Seg {
	return segment.Seg{Text: text, FG: fleetTheme.Palette.RailText, BG: fleetTheme.Palette.RailFocusBG, Bold: true}
}

// fleetStatusRGB maps a unit status to the colour its cell paints, from the
// theme's own state colours and accents. The families stay the ones the old
// 256-colour styles used: live amber, ready cyan, blocked red, failed orange,
// done green, unproven violet, and quiet dim for a unit with nothing to say.
func fleetStatusRGB(status string) theme.RGB {
	states := fleetTheme.States
	switch status {
	case "working":
		return states["working"].Colour
	case "ready":
		return states["idle"].Colour
	case "blocked", "unreadable", "rejected":
		return states["blocked"].Colour
	case "failed":
		return fleetTheme.Accents[4]
	case "done":
		return states["done"].Colour
	case "unproven":
		return fleetTheme.Accents[2]
	case "waiting", "canceled":
		return fleetTheme.Palette.RailDim
	}
	// planned, and any status the view does not know, read as ordinary text:
	// the old table had no style for them either.
	return fleetTheme.Palette.RailText
}

// fleetStatusBold is the weight the old styles gave a live or failed status.
func fleetStatusBold(status string) bool {
	switch status {
	case "working", "blocked", "failed", "unreadable", "rejected":
		return true
	}
	return false
}

func fleetStatus(status, text string) segment.Seg {
	return segment.Seg{
		Text: text,
		FG:   fleetStatusRGB(status),
		BG:   fleetTheme.Palette.RailBG,
		Bold: fleetStatusBold(status),
	}
}

// fleetRule is the full-width rule under the header and above the footer.
func (m fleetViewModel) fleetRule() []segment.Seg {
	return []segment.Seg{fleetDim(strings.Repeat("─", max(0, m.width)))}
}

// fleetSpread puts left and right on one row, right flush against the width,
// with one cell between them when they would otherwise touch.
func fleetSpread(left, right []segment.Seg, width int) []segment.Seg {
	gap := width - segment.SegCells(left) - segment.SegCells(right)
	gap = max(gap, 1)
	out := append(append([]segment.Seg{}, left...), fleetPlain(strings.Repeat(" ", gap)))
	return append(out, right...)
}

// fleetWindow keeps the cursor visible in a fixed number of rows.
func fleetWindow(rows [][]segment.Seg, cursor, n int) [][]segment.Seg {
	if len(rows) <= n {
		return rows
	}
	start := cursor - n/2
	if start < 0 {
		start = 0
	}
	if start+n > len(rows) {
		start = len(rows) - n
	}
	return rows[start : start+n]
}

// fleetBox draws a border round content that is inner cells wide, one cell of
// padding each side. A content row longer than inner is clipped and a shorter
// one is padded, so every row of the box is the same width.
func fleetBox(rows [][]segment.Seg, inner int, border theme.RGB) [][]segment.Seg {
	edge := func(text string) segment.Seg {
		return segment.Seg{Text: text, FG: border, BG: fleetTheme.Palette.RailBG}
	}
	run := func(n int) segment.Seg {
		return segment.Seg{Text: strings.Repeat(fleetTheme.Glyphs.BorderHorizontal, max(0, n)), FG: border, BG: fleetTheme.Palette.RailBG}
	}
	out := make([][]segment.Seg, 0, len(rows)+2)
	out = append(out, []segment.Seg{
		edge(fleetTheme.Glyphs.BorderTopLeft),
		run(inner + 2),
		edge(fleetTheme.Glyphs.BorderTopRight),
	})
	for _, row := range rows {
		row = segment.ClipSegs(row, inner)
		if pad := inner - segment.SegCells(row); pad > 0 {
			row = append(row, fleetPlain(strings.Repeat(" ", pad)))
		}
		line := []segment.Seg{edge(fleetTheme.Glyphs.BorderVertical), fleetPlain(" ")}
		line = append(append(line, row...), fleetPlain(" "), edge(fleetTheme.Glyphs.BorderVertical))
		out = append(out, line)
	}
	out = append(out, []segment.Seg{
		edge(fleetTheme.Glyphs.BorderBottomLeft),
		run(inner + 2),
		edge(fleetTheme.Glyphs.BorderBottomRight),
	})
	return out
}

// fleetOverlay lays box over the last rows of body, flush right. It replaces the
// covered row whole, as the old overlay did: the box needs its air, and a
// half covered row reads as neither.
func fleetOverlay(body, box [][]segment.Seg, width int) [][]segment.Seg {
	out := append([][]segment.Seg{}, body...)
	pad := max(0, width-fleetMaxCells(box))
	offset := len(out) - len(box)
	for i, line := range box {
		y := offset + i
		if y < 0 || y >= len(out) {
			continue
		}
		row := []segment.Seg{fleetPlain(strings.Repeat(" ", pad))}
		out[y] = append(row, line...)
	}
	return out
}

// fleetMaxCells is the widest row of a block, in cells.
func fleetMaxCells(rows [][]segment.Seg) int {
	w := 0
	for _, row := range rows {
		w = max(w, segment.SegCells(row))
	}
	return w
}

// --- the table --------------------------------------------------------------

// fleetRepoOf labels one repo: the plan's project when it set one, else the
// repo directory's name. A plan that names no repo has no label.
func fleetRepoOf(project, repo string) string {
	if project != "" {
		return project
	}
	if repo == "" {
		return ""
	}
	return filepath.Base(repo)
}

// fleetRepoLabel labels the repo one row belongs to. The project lives on the
// encounter, so the row's own repo picks the encounter: two roots can hold an
// encounter of the same name in different repos. A row whose encounter is not in
// the model falls back to its repo alone.
func fleetRepoLabel(model plan.FleetModel, row plan.FleetRow) string {
	for _, enc := range model.Encounters {
		if enc.Name == row.Encounter && enc.Repo == row.Repo {
			return fleetRepoOf(enc.Project, enc.Repo)
		}
	}
	return fleetRepoOf("", row.Repo)
}

// fleetRepoLabels is every repo the model spans. It is derived from the
// encounters, so the header count and the column agree, and a broken encounter,
// which names no repo, adds nothing.
func fleetRepoLabels(model plan.FleetModel) map[string]bool {
	labels := map[string]bool{}
	for _, enc := range model.Encounters {
		if label := fleetRepoOf(enc.Project, enc.Repo); label != "" {
			labels[label] = true
		}
	}
	return labels
}

// multiRepo reports whether the model spans more than one repo. Only then does
// the frame paint the repo column and the repo count: a single repo, which is
// every fleet before --all, draws the frame it always did.
func (m fleetViewModel) multiRepo() bool {
	return len(fleetRepoLabels(m.model)) > 1
}

// fleetCountsLine is the header's right side: how much the view holds, and the
// repo count once the aggregate spans more than one.
func fleetCountsLine(model plan.FleetModel) string {
	line := fmt.Sprintf("%d encounters · %d units", len(model.Encounters), len(model.Rows))
	if n := len(fleetRepoLabels(model)); n > 1 {
		line += fmt.Sprintf(" · %d repos", n)
	}
	return line
}

type fleetMetrics struct {
	status  int
	repo    int
	id      int
	lane    int
	pane    int
	branch  int
	changed int
	age     int
}

// metrics measures the columns for the rows about to be drawn. Each column is
// as wide as its widest cell, with the cap the operator's eye needs and the
// floor that keeps a column from vanishing when no row fills it.
func (m fleetViewModel) metrics(items []fleetItem) fleetMetrics {
	mt := fleetMetrics{status: 6, id: 4, lane: 4, pane: 4, branch: 4, changed: 6, age: 4}
	multi := m.multiRepo()
	if multi {
		mt.repo = 4
	}
	for _, it := range items {
		mt.status = max(mt.status, cells.Cells(it.status))
		if multi {
			mt.repo = max(mt.repo, cells.Cells(fleetItemRepo(m.model, it)))
		}
		mt.id = max(mt.id, cells.Cells(it.label))
		mt.lane = max(mt.lane, cells.Cells(fleetItemLane(it)))
		mt.pane = max(mt.pane, cells.Cells(fleetItemPane(it)))
		mt.branch = max(mt.branch, cells.Cells(fleetItemBranch(it)))
		mt.changed = max(mt.changed, cells.Cells(fleetItemChanged(it)))
		mt.age = max(mt.age, cells.Cells(fleetAge(it.lastTouch)))
	}
	mt.repo = min(mt.repo, 16)
	mt.id = min(mt.id, 28)
	mt.lane = min(mt.lane, 20)
	mt.pane = min(mt.pane, 8)
	mt.branch = min(mt.branch, 26)
	return mt
}

// rowLine draws one row: seven fixed cells and the did column. A cell longer
// than its column is elided with the theme's mark. The assembled row can still
// outrun a narrow terminal, so the last rule is the frame's: the cursor row is
// elided with a mark and padded to the edge, and every other row is clipped
// where the old frame clamp cut it, without one.
func (m fleetViewModel) rowLine(it fleetItem, mt fleetMetrics, width int, selected bool) []segment.Seg {
	status := cells.Pad(cells.Elide(it.status, mt.status), mt.status)
	repo := cells.Pad(cells.Elide(fleetItemRepo(m.model, it), mt.repo), mt.repo)
	id := cells.Pad(cells.Elide(it.label, mt.id), mt.id)
	lane := cells.Pad(cells.Elide(fleetItemLane(it), mt.lane), mt.lane)
	pane := cells.Pad(cells.Elide(fleetItemPane(it), mt.pane), mt.pane)
	branch := cells.Pad(cells.Elide(fleetItemBranch(it), mt.branch), mt.branch)
	changed := cells.Pad(cells.Elide(fleetItemChanged(it), mt.changed), mt.changed)
	when := cells.Pad(cells.Elide(fleetAge(it.lastTouch), mt.age), mt.age)
	did := fleetItemDid(it)
	cellsIn := []string{status}
	// The repo column sits where an encounter column would, ahead of the unit:
	// the encounter is already the section's own grouping.
	if mt.repo > 0 {
		cellsIn = append(cellsIn, repo)
	}
	cellsIn = append(cellsIn, id, lane, pane, branch, changed, when, did)
	plain := strings.Join(cellsIn, "  ")
	plain = cells.Elide(plain, max(1, width))
	if selected {
		// The cursor covers the whole row, so the ground reaches the frame edge.
		return []segment.Seg{fleetSelected(cells.Pad(plain, width))}
	}
	state := it.status
	if it.broken {
		state = "blocked"
	}
	runs := []segment.Seg{fleetStatus(state, status), fleetPlain("  ")}
	if mt.repo > 0 {
		runs = append(runs, fleetDim(repo), fleetPlain("  "))
	}
	runs = append(runs,
		fleetBold(id), fleetPlain("  "),
		fleetDim(lane+"  "+pane+"  "+branch+"  "+changed+"  "+when+"  "+did),
	)
	return segment.ClipSegs(runs, max(1, width))
}

func (m fleetViewModel) listLines(width int) ([][]segment.Seg, int) {
	if m.loading {
		// One line, the way the plan pane names its own load: an empty table
		// must not read as an empty fleet.
		return [][]segment.Seg{{fleetDim(plan.Truncate("loading the fleet …", max(1, width)))}}, 0
	}
	items := m.items()
	if len(items) == 0 {
		return [][]segment.Seg{{fleetDim("no encounters under .dungeon")}}, 0
	}
	mt := m.metrics(items)
	var lines [][]segment.Seg
	cursorLine := 0
	selected := m.selectedKey()
	section := -1
	sectionCount := fleetSectionCounts(items)
	for _, it := range items {
		sec := fleetSectionOf(it.status)
		if sec != section {
			if section != -1 {
				lines = append(lines, nil)
			}
			lines = append(lines, []segment.Seg{
				fleetSection(fmt.Sprintf("%s %d", fleetSectionDefs[sec].label, sectionCount[sec])),
			})
			section = sec
		}
		if fleetItemKey(it) == selected {
			cursorLine = len(lines)
		}
		lines = append(lines, m.rowLine(it, mt, width, fleetItemKey(it) == selected))
	}
	return lines, cursorLine
}

// --- the frame --------------------------------------------------------------

// fleetRow is one row of the frame. runs are what the fleet paints, on the rail
// ground the table uses; painted says text is a row another renderer already
// painted, escapes and all, and the frame must not repaint it. The two never
// mix on a row: the plan pane is a block of its own rows.
type fleetRow struct {
	runs    []segment.Seg
	text    string
	painted bool
}

// fleetRuns wraps rows the table painted, so a block of them can stand in a
// frame that also carries rows handed in already painted.
func fleetRuns(rows [][]segment.Seg) []fleetRow {
	out := make([]fleetRow, len(rows))
	for i, row := range rows {
		out[i] = fleetRow{runs: row}
	}
	return out
}

// fit clips the row to width and pads it to it. A row the fleet paints reaches
// the frame edge on the rail ground; a row another renderer painted keeps its
// own SGR and takes plain spaces after it, so no ground is forced on it.
func (r fleetRow) fit(width int) fleetRow {
	if r.painted {
		r.text = padVisible(clipVisible(r.text, width), width)
		return r
	}
	r.runs = segment.ClipSegs(r.runs, width)
	if pad := width - segment.SegCells(r.runs); pad > 0 {
		r.runs = append(r.runs, fleetPlain(strings.Repeat(" ", pad)))
	}
	return r
}

// write hands the row to the screen: a painted row goes in as it was painted, a
// table row as runs the screen paints.
func (r fleetRow) write(s *Screen, y int) {
	if r.painted {
		s.Raw(0, y, r.text)
		return
	}
	s.Row(0, y, r.runs)
}

// render is the whole frame, top down, before the frame is clipped to the
// window. View paints it as text; fill writes it into the runtime's Screen.
func (m fleetViewModel) render() []fleetRow {
	if m.err != nil {
		return fleetRuns([][]segment.Seg{
			{fleetBold("dungeon fleet")},
			nil,
			{fleetPlain(m.err.Error())},
			nil,
			{fleetDim("r retry · q quit")},
			nil,
		})
	}
	if m.overlay == "detail" {
		// The card is a full frame: a card squeezed into the top third is
		// unreadable, and esc brings the split back.
		out := m.header()
		out = append(out, m.detailOverlay()...)
		return fleetRuns(append(out, m.footer()...))
	}
	if m.plan != nil {
		return m.splitView()
	}
	out := m.header()
	if m.overlay == "actions" {
		return fleetRuns(append(out, append(fleetOverlay(m.listBody(), m.actionBox(), m.width), m.footer()...)...))
	}
	return fleetRuns(append(out, append(m.listBody(), m.footer()...)...))
}

// rows is the frame clipped to the window: a frame one line taller than the
// screen scrolls the alt screen and pushes the header off the top, and the
// operator then loses the counts they were reading. The clamp is the guarantee:
// the renderer may be wrong about its budget, the frame still fits.
func (m fleetViewModel) rows() []fleetRow {
	out := m.render()
	if m.height > 0 && len(out) > m.height {
		out = out[:m.height]
	}
	if m.width > 0 {
		for i := range out {
			// Every row reaches the frame edge: the block's rule is the full
			// width, and a row that stopped short would leave the ground behind
			// it to the terminal.
			out[i] = out[i].fit(m.width)
		}
	}
	return out
}

// fill paints the frame into s, one row per screen row. The loop owns the screen
// transitions and the write; this only fills the rows.
func (m fleetViewModel) fill(s *Screen) {
	if s == nil {
		return
	}
	m.width, m.height = s.Cols, s.Rows
	for y, row := range m.rows() {
		if y >= s.Rows {
			break
		}
		row.write(s, y)
	}
}

// View is the frame as text with the runs' escapes: what --once prints and what
// the program in frame.go draws.
func (m fleetViewModel) View() string {
	rows := m.rows()
	var buf bytes.Buffer
	for i, row := range rows {
		if i > 0 {
			buf.WriteByte('\n')
		}
		if row.painted {
			buf.WriteString(row.text)
			continue
		}
		for _, s := range row.runs {
			segment.Write(&buf, s)
		}
	}
	return buf.String()
}

// splitView puts the fleet on top and the open plan underneath. The plan keeps
// its own header, its own footer and its own keys: the split is a geometry,
// not a second renderer.
func (m fleetViewModel) splitView() []fleetRow {
	if m.height < 16 {
		// Too short for two panes: the plan takes the frame, and the fleet keeps
		// only the footer hint that names it.
		out := m.planPane(max(4, m.height-2))
		return append(out, fleetRuns(m.footer())...)
	}
	fleetH, planH := m.splitHeights()
	if m.overlay == "actions" {
		// The box needs its rows, and the plan lends them while it is open.
		fleetH = min(max(fleetH, 10), max(3, m.height-9))
		planH = max(4, m.height-fleetH-2)
	}
	top := m.fleetPane(fleetH)
	if m.overlay == "actions" {
		top = fleetOverlay(top, m.actionBox(), m.width)
	}
	out := append(fleetRuns(top), m.planPane(planH)...)
	return append(out, fleetRuns(m.footer())...)
}

// fleetPane draws the list without the preview, sized to the split.
func (m fleetViewModel) fleetPane(height int) [][]segment.Seg {
	rows := max(1, height-m.headerHeight())
	lines, cursorLine := m.listLines(m.width)
	lines = fleetWindow(lines, cursorLine, rows)
	out := append(m.header(), lines...)
	for len(out) < m.headerHeight()+rows {
		out = append(out, nil)
	}
	return out
}

// planPane draws the open plan at the height the split gives it. The plan
// renders to its own size, so the split hands it one before every frame. Its
// rows come from the same frameLines the standalone loop paints, not from
// View(): the plan's spans keep their own SGR and reach the screen verbatim, so
// the embed cannot drift from the view it embeds.
func (m fleetViewModel) planPane(height int) []fleetRow {
	if m.plan == nil {
		return nil
	}
	if m.planLoading {
		return fleetRuns([][]segment.Seg{{fleetDim(plan.Truncate("loading "+m.planName+" …", max(1, m.width)))}})
	}
	m.plan.width, m.plan.height = m.width, height
	lines := frameLines(*m.plan)
	if len(lines) > height {
		lines = lines[:height]
	}
	out := make([]fleetRow, 0, height)
	for _, line := range lines {
		out = append(out, fleetRow{text: line, painted: true})
	}
	for len(out) < height {
		out = append(out, fleetRow{painted: true})
	}
	return out
}

func (m fleetViewModel) header() [][]segment.Seg {
	counts := fleetSectionCounts(m.items())
	right := fleetDim(fleetCountsLine(m.model))
	var chips []segment.Seg
	for i, sec := range fleetSectionDefs {
		if n := counts[i]; n > 0 {
			chips = append(chips, fleetPlain("  "), fleetStatus(sec.status, fmt.Sprintf("%d %s", n, strings.ToLower(sec.label))))
		}
	}
	out := [][]segment.Seg{
		fleetSpread([]segment.Seg{fleetBold("dungeon fleet")}, []segment.Seg{right}, m.width),
		chips,
		{fleetDim(plan.Truncate(fleetSourceLine(m.model, m.modelAt), max(1, m.width)))},
	}
	if missing := fleetMissingState(m.model); len(missing) > 0 {
		note := "state  no state.json for " + strings.Join(missing, ", ") + ": those units read as planned"
		out = append(out, []segment.Seg{fleetStatus("blocked", plan.Truncate(note, max(1, m.width)))})
	}
	return append(out, m.fleetRule())
}

// headerHeight counts the rows header draws, so the list keeps the frame
// inside the terminal.
func (m fleetViewModel) headerHeight() int {
	h := 4 // title, chips, sources, rule
	if len(fleetMissingState(m.model)) > 0 {
		h++
	}
	return h
}

func (m fleetViewModel) listBody() [][]segment.Seg {
	room := max(6, m.height-m.headerHeight()-2) // 2 is the footer rule and its key line
	previewH := min(10, max(3, room/3))
	rows := max(3, room-previewH)
	lines, cursorLine := m.listLines(m.width)
	out := fleetWindow(lines, cursorLine, rows)
	for len(out) < rows {
		out = append(out, nil)
	}
	return append(out, m.previewRows(previewH)...)
}

func (m fleetViewModel) previewRows(height int) [][]segment.Seg {
	head := []segment.Seg{fleetSection("PREVIEW")}
	if m.previewFor != "" {
		head = append(head, fleetPlain(" "), fleetDim(m.previewHeader))
	}
	rows := [][]segment.Seg{m.fleetRule(), head}
	if m.previewErr != "" {
		// The error stands even when a report fills the pane: a dead lane
		// reading as a live one is the failure this view must not make.
		rows = append(rows, []segment.Seg{fleetStatus("blocked", plan.Truncate("! "+m.previewErr, max(1, m.width)))})
	}
	room := max(1, height-len(rows))
	var text []string
	if m.preview != "" {
		text = strings.Split(strings.ReplaceAll(m.preview, "\t", "    "), "\n")
		for i := range text {
			text[i] = plan.Truncate(text[i], max(1, m.width))
		}
		if len(text) > room {
			text = text[len(text)-room:]
		}
	} else if m.previewErr == "" {
		rows = append(rows, []segment.Seg{fleetDim("no lane selected")})
	}
	for _, line := range text {
		rows = append(rows, []segment.Seg{fleetPlain(line)})
	}
	return rows
}

func (m fleetViewModel) detailOverlay() [][]segment.Seg {
	it, ok := m.selectedItem()
	if !ok {
		return [][]segment.Seg{{fleetDim("no row selected")}}
	}
	inner := max(30, min(m.width-6, 110))
	var rows [][]segment.Seg
	if it.broken {
		rows = append(rows, []segment.Seg{
			fleetBold(it.label), fleetPlain("  "), fleetStatus("blocked", "unreadable"),
		})
		rows = append(rows, nil)
		for _, line := range strings.Split(wrap(it.err, inner), "\n") {
			rows = append(rows, []segment.Seg{fleetPlain(plan.Truncate(line, inner))})
		}
	} else if it.summary {
		noun := fleetFoldedNoun(it)
		rows = append(rows, []segment.Seg{
			fleetBold(it.label), fleetPlain("  "), fleetStatus(it.status, noun),
		})
		rows = append(rows, nil)
		rows = append(rows, []segment.Seg{
			fleetPlain(plan.Truncate(fmt.Sprintf("%d %s units · newest %s", it.count, noun, fleetAge(it.lastTouch)), inner)),
		})
		if it.live {
			rows = append(rows, []segment.Seg{fleetDim("the encounter still has units outside this fold")})
		} else {
			rows = append(rows, []segment.Seg{fleetDim("nothing live in this encounter")})
		}
	} else {
		row := it.row
		rows = append(rows, []segment.Seg{
			fleetBold(row.ID), fleetPlain("  "), fleetStatus(row.Status, row.Status),
			fleetDim(fmt.Sprintf("  %s %s", row.Role, row.Minion)),
		})
		rows = append(rows, nil)
		fields := [][2]string{
			{"encounter", row.Encounter},
			{"pane", fleetPane(row)},
			{"branch", fleetBranch(row)},
			{"worktree", orUnknown(row.Worktree)},
			{"changed", fleetChanged(row)},
			{"ahead / dirty", fleetAheadDirty(row)},
			{"accept", orDash(row.Accept)},
			{"last report", "-"},
			{"last touch", fleetAge(fleetRowTouch(row))},
		}
		if row.LastReport != nil {
			fields[7][1] = fleetAge(*row.LastReport)
		}
		if row.Worktree != "" {
			switch {
			case row.Review != nil && row.Review.Session != "":
				fields = append(fields, [2]string{"hunk session", row.Review.Session})
			case !m.model.Sources.Hunk.Available:
				fields = append(fields, [2]string{"hunk session", "unknown, hunk could not be asked"})
			default:
				fields = append(fields, [2]string{"hunk session", "none open"})
			}
		}
		if row.WT != nil {
			fields = append(fields, [2]string{"checks", fleetChecks(row.WT.Checks)})
			if row.WT.PR != nil {
				fields = append(fields, [2]string{"pull request", fleetPR(row.WT.PR)})
			}
		} else if row.Worktree != "" {
			fields = append(fields, [2]string{"wt", "no fact for this worktree, changed and checks unknown"})
		}
		if fleetStateMissing(m.model, row.Encounter) {
			fields = append(fields, [2]string{"state", "no state.json, this unit reads as planned"})
		}
		for _, field := range fields {
			rows = append(rows, []segment.Seg{
				fleetDim(fmt.Sprintf("%-14s", field[0])),
				fleetPlain(plan.Truncate(field[1], max(1, inner-14))),
			})
		}
		rows = append(rows, []segment.Seg{fleetDim(plan.Truncate(fleetSourceLine(m.model, m.modelAt), max(1, inner)))})
	}
	if m.preview != "" {
		rows = append(rows, nil, []segment.Seg{fleetSection("PREVIEW")})
		if m.previewErr != "" {
			rows = append(rows, []segment.Seg{fleetStatus("blocked", plan.Truncate("! "+m.previewErr, inner))})
		}
		preview := strings.Split(strings.ReplaceAll(m.preview, "\t", "    "), "\n")
		if len(preview) > 12 {
			preview = preview[len(preview)-12:]
		}
		for _, line := range preview {
			rows = append(rows, []segment.Seg{fleetPlain(plan.Truncate(line, inner))})
		}
	} else if m.previewErr != "" {
		rows = append(rows, nil, []segment.Seg{fleetDim(plan.Truncate(m.previewErr, inner))})
	}
	// The text the card is built from ends on a newline, and the box it was
	// drawn in kept that last empty line.
	rows = append(rows, nil)
	return fleetBox(rows, inner, fleetTheme.Palette.RailDim)
}

func (m fleetViewModel) actionBox() [][]segment.Seg {
	rows := [][]segment.Seg{{fleetDim("space"), fleetPlain("   "), fleetDim("esc closes")}}
	for i, action := range fleetActions {
		line := fmt.Sprintf("%s  %s", action.key, action.label)
		if i == m.action {
			rows = append(rows, []segment.Seg{fleetSelected(line)})
			continue
		}
		rows = append(rows, []segment.Seg{fleetPlain(line)})
	}
	return fleetBox(rows, fleetMaxCells(rows), fleetTheme.Accents[0])
}

func (m fleetViewModel) footer() [][]segment.Seg {
	keys := "j/k move · enter plan · d detail · space actions · q quit"
	if m.plan != nil {
		keys = "FLEET · tab plan · j/k move · enter plan · d detail · space actions · q quit"
		if m.focus == "plan" {
			keys = "PLAN · tab fleet · esc back · ctrl+c quit"
		}
	}
	if m.overlay == "detail" {
		keys = "esc close · q quit"
	}
	if m.overlay == "actions" {
		keys = "f/h/c/e run · j/k choose · enter run · esc close · q quit"
	}
	if m.notice != "" {
		keys = m.notice
	}
	return [][]segment.Seg{m.fleetRule(), {fleetDim(keys)}}
}
