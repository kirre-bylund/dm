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

	"dm/internal/planweb"
	"dm/internal/wire"
)

// registerPlan mounts the plan routes beside the session page.
func (h *Handler) registerPlan(mux *http.ServeMux) {
	planweb.Register(mux, planweb.Config{
		Roots:      h.planRoots,
		Run:        h.cfg.PlanRun,
		PaneURL:    func(pane string) string { return "/?pane=" + url.QueryEscape(pane) },
		SessionURL: "/",
	})
}

// planRoots is every pane's working directory, deduped: the checkouts to read
// .dungeon under. A read that fails is an empty list, never this daemon's own
// directory, so a viewer that cannot see the session shows no plan rather than
// an unrelated one.
func (h *Handler) planRoots(ctx context.Context) []string {
	m, err := h.rpc(wire.Msg{Action: "list"})
	if err != nil || !m.OK {
		return []string{}
	}
	var res struct {
		Snapshot wire.Snapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(m.Res, &res); err != nil {
		return []string{}
	}
	seen := map[string]bool{}
	roots := []string{}
	for _, p := range res.Snapshot.All {
		dir := p.Cwd
		if dir == "" {
			dir = p.Root
		}
		if dir == "" || !filepath.IsAbs(dir) || seen[dir] {
			continue
		}
		seen[dir] = true
		roots = append(roots, dir)
	}
	return roots
}
