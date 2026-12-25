package service

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
		{"healthz answers outside the prefix without the store", "GET", "/healthz", http.StatusOK, `{"ok":true}`, `"event":"request_completed"`},
		{"healthz is GET only", "POST", "/healthz", http.StatusMethodNotAllowed, "", ""},
		{"healthz does not move under the prefix", "GET", routes.Prefix + "/healthz", http.StatusNotFound, "", ""},
		{"the API is routed under the prefix", "GET", routes.Prefix + "/healthcheck", http.StatusOK, "healthy", ""},
		{"the API is not routed outside the prefix", "GET", "/healthcheck", http.StatusNotFound, "", ""},
		{"a panic is a 500 that leaks nothing", "POST", routes.Prefix + "/signup", http.StatusInternalServerError, `"internal"`, `"event":"request_panicked"`},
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
		resp, err := http.Post(base+routes.Prefix+"/signup", "application/json", strings.NewReader(signUp))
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
