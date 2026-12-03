package webui

// The plan viewer is served from this page's own listener. It shares the token,
// the cookie and the pane links, and it reads the session to learn which
// checkouts to scan: the same rule `dm plan fleet --all` uses.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"

	"dm/internal/plan"
	"dm/internal/planweb"
	"dm/internal/wire"
)

// registerPlan mounts the plan routes beside the session page.
func (h *Handler) registerPlan(mux *http.ServeMux) {
	planweb.Register(mux, planweb.Config{
		Session: h.planSession,
		Run:     h.cfg.PlanRun,
		// The lane link leaves the plan for the pane's transcript on the panes
		// tab. A hash on this page's own address keeps the page: the app opens
		// the pane where the reader already is.
		PaneURL: func(pane string) string { return "/#panes&pane=" + url.QueryEscape(pane) },
		// The page the plan is a view in. Every plan route answers it, and the
		// script puts the fragment in its own pane.
		Page:       h.index,
		SessionURL: "#panes",
	})
}

// planSession is what the viewer reads from the session: the checkouts the panes
// work in, for the scan's roots, and the live agents, so a lane's page names the
// status dm holds right now rather than the one the run wrote down.
//
// A read that fails is an empty session, never this daemon's own directory: a
// viewer that cannot see the session shows no plan rather than an unrelated one.
func (h *Handler) planSession(ctx context.Context) planweb.Session {
	m, err := h.rpc(wire.Msg{Action: "list"})
	if err != nil || !m.OK {
		return planweb.Session{Roots: []string{}}
	}
	var res struct {
		Snapshot wire.Snapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(m.Res, &res); err != nil {
		return planweb.Session{Roots: []string{}}
	}
	out := planweb.Session{Roots: []string{}, Agents: map[string]plan.Agent{}}
	seen := map[string]bool{}
	for _, p := range res.Snapshot.All {
		dir := p.Cwd
		if dir == "" {
			dir = p.Root
		}
		if dir != "" && filepath.IsAbs(dir) && !seen[dir] {
			seen[dir] = true
			out.Roots = append(out.Roots, dir)
		}
		// An agent is named by the name its lane was given, which is how the
		// plan finds it; a pane without one contributes no agent.
		if p.Agent && p.Name != "" {
			out.Agents[p.Name] = plan.Agent{Name: p.Name, Pane: p.ID, Status: plan.AgentState(p.Status)}
		}
	}
	return out
}
