// Package kit is what every Go service shares over HTTP: one logger, the
// request id, the access log and panic recovery, liveness and readiness, the
// one write of an error response, an outbound client with a timeout, and
// bounded reads. Subpackages such as env, which reads a worker's environment,
// hold what workers share besides. It knows no contract and imports only the standard
// library.
package kit

import (
	"context"
	"io"
	"log/slog"
	"os"
)

// NewLogger is a JSON logger on w that adds request_id, from the context, to
// every record logged through a *Context method.
func NewLogger(w io.Writer) *slog.Logger {
	return slog.New(requestIDHandler{slog.NewJSONHandler(w, nil)})
}

type requestIDHandler struct{ slog.Handler }

func (h requestIDHandler) Handle(ctx context.Context, rec slog.Record) error {
	if id := RequestID(ctx); id != "" && !hasRequestID(rec) {
		rec.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, rec)
}

func (h requestIDHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestIDHandler{h.Handler.WithAttrs(attrs)}
}

func (h requestIDHandler) WithGroup(name string) slog.Handler {
	return requestIDHandler{h.Handler.WithGroup(name)}
}

// hasRequestID reports whether rec names its request_id already, as the
// access line does.
func hasRequestID(rec slog.Record) bool {
	found := false
	rec.Attrs(func(a slog.Attr) bool {
		found = a.Key == "request_id"
		return !found
	})
	return found
}

type loggerKey struct{}

// Logger is the logger Handler put on ctx, or NewLogger(os.Stderr) when ctx
// came through no Handler.
func Logger(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok {
		return l
	}
	return NewLogger(os.Stderr)
}

func withLogger(ctx context.Context, l *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, l)
}
