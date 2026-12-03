package planweb

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"dm/internal/plan"
	"dm/internal/planview"
	"dm/internal/prose"
)

// roundTimeout bounds one round. It is the length of the CLI's wait, because a
// round runs the accept command of any lane that stopped, and an accept is a test
// suite.
const roundTimeout = 30 * time.Minute

// maxFile is how much of one file the unit page renders. The page is served,
// not embedded, so the limit keeps one pathological log from holding a request,
// not the document small.
const maxFile = 2 << 20

// pageData is what the layout needs from every page. body is set by the
// renderer, so a handler names the body once and the layout draws it.
type pageData struct {
	Title string
	Path  string
	Body  string
	// Live is true on a page that polls: the fleet and one encounter, where a
	// status changes under the reader. A unit page is a record and loads once.
	Live bool
	// Session is the session page a reader came from, empty when the plan is
	// served on its own.
	Session string
	// CanAct is true when this host may run a round, so the page draws the
	// control. It is false for a read-only listener and for one that cannot run
	// a dispatch at all.
	CanAct bool
}

func (p *pageData) setBody(body string) { p.Body = body }

// bodySetter lets one renderer draw four data shapes.
type bodySetter interface{ setBody(string) }

// fleetData is the fleet page: every encounter's units, one row each.
type fleetData struct {
	pageData
	Model plan.FleetModel
	Bands []fleetBand
}

// fleetBand is one band of the fleet with the rows that carry it.
type fleetBand struct {
	Key    string
	Label  string
	Colour string
	Rows   []fleetRowView
}

// fleetRowView is one unit on the fleet page, with the route that reads it.
type fleetRowView struct {
	Row    plan.FleetRow
	Href   string
	Colour string
	// Band is the word the pane paints for this row. The state's own word can
	// be finer (planned, unproven, rejected); the page reads the band, because
	// it is the fleet's own vocabulary and the unit's page carries the rest.
	Band  string
	Touch string
}

// encounterData is one encounter: its units by status, one line each.
type encounterData struct {
	pageData
	Key      routeKey
	Enc      plan.Encounter
	Plan     plan.Plan
	Snapshot plan.Snapshot
	Sections []encounterSection
	// Action is the route a round posts to, drawn only when CanAct.
	Action string
}

// encounterSection is one status band of one encounter.
type encounterSection struct {
	Label  string
	Status string
	Colour string
	Rows   []encounterRowView
}

// encounterRowView is one unit on the encounter page: no prose, just the facts a
// reader needs to choose a unit to open.
type encounterRowView struct {
	Row    plan.UnitRow
	Href   string
	Accept string
	Paths  []string
	Report bool
	Brief  bool
}

// unitData is one unit: the whole record of that piece of work.
type unitData struct {
	pageData
	Key      routeKey
	Enc      plan.Encounter
	Row      plan.UnitRow
	Lane     *plan.MinionRow
	Accept   string
	Paths    []string
	Colour   string
	History  []plan.Change
	Files    []unitFile
	PaneLink string
}

// unitFile is one file a unit keeps, rendered when it is markdown.
type unitFile struct {
	Label   string
	Size    string
	Err     string
	Content template.HTML
}

// missingData is the page a route that names no plan answers with.
type missingData struct {
	pageData
	Path string
}

func (s *server) fleetPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	model := s.model(ctx)
	index := s.routeIndex(ctx)
	data := fleetData{
		pageData: s.page("plan", "/plan/", true),
		Model:    model,
	}
	byBand := map[string][]plan.FleetRow{}
	for _, row := range model.Rows {
		band := planview.BandOf(row.Status)
		byBand[band] = append(byBand[band], row)
	}
	for _, b := range planview.FleetBands() {
		rows := byBand[b.Key]
		if len(rows) == 0 {
			continue
		}
		sort.SliceStable(rows, func(i, j int) bool {
			if !rows[i].UnitTouch.Equal(rows[j].UnitTouch) {
				return rows[i].UnitTouch.After(rows[j].UnitTouch)
			}
			if rows[i].Encounter != rows[j].Encounter {
				return rows[i].Encounter < rows[j].Encounter
			}
			return rows[i].ID < rows[j].ID
		})
		band := fleetBand{Key: b.Key, Label: b.Label, Colour: planview.StatusColour(b.Key)}
		for _, row := range rows {
			view := fleetRowView{
				Row:    row,
				Colour: band.Colour,
				Band:   band.Label,
				Touch:  touch(row.UnitTouch),
			}
			if key, ok := index.lookup(row); ok {
				view.Href = key.String() + "/"
			}
			band.Rows = append(band.Rows, view)
		}
		data.Bands = append(data.Bands, band)
	}
	s.render(w, r, "fleet", &data)
}

func (s *server) encounterPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, ok := s.encounterByRoute(ctx, r.PathValue("project"), r.PathValue("encounter"))
	if !ok {
		s.notFound(w, r)
		return
	}
	_, snap, statePath, err := s.load(ctx, d.enc.Path)
	if err != nil {
		s.notFound(w, r)
		return
	}
	declared := map[string]plan.Unit{}
	for _, u := range d.plan.Units {
		declared[u.ID] = u
	}
	data := encounterData{
		pageData: s.page(d.plan.Encounter, d.key.String()+"/", true),
		Key:      d.key,
		Enc:      d.enc,
		Plan:     d.plan,
		Snapshot: snap,
		Action:   d.key.String() + "/step",
	}
	for _, band := range planview.SectionsOf(snap) {
		section := encounterSection{Label: band.Label, Status: band.Status, Colour: band.Colour}
		for _, row := range band.Units {
			u := declared[row.ID]
			section.Rows = append(section.Rows, encounterRowView{
				Row:    row,
				Href:   d.key.String() + "/" + row.ID + "/",
				Accept: u.Accept,
				Paths:  u.Paths,
				Report: exists(filepath.Join(encDir(statePath), "reports", row.ID+".md")),
				Brief:  exists(filepath.Join(encDir(statePath), "briefs", row.ID+".md")),
			})
		}
		data.Sections = append(data.Sections, section)
	}
	s.render(w, r, "encounter", &data)
}

func (s *server) unitPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	unit := r.PathValue("unit")
	d, ok := s.encounterByRoute(ctx, r.PathValue("project"), r.PathValue("encounter"))
	if !ok {
		s.notFound(w, r)
		return
	}
	st, snap, statePath, err := s.load(ctx, d.enc.Path)
	if err != nil {
		s.notFound(w, r)
		return
	}
	var row plan.UnitRow
	found := false
	for _, candidate := range snap.Units {
		if candidate.ID == unit {
			row, found = candidate, true
			break
		}
	}
	if !found {
		s.notFound(w, r)
		return
	}
	var decl plan.Unit
	for _, u := range d.plan.Units {
		if u.ID == unit {
			decl = u
			break
		}
	}
	data := unitData{
		pageData: s.page(row.ID, d.key.String()+"/"+row.ID+"/", false),
		Key:      d.key,
		Enc:      d.enc,
		Row:      row,
		Accept:   decl.Accept,
		Paths:    decl.Paths,
		Colour:   planview.StatusColour(row.Status),
		PaneLink: s.pane(row.Pane),
	}
	if us, ok := st.Units[row.ID]; ok {
		data.History = us.History
	}
	for _, m := range snap.Minions {
		if m.ID == row.Minion {
			lane := m
			data.Lane = &lane
			break
		}
	}
	data.Files = files(st, statePath, row.ID)
	s.render(w, r, "unit", &data)
}

// page is the layout's data for one route: the title, the route itself, and
// whether the page polls.
func (s *server) page(title, path string, live bool) pageData {
	return pageData{
		Title:   title,
		Path:    path,
		Live:    live,
		Session: s.cfg.SessionURL,
		CanAct:  !s.cfg.ReadOnly && s.cfg.Step != nil,
	}
}

// files resolves a unit's record: the report first, then the brief, then what
// the unit kept by hand. The report is what a lane proved and the brief is what
// it was told, so the proof leads the page a reader came for.
func files(st plan.State, statePath, unit string) []unitFile {
	all := planview.UnitArtifacts(st, statePath, unit)
	rank := func(f planview.File) int {
		if filepath.Base(f.Path) != unit+".md" {
			return 2
		}
		switch filepath.Base(filepath.Dir(f.Path)) {
		case "reports":
			return 0
		case "briefs":
			return 1
		}
		return 2
	}
	sort.SliceStable(all, func(i, j int) bool { return rank(all[i]) < rank(all[j]) })
	out := make([]unitFile, 0, len(all))
	for _, f := range all {
		view := unitFile{Label: f.Label, Err: f.Err, Size: size(f.Size)}
		if f.Err == "" && isMarkdown(f.Path) && f.Size <= maxFile {
			if data, err := os.ReadFile(f.Path); err == nil {
				view.Content = template.HTML(prose.HTML(string(data)))
			}
		}
		out = append(out, view)
	}
	return out
}

// startStep runs one round for the encounter the route names. It is the
// viewer's only write: it settles the lanes that stopped and dispatches the
// units whose deps landed. The round runs as a job, because a settle pass runs
// the unit's accept command and that is minutes, not milliseconds.
func (s *server) startStep(w http.ResponseWriter, r *http.Request) {
	if s.cfg.ReadOnly || s.cfg.Step == nil {
		http.Error(w, "planweb: this listener is read only", http.StatusForbidden)
		return
	}
	d, ok := s.encounterByRoute(r.Context(), r.PathValue("project"), r.PathValue("encounter"))
	if !ok {
		http.Error(w, "planweb: no such encounter", http.StatusNotFound)
		return
	}
	key := d.enc.Path
	s.mu.Lock()
	held := s.rounds[key]
	if held != nil && held.running {
		s.mu.Unlock()
		http.Error(w, "planweb: a round is already running for this encounter", http.StatusConflict)
		return
	}
	job := &round{running: true, started: time.Now()}
	s.rounds[key] = job
	s.mu.Unlock()

	go s.runRound(key, d.enc.Path, plan.StatePath(d.enc.Path))
	writeJSON(w, map[string]any{"running": true})
}

// runRound is the job: one round under its own deadline, so a browser that walks
// away neither aborts a dispatch halfway nor ends the round early.
func (s *server) runRound(key, planPath, statePath string) {
	ctx, cancel := context.WithTimeout(context.Background(), roundTimeout)
	defer cancel()
	out, err := s.cfg.Step(ctx, planPath, statePath)
	s.mu.Lock()
	defer s.mu.Unlock()
	job := s.rounds[key]
	if job == nil {
		return
	}
	job.running = false
	job.ended = time.Now()
	if err != nil {
		job.err = err.Error()
		return
	}
	job.digest = out
}

// stepState answers what the encounter's round is doing, or what the last one
// did. The page asks this after it starts a round, so a long accept command
// shows as running instead of as a hung request.
func (s *server) stepState(w http.ResponseWriter, r *http.Request) {
	d, ok := s.encounterByRoute(r.Context(), r.PathValue("project"), r.PathValue("encounter"))
	if !ok {
		http.Error(w, "planweb: no such encounter", http.StatusNotFound)
		return
	}
	s.mu.Lock()
	job := s.rounds[d.enc.Path]
	var reply map[string]any
	if job == nil {
		reply = map[string]any{"running": false}
	} else {
		reply = map[string]any{"running": job.running, "started": job.started}
		if !job.ended.IsZero() {
			reply["ended"] = job.ended
		}
		if job.err != "" {
			reply["error"] = job.err
		}
		if job.digest != nil {
			reply["digest"] = job.digest
		}
	}
	s.mu.Unlock()
	writeJSON(w, reply)
}

func (s *server) fleetJSON(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.model(r.Context()))
}

func (s *server) encounterJSON(w http.ResponseWriter, r *http.Request) {
	d, ok := s.encounterByRoute(r.Context(), r.PathValue("project"), r.PathValue("encounter"))
	if !ok {
		http.Error(w, "planweb: no such encounter", http.StatusNotFound)
		return
	}
	_, snap, _, err := s.load(r.Context(), d.enc.Path)
	if err != nil {
		http.Error(w, "planweb: "+err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, snap)
}

// routeIndex maps a fleet row to the route that reads its encounter. The fleet
// model names an encounter by repo and name; discover names it by the URL, so
// the page needs the join between the two.
type routeIndex struct {
	byRepo map[modelKey]routeKey
	byName map[string]routeKey
}

func (s *server) routeIndex(ctx context.Context) routeIndex {
	idx := routeIndex{byRepo: map[modelKey]routeKey{}, byName: map[string]routeKey{}}
	ambiguous := map[string]bool{}
	for _, d := range s.discover(ctx) {
		name := d.plan.Encounter
		if name == "" {
			name = d.enc.Name
		}
		idx.byRepo[modelKeyOf(d.plan.Repo, name, d.enc.Path)] = d.key
		if _, seen := idx.byName[name]; seen {
			ambiguous[name] = true
		}
		idx.byName[name] = d.key
	}
	for name := range ambiguous {
		delete(idx.byName, name)
	}
	return idx
}

// lookup is the row's route. A plan that names no repo falls back to its
// encounter name, which is unambiguous unless two plans share the name.
func (idx routeIndex) lookup(row plan.FleetRow) (routeKey, bool) {
	key, ok := idx.byRepo[modelKeyOf(row.Repo, row.Encounter, "")]
	if ok {
		return key, true
	}
	key, ok = idx.byName[row.Encounter]
	return key, ok
}

// exists reports whether a file is there and is not a directory.
func exists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// size is a file's size as a reader reads it.
func size(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

// touch is when a unit last moved, in local time, or empty when it never did.
func touch(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}

func isMarkdown(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}

func writeJSON(w http.ResponseWriter, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "planweb: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}
