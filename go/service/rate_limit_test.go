package service

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	contract "github.com/metacensus/library-api/go/contract"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
)

// limitedServer serves the whole handler, client-address middleware included,
// on a clock the test moves.
func limitedServer(t *testing.T) (http.Handler, *time.Time) {
	t.Helper()
	return limitedServerWith(t, RateLimits{TrustedProxyHops: 1})
}

func limitedServerWith(t *testing.T, limits RateLimits) (http.Handler, *time.Time) {
	t.Helper()
	now := time.Unix(1_700_000_000, 0).UTC()
	h := newInMemory(Config{Store: memstore.New(nil), Now: func() time.Time { return now }, RateLimits: limits})
	return h.handler(slog.New(slog.DiscardHandler)), &now
}

// from sends body to path as the edge would forward it from ip.
func from(t *testing.T, mux http.Handler, ip, path string, body proto.Message) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := contract.Marshal(body)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	r := httptest.NewRequest("POST", routes.Prefix+path, strings.NewReader(string(raw)))
	r.Header.Set("X-Forwarded-For", "203.0.113.9, "+ip)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	return rec
}

func wantRefused(t *testing.T, rec *httptest.ResponseRecorder, retryAfter string) {
	t.Helper()
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), `"rate_limited"`) {
		t.Fatalf("status %d body %s, want 429 rate_limited", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != retryAfter {
		t.Errorf("Retry-After = %q, want %q", got, retryAfter)
	}
}

// TestLoginPerAddress: an address past its rate is refused, by the entry the
// edge appended rather than one the client wrote, and another address is not.
// A challenge and a login count alike.
func TestLoginPerAddress(t *testing.T) {
	mux, now := limitedServer(t)
	for i := range defaultRates.LoginPerIP.Max / 2 {
		if rec := from(t, mux, "10.0.0.1", "/login-challenge", &v1.LoginChallengeCreateRequest{}); rec.Code != http.StatusOK {
			t.Fatalf("challenge %d: status %d, want 200", i, rec.Code)
		}
		if rec := from(t, mux, "10.0.0.1", "/login", &v1.LoginRequest{}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("login %d: status %d, want 401", i, rec.Code)
		}
	}
	wantRefused(t, from(t, mux, "10.0.0.1", "/login", &v1.LoginRequest{}), "60")
	wantRefused(t, from(t, mux, "10.0.0.1", "/login-challenge", &v1.LoginChallengeCreateRequest{}), "60")
	if rec := from(t, mux, "10.0.0.2", "/login", &v1.LoginRequest{}); rec.Code != http.StatusUnauthorized {
		t.Errorf("another address: status %d, want 401", rec.Code)
	}

	*now = now.Add(defaultRates.LoginPerIP.Window)
	if rec := from(t, mux, "10.0.0.1", "/login", &v1.LoginRequest{}); rec.Code != http.StatusUnauthorized {
		t.Errorf("after the window: status %d, want 401", rec.Code)
	}
}

// TestSignUpLimits: every attempt counts, per address and per email, and one
// running out leaves the others alone. The content is invalid, so an attempt
// under the limit is a 422 and one over it a 429: the limits are taken first.
func TestSignUpLimits(t *testing.T) {
	mux, now := limitedServer(t)
	signUp := func(email string) *v1.SignUpRequest {
		return &v1.SignUpRequest{Content: &v1.User{Email: email, Country: "ZZ"}, UserSignature: &v1.Signature{KeyId: "k"}}
	}

	for i := range defaultRates.SignUpPerIP.Max {
		if rec := from(t, mux, "10.0.0.1", "/signup", signUp(fmt.Sprintf("u%d@example.com", i))); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("attempt %d: status %d, want 422", i, rec.Code)
		}
	}
	wantRefused(t, from(t, mux, "10.0.0.1", "/signup", signUp("v@example.com")), "3600")

	for i := range defaultRates.SignUpPerEmail.Max {
		if rec := from(t, mux, fmt.Sprintf("10.1.0.%d", i), "/signup", signUp("ADA@example.com")); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("email attempt %d: status %d, want 422", i, rec.Code)
		}
	}
	wantRefused(t, from(t, mux, "10.2.0.1", "/signup", signUp("ada@example.com")), "3600")
	if rec := from(t, mux, "10.2.0.1", "/signup", signUp("eve@example.com")); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("another email: status %d, want 422", rec.Code)
	}

	*now = now.Add(time.Hour)
	if rec := from(t, mux, "10.0.0.1", "/signup", signUp("ada@example.com")); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("after the window: status %d, want 422", rec.Code)
	}
}

// TestClientIP: the X-Forwarded-For entry hops from the right, else
// RemoteAddr's host; 0 hops ignores the header.
func TestClientIP(t *testing.T) {
	for _, tc := range []struct {
		name string
		hops int
		xff  []string
		want string
	}{
		{"no header", 1, nil, "192.0.2.1"},
		{"one hop", 1, []string{"10.0.0.1"}, "10.0.0.1"},
		{"client-written entries first", 1, []string{"6.6.6.6, 10.0.0.1"}, "10.0.0.1"},
		{"several header lines", 1, []string{"6.6.6.6", "7.7.7.7,10.0.0.1"}, "10.0.0.1"},
		{"two hops", 2, []string{"6.6.6.6, 10.0.0.1, 10.0.0.9"}, "10.0.0.1"},
		{"fewer entries than hops", 3, []string{"10.0.0.1"}, "192.0.2.1"},
		{"zero hops ignores the header", 0, []string{"6.6.6.6"}, "192.0.2.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			r := httptest.NewRequest("GET", "/", nil)
			for _, v := range tc.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			withClientIP(tc.hops, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got, _ = r.Context().Value(clientIPKey{}).(string)
			})).ServeHTTP(httptest.NewRecorder(), r)
			if got != tc.want {
				t.Errorf("client IP = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRateLimitsConfigured: a configured rate replaces its default and leaves
// the others, and Disabled refuses nothing.
func TestRateLimitsConfigured(t *testing.T) {
	mux, _ := limitedServerWith(t, RateLimits{LoginPerIP: Rate{Max: 2, Window: 30 * time.Second}})
	for i := range 2 {
		if rec := from(t, mux, "10.0.0.1", "/login", &v1.LoginRequest{}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status %d, want 401", i, rec.Code)
		}
	}
	wantRefused(t, from(t, mux, "10.0.0.1", "/login", &v1.LoginRequest{}), "30")

	mux, _ = limitedServerWith(t, RateLimits{Disabled: true})
	for i := range defaultRates.LoginPerIP.Max + 5 {
		if rec := from(t, mux, "10.0.0.1", "/login", &v1.LoginRequest{}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("disabled, attempt %d: status %d, want 401", i, rec.Code)
		}
	}
}

// TestLimiterHoldsBoundedKeys: past maxKeys live keys a new key is refused (the email limiter lets it through),
// a key already counted is served by its own rate, and ended windows make room.
func TestLimiterHoldsBoundedKeys(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	l := newLimiter(Rate{Max: 5, Window: time.Minute}, func() time.Time { return now })
	for i := range maxKeys {
		if err := l.take(fmt.Sprint(i)); err != nil {
			t.Fatalf("key %d refused: %v", i, err)
		}
	}
	if err := l.take("new"); err == nil || err.Status != http.StatusTooManyRequests {
		t.Errorf("a new key past the bound: %v, want 429", err)
	}
	if err := l.take("0"); err != nil {
		t.Errorf("a counted key: %v, want served", err)
	}
	now = now.Add(time.Minute)
	if err := l.take("new"); err != nil {
		t.Errorf("after the windows ended: %v, want served", err)
	}
}

// TestTakeIPKeysIPv6ByPrefix: addresses in one /64 share a budget.
func TestTakeIPKeysIPv6ByPrefix(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	l := newLimiter(Rate{Max: 1, Window: time.Minute}, func() time.Time { return now })
	at := func(ip string) *server.Error {
		return takeIP(context.WithValue(context.Background(), clientIPKey{}, ip), l)
	}
	if at("2001:db8::1") != nil {
		t.Fatal("first hit refused")
	}
	if at("2001:db8::2") == nil {
		t.Error("another address in the /64 was served")
	}
	if at("2001:db8:0:1::1") != nil {
		t.Error("another /64 was refused")
	}
}

// TestEmailKeyIsFixedSize: the key is the same for any case and 32 bytes.
func TestEmailKeyIsFixedSize(t *testing.T) {
	if emailKey("Ada@Example.com") != emailKey("ada@example.com") || len(emailKey(strings.Repeat("a", 1<<20))) != 32 {
		t.Error("emailKey is not a case-folded 32-byte digest")
	}
}

// TestEmailLimiterFailsOpenWhenFull: a full email limiter serves a new key,
// where an address limiter refuses it.
func TestEmailLimiterFailsOpenWhenFull(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	l := failingOpen(newLimiter(Rate{Max: 5, Window: time.Minute}, func() time.Time { return now }))
	for i := range maxKeys {
		l.take(fmt.Sprint(i))
	}
	if err := l.take("new"); err != nil {
		t.Errorf("a new key at the bound: %v, want served", err)
	}
}

// TestSeedLoadFitsTheDefaults: 25 users signing up from one address, as the
// seed worker does on a fresh environment, all pass under the defaults.
func TestSeedLoadFitsTheDefaults(t *testing.T) {
	mux, _ := limitedServer(t)
	for i := range 25 {
		req := &v1.SignUpRequest{Content: &v1.User{Email: fmt.Sprintf("seed%d@example.com", i), Country: "GB"}, UserSignature: &v1.Signature{KeyId: "k"}}
		if rec := from(t, mux, "10.0.0.7", "/signup", req); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("sign-up %d refused: %s", i, rec.Body.String())
		}
	}
}
