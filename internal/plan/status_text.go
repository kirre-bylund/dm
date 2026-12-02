package plan

import (
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

func RenderText(w io.Writer, s Snapshot) {
	renderHeader(w, s)
	renderUnits(w, s)
	renderMinions(w, s)
	renderLoops(w, s)
	if s.StateAge == "none yet" {
		fmt.Fprintf(w, "\nnothing recorded yet. start with:\n  dm plan set unit %s working --note \"brief written\"\n",
			s.Units[0].ID)
	}
}

// renderHeader is the first three lines: the encounter, the drift note and the
// band counts.
func renderHeader(w io.Writer, s Snapshot) {
	fmt.Fprintf(w, "%s  plan %s  state %s\n", s.Encounter, s.PlanPath, s.StateAge)
	if s.PlanDrift {
		fmt.Fprintf(w, "plan changed since dispatch (%s): re-run dm plan up, or pass --force\n", ShortHash(s.PlanHash))
	}
	fmt.Fprintf(w, "%d minions  %d units", len(s.Minions), len(s.Units))
	for _, sec := range Sections {
		if n := s.Counts[sec.Status]; n > 0 {
			fmt.Fprintf(w, "  %d %s", n, strings.ToLower(sec.Label))
		}
	}
	fmt.Fprintln(w)
}

// renderUnits is the unit table: one section per status, one row per unit.
func renderUnits(w io.Writer, s Snapshot) {
	idW, minW, stW, paneW := 4, 4, 6, 4
	for _, u := range s.Units {
		idW = max(idW, len(u.ID))
		minW = max(minW, len(u.Minion))
		stW = max(stW, len(u.Status))
		paneW = max(paneW, len(u.Pane))
	}

	for _, sec := range Sections {
		var rows []UnitRow
		for _, u := range s.Units {
			if u.Status == sec.Status {
				rows = append(rows, u)
			}
		}
		if len(rows) == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s (%d)\n", sec.Label, len(rows))
		for _, u := range rows {
			agent := "-"
			if u.Agent != "" {
				agent = u.Agent
			}
			where := Pad(u.Minion, minW) + "  " + Pad(agent, 8)
			detail := fmt.Sprintf("deps %d/%d", u.DepsDone, u.DepsTotal)
			if len(u.WaitsOn) > 0 {
				detail += ", waits on " + strings.Join(u.WaitsOn, " ")
			}
			if u.Note != "" {
				detail = collapseLine(u.Note)
			}
			fmt.Fprintf(w, "  %s  %s  %s  %s  %s\n",
				Pad(u.ID, idW), where, Pad(u.Pane, paneW), Pad(u.Status, stW),
				Truncate(detail+": "+collapseLine(u.Goal), 80))
		}
	}
}

// renderMinions is the minion table, one row per declared minion.
func renderMinions(w io.Writer, s Snapshot) {
	if len(s.Minions) == 0 {
		return
	}
	mID, mRole, mStat, mPane := 4, 4, 6, 4
	for _, m := range s.Minions {
		mID = max(mID, len(m.ID))
		mRole = max(mRole, len(m.Role))
		mStat = max(mStat, len(m.Status))
		mPane = max(mPane, len(m.Pane))
	}
	fmt.Fprintf(w, "\nMINIONS (%d)\n", len(s.Minions))
	for _, m := range s.Minions {
		line := fmt.Sprintf("  %s  %s  %s  %s",
			Pad(m.ID, mID), Pad(m.Role, mRole), Pad(m.Status, mStat), Pad(m.Pane, mPane))
		if m.Unit != "" {
			line += "  " + m.Unit
		}
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
}

// renderLoops is the loop table: its round progress and the action it is on.
func renderLoops(w io.Writer, s Snapshot) {
	if len(s.Loops) == 0 {
		return
	}
	idW, focW, roundW := 4, 5, 6
	rounds := make([]string, len(s.Loops))
	for i, l := range s.Loops {
		idW = max(idW, len(l.ID))
		focW = max(focW, len(collapseLine(l.Focus)))
		rounds[i] = fmt.Sprintf("round %d/%d", l.Round, l.Rounds)
		roundW = max(roundW, len(rounds[i]))
	}
	fmt.Fprintf(w, "\nLOOPS (%d)\n", len(s.Loops))
	for i, l := range s.Loops {
		fmt.Fprintf(w, "  %s  %s  %s  %s\n",
			Pad(l.ID, idW), Pad(collapseLine(l.Focus), focW), Pad(rounds[i], roundW), l.State)
	}
}

// collapseLine flattens every whitespace run, newlines included, to one space.
// A goal or note may come from a YAML block scalar, and a table row is one line.
func collapseLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func Age(at string) string {
	if at == "" {
		return "none yet"
	}
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return "unknown"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
}

// RuneLen counts characters, not bytes: the tree connectors and the ellipsis
// are multi-byte, and a width measured in bytes truncates them mid-glyph.
func RuneLen(s string) int { return utf8.RuneCountInString(s) }

func Pad(s string, n int) string {
	if w := RuneLen(s); w >= n {
		return s
	} else {
		return s + strings.Repeat(" ", n-w)
	}
}

func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n < 2 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}
