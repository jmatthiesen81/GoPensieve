// Package apperr defines validation errors that carry a translation key, so
// that the web interface can show them in the user's language (docs/en/web.md)
// while MCP clients receive the English message.
package apperr

import "errors"

// ErrInvalid is the INVALID_INPUT error class.
var ErrInvalid = errors.New("INVALID_INPUT")

// UserError is an invalid input with a translation key "error.<Key>".
type UserError struct {
	Key string
	Msg string
}

func (e *UserError) Error() string { return "INVALID_INPUT: " + e.Msg }

// Is makes errors.Is(err, ErrInvalid) true.
func (e *UserError) Is(target error) bool { return target == ErrInvalid }

// New creates a user error.
func New(key, msg string) error { return &UserError{Key: key, Msg: msg} }

// Key returns the translation key of err, or "" if it has none.
func Key(err error) string {
	var ue *UserError
	if errors.As(err, &ue) {
		return ue.Key
	}
	return ""
}
