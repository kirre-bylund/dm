package server

import (
	"errors"
	"log"
	"net/http"

	"dm/internal/webui"
)

// webInfoReply is the web-info answer: whether the daemon holds a listener
// right now, the link and address it bound when it does, and the bind failure
// when it tried and failed. The answer describes the listener, not the config
// file: a reload may flip web-auto after startWeb ran, and a client that read
// the flag would print a URL nothing serves, or bind a port the daemon holds.
type webInfoReply struct {
	Auto  bool   `json:"auto"`
	URL   string `json:"url"`
	Addr  string `json:"addr"`
	Error string `json:"error"`
}

// startWeb binds the always-on web listener when the config asks for it. The
// listener belongs to the daemon, so the URL outlives every detach and a
// `dm web` in a pane reads it from web-info instead of binding a second one on
// the same address. A failed bind is kept and logged, never fatal: the session
// runs without its page.
func (s *server) startWeb(root string) {
	s.mu.Lock()
	cfg := s.cfg
	// The root is remembered so a restart rebinds the same state tree: the
	// session's web.token lives under it.
	s.root = root
	s.mu.Unlock()
	if !cfg.WebAuto() {
		return
	}
	// A pinned config token wins, the way `dm web --token` does. Without one
	// the session's web.token file decides, so the URL survives a restart.
	token := ""
	if cfg.WebTokenSet() {
		token = cfg.WebToken()
	}
	s.bindWeb(cfg.WebAddr(), token)
}

// bindWeb binds the daemon's listener at addr with token and remembers it with
// its URL, or remembers the failure and logs it. An empty token keeps the
// session's web.token, the way `dm web` does. The caller closes any listener
// this one replaces.
func (s *server) bindWeb(addr, token string) {
	s.mu.Lock()
	name, root := s.st.Name, s.root
	s.mu.Unlock()
	srv, err := webui.Listen(webui.Config{
		Addr:    addr,
		Session: name,
		Root:    root,
		Token:   token,
	})
	if err != nil {
		s.mu.Lock()
		s.webErr = err
		s.mu.Unlock()
		log.Printf("web: %v", err)
		return
	}
	s.mu.Lock()
	s.web = srv
	s.webURL = srv.URL()
	s.webErr = nil
	s.mu.Unlock()
	log.Printf("web: %s", srv.URL())
	go func() {
		if err := srv.Serve(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("web: %v", err)
		}
	}()
}

// closeWeb stops the always-on listener and forgets it, so a second call never
// touches a closed server. A server that never bound one costs nothing.
func (s *server) closeWeb() {
	s.mu.Lock()
	srv := s.web
	s.web, s.webURL = nil, ""
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

// webRestart closes the daemon's listener and binds a fresh one, so an operator
// who freed a taken address, rotated the token or turned web-auto on with a
// reload gets the page without restarting the session. An empty addr keeps the
// config's web-addr and an empty token keeps the session's web.token. It
// answers the web-info shape, so the caller prints the new URL or the new
// failure the way it prints a read.
func (s *server) webRestart(addr, token string) webInfoReply {
	if addr == "" {
		s.mu.Lock()
		addr = s.cfg.WebAddr()
		s.mu.Unlock()
	}
	s.closeWeb()
	s.bindWeb(addr, token)
	return s.webInfo()
}

// webInfo reports where the daemon's web listener stands. It is a read: the
// daemon owns the listener, so a client asks rather than guessing from its own
// config copy.
//
// auto is the listener, never the flag. A daemon started with web-auto off and
// reloaded on holds no listener and says so, and one whose listener still
// serves after a reload turned the flag off keeps saying true, because the port
// is taken and `dm web` must not try to bind it. A bind that failed leaves no
// listener either; the error names why.
func (s *server) webInfo() webInfoReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.web == nil {
		out := webInfoReply{}
		if s.webErr != nil {
			out.Error = s.webErr.Error()
		}
		return out
	}
	return webInfoReply{
		Auto: true,
		URL:  s.webURL,
		Addr: s.web.Addr().String(),
	}
}
