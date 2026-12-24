package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testCookieConfig() CookieConfig {
	return CookieConfig{
		Name:     "mc_refresh",
		Path:     "/metacensus/api/v1",
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	}
}

// handlerWriting returns a handler that writes status and body verbatim, as the
// generated handler stack would after respond().
func handlerWriting(status int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
}

// handlerRecording returns a handler that records maxAge through
// SetRefreshCookieMaxAge, as Handlers.session does, then writes a Session.
func handlerRecording(maxAge time.Duration) http.Handler {
	session := handlerWriting(http.StatusOK, `{"token":"access","expiresIn":900,"refreshToken":"secret"}`)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		SetRefreshCookieMaxAge(r.Context(), maxAge)
		session.ServeHTTP(w, r)
	})
}

// TestAdapterMovesTokenToCookie: a Session body's refresh_token is lifted into
// an HttpOnly cookie and blanked from the JSON the browser receives.
func TestAdapterMovesTokenToCookie(t *testing.T) {
	h := CookieAdapter(testCookieConfig())(handlerRecording(24 * time.Hour))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/metacensus/api/v1/login", nil))

	res := rec.Result()
	cookies := res.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != "mc_refresh" || c.Value != "secret" {
		t.Errorf("cookie = %s=%s, want mc_refresh=secret", c.Name, c.Value)
	}
	if !c.HttpOnly || !c.Secure {
		t.Errorf("cookie flags: HttpOnly=%v Secure=%v, want both true", c.HttpOnly, c.Secure)
	}
	if c.SameSite != http.SameSiteStrictMode || c.Path != "/metacensus/api/v1" {
		t.Errorf("cookie scope: SameSite=%v Path=%q", c.SameSite, c.Path)
	}
	if c.MaxAge != int(24*time.Hour/time.Second) {
		t.Errorf("cookie MaxAge = %d, want %d", c.MaxAge, int(24*time.Hour/time.Second))
	}

	// The body the browser sees no longer carries the token, but keeps the rest.
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if _, present := body["refreshToken"]; present {
		t.Error("refreshToken still present in the response body")
	}
	if body["token"] != "access" {
		t.Errorf("token field = %v, want access", body["token"])
	}
}

// TestAdapterMaxAge: the cookie's Max-Age is the lifetime the handler recorded,
// in whole seconds rounded down; with none recorded it is a session cookie, and
// with under a second left it expires at once.
func TestAdapterMaxAge(t *testing.T) {
	for _, tt := range []struct {
		name    string
		handler http.Handler
		want    int
	}{
		{name: "whole seconds", handler: handlerRecording(90 * time.Second), want: 90},
		{name: "a sub-second remainder rounds down", handler: handlerRecording(90*time.Second + 999*time.Millisecond), want: 90},
		{name: "under a second expires it", handler: handlerRecording(999 * time.Millisecond), want: -1},
		{name: "none recorded is a session cookie", handler: handlerWriting(http.StatusOK, `{"refreshToken":"secret"}`), want: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			CookieAdapter(testCookieConfig())(tt.handler).ServeHTTP(rec, httptest.NewRequest("POST", "/metacensus/api/v1/login", nil))
			cookies := rec.Result().Cookies()
			if len(cookies) != 1 {
				t.Fatalf("got %d cookies, want 1", len(cookies))
			}
			if got := cookies[0].MaxAge; got != tt.want {
				t.Errorf("cookie MaxAge = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestAdapterReadsCookieInbound: a request's cookie reaches the handler through
// RefreshCookieFrom.
func TestAdapterReadsCookieInbound(t *testing.T) {
	var seen string
	var ok bool
	h := CookieAdapter(testCookieConfig())(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, ok = RefreshCookieFrom(r.Context())
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))

	req := httptest.NewRequest("POST", "/metacensus/api/v1", nil)
	req.AddCookie(&http.Cookie{Name: "mc_refresh", Value: "from-cookie"})
	h.ServeHTTP(httptest.NewRecorder(), req)

	if !ok || seen != "from-cookie" {
		t.Fatalf("handler saw refresh cookie %q (ok=%v), want from-cookie", seen, ok)
	}
}

// TestAdapterClearsCookieOnLogout: a 2xx with no refresh_token, on a request
// that carried the cookie, clears it.
func TestAdapterClearsCookieOnLogout(t *testing.T) {
	h := CookieAdapter(testCookieConfig())(handlerWriting(http.StatusOK, `{}`))

	req := httptest.NewRequest("POST", "/metacensus/api/v1/logout", nil)
	req.AddCookie(&http.Cookie{Name: "mc_refresh", Value: "to-be-cleared"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	if c := cookies[0]; c.MaxAge >= 0 || c.Value != "" {
		t.Errorf("cookie not cleared: value=%q MaxAge=%d", c.Value, c.MaxAge)
	}
}

// TestAdapterLeavesErrorsAlone: a non-2xx passes through with its body intact
// and sets no cookie, even when the request carried one.
func TestAdapterLeavesErrorsAlone(t *testing.T) {
	body := `{"error":"authentication required","code":"unauthenticated"}`
	h := CookieAdapter(testCookieConfig())(handlerWriting(http.StatusUnauthorized, body))

	req := httptest.NewRequest("POST", "/metacensus/api/v1", nil)
	req.AddCookie(&http.Cookie{Name: "mc_refresh", Value: "stale"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Error("an error response should set no cookie")
	}
	if strings.TrimSpace(rec.Body.String()) != body {
		t.Errorf("error body altered: %s", rec.Body.String())
	}
}

// TestAdapterNoTokenNoCookie: a login-shaped response whose refresh_token is
// empty, on a request with no inbound cookie, sets no cookie at all.
func TestAdapterNoTokenNoCookie(t *testing.T) {
	h := CookieAdapter(testCookieConfig())(handlerWriting(
		http.StatusOK, `{"token":"access","expiresIn":900,"refreshToken":""}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/metacensus/api/v1/login", nil))
	if len(rec.Result().Cookies()) != 0 {
		t.Error("an empty refresh token should set no cookie")
	}
}
