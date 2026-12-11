package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"

	"dm/internal/paths"
	"dm/internal/proxy"
	"dm/internal/secrets"
	"dm/internal/session"
	"dm/internal/wire"
)

// secretRegister adds one secret to the session's registry. The registry
// stores how the value is fetched and where it rides, never the value.
func (s *server) secretRegister(cl *client, m wire.Msg) {
	sec := &session.Secret{
		Name:      m.Name,
		Tool:      m.Tool,
		Reference: m.Ref,
		Upstream:  m.Upstream,
		Header:    m.Header,
		Env:       m.Env,
	}
	if err := checkSecretShape(sec); err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	err := s.mutation(func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.st.Secret(sec.Name) != nil {
			return fmt.Errorf("secret %q is already registered", sec.Name)
		}
		s.st.Secrets = append(s.st.Secrets, sec)
		return nil
	})
	if err == nil {
		s.reply(cl, m, map[string]any{"name": sec.Name}, nil)
		return
	}
	s.reply(cl, m, nil, err)
}

// checkSecretShape validates one secret record the way the register verb
// does: the tool and reference shape, and the proxy pairing when the record
// carries one. The proxy shape is checked here, not at use time: a bad
// header name or a one-sided pairing must not cost a fetch first. The sync
// mapping answers to the same check, so a block it carries cannot register
// a shape register would refuse.
func checkSecretShape(sec *session.Secret) error {
	if err := sec.Validate(); err != nil {
		return err
	}
	if (sec.Upstream == "") != (sec.Header == "") {
		return fmt.Errorf("secret %s: --upstream and --header go together", sec.Name)
	}
	if sec.Upstream != "" {
		if err := proxy.Validate(sec.Upstream, sec.Header); err != nil {
			return fmt.Errorf("secret %s: %w", sec.Name, err)
		}
	}
	return nil
}

// secretRow is one secret list row: the name and the reference it resolves
// through, nothing else. The upstream and header shape the value's route and
// are not part of the list answer.
type secretRow struct {
	Name      string `json:"name"`
	Reference string `json:"reference"`
}

// secretList prints the registry: names and references only.
func (s *server) secretList(cl *client, m wire.Msg) {
	s.mu.Lock()
	rows := make([]secretRow, 0, len(s.st.Secrets))
	for _, sec := range s.st.Secrets {
		rows = append(rows, secretRow{Name: sec.Name, Reference: sec.Reference})
	}
	s.mu.Unlock()
	s.reply(cl, m, map[string]any{"secrets": rows}, nil)
}

// secretRevoke removes a secret from the registry and drops every live copy
// of its value: the server registry, the proxy prefix and the panes'
// redaction lists. A state save carries the removal; the value was never in
// it.
func (s *server) secretRevoke(cl *client, m wire.Msg) {
	name := m.Name
	err := s.mutation(func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, sec := range s.st.Secrets {
			if sec.Name != name {
				continue
			}
			last := len(s.st.Secrets) - 1
			s.st.Secrets[i] = s.st.Secrets[last]
			s.st.Secrets[last] = nil
			s.st.Secrets = s.st.Secrets[:last]
			return nil
		}
		return fmt.Errorf("no secret %q", name)
	})
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.secretDeactivate(name)
	s.reply(cl, m, map[string]any{"name": name}, nil)
}

// secretDeactivate drops one secret's live value and proxy prefix, then
// pushes the remaining values to the panes. Unknown names are ignored, so a
// revoke of a never-used secret still cleans the panes' list.
func (s *server) secretDeactivate(name string) {
	s.mu.Lock()
	s.secretEnsure()
	s.secrets.Drop(name)
	delete(s.secretActive, name)
	prefix := s.secretPrefixes[name]
	delete(s.secretPrefixes, name)
	p := s.proxy
	s.mu.Unlock()
	if p != nil && prefix != "" {
		p.Revoke(prefix)
	}
	s.pushSecretScrub()
}

// secretUse fetches the value, activates it everywhere it is needed and
// answers with the endpoint URL alone. With an upstream the value rides the
// proxy under a fresh random prefix; the old prefix, if any, dies. Either
// way every pane's redaction list learns the value before the reply leaves.
func (s *server) secretUse(cl *client, m wire.Msg) {
	sec := s.secretLookup(m.Name)
	if sec == nil {
		s.reply(cl, m, nil, fmt.Errorf("no secret %q", m.Name))
		return
	}
	value, err := s.fetchSecret(sec)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	// The activation checks identity under the lock: a revoke that raced
	// the fetch wins, and a revoke-and-re-register does not pair the old
	// value with the new record. Nothing of the fetched value stays behind.
	if err := s.secretActivate(sec, value); err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	endpoint := ""
	// The live record decides the ride: a revoke-and-re-register during the
	// fetch may have changed the shape under the same name.
	if now := s.secretLookup(sec.Name); now != nil && now.Upstream != "" {
		prefix, err := s.secretProxyRegister(sec.Name, value)
		if err != nil {
			s.reply(cl, m, nil, err)
			return
		}
		endpoint = "http://" + s.secretProxyAddr() + prefix
	}
	failed := s.pushSecretScrub()
	uncovered := make([]string, 0, len(failed))
	for id := range failed {
		uncovered = append(uncovered, id)
	}
	sort.Strings(uncovered)
	for id, err := range failed {
		log.Printf("pane %s: set-secrets: %v", id, err)
	}
	var warnings []string
	if w := secretBoundsWarning(sec.Name, value); w != "" {
		warnings = append(warnings, w)
	}
	_, dropped, droppedFiles := s.secretActiveSet()
	if len(dropped) > 0 {
		warnings = append(warnings, secretCapWarning(dropped))
	}
	if w := secretFileCapWarning(droppedFiles); w != "" {
		warnings = append(warnings, w)
	}
	if len(uncovered) > 0 {
		warnings = append(warnings, fmt.Sprintf("the redaction set did not reach: %s; the value would echo there unredacted", strings.Join(uncovered, ", ")))
	}
	warning := strings.Join(warnings, "; ")
	for _, w := range warnings {
		log.Print(w)
	}
	if s.afterActivate != nil {
		s.afterActivate()
	}
	// The reply must not call a revoked secret a success. One last look
	// under the lock, so a revoke that landed anywhere between the
	// activation and this reply, during the fetch or during the push,
	// reads as the refusal it is.
	// The check tests the record's identity, not just the name: a
	// revoke-and-re-register must not pass under the new record.
	s.mu.Lock()
	live := s.st.Secret(sec.Name) == sec
	s.mu.Unlock()
	if !live {
		s.reply(cl, m, nil, fmt.Errorf("secret %q was revoked while the value was being fetched or pushed; run dm secret use again", sec.Name))
		return
	}
	s.reply(cl, m, map[string]any{"name": sec.Name, "endpoint": endpoint, "warning": warning, "uncovered": uncovered}, nil)
}

// secretActivate stores a fetched value and marks it live. It checks the
// record's identity, not just the name: a revoke that raced the fetch wins
// and leaves nothing behind, and a revoke-and-re-register during the fetch
// refuses to pair the old value with the new record's shape.
func (s *server) secretActivate(sec *session.Secret, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secretEnsure()
	if s.st.Secret(sec.Name) != sec {
		return fmt.Errorf("secret %q changed while the value was being fetched; run dm secret use again", sec.Name)
	}
	s.secrets.Put(sec.Name, value)
	s.secretActive[sec.Name] = true
	return nil
}

// secretActiveSet is the live values, the registered names the cap dropped
// and the count of file donations that did not fit, under s.mu.
func (s *server) secretActiveSet() ([]string, []string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.secretValuesLocked()
}

// secretLookup returns the registered secret by name.
func (s *server) secretLookup(name string) *session.Secret {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Secret(name)
}

// secretProxyRegister starts the loopback proxy on first use, mints a fresh
// prefix for the value and retires the prefix a previous use minted. It runs
// wholly under s.mu: the register, the rotation and the map write are one
// step, so a revoke that races a use can never leave an untracked live
// prefix. Register is memory only, so the hold is short.
func (s *server) secretProxyRegister(name, value string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secretEnsure()
	if s.st.Secret(name) == nil {
		return "", fmt.Errorf("no secret %q", name)
	}
	sec := s.st.Secret(name)
	if s.proxy == nil {
		p, err := proxy.New(nil)
		if err != nil {
			return "", err
		}
		s.proxy = p
		go func() { _ = p.Serve() }()
	}
	prefix, err := s.proxy.Register(sec.Name, sec.Upstream, sec.Header, value)
	if err != nil {
		return "", err
	}
	if old := s.secretPrefixes[sec.Name]; old != "" && old != prefix {
		s.proxy.Revoke(old)
	}
	s.secretPrefixes[sec.Name] = prefix
	return prefix, nil
}

// secretProxyAddr is the proxy's listen address, "127.0.0.1:port".
func (s *server) secretProxyAddr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proxy == nil {
		return ""
	}
	return s.proxy.Addr()
}

// secretHydrate fetches the value, activates it, pushes the redaction set and
// writes the value to a file at 0600. Activation rides the fetch because a
// hydrate-only flow must still leave every pane scrubbing: the
// register-before-use rule does not ask how the value will be used. The
// hydrate never starts the proxy: the file is the ride, and the reply names
// the path alone. A failed write leaves the value active: the panes already
// scrub it, and a revoke cleans up what a retry does not.
func (s *server) secretHydrate(cl *client, m wire.Msg) {
	if m.Path == "" {
		s.reply(cl, m, nil, fmt.Errorf("secret hydrate needs --to"))
		return
	}
	sec := s.secretLookup(m.Name)
	if sec == nil {
		s.reply(cl, m, nil, fmt.Errorf("no secret %q", m.Name))
		return
	}
	value, err := s.fetchSecret(sec)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	// The same identity check a use runs: a revoke that raced the fetch
	// wins, and a revoke-and-re-register does not pair the old value with
	// the new record's shape.
	if err := s.secretActivate(sec, value); err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	failed := s.pushSecretScrub()
	for id, err := range failed {
		log.Printf("pane %s: set-secrets: %v", id, err)
	}
	uncovered := make([]string, 0, len(failed))
	for id := range failed {
		uncovered = append(uncovered, id)
	}
	sort.Strings(uncovered)
	// The guard, the write, the re-check and the removal are one critical
	// section under s.mu: two hydrates to one path serialize completely, a
	// revoke cannot land between the looks, and a refused hydrate never
	// reaches a removal. The hold costs the session's event loop one small
	// file write on local disk, the price the serialization needs: a
	// hydrate is rare and operator-invoked, and no send runs under s.mu,
	// the push having finished before the section. The check tests the
	// record's identity, not just the name: a revoke-and-re-register does
	// not pass under the new record.
	s.mu.Lock()
	live := s.st.Secret(sec.Name) == sec
	if !live {
		s.mu.Unlock()
		s.reply(cl, m, nil, fmt.Errorf("secret %q was revoked while the value was being fetched or pushed; run dm secret hydrate again", sec.Name))
		return
	}
	err = secrets.Hydrate(m.Path, value)
	live = s.st.Secret(sec.Name) == sec
	if err == nil && !live {
		// Nothing can change the record between the two looks while the
		// hold lasts, so this branch is a backstop rather than a live
		// path: it keeps the cleanup correct if a future change releases
		// the lock mid-write, and the read-back keeps its removal from
		// destroying a file another writer claimed.
		if b, rerr := os.ReadFile(m.Path); rerr == nil && bytes.Equal(b, []byte(value)) {
			_ = os.Remove(m.Path)
		}
	}
	s.mu.Unlock()
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	if !live {
		s.reply(cl, m, nil, fmt.Errorf("secret %q was revoked while the value was being written; run dm secret hydrate again", sec.Name))
		return
	}
	var warnings []string
	if w := secretBoundsWarning(sec.Name, value); w != "" {
		warnings = append(warnings, w)
	}
	_, dropped, droppedFiles := s.secretActiveSet()
	if len(dropped) > 0 {
		warnings = append(warnings, secretCapWarning(dropped))
	}
	if w := secretFileCapWarning(droppedFiles); w != "" {
		warnings = append(warnings, w)
	}
	if len(uncovered) > 0 {
		warnings = append(warnings, fmt.Sprintf("the redaction set did not reach: %s; the value would echo there unredacted", strings.Join(uncovered, ", ")))
	}
	warning := strings.Join(warnings, "; ")
	for _, w := range warnings {
		log.Print(w)
	}
	s.reply(cl, m, map[string]any{"path": m.Path, "warning": warning, "uncovered": uncovered}, nil)
}

// secretCover stores another session's live values and pushes the merged set
// to this session's panes. The sender owns the values: it pushes every change
// and the withdrawal, an empty set, and this server folds them into every
// push its panes hear. The values ride memory only, like every secret value:
// never the state file, the logs or a reply. The push runs before the reply,
// so a sender that heard the count knows the panes already scrub.
func (s *server) secretCover(cl *client, m wire.Msg) {
	var body struct {
		Session string `json:"session"`
		// ValuesB64 is the exact byte list; Values is the legacy plain list
		// a sender older than the encoding still sends.
		ValuesB64 [][]byte `json:"valuesB64"`
		Values    []string `json:"values"`
	}
	if err := json.Unmarshal(m.Res, &body); err != nil || body.Session == "" {
		s.reply(cl, m, nil, fmt.Errorf("secret-cover needs a session and a set of values"))
		return
	}
	if !paths.ValidSessionName(body.Session) || body.Session == s.st.Name {
		s.reply(cl, m, nil, fmt.Errorf("secret-cover refuses session %q", body.Session))
		return
	}
	values := body.Values
	if body.ValuesB64 != nil {
		values = make([]string, len(body.ValuesB64))
		for i, v := range body.ValuesB64 {
			values[i] = string(v)
		}
	}
	s.mu.Lock()
	s.secretEnsure()
	if len(values) == 0 {
		delete(s.secretForeign, body.Session)
	} else {
		s.secretForeign[body.Session] = values
	}
	s.mu.Unlock()
	failed, merged := s.pushLocalScrub()
	s.mu.Lock()
	panes := len(s.panes)
	s.mu.Unlock()
	// The merged set is exactly what the panes were pushed: a value of this
	// sender's that is missing from it fell to the cap, and the reply says
	// so instead of calling the cover whole.
	scrubbed := make(map[string]bool, len(merged))
	for _, v := range merged {
		scrubbed[v] = true
	}
	dropped := 0
	for _, v := range values {
		if !scrubbed[v] {
			dropped++
		}
	}
	s.reply(cl, m, map[string]any{"panes": panes - len(failed), "dropped": dropped}, nil)
}

// secretType fetches the value and types it into a pane through the existing
// write-to path. The redaction push lands first, and it must reach every pane
// the keystrokes reach: a synced write fans out to the whole window, and a
// pane that never learned the value would echo it unredacted to every client
// and into its ring, so the type refuses instead. The warning is computed
// before the write, so the operator hears about an unredactable value before
// it echoes.
func (s *server) secretType(cl *client, m wire.Msg) {
	sec := s.secretLookup(m.Name)
	if sec == nil {
		s.reply(cl, m, nil, fmt.Errorf("no secret %q", m.Name))
		return
	}
	value, err := s.fetchSecret(sec)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	// A control byte is not data on this path. The pty reads LF as Enter,
	// so a multi-line value would submit its first line, run the rest of the
	// value as commands and leave the value in the shell's history file,
	// which no scrub stage covers. Refuse before the value is activated or
	// typed, and name the reason without any part of the value.
	if err := secretTypeShape(sec.Name, value); err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	if err := s.secretActivate(sec, value); err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	failed := s.pushSecretScrub()
	for id, err := range failed {
		if id != m.Target {
			log.Printf("pane %s: set-secrets: %v", id, err)
		}
	}
	var missed []string
	for _, id := range s.secretTypeDests(cl, m.Target) {
		if err, ok := failed[id]; ok {
			missed = append(missed, fmt.Sprintf("%s (%v)", id, err))
		}
	}
	if len(missed) > 0 {
		s.reply(cl, m, nil, fmt.Errorf("panes %s did not accept the redaction set; the value was not typed", strings.Join(missed, ", ")))
		return
	}
	warning := secretBoundsWarning(sec.Name, value)
	if warning != "" {
		log.Print(warning)
	}
	if err := s.writeToFor(cl, m.Target, value, writeOpts{}); err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, map[string]any{"pane": m.Target, "warning": warning}, nil)
}

// secretTypeShape refuses a value the keystroke path cannot carry as data.
// The write path sends bytes to a pty and the terminal driver reads a control
// byte as a keystroke, not as a character: LF is Enter, so a multi-line value
// submits its first line and runs the rest. The broadest safe shape is the
// printable set, and a refusal names the reason and never the value.
func secretTypeShape(name, value string) error {
	for i := 0; i < len(value); i++ {
		switch b := value[i]; {
		case b == '\n':
			return fmt.Errorf("secret %s: the value contains a newline; a pane's terminal reads it as Enter, so the shell would run part of the value and write it to its history; nothing was typed", name)
		case b < 0x20 || b == 0x7f:
			return fmt.Errorf("secret %s: the value contains the control byte %#02x; a pane's terminal reads it as a keystroke, not as data; nothing was typed", name, b)
		}
	}
	return nil
}

// secretTypeDests names the panes the keystrokes will reach: the whole
// window when it is synced, the target alone otherwise. An agent's type
// reaches its own pane only, so the redaction set it is checked against is
// the set its write reaches.
func (s *server) secretTypeDests(cl *client, id string) []string {
	if cl.role == wire.RoleAgent {
		return []string{id}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if dsts := s.syncPaneIDsLocked(id); len(dsts) > 0 {
		return dsts
	}
	return []string{id}
}
