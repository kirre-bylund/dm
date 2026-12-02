package planview

// The fleet view's bands, exported for a second reader. The pane and the page
// both list the fleet, and a page that invented its own order or its own fold
// would name a unit's band differently than the pane the operator just left.

// FleetBand is one band of the fleet view: the key a row's raw status folds
// into, and the heading the pane paints over it.
type FleetBand struct {
	Key   string
	Label string
}

// FleetBands is the band order of the fleet view, which is the order the pane
// draws: the live work first, then what wants a person, then the settled runs.
func FleetBands() []FleetBand {
	out := make([]FleetBand, 0, len(fleetSectionDefs))
	for _, d := range fleetSectionDefs {
		out = append(out, FleetBand{Key: d.status, Label: d.label})
	}
	return out
}

// BandOf is the band a raw unit status folds into. planned, waiting, unproven
// and rejected all land in ready: they want a person, and none of them runs.
func BandOf(status string) string {
	return fleetSectionDefs[fleetSectionOf(status)].status
}
