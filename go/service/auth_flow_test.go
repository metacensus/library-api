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

	"github.com/metacensus/library-api/go/auth"
	contract "github.com/metacensus/library-api/go/contract"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
)

// send drives one request against the mux, attaching a bearer token and a
// refresh cookie when given, and marshalling body with the contract encoder.
func send(t *testing.T, mux http.Handler, method, path, token string, cookie *http.Cookie, body proto.Message) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body != nil {
		raw, err := contract.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		r = httptest.NewRequest(method, routes.Prefix+path, strings.NewReader(string(raw)))
	} else {
		r = httptest.NewRequest(method, routes.Prefix+path, nil)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	return rec
}

// cookiePathMatches reports whether a browser would attach a cookie scoped to
// cookiePath to a request for reqPath, per RFC 6265 §5.1.4.
func cookiePathMatches(cookiePath, reqPath string) bool {
	if cookiePath == reqPath {
		return true
	}
	if !strings.HasPrefix(reqPath, cookiePath) {
		return false
	}
	return strings.HasSuffix(cookiePath, "/") || reqPath[len(cookiePath)] == '/'
}

// refreshCookie returns the mc_refresh cookie a response set, or nil.
func refreshCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mc_refresh" {
			return c
		}
	}
	return nil
}

// TestAuthTokenLifecycle walks the whole session posture: sign-up mints an
// access token with an expiry and an HttpOnly refresh cookie; the cookie
// refreshes into a fresh access token, rotating; and logout revokes the
// lineage so neither the cookie nor the last access token works after.
func TestAuthTokenLifecycle(t *testing.T) {
	_, mux := newTestServer(t)
	c := newClient(t, mux)

	// Sign up.
	user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
	suInterp, suSig := c.sign(user)
	signup := c.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: suInterp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: suSig,
	})
	var session v1.Session
	decode(t, signup, &session)

	// The access token carries an explicit expiry (default 15 minutes).
	if session.GetExpiresIn() != 900 {
		t.Errorf("expires_in = %d, want 900", session.GetExpiresIn())
	}
	// The refresh token never reaches the JSON body — it is in the cookie.
	if session.GetRefreshToken() != "" {
		t.Error("refresh token leaked into the response body")
	}
	cookie := refreshCookie(signup)
	if cookie == nil || cookie.Value == "" {
		t.Fatal("sign-up set no refresh cookie")
	}
	// A browser must attach the cookie to both routes that consume it, not to
	// /refresh alone; cookiePathMatches holds the rule.
	if !cookie.HttpOnly {
		t.Errorf("refresh cookie is not HttpOnly")
	}
	for _, path := range []string{"/refresh", "/logout"} {
		if !cookiePathMatches(cookie.Path, routes.Prefix+path) {
			t.Errorf("refresh cookie Path=%q is not sent to %q", cookie.Path, routes.Prefix+path)
		}
	}

	// The access token authenticates a protected route.
	if self := send(t, mux, "GET", "/self", session.GetToken(), nil, nil); self.Code != http.StatusOK {
		t.Fatalf("get self with access token: %d, body %s", self.Code, self.Body.String())
	}

	// Refresh with the cookie (no bearer token, empty body): a fresh session,
	// rotated cookie, access token still absent from the body.
	refreshed := send(t, mux, "POST", "/refresh", "", cookie, &v1.RefreshRequest{})
	var next v1.Session
	decode(t, refreshed, &next)
	if next.GetToken() == "" || next.GetToken() == session.GetToken() {
		t.Error("refresh did not mint a new access token")
	}
	if next.GetRefreshToken() != "" {
		t.Error("refresh leaked the refresh token into the body")
	}
	rotated := refreshCookie(refreshed)
	if rotated == nil || rotated.Value == cookie.Value {
		t.Fatal("refresh did not rotate the cookie")
	}

	// The rotated access token works; the consumed refresh cookie is now dead.
	if got := send(t, mux, "GET", "/self", next.GetToken(), nil, nil); got.Code != http.StatusOK {
		t.Errorf("get self with rotated token: %d", got.Code)
	}
	if got := send(t, mux, "POST", "/refresh", "", cookie, &v1.RefreshRequest{}); got.Code != http.StatusUnauthorized {
		t.Errorf("replaying the consumed refresh cookie: %d, want 401", got.Code)
	}

	// Log out with the current cookie: the cookie is cleared, and the session
	// is revoked — the last access token and refresh cookie both stop working.
	logout := send(t, mux, "POST", "/logout", "", rotated, &v1.LogoutRequest{})
	if logout.Code != http.StatusOK {
		t.Fatalf("logout: %d, body %s", logout.Code, logout.Body.String())
	}
	if cleared := refreshCookie(logout); cleared == nil || cleared.MaxAge >= 0 {
		t.Error("logout did not clear the refresh cookie")
	}
	if got := send(t, mux, "GET", "/self", next.GetToken(), nil, nil); got.Code != http.StatusUnauthorized {
		t.Errorf("access token after logout: %d, want 401", got.Code)
	}
	if got := send(t, mux, "POST", "/refresh", "", rotated, &v1.RefreshRequest{}); got.Code != http.StatusUnauthorized {
		t.Errorf("refresh after logout: %d, want 401", got.Code)
	}
}

// TestRefreshWithoutCredential: a refresh with neither cookie nor body token is
// a 401, not a 500.
func TestRefreshWithoutCredential(t *testing.T) {
	_, mux := newTestServer(t)
	if got := send(t, mux, "POST", "/refresh", "", nil, &v1.RefreshRequest{}); got.Code != http.StatusUnauthorized {
		t.Fatalf("refresh with no credential: %d, want 401", got.Code)
	}
}

// TestRefreshViaBodyToken is the proxy posture: no cookie, refresh token in the
// body field. It refreshes just the same, proving the contract is
// cookie-agnostic and the adapter is the only thing that knows about cookies.
func TestRefreshViaBodyToken(t *testing.T) {
	_, mux := newTestServer(t)
	c := newClient(t, mux)

	user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
	suInterp, suSig := c.sign(user)
	signup := c.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: suInterp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: suSig,
	})
	cookie := refreshCookie(signup)
	if cookie == nil {
		t.Fatal("sign-up set no refresh cookie")
	}

	// Send the token in the body, no cookie — as a proxy relaying it would.
	got := send(t, mux, "POST", "/refresh", "", nil, &v1.RefreshRequest{RefreshToken: cookie.Value})
	var next v1.Session
	decode(t, got, &next)
	if next.GetToken() == "" {
		t.Error("body-token refresh returned no access token")
	}
}

// errStoreDown is what the down stores below answer with.
var errStoreDown = fmt.Errorf("%w: connection refused", auth.ErrUnavailable)

// downSessions and downChallenges are stores that cannot answer.
type downSessions struct{}

func (downSessions) Issue(context.Context, string) (auth.Tokens, error) {
	return auth.Tokens{}, errStoreDown
}
func (downSessions) IssueWithKey(context.Context, string, string) (auth.Tokens, error) {
	return auth.Tokens{}, errStoreDown
}
func (downSessions) Resolve(context.Context, string) (string, error) { return "", errStoreDown }
func (downSessions) Refresh(context.Context, string) (string, auth.Tokens, error) {
	return "", auth.Tokens{}, errStoreDown
}
func (downSessions) RenewWithKey(context.Context, string) (string, string, auth.Tokens, error) {
	return "", "", auth.Tokens{}, errStoreDown
}
func (downSessions) Revoke(context.Context, string) error { return errStoreDown }

type downChallenges struct{}

func (downChallenges) Issue(context.Context) ([]byte, time.Time, error) {
	return nil, time.Time{}, errStoreDown
}
func (downChallenges) Spend(context.Context, []byte) error { return errStoreDown }

// TestAuthRoutes_StoreUnavailable: a session or challenge store that cannot
// answer is a 503 on every route that reads it, never a 401, so a client keeps
// its tokens.
func TestAuthRoutes_StoreUnavailable(t *testing.T) {
	clientData := `{"challenge":"` + b64.EncodeToString(make([]byte, 32)) + `"}`
	login := &v1.LoginRequest{Assertion: &v1.Signature_Assertion{ClientDataJson: b64.EncodeToString([]byte(clientData))}}
	mux := newInMemory(Config{
		Store:      memstore.New(nil),
		Sessions:   downSessions{},
		Challenges: downChallenges{},
	}).handler(slog.New(slog.DiscardHandler))
	for _, tt := range []struct {
		name   string
		method string
		path   string
		token  string
		body   proto.Message
	}{
		{name: "error - CreateLoginChallenge", method: "POST", path: "/login-challenge", body: &v1.LoginChallengeCreateRequest{}},
		{name: "error - Login", method: "POST", path: "/login", body: login},
		{name: "error - Refresh", method: "POST", path: "/refresh", body: &v1.RefreshRequest{RefreshToken: "r"}},
		{name: "error - Logout", method: "POST", path: "/logout", body: &v1.LogoutRequest{RefreshToken: "r"}},
		{name: "error - a route behind the session", method: "GET", path: "/self", token: "a"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := send(t, mux, tt.method, tt.path, tt.token, nil, tt.body)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"unavailable"`) {
				t.Errorf("status %d body %s, want 503 unavailable", rec.Code, rec.Body.String())
			}
		})
	}
}

// rotatingSessions keeps the last pair a RenewWithKey mints.
type rotatingSessions struct {
	*auth.MemorySessions
	minted auth.Tokens
}

func (r *rotatingSessions) RenewWithKey(ctx context.Context, refresh string) (string, string, auth.Tokens, error) {
	caller, keyID, t, err := r.MemorySessions.RenewWithKey(ctx, refresh)
	r.minted = t
	return caller, keyID, t, err
}

// unreadableUsers is a store whose GetUser fails with err.
type unreadableUsers struct {
	store.Store
	err error
}

func (u unreadableUsers) GetUser(context.Context, string) (*v1.UserSigned, error) {
	return nil, u.err
}

// TestRefresh_AccountGone: a renewal reads the session's account. One the
// store no longer holds, as after a reseed, or holds removed, answers
// account_gone and ends every session of the account, or only its own where
// the sessions cannot end an account's; one it holds renews; one it cannot read
// renews.
func TestRefresh_AccountGone(t *testing.T) {
	tests := []struct {
		name string
		// renewAgainst is the store the renewal reads, given the one Ada signed
		// up in and her id.
		renewAgainst func(t *testing.T, st *memstore.Store, adaID string) store.Store
		// ownOnly hides RevokeCaller from the service, so it ends only the
		// renewed session.
		ownOnly bool
		want    string
	}{
		{name: "success - the account exists", renewAgainst: func(_ *testing.T, st *memstore.Store, _ string) store.Store { return st }},
		{name: "success - the store cannot read the account", renewAgainst: func(_ *testing.T, st *memstore.Store, _ string) store.Store {
			return unreadableUsers{Store: st, err: store.Unavailable}
		}},
		{name: "error - the store no longer holds the account", want: "account_gone", renewAgainst: func(*testing.T, *memstore.Store, string) store.Store {
			return memstore.New(nil)
		}},
		{name: "error - the account was removed", want: "account_gone", renewAgainst: func(t *testing.T, st *memstore.Store, adaID string) store.Store {
			user, err := st.GetUser(t.Context(), adaID)
			if err != nil {
				t.Fatalf("read Ada: %v", err)
			}
			if err := st.RemoveContent(t.Context(), user, &v1.Removal{UserId: adaID, Recorded: user.GetRecorded()}); err != nil {
				t.Fatalf("remove Ada: %v", err)
			}
			return st
		}},
		{name: "error - the sessions cannot end an account's", want: "account_gone", ownOnly: true, renewAgainst: func(*testing.T, *memstore.Store, string) store.Store {
			return memstore.New(nil)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Unix(1_700_000_000, 0).UTC()
			clock := func() time.Time { return now }
			sessions := &rotatingSessions{MemorySessions: auth.NewMemorySessionsWith(auth.MemoryConfig{Now: clock})}
			st := memstore.New(nil)
			c := newClient(t, mount(newInMemory(Config{Store: st, Now: clock, Sessions: sessions})))
			user := &v1.User{Name: "Ada", Email: "ada@example.invalid", Country: "GB"}
			interp, sig := c.sign(user)
			signup := c.do("POST", "/signup", &v1.SignUpRequest{
				Content: user, Interpretation: interp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: sig,
			})
			var session v1.Session
			decode(t, signup, &session)
			c.token = session.GetToken()
			adaID := c.self()
			other, err := sessions.Issue(t.Context(), adaID)
			if err != nil {
				t.Fatalf("open Ada's other session: %v", err)
			}

			var renewing auth.Sessions = sessions
			if tt.ownOnly {
				renewing = struct{ auth.Sessions }{sessions}
			}
			mux := mount(newInMemory(Config{Store: tt.renewAgainst(t, st, adaID), Now: clock, Sessions: renewing}))
			rec := send(t, mux, "POST", "/refresh", "", refreshCookie(signup), &v1.RefreshRequest{})
			if tt.want == "" {
				var renewed v1.Session
				decode(t, rec, &renewed)
				if _, err := sessions.Resolve(t.Context(), renewed.GetToken()); err != nil {
					t.Errorf("the renewed access token does not resolve: %v", err)
				}
				return
			}
			if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"`+tt.want+`"`) {
				t.Fatalf("status %d body %s, want 401 %s", rec.Code, rec.Body.String(), tt.want)
			}
			if _, err := sessions.Resolve(t.Context(), sessions.minted.Access); err == nil {
				t.Error("the refused renewal's access token still resolves")
			}
			if _, _, err := sessions.MemorySessions.Refresh(t.Context(), sessions.minted.Refresh); err == nil {
				t.Error("the refused renewal's refresh token still renews")
			}
			_, err = sessions.Resolve(t.Context(), other.Access)
			if ended := err != nil; ended == tt.ownOnly {
				t.Errorf("Ada's other session ended: %v, want %v", ended, !tt.ownOnly)
			}
		})
	}
}

// revokedKeyStore is a store that reads keyID as revoked, as a reseed that
// keeps an account and changes its keys leaves it, or fails its revocations
// read with err. With corrupt set, it reads the account as holding a key that
// does not decode.
type revokedKeyStore struct {
	store.Store
	keyID   string
	err     error
	corrupt bool
}

func (r revokedKeyStore) ListKeyRevocations(context.Context, string) ([]*v1.KeyRevocationSigned, error) {
	if r.err != nil {
		return nil, r.err
	}
	return []*v1.KeyRevocationSigned{{Content: &v1.KeyRevocation{KeyIds: []string{r.keyID}}}}, nil
}

func (r revokedKeyStore) ListKeys(ctx context.Context, userID string) ([]*v1.KeySigned, error) {
	if r.corrupt {
		return []*v1.KeySigned{{Content: &v1.Key{PublicKey: "not a key"}}}, nil
	}
	return r.Store.ListKeys(ctx, userID)
}

// TestRefresh_KeyGone: a renewal reads the key its session records, the one
// Ada signed up or logged in with. One her account no longer holds live ends
// that session alone and answers account_gone; one it holds renews, as does a
// session that records no key, and one whose keys the store is unavailable
// for. Keys that do not decode end the session and answer internal.
func TestRefresh_KeyGone(t *testing.T) {
	tests := []struct {
		name string
		// login renews the session Ada's login opened, not her sign-up's.
		login bool
		// keyless renews a session that records no key.
		keyless bool
		// renewAgainst is the store the renewal reads, given the one Ada signed
		// up in and her key.
		renewAgainst func(st store.Store, keyID string) store.Store
		// status is the refusal's, 401 when unset.
		status int
		want   string
	}{
		{name: "success - the key is live", renewAgainst: func(st store.Store, _ string) store.Store { return st }},
		{name: "success - the session records no key", keyless: true, renewAgainst: func(st store.Store, keyID string) store.Store {
			return revokedKeyStore{Store: st, keyID: keyID}
		}},
		{name: "success - the store cannot read the keys", renewAgainst: func(st store.Store, _ string) store.Store {
			return revokedKeyStore{Store: st, err: store.Unavailable}
		}},
		{name: "error - a key does not decode", status: http.StatusInternalServerError, want: "internal", renewAgainst: func(st store.Store, _ string) store.Store {
			return revokedKeyStore{Store: st, corrupt: true}
		}},
		{name: "error - the sign-up key is gone", want: "account_gone", renewAgainst: func(st store.Store, keyID string) store.Store {
			return revokedKeyStore{Store: st, keyID: keyID}
		}},
		{name: "error - the login key is gone", login: true, want: "account_gone", renewAgainst: func(st store.Store, keyID string) store.Store {
			return revokedKeyStore{Store: st, keyID: keyID}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Unix(1_700_000_000, 0).UTC()
			clock := func() time.Time { return now }
			sessions := &rotatingSessions{MemorySessions: auth.NewMemorySessionsWith(auth.MemoryConfig{Now: clock})}
			st := memstore.New(nil)
			c := newClient(t, mount(newInMemory(Config{Store: st, Now: clock, Sessions: sessions})))
			user := &v1.User{Name: "Ada", Email: "ada@example.invalid", Country: "GB"}
			interp, sig := c.sign(user)
			opened := c.do("POST", "/signup", &v1.SignUpRequest{
				Content: user, Interpretation: interp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: sig,
			})
			var session v1.Session
			decode(t, opened, &session)
			c.token = session.GetToken()
			adaID := c.self()
			if tt.login {
				opened = c.login()
				wantStatus(t, opened, http.StatusOK, "")
			}
			cookie := refreshCookie(opened)
			keyless, err := sessions.Issue(t.Context(), adaID)
			if err != nil {
				t.Fatalf("open Ada's keyless session: %v", err)
			}
			if tt.keyless {
				cookie = &http.Cookie{Name: cookie.Name, Value: keyless.Refresh}
			}

			mux := mount(newInMemory(Config{Store: tt.renewAgainst(st, c.keyID()), Now: clock, Sessions: sessions}))
			rec := send(t, mux, "POST", "/refresh", "", cookie, &v1.RefreshRequest{})
			if tt.want == "" {
				var renewed v1.Session
				decode(t, rec, &renewed)
				if _, err := sessions.Resolve(t.Context(), renewed.GetToken()); err != nil {
					t.Errorf("the renewed access token does not resolve: %v", err)
				}
				return
			}
			status := tt.status
			if status == 0 {
				status = http.StatusUnauthorized
			}
			wantStatus(t, rec, status, tt.want)
			if _, err := sessions.Resolve(t.Context(), sessions.minted.Access); err == nil {
				t.Error("the refused renewal's access token still resolves")
			}
			if _, err := sessions.Resolve(t.Context(), keyless.Access); err != nil {
				t.Errorf("Ada's keyless session ended: %v", err)
			}
		})
	}
}

// TestLogin_KeyGone: a login reads the account's keys once the store has
// authenticated it, to record the key the session opens with. A key revoked
// between the two answers unauthenticated, keys the store is unavailable for
// answer 503, and keys that do not decode answer internal; none issues a
// session.
func TestLogin_KeyGone(t *testing.T) {
	tests := []struct {
		name string
		// loginAgainst is the store the login reads, given the one Ada signed up
		// in and her key.
		loginAgainst func(st store.Store, keyID string) store.Store
		status       int
		want         string
	}{
		{name: "success - the key is live", loginAgainst: func(st store.Store, _ string) store.Store { return st }, status: http.StatusOK},
		{name: "error - the key is revoked after it authenticates", status: http.StatusUnauthorized, want: "unauthenticated", loginAgainst: func(st store.Store, keyID string) store.Store {
			return revokedKeyStore{Store: st, keyID: keyID}
		}},
		{name: "error - the keys read is unavailable", status: http.StatusServiceUnavailable, want: "unavailable", loginAgainst: func(st store.Store, _ string) store.Store {
			return revokedKeyStore{Store: st, err: store.Unavailable}
		}},
		{name: "error - a key does not decode", status: http.StatusInternalServerError, want: "internal", loginAgainst: func(st store.Store, _ string) store.Store {
			return revokedKeyStore{Store: st, corrupt: true}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Unix(1_700_000_000, 0).UTC()
			clock := func() time.Time { return now }
			challenges := auth.NewMemoryChallenges(auth.ChallengeConfig{Now: clock})
			st := memstore.New(nil)
			c := newClient(t, mount(newInMemory(Config{Store: st, Now: clock, Challenges: challenges})))
			user := &v1.User{Name: "Ada", Email: "ada@example.invalid", Country: "GB"}
			interp, sig := c.sign(user)
			wantStatus(t, c.do("POST", "/signup", &v1.SignUpRequest{
				Content: user, Interpretation: interp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: sig,
			}), http.StatusOK, "")

			sessions := &mintingSessions{MemorySessions: auth.NewMemorySessionsWith(auth.MemoryConfig{Now: clock})}
			c.mux = mount(newInMemory(Config{Store: tt.loginAgainst(st, c.keyID()), Now: clock, Sessions: sessions, Challenges: challenges}))
			c.token = ""
			rec := c.login()
			wantStatus(t, rec, tt.status, tt.want)
			if issued := sessions.minted.Access != ""; issued != (tt.status == http.StatusOK) {
				t.Errorf("a session issued: %v, want %v", issued, tt.status == http.StatusOK)
			}
		})
	}
}
