// Package keymap holds the keymap config model, the KDL loader and the help
// table.
package keymap

import (
	"fmt"
	"strings"
)

// KeySequences turns a key name into one or more byte sequences. A name maps to
// more than one sequence when the key has two terminal encodings: enter is CR
// and LF, backspace is DEL and BS. "prefix" resolves to prefixBytes. A nil
// prefixBytes rejects "prefix", so the prefix key cannot refer to itself.
func KeySequences(name string, prefixBytes []byte) ([][]byte, error) {
	if name == "" {
		return nil, fmt.Errorf("empty key")
	}
	switch name {
	case "esc":
		return [][]byte{{0x1b}}, nil
	case "enter":
		return [][]byte{{0x0d}, {0x0a}}, nil
	case "tab":
		return [][]byte{{0x09}}, nil
	case "space":
		return [][]byte{{0x20}}, nil
	case "backspace":
		return [][]byte{{0x7f}, {0x08}}, nil
	case "up":
		return [][]byte{{0x1b, '[', 'A'}}, nil
	case "down":
		return [][]byte{{0x1b, '[', 'B'}}, nil
	case "right":
		return [][]byte{{0x1b, '[', 'C'}}, nil
	case "left":
		return [][]byte{{0x1b, '[', 'D'}}, nil
	case "pgup":
		return [][]byte{{0x1b, '[', '5', '~'}}, nil
	case "pgdn":
		return [][]byte{{0x1b, '[', '6', '~'}}, nil
	case "shift-tab":
		return [][]byte{{0x1b, '[', 'Z'}}, nil
	case "prefix":
		if prefixBytes == nil {
			return nil, fmt.Errorf("prefix key is not defined")
		}
		return [][]byte{prefixBytes}, nil
	}
	if strings.HasPrefix(name, "ctrl+") {
		rest := name[len("ctrl+"):]
		if len(rest) != 1 {
			return nil, fmt.Errorf("ctrl+<letter> must be one letter")
		}
		c := rest[0]
		var b byte
		switch {
		case c >= 'a' && c <= 'z':
			b = c - 'a' + 1
		case c >= 'A' && c <= 'Z':
			b = c - 'A' + 1
		default:
			return nil, fmt.Errorf("ctrl+<letter> must be a letter")
		}
		return [][]byte{{b}}, nil
	}
	if len(name) == 1 {
		b := name[0]
		if b >= 0x20 && b < 0x7f {
			return [][]byte{{b}}, nil
		}
		return nil, fmt.Errorf("non-printable character %q", name)
	}
	return nil, fmt.Errorf("unknown key name %q", name)
}
