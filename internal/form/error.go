package form

import (
	"errors"
	"fmt"
)

// Error is a refusal with a machine-readable code.
type Error struct {
	Code string
	Msg  string
}

// Error renders the refusal as "form: <code>: <msg>". The code sits first after
// the package prefix, so a caller can split it off without a table.
func (e *Error) Error() string { return "form: " + e.Code + ": " + e.Msg }

// Refuse builds a refusal with one code.
func Refuse(code, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// CodeOf returns the code an error carries, or empty for an error that is not a
// refusal.
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// CodeIs reports whether err is a refusal carrying code.
func CodeIs(err error, code string) bool { return CodeOf(err) == code }
