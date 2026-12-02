package keymap

import (
	"bytes"
	"fmt"
	"strings"
)

// duplicateBinding reports the action of the first binding that resolves to
// the same bytes as one of seqs. Match resolves equal-length collisions by
// declaration order, so the second of the pair never fires and the help box
// would advertise it all the same. Bindings that nest, esc before the arrow
// sequences, are not duplicates: the shorter one still fires when the longer
// one's continuation never arrives.
func duplicateBinding(bindings []binding, seqs [][]byte) (string, bool) {
	for _, seq := range seqs {
		for _, b := range bindings {
			if bytes.Equal(b.bytes, seq) {
				return b.action, true
			}
		}
	}
	return "", false
}

// checkActions holds every bound action name to the whitelist. The parser
// accepts any action name so tests and doc tooling can parse synthetic
// labels, but a load must not: a typo such as "cloes-pane" parses clean,
// then mergeDefaults sees its key taken and skips the real close-pane, so
// the real action runs on no key at all and no parse error ever names it.
// command:<name> and plugin:<name> references are already whitelisted against
// the command and plugin blocks at parse time.
func (c *Config) checkActions() error {
	if c == nil {
		return nil
	}
	for name, m := range c.modes {
		for action := range m.actions {
			if strings.HasPrefix(action, "command:") || strings.HasPrefix(action, "plugin:") {
				continue
			}
			if !builtinActions[action] {
				return fmt.Errorf("unknown action %q in keymap %q", action, name)
			}
		}
	}
	return nil
}

// bindingTaken reports whether any binding already starves one of the byte
// sequences of its press: the same bytes, or a longer binding the sequence
// would only ever wait inside. A longer default over a shorter existing
// binding is not taken: that is how a prefix table nests, esc before the
// arrows, and Match resolves the longer sequence first.
func bindingTaken(bindings []binding, seqs [][]byte) bool {
	for _, seq := range seqs {
		for _, b := range bindings {
			if bytes.Equal(b.bytes, seq) || bytes.HasPrefix(b.bytes, seq) {
				return true
			}
		}
	}
	return false
}

// mergeDefaults fills cfg with every default binding cfg does not name. An
// action the file binds keeps its key, including a remapped prefix. An action
// the file lists as "none" stays unbound. A mode the file omits is created.
// defaults is the parsed built-in keymap, which the caller reads once.
// action the file binds keeps its key, including a remapped prefix. An action
// the file lists as "none" stays unbound. A mode the file omits is created.
// mergeDefaults runs once, after a successful file parse.
func mergeDefaults(cfg, defaults *Config) {
	if cfg == nil || defaults == nil {
		return
	}
	if cfg.modes == nil {
		cfg.modes = make(map[string]*mode)
	}
	for modeName, defMode := range defaults.modes {
		m, ok := cfg.modes[modeName]
		if !ok {
			m = &mode{
				actions:  make(map[string]string),
				sections: make(map[string]string),
				unbound:  make(map[string]bool),
			}
			cfg.modes[modeName] = m
		}
		if m.actions == nil {
			m.actions = make(map[string]string)
		}
		if m.sections == nil {
			m.sections = make(map[string]string)
		}
		if m.unbound == nil {
			m.unbound = make(map[string]bool)
		}
		seen := make(map[string]bool, len(defMode.bindings))
		for _, b := range defMode.bindings {
			if seen[b.action] {
				continue
			}
			seen[b.action] = true
			if _, exists := m.actions[b.action]; exists {
				continue
			}
			if m.unbound[b.action] {
				continue
			}
			key := defMode.actions[b.action]
			seqs, err := KeySequences(key, cfg.prefixBytes)
			if err != nil {
				continue
			}
			// A key an existing binding already holds is dead weight on a
			// default: the first declared binding wins the equal-length
			// race, so the help box would advertise a key that never fires.
			// The action stays unbound instead of wearing a stolen key.
			if bindingTaken(m.bindings, seqs) {
				continue
			}
			// The same holds for a default on the prefix bytes in the main
			// keymap: the prefix arms before main mode sees the key. Only
			// send-prefix means the prefix bytes, so it keeps its key.
			if modeName == "main" && b.action != "send-prefix" {
				onPrefix := false
				for _, seq := range seqs {
					if bytes.Equal(seq, cfg.prefixBytes) {
						onPrefix = true
						break
					}
				}
				if onPrefix {
					continue
				}
			}
			m.actions[b.action] = key
			if section, ok := defMode.sections[b.action]; ok {
				m.sections[b.action] = section
			}
			for _, seq := range seqs {
				m.bindings = append(m.bindings, binding{bytes: seq, action: b.action})
			}
		}
	}
}
