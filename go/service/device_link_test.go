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

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// linkRig is a server holding device links on a clock the test moves, two
// accounts, Ada and Bob, and a device with no account.
type linkRig struct {
	t             *testing.T
	now           time.Time
	mux           http.Handler
	ada, bob, dev *client
}

func newLinkRig(t *testing.T, limits RateLimits) *linkRig {
	t.Helper()
	rig := &linkRig{t: t, now: time.Unix(1_700_000_000, 0).UTC()}
	clock := func() time.Time { return rig.now }
	mem := memstore.New(nil).WithClock(clock)
	rig.mux = mount(newInMemory(Config{Store: mem, DeviceLinks: mem, Now: clock, RateLimits: limits}))
	rig.ada, rig.bob, rig.dev = newClient(t, rig.mux), newClient(t, rig.mux), newClient(t, rig.mux)
	signUpAs(t, rig.ada, "Ada", "ada@example.com")
	signUpAs(t, rig.bob, "Bob", "bob@example.com")
	return rig
}

const linkCredential = "credential"

// open is the device opening a link for its key, as the response.
func (r *linkRig) open() *httptest.ResponseRecorder {
	r.t.Helper()
	return r.dev.do("POST", "/device-link", &v1.DeviceLinkCreateRequest{PublicKey: r.dev.publicKey(), CredentialId: linkCredential, DeviceLabel: "Phone"})
}

func (r *linkRig) opened() *v1.DeviceLink {
	r.t.Helper()
	var link v1.DeviceLink
	decode(r.t, r.open(), &link)
	return &link
}

func (r *linkRig) claimedBy(c *client, link *v1.DeviceLink) *httptest.ResponseRecorder {
	r.t.Helper()
	return c.do("POST", "/device-link/"+link.GetId()+"/claim", &v1.DeviceLinkClaimCreateRequest{})
}

// possession is the device's proof for account userID.
func (r *linkRig) possession(link *v1.DeviceLink, userID string) *v1.DeviceLinkPossessionCreateRequest {
	r.t.Helper()
	_, sig := r.dev.sign(&v1.Key{PublicKey: link.GetPublicKey(), CredentialId: link.GetCredentialId(), UserId: userID})
	return &v1.DeviceLinkPossessionCreateRequest{Assertion: sig.GetAssertion(), Time: sig.GetTime()}
}

func (r *linkRig) proves(link *v1.DeviceLink, req *v1.DeviceLinkPossessionCreateRequest) *httptest.ResponseRecorder {
	r.t.Helper()
	return r.dev.do("POST", "/device-link/"+link.GetId()+"/possession", req)
}

func (r *linkRig) get(c *client, link *v1.DeviceLink) *httptest.ResponseRecorder {
	r.t.Helper()
	return c.do("GET", "/device-link/"+link.GetId(), nil)
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	if code != "" {
		if got := errorCode(t, rec); got != code {
			t.Errorf("code %q, want %q", got, code)
		}
	}
}

func TestDeviceLinkRoutes_CreateDeviceLink(t *testing.T) {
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
		mutate func(r *linkRig, req *v1.DeviceLinkCreateRequest)
		status int
		code   string
	}{
		{name: "success", status: http.StatusOK},
		{name: "success - a label of 64 characters", mutate: func(_ *linkRig, req *v1.DeviceLinkCreateRequest) { req.DeviceLabel = strings.Repeat("é", 64) }, status: http.StatusOK},
		{name: "error - public_key is not base64url", mutate: func(_ *linkRig, req *v1.DeviceLinkCreateRequest) { req.PublicKey = "!" }, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - public_key is not P-256", mutate: func(_ *linkRig, req *v1.DeviceLinkCreateRequest) { req.PublicKey = p384Public }, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - public_key absent", mutate: func(_ *linkRig, req *v1.DeviceLinkCreateRequest) { req.PublicKey = "" }, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - credential_id absent", mutate: func(_ *linkRig, req *v1.DeviceLinkCreateRequest) { req.CredentialId = "" }, status: http.StatusBadRequest, code: "field_invalid"},
		{name: "error - label over 64 characters", mutate: func(_ *linkRig, req *v1.DeviceLinkCreateRequest) { req.DeviceLabel = strings.Repeat("é", 65) }, status: http.StatusBadRequest, code: "field_invalid"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newLinkRig(t, RateLimits{})
			req := &v1.DeviceLinkCreateRequest{PublicKey: rig.dev.publicKey(), CredentialId: linkCredential, DeviceLabel: "Phone"}
			if tt.mutate != nil {
				tt.mutate(rig, req)
			}
			rec := rig.dev.do("POST", "/device-link", req)
			wantStatus(t, rec, tt.status, tt.code)
			if tt.code != "" {
				return
			}
			var link v1.DeviceLink
			decode(t, rec, &link)
			if _, err := store.ParseID(store.DeviceLinkID, link.GetId()); err != nil {
				t.Errorf("id %q, want a link id: %v", link.GetId(), err)
			}
			if len(link.GetCode()) != 8 || strings.Trim(link.GetCode(), deviceLinkAlphabet) != "" {
				t.Errorf("code %q, want 8 of %s", link.GetCode(), deviceLinkAlphabet)
			}
			if link.GetState() != v1.DeviceLink_Pending || link.GetPublicKey() != req.GetPublicKey() || link.GetCredentialId() != req.GetCredentialId() || link.GetDeviceLabel() != req.GetDeviceLabel() {
				t.Errorf("answered %v, want a Pending link of the request", &link)
			}
			if !link.GetRecorded().AsTime().Equal(rig.now) || !link.GetExpires().AsTime().Equal(rig.now.Add(10*time.Minute)) {
				t.Errorf("recorded %v, expires %v, want now and ten minutes on", link.GetRecorded().AsTime(), link.GetExpires().AsTime())
			}
		})
	}
}

func TestDeviceLinkRoutes_GetDeviceLink(t *testing.T) {
	for _, tt := range []struct {
		name   string
		get    func(r *linkRig, link *v1.DeviceLink) *httptest.ResponseRecorder
		status int
		code   string
		state  v1.DeviceLink_State
	}{
		{
			name:   "success - the device polls with no session",
			get:    func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder { return r.get(r.dev, l) },
			status: http.StatusOK, state: v1.DeviceLink_Pending,
		},
		{
			name:   "success - a session is no matter",
			get:    func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder { return r.get(r.bob, l) },
			status: http.StatusOK, state: v1.DeviceLink_Pending,
		},
		{
			name: "success - Claimed once claimed",
			get: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.claimedBy(r.ada, l)
				return r.get(r.dev, l)
			},
			status: http.StatusOK, state: v1.DeviceLink_Claimed,
		},
		{
			name: "success - Proven while the key is not among the claimant's",
			get: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.claimedBy(r.ada, l)
				r.proves(l, r.possession(l, userIDOf(r.t, r.ada)))
				return r.get(r.dev, l)
			},
			status: http.StatusOK, state: v1.DeviceLink_Proven,
		},
		{
			name: "error - no link has the id",
			get: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				return r.get(r.dev, &v1.DeviceLink{Id: store.NewID(store.DeviceLinkID)})
			},
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name: "error - the link has expired",
			get: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.now = r.now.Add(10 * time.Minute)
				return r.get(r.dev, l)
			},
			status: http.StatusNotFound, code: "not_found",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newLinkRig(t, RateLimits{})
			rec := tt.get(rig, rig.opened())
			wantStatus(t, rec, tt.status, tt.code)
			if tt.code != "" {
				return
			}
			var got v1.DeviceLink
			decode(t, rec, &got)
			if got.GetState() != tt.state {
				t.Errorf("state %v, want %v", got.GetState(), tt.state)
			}
		})
	}
}

func TestDeviceLinkRoutes_LookupDeviceLink(t *testing.T) {
	for _, tt := range []struct {
		name   string
		lookup func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder
		status int
		code   string
		state  v1.DeviceLink_State
	}{
		{
			name: "success - a Pending link by its code",
			lookup: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				return r.ada.do("GET", "/device-link?code="+l.GetCode(), nil)
			},
			status: http.StatusOK, state: v1.DeviceLink_Pending,
		},
		{
			name: "success - the code in lower case, dashed",
			lookup: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				c := strings.ToLower(l.GetCode())
				return r.ada.do("GET", "/device-link?code="+c[:4]+"-"+c[4:], nil)
			},
			status: http.StatusOK, state: v1.DeviceLink_Pending,
		},
		{
			name: "success - the link the caller claimed",
			lookup: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.claimedBy(r.ada, l)
				return r.ada.do("GET", "/device-link?code="+l.GetCode(), nil)
			},
			status: http.StatusOK, state: v1.DeviceLink_Claimed,
		},
		{
			name: "error - no session",
			lookup: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.ada.token = ""
				return r.ada.do("GET", "/device-link?code="+l.GetCode(), nil)
			},
			status: http.StatusUnauthorized, code: "unauthenticated",
		},
		{
			name: "error - no code",
			lookup: func(r *linkRig, _ *v1.DeviceLink) *httptest.ResponseRecorder {
				return r.ada.do("GET", "/device-link?code=", nil)
			},
			status: http.StatusBadRequest, code: "field_missing",
		},
		{
			name: "error - a code no link holds",
			lookup: func(r *linkRig, _ *v1.DeviceLink) *httptest.ResponseRecorder {
				return r.ada.do("GET", "/device-link?code=BCDFGHJK", nil)
			},
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name: "error - a link another account claimed",
			lookup: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.claimedBy(r.bob, l)
				return r.ada.do("GET", "/device-link?code="+l.GetCode(), nil)
			},
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name: "error - the link has expired",
			lookup: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.now = r.now.Add(10 * time.Minute)
				return r.ada.do("GET", "/device-link?code="+l.GetCode(), nil)
			},
			status: http.StatusNotFound, code: "not_found",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newLinkRig(t, RateLimits{})
			rec := tt.lookup(rig, rig.opened())
			wantStatus(t, rec, tt.status, tt.code)
			if tt.code != "" {
				return
			}
			var got v1.DeviceLink
			decode(t, rec, &got)
			if got.GetState() != tt.state {
				t.Errorf("state %v, want %v", got.GetState(), tt.state)
			}
		})
	}
}

func TestDeviceLinkRoutes_CreateDeviceLinkClaim(t *testing.T) {
	for _, tt := range []struct {
		name   string
		claim  func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder
		status int
		code   string
	}{
		{
			name:   "success - the caller claims a Pending link",
			claim:  func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder { return r.claimedBy(r.ada, l) },
			status: http.StatusOK,
		},
		{
			name: "error - no session",
			claim: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.ada.token = ""
				return r.claimedBy(r.ada, l)
			},
			status: http.StatusUnauthorized, code: "unauthenticated",
		},
		{
			name: "error - no link has the id",
			claim: func(r *linkRig, _ *v1.DeviceLink) *httptest.ResponseRecorder {
				return r.claimedBy(r.ada, &v1.DeviceLink{Id: store.NewID(store.DeviceLinkID)})
			},
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name: "error - the link is already claimed",
			claim: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.claimedBy(r.bob, l)
				return r.claimedBy(r.ada, l)
			},
			status: http.StatusConflict, code: "already_exists",
		},
		{
			name: "error - the link has expired",
			claim: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.now = r.now.Add(10 * time.Minute)
				return r.claimedBy(r.ada, l)
			},
			status: http.StatusNotFound, code: "not_found",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newLinkRig(t, RateLimits{})
			rec := tt.claim(rig, rig.opened())
			wantStatus(t, rec, tt.status, tt.code)
			if tt.code != "" {
				return
			}
			var claim v1.DeviceLinkClaim
			decode(t, rec, &claim)
			if claim.GetUserId() != userIDOf(t, rig.ada) || claim.GetUserName() != "Ada" || !claim.GetRecorded().AsTime().Equal(rig.now) {
				t.Errorf("answered %v, want Ada's claim recorded now", &claim)
			}
		})
	}
}

func TestDeviceLinkRoutes_CreateDeviceLinkPossession(t *testing.T) {
	for _, tt := range []struct {
		name   string
		prove  func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder
		status int
		code   string
	}{
		{
			name: "success - the device proves the key for the claimed account, with no session",
			prove: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.claimedBy(r.ada, l)
				return r.proves(l, r.possession(l, userIDOf(r.t, r.ada)))
			},
			status: http.StatusOK,
		},
		{
			name: "error - the link is Pending",
			prove: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				return r.proves(l, r.possession(l, userIDOf(r.t, r.ada)))
			},
			status: http.StatusUnprocessableEntity, code: "invalid_content",
		},
		{
			name: "error - the possession is over another account",
			prove: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.claimedBy(r.ada, l)
				return r.proves(l, r.possession(l, userIDOf(r.t, r.bob)))
			},
			status: http.StatusBadRequest, code: "signature_invalid",
		},
		{
			name: "error - the possession carries no assertion",
			prove: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.claimedBy(r.ada, l)
				return r.proves(l, &v1.DeviceLinkPossessionCreateRequest{Time: timestamppb.New(r.now)})
			},
			status: http.StatusBadRequest, code: "signature_invalid",
		},
		{
			name: "error - the link is already Proven",
			prove: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.claimedBy(r.ada, l)
				req := r.possession(l, userIDOf(r.t, r.ada))
				r.proves(l, req)
				return r.proves(l, req)
			},
			status: http.StatusConflict, code: "already_exists",
		},
		{
			name: "error - no link has the id",
			prove: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				return r.proves(&v1.DeviceLink{Id: store.NewID(store.DeviceLinkID)}, r.possession(l, userIDOf(r.t, r.ada)))
			},
			status: http.StatusNotFound, code: "not_found",
		},
		{
			name: "error - the link has expired",
			prove: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				r.claimedBy(r.ada, l)
				req := r.possession(l, userIDOf(r.t, r.ada))
				r.now = r.now.Add(10 * time.Minute)
				return r.proves(l, req)
			},
			status: http.StatusNotFound, code: "not_found",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newLinkRig(t, RateLimits{})
			link := rig.opened()
			rec := tt.prove(rig, link)
			wantStatus(t, rec, tt.status, tt.code)
			if tt.code != "" {
				return
			}
			var got v1.DeviceLinkPossession
			decode(t, rec, &got)
			if got.GetAssertion() == nil || !got.GetRecorded().AsTime().Equal(rig.now) {
				t.Errorf("answered %v, want the possession recorded now", &got)
			}
			var read v1.DeviceLink
			decode(t, rig.get(rig.dev, link), &read)
			if read.GetState() != v1.DeviceLink_Proven || read.GetPossession() == nil {
				t.Errorf("link reads %v, want Proven with its possession", &read)
			}
		})
	}
}

// Without a store for device links, every route answers 503.
func TestDeviceLinkRoutes_WithoutAStore(t *testing.T) {
	_, mux := newTestServer(t)
	ada, dev := newClient(t, mux), newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")
	id := store.NewID(store.DeviceLinkID)
	for _, tt := range []struct {
		name string
		rec  *httptest.ResponseRecorder
	}{
		{"CreateDeviceLink", dev.do("POST", "/device-link", &v1.DeviceLinkCreateRequest{PublicKey: dev.publicKey(), CredentialId: linkCredential})},
		{"GetDeviceLink", dev.do("GET", "/device-link/"+id, nil)},
		{"LookupDeviceLink", ada.do("GET", "/device-link?code=BCDFGHJK", nil)},
		{"CreateDeviceLinkClaim", ada.do("POST", "/device-link/"+id+"/claim", &v1.DeviceLinkClaimCreateRequest{})},
		{"CreateDeviceLinkPossession", dev.do("POST", "/device-link/"+id+"/possession", &v1.DeviceLinkPossessionCreateRequest{})},
	} {
		t.Run(tt.name, func(t *testing.T) { wantStatus(t, tt.rec, http.StatusServiceUnavailable, "unavailable") })
	}
}

func TestDeviceLinkRoutes_RateLimits(t *testing.T) {
	for _, tt := range []struct {
		name   string
		limits RateLimits
		spent  int // hits the rig's setup already counted
		hit    func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder
	}{
		{
			name:   "CreateDeviceLink per address",
			limits: RateLimits{DeviceLinkPerIP: Rate{2, time.Minute}},
			spent:  1,
			hit:    func(r *linkRig, _ *v1.DeviceLink) *httptest.ResponseRecorder { return r.open() },
		},
		{
			name:   "GetDeviceLink per link",
			limits: RateLimits{DeviceLinkPerLink: Rate{2, time.Minute}},
			hit:    func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder { return r.get(r.dev, l) },
		},
		{
			name:   "CreateDeviceLinkPossession per link",
			limits: RateLimits{DeviceLinkPossessionPerLink: Rate{2, time.Minute}},
			hit: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				return r.proves(l, r.possession(l, userIDOf(r.t, r.ada)))
			},
		},
		{
			name:   "LookupDeviceLink per address",
			limits: RateLimits{LookupPerIP: Rate{2, time.Minute}},
			hit: func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder {
				return r.ada.do("GET", "/device-link?code="+l.GetCode(), nil)
			},
		},
		{
			name:   "CreateDeviceLinkClaim per address",
			limits: RateLimits{DeviceLinkClaimPerIP: Rate{2, time.Minute}},
			hit:    func(r *linkRig, l *v1.DeviceLink) *httptest.ResponseRecorder { return r.claimedBy(r.ada, l) },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newLinkRig(t, tt.limits)
			link := rig.opened()
			for range 2 - tt.spent {
				if rec := tt.hit(rig, link); rec.Code == http.StatusTooManyRequests {
					t.Fatalf("refused before its rate: %s", rec.Body.String())
				}
			}
			wantStatus(t, tt.hit(rig, link), http.StatusTooManyRequests, "rate_limited")
			rig.now = rig.now.Add(time.Minute)
			if rec := tt.hit(rig, link); rec.Code == http.StatusTooManyRequests {
				t.Errorf("refused after its window: %s", rec.Body.String())
			}
		})
	}
}

// Claiming and polling hold separate budgets, and so do lookups and claims.
func TestDeviceLinkRoutes_RateLimitsAreSeparate(t *testing.T) {
	rig := newLinkRig(t, RateLimits{DeviceLinkPerLink: Rate{1, time.Minute}, DeviceLinkPossessionPerLink: Rate{1, time.Minute}, LookupPerIP: Rate{1, time.Minute}, DeviceLinkClaimPerIP: Rate{1, time.Minute}})
	link := rig.opened()
	wantStatus(t, rig.ada.do("GET", "/device-link?code="+link.GetCode(), nil), http.StatusOK, "")
	wantStatus(t, rig.claimedBy(rig.ada, link), http.StatusOK, "")
	wantStatus(t, rig.get(rig.dev, link), http.StatusOK, "")
	wantStatus(t, rig.proves(link, rig.possession(link, userIDOf(t, rig.ada))), http.StatusOK, "")
}

// A login by a key only a live link holds answers unauthenticated, so no
// client drops a passkey about to join an account; once the link expires, the
// key is unknown.
func TestDeviceLinkRoutes_Login(t *testing.T) {
	for _, tt := range []struct {
		name     string
		move     func(r *linkRig, link *v1.DeviceLink)
		want     string
		stranger bool // the login is by a key no account and no link holds
	}{
		{name: "error - a Pending link holds the key", want: "unauthenticated", move: func(*linkRig, *v1.DeviceLink) {}},
		{name: "error - a Claimed link holds the key", want: "unauthenticated", move: func(r *linkRig, link *v1.DeviceLink) {
			wantStatus(r.t, r.claimedBy(r.ada, link), http.StatusOK, "")
		}},
		{name: "error - a Proven link holds the key", want: "unauthenticated", move: func(r *linkRig, link *v1.DeviceLink) {
			wantStatus(r.t, r.claimedBy(r.ada, link), http.StatusOK, "")
			wantStatus(r.t, r.proves(link, r.possession(link, userIDOf(r.t, r.ada))), http.StatusOK, "")
		}},
		{name: "error - the link holding the key has expired", want: "unknown_key", move: func(r *linkRig, _ *v1.DeviceLink) {
			r.now = r.now.Add(deviceLinkTTL)
		}},
		{name: "error - a live link holds another key", want: "unknown_key", stranger: true, move: func(*linkRig, *v1.DeviceLink) {}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newLinkRig(t, RateLimits{})
			link := rig.opened()
			tt.move(rig, link)
			login := rig.dev
			if tt.stranger {
				login = newClient(t, rig.mux)
			}
			wantStatus(t, login.login(), http.StatusUnauthorized, tt.want)
		})
	}
}

// failingHoldsKey is a device-link store that cannot say whether a link holds
// a key.
type failingHoldsKey struct{ store.DeviceLinks }

func (failingHoldsKey) DeviceLinkHoldsKey(context.Context, []string) (bool, error) {
	return false, store.Unavailable
}

// When the device-link store cannot say whether a link holds the key, Login
// answers unauthenticated, never unknown_key.
func TestDeviceLinkRoutes_LoginWhenLinksFail(t *testing.T) {
	c := newClient(t, mount(newInMemory(Config{Store: memstore.New(nil), DeviceLinks: failingHoldsKey{}})))
	wantStatus(t, c.login(), http.StatusUnauthorized, "unauthenticated")
}

// alwaysTaken is a store whose every code is held.
type alwaysTaken struct{ store.DeviceLinks }

func (alwaysTaken) CreateDeviceLink(context.Context, *v1.DeviceLink) error {
	return store.AlreadyExists
}

// CreateDeviceLink tries 3 codes, then answers 503.
func TestDeviceLinkRoutes_CreateDeviceLinkGivesUpOnCollisions(t *testing.T) {
	mem := memstore.New(nil)
	mux := mount(newInMemory(Config{Store: mem, DeviceLinks: alwaysTaken{}}))
	dev := newClient(t, mux)
	wantStatus(t, dev.do("POST", "/device-link", &v1.DeviceLinkCreateRequest{PublicKey: dev.publicKey(), CredentialId: linkCredential}), http.StatusServiceUnavailable, "unavailable")
}

// An account that spent its misses is refused before a lookup, so a guess that
// would have hit learns nothing from the refusal.
func TestDeviceLinkRoutes_LookupMissesSpendAnAccount(t *testing.T) {
	rig := newLinkRig(t, RateLimits{LookupMissPerUser: Rate{2, time.Minute}})
	link := rig.opened()
	for _, tt := range []struct {
		name   string
		client *client
		code   string
		status int
	}{
		{name: "error - a first miss", client: rig.ada, code: "BCDFGHJK", status: http.StatusNotFound},
		{name: "error - a second miss", client: rig.ada, code: "BCDFGHJL", status: http.StatusNotFound},
		{name: "error - the next lookup, though it would find the link", client: rig.ada, code: link.GetCode(), status: http.StatusTooManyRequests},
		{name: "success - another account's lookup is its own", client: rig.bob, code: link.GetCode(), status: http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wantStatus(t, tt.client.do("GET", "/device-link?code="+tt.code, nil), tt.status, "")
		})
	}
	rig.now = rig.now.Add(time.Minute)
	wantStatus(t, rig.ada.do("GET", "/device-link?code="+link.GetCode(), nil), http.StatusOK, "")
}

// TestDeviceLink_JoinsAnAccount walks the join through the routes: the device
// opens a link, Ada looks its code up and claims it, the device proves the
// key for her account, Ada enrols it through CreateKey with the possession
// copied, and the link reads Approved.
func TestDeviceLink_JoinsAnAccount(t *testing.T) {
	rig := newLinkRig(t, RateLimits{})
	adaID := userIDOf(t, rig.ada)

	link := rig.opened()

	var looked v1.DeviceLink
	decode(t, rig.ada.do("GET", "/device-link?code="+link.GetCode(), nil), &looked)
	if looked.GetId() != link.GetId() || looked.GetDeviceLabel() != "Phone" {
		t.Fatalf("lookup answered %v, want the device's link", &looked)
	}

	var claim v1.DeviceLinkClaim
	decode(t, rig.claimedBy(rig.ada, link), &claim)

	var got v1.DeviceLink
	decode(t, rig.get(rig.dev, link), &got)
	if got.GetState() != v1.DeviceLink_Claimed || got.GetClaim().GetUserId() != adaID {
		t.Fatalf("after the claim the device reads %v, want Claimed by Ada", &got)
	}

	possession := rig.possession(link, claim.GetUserId())
	wantStatus(t, rig.proves(link, possession), http.StatusOK, "")

	decode(t, rig.ada.do("GET", "/device-link?code="+link.GetCode(), nil), &got)
	if got.GetState() != v1.DeviceLink_Proven {
		t.Fatalf("after the possession Ada reads %v, want Proven", got.GetState())
	}
	copied := got.GetPossession()

	content := &v1.Key{PublicKey: got.GetPublicKey(), CredentialId: got.GetCredentialId(), UserId: adaID}
	interp, userSig := rig.ada.sign(content)
	keyID, err := signing.KeyID(&rig.dev.priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	var key v1.KeySigned
	decode(t, rig.ada.do("POST", "/self/key", &v1.KeyCreateRequest{
		Content: content, Interpretation: interp, UserSignature: userSig,
		Possession: &v1.Signature{KeyId: keyID, Time: copied.GetTime(), Assertion: copied.GetAssertion()},
	}), &key)

	for _, c := range []*client{rig.dev, rig.ada} {
		decode(t, rig.get(c, link), &got)
		if got.GetState() != v1.DeviceLink_Approved {
			t.Errorf("after the key is enrolled the link reads %v, want Approved", got.GetState())
		}
	}

	// The device may now log in with the key.
	wantStatus(t, rig.dev.login(), http.StatusOK, "")

	// Once Ada revokes the key, the link no longer reads Approved.
	decode(t, rig.ada.do("POST", "/self/key", enrolKey(rig.ada, newClient(t, rig.ada.mux), adaID)), &v1.KeySigned{})
	decode(t, rig.ada.do("POST", "/self/key-revocation", revoke(rig.ada, adaID, keyID)), &v1.KeyRevocationSigned{})
	logIn(t, rig.ada)
	decode(t, rig.get(rig.ada, link), &got)
	if got.GetState() != v1.DeviceLink_Proven {
		t.Errorf("after the key is revoked the link reads %v, want Proven", got.GetState())
	}

	rig.now = rig.now.Add(10 * time.Minute)
	wantStatus(t, rig.get(rig.dev, link), http.StatusNotFound, "not_found")
}
