package pane

import (
	"fmt"

	"dm/internal/wire"
)

// replayLocked answers a replay request from an absolute stream offset.
//
// The offset is a byte index in the stream the ring holds, the same stream
// p.produced counts: 0 is the pane's first published byte, and the ring holds
// the range [produced - ring.Len(), produced). The request carries a pointer
// because nil asks for the whole ring and an explicit 0 is a real offset.
//
// An offset older than the oldest retained byte clamps to the oldest and says
// so. An offset past the newest byte is refused with one line naming the range
// the ring holds. An empty ring answers empty: it holds no byte to miss, so
// there is no range to refuse.
//
// The reply names the range it returned, so a viewer knows where it landed. A
// nil offset returns no range at all, so that reply stays byte for byte what it
// was. The caller holds p.mu, so the ring cannot trim under the copy.
func (p *paneProc) replayLocked(offset *int) (data []byte, rng *wire.ReplayRange, refuse string) {
	if offset == nil {
		return p.ring.Bytes(), nil, ""
	}
	n := p.ring.Len()
	oldest := int(p.produced) - n
	if n == 0 {
		return nil, &wire.ReplayRange{Offset: oldest, Bytes: 0}, ""
	}
	from := *offset
	if from > oldest+n {
		return nil, nil, fmt.Sprintf(
			"offset %d is past the ring, which holds bytes [%d, %d)", from, oldest, oldest+n)
	}
	clamped := from < oldest
	if clamped {
		from = oldest
	}
	data = p.ring.slice(from-oldest, n)
	return data, &wire.ReplayRange{Offset: from, Bytes: len(data), Clamped: clamped}, ""
}
