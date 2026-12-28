package server

import (
	"fmt"
	"net/http"
	"runtime/debug"

	"github.com/metacensus/library-api/go/server/routes"
)

// Recover answers a panic in next as the contract's 500, a Failure body,
// where kit.Handler's own recovery knows no contract. The panic and its
// stack are the cause kit.WriteError logs, under the request's id. A panic
// after the response began, and http.ErrAbortHandler, panic on, for
// kit.Handler to log.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		begun := &begunWriter{ResponseWriter: w}
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			if p == http.ErrAbortHandler || begun.begun {
				panic(p)
			}
			writeError(w, r, &Error{Status: http.StatusInternalServerError, Code: routes.CodeInternal,
				Message: "internal error", Err: fmt.Errorf("panic: %v\n%s", p, debug.Stack())})
		}()
		next.ServeHTTP(begun, r)
	})
}

// begunWriter notes whether a response has begun.
type begunWriter struct {
	http.ResponseWriter
	begun bool
}

func (b *begunWriter) WriteHeader(status int) {
	b.begun = true
	b.ResponseWriter.WriteHeader(status)
}

func (b *begunWriter) Write(p []byte) (int, error) {
	b.begun = true
	return b.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the writer beneath.
func (b *begunWriter) Unwrap() http.ResponseWriter { return b.ResponseWriter }
