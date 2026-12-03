package webui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dm/internal/wire"
)

const planFixture = `encounter: lane-page
repo: REPO
project: lane
base: main
concurrency: 1
minions:
  - {id: w1, role: worker, worktree: w1}
units:
  - id: ship-the-page
    minion: w1
    paths: [page/**]
    goal: Ship the page.
    accept: go test ./page
`

// TestPlanViewerIsBehindTheToken proves the plan routes are the session page's
// routes: one token, one cookie, no second access model.
func TestPlanViewerIsBehindTheToken(t *testing.T) {
	rootDir := root(t, "main")
	srv := httptest.NewServer(handler(Config{Session: "main", Root: rootDir, Token: "tok", PlanRun: noTools}))
	defer srv.Close()

	res := get(t, srv.URL, "/plan/")
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d without a token, want 401", res.StatusCode)
	}

	res = get(t, srv.URL, "/plan/?t=tok")
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d with the token, want 200", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content type %q", ct)
	}
}

// TestPlanViewerReadsTheSessionRoots proves the viewer scans the checkout a pane
// works in, not the daemon's own directory.
func TestPlanViewerReadsTheSessionRoots(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, ".dungeon")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	plan := strings.ReplaceAll(planFixture, "REPO", repo)
	if err := os.WriteFile(filepath.Join(dir, "plan.yaml"), []byte(plan), 0o644); err != nil {
		t.Fatal(err)
	}

	rootDir := root(t, "main")
	fakeSession(t, rootDir, "main", wire.Snapshot{
		Session: "main",
		All:     []wire.AllPane{{ID: "w4p1", Cwd: repo}},
	}, nil)
	srv := httptest.NewServer(handler(Config{Session: "main", Root: rootDir, Token: "tok", PlanRun: noTools}))
	defer srv.Close()

	// The page is the app's own document; the plan is its fragment, which is
	// what the page fetches into its pane.
	for _, path := range []string{"/plan/?t=tok&frag=1", "/plan/lane/lane-page/?t=tok&frag=1", "/plan/lane/lane-page/ship-the-page/?t=tok&frag=1"} {
		res := get(t, srv.URL, path)
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s answered %d: %s", path, res.StatusCode, body)
		}
		if !strings.Contains(string(body), "ship-the-page") {
			t.Fatalf("%s does not name the unit:\n%s", path, body)
		}
	}
}

// TestPlanViewerWithoutTheSessionShowsNoPlan proves a session that answers
// nothing yields an empty viewer, not a walk of the daemon's working directory.
func TestPlanViewerWithoutTheSessionShowsNoPlan(t *testing.T) {
	srv := httptest.NewServer(handler(Config{Session: "main", Root: root(t, "main"), Token: "tok", PlanRun: noTools}))
	defer srv.Close()

	res := get(t, srv.URL, "/plan/?t=tok&frag=1")
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", res.StatusCode, body)
	}
	if !strings.Contains(string(body), "No plan under any root") {
		t.Fatalf("an unreachable session did not say so:\n%s", body)
	}
}

// TestPlanRoutesAnswerTheAppPage proves the plan is a view in the session page
// and not a page of its own: the route answers the app's document, with the
// plan pane and the tab that shows it, and the fragment carries the plan.
func TestPlanRoutesAnswerTheAppPage(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, ".dungeon")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	plan := strings.ReplaceAll(planFixture, "REPO", repo)
	if err := os.WriteFile(filepath.Join(dir, "plan.yaml"), []byte(plan), 0o644); err != nil {
		t.Fatal(err)
	}
	rootDir := root(t, "main")
	fakeSession(t, rootDir, "main", wire.Snapshot{
		Session: "main",
		All:     []wire.AllPane{{ID: "w4p1", Cwd: repo}},
	}, nil)
	srv := httptest.NewServer(handler(Config{Session: "main", Root: rootDir, Token: "tok", PlanRun: noTools}))
	defer srv.Close()

	for _, path := range []string{"/plan/", "/plan/lane/lane-page/", "/plan/lane/lane-page/ship-the-page/"} {
		res := get(t, srv.URL, path+"?t=tok")
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s answered %d", path, res.StatusCode)
		}
		for _, want := range []string{`id="view-plan"`, `id="tab-plan"`, `href="#plan"`} {
			if !strings.Contains(string(body), want) {
				t.Fatalf("%s is not the app page: %q is missing", path, want)
			}
		}
		if strings.Contains(string(body), "ship-the-page") {
			t.Fatalf("%s carried the plan body, so it is not the app page", path)
		}
	}
}

// noTools is the scan's subprocess in a test: it answers nothing, so a test
// never runs worktrunk or hunk and never depends on either being installed.
func noTools(context.Context, string, ...string) ([]byte, error) {
	return nil, os.ErrNotExist
}
