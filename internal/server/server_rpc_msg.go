package server

import (
	"errors"

	"dm/internal/box"
	"dm/internal/wire"
)

// reqMsgPost answers the msg-post action.
func (s *server) reqMsgPost(cl *client, m wire.Msg) {
	req, err := box.ParseReq(m.Action, m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	e, err := s.boxPost(req.(*box.PostReq))
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, box.PostReply{Entry: e}, nil)
}

// reqMsgList answers the msg-list action.
func (s *server) reqMsgList(cl *client, m wire.Msg) {
	req, err := box.ParseReq(m.Action, m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	entries, trimmed, err := s.boxList(req.(*box.ListReq))
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, box.ListReply{Entries: entries, Trimmed: trimmed}, nil)
}

// reqMsgClear answers the msg-clear action.
func (s *server) reqMsgClear(cl *client, m wire.Msg) {
	req, err := box.ParseReq(m.Action, m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	cleared, err := s.boxClear(req.(*box.ClearReq))
	s.reply(cl, m, box.ClearReply{Cleared: cleared}, err)
}

// reqMsgWait answers the msg-wait action.
func (s *server) reqMsgWait(cl *client, m wire.Msg) {
	req, err := box.ParseReq(m.Action, m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	e, trimmed, err := s.boxWait(cl, req.(*box.WaitReq))
	s.reply(cl, m, box.WaitReply{Entry: e, Trimmed: trimmed}, err)
}

// reqMsgSub answers the msg-sub action.
func (s *server) reqMsgSub(cl *client, m wire.Msg) {
	req, err := box.ParseReq(m.Action, m.Res)
	if err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	// A stream has no completion reply. A bad request answered above; a
	// stream that ends because its connection went answers nothing.
	if err := s.boxSub(cl, req.(*box.SubReq)); err != nil && !errors.Is(err, errBoxGone) {
		s.reply(cl, m, nil, err)
	}
}

// reqMsgWatchers answers the msg-watchers action.
func (s *server) reqMsgWatchers(cl *client, m wire.Msg) {
	if _, err := box.ParseReq(m.Action, m.Res); err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, box.WatchersReply{Watchers: s.boxWatchers()}, nil)
}

// reqMsgSchema answers the msg-schema action.
func (s *server) reqMsgSchema(cl *client, m wire.Msg) {
	if _, err := box.ParseReq(m.Action, m.Res); err != nil {
		s.reply(cl, m, nil, err)
		return
	}
	s.reply(cl, m, box.SchemaReply{Schema: box.Schema()}, nil)
}
