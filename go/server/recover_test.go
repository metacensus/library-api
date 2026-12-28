package server_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/metacensus/library-api/go/kit"
	"github.com/metacensus/library-api/go/server"
)

func TestRecover(t *testing.T) {
	tests := []struct {
		name       string
		handler    http.HandlerFunc
		wantStatus int
		wantBody   string
		wantErrs   int
	}{
		{"a panic is the contract's 500, logged once under its id", func(http.ResponseWriter, *http.Request) { panic("secret") },
			http.StatusInternalServerError, `{"error":"internal error","code":"internal"}`, 1},
		{"a panic after the response began writes nothing more", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("partial"))
			panic("secret")
		}, http.StatusOK, "partial", 0},
		{"no panic passes through", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) },
			http.StatusOK, "ok", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set(kit.RequestIDHeader, "req-1")
			resp := httptest.NewRecorder()
			kit.Handler(kit.NewLogger(&logs), server.Recover(tt.handler)).ServeHTTP(resp, req)

			// protojson varies its spacing on purpose; compare without it.
			body := strings.ReplaceAll(resp.Body.String(), ", ", ",")
			if resp.Code != tt.wantStatus || body != tt.wantBody {
				t.Errorf("response = %d %q, want %d %q", resp.Code, resp.Body.String(), tt.wantStatus, tt.wantBody)
			}
			var errs []string
			for _, l := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
				if strings.Contains(l, `"msg":"error response"`) {
					errs = append(errs, l)
				}
			}
			if len(errs) != tt.wantErrs {
				t.Fatalf("error responses logged = %d, want %d: %s", len(errs), tt.wantErrs, logs.String())
			}
			for _, l := range errs {
				if !strings.Contains(l, `"request_id":"req-1"`) || !strings.Contains(l, "panic: secret") {
					t.Errorf("error line lacks the id or the panic: %s", l)
				}
			}
		})
	}
}

func TestRecoverLetsAnAbortPanic(t *testing.T) {
	defer func() {
		if p := recover(); p != http.ErrAbortHandler {
			t.Errorf("recovered %v, want http.ErrAbortHandler", p)
		}
	}()
	server.Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })).
		ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
}
