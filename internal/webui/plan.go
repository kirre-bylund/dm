package webui

// The plan viewer is served from this page's own listener. It shares the token,
// the cookie and the pane links, and it reads the session to learn which
// checkouts to scan: the same rule `dm plan fleet --all` uses.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"dm/internal/dispatch"
	"dm/internal/fleet"
	"dm/internal/plan"
	"dm/internal/planweb"
	"dm/internal/wire"
)

// registerPlan mounts the plan routes beside the session page.
func (h *Handler) registerPlan(mux *http.ServeMux) {
	planweb.Register(mux, planweb.Config{
		Session:    h.planSession,
		Run:        h.cfg.PlanRun,
		Step:       h.planStep,
		ReadOnly:   h.cfg.ReadOnly,
		PaneURL:    func(pane string) string { return "/?pane=" + url.QueryEscape(pane) },
		SessionURL: "/",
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

// planStep runs one round of an encounter for its page. It takes the encounter's
// lock for the whole round, so a round from a browser and a round from a terminal
// refuse each other rather than overwriting each other's state.
//
// A refusal is a *planweb.StepRefused: the page paints its line. Anything else is
// a failure the page reports as its own.
func (h *Handler) planStep(ctx context.Context, planPath, statePath string) (any, error) {
	lock, err := plan.Acquire(statePath, "next (web)")
	if err != nil {
		var held *plan.HeldError
		if errors.As(err, &held) {
			return nil, &planweb.StepRefused{Reason: err.Error()}
		}
		return nil, err
	}
	defer lock.Release()

	p, findings, err := plan.LoadPlan(planPath)
	if err != nil {
		return nil, err
	}
	if len(findings) > 0 {
		return nil, &planweb.StepRefused{Reason: findings[0].String()}
	}
	st, err := plan.LoadState(statePath)
	if err != nil {
		return nil, err
	}
	var log bytes.Buffer
	o := dispatch.DispatchOpts{
		PlanPath:      planPath,
		StatePath:     statePath,
		Poll:          2 * time.Second,
		AcceptTimeout: 10 * time.Minute,
		Timeout:       30 * time.Minute,
		Out:           &log,
	}
	// The page has no --force: a plan edited after dispatch is a decision for the
	// terminal, where the operator can read the diff the edit produced.
	if code := o.GuardPlan(&st, &log); code != 0 {
		return nil, &planweb.StepRefused{Reason: strings.TrimSpace(log.String())}
	}
	var d dispatch.Digest
	if _, err := dispatch.Step(ctx, fleet.At(h.cfg.Root, h.cfg.Session), o, p, &st, &d); err != nil {
		return nil, err
	}
	return d, nil
}
