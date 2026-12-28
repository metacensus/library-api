package server

import (
	"fmt"
	"net/http"
	"runtime/debug"

	"github.com/metacensus/library-api/go/server/routes"
)

// Recover answers a panic in next as the contract's 500, a Failure body,
// where kit.Handler's own recovery knows no contract. The panic and its
// stack are the cause kit.WriteError logs, under the request's id.
// http.ErrAbortHandler panics on.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			if p == http.ErrAbortHandler {
				panic(p)
			}
			writeError(w, r, &Error{Status: http.StatusInternalServerError, Code: routes.CodeInternal,
				Message: "internal error", Err: fmt.Errorf("panic: %v\n%s", p, debug.Stack())})
		}()
		next.ServeHTTP(w, r)
	})
}
