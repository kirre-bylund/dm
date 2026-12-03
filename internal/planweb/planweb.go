// Package planweb serves the plan as pages: the fleet, one encounter, one unit.
//
// It holds no plan of its own. Every fact on a page comes from plan, the same
// package dm plan fleet and dm plan status read, so the browser and the terminal
// cannot disagree about a unit. It writes nothing: a reader may look, and no
// request changes a plan, a state or a lane.
package planweb

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"dm/internal/plan"
)

// Session is what the host knows about the running session: the checkouts its
// panes work in, which is where the viewer reads .dungeon, and the agents that
// are live right now, which a lane's page names instead of the status the run
// wrote down the last time dm plan next ran.
type Session struct {
	Roots  []string
	Agents map[string]plan.Agent
}

// Config is what the viewer needs from the page that mounts it.
type Config struct {
	// Session reads the running session. Nil reads the nearest .dungeon of this
	// process's working directory and knows no agent, which is what a listener
	// started inside a repo on its own wants.
	Session func(context.Context) Session
	// PaneURL turns a lane's pane id into a link on the session page, or ""
	// when there is no such page. The plan routes read the same either way.
	PaneURL func(pane string) string
	// Cache holds the expensive worktrunk answer between requests, so two
	// clients do not run it twice. Nil means the viewer keeps its own.
	Cache *plan.FleetCache
	// Run is the subprocess the fleet scan uses for worktrunk and hunk. Nil
	// runs them for real; a test passes a runner that answers nothing, so a
	// test never depends on a tool being installed.
	Run plan.CommandRunner
	// SessionURL is the page a reader came from, which the plan pages link
	// back to. Empty serves the plan on its own, with no session page.
	SessionURL string
	// ReadOnly refuses the round. The viewer then shows no control rather than
	// a button that answers 403.
	ReadOnly bool
	// Step runs one round of the encounter at planPath and returns what it did,
	// as the JSON the page paints. It blocks for the round, which settles lanes
	// and runs their accept commands, so the viewer runs it as its own job and
	// answers the page at once. Nil means the host cannot act, and the page
	// shows no control either.
	Step func(ctx context.Context, planPath, statePath string) (any, error)
}

// StepRefused is a round the host declined before doing any work: a held lock, a
// plan it will not dispatch. The message is the line the page paints.
type StepRefused struct{ Reason string }

func (e *StepRefused) Error() string { return e.Reason }

// Register mounts every plan route on mux. The patterns are absolute, so one
// call serves them on the session page's mux or on a listener of its own.
func Register(mux *http.ServeMux, cfg Config) {
	s := &server{cfg: cfg, cache: cfg.Cache, rounds: map[string]*round{}}
	if s.cache == nil {
		s.cache = &plan.FleetCache{}
	}
	mux.HandleFunc("GET /plan", s.fleetPage)
	mux.HandleFunc("GET /plan/{$}", s.fleetPage)
	mux.HandleFunc("GET /plan/{project}/{encounter}/{$}", s.encounterPage)
	mux.HandleFunc("GET /plan/{project}/{encounter}/{unit}/{$}", s.unitPage)
	mux.HandleFunc("GET /api/plan", s.fleetJSON)
	mux.HandleFunc("GET /api/plan/{project}/{encounter}/{$}", s.encounterJSON)
	mux.HandleFunc("POST /plan/{project}/{encounter}/step", s.startStep)
	mux.HandleFunc("GET /plan/{project}/{encounter}/step", s.stepState)
}

// modelTTL is how long one scan answers every client. The page polls at 2 s, so
// two tabs, a phone and a browser share one scan and one worktrunk call instead
// of running the scan each: the scan is the expensive part, not the reply.
const modelTTL = 2 * time.Second

// server is the viewer's state: the configuration, the worktrunk cache, the last
// scan, and the one round each encounter may be running.
type server struct {
	cfg   Config
	cache *plan.FleetCache

	mu      sync.Mutex
	scanned time.Time
	last    plan.FleetModel
	rounds  map[string]*round
}

// round is one encounter's round in flight or the last one that finished. A
// round is a settle pass plus the dispatches it earns, and a settle pass runs
// the unit's accept command, so a round can take minutes: the page starts it,
// then asks about it rather than holding a request open.
type round struct {
	running bool
	started time.Time
	ended   time.Time
	digest  any
	err     string
}

// session is the host's answer, read once per window. A host that answers an
// empty scan target is an empty list, never nil: nil would scan this process's
// working directory, which is the one thing a session-scoped viewer must not
// fall back to.
func (s *server) session(ctx context.Context) Session {
	if s.cfg.Session == nil {
		return Session{}
	}
	return s.cfg.Session(ctx)
}

// roots is the scan's roots. Nil means no host named any, so the scan reads this
// process's working directory, which is the standalone case.
func (s *server) roots(ctx context.Context) []string {
	if s.cfg.Session == nil {
		return nil
	}
	roots := s.session(ctx).Roots
	if roots == nil {
		return []string{}
	}
	return roots
}

// agents is the live agent map, by agent name, for a snapshot built this instant.
func (s *server) agents(ctx context.Context) map[string]plan.Agent {
	return s.session(ctx).Agents
}

// model is the fleet as the pane and the page both read it. One scan answers
// every client for modelTTL, so a page that polls costs one scan per window and
// not one per reader.
func (s *server) model(ctx context.Context) plan.FleetModel {
	s.mu.Lock()
	if !s.scanned.IsZero() && time.Since(s.scanned) < modelTTL {
		last := s.last
		s.mu.Unlock()
		return last
	}
	s.mu.Unlock()

	m := plan.BuildFleetModel(ctx, plan.FleetOptions{
		Roots: s.roots(ctx),
		Cache: s.cache,
		Run:   s.cfg.Run,
	})
	s.mu.Lock()
	s.last, s.scanned = m, time.Now()
	s.mu.Unlock()
	return m
}

// locate finds the encounter two route segments address. It reads only the plan
// files under the roots: a page needs one encounter, not a worktrunk sweep
// across every repo in the session.
func (s *server) locate(ctx context.Context, project, encounter string) (plan.Encounter, plan.Plan, bool) {
	want := routeKey{Project: project, Encounter: encounter}
	for _, found := range s.discover(ctx) {
		if found.key != want {
			continue
		}
		return found.enc, found.plan, true
	}
	return plan.Encounter{}, plan.Plan{}, false
}

// discovered is one plan file the roots hold, with the key its route uses.
type discovered struct {
	enc  plan.Encounter
	plan plan.Plan
	key  routeKey
}

// discover reads every plan under the roots and keys it. It is the cheap half
// of a fleet scan: no state join, no worktrunk, no hunk.
func (s *server) discover(ctx context.Context) []discovered {
	var encounters []plan.Encounter
	roots := s.roots(ctx)
	if roots == nil {
		encounters = plan.DiscoverPlans()
	} else {
		for _, root := range roots {
			encounters = append(encounters, plan.DiscoverPlansIn(root)...)
		}
	}
	out := make([]discovered, 0, len(encounters))
	for _, e := range encounters {
		p, findings, err := plan.DecodeFile(e.Path)
		if err != nil || len(findings) > 0 {
			// A plan that does not read still has a row on the fleet page,
			// through the fleet model's own error, but no page of its own.
			continue
		}
		out = append(out, discovered{enc: e, plan: p, key: keyOf(e.Path, p)})
	}
	// Two checkouts of different repos can carry the same folder name and the
	// same encounter name. Path order decides which keeps the plain address and
	// which takes a suffix, so a link never changes between two requests.
	sort.SliceStable(out, func(i, j int) bool { return out[i].enc.Path < out[j].enc.Path })
	seen := map[routeKey]int{}
	for i := range out {
		base := out[i].key
		if n := seen[base]; n > 0 {
			out[i].key.Encounter = fmt.Sprintf("%s-%d", base.Encounter, n+1)
		}
		seen[base]++
	}
	return out
}

// encounterByRoute is locate, with the keys a page needs to link a unit.
func (s *server) encounterByRoute(ctx context.Context, project, encounter string) (discovered, bool) {
	for _, d := range s.discover(ctx) {
		if d.key == (routeKey{Project: project, Encounter: encounter}) {
			return d, true
		}
	}
	return discovered{}, false
}

// load reads the run beside a plan and the snapshot both pages draw.
func (s *server) load(ctx context.Context, planPath string) (plan.State, plan.Snapshot, string, error) {
	statePath := plan.StatePath(planPath)
	st, err := plan.LoadState(statePath)
	if err != nil {
		return plan.State{}, plan.Snapshot{}, statePath, err
	}
	p, findings, err := plan.LoadPlan(planPath)
	if err != nil {
		return st, plan.Snapshot{}, statePath, err
	}
	if len(findings) > 0 {
		return st, plan.Snapshot{}, statePath, fmt.Errorf("%s", findings[0])
	}
	return st, plan.BuildSnapshot(p, planPath, st, s.agents(ctx)), statePath, nil
}

// render writes one page, or only the part a poll swaps. Every plan route sends
// no-store: a cached fleet is a stale fleet.
func (s *server) render(w http.ResponseWriter, r *http.Request, body string, data bodySetter) {
	name := body
	if r.URL.Query().Get("frag") == "" {
		name = "page"
	}
	data.setBody(body)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if name == body {
		if err := tmpl.ExecuteTemplate(w, name, data); err != nil {
			log.Printf("planweb: %s: %v", r.URL.Path, err)
		}
		return
	}
	// The page is three templates, so a page cannot be half written: the head
	// and the foot are drawn only once both have rendered.
	var buf bytes.Buffer
	for _, name := range []string{"head", body, "foot"} {
		if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
			log.Printf("planweb: %s: %v", r.URL.Path, err)
			http.Error(w, "planweb: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	w.Write(buf.Bytes())
}

// notFound answers a route that names no plan, in the page's own voice.
func (s *server) notFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	data := missingData{pageData: pageData{Title: "not found", Path: r.URL.Path, Body: "missing"}, Path: r.URL.Path}
	var buf bytes.Buffer
	for _, name := range []string{"head", "missing", "foot"} {
		if err := tmpl.ExecuteTemplate(&buf, name, &data); err != nil {
			log.Printf("planweb: %s: %v", r.URL.Path, err)
			return
		}
	}
	w.Write(buf.Bytes())
}

// panes returns the lane's link, when the host has a session page to link to.
func (s *server) pane(pane string) string {
	if pane == "" || s.cfg.PaneURL == nil {
		return ""
	}
	return s.cfg.PaneURL(pane)
}

// encDir is the state file's directory, which is where a run's briefs and
// reports sit.
func encDir(statePath string) string {
	return filepath.Dir(statePath)
}
