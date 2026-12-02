package rail

import "dm/internal/wire"

// ShelfPanes returns the snapshot's shelved panes in shelf order: the pane
// entries carrying the shelf flag, in the order the server listed them. They
// carry no rect, so nothing here reads geometry.
func ShelfPanes(snap *wire.Snapshot) []wire.PaneInfo {
	if snap == nil {
		return nil
	}
	var out []wire.PaneInfo
	for _, p := range snap.Panes {
		if p.Shelf {
			out = append(out, p)
		}
	}
	return out
}

// railShelfRows is the shelf section: its header, and one row per shelved pane
// while the section is open. A folded section hides its rows the way a folded
// window hides its panes. The section follows the last workspace, so a pane set
// aside keeps a row to click and to read its state from.
func railShelfRows(g *railGroup, snap *wire.Snapshot) []RailItem {
	shelf := ShelfPanes(snap)
	if len(shelf) == 0 {
		return nil
	}
	out := []RailItem{{
		Kind: ShelfHeader, Text: "shelf", Count: len(shelf),
		Folded: snap.ShelfFolded,
	}}
	if snap.ShelfFolded {
		return out
	}
	for i, p := range shelf {
		row := ShelfRow(p)
		row.Focus = i == snap.ShelfActive
		row.Ask = g.asked[p.ID]
		out = append(out, row)
	}
	return out
}
