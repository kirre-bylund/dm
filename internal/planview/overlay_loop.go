package planview

import (
	"dm/internal/cells"
	"dm/internal/plan"
	"fmt"
)

// A loop round pairs a review with the fix it judges. The final review has no
// fix of its own: it judges the last round's fix.
type loopRoundRow struct {
	Round     int
	Final     bool
	Review    plan.UnitRow
	Fix       plan.UnitRow
	hasReview bool
	hasFix    bool
}

// loopRounds is one row per round, plus the final review when the loop has
// generated units. A loop with no generated units has no timeline rows.
func (m viewModel) loopRounds(l plan.LoopRow) []loopRoundRow {
	if len(l.Units) == 0 || l.Rounds < 1 {
		return nil
	}
	rows := make([]loopRoundRow, l.Rounds)
	for i := range rows {
		rows[i].Round = i + 1
	}
	var final *loopRoundRow
	for _, id := range l.Units {
		kind, round, ok := plan.LoopChildKind(l.ID, id)
		if !ok {
			continue
		}
		u := m.unitByID(id)
		if u.ID == "" {
			continue
		}
		if kind == "review" && round == l.Rounds+1 {
			final = &loopRoundRow{Round: round, Final: true, Review: u, hasReview: true}
			continue
		}
		if round < 1 || round > l.Rounds {
			continue
		}
		switch kind {
		case "review":
			rows[round-1].Review, rows[round-1].hasReview = u, true
		case "fix":
			rows[round-1].Fix, rows[round-1].hasFix = u, true
		}
	}
	if final != nil {
		rows = append(rows, *final)
	}
	return rows
}

func (m viewModel) selectedLoop() *plan.LoopRow {
	return m.snapLoop(m.selectedID())
}

func (m viewModel) selectedLoopRounds() []loopRoundRow {
	l := m.selectedLoop()
	if l == nil {
		return nil
	}
	return m.loopRounds(*l)
}

// currentRoundIndex opens the timeline on the loop's current round.
func (m viewModel) currentRoundIndex(l plan.LoopRow) int {
	rows := m.loopRounds(l)
	if len(rows) == 0 {
		return 0
	}
	for i, r := range rows {
		if !r.Final && r.Round == l.Round {
			return i
		}
	}
	return min(max(l.Round-1, 0), len(rows)-1)
}

// roundPick is the unit a round's card and lane mean: the live one when there
// is one, else the review that judges the round.
func (m viewModel) roundPick(r loopRoundRow) (plan.UnitRow, bool) {
	candidates := make([]plan.UnitRow, 0, 2)
	if r.hasReview {
		candidates = append(candidates, r.Review)
	}
	if r.hasFix {
		candidates = append(candidates, r.Fix)
	}
	if len(candidates) == 0 {
		return plan.UnitRow{}, false
	}
	for _, working := range []bool{true, false} {
		for _, u := range candidates {
			if u.Status == "working" && (!working || u.Pane != "") {
				return u, true
			}
		}
	}
	for _, u := range candidates {
		if u.Pane != "" {
			return u, true
		}
	}
	return candidates[0], true
}

func (m viewModel) roundUnit() (plan.UnitRow, bool) {
	rows := m.selectedLoopRounds()
	if m.roundIdx < 0 || m.roundIdx >= len(rows) {
		return plan.UnitRow{}, false
	}
	return m.roundPick(rows[m.roundIdx])
}

// liveLoopUnit is the loop's live lane, used when space f is pressed on the
// summary row itself.
func (m viewModel) liveLoopUnit(l plan.LoopRow) (plan.UnitRow, bool) {
	var any plan.UnitRow
	for _, id := range l.Units {
		u := m.unitByID(id)
		if u.ID == "" {
			continue
		}
		if any.ID == "" {
			any = u
		}
		if u.Status == "working" && u.Pane != "" {
			return u, true
		}
	}
	for _, id := range l.Units {
		u := m.unitByID(id)
		if u.Status == "working" {
			return u, true
		}
	}
	for _, id := range l.Units {
		u := m.unitByID(id)
		if u.Pane != "" {
			return u, true
		}
	}
	return any, any.ID != ""
}

func (m *viewModel) openRoundCard() {
	u, ok := m.roundUnit()
	if !ok {
		return
	}
	m.cardID = u.ID
	m.artIdx = 0
	m.overlay = "detail"
}

// loopOverlay is the round timeline: what the loop is, where it is, and one
// line per round with the review and the fix that round produced.
func (m viewModel) loopOverlay() string {
	l := m.selectedLoop()
	if l == nil {
		return ovPaint(ovDimStyle, "no loop")
	}
	inner := max(20, min(m.width-6, 110))
	var lines []string

	lines = append(lines,
		ovPaint(ovBoldStyle, l.ID)+"  "+ovPaint(ovStatusOf(l.State), l.State)+ovPaint(ovDimStyle, "  loop"),
		"")
	lines = append(lines, ovWrapLines("focus: "+collapseSpace(l.Focus), inner-7)...)
	lines = append(lines, fmt.Sprintf("cap: %d · current round: %d of %d", l.Rounds, l.Round, l.Rounds))
	lines = append(lines, ovWrapLines("pass: "+collapseSpace(l.Pass), inner-6)...)

	rows := m.loopRounds(*l)
	lines = append(lines, "", ovPaint(ovSectionStyle, fmt.Sprintf("ROUNDS %d", len(rows))))
	if len(rows) == 0 {
		lines = append(lines, ovPaint(ovDimStyle, "no rounds yet. the loop expands when it is dispatched."))
	}
	for i, r := range rows {
		mark := "  "
		if i == m.roundIdx {
			mark = "▸ "
		}
		label := fmt.Sprintf("round %d", r.Round)
		if r.Final {
			label = "final"
		}
		review, fix := "-", "-"
		if r.hasReview {
			review = r.Review.Status
		}
		if r.hasFix {
			fix = r.Fix.Status
		}
		line := cells.Truncate(fmt.Sprintf("%s%s  review %-9s  fix %-9s", mark, plan.Pad(label, 7), review, fix), inner)
		if i == m.roundIdx {
			lines = append(lines, ovPaint(ovSelectedStyle, line))
		} else {
			lines = append(lines, line)
		}
		// A failed verdict carries the reason in the unit's note. Name it under
		// the round, so the operator sees what the reviewer actually saw.
		note := ""
		if r.hasReview && r.Review.Status == "failed" {
			note = r.Review.Note
		}
		if note == "" && r.hasFix && r.Fix.Status == "failed" {
			note = r.Fix.Note
		}
		if note != "" {
			for _, noteline := range ovWrapLines("note: "+collapseSpace(note), max(10, inner-4)) {
				lines = append(lines, ovPaint(ovDimStyle, "    "+noteline))
			}
		}
	}

	hint := ovPaint(ovDimStyle, "j/k round · enter card · space f lane · esc close")
	return ovPlace(ovFrame(inner, lines), m.width, max(4, m.height-5)) + "\n" + hint
}
