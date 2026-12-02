package layout

// Perpendicular is the gap between the two rectangles' centres along the axis
// they must overlap on. It breaks ties between panes in the same column or row.
func Perpendicular(from, r Rect, dir string) int {
	switch dir {
	case "left", "right":
		d := (r.Y + r.H/2) - (from.Y + from.H/2)
		if d < 0 {
			return -d
		}
		return d
	default:
		d := (r.X + r.W/2) - (from.X + from.W/2)
		if d < 0 {
			return -d
		}
		return d
	}
}

// TieLess breaks a neighbour tie between panes equidistant from the target.
// It picks the upper pane for a sideways move and the leftmost for a vertical
// one, so a target spanning a whole column or row resolves the same way every
// time instead of following map order.
func TieLess(a, b Rect, dir string) bool {
	if dir == "left" || dir == "right" {
		if a.Y != b.Y {
			return a.Y < b.Y
		}
		return a.X < b.X
	}
	if a.X != b.X {
		return a.X < b.X
	}
	return a.Y < b.Y
}
