package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
	"github.com/metacensus/library-api/go/contract"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// requestRig is a server holding key requests on a clock the test moves, two
// accounts, Ada and Bob, and a device with no account asking to add its key to
// Ada's, holding its session secret.
type requestRig struct {
	t             *testing.T
	now           time.Time
	mem           *memstore.Store
	mux           http.Handler
	ada, bob, dev *client
	adaID         string
	secret        string
}

func newRequestRig(t *testing.T, limits RateLimits) *requestRig {
	t.Helper()
	rig := &requestRig{t: t, now: testNow, secret: aKeyRequestID()}
	clock := func() time.Time { return rig.now }
	rig.mem = memstore.New(nil).WithClock(clock)
	rig.mux = mount(newInMemory(Config{Store: rig.mem, KeyRequests: rig.mem, Now: clock, RateLimits: limits}))
	rig.ada, rig.bob, rig.dev = newClient(t, rig.mux), newClient(t, rig.mux), newClient(t, rig.mux)
	signUpAs(t, rig.ada, "Ada", "ada@example.com")
	signUpAs(t, rig.bob, "Bob", "bob@example.com")
	rig.adaID = userIDOf(t, rig.ada)
	return rig
}

// requestCredential is the credential id of the device's key.
const requestCredential = "credential"

const chromeOnWindows = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"

// aKeyRequestID is a fresh key request id, as a signed-in browser mints one.
func aKeyRequestID() string {
	b := make([]byte, keyRequestIDBytes)
	_, _ = rand.Read(b)
	return b64.EncodeToString(b)
}

// draft is the device's request to add its key to userID, under id, with
// its session secret's verifier.
func (r *requestRig) draft(id, userID string) *v1.KeyRequestCreateRequest {
	r.t.Helper()
	content := &v1.Key{PublicKey: r.dev.publicKey(), CredentialId: requestCredential, UserId: userID}
	_, sig := r.dev.sign(content)
	verifier, ok := sessionVerifier(r.secret)
	if !ok {
		r.t.Fatal("the rig's session secret is not 32 bytes")
	}
	return &v1.KeyRequestCreateRequest{
		KeyRequestId: id, UserId: userID, PublicKey: content.GetPublicKey(), CredentialId: content.GetCredentialId(),
		Possession:      &v1.KeyRequest_Possession{Assertion: sig.GetAssertion(), Time: sig.GetTime()},
		SessionVerifier: verifier,
	}
}

// post is the device posting req from an address in 192.0.2.0/24 with the
// User-Agent ua.
func (r *requestRig) post(req *v1.KeyRequestCreateRequest, ua string) *httptest.ResponseRecorder {
	r.t.Helper()
	raw, err := contract.Marshal(req)
	if err != nil {
		r.t.Fatal(err)
	}
	hr := httptest.NewRequest("POST", routes.Prefix+"/key-request", strings.NewReader(string(raw)))
	hr.Header.Set("User-Agent", ua)
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, hr)
	return rec
}

// posted is the device's request to add its key to Ada's account, as stored.
func (r *requestRig) posted() *v1.KeyRequest {
	r.t.Helper()
	var kr v1.KeyRequest
	decode(r.t, r.post(r.draft(aKeyRequestID(), r.adaID), chromeOnWindows), &kr)
	return &kr
}

func (r *requestRig) get(c *client, id string) *httptest.ResponseRecorder {
	r.t.Helper()
	return c.do("GET", "/key-request/"+id, nil)
}

// trade is the device trading the request under id for a session with its
// secret.
func (r *requestRig) trade(id string) *httptest.ResponseRecorder {
	r.t.Helper()
	return r.tradeWith(id, r.secret)
}

func (r *requestRig) tradeWith(id, secret string) *httptest.ResponseRecorder {
	r.t.Helper()
	return r.dev.do("POST", "/key-request/"+id+"/session", &v1.KeyRequestSessionCreateRequest{SessionSecret: secret})
}

// approve is Ada enrolling the request's key through CreateKey, its
// possession copied from the request.
func (r *requestRig) approve(kr *v1.KeyRequest) {
	r.t.Helper()
	content := &v1.Key{PublicKey: kr.GetPublicKey(), CredentialId: kr.GetCredentialId(), UserId: kr.GetUserId()}
	interp, userSig := r.ada.sign(content)
	keyID, err := keyIDOf(kr.GetPublicKey())
	if err != nil {
		r.t.Fatal(err)
	}
	possession := &v1.Signature{KeyId: keyID, Time: kr.GetPossession().GetTime(), Assertion: kr.GetPossession().GetAssertion()}
	decode(r.t, r.ada.do("POST", "/self/key", &v1.KeyCreateRequest{Content: content, Interpretation: interp, UserSignature: userSig, Possession: possession}), &v1.KeySigned{})
}

// revokeDevice is Ada revoking the device's key.
func (r *requestRig) revokeDevice() {
	r.t.Helper()
	decode(r.t, r.ada.do("POST", "/self/key-revocation", revoke(r.ada, r.adaID, r.dev.keyID())), &v1.KeyRevocationSigned{})
	logIn(r.t, r.ada)
}

// removeAda removes Ada's account's content.
func (r *requestRig) removeAda() {
	r.t.Helper()
	user, err := r.mem.GetUser(r.t.Context(), r.adaID)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.mem.RemoveContent(r.t.Context(), user, &v1.Removal{UserId: r.adaID, Recorded: timestamppb.New(r.now)}); err != nil {
		r.t.Fatal(err)
	}
}

func TestKeyRequestRoutes_CreateKeyRequest(t *testing.T) {
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p384Public, err := signing.EncodePublicKey(&p384.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		mutate func(r *requestRig, req *v1.KeyRequestCreateRequest)
		status int
		code   string
	}{
		{name: "success", status: http.StatusOK},
		{name: "error - the id is not base64url", mutate: func(_ *requestRig, req *v1.KeyRequestCreateRequest) { req.KeyRequestId = strings.Repeat("!", 43) }, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - the id is 31 bytes", mutate: func(_ *requestRig, req *v1.KeyRequestCreateRequest) {
			req.KeyRequestId = b64.EncodeToString(make([]byte, 31))
		}, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - the id is absent", mutate: func(_ *requestRig, req *v1.KeyRequestCreateRequest) { req.KeyRequestId = "" }, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - public_key is not P-256", mutate: func(_ *requestRig, req *v1.KeyRequestCreateRequest) { req.PublicKey = p384Public }, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - the session verifier is 31 bytes", mutate: func(_ *requestRig, req *v1.KeyRequestCreateRequest) {
			req.SessionVerifier = b64.EncodeToString(make([]byte, 31))
		}, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - the session verifier is absent", mutate: func(_ *requestRig, req *v1.KeyRequestCreateRequest) { req.SessionVerifier = "" }, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - credential_id absent", mutate: func(_ *requestRig, req *v1.KeyRequestCreateRequest) { req.CredentialId = "" }, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - the request names no account", mutate: func(r *requestRig, req *v1.KeyRequestCreateRequest) {
			*req = *r.draft(req.GetKeyRequestId(), store.NewID(store.UserID))
		}, status: http.StatusNotFound, code: "account_not_found"},
		{name: "error - the request's user id is not an id", mutate: func(_ *requestRig, req *v1.KeyRequestCreateRequest) { req.UserId = "ada" }, status: http.StatusNotFound, code: "account_not_found"},
		{name: "error - the request names a removed account", mutate: func(r *requestRig, _ *v1.KeyRequestCreateRequest) { r.removeAda() }, status: http.StatusNotFound, code: "account_not_found"},
		{name: "error - the possession is over another account", mutate: func(r *requestRig, req *v1.KeyRequestCreateRequest) {
			req.Possession = r.draft(req.GetKeyRequestId(), userIDOf(r.t, r.bob)).GetPossession()
		}, status: http.StatusBadRequest, code: "signature_invalid"},
		{name: "error - the possession is absent", mutate: func(_ *requestRig, req *v1.KeyRequestCreateRequest) { req.Possession = nil }, status: http.StatusBadRequest, code: "signature_invalid"},
		{name: "error - the possession is past the window", mutate: func(r *requestRig, _ *v1.KeyRequestCreateRequest) {
			r.now = r.now.Add(store.SignatureWindow + time.Second)
		}, status: http.StatusBadRequest, code: "signature_stale"},
		{name: "error - a live request holds the key", mutate: func(r *requestRig, _ *v1.KeyRequestCreateRequest) {
			wantStatus(r.t, r.post(r.draft(aKeyRequestID(), r.adaID), chromeOnWindows), http.StatusOK, "")
		}, status: http.StatusConflict, code: "already_exists"},
		{name: "error - a live request holds the id", mutate: func(r *requestRig, req *v1.KeyRequestCreateRequest) {
			device := r.dev
			r.dev = newClient(r.t, r.mux)
			wantStatus(r.t, r.post(r.draft(req.GetKeyRequestId(), r.adaID), chromeOnWindows), http.StatusOK, "")
			r.dev = device
		}, status: http.StatusConflict, code: "already_exists"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newRequestRig(t, RateLimits{})
			req := rig.draft(aKeyRequestID(), rig.adaID)
			if tt.mutate != nil {
				tt.mutate(rig, req)
			}
			rec := rig.post(req, chromeOnWindows)
			wantStatus(t, rec, tt.status, tt.code)
			if tt.code != "" {
				return
			}
			var kr v1.KeyRequest
			decode(t, rec, &kr)
			if kr.GetId() != req.GetKeyRequestId() || kr.GetUserId() != rig.adaID || kr.GetPublicKey() != req.GetPublicKey() || kr.GetCredentialId() != req.GetCredentialId() || kr.GetPossession() == nil {
				t.Errorf("answered %v, want the request posted", &kr)
			}
			if kr.GetState() != v1.KeyRequest_Pending || kr.GetCallerNetwork() != "" {
				t.Errorf("state %v, caller network %q, want Pending and none", kr.GetState(), kr.GetCallerNetwork())
			}
			if kr.GetUserAgent() != chromeOnWindows || kr.GetNetwork() != "192.0.2.0/24" {
				t.Errorf("user agent %q, network %q, want the requester observed", kr.GetUserAgent(), kr.GetNetwork())
			}
			if !kr.GetRecorded().AsTime().Equal(rig.now) || !kr.GetExpires().AsTime().Equal(rig.now.Add(10*time.Minute)) {
				t.Errorf("recorded %v, expires %v, want now and ten minutes on", kr.GetRecorded().AsTime(), kr.GetExpires().AsTime())
			}
		})
	}
}

// An expired request's id may be posted again. The first is posted the
// signature window before the test client signs, and the second as it
// expires, the window after, so both possessions are timely.
func TestKeyRequestRoutes_CreateKeyRequestAfterExpiry(t *testing.T) {
	rig := newRequestRig(t, RateLimits{})
	rig.now = testNow.Add(-store.SignatureWindow)
	kr := rig.posted()
	rig.now = kr.GetExpires().AsTime()
	rig.dev = newClient(t, rig.mux)
	wantStatus(t, rig.post(rig.draft(kr.GetId(), rig.adaID), chromeOnWindows), http.StatusOK, "")
}

func TestKeyRequestRoutes_GetKeyRequest(t *testing.T) {
	for _, tt := range []struct {
		name    string
		get     func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder
		status  int
		code    string
		state   v1.KeyRequest_State
		reduced bool // only the id, expires and state
	}{
		{
			name:   "success - the account reads a Pending request whole",
			get:    func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder { return r.get(r.ada, kr.GetId()) },
			status: http.StatusOK, state: v1.KeyRequest_Pending,
		},
		{
			name: "success - the account reads an Approved request whole",
			get: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				return r.get(r.ada, kr.GetId())
			},
			status: http.StatusOK, state: v1.KeyRequest_Approved,
		},
		{
			name: "success - a caller with no session reads an Approved request's state",
			get: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				return r.get(r.dev, kr.GetId())
			},
			status: http.StatusOK, state: v1.KeyRequest_Approved, reduced: true,
		},
		{
			name: "success - another account reads an Approved request's state",
			get: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				return r.get(r.bob, kr.GetId())
			},
			status: http.StatusOK, state: v1.KeyRequest_Approved, reduced: true,
		},
		{
			name: "success - the account reads Pending once the key is revoked",
			get: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				r.revokeDevice()
				return r.get(r.ada, kr.GetId())
			},
			status: http.StatusOK, state: v1.KeyRequest_Pending,
		},
		{
			name:   "error - a caller with no session reads a Pending request",
			get:    func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder { return r.get(r.dev, kr.GetId()) },
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name:   "error - another account reads a Pending request",
			get:    func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder { return r.get(r.bob, kr.GetId()) },
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name: "error - another account reads a request whose key was revoked",
			get: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				r.revokeDevice()
				return r.get(r.bob, kr.GetId())
			},
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name:   "error - no request has the id",
			get:    func(r *requestRig, _ *v1.KeyRequest) *httptest.ResponseRecorder { return r.get(r.ada, aKeyRequestID()) },
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name:   "error - the id is not 32 bytes",
			get:    func(r *requestRig, _ *v1.KeyRequest) *httptest.ResponseRecorder { return r.get(r.ada, "short") },
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name: "error - the request has expired",
			get: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.now = r.now.Add(keyRequestTTL)
				return r.get(r.ada, kr.GetId())
			},
			status: http.StatusNotFound, code: "not_found",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newRequestRig(t, RateLimits{})
			kr := rig.posted()
			rec := tt.get(rig, kr)
			wantStatus(t, rec, tt.status, tt.code)
			if tt.code != "" {
				return
			}
			var got v1.KeyRequest
			decode(t, rec, &got)
			if got.GetState() != tt.state || got.GetId() != kr.GetId() || !got.GetExpires().AsTime().Equal(kr.GetExpires().AsTime()) {
				t.Errorf("read %v, want the request's id and expiry, %v", &got, tt.state)
			}
			if tt.reduced {
				if got.GetUserId() != "" || got.GetPublicKey() != "" || got.GetPossession() != nil || got.GetNetwork() != "" || got.GetRecorded() != nil || got.GetCallerNetwork() != "" {
					t.Errorf("read %v, want only the id, expires and state", &got)
				}
				return
			}
			if got.GetUserId() != rig.adaID || got.GetPublicKey() != kr.GetPublicKey() || got.GetNetwork() != "192.0.2.0/24" || got.GetCallerNetwork() != "192.0.2.0/24" {
				t.Errorf("read %v, want the whole request with the reader's network", &got)
			}
		})
	}
}

func TestKeyRequestRoutes_CreateKeyRequestSession(t *testing.T) {
	for _, tt := range []struct {
		name   string
		trade  func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder
		status int
		code   string
	}{
		{
			name: "success - an Approved request, with no session",
			trade: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				return r.trade(kr.GetId())
			},
			status: http.StatusOK,
		},
		{
			name:   "error - a Pending request",
			trade:  func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder { return r.trade(kr.GetId()) },
			status: http.StatusUnprocessableEntity, code: "invalid_content",
		},
		{
			name: "error - a request whose key was revoked",
			trade: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				r.revokeDevice()
				return r.trade(kr.GetId())
			},
			status: http.StatusUnprocessableEntity, code: "invalid_content",
		},
		{
			name: "error - a request whose session was taken",
			trade: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				wantStatus(r.t, r.trade(kr.GetId()), http.StatusOK, "")
				return r.trade(kr.GetId())
			},
			status: http.StatusConflict, code: "already_exists",
		},
		{
			name: "error - a removed account",
			trade: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				r.removeAda()
				return r.trade(kr.GetId())
			},
			status: http.StatusNotFound, code: "account_not_found",
		},
		{
			name: "error - another device's secret",
			trade: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				return r.tradeWith(kr.GetId(), aKeyRequestID())
			},
			status: http.StatusUnauthorized, code: "unauthenticated",
		},
		{
			name: "error - a secret that is not 32 bytes",
			trade: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				return r.tradeWith(kr.GetId(), "short")
			},
			status: http.StatusUnauthorized, code: "unauthenticated",
		},
		{
			name:   "error - no request has the id",
			trade:  func(r *requestRig, _ *v1.KeyRequest) *httptest.ResponseRecorder { return r.trade(aKeyRequestID()) },
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name:   "error - the id is not 32 bytes",
			trade:  func(r *requestRig, _ *v1.KeyRequest) *httptest.ResponseRecorder { return r.trade("short") },
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name: "error - the request has expired",
			trade: func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder {
				r.approve(kr)
				r.now = r.now.Add(keyRequestTTL)
				return r.trade(kr.GetId())
			},
			status: http.StatusNotFound, code: "not_found",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newRequestRig(t, RateLimits{})
			rec := tt.trade(rig, rig.posted())
			wantStatus(t, rec, tt.status, tt.code)
			if tt.code != "" {
				return
			}
			var session v1.Session
			decode(t, rec, &session)
			if session.GetToken() == "" || session.GetRefreshToken() != "" || refreshCookie(rec) == nil {
				t.Errorf("answered %v, want an access token, and the refresh token in its cookie", &session)
			}
			rig.dev.token = session.GetToken()
			var self v1.UserSigned
			decode(t, rig.dev.do("GET", "/self", nil), &self)
			if self.GetId() != rig.adaID {
				t.Errorf("the session is %s's, want Ada's", self.GetId())
			}
		})
	}
}

// issueThen is Sessions that runs then once it issues a session, as a
// revocation or a removal racing the trade would, and keeps the tokens it
// issued. With fail set, its first IssueWithKey fails as a backend that cannot
// answer. Its Revoke, as a store's would, ends nothing under a cancelled
// context.
type issueThen struct {
	auth.Sessions
	then   func()
	fail   bool
	issued auth.Tokens
}

func (s *issueThen) IssueWithKey(ctx context.Context, userID, keyID string) (auth.Tokens, error) {
	if s.fail {
		s.fail = false
		return auth.Tokens{}, auth.ErrUnavailable
	}
	t, err := s.Sessions.IssueWithKey(ctx, userID, keyID)
	s.issued = t
	if s.then != nil {
		s.then()
	}
	return t, err
}

func (s *issueThen) Revoke(ctx context.Context, refresh string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.Sessions.Revoke(ctx, refresh)
}

// handlersOn is a server of the device's own over the rig's stores, its
// Sessions wrapped in s.
func (r *requestRig) handlersOn(s *issueThen) *Handlers {
	h := newInMemory(Config{Store: r.mem, KeyRequests: r.mem, Now: func() time.Time { return r.now }})
	s.Sessions = h.sessions
	h.sessions = s
	return h
}

// tradeOn is the device trading kr through handlersOn(s).
func (r *requestRig) tradeOn(s *issueThen, kr *v1.KeyRequest) (*Handlers, *httptest.ResponseRecorder) {
	r.t.Helper()
	h := r.handlersOn(s)
	dev := newClient(r.t, mount(h))
	return h, dev.do("POST", "/key-request/"+kr.GetId()+"/session", &v1.KeyRequestSessionCreateRequest{SessionSecret: r.secret})
}

// A trade whose key is revoked, or whose account is removed, as its session is
// issued keeps no session.
func TestKeyRequestRoutes_CreateKeyRequestSessionRaces(t *testing.T) {
	for _, tt := range []struct {
		name   string
		race   func(r *requestRig)
		status int
		code   string
	}{
		{"error - the key is revoked", (*requestRig).revokeDevice, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - the account is removed", (*requestRig).removeAda, http.StatusNotFound, "account_not_found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newRequestRig(t, RateLimits{})
			kr := rig.posted()
			rig.approve(kr)
			s := &issueThen{then: func() { tt.race(rig) }}
			h, rec := rig.tradeOn(s, kr)
			wantStatus(t, rec, tt.status, tt.code)
			if _, err := h.sessions.Resolve(t.Context(), s.issued.Access); err == nil {
				t.Error("the refused trade's session still resolves")
			}
		})
	}
}

// A trade whose session cannot be issued leaves the request to trade again.
func TestKeyRequestRoutes_CreateKeyRequestSessionIssueFails(t *testing.T) {
	rig := newRequestRig(t, RateLimits{})
	kr := rig.posted()
	rig.approve(kr)
	_, rec := rig.tradeOn(&issueThen{fail: true}, kr)
	wantStatus(t, rec, http.StatusServiceUnavailable, "unavailable")
	wantStatus(t, rig.trade(kr.GetId()), http.StatusOK, "")
}

// A trade refused once its session is issued ends that session even after
// the caller has gone away.
func TestKeyRequestRoutes_CreateKeyRequestSessionEndsAfterTheCallerGoes(t *testing.T) {
	rig := newRequestRig(t, RateLimits{})
	kr := rig.posted()
	rig.approve(kr)
	ctx, cancel := context.WithCancel(t.Context())
	s := &issueThen{then: func() { cancel(); rig.revokeDevice() }}
	h := rig.handlersOn(s)
	if _, err := h.CreateKeyRequestSession(ctx, &v1.KeyRequestSessionCreateRequest{KeyRequestId: kr.GetId(), SessionSecret: rig.secret}); err == nil {
		t.Fatal("the trade answered a session, want it refused")
	}
	if _, err := h.sessions.Resolve(t.Context(), s.issued.Access); err == nil {
		t.Error("the refused trade's session still resolves")
	}
}

// A request for a key already on the account is refused with key_on_account:
// an enrolled key needs no request, whether or not the request that approved
// it still lives. The first request is posted the signature window before the
// test client signs, and approved; the second is posted at once, or as the
// first expires, the window after, so both possessions are timely.
func TestKeyRequestRoutes_CreateKeyRequestForAKeyOnTheAccount(t *testing.T) {
	for _, tt := range []struct {
		name string
		// expire moves the clock to the approving request's expiry.
		expire bool
	}{
		{name: "error - the approving request still lives"},
		{name: "error - the approving request has expired", expire: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newRequestRig(t, RateLimits{})
			rig.now = testNow.Add(-store.SignatureWindow)
			kr := rig.posted()
			rig.approve(kr)
			if tt.expire {
				rig.now = kr.GetExpires().AsTime()
			}
			rec := rig.post(rig.draft(aKeyRequestID(), rig.adaID), chromeOnWindows)
			wantStatus(t, rec, http.StatusConflict, "key_on_account")
		})
	}
}

// A request for a key another live request holds is refused, under any id
// and session verifier, and only the request that holds it trades.
func TestKeyRequestRoutes_CreateKeyRequestRefusesAHeldKey(t *testing.T) {
	rig := newRequestRig(t, RateLimits{})
	kr := rig.posted()
	second := rig.draft(aKeyRequestID(), rig.adaID)
	second.Possession = kr.GetPossession()
	rig.secret = aKeyRequestID()
	verifier, ok := sessionVerifier(rig.secret)
	if !ok {
		t.Fatal("the second secret is not 32 bytes")
	}
	second.SessionVerifier = verifier
	wantStatus(t, rig.post(second, chromeOnWindows), http.StatusConflict, "already_exists")

	rig.approve(kr)
	wantStatus(t, rig.trade(second.GetKeyRequestId()), http.StatusNotFound, "not_found")
}

// A trade with another device's secret ends the session it was issued, and
// leaves the request to the device that made it.
func TestKeyRequestRoutes_CreateKeyRequestSessionNeedsTheSecret(t *testing.T) {
	rig := newRequestRig(t, RateLimits{})
	kr := rig.posted()
	rig.approve(kr)
	own := rig.secret
	rig.secret = aKeyRequestID()
	s := &issueThen{}
	h, rec := rig.tradeOn(s, kr)
	wantStatus(t, rec, http.StatusUnauthorized, "unauthenticated")
	if _, err := h.sessions.Resolve(t.Context(), s.issued.Access); err == nil {
		t.Error("the refused trade's session still resolves")
	}
	rig.secret = own
	wantStatus(t, rig.trade(kr.GetId()), http.StatusOK, "")
}

// A trade that loses the spend to another ends the session it was issued.
func TestKeyRequestRoutes_CreateKeyRequestSessionLosesTheSpend(t *testing.T) {
	rig := newRequestRig(t, RateLimits{})
	kr := rig.posted()
	rig.approve(kr)
	s := &issueThen{then: func() { wantStatus(rig.t, rig.trade(kr.GetId()), http.StatusOK, "") }}
	h, rec := rig.tradeOn(s, kr)
	wantStatus(t, rec, http.StatusConflict, "already_exists")
	if _, err := h.sessions.Resolve(t.Context(), s.issued.Access); err == nil {
		t.Error("the losing trade's session still resolves")
	}
}

// Without a store for key requests, every route answers 503.
func TestKeyRequestRoutes_WithoutAStore(t *testing.T) {
	_, mux := newTestServer(t)
	dev := newClient(t, mux)
	id := aKeyRequestID()
	for _, tt := range []struct {
		name string
		rec  *httptest.ResponseRecorder
	}{
		{"CreateKeyRequest", dev.do("POST", "/key-request", &v1.KeyRequestCreateRequest{KeyRequestId: id})},
		{"GetKeyRequest", dev.do("GET", "/key-request/"+id, nil)},
		{"CreateKeyRequestSession", dev.do("POST", "/key-request/"+id+"/session", &v1.KeyRequestSessionCreateRequest{})},
	} {
		t.Run(tt.name, func(t *testing.T) { wantStatus(t, tt.rec, http.StatusServiceUnavailable, "unavailable") })
	}
}

func TestKeyRequestRoutes_RateLimits(t *testing.T) {
	for _, tt := range []struct {
		name   string
		limits RateLimits
		spent  int // hits the rig's setup already counted
		hit    func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder
	}{
		{
			name:   "CreateKeyRequest per address",
			limits: RateLimits{KeyRequestPerIP: Rate{2, time.Minute}},
			spent:  1,
			hit: func(r *requestRig, _ *v1.KeyRequest) *httptest.ResponseRecorder {
				return r.post(r.draft(aKeyRequestID(), r.adaID), chromeOnWindows)
			},
		},
		{
			name:   "GetKeyRequest per request",
			limits: RateLimits{KeyRequestPerRequest: Rate{2, time.Minute}},
			hit:    func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder { return r.get(r.ada, kr.GetId()) },
		},
		{
			name:   "CreateKeyRequestSession per request",
			limits: RateLimits{KeyRequestSessionPerRequest: Rate{2, time.Minute}},
			hit:    func(r *requestRig, kr *v1.KeyRequest) *httptest.ResponseRecorder { return r.trade(kr.GetId()) },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newRequestRig(t, tt.limits)
			kr := rig.posted()
			for range 2 - tt.spent {
				if rec := tt.hit(rig, kr); rec.Code == http.StatusTooManyRequests {
					t.Fatalf("refused before its rate: %s", rec.Body.String())
				}
			}
			wantStatus(t, tt.hit(rig, kr), http.StatusTooManyRequests, "rate_limited")
			rig.now = rig.now.Add(time.Minute)
			if rec := tt.hit(rig, kr); rec.Code == http.StatusTooManyRequests {
				t.Errorf("refused after its window: %s", rec.Body.String())
			}
		})
	}
}

// A login by a key only a live request holds answers unauthenticated, so no
// client drops a passkey about to join an account; once the request expires,
// the key is unknown.
func TestKeyRequestRoutes_Login(t *testing.T) {
	for _, tt := range []struct {
		name     string
		move     func(r *requestRig)
		want     string
		stranger bool // the login is by a key no account and no request holds
	}{
		{name: "error - a live request holds the key", want: "unauthenticated", move: func(*requestRig) {}},
		{name: "error - the request holding the key has expired", want: "unknown_key", move: func(r *requestRig) {
			r.now = r.now.Add(keyRequestTTL)
		}},
		{name: "error - a live request holds another key", want: "unknown_key", stranger: true, move: func(*requestRig) {}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newRequestRig(t, RateLimits{})
			rig.posted()
			tt.move(rig)
			login := rig.dev
			if tt.stranger {
				login = newClient(t, rig.mux)
			}
			wantStatus(t, login.login(), http.StatusUnauthorized, tt.want)
		})
	}
}

// failingRequestHolds is a key-request store that cannot say whether a
// request holds a key.
type failingRequestHolds struct{ store.KeyRequests }

func (failingRequestHolds) KeyRequestHoldsKey(context.Context, []string) (bool, error) {
	return false, store.Unavailable
}

// When the key-request store cannot say whether a request holds the key,
// Login answers unauthenticated, never unknown_key.
func TestKeyRequestRoutes_LoginWhenRequestsFail(t *testing.T) {
	c := newClient(t, mount(newInMemory(Config{Store: memstore.New(nil), KeyRequests: failingRequestHolds{}})))
	wantStatus(t, c.login(), http.StatusUnauthorized, "unauthenticated")
}

// TestKeyRequest_AddsAKey walks the add through the routes: the device posts
// its key for Ada's account, Ada reads the request and enrols the key through
// CreateKey with the possession copied, the device sees it Approved and trades
// it for a session, and it may log in with the key.
func TestKeyRequest_AddsAKey(t *testing.T) {
	rig := newRequestRig(t, RateLimits{})
	id := aKeyRequestID()

	wantStatus(t, rig.get(rig.ada, id), http.StatusNotFound, "not_found")
	wantStatus(t, rig.post(rig.draft(id, rig.adaID), chromeOnWindows), http.StatusOK, "")

	var read v1.KeyRequest
	decode(t, rig.get(rig.ada, id), &read)
	if read.GetState() != v1.KeyRequest_Pending || read.GetUserAgent() != chromeOnWindows {
		t.Fatalf("Ada reads %v, want the device's Pending request", &read)
	}
	wantStatus(t, rig.get(rig.dev, id), http.StatusNotFound, "not_found")

	rig.approve(&read)

	var seen v1.KeyRequest
	decode(t, rig.get(rig.dev, id), &seen)
	if seen.GetState() != v1.KeyRequest_Approved {
		t.Fatalf("after the key is enrolled the device reads %v, want Approved", seen.GetState())
	}

	var session v1.Session
	decode(t, rig.trade(id), &session)
	rig.dev.token = session.GetToken()
	decode(t, rig.dev.do("GET", "/self", nil), &v1.UserSigned{})

	rig.dev.token = ""
	wantStatus(t, rig.dev.login(), http.StatusOK, "")
}

func TestCoarseNetwork(t *testing.T) {
	for _, tt := range []struct{ ip, want string }{
		{"203.0.113.77", "203.0.113.0/24"},
		{"::ffff:203.0.113.77", "203.0.113.0/24"},
		{"2001:db8:1234:5678::1", "2001:db8:1234::/48"},
		{"fe80::1%eth0", "fe80::/48"},
		{"", ""},
		{"not an address", ""},
	} {
		t.Run(tt.ip, func(t *testing.T) {
			if got := coarseNetwork(tt.ip); got != tt.want {
				t.Errorf("coarseNetwork(%q) = %q, want %q", tt.ip, got, tt.want)
			}
		})
	}
}

func TestClipUserAgent(t *testing.T) {
	for _, tt := range []struct {
		name, ua string
		want     int // the clipped length in bytes
	}{
		{"short", "curl/8.7.1", 10},
		{"512 bytes", strings.Repeat("a", 512), 512},
		{"over 512 bytes", strings.Repeat("a", 600), 512},
		{"cut inside a character", strings.Repeat("a", 511) + "é", 511},
		{"invalid UTF-8 dropped", "a\xffb", 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := clipUserAgent(tt.ua); len(got) != tt.want {
				t.Errorf("clipUserAgent = %d bytes, want %d", len(got), tt.want)
			}
		})
	}
}

func TestValidKeyRequestID(t *testing.T) {
	full := b64.EncodeToString(make([]byte, 32))
	for _, tt := range []struct {
		name, id string
		want     bool
	}{
		{"32 bytes", full, true},
		{"31 bytes", b64.EncodeToString(make([]byte, 31)), false},
		{"33 bytes", b64.EncodeToString(make([]byte, 33)), false},
		{"padded", full + "=", false},
		{"standard alphabet", strings.Replace(full, "A", "+", 1), false},
		{"a non-canonical last character", full[:42] + "B", false},
		{"empty", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := validKeyRequestID(tt.id); got != tt.want {
				t.Errorf("validKeyRequestID(%q) = %v, want %v", tt.id, got, tt.want)
			}
		})
	}
}
