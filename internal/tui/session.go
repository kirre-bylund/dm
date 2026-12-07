package tui

// ErrNoSession is what a view returns when it was built without the session the
// router should have handed it. A test that only draws a frame needs none.
var ErrNoSession = errNoSession{}

type errNoSession struct{}

func (errNoSession) Error() string { return "no session was handed to the view" }
