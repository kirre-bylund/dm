package planview

import "dm/internal/plan"

// toggleFold folds or unfolds the selected branch. It sits behind the prefix on space.
// The choice is explicit, so it survives a refresh and beats the auto fold an
// unstarted loop gets.
func (m *viewModel) toggleFold() {
	id := m.selectedID()
	if id == "" {
		return
	}
	m.folded[id] = !m.foldsNow()[id]
	m.foldExplicit[id] = true
	m.rebuildOrder(id)
}

// foldsNow is the fold map the view draws. An operator choice wins. Otherwise a
// loop follows its own rule: unstarted folds, started unfolds.
func (m viewModel) foldsNow() map[string]bool {
	folded := map[string]bool{}
	for id, on := range m.folded {
		if on {
			folded[id] = true
		}
	}
	for _, l := range m.snap.Loops {
		if m.foldExplicit[l.ID] {
			continue
		}
		if !l.Started {
			folded[l.ID] = true
		}
	}
	return folded
}

// rebuildOrder recomputes the display list and keeps the cursor on the same
// unit, not the same row: a refresh reorders everything.
func (m *viewModel) rebuildOrder(keep string) {
	m.order = m.order[:0]
	if m.mode == "tree" {
		lines, _, _ := m.tree()
		for _, line := range lines {
			m.order = append(m.order, line.ID)
		}
	} else {
		for _, u := range m.snap.Units {
			if !m.hidden(u.ID) {
				m.order = append(m.order, u.ID)
			}
		}
	}
	m.cursor = 0
	for i, id := range m.order {
		if id == keep {
			m.cursor = i
		}
	}
	m.clampCursor()
}

// tree builds the display forest once: hide settled work, then fold, then walk.
// It also reports which units have children, so a row can show whether it folds.
func (m viewModel) tree() ([]plan.TreeLine, map[string]int, map[string]bool) {
	roots := plan.PruneForest(plan.BuildForest(m.snap), m.hidden)
	branches := map[string]bool{}
	for _, id := range plan.Foldable(roots) {
		branches[id] = true
	}
	roots, counts := plan.ApplyFolds(roots, m.foldsNow())
	return plan.FlattenForest(roots), counts, branches
}

func (m viewModel) hidden(id string) bool {
	if !m.hideSettled {
		return false
	}
	if m.snapLoop(id) != nil {
		// A loop is the summary of its children. Hiding it would splice its
		// generated units back into the forest as free nodes.
		return false
	}
	st := m.rowByID(id).Status
	return st == "done" || st == "canceled"
}

func (m viewModel) snapLoop(id string) *plan.LoopRow {
	for i := range m.snap.Loops {
		if m.snap.Loops[i].ID == id {
			return &m.snap.Loops[i]
		}
	}
	return nil
}

// loopRow is the summary of a loop: its aggregate state and the pane of the
// unit that is live now.
func (m viewModel) loopRow(l plan.LoopRow) plan.UnitRow {
	r := plan.UnitRow{ID: l.ID, Status: l.State}
	for i, id := range l.Units {
		c := m.unitByID(id)
		if i == 0 {
			r.Inputs = c.Inputs // the loop's entry deps
		}
		if c.Status == "working" && c.Pane != "" {
			r.Pane = c.Pane
			break
		}
		if r.Pane == "" && c.Pane != "" {
			r.Pane = c.Pane
		}
	}
	return r
}

func (m viewModel) unitByID(id string) plan.UnitRow {
	for _, u := range m.snap.Units {
		if u.ID == id {
			return u
		}
	}
	return plan.UnitRow{}
}

func (m viewModel) rowByID(id string) plan.UnitRow {
	if u := m.unitByID(id); u.ID != "" {
		return u
	}
	if l := m.snapLoop(id); l != nil {
		return m.loopRow(*l)
	}
	return plan.UnitRow{}
}

func (m *viewModel) clampCursor() {
	if m.cursor < 0 {
		m.cursor = 0
	}
	if n := len(m.order); n > 0 && m.cursor >= n {
		m.cursor = n - 1
	}
}

func (m viewModel) selectedID() string {
	if m.cursor < 0 || m.cursor >= len(m.order) {
		return ""
	}
	return m.order[m.cursor]
}

func (m viewModel) selected() (plan.UnitRow, bool) {
	id := m.selectedID()
	if id == "" {
		return plan.UnitRow{}, false
	}
	return m.rowByID(id), true
}

// cardRow is the unit a detail card shows. A card opened from a loop round
// names its unit; every other card follows the cursor.
func (m viewModel) cardRow() (plan.UnitRow, bool) {
	if m.cardID != "" {
		u := m.rowByID(m.cardID)
		return u, u.ID != ""
	}
	return m.selected()
}
