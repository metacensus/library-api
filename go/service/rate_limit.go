package service

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metacensus/library-api/go/server"
)

// The rates Login and SignUp are held to: proposed by #200, pending Jacob's
// confirmation, so a change is an edit here.
var (
	loginPerIP         = rate{20, time.Minute}
	loginFailsPerEmail = rate{10, 15 * time.Minute} // failures only, per email
	signUpPerIP        = rate{10, time.Hour}
	signUpPerEmail     = rate{5, time.Hour}
)

type rate struct {
	max    int
	window time.Duration
}

// limiter counts hits per key in fixed windows. Counters live in memory, so a
// restart resets them and they are exact only while one replica serves.
type limiter struct {
	rate
	now func() time.Time

	mu        sync.Mutex
	windows   map[string]*window
	nextPrune time.Time
}

type window struct {
	ends time.Time
	hits int
}

func newLimiter(r rate, now func() time.Time) *limiter {
	return &limiter{rate: r, now: now, windows: map[string]*window{}}
}

// take counts a hit on key, or refuses it if key is at its rate.
func (l *limiter) take(key string) *server.Error { return l.check(key, true) }

// wait refuses if key is at its rate, without counting a hit.
func (l *limiter) wait(key string) *server.Error { return l.check(key, false) }

func (l *limiter) check(key string, count bool) *server.Error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !now.Before(l.nextPrune) {
		for k, w := range l.windows {
			if !now.Before(w.ends) {
				delete(l.windows, k)
			}
		}
		l.nextPrune = now.Add(l.window)
	}
	w := l.windows[key]
	if w == nil || !now.Before(w.ends) {
		if !count {
			return nil
		}
		w = &window{ends: now.Add(l.window)}
		l.windows[key] = w
	}
	if w.hits >= l.max {
		return rateLimited(w.ends.Sub(now))
	}
	if count {
		w.hits++
	}
	return nil
}

// rateLimited is the refusal, the same whichever key ran out, so it reveals
// nothing about an email.
func rateLimited(retry time.Duration) *server.Error {
	secs := int((retry + time.Second - 1) / time.Second)
	return &server.Error{
		Status:  http.StatusTooManyRequests,
		Code:    "rate_limited",
		Message: "too many attempts; retry later",
		Header:  http.Header{"Retry-After": {strconv.Itoa(secs)}},
	}
}

type clientIPKey struct{}

// withClientIP puts the caller's address in the request context: the rightmost
// X-Forwarded-For entry, which the edge appended, never one the client wrote;
// otherwise the host of RemoteAddr.
func withClientIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := r.RemoteAddr
		if host, _, err := net.SplitHostPort(ip); err == nil {
			ip = host
		}
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			last := xff[len(xff)-1]
			ip = strings.TrimSpace(last[strings.LastIndex(last, ",")+1:])
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientIPKey{}, ip)))
	})
}

// takeIP counts a hit on the caller's address. A request served outside
// Serve carries none, and is limited by email alone.
func takeIP(ctx context.Context, l *limiter) *server.Error {
	ip, _ := ctx.Value(clientIPKey{}).(string)
	if ip == "" {
		return nil
	}
	return l.take(ip)
}
