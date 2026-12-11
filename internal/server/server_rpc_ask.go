package server

import (
	"errors"

	"dm/internal/ask"
	"dm/internal/wire"
)

// reqAskOpen answers the ask-open action.
func (s *server) reqAskOpen(cl *client, m wire.Msg) {
	// The ask store: the questions an agent puts to the reader on a pane. The
	// bodies come from internal/ask, so the CLI and the daemon decode one
	// contract, and every refusal carries a machine-readable code.
	req, err := ask.ParseOpen(m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	id, err := s.askOpen(m.Target, req)
	s.reply(cl, m, ask.OpenReply{ID: id}, err)
}

// reqAskAwait answers the ask-await action.
func (s *server) reqAskAwait(cl *client, m wire.Msg) {
	req, err := ask.ParseAwait(m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	rep, err := s.askAwait(cl, m.Target, req.Wait())
	if errors.Is(err, errAskGone) {
		// The connection went, so there is no one to reply to.
		return
	}
	s.reply(cl, m, rep, err)
}

// reqAskAnswer answers the ask-answer action.
func (s *server) reqAskAnswer(cl *client, m wire.Msg) {
	req, err := ask.ParseAnswer(m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	answer, err := s.askAnswer(m.Target, req)
	s.reply(cl, m, answer, err)
}

// reqAskClose answers the ask-close action.
func (s *server) reqAskClose(cl *client, m wire.Msg) {
	closed, err := s.askClose(m.Target)
	s.reply(cl, m, ask.ClosedReply{Closed: closed}, err)
}

// reqAskList answers the ask-list action.
func (s *server) reqAskList(cl *client, m wire.Msg) {
	s.reply(cl, m, ask.ListReply{Asks: s.askListFor(cl)}, nil)
}

// askListFor is the ask list a client may read: the store's own for every role
// but an agent, and the agent's pane's asks for an agent. An ask carries the
// question text the operator was shown, so a sibling's ask is sibling data.
func (s *server) askListFor(cl *client) []ask.Request {
	asks := s.askList()
	if cl.role != wire.RoleAgent {
		return asks
	}
	out := asks[:0]
	for _, a := range asks {
		if a.Pane == cl.pane {
			out = append(out, a)
		}
	}
	return out
}
