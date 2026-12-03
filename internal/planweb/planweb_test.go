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
	"time"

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
			return "/?pane=" + pane
		},
		Run: func(context.Context, string, ...string) ([]byte, error) {
			return nil, os.ErrNotExist
		},
	})
	return mux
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

// TestEncounterPageKeepsTheProseOut proves the encounter page lists units and
// their facts and carries no report body, so it stays one screen.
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
		"landed as one commit",
		"alpha-run/integration@0f1e2d3",
		"1/1",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("%q missing from the encounter page", want)
		}
	}
	if strings.Contains(body, "What changed") {
		t.Fatal("the encounter page must not carry a report body")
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
		`href="/?pane=w4p2"`,
		"(blocked)",
		"go test ./a",
		"landed as one commit",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("%q missing from the unit page", want)
		}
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

// steppable is a server whose round blocks on a channel, so a test can look at
// the job while it is running.
func steppable(t *testing.T, f fixture, readOnly bool) (http.Handler, chan struct{}) {
	t.Helper()
	release := make(chan struct{})
	mux := http.NewServeMux()
	Register(mux, Config{
		Session:  func(context.Context) Session { return Session{Roots: f.roots} },
		ReadOnly: readOnly,
		Run: func(context.Context, string, ...string) ([]byte, error) {
			return nil, os.ErrNotExist
		},
		Step: func(ctx context.Context, planPath, statePath string) (any, error) {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return map[string]any{"dispatched": []string{"ship-the-page"}}, nil
		},
	})
	return mux, release
}

func post(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// TestRoundIsAJob proves a round is started and then asked about, not held open:
// a settle pass runs the unit's accept command, which is minutes.
func TestRoundIsAJob(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h, release := steppable(t, f, false)
	const route = "/plan/alpha/alpha-run/step"

	if code, body := post(t, h, route); code != http.StatusOK {
		t.Fatalf("start answered %d: %s", code, body)
	}
	code, body := get(t, h, route)
	if code != http.StatusOK || !strings.Contains(body, `"running":true`) {
		t.Fatalf("the round is not reported running: %d %s", code, body)
	}
	if code, body := post(t, h, route); code != http.StatusConflict {
		t.Fatalf("a second round was accepted: %d %s", code, body)
	}
	close(release)

	// The job finishes on its own goroutine, so the test waits for the answer
	// rather than assuming a turn of the scheduler.
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, body = get(t, h, route)
		if strings.Contains(body, `"running":false`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the round never finished: %s", body)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(body, "ship-the-page") {
		t.Fatalf("the finished round lost its digest: %s", body)
	}
}

// TestReadOnlyViewerCannotAct proves a read-only listener draws no control and
// refuses the route, rather than showing a button that answers 403.
func TestReadOnlyViewerCannotAct(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h, _ := steppable(t, f, true)

	if code, _ := post(t, h, "/plan/alpha/alpha-run/step"); code != http.StatusForbidden {
		t.Fatalf("a read-only listener ran a round: %d", code)
	}
	_, body := get(t, h, "/plan/alpha/alpha-run/")
	if strings.Contains(body, `id="step"`) {
		t.Fatal("a read-only page drew the round control")
	}
}

// TestWritableViewerDrawsTheControl proves the encounter page is where a round
// can be started, and that the fleet page offers none.
func TestWritableViewerDrawsTheControl(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h, _ := steppable(t, f, false)

	if _, body := get(t, h, "/plan/alpha/alpha-run/"); !strings.Contains(body, `id="step"`) {
		t.Fatal("the encounter page drew no round control")
	}
	if _, body := get(t, h, "/plan/"); strings.Contains(body, `id="step"`) {
		t.Fatal("the fleet page offered a round: a round is one encounter's")
	}
}
