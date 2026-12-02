package planview

import (
	"dm/internal/plan"
	"os"
	"strings"
)

func (m *viewModel) openArtifact() {
	u, ok := m.cardRow()
	if !ok {
		return
	}
	files := m.artifacts(u)
	if len(files) == 0 || m.artIdx >= len(files) {
		return
	}
	a := files[m.artIdx]
	if a.Err != "" {
		return
	}
	data, err := os.ReadFile(a.Path)
	if err != nil {
		m.reader, m.readerLines = a.Path, []string{"error: " + err.Error()}
	} else {
		m.reader = a.Path
		m.readerLines = strings.Split(strings.ReplaceAll(string(data), "\t", "    "), "\n")
		if len(m.readerLines) > 5000 {
			m.readerLines = m.readerLines[:5000]
		}
	}
	m.readerTop = 0
	m.searching, m.query, m.matches, m.matchIdx = false, "", nil, 0
	m.overlay = "reader"
	m.renderReader()
}

func (m *viewModel) handleOverlayKey(key string) bool {
	switch m.overlay {
	case "detail":
		switch key {
		case "d":
			m.closeCard()
		case "esc":
			m.closeCard()
		case "j", "down", "tab", "l", "right":
			if n := len(m.artifacts(m.mustSelected())); n > 0 {
				m.artIdx = (m.artIdx + 1) % n
			}
		case "k", "up", "shift+tab", "h", "left":
			if n := len(m.artifacts(m.mustSelected())); n > 0 {
				m.artIdx = (m.artIdx + n - 1) % n
			}
		case "enter":
			m.openArtifact()
		default:
			return false
		}
		return true
	case "loop":
		rows := m.selectedLoopRounds()
		switch key {
		case "esc", "d":
			m.overlay, m.cardID = "", ""
		case "j", "down":
			if len(rows) > 0 {
				m.roundIdx = (m.roundIdx + 1) % len(rows)
			}
		case "k", "up":
			if len(rows) > 0 {
				m.roundIdx = (m.roundIdx + len(rows) - 1) % len(rows)
			}
		case "g", "home":
			m.roundIdx = 0
		case "G", "end":
			if len(rows) > 0 {
				m.roundIdx = len(rows) - 1
			}
		case "enter":
			m.openRoundCard()
		default:
			return false
		}
		return true
	case "reader":
		if m.searching {
			m.searchKey(key)
			return true
		}
		switch key {
		case "/":
			m.searching = true
			m.searchTop = m.readerTop
		case "n":
			m.jumpMatch(m.matchIdx + 1)
		case "N":
			m.jumpMatch(m.matchIdx - 1)
		case "j", "down":
			if m.readerTop+1 < len(m.readerDisplay()) {
				m.readerTop++
			}
		case "k", "up":
			if m.readerTop > 0 {
				m.readerTop--
			}
		case "g", "home":
			m.readerTop = 0
		case "G", "end":
			m.readerTop = max(0, len(m.readerDisplay())-1)
		case "esc", "d", "enter":
			m.query, m.matches, m.matchIdx = "", nil, 0
			m.overlay = "detail"
		default:
			return false
		}
		return true
	}
	return false
}

func (m viewModel) mustSelected() plan.UnitRow {
	u, _ := m.cardRow()
	return u
}

// closeCard closes a card. A card opened from the loop timeline goes back to
// the timeline; every other card returns to the list.
func (m *viewModel) closeCard() {
	if m.cardID != "" {
		m.cardID = ""
		m.overlay = "loop"
		return
	}
	m.overlay = ""
}
