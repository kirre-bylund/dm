package websession

import (
	"dm/internal/keymap"
	"dm/internal/layout"
	"dm/internal/vt"
	"dm/internal/webshell"
)

// fit gives every pane in every window a terminal and a shell at its rect, and
// drops the panes that left. Every window is laid out at the pane area, so a
// switch finds its panes already at the right size and their shells untouched.
func (s *Session) fit() {
	live := map[string]bool{}
	for _, ws := range s.workspaces {
		for _, w := range ws.Windows {
			r := s.windowRects(w)
			for _, id := range layout.AllPanes(w.Root) {
				rect, ok := r[id]
				if !ok {
					continue
				}
				live[id] = true
				if pn := s.panes[id]; pn != nil {
					pn.resize(rect.W, rect.H)
					continue
				}
				s.panes[id] = s.newPane(rect)
			}
		}
	}
	for id := range s.panes {
		if !live[id] {
			delete(s.panes, id)
		}
	}
	for id := range s.sent {
		if !live[id] {
			delete(s.sent, id)
		}
	}
}

// newPane makes a pane's screen and its pretend shell, and draws the banner.
func (s *Session) newPane(rect layout.Rect) *pane {
	sh := webshell.New()
	sh.OnRun = func(line string) {
		if s.forward != nil {
			s.forward(map[string]any{"type": "command", "line": line})
		}
	}
	pn := &pane{term: vt.NewTerm(rect.W, rect.H), sh: sh, ring: newRing(ringBudget)}
	pn.write(sh.Greet())
	return pn
}

// windowRects lays one window out at the pane area. A zoom applies only to the
// window in front, and the zoomed pane covers the rest, which keep their places
// underneath.
func (s *Session) windowRects(w *window) map[string]layout.Rect {
	// The client draws the window tab bar on row 0 and hit-tests with the
	// same helper, so the fake must keep that row free.
	area := layout.PaneAreaForWithTabBar(s.cols, s.rows, s.railWidth())
	out := map[string]layout.Rect{}
	layout.Layout(w.Root, area, s.pad(), out)
	if w == s.activeWindow() && s.zoom != "" {
		if _, ok := out[s.zoom]; ok {
			out[s.zoom] = layout.InsetBox(area, s.pad())
		}
	}
	return out
}

// activeRects is the active window's geometry: the same map a click and a key
// walk.
func (s *Session) activeRects() map[string]layout.Rect {
	if w := s.activeWindow(); w != nil {
		return s.windowRects(w)
	}
	return map[string]layout.Rect{}
}

// pad is the cells between two adjacent pane boxes. It is the keymap's default,
// the width a real session reads from the same file, because the fake has no
// config of its own.
func (s *Session) pad() int {
	return keymap.LoadDefault().Padding()
}

// railWidth is the rail the screen can show: what the page asked for, clamped
// to this many columns. Zero hides it.
func (s *Session) railWidth() int {
	return layout.EffectiveRail(s.cols, s.rail)
}
