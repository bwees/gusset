// Package apperr has the errors that a client can see. A service or a repository returns them, and web writes them.
package apperr

import (
	"cmp"
	"fmt"
	"time"
)

// Kind is the class of an error. It decides the HTTP status, and its text is the default code.
type Kind string

const (
	KindInvalid         Kind = "invalid"
	KindUnauthorized    Kind = "unauthorized"
	KindForbidden       Kind = "forbidden"
	KindNotFound        Kind = "not_found"
	KindConflict        Kind = "conflict"
	KindGone            Kind = "gone"
	KindTooLarge        Kind = "too_large"
	KindTooManyRequests Kind = "too_many_requests"
	KindUnavailable     Kind = "unavailable"
)

// Field is a wrong value in the input.
type Field struct {
	Field   string `json:"field" doc:"Name of the JSON field or parameter, such as members[0].userId"`
	Message string `json:"message"`
}

// Error is an expected failure. The client sees all of it, so it must not contain internal text.
type Error struct {
	Kind Kind
	// Code replaces the default code of the Kind. Clients compare it, so it never changes.
	Code    string
	Message string
	Fields  []Field
	// RetryAfter tells the client when to try again.
	RetryAfter time.Duration
}

// New makes an error with a code of the application. Keep it in a variable, so that a caller can use errors.Is.
func New(kind Kind, code, message string) *Error {
	return &Error{Kind: kind, Code: code, Message: message}
}

// With returns the same error with a different message.
func (e *Error) With(format string, args ...any) *Error {
	c := *e
	c.Message = fmt.Sprintf(format, args...)
	return &c
}

func (e *Error) Error() string { return cmp.Or(e.Message, e.StableCode()) }

func (e *Error) StableCode() string { return cmp.Or(e.Code, string(e.Kind)) }

// Is compares codes. An error without its own code, such as ErrNotFound, matches each error of its Kind.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && (t.StableCode() == e.StableCode() || t.Kind == e.Kind && t.StableCode() == string(t.Kind))
}

var (
	ErrInvalid         = &Error{Kind: KindInvalid}
	ErrUnauthorized    = &Error{Kind: KindUnauthorized}
	ErrForbidden       = &Error{Kind: KindForbidden}
	ErrNotFound        = &Error{Kind: KindNotFound}
	ErrConflict        = &Error{Kind: KindConflict}
	ErrGone            = &Error{Kind: KindGone}
	ErrTooLarge        = &Error{Kind: KindTooLarge}
	ErrTooManyRequests = &Error{Kind: KindTooManyRequests}
	ErrUnavailable     = &Error{Kind: KindUnavailable}
)

func Invalid(format string, args ...any) error      { return ErrInvalid.With(format, args...) }
func Unauthorized(format string, args ...any) error { return ErrUnauthorized.With(format, args...) }
func Forbidden(format string, args ...any) error    { return ErrForbidden.With(format, args...) }
func NotFound(format string, args ...any) error     { return ErrNotFound.With(format, args...) }
func Conflict(format string, args ...any) error     { return ErrConflict.With(format, args...) }
func Gone(format string, args ...any) error         { return ErrGone.With(format, args...) }
func TooLarge(format string, args ...any) error     { return ErrTooLarge.With(format, args...) }
func Unavailable(format string, args ...any) error  { return ErrUnavailable.With(format, args...) }

// InvalidField is Invalid for one field of the input.
func InvalidField(field, format string, args ...any) error {
	e := ErrInvalid.With("the input is not valid")
	e.Fields = []Field{{Field: field, Message: fmt.Sprintf(format, args...)}}
	return e
}
