package service

import (
	"context"
	"crypto/sha256"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/metacensus/library-api/go/kit"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
)

// Rate is at most Max hits per Window.
type Rate struct {
	Max    int
	Window time.Duration
}

// RateLimits sets the rates CreateLoginChallenge, Login, SignUp, the
// device-link and key-request routes and SendRunChatMessage are held to. A Rate left zero takes its default; Disabled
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

	// KeyRequestPerIP counts every CreateKeyRequest per address. Default 10 an
	// hour.
	KeyRequestPerIP Rate
	// KeyRequestPerRequest counts every GetKeyRequest per request id. Default
	// 120 a minute: the signed-in browser polls every 2 seconds.
	KeyRequestPerRequest Rate
	// KeyRequestSessionPerRequest counts every CreateKeyRequestSession per
	// request id. Default 10 a minute.
	KeyRequestSessionPerRequest Rate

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

	KeyRequestPerIP:             Rate{10, time.Hour},
	KeyRequestPerRequest:        Rate{120, time.Minute},
	KeyRequestSessionPerRequest: Rate{10, time.Minute},

	RunChatPerUser: Rate{60, time.Hour},
}

// Counters counts hits per key in fixed windows, for the rate limits;
// go/service/counterstest checks an implementation against these promises. An
// error is neither an allowed hit nor a refused one: the store could not
// answer.
//
// Take counts a hit on key and allows it while key has had fewer than r.Max
// hits in its window. A key's first hit opens its window, r.Window long from
// that instant, and a hit at or after the window's end opens a new one. Once
// key has r.Max hits, Take refuses every further hit until its window ends,
// counting none, with retryAfter the time from now to that end. Keys are
// counted apart.
//
// Give returns one hit Take counted on key while its window is live. A key
// with no hits, or whose window has ended, is left as it is.
type Counters interface {
	Take(ctx context.Context, key string, r Rate) (allowed bool, retryAfter time.Duration, err error)
	Give(ctx context.Context, key string) error
}

// limiterFor is r, or def where r is zero, counted in shared under name when
// shared is set; nil when limits are disabled.
func (c RateLimits) limiterFor(name string, r, def Rate, now func() time.Time, shared Counters) *limiter {
	if c.Disabled {
		return nil
	}
	if r.Max <= 0 || r.Window <= 0 {
		r = def
	}
	l := newLimiter(r, now)
	l.name, l.shared = name, shared
	return l
}

// failingOpen sets l to let new keys through when its memory is full; nil
// stays nil.
func failingOpen(l *limiter) *limiter {
	if l != nil {
		l.memory.failOpen = true
	}
	return l
}

// maxKeys bounds a MemoryCounters' map, so keys an attacker invents cannot grow
// it without limit; at the bound a key not already counted is refused, unless
// it fails open.
const maxKeys = 100_000

// limiter holds one Rate over the service's shared Counters, and over this
// process's memory without one or while it errors.
type limiter struct {
	Rate
	name   string   // the prefix of its keys in shared
	shared Counters // nil counts in memory alone
	memory *MemoryCounters

	fallbacks atomic.Uint64 // takes counted in memory because shared errored
	lastWarn  atomic.Int64  // when shared's error was last logged, in Unix nanoseconds
}

func newLimiter(r Rate, now func() time.Time) *limiter {
	return &limiter{Rate: r, memory: NewMemoryCounters(now)}
}

// take counts a hit on key, or refuses it if key is at its rate. A nil limiter
// refuses nothing. A hit shared cannot count is counted in memory, and is a
// fallback unless ctx has ended.
func (l *limiter) take(ctx context.Context, key string) *server.Error {
	if l == nil {
		return nil
	}
	if l.shared != nil {
		allowed, retry, err := l.shared.Take(ctx, l.name+":"+key, l.Rate)
		if err == nil {
			return refusal(allowed, retry)
		}
		if ctx.Err() == nil {
			l.fallbacks.Add(1)
			l.warn(ctx, "rate counters unavailable; counting in this process", err)
		}
	}
	allowed, retry, _ := l.memory.Take(ctx, key, l.Rate)
	return refusal(allowed, retry)
}

// give returns a hit take counted on key, while its window is live: the
// caller counted ahead of the work and the work turned out to be free. While
// shared errors it gives the hit back in memory, which holds it only if take
// counted it there.
func (l *limiter) give(ctx context.Context, key string) {
	if l == nil {
		return
	}
	if l.shared != nil {
		err := l.shared.Give(ctx, l.name+":"+key)
		if err == nil {
			return
		}
		if ctx.Err() == nil {
			l.warn(ctx, "rate counters unavailable; giving back in this process", err)
		}
	}
	_ = l.memory.Give(ctx, key)
}

// warn logs msg for shared's err, with the fallbacks so far, at most once a
// minute, through the request's logger.
func (l *limiter) warn(ctx context.Context, msg string, err error) {
	now := l.memory.now().UnixNano()
	if last := l.lastWarn.Load(); now-last >= int64(time.Minute) && l.lastWarn.CompareAndSwap(last, now) {
		kit.Logger(ctx).WarnContext(ctx, msg, "limiter", l.name, "fallbacks", l.fallbacks.Load(), "err", err)
	}
}

func refusal(allowed bool, retry time.Duration) *server.Error {
	if allowed {
		return nil
	}
	return rateLimited(retry)
}

// MemoryCounters is the in-memory, one-process Counters: a restart resets it,
// and it is exact only while one replica serves. It holds a bounded number of
// live keys, and past them refuses a key it is not already counting.
//
// The zero value is not ready; use NewMemoryCounters.
type MemoryCounters struct {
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

// NewMemoryCounters returns a ready MemoryCounters on the clock now.
func NewMemoryCounters(now func() time.Time) *MemoryCounters {
	return &MemoryCounters{now: now, windows: map[string]*window{}}
}

// Take is Counters.Take in this process. At maxKeys live keys it refuses a new
// key for a whole window, or, failing open, serves it uncounted. It never
// errors.
func (m *MemoryCounters) Take(ctx context.Context, key string, r Rate) (bool, time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	w := m.windows[key]
	if w == nil || !now.Before(w.ends) {
		if w == nil && len(m.windows) >= maxKeys {
			m.sweep(now)
			if len(m.windows) >= maxKeys {
				if m.failOpen {
					if !now.Before(m.lastWarn.Add(time.Minute)) {
						m.lastWarn = now
						kit.Logger(ctx).WarnContext(ctx, "rate limiter full of live keys; letting new keys through", "keys", len(m.windows), "window", r.Window)
					}
					return true, 0, nil
				}
				return false, r.Window, nil
			}
		}
		w = &window{ends: now.Add(r.Window)}
		m.windows[key] = w
		if !now.Before(m.nextSweep) {
			m.sweep(now)
			m.nextSweep = now.Add(r.Window)
		}
	}
	if w.hits >= r.Max {
		return false, w.ends.Sub(now), nil
	}
	w.hits++
	return true, 0, nil
}

// Give is Counters.Give in this process. It never errors.
func (m *MemoryCounters) Give(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.windows[key]; w != nil && m.now().Before(w.ends) && w.hits > 0 {
		w.hits--
	}
	return nil
}

// sweep drops the windows that have ended, at most once a second, so a full
// map under attack does not cost a pass per request.
func (m *MemoryCounters) sweep(now time.Time) {
	if now.Before(m.lastFullSweep.Add(time.Second)) {
		return
	}
	m.lastFullSweep = now
	for k, w := range m.windows {
		if !now.Before(w.ends) {
			delete(m.windows, k)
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
// a single host rotates freely. A call that bypasses its route's gate, as a
// method called directly does, carries none, and an address limit does not
// apply to it: SignUp is still limited by email, the device-link routes by
// link or account, and the key-request routes but CreateKeyRequest by request
// id.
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
	return l.take(ctx, ip)
}
