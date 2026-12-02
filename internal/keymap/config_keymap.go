// Package keymap holds the keymap config model, the KDL loader and the help
// table.
package keymap

import (
	"bytes"
)

// Match looks for a binding in mode that matches buf. It returns the action,
// the bytes consumed and the match state. A longer binding wins over a shorter
// one. When buf is a prefix of a longer binding, the state is Partial and the
// caller waits for more bytes. Partial returns no action and zero consumed.
func (c *Config) Match(modeName string, buf []byte) (string, int, MatchState) {
	if c == nil {
		return "", 0, NoMatch
	}
	m, ok := c.modes[modeName]
	if !ok {
		return "", 0, NoMatch
	}
	var best *binding
	partial := false
	for i := range m.bindings {
		b := &m.bindings[i]
		if len(b.bytes) > len(buf) && bytes.HasPrefix(b.bytes, buf) {
			partial = true
			continue
		}
		if bytes.HasPrefix(buf, b.bytes) {
			if best == nil || len(b.bytes) > len(best.bytes) {
				best = b
			}
		}
	}
	if partial {
		return "", 0, Partial
	}
	if best != nil {
		return best.action, len(best.bytes), Match
	}
	return "", 0, NoMatch
}

// Key returns the configured key name for action in mode. It returns "" when
// the action is unbound. A key name of "prefix" resolves to the prefix display
// name.
func (c *Config) Key(modeName, action string) string {
	if c == nil {
		return ""
	}
	m, ok := c.modes[modeName]
	if !ok {
		return ""
	}
	key, ok := m.actions[action]
	if !ok {
		return ""
	}
	if key == "prefix" {
		return c.prefixName
	}
	return key
}

// HelpSection returns the help section tag for action in mode. It returns ""
// when the action is unbound or carries no tag.
func (c *Config) HelpSection(modeName, action string) string {
	if c == nil {
		return ""
	}
	m, ok := c.modes[modeName]
	if !ok {
		return ""
	}
	return m.sections[action]
}

// HasMode reports whether the config carries a keymap mode. A config that
// predates a mode does not, so a caller can fall back to the built-in one.
func (c *Config) HasMode(name string) bool {
	if c == nil {
		return false
	}
	_, ok := c.modes[name]
	return ok
}

// KeymapMode is one keymap as the keymap view lists it: the mode's name and its
// bindings.
type KeymapMode struct {
	Name    string
	Actions []KeymapAction
}

// KeymapAction is one binding in a mode: the action it names and the key it
// runs on, as the config displays the key.
type KeymapAction struct {
	Action string
	Key    string
}

// keymapOrder is the order the keymap view lists modes in. A mode outside the
// list is not shown.
var keymapOrder = []string{
	"main", "menu", "picker", "switcher", "layout", "scroll", "rename", "box",
	"help",
}

// Keymaps returns every mode the config carries, in the fixed order the keymap
// view needs. A mode missing from the config is left out. Actions follow the
// order the mode declares them in and each action appears once: a key with two
// terminal encodings is one action.
func (c *Config) Keymaps() []KeymapMode {
	if c == nil {
		return nil
	}
	var out []KeymapMode
	for _, name := range keymapOrder {
		m, ok := c.modes[name]
		if !ok {
			continue
		}
		km := KeymapMode{Name: name}
		seen := make(map[string]bool, len(m.bindings))
		for _, b := range m.bindings {
			if seen[b.action] {
				continue
			}
			seen[b.action] = true
			km.Actions = append(km.Actions, KeymapAction{
				Action: b.action,
				Key:    c.Key(name, b.action),
			})
		}
		out = append(out, km)
	}
	return out
}
