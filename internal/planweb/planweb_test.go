package planweb

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/plan"
)

const alphaPlan = `encounter: alpha-run
repo: REPO
base: main
concurrency: 2
minions:
  - {id: w1, role: worker, worktree: w1}
units:
  - id: first
    minion: w1
    paths: [a/**]
    goal: Do the first thing.
    accept: go test ./a
  - id: second
    minion: w1
    deps: [first]
    paths: [b/**]
    goal: Do the second thing, which is <b>longer</b>.
    accept: go test ./b
`

// fixture is two checkouts, each with one plan: a default one with a run, and a
// named encounter that never ran.
type fixture struct {
	roots []string
	alpha plan.Encounter
	beta  plan.Encounter
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	base := t.TempDir()
	alpha := filepath.Join(base, "alpha")
	beta := filepath.Join(base, "beta")

	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	alphaPlanPath := filepath.Join(alpha, ".dungeon", "plan.yaml")
	write(alphaPlanPath, strings.ReplaceAll(alphaPlan, "REPO", alpha))
	planPath, findings, err := plan.LoadPlan(alphaPlanPath)
	if err != nil || len(findings) > 0 {
		t.Fatalf("alpha plan: %v %v", err, findings)
	}
	statePath := plan.StatePath(alphaPlanPath)
	st := plan.State{Encounter: planPath.Encounter, Units: map[string]plan.UnitState{}, Minions: map[string]plan.MinionState{}}
	if err := st.SetUnit("first", "done", "landed as one commit"); err != nil {
		t.Fatal(err)
	}
	st.SetLanded("first", "alpha-run/integration", "0f1e2d3")
	if err := st.SetUnit("second", "blocked", "waiting on a decision"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetMinion("w1", "busy", ""); err != nil {
		t.Fatal(err)
	}
	st.PinPane("w1", "w4p2")
	if err := plan.SaveState(statePath, st); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(alpha, ".dungeon", "briefs", "first.md"), "## The unit\n\nChange the **first** thing.\n")
	write(filepath.Join(alpha, ".dungeon", "reports", "first.md"), "## What changed\n\nbefore <script>alert(1)</script> after\n")
	write(filepath.Join(alpha, ".dungeon", "briefs", "second.md"), "## The unit\n\nWait.\n")

	betaPlanPath := filepath.Join(beta, ".dungeon", "other", "plan.yaml")
	write(betaPlanPath, strings.ReplaceAll(alphaPlan, "REPO", beta))
	// The named encounter keeps the same encounter name on purpose: the key
	// comes from the repo, so the two plans must still be two routes.

	return fixture{
		roots: []string{alpha, beta},
		alpha: plan.Encounter{Path: alphaPlanPath, Name: planPath.Encounter},
		beta:  plan.Encounter{Path: betaPlanPath},
	}
}

func (f fixture) server(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	Register(mux, Config{
		Session: func(context.Context) Session {
			return Session{
				Roots:  f.roots,
				Agents: map[string]plan.Agent{"w1": {Name: "w1", Pane: "w4p2", Status: plan.AgentBlocked}},
			}
		},
		PaneURL: func(pane string) string {
			return "/#panes&pane=" + pane
		},
		Run: func(context.Context, string, ...string) ([]byte, error) {
			return nil, os.ErrNotExist
		},
	})
	return mux
}

// TestPageRouteAnswersTheHostPage proves the plan is a view in the host's
// document: a page request is the page, with the plan pane in it, and the plan
// itself arrives only when the view asks for the fragment.
func TestPageRouteAnswersTheHostPage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mux := http.NewServeMux()
	Register(mux, Config{
		Session: func(context.Context) Session {
			return Session{Roots: f.roots}
		},
		Page: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><div id="view-plan"><div id="live"></div></div>`))
		},
		Run: func(context.Context, string, ...string) ([]byte, error) {
			return nil, os.ErrNotExist
		},
	})

	for _, path := range []string{"/plan/", "/plan/alpha/alpha-run/", "/plan/alpha/alpha-run/first/", "/plan/nobody/", "/plan/nobody/nothing/"} {
		code, body := get(t, mux, path)
		if code != http.StatusOK {
			t.Fatalf("%s answered %d", path, code)
		}
		if !strings.Contains(body, `id="view-plan"`) {
			t.Fatalf("%s did not answer the host page: %s", path, body)
		}
		if strings.Contains(body, "alpha-run") || strings.Contains(body, "not found") {
			t.Fatalf("%s carried the plan in the page: %s", path, body)
		}
	}

	code, frag := get(t, mux, "/plan/alpha/alpha-run/?frag=1")
	if code != http.StatusOK {
		t.Fatalf("fragment answered %d", code)
	}
	if !strings.Contains(frag, `<ul class="tree">`) {
		t.Fatalf("the fragment lost the plan:\n%s", frag)
	}
	if strings.Contains(frag, "<!doctype html>") {
		t.Fatal("the fragment carried a document")
	}
}

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// TestFleetPageListsEveryEncounter proves the fleet page answers one row per
// unit, in the pane's band order, with a link to the unit that reads it.
func TestFleetPageListsEveryEncounter(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	code, body := get(t, h, "/plan/")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	for _, want := range []string{
		"BLOCKED",
		"READY",
		"SETTLED",
		"first",
		"second",
		"/plan/alpha/alpha-run/",
		"2 plans",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("%q missing from the fleet page", want)
		}
	}
	if strings.Index(body, "BLOCKED") > strings.Index(body, "SETTLED") {
		t.Fatal("blocked must lead the settled band, the way the pane draws it")
	}
}

// TestEncounterPageKeepsTheProseOut proves the encounter page reads as an
// outline: ids, connectors and states, and no report body anywhere on it.
func TestEncounterPageKeepsTheProseOut(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	code, body := get(t, h, "/plan/alpha/alpha-run/")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	for _, want := range []string{
		"first",
		"/plan/alpha/alpha-run/first/",
		`<ul class="tree">`,
		"needs you",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("%q missing from the encounter page", want)
		}
	}
	if strings.Contains(body, "What changed") {
		t.Fatal("the encounter page must not carry a report body")
	}

	// The sections view is the table the terminal draws: the facts a row has no
	// room for in the tree.
	_, sections := get(t, h, "/plan/alpha/alpha-run/?view=sections")
	for _, want := range []string{
		"landed as one commit",
		"alpha-run/integration@0f1e2d3",
		"1/1",
	} {
		if !strings.Contains(sections, want) {
			t.Fatalf("%q missing from the sections view", want)
		}
	}
}

// TestUnitPageLeadsWithTheReport proves the unit page reads report first, brief
// second, and links the lane's pane when the host has a page to link.
func TestUnitPageLeadsWithTheReport(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	code, body := get(t, h, "/plan/alpha/alpha-run/first/")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	for _, want := range []string{
		"<h2>What changed</h2>",
		"<h2>The unit</h2>",
		`href="/#panes&amp;pane=w4p2"`,
		"(blocked)",
		"go test ./a",
		"landed as one commit",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("%q missing from the unit page", want)
		}
	}
	if strings.Contains(body, `href="/plan/alpha/"`) {
		t.Fatal("the project crumb links a plan route the viewer does not serve")
	}
	if strings.Index(body, "reports/first.md") > strings.Index(body, "briefs/first.md") {
		t.Fatal("the report must lead the brief on a finished unit")
	}
}

// TestUnitPageRefusesCode proves neither a report nor a plan field can reach a
// reader as something the browser runs.
func TestUnitPageRefusesCode(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	_, body := get(t, h, "/plan/alpha/alpha-run/first/")
	if strings.Contains(body, "<script") {
		t.Fatal("a read-only record page must ship no script")
	}
	_, second := get(t, h, "/plan/alpha/alpha-run/second/")
	if !strings.Contains(second, "&lt;b&gt;longer&lt;/b&gt;") {
		t.Fatal("a goal with markup was not escaped")
	}
}

// TestFragmentIsNotAPage proves the polled fragment is the part, so the page can
// swap it without a second renderer.
func TestFragmentIsNotAPage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	code, body := get(t, h, "/plan/alpha/alpha-run/?frag=1")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if strings.Contains(body, "<html") || strings.Contains(body, "<footer") {
		t.Fatal("the fragment carried the page chrome")
	}
	if !strings.Contains(body, "first") {
		t.Fatal("the fragment lost the units")
	}
}

// TestJSONCarriesTheModels proves the two JSON routes answer the same structures
// the terminal prints, so a script reads the viewer and the CLI the same way.
func TestJSONCarriesTheModels(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	code, body := get(t, h, "/api/plan")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	var model plan.FleetModel
	if err := json.Unmarshal([]byte(body), &model); err != nil {
		t.Fatalf("fleet json: %v", err)
	}
	if len(model.Rows) != 4 {
		t.Fatalf("fleet has %d rows, want 4", len(model.Rows))
	}

	code, body = get(t, h, "/api/plan/alpha/alpha-run/")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	var snap plan.Snapshot
	if err := json.Unmarshal([]byte(body), &snap); err != nil {
		t.Fatalf("snapshot json: %v", err)
	}
	if snap.Encounter != "alpha-run" || len(snap.Units) != 2 {
		t.Fatalf("snapshot holds %q with %d units", snap.Encounter, len(snap.Units))
	}
}

// TestUnknownRoutes proves a route that names no plan answers 404 and not a
// half-drawn page.
func TestUnknownRoutes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	for _, path := range []string{
		"/plan/nope/nope/",
		"/plan/alpha/alpha-run/nope/",
		"/api/plan/alpha/alpha-run/nope/",
	} {
		if code, _ := get(t, h, path); code != http.StatusNotFound {
			t.Fatalf("%s answered %d, want 404", path, code)
		}
	}
}

// TestPlanPathNoRouteAnswersTheNotFoundPage proves an address the viewer does
// not serve lands on the page that links back to the fleet, not the mux's bare
// 404: the app swaps whatever a plan fetch returns into the pane, so bare text
// would leave the reader on a page with nothing to click.
func TestPlanPathNoRouteAnswersTheNotFoundPage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	for _, path := range []string{"/plan/alpha/", "/plan/alpha/alpha-run/first/extra/"} {
		code, body := get(t, h, path+"?frag=1")
		if code != http.StatusNotFound {
			t.Fatalf("%s answered %d, want 404", path, code)
		}
		if !strings.Contains(body, `<a href="/plan/">`) {
			t.Fatalf("%s gave the reader no way back to the fleet:\n%s", path, body)
		}
	}
}

// TestNamedEncountersAreSeparateRoutes proves two checkouts that share an
// encounter name still have two addresses: the project segment tells them apart.
func TestNamedEncountersAreSeparateRoutes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.server(t)

	code, body := get(t, h, "/plan/beta/alpha-run/")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !strings.Contains(body, f.beta.Path) {
		t.Fatalf("the beta route does not name beta's plan:\n%s", body)
	}
}

// TestNoRootsShowsNothing proves a host whose roots read failed shows no plan
// rather than this process's working directory.
func TestNoRootsShowsNothing(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	Register(mux, Config{
		Session: func(context.Context) Session { return Session{} },
		Run: func(context.Context, string, ...string) ([]byte, error) {
			return nil, os.ErrNotExist
		},
	})
	code, body := get(t, mux, "/plan/")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !strings.Contains(body, "No plan under any root") {
		t.Fatalf("an empty root list did not say so:\n%s", body)
	}
}
