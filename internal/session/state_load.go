package session

import (
	"dm/internal/box"
	"dm/internal/layout"
	"dm/internal/paths"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
)

// numericName reports whether a window label is a plain number, the old
// positional default.
func numericName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// checkLoadedTree refuses a nil workspace, window or pane. A JSON null in a
// hand-edited or foreign-written state file unmarshals to a nil pointer, and
// every pass that follows (the repair drops, the id migration, the grouping,
// the numeric window rename) dereferences the tree. The check therefore runs
// once here, where the file is accepted, not at each use. Naming the collection
// and the index turns a panic into a diagnostic the operator can act on.
func (st *State) checkLoadedTree() error {
	for i, ws := range st.Workspaces {
		if ws == nil {
			return fmt.Errorf("%s: workspaces[%d] is null", st.StatePath(), i)
		}
		for j, w := range ws.Windows {
			if w == nil {
				return fmt.Errorf("%s: workspaces[%d].windows[%d] is null", st.StatePath(), i, j)
			}
		}
	}
	var nullPanes []string
	for id, ps := range st.Panes {
		if ps == nil {
			nullPanes = append(nullPanes, id)
		}
	}
	if len(nullPanes) > 0 {
		sort.Strings(nullPanes)
		return fmt.Errorf("%s: panes[%q] is null", st.StatePath(), nullPanes[0])
	}
	return nil
}

// readStateAt reads one state file into a state that carries root, and refuses
// a tree the repair passes would dereference.
func readStateAt(root, name string) (*State, error) {
	st := &State{root: root, Name: name}
	b, err := os.ReadFile(st.StatePath())
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, err
	}
	if st.Panes == nil {
		st.Panes = map[string]*PaneState{}
	}
	st.Name = name
	if err := st.checkLoadedTree(); err != nil {
		return nil, err
	}
	return st, nil
}

// repairOnLoad brings a loaded state to the contract this build reads: it drops
// the entries that fail theirs, lifts the counters past the ids a hand-edited
// file names, fills the defaults an older file carries no key for, and walks
// the tree once. It reports whether it changed anything.
func (st *State) repairOnLoad() bool {
	st.repairBox()
	changed := false
	for _, repair := range []func() bool{st.repairAsks, st.repairForms, st.repairSecrets, st.repairRail} {
		if repair() {
			changed = true
		}
	}
	if st.IDVersion < 2 {
		st.MigrateIDs()
		st.IDVersion = 2
		changed = true
	}
	// A shelf names panes that live outside every tree, so the tree walk of
	// checkLoadedTree never reaches them: prune them against the pane map here,
	// after a migration has renumbered the panes a tree still holds.
	if st.PruneShelf() {
		changed = true
	}
	// A hand-edited or interleaved state file loads grouped, because the rail
	// and the cycle keys both read the slice order.
	st.GroupWorkspaces()
	if st.renameNumericWindows() {
		changed = true
	}
	return changed
}

// repairBox drops the box entries that fail the contract, trims the log to its
// caps and lifts BoxSeq past every seq it kept. None of this rewrites the file:
// a trim and a counter the next load reads again leave the state as it stands.
func (st *State) repairBox() {
	if n := st.dropBadBoxEntries(); n > 0 {
		log.Printf("box: dropped %d invalid entries on load", n)
	}
	st.TrimBox()
	for _, e := range st.Box {
		if e.Seq > st.BoxSeq {
			st.BoxSeq = e.Seq
		}
	}
}

// repairAsks drops the asks that fail the contract and lifts AskSeq past every
// id the file lists, so the next open cannot reuse one.
func (st *State) repairAsks() bool {
	changed := false
	if n := st.dropBadAsks(); n > 0 {
		log.Printf("ask: dropped %d invalid requests on load", n)
		changed = true
	}
	for _, a := range st.Ask {
		if n, err := strconv.Atoi(strings.TrimPrefix(a.ID, "a")); err == nil && n > st.AskSeq {
			st.AskSeq = n
			changed = true
		}
	}
	return changed
}

// repairForms drops the forms that fail the contract and lifts FormSeq past
// every id the file lists, so the next open cannot reuse one.
func (st *State) repairForms() bool {
	changed := false
	if n := st.dropBadForms(); n > 0 {
		log.Printf("form: dropped %d invalid requests on load", n)
		changed = true
	}
	for _, f := range st.Form {
		if n, err := strconv.Atoi(strings.TrimPrefix(f.ID, "f")); err == nil && n > st.FormSeq {
			st.FormSeq = n
			changed = true
		}
	}
	return changed
}

// repairSecrets drops the registered secrets that fail the contract.
func (st *State) repairSecrets() bool {
	if n := st.dropBadSecrets(); n > 0 {
		logDroppedSecrets(n)
		return true
	}
	return false
}

// repairRail fills the rail width a state file written before the rail existed
// carries no key for.
func (st *State) repairRail() bool {
	if st.RailSet {
		return false
	}
	st.Rail = layout.DefaultRail
	st.RailSet = true
	return true
}

// renameNumericWindows lifts a window whose label is the old positional default
// to the folder its focused pane is in, and reports whether it renamed one.
func (st *State) renameNumericWindows() bool {
	changed := false
	for _, ws := range st.Workspaces {
		for _, w := range ws.Windows {
			if !numericName(w.Name) {
				continue
			}
			ps := st.Panes[w.Focus]
			if ps == nil {
				continue
			}
			if name := paths.FolderName(ps.Cwd); name != "" && name != w.Name {
				w.Name = name
				changed = true
			}
		}
	}
	return changed
}

// LoadState reads the state file for name from the default state tree.
func LoadState(name string) (*State, error) { return LoadStateAt(paths.StateDir(), name) }

// GroupWorkspaces stable-sorts st.Workspaces so workspaces that share a project
// are contiguous. The first appearance of a project decides the group's
// position, and the order inside a group is preserved. A workspace with no
// project is its own group of one, keyed by its id, so untagged workspaces
// never merge with each other. Active follows the workspace it named before the
// sort. An out-of-range Active stays out of range.
func (st *State) GroupWorkspaces() {
	// Active is an index into the slice, so it has to survive the reorder.
	var activeID string
	activeOK := st.Active >= 0 && st.Active < len(st.Workspaces)
	if activeOK {
		activeID = st.Workspaces[st.Active].ID
	}
	key := func(ws *Workspace) string {
		if ws.Project == "" {
			return "\x00" + ws.ID
		}
		return "p" + ws.Project
	}
	rank := make(map[string]int, len(st.Workspaces))
	for _, ws := range st.Workspaces {
		k := key(ws)
		if _, ok := rank[k]; !ok {
			rank[k] = len(rank)
		}
	}
	sort.SliceStable(st.Workspaces, func(i, j int) bool {
		return rank[key(st.Workspaces[i])] < rank[key(st.Workspaces[j])]
	})
	if !activeOK {
		return
	}
	for i, ws := range st.Workspaces {
		if ws.ID == activeID {
			st.Active = i
			return
		}
	}
}

// dropBadBoxEntries removes entries that fail the box contract and reports how
// many went, so LoadState can name them in one log line. A hand-edited or
// truncated state file costs its bad entries, not the whole box.
func (st *State) dropBadBoxEntries() int {
	if len(st.Box) == 0 {
		return 0
	}
	kept := st.Box[:0]
	for _, e := range st.Box {
		if e.Validate() == nil {
			kept = append(kept, e)
		}
	}
	bad := len(st.Box) - len(kept)
	if bad > 0 {
		for i := len(kept); i < len(st.Box); i++ {
			st.Box[i] = box.Entry{}
		}
	}
	st.Box = kept
	return bad
}

// dropBadAsks removes requests that fail the ask contract and reports how many
// went, so LoadState can name them in one log line. A hand-edited or truncated
// state file costs its bad requests, not the whole store.
func (st *State) dropBadAsks() int {
	if len(st.Ask) == 0 {
		return 0
	}
	kept := st.Ask[:0]
	for i := range st.Ask {
		if st.Ask[i].Validate() == nil {
			kept = append(kept, st.Ask[i])
		}
	}
	bad := len(st.Ask) - len(kept)
	st.Ask = kept
	if len(st.Ask) == 0 {
		st.Ask = nil
	}
	return bad
}

// dropBadForms removes requests that fail the form contract and reports how
// many went, so LoadState can name them in one log line. A hand-edited or
// truncated state file costs its bad requests, not the whole store.
func (st *State) dropBadForms() int {
	if len(st.Form) == 0 {
		return 0
	}
	kept := st.Form[:0]
	for i := range st.Form {
		if st.Form[i].Validate() == nil {
			kept = append(kept, st.Form[i])
		}
	}
	bad := len(st.Form) - len(kept)
	st.Form = kept
	if len(st.Form) == 0 {
		st.Form = nil
	}
	return bad
}
