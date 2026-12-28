package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/kit"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
)

type panickingStore struct{ store.Store }

type blockingStore struct {
	store.Store
	started, release chan struct{}
}

func (b blockingStore) CreateAccount(context.Context, *v1.UserSigned, string, string, string) error {
	close(b.started)
	<-b.release
	return store.AlreadyExists
}

// signUp is a sign-up the service passes to the store's CreateAccount.
const signUp = `{"content":{"email":"ada@example.invalid","country":"GB"},"publicKey":"k","credentialId":"Yw","userHandle":"aA","userSignature":{"keyId":"k"}}`

func TestHandler(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantBody   string
		wantLog    string
	}{
		{"healthz answers outside the prefix without the store", "GET", "/healthz", http.StatusOK, "ok", `"route":"GET /healthz"`},
		{"readyz answers outside the prefix with no checks", "GET", "/readyz", http.StatusOK, "ok", `"msg":"access"`},
		{"healthz is GET only", "POST", "/healthz", http.StatusMethodNotAllowed, "", ""},
		{"healthz does not move under the prefix", "GET", routes.Prefix + "/healthz", http.StatusNotFound, "", ""},
		{"the API is routed under the prefix", "GET", routes.Prefix + "/healthcheck", http.StatusOK, "healthy", ""},
		{"the API is not routed outside the prefix", "GET", "/healthcheck", http.StatusNotFound, "", ""},
		{"a panic is a 500 that leaks nothing", "POST", routes.Prefix + "/signup", http.StatusInternalServerError, `"code":"internal"`, `internal error: panic: `},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			h := newInMemory(Config{Store: panickingStore{}})
			resp := httptest.NewRecorder()
			h.handler(slog.New(slog.NewJSONHandler(&logs, nil))).
				ServeHTTP(resp, httptest.NewRequest(tt.method, tt.path, strings.NewReader(signUp)))
			body := resp.Body.String()

			if resp.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %q)", resp.Code, tt.wantStatus, body)
			}
			if !strings.Contains(body, tt.wantBody) {
				t.Errorf("body = %q, want it to contain %q", body, tt.wantBody)
			}
			if strings.Contains(body, "nil pointer") {
				t.Errorf("body leaked the panic: %q", body)
			}
			if !strings.Contains(logs.String(), tt.wantLog) {
				t.Errorf("log = %q, want it to contain %q", logs.String(), tt.wantLog)
			}
		})
	}
}

func TestServeDrains(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	st := blockingStore{started: make(chan struct{}), release: make(chan struct{})}
	h := newInMemory(Config{Store: st})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.serve(ctx, l, slog.New(slog.DiscardHandler)) }()

	base := "http://" + l.Addr().String()
	status := make(chan int, 1)
	go func() {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, base+routes.Prefix+"/signup", strings.NewReader(signUp))
		if err != nil {
			status <- 0
			return
		}
		resp, err := kit.NewClient(5 * time.Second).Do(req)
		if err != nil {
			status <- 0
			return
		}
		resp.Body.Close()
		status <- resp.StatusCode
	}()
	<-st.started

	cancel()
	select {
	case err := <-done:
		t.Fatalf("Serve returned %v while a request was in flight", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(st.release)

	if got := <-status; got != http.StatusConflict {
		t.Errorf("in-flight sign-up = %d, want 409", got)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after the request finished")
	}
}

func TestReadyzNamesTheFailingCheck(t *testing.T) {
	down := kit.Check{Name: "store", Timeout: time.Second, Ping: func(context.Context) error { return errors.New("down") }}
	resp := httptest.NewRecorder()
	newInMemory(Config{Store: panickingStore{}}).handler(slog.New(slog.DiscardHandler), down).
		ServeHTTP(resp, httptest.NewRequest("GET", "/readyz", nil))
	if resp.Code != http.StatusServiceUnavailable || !strings.Contains(resp.Body.String(), "store") {
		t.Errorf("readyz = %d %q, want 503 naming store", resp.Code, resp.Body.String())
	}
}
