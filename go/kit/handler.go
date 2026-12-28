package kit

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"
)

// Handler is next behind the request id, the access log and panic recovery.
//
// It keeps an inbound RequestIDHeader that matches ^[A-Za-z0-9._-]{1,128}$
// and mints one otherwise, puts it and log on the request's context, and
// echoes it on the response. Once next returns it writes one access line:
// method, route (the pattern the mux matched, never the raw path), status,
// bytes, duration and request_id, at error for a 5xx, warn for a 4xx and
// info otherwise. A panic is a 500 written through WriteError, unless next
// had already begun its response; http.ErrAbortHandler panics on.
func Handler(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		id := r.Header.Get(RequestIDHeader)
		if !validRequestID.MatchString(id) {
			id = newRequestID()
		}
		w.Header().Set(RequestIDHeader, id)
		r = r.WithContext(WithRequestID(withLogger(r.Context(), log), id))
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}

		defer func() {
			p := recover()
			switch {
			case p == nil, p == http.ErrAbortHandler:
			case rec.wrote:
				log.ErrorContext(r.Context(), "panic after the response began",
					slog.Any("panic", p), slog.String("stack", string(debug.Stack())))
			default:
				WriteError(rec, r, http.StatusInternalServerError, "text/plain; charset=utf-8", []byte("internal error\n"),
					fmt.Errorf("panic: %v\n%s", p, debug.Stack()))
			}
			log.LogAttrs(r.Context(), level(rec.status), "access",
				slog.String("method", r.Method),
				slog.String("route", r.Pattern),
				slog.Int("status", rec.status),
				slog.Int("bytes", rec.bytes),
				slog.Duration("duration", time.Since(started)),
				slog.String("request_id", id),
			)
			if p == http.ErrAbortHandler {
				panic(p)
			}
		}()
		next.ServeHTTP(rec, r)
	})
}

func level(status int) slog.Level {
	switch {
	case status >= 500:
		return slog.LevelError
	case status >= 400:
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}

// recorder notes the status and bytes a response wrote.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int
	wrote  bool
}

func (r *recorder) WriteHeader(status int) {
	if !r.wrote {
		r.status, r.wrote = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the writer beneath.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
