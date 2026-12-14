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

// Rate is at most Max hits per Window.
type Rate struct {
	Max    int
	Window time.Duration
}

// RateLimits sets the rates Login and SignUp are held to. A Rate left zero
// takes its default; Disabled turns the limits off, for a deployment that
// limits at its edge or a test that signs in repeatedly.
type RateLimits struct {
	Disabled bool

	// LoginPerIP counts every Login attempt per address. Default 20 a minute.
	LoginPerIP Rate
	// LoginFailsPerEmail counts only failed Logins per email. Default 10 in 15
	// minutes.
	LoginFailsPerEmail Rate
	// SignUpPerIP counts every SignUp attempt per address. Default 10 an hour.
	SignUpPerIP Rate
	// SignUpPerEmail counts every SignUp attempt per email. Default 5 an hour.
	SignUpPerEmail Rate

	// TrustedProxyHops is how many proxies in front append to
	// X-Forwarded-For. The caller's address is the entry that many from the
	// right; 0 ignores the header and keys on the connection's address, which
	// behind a proxy is the proxy's. Consumers fill it from TRUSTED_PROXY_HOPS.
	TrustedProxyHops int
}

// defaultRates are the rates a zero RateLimits takes.
var defaultRates = RateLimits{
	LoginPerIP:         Rate{20, time.Minute},
	LoginFailsPerEmail: Rate{10, 15 * time.Minute},
	SignUpPerIP:        Rate{10, time.Hour},
	SignUpPerEmail:     Rate{5, time.Hour},
}

// limiterFor is r, or def where r is zero; nil when limits are disabled.
func (c RateLimits) limiterFor(r, def Rate, now func() time.Time) *limiter {
	if c.Disabled {
		return nil
	}
	if r.Max <= 0 || r.Window <= 0 {
		r = def
	}
	return newLimiter(r, now)
}

// limiter counts hits per key in fixed windows. Counters live in memory, so a
// restart resets them and they are exact only while one replica serves.
type limiter struct {
	Rate
	now func() time.Time

	mu        sync.Mutex
	windows   map[string]*window
	nextPrune time.Time
}

type window struct {
	ends time.Time
	hits int
}

func newLimiter(r Rate, now func() time.Time) *limiter {
	return &limiter{Rate: r, now: now, windows: map[string]*window{}}
}

// take counts a hit on key, or refuses it if key is at its rate. A nil limiter
// refuses nothing.
func (l *limiter) take(key string) *server.Error {
	if l == nil {
		return nil
	}
	return l.check(key, true)
}

// refund gives back a hit take counted on key.
func (l *limiter) refund(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.windows[key]; w != nil && w.hits > 0 && l.now().Before(w.ends) {
		w.hits--
	}
}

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
		l.nextPrune = now.Add(l.Window)
	}
	w := l.windows[key]
	if w == nil || !now.Before(w.ends) {
		if !count {
			return nil
		}
		w = &window{ends: now.Add(l.Window)}
		l.windows[key] = w
	}
	if w.hits >= l.Max {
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

// withClientIP puts the caller's address in the request context: with hops
// trusted proxies in front, the X-Forwarded-For entry hops from the right,
// which a proxy appended and a client could not write; otherwise the host of
// RemoteAddr.
func withClientIP(hops int, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := r.RemoteAddr
		if host, _, err := net.SplitHostPort(ip); err == nil {
			ip = host
		}
		if hops > 0 {
			var entries []string
			for _, line := range r.Header.Values("X-Forwarded-For") {
				for _, e := range strings.Split(line, ",") {
					if e = strings.TrimSpace(e); e != "" {
						entries = append(entries, e)
					}
				}
			}
			if i := len(entries) - hops; i >= 0 {
				ip = entries[i]
			}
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
