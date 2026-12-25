package web

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/input"
	"github.com/bwees/gusset/internal/requestid"
)

const problemJSON = "application/problem+json"

// Problem is the JSON of each error (RFC 9457).
type Problem struct {
	Status    int            `json:"status"`
	Title     string         `json:"title"`
	Code      string         `json:"code" doc:"Stable text for programs"`
	Detail    string         `json:"detail,omitempty" doc:"Text for a person"`
	RequestID string         `json:"requestId"`
	Errors    []apperr.Field `json:"errors,omitempty" doc:"Wrong fields of the input"`
}

func (p *Problem) Error() string { return p.Code }

func (p *Problem) with(format string, args ...any) *Problem {
	c := *p
	c.Detail = fmt.Sprintf(format, args...)
	return &c
}

// log writes err if it has text that the client does not get.
func (p *Problem) log(ctx context.Context, message string, err error, attrs ...any) {
	level := slog.LevelError
	if p.Status != http.StatusInternalServerError && p.Code != errTimeout.Code {
		expected, ok := errors.AsType[*apperr.Error](err)
		if !ok || err.Error() == expected.Error() {
			return
		}
		level = slog.LevelInfo // the application expects this error
	}
	slog.Log(ctx, level, message, append(attrs, "error", err)...)
}

var (
	errInvalidJSON = &Problem{Status: http.StatusBadRequest, Code: "invalid_json"}
	errNoRoute     = &Problem{Status: http.StatusNotFound, Code: "route_not_found"}
	errMethod      = &Problem{Status: http.StatusMethodNotAllowed, Code: "method_not_allowed"}
	errBodySize    = &Problem{Status: http.StatusRequestEntityTooLarge, Code: "body_too_large"}
	errMediaType   = &Problem{Status: http.StatusUnsupportedMediaType, Code: "unsupported_media_type"}
	errInternal    = &Problem{Status: http.StatusInternalServerError, Code: "internal", Detail: "something went wrong on the server"}
	errTimeout     = &Problem{Status: http.StatusServiceUnavailable, Code: "timeout", Detail: "the server needed too much time"}
)

var statusByKind = map[apperr.Kind]int{
	apperr.KindInvalid:         http.StatusUnprocessableEntity,
	apperr.KindUnauthorized:    http.StatusUnauthorized,
	apperr.KindForbidden:       http.StatusForbidden,
	apperr.KindNotFound:        http.StatusNotFound,
	apperr.KindConflict:        http.StatusConflict,
	apperr.KindGone:            http.StatusGone,
	apperr.KindTooLarge:        http.StatusRequestEntityTooLarge,
	apperr.KindTooManyRequests: http.StatusTooManyRequests,
	apperr.KindUnavailable:     http.StatusServiceUnavailable,
}

// ProblemOf turns err into the error for a client, and hides an error that is not for it. It is for an http.Handler in
// Router.Handle that writes errors in its own form. Write err to the log yourself, because the result does not have its hidden
// text. WriteError does both, in the usual form.
func ProblemOf(ctx context.Context, err error) Problem {
	p := *errInternal
	if expected, ok := errors.AsType[*apperr.Error](err); ok && statusByKind[expected.Kind] != 0 {
		p = Problem{Status: statusByKind[expected.Kind], Code: expected.StableCode(), Detail: expected.Message, Errors: expected.Fields}
	} else if own, ok := errors.AsType[*Problem](err); ok {
		p = *own
	} else if size, ok := errors.AsType[*http.MaxBytesError](err); ok {
		p = *errBodySize.with("the body has more than %d bytes", size.Limit)
	} else if kind, ok := errors.AsType[*input.ContentTypeError](err); ok {
		p = *errMediaType.with("%s", kind.Error())
	} else if errors.Is(err, input.ErrJSON) {
		p = *errInvalidJSON.with("%s", input.ErrJSON.Error())
	} else if errors.Is(err, context.DeadlineExceeded) {
		p = *errTimeout
	}
	p.Title, p.RequestID = http.StatusText(p.Status), requestid.From(ctx)
	return p
}

// WriteError writes err as a route does. It is for an http.Handler in Router.Handle.
func WriteError(w http.ResponseWriter, r *http.Request, err error) { fail(w, r, err) }

// fail writes err. Text that is not for the client goes only to the log.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(r.Context().Err(), context.Canceled) && errors.Is(err, context.Canceled) {
		return // the client went away
	}
	p := ProblemOf(r.Context(), err)
	p.log(r.Context(), "request failed", err, "method", r.Method, routeAttr(r))
	if expected, ok := errors.AsType[*apperr.Error](err); ok && expected.RetryAfter > 0 {
		w.Header().Set(retryAfterHeader, strconv.Itoa(int(math.Ceil(expected.RetryAfter.Seconds()))))
	}
	if p.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	body, _ := json.Marshal(p)
	w.Header().Set("Content-Type", problemJSON)
	w.WriteHeader(p.Status)
	_, _ = w.Write(body)
}
