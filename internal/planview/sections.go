package planview

import "dm/internal/plan"

// Section is one status band of a snapshot: the rows that carry it, in the order
// the snapshot lists them, and the colour the frame gives it.
//
// Two readers fill a page from it, the export and the live viewer, so no two
// renderers can disagree about which units belong to a band or what the band is
// called. The order is plan.Sections', which is the order the frame draws.
type Section struct {
	Label  string
	Status string
	Colour string
	Units  []plan.UnitRow
}

// SectionsOf groups a snapshot into the bands plan.Sections names and drops the
// empty ones. The snapshot derives every display status from that list, so a
// status with no band is a bug rather than a row to hide.
func SectionsOf(snap plan.Snapshot) []Section {
	byStatus := map[string][]plan.UnitRow{}
	for _, r := range snap.Units {
		byStatus[r.Status] = append(byStatus[r.Status], r)
	}
	var out []Section
	for _, s := range plan.Sections {
		rows := byStatus[s.Status]
		if len(rows) == 0 {
			continue
		}
		out = append(out, Section{
			Label:  s.Label,
			Status: s.Status,
			Colour: StatusColour(s.Status),
			Units:  rows,
		})
	}
	return out
}
