package devview

// The dev fleet view is a renderer over the dev registry: the runs a `dm dev`
// supervisor registered, live and stale, with the selected run's pane beside
// them. The registry is read on the refresh tick and never between frames, and
// the only live read is the selected run's screen, which is read on the tick
// and when the cursor moves to another row.
//
// The view writes nothing to the registry or the panes: it never pops, shelves,
// kills or renames. The one action that touches the session, the focus, is a key
// the operator presses, and the copy writes its escape to the writer the caller
// handed in.
//
// The frame is the runtime's: the rows are painted into a Screen with the fleet
// vocabulary internal/planview exports, the keys are the decoded tui.Key events,
// and the work a key or a tick asks for is a tui.Cmd, so the loop stays the only
// place that starts a goroutine.

import (
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"dm/internal/dev"
	"dm/internal/tui"
)

// DevSession is what the dev fleet view asks of the session: one pane's text
// for the preview and the focus its action box runs. The CLI hands it in, so
// this package names no service.
type DevSession interface {
	// Read returns one pane's rendered text.
	Read(pane string) (string, error)
	// Focus moves the operator to a pane. A shelved pane becomes the shelf's
	// active member, so the prefix's F then shows it.
	Focus(pane string) error
}

// DevFleetOptions is one `dm dev fleet`, with the flags already parsed.
type DevFleetOptions struct {
	Interval time.Duration
	Once     bool
	Width    int
	Height   int
	// Root is the state root the registry sits under: the records live in its
	// dev directory.
	Root    string
	Session DevSession
	Out     io.Writer
	ErrOut  io.Writer
}

// devFleetSection is the two bands the registry paints, in screen order: a run
// that holds its lock, then a run that does not.
const (
	devFleetSectionLive = iota
	devFleetSectionStale
)

// devFleetSectionLabels names the bands in screen order. LIVE leads because a
// run that holds its lock is what an operator is watching.
var devFleetSectionLabels = [...]string{"LIVE", "STALE"}

// devFleetRow is one record as the view paints it: the file's fields, the lock
// verdict dev.List already carries, and the port evidence read at load time.
// Ports are evidence, not a stored fact: a run that binds late shows them on
// the next tick, and a stale record shows only what its run left behind.
type devFleetRow struct {
	entry dev.Entry
	ports []int
	known bool
}

// section is the band the row sits in. A record whose lock is held is live;
// everything else, a broken file included, is stale.
func (r devFleetRow) section() int {
	if r.entry.Live {
		return devFleetSectionLive
	}
	return devFleetSectionStale
}

// state names the row's state cell: the lock verdict, or the file the registry
// could not use.
func (r devFleetRow) state() string {
	switch {
	case r.entry.Err != nil:
		return "broken"
	case r.entry.Live:
		return "live"
	}
	return "stale"
}

// portsCell renders the port evidence the way the table reads it: ? for a
// platform that cannot answer, - for a run that holds nothing.
func (r devFleetRow) portsCell() string {
	if !r.known {
		return "?"
	}
	if len(r.ports) == 0 {
		return "-"
	}
	out := make([]string, 0, len(r.ports))
	for _, p := range r.ports {
		out = append(out, strconv.Itoa(p))
	}
	return strings.Join(out, ",")
}

// pidCell renders the command's pid, or a dash for a record that never got to
// start one.
func (r devFleetRow) pidCell() string {
	if r.entry.PID <= 0 {
		return "-"
	}
	return strconv.Itoa(r.entry.PID)
}

// devFleetRows turns the registry's entries into rows and orders them.
func devFleetRows(entries []dev.Entry) []devFleetRow {
	rows := make([]devFleetRow, 0, len(entries))
	for _, e := range entries {
		row := devFleetRow{entry: e, ports: []int{}, known: true}
		// A broken file has no pid to read and a record without one has no
		// process tree yet, so both say the same true thing: no ports.
		if e.Err == nil && e.PID > 0 {
			row.ports, row.known = dev.Ports(e.PID)
			if row.known && row.ports == nil {
				row.ports = []int{}
			}
		}
		rows = append(rows, row)
	}
	sortDevFleetRows(rows)
	return rows
}

// sortDevFleetRows orders the screen: LIVE before STALE, and inside one band by
// repo then start, the order `dm dev ls` prints. A broken file has no repo and
// no start, so it sits at the end of the stale band by file name.
func sortDevFleetRows(rows []devFleetRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.section() != b.section() {
			return a.section() < b.section()
		}
		if (a.entry.Err == nil) != (b.entry.Err == nil) {
			// A file the registry cannot use has no repo and no start, so it
			// takes the end of the band.
			return a.entry.Err == nil
		}
		if a.entry.Err != nil {
			return a.entry.Name < b.entry.Name
		}
		if a.entry.Repo != b.entry.Repo {
			return a.entry.Repo < b.entry.Repo
		}
		if !a.entry.Started.Equal(b.entry.Started) {
			return a.entry.Started.Before(b.entry.Started)
		}
		return a.entry.Name < b.entry.Name
	})
}

// devFleetRowByKey finds the row one preview read was issued for.
func devFleetRowByKey(rows []devFleetRow, key string) (devFleetRow, bool) {
	for _, row := range rows {
		if row.entry.Name == key {
			return row, true
		}
	}
	return devFleetRow{}, false
}

// devFleetPreview is one preview read: the screen, the row it is for, the
// header naming the pane, and the error that stands beside the list.
type devFleetPreview struct {
	text   string
	key    string
	header string
	err    string
}

// devFleetLoaded is the registry read: every record, the ports each run holds
// now, and the preview of the row the cursor was on when the read started.
type devFleetLoaded struct {
	rows    []devFleetRow
	err     error
	at      time.Time
	keep    string
	preview devFleetPreview
}

// devFleetNotice is one action's answer, printed on the footer line.
type devFleetNotice struct {
	text string
	err  error
}

// devFleetModel is the view's whole state between frames.
type devFleetModel struct {
	root    string
	session DevSession
	// out is where a copy's OSC 52 goes. The view owns no writer: the caller
	// hands it in, so a read command never writes the process's stdout.
	out io.Writer

	rows     []devFleetRow
	loadErr  string
	loading  bool
	loadedAt time.Time

	cursor  int
	overlay string // "", "detail" or "actions"
	action  int
	notice  string

	preview       string
	previewHeader string
	previewErr    string

	width  int
	height int
}

func newDevFleetModel(root string, session DevSession) devFleetModel {
	return devFleetModel{root: root, session: session, width: 120, height: 30}
}

// refresh builds the registry read. The loop runs it off the key path and hands
// the devFleetLoaded back through apply: this file starts no goroutine.
func (m devFleetModel) refresh() tui.Cmd {
	root, keep, session := m.root, m.selectedName(), m.session
	return tui.Cmd{Read: func() any {
		entries, err := dev.List(root)
		rows := devFleetRows(entries)
		if keep == "" && len(rows) > 0 {
			keep = rows[0].entry.Name
		}
		return devFleetLoaded{
			rows: rows, err: err, at: time.Now(), keep: keep,
			preview: devFleetRead(session, rows, keep),
		}
	}}
}

// previewCmd re-reads the selected row's pane. A selection change and a tick
// both issue it, so the frame never reads a pane.
func (m devFleetModel) previewCmd() tui.Cmd {
	rows, session, key := m.rows, m.session, m.selectedName()
	return tui.Cmd{Read: func() any { return devFleetRead(session, rows, key) }}
}

// devFleetRead reads one row's pane. A missing session and an unreadable pane
// both come back as the error line beside the list: the rows are the view's
// answer, and a preview that fails never hides them.
func devFleetRead(session DevSession, rows []devFleetRow, key string) devFleetPreview {
	row, ok := devFleetRowByKey(rows, key)
	if !ok {
		return devFleetPreview{key: key}
	}
	if err := row.entry.Err; err != nil {
		return devFleetPreview{key: key, header: "record " + row.entry.Name, err: err.Error()}
	}
	pane := row.entry.Pane
	state := "stale"
	if row.entry.Live {
		state = "live"
	}
	if pane == "" {
		return devFleetPreview{key: key, header: "no pane", err: "this run has no pane"}
	}
	header := "pane " + pane + " · " + state
	if session == nil {
		return devFleetPreview{key: key, header: header, err: "no session: the pane cannot be read"}
	}
	text, err := session.Read(pane)
	if err != nil {
		return devFleetPreview{key: key, header: header, err: err.Error()}
	}
	return devFleetPreview{text: text, key: key, header: header}
}

// load is the refresh read in place: --once and a pipe have no loop to hand the
// answer to.
func (m *devFleetModel) load() {
	if cmd := m.refresh(); cmd.Read != nil {
		if msg, ok := cmd.Read().(devFleetLoaded); ok {
			m.applyLoaded(msg)
		}
	}
}

// start asks for the registry and marks the view loading, so the loop paints
// the empty frame at once and the answer lands as the next one.
func (m *devFleetModel) start() []tui.Cmd {
	m.loading = true
	return []tui.Cmd{m.refresh()}
}

// tick re-reads the registry and the selected pane on the loop's ticker.
func (m devFleetModel) tick() []tui.Cmd { return []tui.Cmd{m.refresh()} }

// apply takes one answer the loop feeds back.
func (m *devFleetModel) apply(msg any) {
	switch msg := msg.(type) {
	case devFleetLoaded:
		m.applyLoaded(msg)
	case devFleetPreview:
		m.setPreview(msg)
	case devFleetNotice:
		if msg.err != nil {
			m.notice = msg.text + ": " + msg.err.Error()
		} else {
			m.notice = msg.text
		}
	}
}

func (m *devFleetModel) applyLoaded(msg devFleetLoaded) {
	m.loading = false
	m.loadedAt = msg.at
	m.rows = msg.rows
	m.loadErr = ""
	if msg.err != nil {
		m.loadErr = msg.err.Error()
	}
	m.keepCursor(msg.keep)
	m.setPreview(msg.preview)
}

func (m *devFleetModel) setPreview(p devFleetPreview) {
	if p.key == "" {
		return
	}
	m.preview, m.previewHeader, m.previewErr = p.text, p.header, p.err
}

// keepCursor leaves the cursor on the row it was on, falling back to the first
// row when that run is gone.
func (m *devFleetModel) keepCursor(keep string) {
	m.cursor = 0
	if keep != "" {
		for i, row := range m.rows {
			if row.entry.Name == keep {
				m.cursor = i
				break
			}
		}
	}
	m.clampCursor()
}

func (m *devFleetModel) clampCursor() {
	if m.cursor < 0 {
		m.cursor = 0
	}
	if n := len(m.rows); n > 0 && m.cursor >= n {
		m.cursor = n - 1
	}
}

// selected returns the row under the cursor.
func (m devFleetModel) selected() (devFleetRow, bool) {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return devFleetRow{}, false
	}
	return m.rows[m.cursor], true
}

// selectedName is the record file the cursor is on, the key every preview read
// is issued and answered with.
func (m devFleetModel) selectedName() string {
	row, ok := m.selected()
	if !ok {
		return ""
	}
	return row.entry.Name
}

// count totals one band for the section chip.
func (m devFleetModel) count(section int) int {
	n := 0
	for _, row := range m.rows {
		if row.section() == section {
			n++
		}
	}
	return n
}
