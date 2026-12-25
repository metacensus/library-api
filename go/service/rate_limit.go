package service

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
)

// Rate is at most Max hits per Window.
type Rate struct {
	Max    int
	Window time.Duration
}

// RateLimits sets the rates CreateLoginChallenge, Login, SignUp, the
// device-link routes and SendRunChatMessage are held to. A Rate left zero takes its default; Disabled
// turns the limits off, for a deployment that limits at its edge or a test that signs in repeatedly.
type RateLimits struct {
	Disabled bool

	// LoginPerIP counts every CreateLoginChallenge and Login attempt per
	// address. Default 40 a minute: a login takes one of each.
	LoginPerIP Rate
	// SignUpPerIP counts every SignUp attempt per address. Default 60 an hour, so a seed loading a few dozen users from one address fits.
	SignUpPerIP Rate
	// SignUpPerEmail counts every SignUp attempt per email. Default 5 an hour.
	SignUpPerEmail Rate

	// DeviceLinkPerIP counts every CreateDeviceLink per address. Default 10 an
	// hour.
	DeviceLinkPerIP Rate
	// DeviceLinkPerLink counts every GetDeviceLink per link. Default 120 a
	// minute: a device polls once a second.
	DeviceLinkPerLink Rate
	// DeviceLinkPossessionPerLink counts every CreateDeviceLinkPossession per
	// link. Default 10 a minute.
	DeviceLinkPossessionPerLink Rate
	// DeviceLinkClaimPerIP counts every CreateDeviceLinkClaim per address.
	// Default 30 an hour.
	DeviceLinkClaimPerIP Rate
	// LookupMissPerUser counts every LookupDeviceLink that finds nothing per
	// account, and refuses every lookup once it is spent. Default 10 an hour.
	LookupMissPerUser Rate
	// LookupPerIP counts every LookupDeviceLink per address. Default 30 an
	// hour.
	LookupPerIP Rate

	// RunChatPerUser counts every SendRunChatMessage that passes the route's
	// other checks per member. Default 60 an hour.
	RunChatPerUser Rate

	// TrustedProxyHops is how many proxies in front append to
	// X-Forwarded-For. The caller's address is the entry that many from the
	// right; 0 ignores the header and keys on the connection's address, which
	// behind a proxy is the proxy's. Consumers fill it from TRUSTED_PROXY_HOPS.
	TrustedProxyHops int
}

// defaultRates are the rates a zero RateLimits takes.
var defaultRates = RateLimits{
	LoginPerIP:     Rate{40, time.Minute},
	SignUpPerIP:    Rate{60, time.Hour},
	SignUpPerEmail: Rate{5, time.Hour},

	DeviceLinkPerIP:             Rate{10, time.Hour},
	DeviceLinkPerLink:           Rate{120, time.Minute},
	DeviceLinkPossessionPerLink: Rate{10, time.Minute},
	DeviceLinkClaimPerIP:        Rate{30, time.Hour},
	LookupMissPerUser:           Rate{10, time.Hour},
	LookupPerIP:                 Rate{30, time.Hour},

	RunChatPerUser: Rate{60, time.Hour},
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

// failingOpen sets l to let new keys through when its map is full; nil stays nil.
func failingOpen(l *limiter) *limiter {
	if l != nil {
		l.failOpen = true
	}
	return l
}

// maxKeys bounds a limiter's map, so keys an attacker invents cannot grow it
// without limit; at the bound a key not already counted is refused, unless the limiter fails open.
const maxKeys = 100_000

// limiter counts hits per key in fixed windows. Counters live in memory, so a
// restart resets them and they are exact only while one replica serves.
type limiter struct {
	Rate
	now func() time.Time

	mu        sync.Mutex
	windows   map[string]*window
	nextSweep time.Time

	lastFullSweep time.Time

	// failOpen counts nothing, and refuses nothing, for a new key once the map
	// is full of live ones: the email limiter, whose per-address limit still
	// applies, so an attacker's invented emails cannot lock real ones out.
	failOpen bool
	lastWarn time.Time
}

type window struct {
	ends time.Time
	hits int
}

func newLimiter(r Rate, now func() time.Time) *limiter {
	return &limiter{Rate: r, now: now, windows: map[string]*window{}}
}

// take counts a hit on key, or refuses it if key is at its rate or the map is
// full of other live keys (a failOpen limiter lets the new key through). A nil
// limiter refuses nothing.
func (l *limiter) take(key string) *server.Error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w := l.windows[key]
	if w == nil || !now.Before(w.ends) {
		if w == nil && len(l.windows) >= maxKeys {
			l.sweep(now)
			if len(l.windows) >= maxKeys {
				if l.failOpen {
					if !now.Before(l.lastWarn.Add(time.Minute)) {
						l.lastWarn = now
						slog.Warn("rate limiter full of live keys; letting new keys through", "keys", len(l.windows), "window", l.Window)
					}
					return nil
				}
				return rateLimited(l.Window)
			}
		}
		w = &window{ends: now.Add(l.Window)}
		l.windows[key] = w
		if !now.Before(l.nextSweep) {
			l.sweep(now)
			l.nextSweep = now.Add(l.Window)
		}
	}
	if w.hits >= l.Max {
		return rateLimited(w.ends.Sub(now))
	}
	w.hits++
	return nil
}

// give returns a hit take counted on key, while its window is live: the
// caller counted ahead of the work and the work turned out to be free.
func (l *limiter) give(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.windows[key]; w != nil && l.now().Before(w.ends) && w.hits > 0 {
		w.hits--
	}
}

// sweep drops the windows that have ended, at most once a second, so a full
// map under attack does not cost a pass per request.
func (l *limiter) sweep(now time.Time) {
	if now.Before(l.lastFullSweep.Add(time.Second)) {
		return
	}
	l.lastFullSweep = now
	for k, w := range l.windows {
		if !now.Before(w.ends) {
			delete(l.windows, k)
		}
	}
}

// emailKey is what the email limiter counts under: a digest of the lowercased
// email, so the map holds 32 bytes however long the email posted.
func emailKey(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(email)))
	return string(sum[:])
}

// rateLimited is the refusal, the same whichever key ran out, so it reveals
// nothing about an email.
func rateLimited(retry time.Duration) *server.Error {
	secs := int((retry + time.Second - 1) / time.Second)
	return &server.Error{
		Status:  http.StatusTooManyRequests,
		Code:    routes.CodeRateLimited,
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

// takeIP counts a hit on the caller's address, an IPv6 one by its /64, which
// a single host rotates freely. A request served outside Register carries
// none, and an address limit does not apply to it: SignUp is still limited by
// email, and the device-link routes by link or account.
func takeIP(ctx context.Context, l *limiter) *server.Error {
	ip, _ := ctx.Value(clientIPKey{}).(string)
	if ip == "" {
		return nil
	}
	if addr, err := netip.ParseAddr(ip); err == nil && addr.Is6() && !addr.Is4In6() {
		if p, err := addr.Prefix(64); err == nil {
			ip = p.String()
		}
	}
	return l.take(ip)
}
