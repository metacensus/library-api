package auth_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/metacensus/library-api/go/auth"
)

// downSessions is a Sessions whose store cannot answer.
type downSessions struct{ auth.Sessions }

func (downSessions) Resolve(context.Context, string) (string, error) {
	return "", fmt.Errorf("%w: connection refused", auth.ErrUnavailable)
}

func TestMiddleware(t *testing.T) {
	sessions := auth.NewMemorySessions()
	tokens, err := sessions.Issue(t.Context(), "user:ada")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name       string
		sessions   auth.Sessions
		authHeader string
		wantStatus int
		wantCode   string
		wantCaller string
	}{
		{name: "error - no token", sessions: sessions, wantStatus: http.StatusUnauthorized, wantCode: "unauthenticated"},
		{name: "error - a token that does not resolve", sessions: sessions, authHeader: "Bearer nonsense", wantStatus: http.StatusUnauthorized, wantCode: "unauthenticated"},
		{name: "error - a store that cannot answer", sessions: downSessions{}, authHeader: "Bearer " + tokens.Access, wantStatus: http.StatusServiceUnavailable, wantCode: "unavailable"},
		{name: "success - a token that resolves", sessions: sessions, authHeader: "Bearer " + tokens.Access, wantStatus: http.StatusOK, wantCaller: "user:ada"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var gotCaller string
			h := auth.Middleware(tt.sessions)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				gotCaller, _ = auth.CallerFrom(r.Context())
			}))
			rec := serve(h, tt.authHeader)
			if rec.Code != tt.wantStatus || !strings.Contains(rec.Body.String(), tt.wantCode) || gotCaller != tt.wantCaller {
				t.Errorf("status %d, body %s, caller %q; want %d %q, caller %q", rec.Code, rec.Body.String(), gotCaller, tt.wantStatus, tt.wantCode, tt.wantCaller)
			}
		})
	}
}

func TestOptionalMiddleware(t *testing.T) {
	sessions := auth.NewMemorySessions()
	tokens, err := sessions.Issue(t.Context(), "user:ada")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name       string
		sessions   auth.Sessions
		authHeader string
		wantRan    bool
		wantCaller string
	}{
		{name: "error - a store that cannot answer is a 503, not a request without a caller", sessions: downSessions{}, authHeader: "Bearer " + tokens.Access},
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
			rec := serve(h, tt.authHeader)
			if ran != tt.wantRan || gotCaller != tt.wantCaller {
				t.Errorf("ran = %v, caller = %q, want ran %v, caller %q", ran, gotCaller, tt.wantRan, tt.wantCaller)
			}
			if !tt.wantRan && rec.Code != http.StatusServiceUnavailable {
				t.Errorf("status %d, want 503", rec.Code)
			}
		})
	}
}

func serve(h http.Handler, authHeader string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/", nil)
	if authHeader != "" {
		r.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}
