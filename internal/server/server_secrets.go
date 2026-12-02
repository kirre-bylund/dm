package server

import (
	"encoding/json"
	"log"
	"sort"

	"dm/internal/pane"
	"dm/internal/secrets"
	"dm/internal/session"
	"dm/internal/wire"
)

// The secret actions move a fetched value through exactly five places: the
// secrets registry, the proxy's upstream request, the keystroke burst a
// secret type sends, the redaction registries the panes hold and the sibling
// servers a push asks to scrub the value in their own panes. The value never
// reaches argv, the logs, the state file, the box or a reply body: every
// reply names the secret, never the value.

// secretEnsure builds the secret state on first use, under s.mu. A server
// that never touches a secret action allocates nothing.
func (s *server) secretEnsure() {
	if s.secrets == nil {
		s.secrets = secrets.NewRegistry()
	}
	if s.secretActive == nil {
		s.secretActive = map[string]bool{}
	}
	if s.secretPrefixes == nil {
		s.secretPrefixes = map[string]string{}
	}
	if s.secretForeign == nil {
		s.secretForeign = map[string][]string{}
	}
	if s.secretFiles == nil {
		s.secretFiles = map[string][]string{}
	}
}

// secretTool maps a registered secret to the command that prints its value.
// The reference is an argument, never a value. The child inherits the
// configuration and paths the tools need, and nothing else: the entries the
// secret record carries come on top and each must be on the tool
// configuration allowlist, refused by name at register and at sync. So a
// record cannot set LD_PRELOAD, PATH or a credential, and the state file
// carries only configuration. op reads its service-account token from the
// operator's own environment, which rides process to child and nowhere else.
func secretTool(sec *session.Secret) secrets.Tool {
	switch sec.Tool {
	case session.ToolOp:
		return secrets.Tool{
			Name: "op", Bin: "op", Args: []string{"read", sec.Reference},
			Inherit: append(toolInherit, "OP_SERVICE_ACCOUNT_TOKEN"),
			Env:     sec.Env,
		}
	case session.ToolPass:
		return secrets.Tool{
			Name: "pass", Bin: "pass", Args: []string{"show", sec.Reference},
			Inherit: toolInherit,
			Env:     sec.Env,
		}
	}
	return secrets.Tool{Name: sec.Tool}
}

// toolInherit names the variables a fetch tool child needs from the server's
// environment: account paths, the store location and the GnuPG home. All
// configuration, no credentials.
var toolInherit = []string{
	"HOME", "PATH", "USER", "LOGNAME", "LANG", "TMPDIR",
	"GNUPGHOME", "PASSWORD_STORE_DIR",
	"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME",
	"XDG_RUNTIME_DIR",
}

// fetchSecret runs the secret's tool and returns the value. The stub field
// keeps tests off PATH.
func (s *server) fetchSecret(sec *session.Secret) (string, error) {
	if s.fetch != nil {
		return s.fetch(sec)
	}
	return secrets.Fetch(secretTool(sec))
}

// secretValuesLocked returns the live values in the order the panes get
// them: the registered secrets first, the file donations second, each group
// in name order and the whole capped at the panes' list size. The two groups
// are kept apart because a file-derived name starts with its path, so one
// name sort would put every file value ahead of every secret and let a repo
// mapping evict the operator's live values. A file donation fills only the
// room the registered secrets leave.
//
// The caller holds s.mu: the active map and the registry are shared with
// every connection goroutine. The return names the registered secrets the cap
// dropped and counts the file donations that did not fit, so a caller can
// report what walks unredacted without naming a file key.
func (s *server) secretValuesLocked() (values, droppedSecrets []string, droppedFiles int) {
	s.secretEnsure()
	fileNames := make(map[string]bool, len(s.secretFiles))
	for _, names := range s.secretFiles {
		for _, name := range names {
			fileNames[name] = true
		}
	}
	var registered, donated []string
	for name := range s.secretActive {
		if fileNames[name] {
			donated = append(donated, name)
		} else {
			registered = append(registered, name)
		}
	}
	sort.Strings(registered)
	sort.Strings(donated)
	values = make([]string, 0, len(registered)+len(donated))
	for _, name := range registered {
		v, ok := s.secrets.Get(name)
		if !ok {
			continue
		}
		if len(values) == pane.MaxSecrets {
			droppedSecrets = append(droppedSecrets, name)
			continue
		}
		values = append(values, v)
	}
	for _, name := range donated {
		v, ok := s.secrets.Get(name)
		if !ok {
			continue
		}
		if len(values) == pane.MaxSecrets {
			droppedFiles++
			continue
		}
		values = append(values, v)
	}
	return values, droppedSecrets, droppedFiles
}

// pushSecretScrub sends the live values to every adopted pane, so their
// output stage redacts each one, and asks every sibling session's server to
// do the same for its own panes: the endpoint a value rides answers on
// loopback, so a push that stopped at this session's border would leave the
// other sessions' panes unscrubbed. Collecting the set and sending it are one
// step under secretPush: a pane's scrubber replaces its whole list, so two
// pushes that interleave could leave a pane with the stale one, and the adopt
// push below races the same way. The returned map names the panes that
// refused the set, pane ids and sibling sessions alike; an empty map means
// every live pane redacts. An empty push is the point of a revoke: the panes
// must hear the set is gone, not stay with a stale value on their list.
func (s *server) pushSecretScrub() map[string]error {
	s.secretPush.Lock()
	defer s.secretPush.Unlock()
	failed, _ := s.sendSecretScrub()
	for name, err := range s.coverSiblings() {
		failed["session "+name] = err
	}
	return failed
}

// pushLocalScrub sends the merged set to this session's own panes and goes no
// further: the sessions the foreign values came from push those values
// themselves, so a cover never rebroadcasts what it was handed.
func (s *server) pushLocalScrub() (map[string]error, []string) {
	s.secretPush.Lock()
	defer s.secretPush.Unlock()
	return s.sendSecretScrub()
}

// secretWireValues renders a value list for a JSON body. The envelope is
// JSON and a Go string is not a byte carrier: json.Marshal replaces every
// byte that is not valid UTF-8 with U+FFFD, so a plain string list would
// hand a pane a different byte string than the registry holds and its stage
// would never match the value. A []byte field marshals as base64, so the
// pane's list stays byte-identical to the registry's.
func secretWireValues(values []string) [][]byte {
	out := make([][]byte, len(values))
	for i, v := range values {
		out[i] = []byte(v)
	}
	return out
}

// secretSetBody is one set-secrets body: the exact bytes of every value in
// valuesB64, plus the plain values list for a pane daemon older than the
// encoding, which a live server can outlive. The plain list is lossy for a
// value that is not valid UTF-8; a pane that reads valuesB64 never looks at
// it, so it is a fallback for an old daemon and never a source of truth.
func secretSetBody(values []string) json.RawMessage {
	return jsonRaw(map[string]any{
		"values":    values,
		"valuesB64": secretWireValues(values),
	})
}

// sendSecretScrub collects the current set and sends it to every adopted
// pane. The caller holds secretPush.
func (s *server) sendSecretScrub() (map[string]error, []string) {
	s.mu.Lock()
	values, _ := s.scrubValuesLocked()
	panes := make([]*paneConn, 0, len(s.panes))
	for _, pc := range s.panes {
		panes = append(panes, pc)
	}
	s.mu.Unlock()
	body := secretSetBody(values)
	failed := map[string]error{}
	missed := []string{}
	for _, pc := range panes {
		// A poisoned conn refuses every send at once: skip it instead of
		// burning another timeout per push, and report it failed like any
		// other pane that missed the set.
		if pc.isDegraded() {
			failed[pc.id] = errPaneDegraded
			missed = append(missed, pc.id)
			continue
		}
		if err := pc.send(wire.Msg{Action: "set-secrets", Res: body}); err != nil {
			failed[pc.id] = err
			missed = append(missed, pc.id)
		}
	}
	// A pane the push reached for is an explicit later action: re-arm its
	// wedged watcher, so the operator's remedy actually runs.
	for _, id := range missed {
		s.rearmPaneWatcher(id)
	}
	return failed, values
}

// adoptSecretScrub gives a freshly adopted pane the live set. It runs under
// secretPush after the conn is registered, so a concurrent action's push
// either lands before this one with a set this collection then repeats, or
// waits and pushes a newer one; the pane can never end on a stale list.
//
// The push goes out even when the set is empty: it is the pane daemon's
// signal that it may start its shell, so the shell's first byte is scrubbed
// rather than racing this message. A pane left waiting for a list that never
// arrives would start its shell on a timer instead.
func (s *server) adoptSecretScrub(id string) {
	s.secretPush.Lock()
	defer s.secretPush.Unlock()
	s.mu.Lock()
	values, _ := s.scrubValuesLocked()
	pc := s.panes[id]
	s.mu.Unlock()
	if pc == nil {
		return
	}
	// A poisoned conn refuses every send at once; skipping it here keeps
	// the adopt under secretPush as short as every other push.
	if pc.isDegraded() {
		return
	}
	if err := pc.send(wire.Msg{Action: "set-secrets", Res: secretSetBody(values)}); err != nil {
		log.Printf("pane %s: set-secrets: %v", id, err)
	}
}

// scrubValuesLocked is the set the panes must redact: this session's live
// values first, in name order, then the values other sessions' servers asked
// this one to cover, deduplicated against them, capped at the panes' list
// size. The count of foreign values the cap left off is logged here, once per
// push: an adopt and a plain push answer to no one, so the drop must not stay
// silent. The caller holds s.mu.
func (s *server) scrubValuesLocked() ([]string, int) {
	values, _, _ := s.secretValuesLocked()
	if len(s.secretForeign) == 0 {
		return values, 0
	}
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		seen[v] = true
	}
	sources := make([]string, 0, len(s.secretForeign))
	for name := range s.secretForeign {
		sources = append(sources, name)
	}
	sort.Strings(sources)
	dropped := 0
	for _, name := range sources {
		for _, v := range s.secretForeign[name] {
			if len(values) == pane.MaxSecrets {
				dropped++
				continue
			}
			if seen[v] {
				continue
			}
			values = append(values, v)
			seen[v] = true
		}
	}
	switch dropped {
	case 0:
	case 1:
		log.Printf("set-secrets: the panes' cap dropped 1 value another session asked this one to cover")
	default:
		log.Printf("set-secrets: the panes' cap dropped %d values other sessions asked this one to cover", dropped)
	}
	return values, dropped
}

// scrubNeedlesLocked prepares this session's live values for text redaction:
// the same values the panes get, prepared by the same rule in secrets, so text
// redacted here is redacted exactly as the pane's screen redacts it and a
// replacement keeps every byte length the box caps and the ask cost measure.
// The foreign values a sibling asked this session to cover are left out: they
// belong to a sibling session, and the box and the ask store hold text an
// agent or the operator put there. The caller holds s.mu.
func (s *server) scrubNeedlesLocked() [][]byte {
	values, _, _ := s.secretValuesLocked()
	return secrets.Needles(values)
}
