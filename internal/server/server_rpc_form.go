package server

import (
	"errors"

	"dm/internal/form"
	"dm/internal/wire"
)

// reqFormOpen answers the form-open action.
func (s *server) reqFormOpen(cl *client, m wire.Msg) {
	// The form store: the forms a caller puts to the reader on a pane, the ask
	// store's sibling. The bodies come from internal/form, so the CLI and the
	// daemon decode one contract, and every refusal carries a machine-readable
	// code.
	req, err := form.ParseOpen(m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	id, err := s.formStore(m.Target, req)
	s.reply(cl, m, form.OpenReply{ID: id}, err)
}

// reqFormAwait answers the form-await action.
func (s *server) reqFormAwait(cl *client, m wire.Msg) {
	req, err := form.ParseAwait(m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	rep, err := s.formAwait(cl, m.Target, req.Wait())
	if errors.Is(err, errFormGone) {
		// The connection went, so there is no one to reply to.
		return
	}
	s.reply(cl, m, rep, err)
}

// reqFormAnswer answers the form-answer action.
func (s *server) reqFormAnswer(cl *client, m wire.Msg) {
	req, err := form.ParseAnswer(m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	answer, err := s.formAnswer(m.Target, req)
	s.reply(cl, m, answer, err)
}

// reqFormClose answers the form-close action.
func (s *server) reqFormClose(cl *client, m wire.Msg) {
	closed, err := s.formClose(m.Target)
	s.reply(cl, m, form.ClosedReply{Closed: closed}, err)
}

// reqFormList answers the form-list action.
func (s *server) reqFormList(cl *client, m wire.Msg) {
	s.reply(cl, m, form.ListReply{Forms: s.formList()}, nil)
}
