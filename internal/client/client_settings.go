package client

// The settings surface: a form the client builds for itself and answers itself.
// Nothing enters the daemon's form store and no form answer leaves the client.
// The form float paints it with the closed field vocabulary, so the screen is
// the same one a `dm form` puts up; only the submit differs, because the answer
// is a patch of config.kdl rather than a reply to whoever asked.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"dm/internal/configwrite"
	"dm/internal/form"
	"dm/internal/keymap"
	"dm/internal/layout"
	"dm/internal/panel"
	"dm/internal/theme"
	"dm/internal/wire"
	"dm/internal/wlabel"
)

// settingsID is the form id the client gives itself. It never crosses the wire,
// so it is not a session id.
const settingsID = "settings"

// settingsBuiltinTheme is the theme option that deletes the theme node, because
// the built-in theme is what a config without the node runs.
const settingsBuiltinTheme = "built-in"

// The field order the surface declares, so a submit reads one index per
// setting. The fields sit in their sections: Display first, Behaviour second,
// Ask third.
const (
	settingsTheme = iota
	settingsGlyphs
	settingsShadow
	settingsPadding
	settingsTabMin
	settingsTabMax
	settingsLayout
	settingsPeek
	settingsPreview
	settingsWindowLabel
	settingsFold
	settingsHistory
	settingsPaletteRows
	settingsShelfLayout
	settingsShelfSize
	settingsAskRows
	settingsAskCols
	settingsAskSplit
)

// The three tabs the surface draws. A tab is a section of the same form, so the
// answer is still one flat object keyed by field name.
const (
	settingsDisplaySection   = "Display"
	settingsBehaviourSection = "Behaviour"
	settingsAskSection       = "Ask"
)

// The bounds the fields carry, restated from the parser because its constants
// are unexported. A bound the config does not have stays off the field: a capped
// field would open on the cap, not the value in force.
const (
	settingsPadFloor      = 0
	settingsPadCeiling    = 4
	settingsTabWidthFloor = 3
	settingsHistoryFloor  = 100
	settingsHistoryCeil   = 32768
	settingsPaletteFloor  = 1
	settingsPreviewFloor  = 0
	settingsPreviewCeil   = 100
	settingsShelfFloor    = 20
	settingsShelfCeil     = 100
	settingsAskRowsFloor  = 8
	settingsAskRowsCeil   = 64
	settingsAskColsFloor  = 40
	settingsAskColsCeil   = 240
	settingsAskSplitFloor = 20
	settingsAskSplitCeil  = 80
)

// openSettings puts the settings float on the focused pane. The client owns the
// document: it reads the running config for the opening values and answers the
// form itself, so no request is sent and no state is written to the daemon.
func (t *tui) openSettings() {
	if t.snap == nil {
		t.notify("no pane")
		return
	}
	if t.form != nil {
		t.notify("a form is open")
		return
	}
	cfg := t.km()
	reason := t.settingsSaveReason()
	v := &formView{
		id: settingsID, pane: t.snap.Focus, local: true,
		readOnly: t.readOnly, noSubmit: reason != "",
		form: wire.Form{
			ID: settingsID, Pane: t.snap.Focus, Title: "Settings", AskedBy: "dm",
			Fields: t.settingsFields(cfg),
		},
	}
	v.onSubmit = t.settingsSubmit
	v.reset(t.theme())
	// The reason paints on the float's status row, so the first screen says why
	// the save key is off instead of a tab the reader has not opened.
	v.note = reason
	// The values the form opened on, not the live ones: a submit compares
	// against these, so it writes only what the reader moved.
	v.opened = v.values()
	// The answer map drops a blank text row, so the raw row records the
	// template in force: a whitespace-only node stays a value, not a blank.
	v.opened["window-label"] = settingsTextRow(v, settingsWindowLabel)
	v.float = &panel.FloatingPane{ID: formFloatID, Active: true}
	v.float.Paint = func(b *bytes.Buffer, r layout.Rect) { v.paint(b, r, t.theme()) }
	t.form = v
	t.AddFloatingPane(v.float)
	t.mode = "form"
	t.armed = false
	t.inbuf = nil
	t.pending = false
	v.fit(t.snap, t.theme())
	t.dirty = true
}

// settingsSaveReason says why this client cannot write config.kdl, or empty
// when it can. A client that may only read, one that did not load the file and
// one with no path at all still open the surface: they show the truth and offer
// no submit.
func (t *tui) settingsSaveReason() string {
	switch {
	case t.keymapSeam:
		return "keymap given: no config to write"
	case t.readOnly:
		return "read-only: config cannot be written"
	}
	if _, err := keymap.DefaultPath(); err != nil {
		return "no config path: no file to write"
	}
	return ""
}

// settingsFields is the form document: the eighteen nodes the surface writes,
// in order across three sections, each opening on the value the running config
// holds. The save reason is not a field: it rides the float's status row, so it
// paints on whichever tab opens first.
func (t *tui) settingsFields(cfg *keymap.Config) []wire.FormField {
	padLo, padHi := settingsPadFloor, settingsPadCeiling
	tabLo := settingsTabWidthFloor
	previewLo, previewHi := settingsPreviewFloor, settingsPreviewCeil
	// palette-rows has no upper bound in the config, so the field carries none:
	// a capped field would open on the cap, not the value in force, and one
	// arrow would write a value the reader never asked for.
	rowsLo := settingsPaletteFloor
	historyLo, historyHi := settingsHistoryFloor, settingsHistoryCeil
	shelfLo, shelfHi := settingsShelfFloor, settingsShelfCeil
	askRowsLo, askRowsHi := settingsAskRowsFloor, settingsAskRowsCeil
	askColsLo, askColsHi := settingsAskColsFloor, settingsAskColsCeil
	askSplitLo, askSplitHi := settingsAskSplitFloor, settingsAskSplitCeil
	fields := []wire.FormField{
		{
			Name: "theme", Kind: form.KindChoice, Label: "theme", Section: settingsDisplaySection,
			Options: settingsOptions(settingsThemeOptions(cfg)),
			Value:   settingsThemeLabel(cfg),
		},
		{
			Name: "glyphs", Kind: form.KindChoice, Label: "glyphs", Section: settingsDisplaySection,
			Options: []wire.FormOption{"auto", "ascii", "unicode", "nerd"},
			Value:   settingsGlyphLabel(cfg.GlyphSet()),
		},
		{
			Name: "float-shadow", Kind: form.KindToggle, Label: "float-shadow", Section: settingsDisplaySection,
			Value: cfg.FloatShadow(),
		},
		{
			// The server owns the layout padding, so the opening value is the
			// one it laid the panes out with, not the client's file copy.
			Name: "padding", Kind: form.KindNumber, Label: "padding", Section: settingsDisplaySection,
			Value: t.pad(), Min: &padLo, Max: &padHi,
		},
		{
			Name: "tab-min-width", Kind: form.KindNumber, Label: "tab-min-width",
			Section: settingsDisplaySection, Value: cfg.TabMinWidth(), Min: &tabLo,
		},
		{
			Name: "tab-max-width", Kind: form.KindNumber, Label: "tab-max-width",
			Section: settingsDisplaySection, Value: cfg.TabMaxWidth(), Min: &tabLo,
		},
		{
			Name: "dashboard-layout", Kind: form.KindChoice, Label: "dashboard-layout",
			Section: settingsDisplaySection,
			Options: []wire.FormOption{"float", "full"},
			Value:   settingsLayoutLabel(cfg),
		},
		{
			Name: "dashboard-peek", Kind: form.KindChoice, Label: "dashboard-peek",
			Section: settingsDisplaySection,
			Options: []wire.FormOption{"down", "right"},
			Value:   settingsPeekLabel(cfg),
		},
		{
			Name: "dashboard-preview", Kind: form.KindNumber, Label: "dashboard-preview",
			Section: settingsDisplaySection,
			Value:   cfg.DashboardPreview(), Min: &previewLo, Max: &previewHi,
		},
		{
			// The field carries the template in force. An empty field means the
			// absent node, which is the built-in template, so clearing it
			// deletes the node instead of writing an empty one.
			Name: "window-label", Kind: form.KindText, Label: "window-label",
			Section: settingsDisplaySection, Value: cfg.WindowLabel(),
		},
		{
			Name: "default-fold", Kind: form.KindChoice, Label: "default-fold",
			Section: settingsBehaviourSection,
			Options: []wire.FormOption{"unfold", "fold"},
			Value:   settingsFoldLabel(t.foldDefault(cfg)),
		},
		{
			Name: "history-lines", Kind: form.KindNumber, Label: "history-lines",
			Section: settingsBehaviourSection,
			Value:   cfg.HistoryLines(), Min: &historyLo, Max: &historyHi,
		},
		{
			Name: "palette-rows", Kind: form.KindNumber, Label: "palette-rows",
			Section: settingsBehaviourSection,
			Value:   cfg.PaletteRows(), Min: &rowsLo,
		},
		{
			Name: "shelf-layout", Kind: form.KindChoice, Label: "shelf-layout",
			Section: settingsBehaviourSection,
			Options: []wire.FormOption{"centered", "pane"},
			Value:   settingsShelfLabel(cfg),
		},
		{
			Name: "shelf-size", Kind: form.KindNumber, Label: "shelf-size",
			Section: settingsBehaviourSection,
			Value:   cfg.ShelfSize(), Min: &shelfLo, Max: &shelfHi,
		},
		{
			Name: "ask-rows", Kind: form.KindNumber, Label: "ask-rows",
			Section: settingsAskSection,
			Value:   cfg.AskRows(), Min: &askRowsLo, Max: &askRowsHi,
		},
		{
			Name: "ask-cols", Kind: form.KindNumber, Label: "ask-cols",
			Section: settingsAskSection,
			Value:   cfg.AskCols(), Min: &askColsLo, Max: &askColsHi,
		},
		{
			Name: "ask-split", Kind: form.KindNumber, Label: "ask-split",
			Section: settingsAskSection,
			Value:   cfg.AskSplit(), Min: &askSplitLo, Max: &askSplitHi,
		},
	}
	return fields
}

// settingsOptions lifts a label list into the wire shape.
func settingsOptions(labels []string) []wire.FormOption {
	out := make([]wire.FormOption, len(labels))
	for i, l := range labels {
		out[i] = wire.FormOption(l)
	}
	return out
}

// settingsThemeOptions is built-in, then every theme file beside the config
// whose name a theme accepts, sorted. A running theme the folder no longer holds
// keeps its place in the list, so the field still shows what the config says.
func settingsThemeOptions(cfg *keymap.Config) []string {
	dir := ""
	if path, err := keymap.DefaultPath(); err == nil {
		dir = filepath.Join(filepath.Dir(path), "themes")
	}
	var names []string
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".kdl") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".kdl")
			if theme.CheckThemeName(name) != nil {
				continue
			}
			names = append(names, name)
		}
	}
	if cur := cfg.ThemeName(); cur != "" && !containsString(names, cur) {
		names = append(names, cur)
	}
	sort.Strings(names)
	return append([]string{settingsBuiltinTheme}, names...)
}

// containsString reports whether ss holds s.
func containsString(ss []string, s string) bool {
	for _, e := range ss {
		if e == s {
			return true
		}
	}
	return false
}

// settingsThemeLabel is the label that names the theme the config runs.
func settingsThemeLabel(cfg *keymap.Config) string {
	if name := cfg.ThemeName(); name != "" {
		return name
	}
	return settingsBuiltinTheme
}

// settingsLayoutLabel is the dashboard's shape.
func settingsLayoutLabel(cfg *keymap.Config) string {
	if cfg.DashboardFullScreen() {
		return "full"
	}
	return "float"
}

// settingsPeekLabel is the side of the dashboard preview band.
func settingsPeekLabel(cfg *keymap.Config) string {
	if cfg.DashboardPeekDown() {
		return "down"
	}
	return "right"
}

// settingsShelfLabel is where the shelved pane tray lands.
func settingsShelfLabel(cfg *keymap.Config) string {
	if cfg.ShelfCentered() {
		return "centered"
	}
	return "pane"
}

// settingsGlyphLabel is the glyph vocabulary the config names.
func settingsGlyphLabel(set theme.GlyphSet) string {
	switch set {
	case theme.GlyphASCII:
		return "ascii"
	case theme.GlyphUnicode:
		return "unicode"
	case theme.GlyphNerd:
		return "nerd"
	}
	return "auto"
}

// foldDefault is the fold a new window gets: the server's published value, or
// the client's config when the server did not publish one. The server owns the
// value it applies, so its word wins.
func (t *tui) foldDefault(cfg *keymap.Config) bool {
	if t.snap != nil && t.snap.FoldKnown {
		return t.snap.Fold
	}
	return cfg.DefaultFold()
}

// settingsFoldLabel names one fold default.
func settingsFoldLabel(unfold bool) string {
	if unfold {
		return "unfold"
	}
	return "fold"
}

// settingsChoice reads the picked label of a choice field, falling back to the
// running value when the field somehow picked nothing.
func settingsChoice(v *formView, i int, cur string) string {
	if j := v.pick[i]; j >= 0 && j < len(v.form.Fields[i].Options) {
		return string(v.form.Fields[i].Options[j])
	}
	return cur
}

// settingsChanges is the patch the reader asked for: only the nodes the reader
// moved. The comparison is against the values the form opened on, so a keypress
// that changed nothing writes nothing, even when another client saved something
// else while the form was up.
func settingsChanges(v *formView) []configwrite.Change {
	draft := v.values()
	var out []configwrite.Change
	if got, was := settingsValueString(draft, "theme"), settingsValueString(v.opened, "theme"); got != was {
		// A theme of built-in deletes the node, because that is the config
		// without one.
		if got == settingsBuiltinTheme {
			out = append(out, configwrite.Change{Node: "theme"})
		} else {
			out = append(out, configwrite.Change{Node: "theme", Value: strconv.Quote(got)})
		}
	}
	out = settingsLabelChange(out, draft, v.opened, "glyphs")
	out = settingsToggleChange(out, draft, v.opened, "float-shadow")
	out = settingsNumberChange(out, draft, v.opened, "padding")
	out = settingsNumberChange(out, draft, v.opened, "tab-min-width")
	out = settingsNumberChange(out, draft, v.opened, "tab-max-width")
	out = settingsLabelChange(out, draft, v.opened, "dashboard-layout")
	out = settingsLabelChange(out, draft, v.opened, "dashboard-peek")
	out = settingsNumberChange(out, draft, v.opened, "dashboard-preview")
	out = settingsTemplateChange(out, v)
	out = settingsLabelChange(out, draft, v.opened, "default-fold")
	out = settingsNumberChange(out, draft, v.opened, "history-lines")
	out = settingsNumberChange(out, draft, v.opened, "palette-rows")
	out = settingsLabelChange(out, draft, v.opened, "shelf-layout")
	out = settingsNumberChange(out, draft, v.opened, "shelf-size")
	out = settingsNumberChange(out, draft, v.opened, "ask-rows")
	out = settingsNumberChange(out, draft, v.opened, "ask-cols")
	out = settingsNumberChange(out, draft, v.opened, "ask-split")
	return out
}

// settingsLabelChange adds the change that sets one choice node to its picked
// label, when the reader moved it.
func settingsLabelChange(out []configwrite.Change, draft, opened form.Values, node string) []configwrite.Change {
	if got, was := settingsValueString(draft, node), settingsValueString(opened, node); got != was {
		return append(out, configwrite.Change{Node: node, Value: strconv.Quote(got)})
	}
	return out
}

// settingsNumberChange adds the change that sets one number node, when the
// reader moved it.
func settingsNumberChange(out []configwrite.Change, draft, opened form.Values, node string) []configwrite.Change {
	if got, was := settingsValueInt(draft, node), settingsValueInt(opened, node); got != was {
		return append(out, configwrite.Change{Node: node, Value: strconv.Itoa(got)})
	}
	return out
}

// settingsToggleChange adds the change that sets one toggle node, when the
// reader moved it.
func settingsToggleChange(out []configwrite.Change, draft, opened form.Values, node string) []configwrite.Change {
	if got, was := settingsValueBool(draft, node), settingsValueBool(opened, node); got != was {
		value := "off"
		if got {
			value = "on"
		}
		return append(out, configwrite.Change{Node: node, Value: strconv.Quote(value)})
	}
	return out
}

// settingsTemplateChange adds the change that sets window-label, when the raw
// text row moved. The row carries the text because the answer map drops a blank
// text field, so a space is a value the map cannot hold. A reader who blanks the
// row writes an empty string, which the config runs as the built-in template.
func settingsTemplateChange(out []configwrite.Change, v *formView) []configwrite.Change {
	got := settingsTextRow(v, settingsWindowLabel)
	was, _ := v.opened["window-label"].(string)
	if got == was {
		return out
	}
	return append(out, configwrite.Change{Node: "window-label", Value: strconv.Quote(got)})
}

// settingsTextRow is the raw text one text field holds, before the answer map
// drops a blank value.
func settingsTextRow(v *formView, i int) string {
	return v.texts[i].String()
}

// settingsValueString reads a string from one answer map.
func settingsValueString(vals form.Values, name string) string {
	s, _ := vals[name].(string)
	return s
}

// settingsValueBool reads a boolean from one answer map.
func settingsValueBool(vals form.Values, name string) bool {
	b, _ := vals[name].(bool)
	return b
}

// settingsValueInt reads an integer from one answer map.
func settingsValueInt(vals form.Values, name string) int {
	n, _ := vals[name].(int)
	return n
}

// settingsSubmit writes the changed nodes to config.kdl, reloads, and closes the
// float. A refusal or a write error keeps the float open with the message on it.
func (t *tui) settingsSubmit() {
	v := t.form
	if v == nil || !v.local {
		return
	}
	path, err := keymap.DefaultPath()
	if err != nil {
		t.settingsNote(err)
		return
	}
	src, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.settingsNote(err)
		return
	}
	text := string(src)
	if os.IsNotExist(err) {
		text = keymap.DefaultKDL()
	}
	changes := settingsChanges(v)
	if len(changes) == 0 {
		t.closeSettings()
		t.notify("settings saved")
		return
	}
	if err := t.settingsThemeError(changes); err != nil {
		t.settingsNote(err)
		return
	}
	if err := settingsRuleError(v, changes); err != nil {
		t.settingsNote(err)
		return
	}
	out, err := configwrite.Patch(text, changes)
	if err != nil {
		t.settingsNote(err)
		return
	}
	if _, err := keymap.ParseConfig(out); err != nil {
		t.settingsNote(err)
		return
	}
	if err := writeConfigFile(path, out); err != nil {
		t.settingsNote(err)
		return
	}
	t.closeSettings()
	// The write landed, so the save is reported. A reload the new file fails
	// raises its own toast after this one, so the failure is the newest row.
	t.notify("settings saved")
	if err := t.reload(); err != nil {
		t.configFailed()
	}
}

// settingsRuleError refuses the two rules the flat form cannot express before
// anything is written: the tab widths stay in order, and a window-label template
// parses. Only a moved field is checked, because the pair the running config
// holds is already in order and its template already loads.
func settingsRuleError(v *formView, changes []configwrite.Change) error {
	var widths, label bool
	for _, ch := range changes {
		switch ch.Node {
		case "tab-min-width", "tab-max-width":
			widths = true
		case "window-label":
			label = true
		}
	}
	if !widths && !label {
		return nil
	}
	draft := v.values()
	if widths {
		min, max := settingsValueInt(draft, "tab-min-width"), settingsValueInt(draft, "tab-max-width")
		if min > max {
			return fmt.Errorf("tab-min-width %d is above tab-max-width %d", min, max)
		}
	}
	if label {
		if err := wlabel.Check(settingsTextRow(v, settingsWindowLabel)); err != nil {
			return fmt.Errorf("window-label: %w", err)
		}
	}
	return nil
}

// settingsThemeError loads the theme a change names, so a save never installs a
// theme file the reload will refuse. The built-in theme is the absent node, so
// no file is read for it.
func (t *tui) settingsThemeError(changes []configwrite.Change) error {
	for _, ch := range changes {
		if ch.Node != "theme" || ch.Value == "" {
			continue
		}
		name, err := strconv.Unquote(ch.Value)
		if err != nil {
			return fmt.Errorf("theme %s: %w", ch.Value, err)
		}
		path, err := keymap.DefaultPath()
		if err != nil {
			return err
		}
		if _, err := theme.LoadThemeFile(filepath.Dir(path), name); err != nil {
			return err
		}
	}
	return nil
}

// settingsNote keeps the float open with the reason it could not save.
func (t *tui) settingsNote(err error) {
	v := t.form
	if v == nil {
		return
	}
	v.pending = false
	v.note = err.Error()
	if t.snap != nil {
		v.fit(t.snap, t.theme())
	}
	t.dirty = true
}

// closeSettings takes the float down and lets a daemon form that arrived behind
// it through.
func (t *tui) closeSettings() {
	if t.form == nil || !t.form.local {
		return
	}
	t.closeFormFloat()
	t.syncForm()
}

// writeConfigFile writes text beside path and renames it over path, so a reader
// sees the old file or the new one and never a half-written one. A symlinked
// config keeps its link: the write lands on the file the link names, so a
// dotfiles checkout stays the source the link points at.
func writeConfigFile(path, text string) error {
	target := path
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		resolved, rerr := filepath.EvalSymlinks(path)
		if rerr != nil {
			return fmt.Errorf("write %s: %w", path, rerr)
		}
		target = resolved
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	tmp, err := os.CreateTemp(dir, ".config.kdl.")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.WriteString(text); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(name, target); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
