package kit_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/kit"
)

// lines is each JSON record logs holds.
func lines(t *testing.T, logs *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("log line %q: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

func TestNewLogger(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
		log  func(*slog.Logger, context.Context)
		want any
	}{
		{"a *Context call carries the context's id", kit.WithRequestID(context.Background(), "abc"),
			func(l *slog.Logger, ctx context.Context) { l.InfoContext(ctx, "m") }, "abc"},
		{"a derived logger still carries it", kit.WithRequestID(context.Background(), "abc"),
			func(l *slog.Logger, ctx context.Context) { l.With("k", "v").InfoContext(ctx, "m") }, "abc"},
		{"an id the record names is kept once", kit.WithRequestID(context.Background(), "abc"),
			func(l *slog.Logger, ctx context.Context) { l.InfoContext(ctx, "m", "request_id", "own") }, "own"},
		{"a context without one adds none", context.Background(),
			func(l *slog.Logger, ctx context.Context) { l.InfoContext(ctx, "m") }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			tt.log(kit.NewLogger(&logs), tt.ctx)
			if n := strings.Count(logs.String(), `"request_id"`); n > 1 {
				t.Errorf("request_id written %d times: %s", n, logs.String())
			}
			if got := lines(t, &logs)[0]["request_id"]; got != tt.want {
				t.Errorf("request_id = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRequestID(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"a context with an id", kit.WithRequestID(context.Background(), "abc"), "abc"},
		{"a context without one", context.Background(), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := kit.RequestID(tt.ctx); got != tt.want {
				t.Errorf("RequestID = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHandler(t *testing.T) {
	ok := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hello")) }
	tests := []struct {
		name       string
		inbound    string
		handler    http.HandlerFunc
		wantStatus int
		wantLevel  string
		wantMinted bool
		wantBody   string
	}{
		{"an inbound id is kept", "req-1.A_b", ok, http.StatusOK, "INFO", false, "hello"},
		{"a missing id is minted", "", ok, http.StatusOK, "INFO", true, "hello"},
		{"a malformed id is replaced", "bad id/", ok, http.StatusOK, "INFO", true, "hello"},
		{"an overlong id is replaced", strings.Repeat("a", 129), ok, http.StatusOK, "INFO", true, "hello"},
		{"a 4xx logs at warn", "r", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) },
			http.StatusNotFound, "WARN", false, ""},
		{"a 5xx logs at error", "r", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
			http.StatusBadGateway, "ERROR", false, ""},
		{"a panic is a 500 that leaks nothing", "r", func(http.ResponseWriter, *http.Request) { panic("secret") },
			http.StatusInternalServerError, "ERROR", false, "internal error\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			mux := http.NewServeMux()
			var seen string
			mux.HandleFunc("GET /item/{id}", func(w http.ResponseWriter, r *http.Request) {
				seen = kit.RequestID(r.Context())
				tt.handler(w, r)
			})
			req := httptest.NewRequest("GET", "/item/42", nil)
			if tt.inbound != "" {
				req.Header.Set(kit.RequestIDHeader, tt.inbound)
			}
			resp := httptest.NewRecorder()
			kit.Handler(kit.NewLogger(&logs), mux).ServeHTTP(resp, req)

			id := resp.Header().Get(kit.RequestIDHeader)
			if tt.wantMinted && (len(id) != 32 || id == tt.inbound) {
				t.Errorf("id = %q, want 32 minted hex characters", id)
			}
			if !tt.wantMinted && id != tt.inbound {
				t.Errorf("id = %q, want the inbound %q", id, tt.inbound)
			}
			if seen != id {
				t.Errorf("handler saw id %q, response echoed %q", seen, id)
			}
			if resp.Code != tt.wantStatus || resp.Body.String() != tt.wantBody {
				t.Errorf("response = %d %q, want %d %q", resp.Code, resp.Body.String(), tt.wantStatus, tt.wantBody)
			}
			recs := lines(t, &logs)
			access := recs[len(recs)-1]
			want := map[string]any{"msg": "access", "level": tt.wantLevel, "method": "GET", "route": "GET /item/{id}",
				"status": float64(tt.wantStatus), "request_id": id}
			for k, v := range want {
				if access[k] != v {
					t.Errorf("access %s = %v, want %v", k, access[k], v)
				}
			}
			if _, ok := access["duration"]; !ok {
				t.Errorf("access line has no duration: %v", access)
			}
			if strings.Contains(resp.Body.String(), "secret") {
				t.Errorf("body leaked the panic: %q", resp.Body.String())
			}
		})
	}
}

func TestHandlerLetsAnAbortPanic(t *testing.T) {
	h := kit.Handler(slog.New(slog.DiscardHandler), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer func() {
		if p := recover(); p != http.ErrAbortHandler {
			t.Errorf("recovered %v, want http.ErrAbortHandler", p)
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
}

func TestHealth(t *testing.T) {
	up := kit.Check{Name: "up", Timeout: time.Second, Ping: func(context.Context) error { return nil }}
	down := kit.Check{Name: "down", Timeout: time.Second, Ping: func(context.Context) error { return errors.New("refused") }}
	slow := kit.Check{Name: "slow", Timeout: time.Millisecond, Ping: func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	tests := []struct {
		name      string
		checks    []kit.Check
		wantReady int
		wantNamed []string
	}{
		{"no checks is ready", nil, http.StatusOK, nil},
		{"every check passing is ready", []kit.Check{up}, http.StatusOK, nil},
		{"a failing check is named", []kit.Check{up, down}, http.StatusServiceUnavailable, []string{"down"}},
		{"a check past its timeout fails", []kit.Check{slow, down}, http.StatusServiceUnavailable, []string{"slow", "down"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			live, ready := kit.Health(tt.checks...)
			var logs bytes.Buffer
			serve := func(h http.Handler) *httptest.ResponseRecorder {
				resp := httptest.NewRecorder()
				kit.Handler(kit.NewLogger(&logs), h).ServeHTTP(resp, httptest.NewRequest("GET", "/", nil))
				return resp
			}
			if resp := serve(live); resp.Code != http.StatusOK {
				t.Errorf("live = %d, want 200", resp.Code)
			}
			resp := serve(ready)
			if resp.Code != tt.wantReady {
				t.Errorf("ready = %d, want %d", resp.Code, tt.wantReady)
			}
			for _, name := range tt.wantNamed {
				if !strings.Contains(resp.Body.String(), name) {
					t.Errorf("ready body %q does not name %s", resp.Body.String(), name)
				}
				if !strings.Contains(logs.String(), `"check":"`+name+`"`) {
					t.Errorf("log does not name %s: %s", name, logs.String())
				}
			}
		})
	}
}

func TestHealthRefusesACheckWithoutATimeout(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Health took a check with no timeout")
		}
	}()
	kit.Health(kit.Check{Name: "x", Ping: func(context.Context) error { return nil }})
}

func TestWriteError(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		contentType string
		body        []byte
		cause       error
		wantType    string
		wantBody    string
		wantLogged  bool
	}{
		{"a 4xx is written and not logged", http.StatusNotFound, "application/json", []byte(`{"error":"x"}`), errors.New("why"),
			"application/json", `{"error":"x"}`, false},
		{"a 5xx logs its cause", http.StatusInternalServerError, "text/plain", []byte("internal"), errors.New("disk on fire"),
			"text/plain", "internal", true},
		{"an empty body is the status's text", http.StatusServiceUnavailable, "application/json", nil, nil,
			"text/plain; charset=utf-8", "Service Unavailable\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			resp := httptest.NewRecorder()
			kit.Handler(kit.NewLogger(&logs), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				kit.WriteError(w, r, tt.status, tt.contentType, tt.body, tt.cause)
			})).ServeHTTP(resp, httptest.NewRequest("GET", "/", nil))

			if resp.Code != tt.status || resp.Header().Get("Content-Type") != tt.wantType || resp.Body.String() != tt.wantBody {
				t.Errorf("response = %d %q %q, want %d %q %q", resp.Code, resp.Header().Get("Content-Type"), resp.Body.String(),
					tt.status, tt.wantType, tt.wantBody)
			}
			logged := strings.Contains(logs.String(), `"msg":"error response"`)
			if logged != tt.wantLogged {
				t.Errorf("logged = %v, want %v: %s", logged, tt.wantLogged, logs.String())
			}
			if tt.wantLogged && tt.cause != nil && !strings.Contains(logs.String(), tt.cause.Error()) {
				t.Errorf("log does not carry the cause: %s", logs.String())
			}
		})
	}
}

func TestNewClient(t *testing.T) {
	tests := []struct {
		name    string
		ctx     context.Context
		own     string
		wantID  string
		timeout time.Duration
	}{
		{"the context's id is sent", kit.WithRequestID(context.Background(), "abc"), "", "abc", time.Second},
		{"a request's own id is kept", kit.WithRequestID(context.Background(), "abc"), "mine", "mine", time.Second},
		{"a context without one sends none", context.Background(), "", "", time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got = r.Header.Get(kit.RequestIDHeader)
			}))
			defer srv.Close()
			c := kit.NewClient(tt.timeout)
			if c.Timeout != tt.timeout {
				t.Errorf("Timeout = %v, want %v", c.Timeout, tt.timeout)
			}
			req, err := http.NewRequestWithContext(tt.ctx, http.MethodGet, srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tt.own != "" {
				req.Header.Set(kit.RequestIDHeader, tt.own)
			}
			resp, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got != tt.wantID {
				t.Errorf("sent id %q, want %q", got, tt.wantID)
			}
		})
	}
}

func TestNewClientRefusesNoTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("NewClient(%v) did not panic", timeout)
				}
			}()
			kit.NewClient(timeout)
		}()
	}
}

func TestReadAllAndDecode(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		limit   int64
		wantErr error
	}{
		{"under the limit", `{"a":1}`, 100, nil},
		{"at the limit", `{"a":1}`, 7, nil},
		{"over the limit", `{"a":1}`, 6, kit.ErrTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := kit.ReadAll(strings.NewReader(tt.in), tt.limit)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ReadAll err = %v, want %v", err, tt.wantErr)
			}
			if err == nil && string(b) != tt.in {
				t.Errorf("ReadAll = %q, want %q", b, tt.in)
			}
			var v struct{ A int }
			err = kit.Decode(strings.NewReader(tt.in), tt.limit, &v)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Decode err = %v, want %v", err, tt.wantErr)
			}
			if err == nil && v.A != 1 {
				t.Errorf("Decode = %+v, want A 1", v)
			}
		})
	}
}

func TestReadAllPassesAReadError(t *testing.T) {
	_, err := kit.ReadAll(io.MultiReader(strings.NewReader("x"), errReader{}), 10)
	if !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want errBoom", err)
	}
}

var errBoom = errors.New("boom")

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errBoom }

func TestWriteErrorWithoutARequest(t *testing.T) {
	resp := httptest.NewRecorder()
	kit.WriteError(resp, nil, http.StatusInternalServerError, "application/json", []byte(`{}`), errors.New("why"))
	if resp.Code != http.StatusInternalServerError || resp.Body.String() != `{}` {
		t.Errorf("response = %d %q, want 500 {}", resp.Code, resp.Body.String())
	}
}

func TestLogger(t *testing.T) {
	var logs bytes.Buffer
	own := kit.NewLogger(&logs)
	tests := []struct {
		name string
		ctx  context.Context
		want func(*slog.Logger) bool
	}{
		{"a context from Handler holds its logger", nil, func(l *slog.Logger) bool { return l == own }},
		{"any other falls back to stderr", context.Background(), func(l *slog.Logger) bool {
			stderr := os.Stderr
			f, err := os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			os.Stderr = f
			defer func() { os.Stderr = stderr }()
			kit.Logger(context.Background()).InfoContext(context.Background(), "fell back")
			b, _ := os.ReadFile(f.Name())
			return strings.Contains(string(b), `"msg":"fell back"`)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := tt.ctx
			if ctx == nil {
				kit.Handler(own, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { ctx = r.Context() })).
					ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
			}
			if !tt.want(kit.Logger(ctx)) {
				t.Error("Logger is not the one expected")
			}
		})
	}
}
