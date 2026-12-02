// Package keymap holds the keymap config model, the KDL loader and the help
// table.
package keymap

import (
	"strings"
)

// helpRow is one row of the help overlay. actions lists the actions the row
// groups; label is the action text.
type helpRow struct {
	actions []string
	label   string
}

// helpRows is the help overlay's table, in the current keymap var's order.
var helpRows = []helpRow{
	{[]string{"split-right"}, "split right"},
	{[]string{"split-down"}, "split down"},
	{[]string{"split-left", "split-up"}, "split left / up"},
	{[]string{"scrollback"}, "scrollback"},
	{[]string{"copy-output", "copy-screen"}, "copy output / screen"},
	{[]string{"copy-pane-id"}, "copy pane id"},
	{[]string{"focus-left", "focus-down", "focus-up", "focus-right"}, "focus pane"},
	{[]string{"next-pane", "prev-pane"}, "next/prev pane"},
	{[]string{"close-pane"}, "close pane"},
	{[]string{"close-window"}, "close window"},
	{[]string{"zoom-pane"}, "zoom pane"},
	{[]string{"new-window"}, "new window"},
	{[]string{"next-window", "prev-window"}, "next/prev win"},
	{[]string{"window-1", "window-2", "window-3", "window-4", "window-5", "window-6", "window-7", "window-8", "window-9", "window-10"}, "select window"},
	{[]string{"swap-next", "swap-prev"}, "swap with next / prev pane"},
	{[]string{"next-layout"}, "cycle layout"},
	{[]string{"new-workspace"}, "new workspace"},
	{[]string{"next-workspace"}, "next workspace"},
	{[]string{"synchronize-panes"}, "synchronize panes"},
	{[]string{"toggle-secrets"}, "toggle secret redaction"},
	{[]string{"picker"}, "switch session"},
	{[]string{"command-palette"}, "command palette"},
	{[]string{"rename-workspace"}, "rename workspace"},
	{[]string{"set-project"}, "set project"},
	// One float, two filters: the message box and its notify branch share a
	// row, which keeps the table inside the 40-row screen the help overlay
	// promises while the web URL key takes a row of its own.
	{[]string{"message-box", "notification-centre"}, "message box / notify"},
	{[]string{"web-url"}, "web URL and QR"},
	{[]string{"toggle-rail"}, "cycle rail: full, thin, hidden"},
	{[]string{"detach", "detach-alt"}, "detach"},
	{[]string{"toggle-ask"}, "show / hide question"},
	// The settings surface shares the reload row: one more row would push the
	// last section off a 100x40 screen.
	{[]string{"reload", "settings"}, "reload config / settings"},
}

// helpNotes is the extra copy the help overlay paints as its own rows under
// the columns, keyed by the label of the row it belongs to. A caveat lives
// here and not in the label, so it never widens the action column and never
// pushes the box from two columns to one at 120 columns.
var helpNotes = map[string]string{
	"toggle secret redaction": "toggle secret redaction: edit in place, not a control",
}

// HelpActions returns the action names the help row with the given label
// groups. It returns nil when no row carries the label.
func HelpActions(label string) []string {
	for _, r := range helpRows {
		if r.label == label {
			return r.actions
		}
	}
	return nil
}

// HelpEntry is one row of the help overlay: the key label, the action text and
// the section the row belongs to. Section is empty when no bound action in the
// row carries a help tag.
type HelpEntry struct {
	Key     string
	Action  string
	Section string
}

// HelpEntries returns the help overlay's rows: key label, action text and
// section, in the current keymap table's order. A row is omitted when none of
// its actions is bound. Section comes from the first bound action in the row
// that carries a help tag.
func (c *Config) HelpEntries() []HelpEntry {
	var entries []HelpEntry
	for _, row := range helpRows {
		keys := make([]string, 0, len(row.actions))
		section := ""
		for _, action := range row.actions {
			if key := c.Key("main", action); key != "" {
				keys = append(keys, key)
				if section == "" {
					section = c.HelpSection("main", action)
				}
			}
		}
		if len(keys) == 0 {
			continue
		}
		label := strings.Join(keys, " ")
		if len(row.actions) == 2 {
			label = strings.Join(keys, " / ")
		}
		if len(row.actions) == 10 && row.actions[0] == "window-1" {
			defaults := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "0"}
			same := len(keys) == len(defaults)
			if same {
				for i := range keys {
					if keys[i] != defaults[i] {
						same = false
						break
					}
				}
			}
			if same {
				label = "0-9"
			}
		}
		entries = append(entries, HelpEntry{Key: label, Action: row.label, Section: section})
	}
	return entries
}

// HelpRows returns the help overlay's display rows: key label and action text,
// in the current keymap table's order. It is HelpEntries without the section.
func (c *Config) HelpRows() [][2]string {
	entries := c.HelpEntries()
	if len(entries) == 0 {
		return nil
	}
	rows := make([][2]string, len(entries))
	for i, e := range entries {
		rows[i] = [2]string{e.Key, e.Action}
	}
	return rows
}

// HelpNotes returns the help overlay's footer notes, in table order. A note
// belongs to a row that is bound in main, so a rebind keeps it and an unbound
// row drops it. The overlay paints each note as its own row inside the box.
func (c *Config) HelpNotes() []string {
	var notes []string
	for _, row := range helpRows {
		note, ok := helpNotes[row.label]
		if !ok || !c.helpRowBound(row) {
			continue
		}
		notes = append(notes, note)
	}
	return notes
}

// helpRowBound reports whether any of the row's actions has a key in main.
func (c *Config) helpRowBound(row helpRow) bool {
	for _, action := range row.actions {
		if c.Key("main", action) != "" {
			return true
		}
	}
	return false
}
