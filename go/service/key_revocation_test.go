package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
	"github.com/metacensus/library-api/go/kit"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// revoke is the request by which signer revokes keyIDs on the account userID.
func revoke(signer *client, userID string, keyIDs ...string) *v1.KeyRevocationCreateRequest {
	content := &v1.KeyRevocation{KeyIds: keyIDs, UserId: userID}
	interp, sig := signer.sign(content)
	return &v1.KeyRevocationCreateRequest{Content: content, Interpretation: interp, UserSignature: sig}
}

// logIn logs c in with its key, taking the session it answers.
func logIn(t *testing.T, c *client) {
	t.Helper()
	var session v1.Session
	decode(t, c.login(), &session)
	c.token = session.GetToken()
}

// revocationScene is Ada's account holding its sign-up key and one key per
// device, each device logged in on a session of its own, beside Bob's.
type revocationScene struct {
	mux     http.Handler
	ada     *client
	devices []*client
	bob     *client
	adaID   string
}

func newRevocationScene(t *testing.T, devices int) *revocationScene {
	t.Helper()
	_, mux := newTestServer(t)
	sc := &revocationScene{mux: mux, ada: newClient(t, mux), bob: newClient(t, mux)}
	signUpAs(t, sc.ada, "Ada", "ada@example.com")
	signUpAs(t, sc.bob, "Bob", "bob@example.com")
	sc.adaID = userIDOf(t, sc.ada)
	for range devices {
		d := newClient(t, mux)
		decode(t, sc.ada.do("POST", "/self/key", enrolKey(sc.ada, d, sc.adaID)), &v1.KeySigned{})
		logIn(t, d)
		sc.devices = append(sc.devices, d)
	}
	return sc
}

// signedIn reports whether c's session still resolves.
func signedIn(c *client) bool { return c.do("GET", "/self", nil).Code == http.StatusOK }

func assertRefusal(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	if got := errorCode(t, rec); got != code {
		t.Errorf("code %q, want %q", got, code)
	}
}

func TestKeyRoutes_CreateKeyRevocation(t *testing.T) {
	for _, tt := range []struct {
		name    string
		devices int
		given   func(t *testing.T, sc *revocationScene) // earlier revocations, after which Ada logs in again
		draft   func(sc *revocationScene) *v1.KeyRevocationCreateRequest
		signed  bool // Ada holds a session
		status  int
		code    string
		ends    bool // the request ends every session of the account
	}{
		{
			name:    "error - no session",
			devices: 2,
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.ada, sc.adaID, sc.devices[0].keyID())
			},
			status: http.StatusUnauthorized,
			code:   "unauthenticated",
		},
		{
			name:    "error - suspect_since set",
			devices: 2,
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				content := &v1.KeyRevocation{KeyIds: []string{sc.devices[0].keyID()}, UserId: sc.adaID, SuspectSince: timestamppb.New(testNow)}
				interp, sig := sc.ada.sign(content)
				return &v1.KeyRevocationCreateRequest{Content: content, Interpretation: interp, UserSignature: sig}
			},
			signed: true,
			status: http.StatusUnprocessableEntity,
			code:   "suspect_since_set",
		},
		{
			name:    "error - the last live key",
			devices: 0,
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.ada, sc.adaID, sc.ada.keyID())
			},
			signed: true,
			status: http.StatusConflict,
			code:   "too_few_keys",
		},
		{
			name:    "error - the last live key beside a revoked one",
			devices: 1,
			given: func(t *testing.T, sc *revocationScene) {
				decode(t, sc.ada.do("POST", "/self/key-revocation", revoke(sc.ada, sc.adaID, sc.devices[0].keyID())), &v1.KeyRevocationSigned{})
			},
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.ada, sc.adaID, sc.ada.keyID())
			},
			signed: true,
			status: http.StatusConflict,
			code:   "too_few_keys",
		},
		{
			name:    "error - every key",
			devices: 2,
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.ada, sc.adaID, sc.ada.keyID(), sc.devices[0].keyID(), sc.devices[1].keyID())
			},
			signed: true,
			status: http.StatusConflict,
			code:   "too_few_keys",
		},
		{
			name:    "error - signed by a revoked key",
			devices: 3,
			given: func(t *testing.T, sc *revocationScene) {
				decode(t, sc.ada.do("POST", "/self/key-revocation", revoke(sc.ada, sc.adaID, sc.devices[0].keyID())), &v1.KeyRevocationSigned{})
			},
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.devices[0], sc.adaID, sc.devices[1].keyID())
			},
			signed: true,
			status: http.StatusUnauthorized,
			code:   "unauthenticated",
			ends:   true,
		},
		{
			name:    "error - a named key already revoked",
			devices: 3,
			given: func(t *testing.T, sc *revocationScene) {
				decode(t, sc.ada.do("POST", "/self/key-revocation", revoke(sc.ada, sc.adaID, sc.devices[0].keyID())), &v1.KeyRevocationSigned{})
			},
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.ada, sc.adaID, sc.devices[0].keyID())
			},
			signed: true,
			status: http.StatusConflict,
			code:   "already_exists",
		},
		{
			name:    "error - user_id is another account",
			devices: 2,
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.ada, userIDOf(sc.ada.t, sc.bob), sc.devices[0].keyID())
			},
			signed: true,
			status: http.StatusUnprocessableEntity,
			code:   "invalid_content",
		},
		{
			name:    "error - key_ids empty",
			devices: 2,
			draft:   func(sc *revocationScene) *v1.KeyRevocationCreateRequest { return revoke(sc.ada, sc.adaID) },
			signed:  true,
			status:  http.StatusUnprocessableEntity,
			code:    "invalid_content",
		},
		{
			name:    "error - a key named twice",
			devices: 2,
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.ada, sc.adaID, sc.devices[0].keyID(), sc.devices[0].keyID())
			},
			signed: true,
			status: http.StatusUnprocessableEntity,
			code:   "invalid_content",
		},
		{
			name:    "error - a live key beside another account's",
			devices: 2,
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.ada, sc.adaID, sc.devices[0].keyID(), sc.bob.keyID())
			},
			signed: true,
			status: http.StatusUnprocessableEntity,
			code:   "invalid_content",
		},
		{
			name:    "success - a sibling, leaving one live key",
			devices: 1,
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.ada, sc.adaID, sc.devices[0].keyID())
			},
			signed: true,
			status: http.StatusOK,
			ends:   true,
		},
		{
			name:    "success - the signing key itself",
			devices: 2,
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.devices[0], sc.adaID, sc.devices[0].keyID())
			},
			signed: true,
			status: http.StatusOK,
			ends:   true,
		},
		{
			name:    "success - the sign-up key",
			devices: 2,
			draft: func(sc *revocationScene) *v1.KeyRevocationCreateRequest {
				return revoke(sc.devices[0], sc.adaID, sc.ada.keyID())
			},
			signed: true,
			status: http.StatusOK,
			ends:   true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sc := newRevocationScene(t, tt.devices)
			if tt.given != nil {
				tt.given(t, sc)
				logIn(t, sc.ada)
				for _, d := range sc.devices[1:] {
					logIn(t, d)
				}
			}
			req := tt.draft(sc)
			if !tt.signed {
				sc.ada.token = ""
			}
			rec := sc.ada.do("POST", "/self/key-revocation", req)
			if tt.code != "" {
				assertRefusal(t, rec, tt.status, tt.code)
			}
			if tt.signed {
				if got := signedIn(sc.ada); got == tt.ends {
					t.Errorf("Ada's session resolves: %v, want %v", got, !tt.ends)
				}
			}
			for i, d := range sc.devices {
				if tt.given != nil && i == 0 {
					continue // revoked before the request, so it holds no session
				}
				if got := signedIn(d); got == tt.ends {
					t.Errorf("device %d's session resolves: %v, want %v", i, got, !tt.ends)
				}
			}
			if signedIn(sc.bob) != true {
				t.Error("Bob's session ended, want only Ada's account's")
			}
			if tt.code != "" {
				return
			}
			var signed v1.KeyRevocationSigned
			decode(t, rec, &signed)
			if _, err := store.ParseID(store.KeyRevocationID, signed.GetId()); err != nil {
				t.Errorf("answered id %q, want a key revocation id: %v", signed.GetId(), err)
			}
			if signed.GetRecorded() == nil || signed.GetContent().GetUserId() != sc.adaID {
				t.Errorf("answered %v, want the minted revocation", &signed)
			}
		})
	}
}

// A revoked key signs no write, logs in to nothing and vouches for no key,
// and is never enrolled again; the keys left live sign on.
func TestKeyRoutes_RevokedKey(t *testing.T) {
	sc := newRevocationScene(t, 2)
	revoked, live := sc.devices[0], sc.devices[1]
	decode(t, sc.ada.do("POST", "/self/key-revocation", revoke(sc.ada, sc.adaID, revoked.keyID())), &v1.KeyRevocationSigned{})

	assertRefusal(t, revoked.login(), http.StatusUnauthorized, "unauthenticated")
	logIn(t, sc.ada)
	logIn(t, live)

	assertRefusal(t, sc.ada.do("POST", "/self/key", enrolKey(sc.ada, revoked, sc.adaID)), http.StatusConflict, "already_exists")

	// A topic and prop a live key signs, for the writes beneath them.
	var topic v1.TopicSigned
	tc := &v1.Topic{Name: "Live", Description: "A topic a live key signs."}
	interp, sig := live.sign(tc)
	decode(t, live.do("POST", "/topic", &v1.TopicCreateRequest{Content: tc, Interpretation: interp, UserSignature: sig}), &topic)
	var prop v1.PropSigned
	pc := &v1.Prop{TopicId: topic.GetId(), Type: v1.Prop_Statement, Description: "A prop a live key signs."}
	interp, sig = live.sign(pc)
	decode(t, live.do("POST", "/topic/"+topic.GetId()+"/prop", &v1.PropCreateRequest{TopicId: topic.GetId(), Content: pc, Interpretation: interp, UserSignature: sig}), &prop)

	for _, w := range []struct {
		name string
		do   func(signer *client) *httptest.ResponseRecorder
	}{
		{name: "a topic", do: func(signer *client) *httptest.ResponseRecorder {
			content := &v1.Topic{Name: "Signed", Description: "A topic a key of Ada's signs."}
			interp, sig := signer.sign(content)
			return sc.ada.do("POST", "/topic", &v1.TopicCreateRequest{Content: content, Interpretation: interp, UserSignature: sig})
		}},
		{name: "a prop", do: func(signer *client) *httptest.ResponseRecorder {
			content := &v1.Prop{TopicId: topic.GetId(), Type: v1.Prop_Statement, Description: "A prop a key of Ada's signs."}
			interp, sig := signer.sign(content)
			return sc.ada.do("POST", "/topic/"+topic.GetId()+"/prop", &v1.PropCreateRequest{TopicId: topic.GetId(), Content: content, Interpretation: interp, UserSignature: sig})
		}},
		{name: "a vote", do: func(signer *client) *httptest.ResponseRecorder {
			content := &v1.Vote{TopicId: topic.GetId(), PropId: prop.GetId(), UserId: sc.adaID, Position: v1.Vote_For}
			interp, sig := signer.sign(content)
			return sc.ada.do("POST", "/topic/"+topic.GetId()+"/prop/"+prop.GetId()+"/vote", &v1.VoteSetRequest{TopicId: topic.GetId(), PropId: prop.GetId(), Content: content, Interpretation: interp, UserSignature: sig})
		}},
		{name: "an enrolment it vouches for", do: func(signer *client) *httptest.ResponseRecorder {
			return sc.ada.do("POST", "/self/key", enrolKey(signer, newClient(t, sc.mux), sc.adaID))
		}},
	} {
		t.Run("error - "+w.name+" a revoked key signs", func(t *testing.T) {
			assertRefusal(t, w.do(revoked), http.StatusUnauthorized, "unauthenticated")
		})
		t.Run("success - "+w.name+" a live key signs", func(t *testing.T) {
			if rec := w.do(live); rec.Code != http.StatusOK {
				t.Errorf("status %d, want 200; body %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestKeyRoutes_ListKeyRevocations(t *testing.T) {
	sc := newRevocationScene(t, 3)
	var none v1.KeyRevocationList
	decode(t, sc.ada.do("GET", "/self/key-revocation", nil), &none)
	if len(none.GetItems()) != 0 {
		t.Fatalf("a new account lists %d revocations, want none", len(none.GetItems()))
	}

	var first, second v1.KeyRevocationSigned
	decode(t, sc.ada.do("POST", "/self/key-revocation", revoke(sc.ada, sc.adaID, sc.devices[0].keyID())), &first)
	logIn(t, sc.ada)
	decode(t, sc.ada.do("POST", "/self/key-revocation", revoke(sc.ada, sc.adaID, sc.devices[1].keyID())), &second)
	logIn(t, sc.ada)

	for _, tt := range []struct {
		name   string
		reader *client
		path   string
		want   []*v1.KeyRevocationSigned
	}{
		{name: "success - the caller's own, oldest first", reader: sc.ada, path: "/self/key-revocation", want: []*v1.KeyRevocationSigned{&first, &second}},
		{name: "success - another member reads them", reader: sc.bob, path: "/user/" + sc.adaID + "/key-revocation", want: []*v1.KeyRevocationSigned{&first, &second}},
		{name: "success - not another account's", reader: sc.bob, path: "/self/key-revocation"},
		{name: "success - none for a user with none", reader: sc.ada, path: "/user/" + userIDOf(t, sc.bob) + "/key-revocation"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var list v1.KeyRevocationList
			decode(t, tt.reader.do("GET", tt.path, nil), &list)
			got := list.GetItems()
			if len(got) != len(tt.want) {
				t.Fatalf("listed %d revocations, want %d", len(got), len(tt.want))
			}
			for i, w := range tt.want {
				if got[i].GetId() != w.GetId() {
					t.Errorf("item %d is %q, want %q", i, got[i].GetId(), w.GetId())
				}
			}
		})
	}

	assertRefusal(t, sc.bob.do("GET", "/user/user:00000000-0000-7000-8000-000000000000/key-revocation", nil), http.StatusNotFound, "not_found")
	sc.bob.token = ""
	if rec := sc.bob.do("GET", "/self/key-revocation", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no session = %d, want 401", rec.Code)
	}
}

// A service whose Sessions cannot end every session of an account revokes no
// key, and ends no session.
func TestKeyRoutes_CreateKeyRevocationUnimplemented(t *testing.T) {
	mux := mount(newInMemory(Config{
		Store:    memstore.New(nil),
		Now:      func() time.Time { return testNow },
		Sessions: struct{ auth.Sessions }{auth.NewMemorySessionsWith(auth.MemoryConfig{Now: func() time.Time { return testNow }})},
	}))
	ada, device := newClient(t, mux), newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")
	adaID := userIDOf(t, ada)
	decode(t, ada.do("POST", "/self/key", enrolKey(ada, device, adaID)), &v1.KeySigned{})

	assertRefusal(t, ada.do("POST", "/self/key-revocation", revoke(ada, adaID, device.keyID())), http.StatusNotImplemented, "unimplemented")
	if !signedIn(ada) {
		t.Error("Ada's session ended, want it untouched")
	}
}

// countingSessions counts the times the handler ends an account's sessions,
// failing the fail'th time when fail is set.
type countingSessions struct {
	*auth.MemorySessions
	ended, fail int
}

func (c *countingSessions) RevokeCaller(ctx context.Context, callerID string) error {
	c.ended++
	if c.ended == c.fail {
		return errors.New("sessions unreachable")
	}
	return c.MemorySessions.RevokeCaller(ctx, callerID)
}

// A revocation ends the account's sessions before the write and again once it
// is stored; a refusal the handler reads ends none, and one the store makes
// ends them once.
func TestKeyRoutes_CreateKeyRevocationEndsSessionsAroundTheWrite(t *testing.T) {
	for _, tt := range []struct {
		name  string
		draft func(ada *client, adaID string, devices []*client) *v1.KeyRevocationCreateRequest
		ended int
	}{
		{name: "error - too few keys, ended before nothing", draft: func(ada *client, adaID string, d []*client) *v1.KeyRevocationCreateRequest {
			return revoke(ada, adaID, ada.keyID(), d[0].keyID(), d[1].keyID())
		}},
		{name: "error - the store refuses the signature, ended once", ended: 1, draft: func(ada *client, adaID string, d []*client) *v1.KeyRevocationCreateRequest {
			req := revoke(ada, adaID, d[0].keyID())
			req.UserSignature = revoke(ada, adaID, d[1].keyID()).GetUserSignature()
			return req
		}},
		{name: "success - ended before the write and after it", ended: 2, draft: func(ada *client, adaID string, d []*client) *v1.KeyRevocationCreateRequest {
			return revoke(ada, adaID, d[0].keyID())
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			now := func() time.Time { return testNow }
			sessions := &countingSessions{MemorySessions: auth.NewMemorySessionsWith(auth.MemoryConfig{Now: now})}
			mux := mount(newInMemory(Config{Store: memstore.New(nil), Now: now, Sessions: sessions}))
			ada := newClient(t, mux)
			signUpAs(t, ada, "Ada", "ada@example.com")
			adaID := userIDOf(t, ada)
			devices := []*client{newClient(t, mux), newClient(t, mux)}
			for _, d := range devices {
				decode(t, ada.do("POST", "/self/key", enrolKey(ada, d, adaID)), &v1.KeySigned{})
			}
			ada.do("POST", "/self/key-revocation", tt.draft(ada, adaID, devices))
			if sessions.ended != tt.ended {
				t.Errorf("ended the account's sessions %d times, want %d", sessions.ended, tt.ended)
			}
		})
	}
}

// A revocation stored before the second ending of the account's sessions
// fails is in force: the handler answers it and logs the failure.
func TestKeyRoutes_CreateKeyRevocationAnswersTheStoredRecordWhenSessionsStayOpen(t *testing.T) {
	var logs bytes.Buffer
	now := func() time.Time { return testNow }
	st := memstore.New(nil)
	sessions := &countingSessions{MemorySessions: auth.NewMemorySessionsWith(auth.MemoryConfig{Now: now}), fail: 2}
	mux := kit.Handler(slog.New(slog.NewJSONHandler(&logs, nil)), mount(newInMemory(Config{Store: st, Now: now, Sessions: sessions})))
	ada := newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")
	adaID := userIDOf(t, ada)
	devices := []*client{newClient(t, mux), newClient(t, mux)}
	for _, d := range devices {
		decode(t, ada.do("POST", "/self/key", enrolKey(ada, d, adaID)), &v1.KeySigned{})
	}

	var got v1.KeyRevocationSigned
	decode(t, ada.do("POST", "/self/key-revocation", revoke(ada, adaID, devices[0].keyID())), &got)
	stored, err := st.ListKeyRevocations(t.Context(), adaID)
	if err != nil || len(stored) != 1 || !proto.Equal(stored[0], &got) {
		t.Errorf("stored revocations = %v, %v; want the answered one alone", stored, err)
	}
	if !strings.Contains(logs.String(), got.GetId()) || !strings.Contains(logs.String(), "sessions unreachable") {
		t.Errorf("log = %q, want the revocation's id and the failure", logs.String())
	}
}

// heldSessions holds the IssueWithKey for callerID, once it is set, until
// release closes, closing issuing as it starts.
type heldSessions struct {
	*mintingSessions
	callerID         string
	issuing, release chan struct{}
}

func (h *heldSessions) IssueWithKey(ctx context.Context, callerID, keyID string) (auth.Tokens, error) {
	if callerID == h.callerID {
		close(h.issuing)
		<-h.release
	}
	return h.mintingSessions.IssueWithKey(ctx, callerID, keyID)
}

// heldStore holds every CreateKeyRevocation until release closes, closing
// writing as it starts.
type heldStore struct {
	store.Store
	writing, release chan struct{}
}

func (h *heldStore) CreateKeyRevocation(ctx context.Context, callerID string, record *v1.KeyRevocationSigned) error {
	close(h.writing)
	<-h.release
	return h.Store.CreateKeyRevocation(ctx, callerID, record)
}

// newRaceScene is Ada's account over st and sessions, signed in, holding its
// sign-up key and two devices' keys.
func newRaceScene(t *testing.T, st store.Store, sessions auth.Sessions) (ada *client, devices []*client, adaID string) {
	t.Helper()
	mux := mount(newInMemory(Config{Store: st, Now: func() time.Time { return testNow }, Sessions: sessions}))
	ada = newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")
	adaID = userIDOf(t, ada)
	devices = []*client{newClient(t, mux), newClient(t, mux)}
	for _, d := range devices {
		decode(t, ada.do("POST", "/self/key", enrolKey(ada, d, adaID)), &v1.KeySigned{})
	}
	return ada, devices, adaID
}

// A login racing a revocation of its key holds no session once both finish,
// in either order.
func TestKeyRoutes_LoginRacingARevocation(t *testing.T) {
	t.Run("success - the login issues after the revocation's second ending", func(t *testing.T) {
		sessions := &heldSessions{
			mintingSessions: &mintingSessions{MemorySessions: auth.NewMemorySessionsWith(auth.MemoryConfig{Now: func() time.Time { return testNow }})},
			issuing:         make(chan struct{}),
			release:         make(chan struct{}),
		}
		ada, devices, adaID := newRaceScene(t, memstore.New(nil), sessions)
		sessions.callerID = adaID
		login := make(chan *httptest.ResponseRecorder)
		go func() { login <- devices[0].login() }()
		<-sessions.issuing
		decode(t, ada.do("POST", "/self/key-revocation", revoke(ada, adaID, devices[0].keyID())), &v1.KeyRevocationSigned{})
		close(sessions.release)
		assertRefusal(t, <-login, http.StatusUnauthorized, "unauthenticated")
		assertEnded(t, sessions, sessions.minted)
	})
	t.Run("success - the login finishes while the revocation's write is held", func(t *testing.T) {
		st := &heldStore{Store: memstore.New(nil), writing: make(chan struct{}), release: make(chan struct{})}
		ada, devices, adaID := newRaceScene(t, st, auth.NewMemorySessionsWith(auth.MemoryConfig{Now: func() time.Time { return testNow }}))
		revoked := make(chan *httptest.ResponseRecorder)
		go func() { revoked <- ada.do("POST", "/self/key-revocation", revoke(ada, adaID, devices[0].keyID())) }()
		<-st.writing
		logIn(t, devices[0])
		close(st.release)
		decode(t, <-revoked, &v1.KeyRevocationSigned{})
		if signedIn(devices[0]) {
			t.Error("the racing login's session resolves, want it ended")
		}
	})
}
