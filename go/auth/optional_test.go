package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/metacensus/library-api/go/auth"
)

func TestOptionalMiddleware(t *testing.T) {
	sessions := auth.NewMemorySessions()
	tokens, err := sessions.Issue(t.Context(), "user:ada")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name       string
		authHeader string
		wantCaller string
	}{
		{name: "success - a token that resolves", authHeader: "Bearer " + tokens.Access, wantCaller: "user:ada"},
		{name: "success - no token goes on without a caller"},
		{name: "success - a token that does not resolve goes on without a caller", authHeader: "Bearer nonsense"},
		{name: "success - a header that is no bearer token goes on without a caller", authHeader: "Basic abc"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var gotCaller string
			var ran bool
			h := auth.OptionalMiddleware(sessions)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				ran = true
				gotCaller, _ = auth.CallerFrom(r.Context())
			}))
			r := httptest.NewRequest("GET", "/", nil)
			if tt.authHeader != "" {
				r.Header.Set("Authorization", tt.authHeader)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			if !ran || gotCaller != tt.wantCaller {
				t.Errorf("ran = %v, caller = %q, want caller %q", ran, gotCaller, tt.wantCaller)
			}
		})
	}
}
