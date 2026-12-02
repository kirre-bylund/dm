package keymap

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"dm/internal/kdl"
)

// keymapBlock is one keymap node being read: the mode's name and the mode the
// entries fill.
type keymapBlock struct {
	name string
	m    *mode
}

// parseKeymapNode reads one keymap node: keymap "mode" { "action" "key" help
// "Section" }. Multiple keymap nodes for one mode merge into the same mode.
func parseKeymapNode(toks []kdl.Token, i int, cfg *Config) (int, error) {
	nameAt := i + 1
	if nameAt >= len(toks) || toks[nameAt].Kind != kdl.String {
		return i, fmt.Errorf("line %d: expected quoted mode name after keymap", toks[i].Line)
	}
	modeName := toks[nameAt].Value
	if modeName == "" {
		return i, fmt.Errorf("line %d: empty keymap mode", toks[nameAt].Line)
	}
	if !slices.Contains(keymapOrder, modeName) {
		return i, fmt.Errorf("line %d: unknown keymap mode %q; the known modes are %s", toks[nameAt].Line, modeName, strings.Join(keymapOrder, ", "))
	}
	i = nameAt + 1
	if i >= len(toks) || toks[i].Kind != kdl.LBrace {
		return i, fmt.Errorf("line %d: expected '{' after keymap %q", toks[nameAt].Line, modeName)
	}
	i++
	m, ok := cfg.modes[modeName]
	if !ok {
		m = &mode{
			actions:  make(map[string]string),
			sections: make(map[string]string),
			unbound:  make(map[string]bool),
		}
		cfg.modes[modeName] = m
	}
	if m.sections == nil {
		m.sections = make(map[string]string)
	}
	if m.unbound == nil {
		m.unbound = make(map[string]bool)
	}
	b := &keymapBlock{name: modeName, m: m}
	for {
		if i >= len(toks) {
			return i, fmt.Errorf("line %d: unexpected end of file, expected '}'", toks[len(toks)-1].Line)
		}
		if toks[i].Kind == kdl.RBrace {
			return i + 1, nil
		}
		next, err := parseKeymapEntry(toks, i, cfg, b)
		if err != nil {
			return i, err
		}
		i = next
	}
}

// parseKeymapEntry reads one binding of a keymap block: the quoted action, the
// quoted key and the optional help section on the same line. It returns the
// index past the entry.
func parseKeymapEntry(toks []kdl.Token, i int, cfg *Config, b *keymapBlock) (int, error) {
	if toks[i].Kind != kdl.String {
		return i, fmt.Errorf("line %d: expected quoted action, got %q", toks[i].Line, toks[i].Value)
	}
	action := toks[i].Value
	actionLine := toks[i].Line
	i++
	if i >= len(toks) || toks[i].Kind != kdl.String {
		return i, fmt.Errorf("line %d: expected quoted key after action %q", actionLine, action)
	}
	key := toks[i].Value
	keyLine := toks[i].Line
	i++
	section := ""
	if i < len(toks) && toks[i].Line == keyLine && toks[i].Kind != kdl.RBrace && toks[i].Kind != kdl.EOF {
		tag := toks[i]
		if tag.Kind != kdl.Ident || tag.Value != "help" {
			return i, fmt.Errorf("line %d: expected help, got %q", tag.Line, tag.Value)
		}
		i++
		if i >= len(toks) || toks[i].Kind != kdl.String {
			return i, fmt.Errorf("line %d: expected quoted section after help", tag.Line)
		}
		section = toks[i].Value
		if section == "" {
			return i, fmt.Errorf("line %d: empty help section", toks[i].Line)
		}
		i++
	}
	if key == "" {
		return i, fmt.Errorf("line %d: empty key for action %q", keyLine, action)
	}
	if action == "" {
		return i, nil
	}
	if _, exists := b.m.actions[action]; exists || b.m.unbound[action] {
		return i, fmt.Errorf("line %d: duplicate action %q in mode %q", actionLine, action, b.name)
	}
	if strings.HasPrefix(action, "command:") {
		name := action[len("command:"):]
		if _, ok := cfg.commands[name]; !ok {
			return i, fmt.Errorf("line %d: action %q names no command in this file", actionLine, action)
		}
	}
	if strings.HasPrefix(action, "plugin:") {
		name := action[len("plugin:"):]
		if _, ok := cfg.plugins[name]; !ok {
			return i, fmt.Errorf("line %d: action %q names no plugin in this file", actionLine, action)
		}
	}
	if key == "none" {
		b.m.unbound[action] = true
		return i, nil
	}
	seqs, err := KeySequences(key, cfg.prefixBytes)
	if err != nil {
		return i, fmt.Errorf("line %d: key %q: %w", keyLine, key, err)
	}
	if winner, dup := duplicateBinding(b.m.bindings, seqs); dup {
		return i, fmt.Errorf("line %d: key %q in mode %q is dead: the same bytes already fire action %q", keyLine, key, b.name, winner)
	}
	// A main-mode binding on the prefix bytes is dead unarmed: the prefix arms
	// before main mode sees the key, so the key opens the command table instead
	// of running the action. send-prefix is the one action that means the prefix
	// bytes.
	if b.name == "main" && action != "send-prefix" {
		for _, seq := range seqs {
			if bytes.Equal(seq, cfg.prefixBytes) {
				return i, fmt.Errorf("line %d: key %q in mode %q is the prefix key; the prefix arms before main mode sees it, so the binding is dead unarmed; bind the action in another mode or change the prefix", keyLine, key, b.name)
			}
		}
	}
	b.m.actions[action] = key
	if section != "" {
		b.m.sections[action] = section
	}
	for _, seq := range seqs {
		b.m.bindings = append(b.m.bindings, binding{bytes: seq, action: action})
	}
	return i, nil
}
