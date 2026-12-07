package planview

import (
	"fmt"
	"os"
	"strings"
	"time"

	"dm/internal/plan"
)

// The view draws two different nothings. fleetNone means the row never carried
// the field: a unit with no worktree has no diff to measure. fleetUnknown means
// the fact should exist and was not read, because a source failed or the state
// never recorded it. A zero is neither.
const (
	fleetUnknown = "?"
	fleetNone    = "-"
)

func orUnknown(s string) string {
	if s == "" {
		return fleetUnknown
	}
	return s
}

func fleetPane(row plan.FleetRow) string { return orUnknown(row.Pane) }

func fleetBranch(row plan.FleetRow) string { return orUnknown(row.Branch) }

// fleetChanged is the uncommitted diff worktrunk reports, never the branch's
// own commits. A row with a worktree and no worktrunk fact has an unknown
// diff, not a zero one.
func fleetChanged(row plan.FleetRow) string {
	if row.WT == nil {
		if row.Worktree == "" {
			return fleetNone
		}
		return fleetUnknown
	}
	added, deleted := fleetUnknown, fleetUnknown
	if row.WT.Added != nil {
		added = fmt.Sprint(*row.WT.Added)
	}
	if row.WT.Deleted != nil {
		deleted = fmt.Sprint(*row.WT.Deleted)
	}
	return "+" + added + "/-" + deleted
}

// A folded summary names an encounter, not a unit. It never carried a pane, a
// branch, a lane or a diff, so it must not draw the unknown glyph for them.
func fleetItemLane(it fleetItem) string {
	if it.summary {
		return ""
	}
	return fleetLane(it.row)
}

func fleetItemPane(it fleetItem) string {
	if it.summary {
		return ""
	}
	return fleetPane(it.row)
}

func fleetItemBranch(it fleetItem) string {
	if it.summary {
		return ""
	}
	return fleetBranch(it.row)
}

func fleetItemChanged(it fleetItem) string {
	if it.summary {
		return ""
	}
	return fleetChanged(it.row)
}

// A folded summary and a broken plan are one encounter each, so neither draws
// the repo of a unit it does not have.
func fleetItemRepo(model plan.FleetModel, it fleetItem) string {
	if it.summary || it.broken {
		return ""
	}
	return fleetRepoLabel(model, it.row)
}

// fleetAheadDirty is written once, at spawn, and never refreshed. A row with no
// worktree recorded neither, so it knows neither.
func fleetAheadDirty(row plan.FleetRow) string {
	if row.Worktree == "" {
		return "unknown, never recorded"
	}
	return fmt.Sprintf("%d / %d, recorded at spawn, never refreshed, no timestamp", row.Ahead, row.Dirty)
}

func fleetChecks(checks *plan.FleetChecks) string {
	if checks == nil {
		return "no result"
	}
	status := checks.Status
	if status == "" {
		status = "unknown"
	}
	if checks.Stale {
		status += " (stale, not the current head)"
	}
	return status
}

func fleetPR(pr *plan.FleetPR) string {
	if pr == nil {
		return fleetNone
	}
	out := fmt.Sprintf("#%d %s", pr.Number, orUnknown(pr.Review))
	switch {
	case pr.Mergeable == nil:
		out += " · mergeable unknown"
	case *pr.Mergeable:
		out += " · mergeable"
	default:
		out += " · not mergeable"
	}
	return out
}

// fleetSourceLine names every source and whether it answered. A source that
// failed feeds no column, so the header must say which one and why. The age is
// the snapshot's: it is the only clock the view holds.
func fleetSourceLine(model plan.FleetModel, at time.Time) string {
	if at.IsZero() {
		// No scan has landed: the empty model's sources say nothing about the
		// tools, so the row claims nothing rather than calling them dead.
		return "sources  not read yet"
	}
	parts := []string{
		fleetSourceState("wt", model.Sources.Worktrunk, fmt.Sprintf("cached up to %s", plan.FleetWTCacheTTL)),
		fleetSourceState("hunk", model.Sources.Hunk, ""),
	}
	if !at.IsZero() {
		parts = append(parts, "snapshot "+FleetAge(at))
	}
	parts = append(parts, "changed is the uncommitted diff")
	return "sources  " + strings.Join(parts, " · ")
}

func fleetSourceState(name string, src plan.FleetSource, note string) string {
	if src.Available {
		if note != "" {
			return name + " ok (" + note + ")"
		}
		return name + " ok"
	}
	why := src.Err
	if why == "" {
		why = "no answer"
	}
	return name + " unavailable: " + why
}

// fleetMissingState names encounters with no state.json. LoadState answers an
// empty state with no error and UnitStatus then answers "planned", so without
// this the view would claim a state that was never written.
func fleetMissingState(model plan.FleetModel) []string {
	var missing []string
	for _, enc := range model.Encounters {
		if enc.Path == "" || enc.Err != "" {
			continue
		}
		if _, err := os.Stat(plan.StatePath(enc.Path)); os.IsNotExist(err) {
			missing = append(missing, enc.Name)
		}
	}
	return missing
}

func fleetStateMissing(model plan.FleetModel, encounter string) bool {
	for _, enc := range model.Encounters {
		if enc.Name != encounter || enc.Path == "" || enc.Err != "" {
			continue
		}
		_, err := os.Stat(plan.StatePath(enc.Path))
		return os.IsNotExist(err)
	}
	return false
}

// FleetAge is how long ago t was, in the short form the fleet rows print.
func FleetAge(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return plan.Age(t.UTC().Format(time.RFC3339))
}

func fleetDid(row plan.FleetRow) string {
	if row.LastReport != nil {
		return "report " + FleetAge(*row.LastReport)
	}
	if row.Status != "" {
		return "status " + row.Status
	}
	return "-"
}

func fleetItemDid(it fleetItem) string {
	if it.broken {
		return plan.Truncate(collapseSpace(it.err), 60)
	}
	if it.summary {
		if it.live {
			return fmt.Sprintf("%d %s", it.count, fleetFoldedNoun(it))
		}
		return fmt.Sprintf("%d %s, nothing live", it.count, fleetFoldedNoun(it))
	}
	return fleetDid(it.row)
}

// fleetFoldedNoun names what a folded row counts. A failure is a recorded
// verdict, not a queue: the units it folded have already had their say.
func fleetFoldedNoun(it fleetItem) string {
	if fleetSectionOf(it.status) == fleetSectionFailed {
		return "failed"
	}
	return "settled"
}
