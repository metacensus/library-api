package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/metacensus/library-api/go/auth"
	"github.com/metacensus/library-api/go/kit"
)

// downSessions is a Sessions whose store cannot answer.
type downSessions struct{ auth.Sessions }

func (downSessions) Resolve(context.Context, string) (string, error) {
	return "", fmt.Errorf("%w: connection refused", auth.ErrUnavailable)
}

// cancelledSessions is a Sessions whose store gives up on a request its
// caller has cancelled, as a store whose own timeout passes at that instant may.
type cancelledSessions struct{ auth.Sessions }

func (cancelledSessions) Resolve(ctx context.Context, _ string) (string, error) {
	return "", fmt.Errorf("%w: %w", auth.ErrUnavailable, ctx.Err())
}

func TestMiddleware(t *testing.T) {
	sessions := auth.NewMemorySessions()
	tokens, err := sessions.IssueWithKey(t.Context(), "user:ada", "key:ada")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name       string
		sessions   auth.Sessions
		authHeader string
		wantStatus int
		wantCode   string
		cancel     bool
		wantCaller string
	}{
		{name: "error - no token", sessions: sessions, wantStatus: http.StatusUnauthorized, wantCode: "unauthenticated"},
		{name: "error - a token that does not resolve", sessions: sessions, authHeader: "Bearer nonsense", wantStatus: http.StatusUnauthorized, wantCode: "unauthenticated"},
		{name: "error - a store that cannot answer", sessions: downSessions{}, authHeader: "Bearer " + tokens.Access, wantStatus: http.StatusServiceUnavailable, wantCode: "unavailable"},
		{name: "error - a cancelled request gets no answer", sessions: cancelledSessions{}, authHeader: "Bearer " + tokens.Access, cancel: true},
		{name: "success - a token that resolves", sessions: sessions, authHeader: "Bearer " + tokens.Access, wantStatus: http.StatusOK, wantCaller: "user:ada"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var ran bool
			var gotCaller string
			h := auth.Middleware(tt.sessions)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				ran = true
				gotCaller, _ = auth.CallerFrom(r.Context())
			}))
			rec := serve(h, tt.authHeader, tt.cancel)
			if tt.cancel {
				if ran || rec.Body.Len() != 0 || len(rec.Header()) != 0 {
					t.Errorf("ran %v, body %q, header %v; want neither the handler nor an answer", ran, rec.Body.String(), rec.Header())
				}
				return
			}
			if rec.Code != tt.wantStatus || !strings.Contains(rec.Body.String(), tt.wantCode) || gotCaller != tt.wantCaller {
				t.Errorf("status %d, body %s, caller %q; want %d %q, caller %q", rec.Code, rec.Body.String(), gotCaller, tt.wantStatus, tt.wantCode, tt.wantCaller)
			}
		})
	}
}

func TestOptionalMiddleware(t *testing.T) {
	sessions := auth.NewMemorySessions()
	tokens, err := sessions.IssueWithKey(t.Context(), "user:ada", "key:ada")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name       string
		sessions   auth.Sessions
		authHeader string
		cancel     bool
		wantRan    bool
		wantCaller string
	}{
		{name: "error - a store that cannot answer is a 503, not a request without a caller", sessions: downSessions{}, authHeader: "Bearer " + tokens.Access},
		{name: "error - a cancelled request gets no answer, not a request without a caller", sessions: cancelledSessions{}, authHeader: "Bearer " + tokens.Access, cancel: true},
		{name: "success - a token that resolves", sessions: sessions, authHeader: "Bearer " + tokens.Access, wantRan: true, wantCaller: "user:ada"},
		{name: "success - no token goes on without a caller", sessions: sessions, wantRan: true},
		{name: "success - a token that does not resolve goes on without a caller", sessions: sessions, authHeader: "Bearer nonsense", wantRan: true},
		{name: "success - a header that is no bearer token goes on without a caller", sessions: sessions, authHeader: "Basic abc", wantRan: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var gotCaller string
			var ran bool
			h := auth.OptionalMiddleware(tt.sessions)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				ran = true
				gotCaller, _ = auth.CallerFrom(r.Context())
			}))
			rec := serve(h, tt.authHeader, tt.cancel)
			if ran != tt.wantRan || gotCaller != tt.wantCaller {
				t.Errorf("ran = %v, caller = %q, want ran %v, caller %q", ran, gotCaller, tt.wantRan, tt.wantCaller)
			}
			switch {
			case tt.cancel && rec.Body.Len() != 0:
				t.Errorf("body %q, want no answer", rec.Body.String())
			case !tt.cancel && !tt.wantRan && rec.Code != http.StatusServiceUnavailable:
				t.Errorf("status %d, want 503", rec.Code)
			}
		})
	}
}

// serve serves h a request bearing authHeader, which its caller has cancelled
// when cancel is set.
func serve(h http.Handler, authHeader string, cancel bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/", nil)
	if cancel {
		ctx, stop := context.WithCancel(r.Context())
		stop()
		r = r.WithContext(ctx)
	}
	if authHeader != "" {
		r.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

// TestMiddleware503LogsItsRequestID: a store that cannot answer is a 503 whose
// cause is logged under the request's id, through either middleware.
func TestMiddleware503LogsItsRequestID(t *testing.T) {
	for name, mw := range map[string]func(auth.Sessions) func(http.Handler) http.Handler{
		"Middleware":         auth.Middleware,
		"OptionalMiddleware": auth.OptionalMiddleware,
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			h := kit.Handler(kit.NewLogger(&logs), mw(downSessions{})(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set("Authorization", "Bearer token")
			req.Header.Set(kit.RequestIDHeader, "req-503")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status %d, want 503", rec.Code)
			}
			var found bool
			for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
				var entry map[string]any
				if err := json.Unmarshal([]byte(line), &entry); err != nil {
					t.Fatalf("a log line that is not JSON: %q", line)
				}
				if entry["msg"] == "error response" {
					found = true
					if entry["request_id"] != "req-503" {
						t.Errorf("error response request_id %v, want req-503", entry["request_id"])
					}
				}
			}
			if !found {
				t.Errorf("no error response line in %s", logs.String())
			}
		})
	}
}
