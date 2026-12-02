package plan

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// FleetModel is the whole fleet as plain data: one row per unit over every
// encounter discoverPlans finds. It renders nothing, starts nothing, and keeps
// no state of its own.
type FleetModel struct {
	Encounters []FleetEncounter `json:"encounters"`
	Rows       []FleetRow       `json:"rows"`
	Summary    FleetSummary     `json:"summary"`
	Sources    FleetSources     `json:"sources"`
}

// FleetSummary is what the kept encounters hold once the filter has run. It is
// counted from the rows, so a figure here and the list below cannot disagree.
type FleetSummary struct {
	Plans   int `json:"plans"`
	Repos   int `json:"repos"`
	Units   int `json:"units"`
	Working int `json:"working"`
	Blocked int `json:"blocked"`
	Ready   int `json:"ready"`
	Failed  int `json:"failed"`
	Settled int `json:"settled"`
}

// FleetEncounter is one encounter the fleet looked at. Repo and Project are the
// loaded plan's fields, never a guess from the path. Err carries a plan or
// state that could not be read, so the view can name it instead of dropping it.
type FleetEncounter struct {
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	Repo      string    `json:"repo,omitempty"`
	Project   string    `json:"project,omitempty"`
	LastTouch time.Time `json:"last_touch"`
	Err       string    `json:"err,omitempty"`
}

// FleetRow is one unit. Status, pane, worktree, branch, ahead and dirty come
// from the state file alone. WT adds facts worktrunk can prove, and Review says
// whether a hunk session is open on this worktree. UnitTouch is when this unit
// itself last moved, which orders two units inside one plan.
type FleetRow struct {
	Encounter  string       `json:"encounter"`
	Repo       string       `json:"repo,omitempty"`
	ID         string       `json:"id"`
	Minion     string       `json:"minion"`
	Role       string       `json:"role"`
	Status     string       `json:"status"`
	Pane       string       `json:"pane,omitempty"`
	Worktree   string       `json:"worktree,omitempty"`
	Branch     string       `json:"branch,omitempty"`
	Ahead      int          `json:"ahead"`
	Dirty      int          `json:"dirty"`
	Accept     string       `json:"accept,omitempty"`
	LastReport *time.Time   `json:"last_report,omitempty"`
	UnitTouch  time.Time    `json:"unit_touch"`
	LastTouch  time.Time    `json:"last_touch"`
	WT         *FleetWT     `json:"wt,omitempty"`
	Review     *FleetReview `json:"review,omitempty"`
}

// FleetWT is what worktrunk says about one worktree. A nil pointer on a row
// means worktrunk had no fact for that path, not that the numbers are zero.
type FleetWT struct {
	Added   *int         `json:"added,omitempty"`
	Deleted *int         `json:"deleted,omitempty"`
	PR      *FleetPR     `json:"pr,omitempty"`
	Checks  *FleetChecks `json:"checks,omitempty"`
}

type FleetPR struct {
	Number    int    `json:"number,omitempty"`
	URL       string `json:"url,omitempty"`
	Review    string `json:"review,omitempty"`
	Mergeable *bool  `json:"mergeable,omitempty"`
}

type FleetChecks struct {
	Status string `json:"status,omitempty"`
	Source string `json:"source,omitempty"`
	Stale  bool   `json:"stale,omitempty"`
}

// FleetReview is a live hunk review on a worktree.
type FleetReview struct {
	Session string `json:"session"`
}

type FleetSources struct {
	Worktrunk FleetSource `json:"worktrunk"`
	Hunk      FleetSource `json:"hunk"`
}

// FleetSource says whether a source answered. A source that failed contributes
// nothing and is marked unavailable; the model still renders.
type FleetSource struct {
	Available bool   `json:"available"`
	Err       string `json:"err,omitempty"`
}

// CommandRunner is the only way the model reaches a subprocess. Tests pass a
// fake runner, so a missing tool is an unavailable source, never a failure.
type CommandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

// FleetOptions is what a caller can change about a scan. Roots nil reads the
// nearest .dungeon from the working directory, as it always has. Roots non-nil
// reads <root>/.dungeon for each root, and an empty slice reads nothing: a
// caller whose roots read failed shows no plans rather than the cwd's.
// RunningOnly drops every encounter with no unit in play.
type FleetOptions struct {
	Roots       []string
	RunningOnly bool
	Run         CommandRunner
	Cache       *FleetCache
	Now         func() time.Time
}

// The worktrunk call is the expensive one. A few seconds keeps a refresh tick
// from repeating it without showing a figure that has already gone stale.
const FleetWTCacheTTL = 5 * time.Second

// FleetCache holds the last worktrunk answer per repo. The zero value is ready.
// It is passed in rather than kept in a global, so the caller owns its lifetime.
type FleetCache struct {
	mu sync.Mutex
	wt map[string]fleetWTCacheEntry
}

type fleetWTCacheEntry struct {
	At        time.Time
	Facts     map[string]FleetWT
	Available bool
	Err       string
}

func (c *FleetCache) lookup(repo string, now time.Time) (fleetWTCacheEntry, bool) {
	if c == nil {
		return fleetWTCacheEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.wt[repo]
	if !ok || now.Sub(entry.At) >= FleetWTCacheTTL {
		return fleetWTCacheEntry{}, false
	}
	return entry, true
}

func (c *FleetCache) store(repo string, entry fleetWTCacheEntry) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wt == nil {
		c.wt = map[string]fleetWTCacheEntry{}
	}
	c.wt[repo] = entry
}

// BuildFleetModel reads every encounter the options name and returns one
// snapshot. An unreadable encounter is named in Encounters and contributes no
// rows; the rest still load. A lane worktree carries the tracked plan.yaml, so
// the same encounter is discovered under the main checkout and under every
// lane: the plan's repo and the encounter name make it one.
func BuildFleetModel(ctx context.Context, opts FleetOptions) FleetModel {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	run := opts.Run
	if run == nil {
		run = execCommand
	}

	model := FleetModel{
		Encounters: []FleetEncounter{},
		Rows:       []FleetRow{},
	}
	var candidates []fleetCandidate
	seen := map[string]int{}

	for _, e := range fleetDiscover(opts.Roots) {
		c := fleetCandidate{row: FleetEncounter{
			Name:      e.Name,
			Path:      e.Path,
			LastTouch: lastTouched(e.Path),
		}}
		switch {
		case e.Err != nil:
			c.row.Err = e.Err.Error()
		default:
			plan, findings, err := LoadPlan(e.Path)
			switch {
			case err != nil:
				c.row.Err = err.Error()
			case len(findings) > 0:
				c.row.Err = findings[0].String()
			default:
				statePath := StatePath(e.Path)
				state, err := LoadState(statePath)
				if err != nil {
					c.row.Err = err.Error()
					break
				}
				c.row.Repo, c.row.Project = plan.Repo, plan.Project
				name := plan.Encounter
				if name == "" {
					name = e.Name
				}
				_, statErr := os.Stat(statePath)
				c.load = &fleetLoad{name: name, plan: plan, state: state, hasState: statErr == nil}
			}
		}
		if c.load == nil {
			candidates = append(candidates, c)
			continue
		}
		key := fleetDedupeKey(c.load.plan.Repo, c.load.name, c.row.Path)
		if i, ok := seen[key]; ok {
			if c.outranks(candidates[i]) {
				candidates[i] = c
			}
			continue
		}
		seen[key] = len(candidates)
		candidates = append(candidates, c)
	}

	// Newest touch first, so the picker opens on the encounter last worked,
	// whichever root it came from.
	sort.SliceStable(candidates, func(i, j int) bool {
		if !candidates[i].row.LastTouch.Equal(candidates[j].row.LastTouch) {
			return candidates[i].row.LastTouch.After(candidates[j].row.LastTouch)
		}
		return candidates[i].row.Path < candidates[j].row.Path
	})

	repos := map[string]bool{}
	var encounters []fleetCandidate
	for _, c := range candidates {
		if c.load != nil && opts.RunningOnly && !fleetInPlay(c.load.plan, c.load.state) {
			continue
		}
		model.Encounters = append(model.Encounters, c.row)
		if c.load == nil {
			continue
		}
		encounters = append(encounters, c)
		if c.load.plan.Repo != "" {
			repos[c.load.plan.Repo] = true
		}
	}
	// A plan is an encounter whose plan and state loaded. A broken one is named
	// above the list, not counted as a plan.
	model.Summary.Plans = len(encounters)
	model.Summary.Repos = len(repos)

	repoList := make([]string, 0, len(repos))
	for repo := range repos {
		repoList = append(repoList, repo)
	}
	sort.Strings(repoList)

	facts, wtSource := loadFleetWT(ctx, run, opts.Cache, now, repoList)
	model.Sources.Worktrunk = wtSource
	reviews := map[string]string{}
	hunkSource := FleetSource{Err: "no encounter to join"}
	if len(encounters) > 0 {
		reviews, hunkSource = loadFleetReviews(ctx, run)
	}
	model.Sources.Hunk = hunkSource

	for _, enc := range encounters {
		roleOf := map[string]string{}
		for _, m := range enc.load.plan.Minions {
			roleOf[m.ID] = m.Role
		}
		for _, u := range enc.load.plan.Units {
			ms := enc.load.state.Minions[u.Minion]
			row := FleetRow{
				Encounter: enc.load.name,
				Repo:      enc.load.plan.Repo,
				ID:        u.ID,
				Minion:    u.Minion,
				Role:      roleOf[u.Minion],
				Status:    enc.load.state.UnitStatus(u.ID),
				Pane:      ms.Pane,
				Worktree:  ms.Worktree,
				Branch:    ms.Branch,
				Ahead:     ms.Ahead,
				Dirty:     ms.Dirty,
				Accept:    u.Accept,
				LastTouch: enc.row.LastTouch,
			}
			if row.Worktree != "" {
				if fact, ok := facts[fleetPath(row.Worktree)]; ok {
					row.WT = copyFleetWT(fact)
				}
				if session, ok := reviews[fleetPath(row.Worktree)]; ok {
					row.Review = &FleetReview{Session: session}
				}
			}
			report := filepath.Join(filepath.Dir(enc.row.Path), "reports", u.ID+".md")
			if info, err := os.Stat(report); err == nil {
				at := info.ModTime()
				row.LastReport = &at
			}
			row.UnitTouch = fleetUnitTouch(enc.load.state, u.ID, row.LastReport)
			model.Rows = append(model.Rows, row)
			model.Summary.count(row.Status)
		}
	}
	return model
}

// fleetCandidate is one discovered encounter. load is nil when the plan or its
// state could not be read, and row then carries the error instead.
type fleetCandidate struct {
	row  FleetEncounter
	load *fleetLoad
}

type fleetLoad struct {
	name     string
	plan     Plan
	state    State
	hasState bool
}

// outranks reports whether a is the copy of an encounter to keep when two roots
// hold the same one. A lane worktree carries the tracked plan.yaml and no state
// file, so the checkout that has a state is the one with the run, however fresh
// the lane's checkout is. Between two that both have one, the fresher touch
// wins, and the path breaks a tie so the answer does not depend on root order.
func (a fleetCandidate) outranks(b fleetCandidate) bool {
	if a.load.hasState != b.load.hasState {
		return a.load.hasState
	}
	if !a.row.LastTouch.Equal(b.row.LastTouch) {
		return a.row.LastTouch.After(b.row.LastTouch)
	}
	return a.row.Path < b.row.Path
}

// fleetDiscover is every encounter the options name: the cwd's nearest .dungeon
// when Roots is nil, and each root's otherwise. An empty Roots reads nothing,
// which is what a caller wants when its roots read failed.
func fleetDiscover(roots []string) []Encounter {
	if roots == nil {
		return DiscoverPlans()
	}
	var out []Encounter
	for _, root := range roots {
		out = append(out, discoverPlansFrom(filepath.Join(root, ".dungeon"))...)
	}
	return out
}

// fleetDedupeKey is what makes two discoveries one encounter: the plan's repo
// field plus the encounter name. A plan that names no repo falls back to its own
// path, so two repo-less plans never fold into one.
func fleetDedupeKey(repo, name, path string) string {
	if repo == "" {
		return "\x00" + path
	}
	return repo + "\x00" + name
}

// fleetLiveStatuses keep an encounter in play: a lane running, a unit blocked,
// or work ready or failed for the operator to judge. Everything else is
// history.
var fleetLiveStatuses = map[string]bool{
	"working": true,
	"blocked": true,
	"ready":   true,
	"failed":  true,
}

// fleetInPlay reports whether any unit of the plan is still in play. A plan with
// no state file reads every unit as planned, so it is not in play.
func fleetInPlay(p Plan, st State) bool {
	for _, u := range p.Units {
		if fleetLiveStatuses[st.UnitStatus(u.ID)] {
			return true
		}
	}
	return false
}

// count folds one row into the summary the way the view paints it. Working,
// blocked and failed are named, done and canceled are settled, and every other
// status, planned, waiting, unproven or rejected, is the ready band. Every row
// lands in exactly one band, so the bands sum to Units.
func (s *FleetSummary) count(status string) {
	s.Units++
	switch status {
	case "working":
		s.Working++
	case "blocked":
		s.Blocked++
	case "failed":
		s.Failed++
	case "done", "canceled":
		s.Settled++
	default:
		s.Ready++
	}
}

// fleetUnitTouch is when this unit itself last moved: the timestamp its state
// entry recorded, or its report when that is newer. The encounter's touch is
// shared by every unit in the plan, so it cannot order two of them.
func fleetUnitTouch(st State, id string, report *time.Time) time.Time {
	var newest time.Time
	if us, ok := st.Units[id]; ok {
		if at, err := time.Parse(time.RFC3339, us.At); err == nil {
			newest = at
		}
	}
	if report != nil && report.After(newest) {
		newest = *report
	}
	return newest
}

func fleetPath(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Clean(path)
}

func execCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

func copyFleetWT(in FleetWT) *FleetWT {
	out := in
	if in.Added != nil {
		v := *in.Added
		out.Added = &v
	}
	if in.Deleted != nil {
		v := *in.Deleted
		out.Deleted = &v
	}
	if in.PR != nil {
		pr := *in.PR
		out.PR = &pr
	}
	if in.Checks != nil {
		checks := *in.Checks
		out.Checks = &checks
	}
	return &out
}

type fleetWTEnvelope struct {
	Schema int           `json:"schema"`
	Items  []fleetWTItem `json:"items"`
}

type fleetWTItem struct {
	Worktree *struct {
		Path    string `json:"path"`
		Changes *struct {
			Diff *struct {
				Added   int `json:"added"`
				Deleted int `json:"deleted"`
			} `json:"diff"`
		} `json:"changes"`
	} `json:"worktree"`
	PR *struct {
		Number    int    `json:"number"`
		URL       string `json:"url"`
		Review    string `json:"review"`
		Mergeable *bool  `json:"mergeable"`
	} `json:"pr"`
	Checks *struct {
		Status string `json:"status"`
		Source string `json:"source"`
		Stale  bool   `json:"stale"`
	} `json:"checks"`
}

// loadFleetWT asks worktrunk once per repo. The whole source is unavailable if
// any repo failed: a partial answer must not look like a complete one. The
// cache is stamped when a scan ends, so a scan slower than the TTL is not
// stale the moment it lands.
func loadFleetWT(ctx context.Context, run CommandRunner, cache *FleetCache, clock func() time.Time, repos []string) (map[string]FleetWT, FleetSource) {
	if len(repos) == 0 {
		return nil, FleetSource{Err: "no encounter repo to read"}
	}
	all := map[string]FleetWT{}
	for _, repo := range repos {
		entry, ok := cache.lookup(repo, clock())
		if !ok {
			out, err := run(ctx, "wt", "-C", repo, "list", "--format=json", "--full")
			at := clock()
			if err != nil {
				entry = fleetWTCacheEntry{At: at, Err: fmt.Sprintf("wt: %v", err)}
			} else if facts, err := parseFleetWT(out); err != nil {
				entry = fleetWTCacheEntry{At: at, Err: fmt.Sprintf("wt: %v", err)}
			} else {
				entry = fleetWTCacheEntry{At: at, Facts: facts, Available: true}
			}
			cache.store(repo, entry)
		}
		if !entry.Available {
			return nil, FleetSource{Err: entry.Err}
		}
		for path, fact := range entry.Facts {
			all[path] = fact
		}
	}
	return all, FleetSource{Available: true}
}

func parseFleetWT(out []byte) (map[string]FleetWT, error) {
	var env fleetWTEnvelope
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, err
	}
	if env.Schema != 2 {
		return nil, fmt.Errorf("unsupported wt JSON schema %d", env.Schema)
	}
	facts := map[string]FleetWT{}
	for _, item := range env.Items {
		if item.Worktree == nil || item.Worktree.Path == "" {
			continue
		}
		fact := FleetWT{}
		if item.Worktree.Changes != nil && item.Worktree.Changes.Diff != nil {
			added, deleted := item.Worktree.Changes.Diff.Added, item.Worktree.Changes.Diff.Deleted
			fact.Added, fact.Deleted = &added, &deleted
		}
		if item.PR != nil {
			fact.PR = &FleetPR{
				Number:    item.PR.Number,
				URL:       item.PR.URL,
				Review:    item.PR.Review,
				Mergeable: item.PR.Mergeable,
			}
		}
		if item.Checks != nil {
			fact.Checks = &FleetChecks{
				Status: item.Checks.Status,
				Source: item.Checks.Source,
				Stale:  item.Checks.Stale,
			}
		}
		facts[fleetPath(item.Worktree.Path)] = fact
	}
	return facts, nil
}

type fleetHunkEnvelope struct {
	Sessions []struct {
		SessionID string `json:"sessionId"`
		RepoRoot  string `json:"repoRoot"`
	} `json:"sessions"`
}

// loadFleetReviews joins live hunk sessions by repo root. Hunk reports its
// session's current repo root, which is the worktree the review is open on.
func loadFleetReviews(ctx context.Context, run CommandRunner) (map[string]string, FleetSource) {
	out, err := run(ctx, "hunk", "session", "list", "--json")
	if err != nil {
		return nil, FleetSource{Err: fmt.Sprintf("hunk: %v", err)}
	}
	var env fleetHunkEnvelope
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, FleetSource{Err: fmt.Sprintf("hunk: %v", err)}
	}
	reviews := map[string]string{}
	for _, session := range env.Sessions {
		if session.SessionID == "" || session.RepoRoot == "" {
			continue
		}
		reviews[fleetPath(session.RepoRoot)] = session.SessionID
	}
	return reviews, FleetSource{Available: true}
}
