package server

import (
	"fmt"
	"net/http"

	"github.com/metacensus/library-api/go/server/routes"
)

// Error is what a handler returns to choose the response status. Message is
// what the client sees; Err, if set, is for server logs only. Header, if set,
// is written with the response, as a 429's Retry-After is.
//
// Status outside 100..599 (including the zero value) is written as a 500, so
// a handler that mis-fills this answers badly rather than taking the
// connection down.
type Error struct {
	Status  int
	Code    routes.Code
	Message string
	Header  http.Header
	Err     error
}

func (e *Error) status() int {
	if e.Status < 100 || e.Status > 599 {
		return http.StatusInternalServerError
	}
	return e.Status
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%d %s: %s: %v", e.Status, e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Err }

// Errorf builds an *Error with a formatted message.
func Errorf(status int, code routes.Code, format string, args ...any) *Error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

func errNotImplemented(rpc string) error {
	return Errorf(http.StatusNotImplemented, routes.CodeUnimplemented, "%s is not implemented", rpc)
}
