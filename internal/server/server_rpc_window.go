package server

import (
	"encoding/json"
	"fmt"
	"strings"

	"dm/internal/wire"
)

// reqCloseWindow answers the close-window action.
func (s *server) reqCloseWindow(cl *client, m wire.Msg) {
	err := s.mutation(func() error { return s.closeWindow(m.Target) })
	s.afterMutation()
	s.reply(cl, m, nil, err)
}

// reqNewWindow answers the new-window action.
func (s *server) reqNewWindow(cl *client, m wire.Msg) {
	var wid, pid string
	err := s.mutation(func() error {
		var e error
		wid, pid, e = s.newWindow(m.Target, m.Name, m.Cwd, m.NoFocus, m.Argv, nil)
		return e
	})
	s.afterMutation()
	s.reply(cl, m, map[string]any{"window": wid, "pane": pid}, err)
}

// reqRunPlugin answers the run-plugin action.
func (s *server) reqRunPlugin(cl *client, m wire.Msg) {
	var req struct {
		Name   string `json:"name"`
		Where  string `json:"where"`
		Source string `json:"source"`
	}
	if len(m.Res) > 0 {
		if err := json.Unmarshal(m.Res, &req); err != nil {
			s.reply(cl, m, nil, fmt.Errorf("run-plugin: %w", err))
			return
		}
	}
	p, ok := s.plugin(req.Name)
	if !ok {
		s.reply(cl, m, nil, fmt.Errorf("no plugin %q", req.Name))
		return
	}
	where := p.Where
	if req.Where != "" {
		where = req.Where
	}
	var id string
	err := s.mutation(func() error {
		var e error
		id, e = s.runPlugin(p, m.Target, where, req.Source)
		return e
	})
	s.afterMutation()
	s.reply(cl, m, map[string]any{"pane": id}, err)
}

// reqPluginList answers the plugin-list action.
func (s *server) reqPluginList(cl *client, m wire.Msg) {
	out := make([]map[string]any, 0)
	for _, p := range s.plugins() {
		out = append(out, map[string]any{
			"name": p.Name, "exec": p.Exec, "cwd": p.Cwd,
			"where": p.Where, "env": p.Env,
		})
	}
	s.reply(cl, m, map[string]any{"plugins": out}, nil)
}

// reqNextWindow answers the next-window / prev-window action.
func (s *server) reqNextWindow(cl *client, m wire.Msg) {
	step := 1
	if m.Action == "prev-window" {
		step = -1
	}
	err := s.mutation(func() error { return s.cycleWindow(step) })
	s.afterMutation()
	s.reply(cl, m, nil, err)
}

// reqSelectWindow answers the select-window action.
func (s *server) reqSelectWindow(cl *client, m wire.Msg) {
	err := s.mutation(func() error { return s.selectWindow(m.Index) })
	s.afterMutation()
	s.reply(cl, m, nil, err)
}

// reqNewWorkspace answers the new-workspace action.
func (s *server) reqNewWorkspace(cl *client, m wire.Msg) {
	var wsid, wid, pid string
	err := s.mutation(func() error {
		var e error
		wsid, wid, pid, e = s.newWorkspace(m.Name, m.Window, m.Cwd, m.Project, m.NoFocus, m.Argv)
		return e
	})
	s.afterMutation()
	s.reply(cl, m, map[string]any{"workspace": wsid, "window": wid, "pane": pid}, err)
}

// reqNextWorkspace answers the next-workspace / prev-workspace action.
func (s *server) reqNextWorkspace(cl *client, m wire.Msg) {
	step := 1
	if m.Action == "prev-workspace" {
		step = -1
	}
	err := s.mutation(func() error { return s.cycleWorkspace(step) })
	s.afterMutation()
	s.reply(cl, m, nil, err)
}

// reqListWorkspaces answers the list-workspaces action.
func (s *server) reqListWorkspaces(cl *client, m wire.Msg) {
	s.reply(cl, m, s.workspaceList(), nil)
}

// reqListPanes answers the list-panes action.
func (s *server) reqListPanes(cl *client, m wire.Msg) {
	s.reply(cl, m, map[string]any{"panes": s.paneListFor(cl)}, nil)
}

// paneListFor is the fleet a client may list: the session's own for every role
// but an agent, and the agent's one pane for an agent.
func (s *server) paneListFor(cl *client) []paneListInfo {
	panes := s.paneList()
	if cl.role != wire.RoleAgent {
		return panes
	}
	out := panes[:0]
	for _, p := range panes {
		if p.ID == cl.pane {
			out = append(out, p)
		}
	}
	return out
}

// reqFocusWindow answers the focus-window action.
func (s *server) reqFocusWindow(cl *client, m wire.Msg) {
	err := s.mutation(func() error { return s.focusWindow(m.Target) })
	s.afterMutation()
	s.reply(cl, m, nil, err)
}

// reqFocusWorkspace answers the focus-workspace action.
func (s *server) reqFocusWorkspace(cl *client, m wire.Msg) {
	err := s.mutation(func() error { return s.focusWorkspace(m.Target) })
	s.afterMutation()
	s.reply(cl, m, nil, err)
}

// reqCloseWorkspace answers the close-workspace action.
func (s *server) reqCloseWorkspace(cl *client, m wire.Msg) {
	err := s.mutation(func() error { return s.closeWorkspace(m.Target) })
	s.afterMutation()
	s.reply(cl, m, nil, err)
}

// reqMoveWindow answers the move-window action.
func (s *server) reqMoveWindow(cl *client, m wire.Msg) {
	// The named window swaps with its neighbour in its workspace. The
	// slice order is the rail, tab bar and cycle order, so the snapshot
	// alone re-renders them.
	err := s.mutation(func() error { return s.moveWindow(m.Target, m.Dir) })
	if err == nil {
		s.pushSnapshot()
	}
	s.reply(cl, m, nil, err)
}

// reqMoveWorkspace answers the move-workspace action.
func (s *server) reqMoveWorkspace(cl *client, m wire.Msg) {
	// The named workspace swaps with its neighbour in its project
	// group. The slice order is the rail and cycle order, so the
	// snapshot alone re-renders them.
	err := s.mutation(func() error { return s.moveWorkspace(m.Target, m.Dir) })
	if err == nil {
		s.pushSnapshot()
	}
	s.reply(cl, m, nil, err)
}

// reqRenameWindow answers the rename-window action.
func (s *server) reqRenameWindow(cl *client, m wire.Msg) {
	err := s.mutation(func() error { return s.renameWindow(m.Target, m.Name) })
	s.afterMutation()
	s.reply(cl, m, nil, err)
}

// reqSetProject answers the set-project action.
func (s *server) reqSetProject(cl *client, m wire.Msg) {
	project := strings.TrimSpace(m.Name)
	err := s.mutation(func() error { return s.setProject(m.Target, project) })
	s.afterMutation()
	s.reply(cl, m, map[string]any{"workspace": m.Target, "project": project}, err)
}

// reqRenameWorkspace answers the rename-workspace action.
func (s *server) reqRenameWorkspace(cl *client, m wire.Msg) {
	name := strings.TrimSpace(m.Name)
	err := s.mutation(func() error { return s.renameWorkspace(m.Target, name) })
	s.afterMutation()
	s.reply(cl, m, map[string]any{"workspace": m.Target, "name": name}, err)
}
