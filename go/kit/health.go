package kit

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Check is one dependency readiness waits on: Ping answers within Timeout,
// or the service is not ready.
type Check struct {
	Name    string
	Timeout time.Duration
	Ping    func(context.Context) error
}

// Health is liveness and readiness. live answers 200 whenever the process
// can answer at all. ready runs every check under its own timeout and
// answers 200, or 503 naming each check that failed, which it logs. The
// caller mounts both, on its own listener and paths. A check without a
// timeout panics here.
func Health(checks ...Check) (live, ready http.Handler) {
	for _, c := range checks {
		if c.Timeout <= 0 {
			panic("kit: check " + c.Name + " has no timeout")
		}
	}
	live = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, "ok")
	})
	ready = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var failed []string
		for _, c := range checks {
			if err := ping(r.Context(), c); err != nil {
				Logger(r.Context()).WarnContext(r.Context(), "not ready", slog.String("check", c.Name), slog.Any("err", err))
				failed = append(failed, c.Name)
			}
		}
		if len(failed) > 0 {
			answer(w, http.StatusServiceUnavailable, "not ready: "+strings.Join(failed, ", "))
			return
		}
		answer(w, http.StatusOK, "ok")
	})
	return live, ready
}

func ping(ctx context.Context, c Check) error {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	return c.Ping(ctx)
}

func answer(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(text + "\n"))
}
