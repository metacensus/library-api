package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
	contract "github.com/metacensus/library-api/go/contract"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// --- test harness -----------------------------------------------------------

// mount serves h's routes alone, without the middleware serve_test.go covers,
// so a handler panic fails the test at its site.
func mount(h *Handlers) http.Handler {
	mux := http.NewServeMux()
	h.Register(server.StdMux{ServeMux: mux}, &server.Runtime{Prefix: routes.Prefix})
	return mux
}

func newInMemory(cfg Config) *Handlers {
	if cfg.Sessions == nil {
		cfg.Sessions = auth.NewMemorySessionsWith(auth.MemoryConfig{Now: cfg.Now})
	}
	if cfg.Challenges == nil {
		cfg.Challenges = auth.NewMemoryChallenges(auth.ChallengeConfig{Now: cfg.Now})
	}
	return New(cfg)
}

func TestNew_RequiredStores(t *testing.T) {
	full := Config{Store: memstore.New(nil), Sessions: auth.NewMemorySessions(), Challenges: auth.NewMemoryChallenges(auth.ChallengeConfig{}), Sender: &fakeSender{}, Verifications: auth.NewMemoryVerifications(nil)}
	tests := []struct {
		name  string
		unset func(*Config)
		want  string
	}{
		{name: "error - no Store", unset: func(c *Config) { c.Store = nil }, want: "Config.Store is required"},
		{name: "error - no Sessions", unset: func(c *Config) { c.Sessions = nil }, want: "Config.Sessions is required"},
		{name: "error - no Challenges", unset: func(c *Config) { c.Challenges = nil }, want: "Config.Challenges is required"},
		{name: "error - Sender without Verifications", unset: func(c *Config) { c.Verifications = nil }, want: "Config.Verifications is required with Config.Sender"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := full
			tt.unset(&cfg)
			defer func() {
				if got := fmt.Sprint(recover()); !strings.Contains(got, tt.want) {
					t.Errorf("New panicked with %q, want it to contain %q", got, tt.want)
				}
			}()
			New(cfg)
		})
	}
}

func newTestServer(t *testing.T) (*memstore.Store, http.Handler) {
	t.Helper()
	mem := memstore.New(nil)
	h := newInMemory(Config{
		Store: mem,
		Now:   func() time.Time { return time.Unix(1_700_000_000, 0).UTC() },
	})
	return mem, mount(h)
}

// TestRegisterMountsEveryRoute: every route in the manifest resolves to a
// handler Register mounted, so a route with no store behind it answers 501,
// never 404.
func TestRegisterMountsEveryRoute(t *testing.T) {
	mux := http.NewServeMux()
	newInMemory(Config{Store: memstore.New(nil)}).Register(server.StdMux{ServeMux: mux}, &server.Runtime{Prefix: routes.Prefix})
	for _, r := range routes.Routes {
		path := r.Path
		for _, p := range r.Params {
			path = strings.Replace(path, "{"+p+"}", "x", 1)
		}
		_, pattern := mux.Handler(httptest.NewRequest(r.Method, r.Prefix+path, nil))
		if pattern != r.Method+" "+r.Prefix+r.Path {
			t.Errorf("%s %s resolved to pattern %q", r.Method, path, pattern)
		}
	}
}

// fixedExpiry is a MemorySessions whose every pair reports expiry as its
// RefreshExpiry, whatever the store itself enforces.
type fixedExpiry struct {
	*auth.MemorySessions
	expiry time.Time
}

func (s fixedExpiry) Issue(ctx context.Context, callerID string) (auth.Tokens, error) {
	t, err := s.MemorySessions.Issue(ctx, callerID)
	t.RefreshExpiry = s.expiry
	return t, err
}

func (s fixedExpiry) Refresh(ctx context.Context, refresh string) (string, auth.Tokens, error) {
	caller, t, err := s.MemorySessions.Refresh(ctx, refresh)
	t.RefreshExpiry = s.expiry
	return caller, t, err
}

// TestRefreshCookieMaxAgeIsTheTokens: the refresh cookie's Max-Age is the
// remaining lifetime of the refresh token Sessions minted, on sign-up and on a
// refresh an hour later, and a token with no RefreshExpiry gets a session
// cookie.
func TestRefreshCookieMaxAgeIsTheTokens(t *testing.T) {
	start := time.Unix(1_700_000_000, 0).UTC()
	for _, tt := range []struct {
		name                string
		sessions            func(clock func() time.Time) auth.Sessions
		wantSignUp, wantRef int
	}{
		{
			name: "an expiry each rotation slides",
			sessions: func(clock func() time.Time) auth.Sessions {
				return auth.NewMemorySessionsWith(auth.MemoryConfig{Now: clock, RefreshTTL: 3 * time.Hour})
			},
			wantSignUp: 10800, wantRef: 10800,
		},
		{
			name: "an expiry fixed at the lineage's start",
			sessions: func(clock func() time.Time) auth.Sessions {
				return fixedExpiry{auth.NewMemorySessionsWith(auth.MemoryConfig{Now: clock}), start.Add(3 * time.Hour)}
			},
			wantSignUp: 10800, wantRef: 7200,
		},
		{
			name: "no expiry is a session cookie",
			sessions: func(clock func() time.Time) auth.Sessions {
				return fixedExpiry{MemorySessions: auth.NewMemorySessionsWith(auth.MemoryConfig{Now: clock})}
			},
			wantSignUp: 0, wantRef: 0,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			now := start
			clock := func() time.Time { return now }
			mux := mount(newInMemory(Config{Store: memstore.New(nil), Now: clock, Sessions: tt.sessions(clock)}))

			c := newClient(t, mux)
			user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
			suInterp, suSig := c.sign(user)
			cookie := refreshCookie(c.do("POST", "/signup", &v1.SignUpRequest{
				Content: user, Interpretation: suInterp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: suSig,
			}))
			if cookie == nil {
				t.Fatal("sign-up set no refresh cookie")
			}
			if cookie.MaxAge != tt.wantSignUp {
				t.Errorf("sign-up cookie Max-Age = %d, want %d", cookie.MaxAge, tt.wantSignUp)
			}

			now = now.Add(time.Hour)
			refreshed := refreshCookie(send(t, mux, "POST", "/refresh", "", cookie, &v1.RefreshRequest{}))
			if refreshed == nil {
				t.Fatal("refresh set no refresh cookie")
			}
			if refreshed.MaxAge != tt.wantRef {
				t.Errorf("refresh cookie Max-Age = %d, want %d", refreshed.MaxAge, tt.wantRef)
			}
		})
	}
}

// client is a signing API client over an in-process handler.
type client struct {
	t     *testing.T
	mux   http.Handler
	priv  *ecdsa.PrivateKey
	token string

	// credentialID and userHandle are what the client's sign-up carries.
	credentialID, userHandle string
}

func newClient(t *testing.T, mux http.Handler) *client {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return &client{t: t, mux: mux, priv: priv, credentialID: b64.EncodeToString([]byte(rand.Text())), userHandle: b64.EncodeToString([]byte(rand.Text()))}
}

// testOrigin is the origin the test client's participant assertions carry.
const testOrigin = "http://localhost"

// keyID is the client's key thumbprint, what every Signature.key_id names.
func (c *client) keyID() string {
	c.t.Helper()
	id, err := signing.KeyID(&c.priv.PublicKey)
	if err != nil {
		c.t.Fatalf("keyID: %v", err)
	}
	return id
}

// publicKey is the client key as SignUpRequest.public_key carries it.
func (c *client) publicKey() string {
	c.t.Helper()
	pub, err := signing.EncodePublicKey(&c.priv.PublicKey)
	if err != nil {
		c.t.Fatalf("encode key: %v", err)
	}
	return pub
}

// sign produces the interpretation and a participant Signature over content,
// standing in for a passkey: a user-verified assertion from testOrigin. The
// key is software (a test can't drive a real authenticator), but the object is
// the shape a passkey emits.
func (c *client) sign(content proto.Message) (*v1.Interpretation, *v1.Signature) {
	c.t.Helper()
	interp := signing.Interpretation(content)
	t := timestamppb.New(testNow)
	challenge, err := signing.UserChallenge(content, interp, c.keyID(), t)
	if err != nil {
		c.t.Fatalf("challenge: %v", err)
	}
	authData := signing.AuthenticatorData("localhost", signing.FlagUP|signing.FlagUV)
	assertion, err := signing.Assert(c.priv, challenge, authData, signing.ClientData{Type: signing.TypeGet, Origin: testOrigin})
	if err != nil {
		c.t.Fatalf("assert: %v", err)
	}
	return interp, &v1.Signature{KeyId: c.keyID(), Time: t, Assertion: assertion}
}

// assertLogin is the client's login assertion over challenge, as a passkey
// makes it: user-verified, from testOrigin.
func (c *client) assertLogin(challenge []byte) *v1.Signature_Assertion {
	c.t.Helper()
	authData := signing.AuthenticatorData("localhost", signing.FlagUP|signing.FlagUV)
	assertion, err := signing.Assert(c.priv, challenge, authData, signing.ClientData{Type: signing.TypeGet, Origin: testOrigin})
	if err != nil {
		c.t.Fatalf("assert a login: %v", err)
	}
	return assertion
}

// challenge asks the server behind c for a login challenge.
func (c *client) challenge() []byte {
	c.t.Helper()
	var ch v1.LoginChallenge
	decode(c.t, c.do("POST", "/login-challenge", &v1.LoginChallengeCreateRequest{}), &ch)
	b, err := b64.DecodeString(ch.GetChallenge())
	if err != nil {
		c.t.Fatalf("decode the challenge: %v", err)
	}
	return b
}

// login logs in with the client's key over a fresh challenge.
func (c *client) login() *httptest.ResponseRecorder {
	c.t.Helper()
	return c.do("POST", "/login", &v1.LoginRequest{Assertion: c.assertLogin(c.challenge())})
}

// do sends req to path and returns the recorder; body is marshalled with the
// contract encoder, and the bearer token is attached when the client holds one.
func (c *client) do(method, path string, body proto.Message) *httptest.ResponseRecorder {
	c.t.Helper()
	var r *http.Request
	if body != nil {
		raw, err := contract.Marshal(body)
		if err != nil {
			c.t.Fatalf("marshal request: %v", err)
		}
		r = httptest.NewRequest(method, routes.Prefix+path, strings.NewReader(string(raw)))
	} else {
		r = httptest.NewRequest(method, routes.Prefix+path, nil)
	}
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	rec := httptest.NewRecorder()
	c.mux.ServeHTTP(rec, r)
	return rec
}

// decode unmarshals a 200 response into msg, failing on any other status.
func decode(t *testing.T, rec *httptest.ResponseRecorder, msg proto.Message) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	if err := contract.Unmarshal(rec.Body.Bytes(), msg); err != nil {
		t.Fatalf("decode response: %v", err)
	}
}

// --- the representative journey ---------------------------------------------

// TestJourney is one typical user history through the whole stack: sign up, get
// self, create a topic, create a prop under it, vote, and read the vote back.
// It exercises binding, the session middleware, minting, record assembly and
// the store together — the integration test the Go seam makes possible.
func TestJourney(t *testing.T) {
	_, mux := newTestServer(t)
	c := newClient(t, mux)

	// Sign up. The enrolling key travels on the request; the signature carries
	// no signer id.
	user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
	suInterp, suSig := c.sign(user)
	var session v1.Session
	decode(t, c.do("POST", "/signup", &v1.SignUpRequest{
		Content:        user,
		Interpretation: suInterp,
		PublicKey:      c.publicKey(),
		CredentialId:   c.credentialID,
		UserHandle:     c.userHandle,
		UserSignature:  suSig,
	}), &session)
	if session.GetToken() == "" {
		t.Fatal("sign-up returned no token")
	}
	c.token = session.GetToken()

	// SignUp returns a session; /self exposes the user id it minted.
	var self v1.UserSigned
	decode(t, c.do("GET", "/self", nil), &self)
	id := self.GetId()
	if _, err := store.ParseID(store.UserID, id); err != nil {
		t.Fatalf("sign-up minted user id: %v", err)
	}
	if self.GetContent().GetEmail() != "ada@example.com" {
		t.Fatalf("self email = %q", self.GetContent().GetEmail())
	}

	// Create a topic. The author is our enrolled key's owner, not a claim.
	topic := &v1.Topic{Name: "Elections", Description: "voting reform"}
	tInterp, tSig := c.sign(topic)
	var topicRec v1.TopicSigned
	decode(t, c.do("POST", "/topic", &v1.TopicCreateRequest{
		Content:        topic,
		Interpretation: tInterp,
		UserSignature:  tSig,
	}), &topicRec)
	topicID := topicRec.GetId()
	if _, err := store.ParseID(store.TopicID, topicID); err != nil {
		t.Fatalf("create topic minted id: %v", err)
	}
	if topicRec.GetRecorded() == nil {
		t.Fatal("create topic returned no recorded timestamp")
	}
	if topicRec.GetAuthorId() != id {
		t.Fatalf("topic author_id = %q, want the caller %q", topicRec.GetAuthorId(), id)
	}

	// Create a prop under the topic.
	prop := &v1.Prop{TopicId: topicID, Description: "ranked choice"}
	pInterp, pSig := c.sign(prop)
	var propRec v1.PropSigned
	decode(t, c.do("POST", "/topic/"+topicID+"/prop", &v1.PropCreateRequest{
		TopicId:        topicID,
		Content:        prop,
		Interpretation: pInterp,
		UserSignature:  pSig,
	}), &propRec)
	propID := propRec.GetId()
	if _, err := store.ParseID(store.PropID, propID); err != nil {
		t.Fatalf("create prop minted id: %v", err)
	}

	if propRec.GetAuthorId() != id {
		t.Fatalf("prop author_id = %q, want the caller %q", propRec.GetAuthorId(), id)
	}

	// Vote on the prop.
	vote := &v1.Vote{TopicId: topicID, PropId: propID, UserId: id}
	vInterp, vSig := c.sign(vote)
	var voteRec v1.VoteSigned
	decode(t, c.do("POST", "/topic/"+topicID+"/prop/"+propID+"/vote", &v1.VoteSetRequest{
		TopicId:        topicID,
		PropId:         propID,
		Content:        vote,
		Interpretation: vInterp,
		UserSignature:  vSig,
	}), &voteRec)

	// Read the vote back.
	var votes v1.VoteList
	decode(t, c.do("GET", "/topic/"+topicID+"/prop/"+propID+"/vote", nil), &votes)
	if len(votes.GetItems()) != 1 || votes.GetItems()[0].GetContent().GetUserId() != id {
		t.Fatalf("vote not read back: %+v", &votes)
	}

	// Read the topic's votes, all and the caller's.
	for _, query := range []string{"", "?userId=" + id} {
		var topicVotes v1.VoteList
		decode(t, c.do("GET", "/topic/"+topicID+"/vote"+query, nil), &topicVotes)
		if len(topicVotes.GetItems()) != 1 || topicVotes.GetItems()[0].GetContent().GetPropId() != propID {
			t.Fatalf("topic votes%s: %+v", query, &topicVotes)
		}
	}

	// The author is the topic's member, and the topic is theirs.
	var members v1.MemberList
	decode(t, c.do("GET", "/topic/"+topicID+"/member", nil), &members)
	if len(members.GetItems()) != 1 || members.GetItems()[0].GetId() != id {
		t.Fatalf("members: %+v", &members)
	}
	var member v1.Member
	decode(t, c.do("GET", "/topic/"+topicID+"/member/"+id, nil), &member)
	if !proto.Equal(member.GetJoined(), topicRec.GetRecorded()) {
		t.Fatalf("joined = %v, want the topic's recorded %v", member.GetJoined(), topicRec.GetRecorded())
	}
	var mine v1.TopicList
	decode(t, c.do("GET", "/topic?memberId="+id, nil), &mine)
	if len(mine.GetItems()) != 1 || mine.GetItems()[0].GetId() != topicID {
		t.Fatalf("member topics: %+v", &mine)
	}
}

// TestCreatePropRefusesAPostedAuthor: the server sets a prop's author_id, so a
// request that posts one is a 400.
func TestCreatePropRefusesAPostedAuthor(t *testing.T) {
	_, mux := newTestServer(t)
	c := newClient(t, mux)
	user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
	suInterp, suSig := c.sign(user)
	var session v1.Session
	decode(t, c.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: suInterp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: suSig,
	}), &session)
	c.token = session.GetToken()

	topic := &v1.Topic{Name: "T"}
	tInterp, tSig := c.sign(topic)
	var topicRec v1.TopicSigned
	decode(t, c.do("POST", "/topic", &v1.TopicCreateRequest{Content: topic, Interpretation: tInterp, UserSignature: tSig}), &topicRec)

	prop := &v1.Prop{TopicId: topicRec.GetId(), Description: "ranked choice"}
	interp, sig := c.sign(prop)
	raw, err := contract.Marshal(&v1.PropCreateRequest{TopicId: topicRec.GetId(), Content: prop, Interpretation: interp, UserSignature: sig})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	body := strings.Replace(string(raw), "{", `{"authorId":"user:someone-else",`, 1)
	r := httptest.NewRequest("POST", routes.Prefix+"/topic/"+topicRec.GetId()+"/prop", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+c.token)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body %s", rec.Code, rec.Body.String())
	}
}

// --- unit tests -------------------------------------------------------------

// TestMintingPreservesSignature is the core invariant: the id and recorded time
// the server mints sit outside the {content, signature} the client hashed, so a
// signature that stood before assembly still verifies after it.
func TestMintingPreservesSignature(t *testing.T) {
	mem, mux := newTestServer(t)
	c := newClient(t, mux)

	user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
	suInterp, suSig := c.sign(user)
	var session v1.Session
	decode(t, c.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: suInterp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: suSig,
	}), &session)
	c.token = session.GetToken()
	var self v1.UserSigned
	decode(t, c.do("GET", "/self", nil), &self)

	topic := &v1.Topic{Name: "T"}
	interp, sig := c.sign(topic)
	var rec v1.TopicSigned
	decode(t, c.do("POST", "/topic", &v1.TopicCreateRequest{Content: topic, Interpretation: interp, UserSignature: sig}), &rec)

	if _, err := store.ParseID(store.TopicID, rec.GetId()); err != nil {
		t.Fatalf("create topic minted id: %v", err)
	}
	if rec.GetRecorded() == nil {
		t.Fatal("create topic returned no recorded timestamp")
	}
	stored, err := mem.GetTopic(t.Context(), rec.GetId())
	if err != nil {
		t.Fatalf("read back the topic: %v", err)
	}
	if err := signing.VerifyUser(&c.priv.PublicKey, stored.GetContent(), stored.GetInterpretation(), stored.GetUserSignature(), signing.ParticipantPolicy(testOrigin)); err != nil {
		t.Fatalf("signature broke across assembly: %v", err)
	}
}

// TestCreateTopicUnenrolledKey: authorship binds to the enrolled key, resolved
// below the seam. A write signed with a key the caller never enrolled resolves
// to no owner and is refused — the binding that a self-claimed signer id used to
// carry, now anchored in persistence.
func TestCreateTopicUnenrolledKey(t *testing.T) {
	_, mux := newTestServer(t)
	c := newClient(t, mux)
	user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
	suInterp, suSig := c.sign(user)
	var session v1.Session
	decode(t, c.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: suInterp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: suSig,
	}), &session)
	c.token = session.GetToken()

	// A second key, never enrolled, signing under the same session.
	other := newClient(t, mux)
	other.token = c.token
	topic := &v1.Topic{Name: "T"}
	interp, sig := other.sign(topic)
	rec := c.do("POST", "/topic", &v1.TopicCreateRequest{Content: topic, Interpretation: interp, UserSignature: sig})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body %s", rec.Code, rec.Body.String())
	}
}

// TestUnauthenticatedWithoutToken: an authenticated route with no session is a
// 401, and the handler never runs.
func TestUnauthenticatedWithoutToken(t *testing.T) {
	_, mux := newTestServer(t)
	c := newClient(t, mux)
	rec := c.do("GET", "/self", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestSignUpStructuralChecks rejects a missing enrolling key (the edge's O(1)
// check) and a key_id that does not thumbprint the key offered (the store's
// trust-on-first-use binding).
func TestSignUpStructuralChecks(t *testing.T) {
	_, mux := newTestServer(t)
	c := newClient(t, mux)
	user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}

	// No enrolling public key: rejected at the edge.
	interp, sig := c.sign(user)
	if rec := c.do("POST", "/signup", &v1.SignUpRequest{Content: user, Interpretation: interp, UserSignature: sig}); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing key: status = %d, want 400", rec.Code)
	}
	// key_id does not thumbprint public_key: refused by the store's binding.
	interp2, sig2 := c.sign(user)
	sig2.KeyId = "not-the-thumbprint"
	if rec := c.do("POST", "/signup", &v1.SignUpRequest{Content: user, Interpretation: interp2, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: sig2}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("mismatched key_id: status = %d, want 422", rec.Code)
	}
}

func TestLogin(t *testing.T) {
	tests := []struct {
		name  string
		login func(s *loginScene) *v1.LoginRequest
		want  string
	}{
		{name: "error - no assertion", want: "unauthenticated", login: func(*loginScene) *v1.LoginRequest { return &v1.LoginRequest{} }},
		{name: "error - a challenge no server minted", want: "unauthenticated", login: func(s *loginScene) *v1.LoginRequest {
			return &v1.LoginRequest{Assertion: s.ada.assertLogin([]byte("never minted"))}
		}},
		{name: "error - a challenge another server minted", want: "unauthenticated", login: func(s *loginScene) *v1.LoginRequest {
			other := newClient(s.t, mount(newInMemory(Config{Store: memstore.New(nil)})))
			return &v1.LoginRequest{Assertion: s.ada.assertLogin(other.challenge())}
		}},
		{name: "error - a record's assertion", want: "unauthenticated", login: func(s *loginScene) *v1.LoginRequest {
			_, sig := s.ada.sign(&v1.Topic{Name: "Elections"})
			return &v1.LoginRequest{Assertion: sig.GetAssertion()}
		}},
		{name: "error - an expired challenge", want: "unauthenticated", login: func(s *loginScene) *v1.LoginRequest {
			challenge := s.eve.challenge()
			*s.now = s.now.Add(auth.DefaultChallengeTTL)
			return &v1.LoginRequest{Assertion: s.eve.assertLogin(challenge)}
		}},
		{name: "error - a reused challenge", want: "unauthenticated", login: func(s *loginScene) *v1.LoginRequest {
			req := &v1.LoginRequest{Assertion: s.ada.assertLogin(s.ada.challenge())}
			if rec := s.ada.do("POST", "/login", req); rec.Code != http.StatusOK {
				s.t.Fatalf("first login: status %d, want 200", rec.Code)
			}
			return req
		}},
		{name: "error - a challenge a failed login spent", want: "unauthenticated", login: func(s *loginScene) *v1.LoginRequest {
			challenge := s.eve.challenge()
			if rec := s.eve.do("POST", "/login", &v1.LoginRequest{Assertion: s.eve.assertLogin(challenge)}); rec.Code != http.StatusUnauthorized {
				s.t.Fatalf("a stranger's login: status %d, want 401", rec.Code)
			}
			return &v1.LoginRequest{Assertion: s.eve.assertLogin(challenge)}
		}},
		{name: "error - a key no account holds", want: "unknown_key", login: func(s *loginScene) *v1.LoginRequest {
			return &v1.LoginRequest{Assertion: s.eve.assertLogin(s.eve.challenge())}
		}},
		{name: "error - a removed user's key", want: "unknown_key", login: func(s *loginScene) *v1.LoginRequest {
			user, err := s.store.GetUser(s.t.Context(), s.adaID)
			if err != nil {
				s.t.Fatalf("read Ada: %v", err)
			}
			if err := s.store.RemoveContent(s.t.Context(), user, &v1.Removal{UserId: s.adaID, Recorded: timestamppb.New(*s.now)}); err != nil {
				s.t.Fatalf("remove Ada: %v", err)
			}
			return &v1.LoginRequest{Assertion: s.ada.assertLogin(s.ada.challenge())}
		}},
		{name: "success - an enrolled key", login: func(s *loginScene) *v1.LoginRequest {
			return &v1.LoginRequest{Assertion: s.ada.assertLogin(s.ada.challenge())}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newLoginScene(t)
			rec := s.ada.do("POST", "/login", tt.login(s))
			if !strings.HasPrefix(tt.name, "success") {
				if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"`+tt.want+`"`) {
					t.Fatalf("status %d body %s, want 401 %s", rec.Code, rec.Body.String(), tt.want)
				}
				return
			}
			var session v1.Session
			decode(t, rec, &session)
			s.ada.token = session.GetToken()
			var self v1.UserSigned
			decode(t, s.ada.do("GET", "/self", nil), &self)
			if self.GetId() != s.adaID {
				t.Errorf("logged in as %q, want Ada, %q", self.GetId(), s.adaID)
			}
		})
	}
}

// failingAuthenticate is a store whose Authenticate fails with err.
type failingAuthenticate struct {
	store.Store
	err error
}

func (f failingAuthenticate) Authenticate(context.Context, []string, []byte, *v1.Signature_Assertion) (string, error) {
	return "", f.err
}

func TestLogin_StoreFailures(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		want     string
	}{
		{name: "error - SignatureInvalid", err: store.SignatureInvalid, wantCode: http.StatusUnauthorized, want: "unauthenticated"},
		{name: "error - NotFound", err: store.NotFound, wantCode: http.StatusUnauthorized, want: "unauthenticated"},
		{name: "error - Unauthenticated", err: store.Unauthenticated, wantCode: http.StatusUnauthorized, want: "unauthenticated"},
		{name: "error - UnknownKey", err: store.UnknownKey, wantCode: http.StatusUnauthorized, want: "unknown_key"},
		{name: "error - Unavailable", err: store.Unavailable, wantCode: http.StatusServiceUnavailable, want: "unavailable"},
		{name: "error - no Kind", err: errors.New("backend broke"), wantCode: http.StatusInternalServerError, want: "internal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newClient(t, mount(newInMemory(Config{Store: failingAuthenticate{err: tt.err}})))
			rec := c.login()
			if rec.Code != tt.wantCode || !strings.Contains(rec.Body.String(), `"`+tt.want+`"`) {
				t.Errorf("status %d body %s, want %d %s", rec.Code, rec.Body.String(), tt.wantCode, tt.want)
			}
		})
	}
}

// recheckingStore is a store whose second Authenticate answers id and err.
type recheckingStore struct {
	store.Store
	id    string
	err   error
	calls int
}

func (r *recheckingStore) Authenticate(ctx context.Context, keyIDs []string, challenge []byte, assertion *v1.Signature_Assertion) (string, error) {
	r.calls++
	if r.calls == 2 {
		return r.id, r.err
	}
	return r.Store.Authenticate(ctx, keyIDs, challenge, assertion)
}

// mintingSessions keeps the last pair it issues.
type mintingSessions struct {
	*auth.MemorySessions
	minted auth.Tokens
}

func (m *mintingSessions) Issue(ctx context.Context, callerID string) (auth.Tokens, error) {
	t, err := m.MemorySessions.Issue(ctx, callerID)
	m.minted = t
	return t, err
}

// assertEnded fails unless both tokens of the pair are refused.
func assertEnded(t *testing.T, s auth.Sessions, pair auth.Tokens) {
	t.Helper()
	if _, err := s.Resolve(t.Context(), pair.Access); err == nil {
		t.Error("the issued access token resolves, want it refused")
	}
	if _, _, err := s.Refresh(t.Context(), pair.Refresh); err == nil {
		t.Error("the issued refresh token refreshes, want it refused")
	}
}

// A login whose second Authenticate does not answer the first's owner ends
// the session it issued.
func TestLogin_RecheckFailures(t *testing.T) {
	tests := []struct {
		name     string
		id       string
		err      error
		wantCode int
		want     string
	}{
		{name: "error - Unauthenticated", err: store.Unauthenticated, wantCode: http.StatusUnauthorized, want: "unauthenticated"},
		{name: "error - another owner", id: store.NewID(store.UserID), wantCode: http.StatusUnauthorized, want: "unauthenticated"},
		{name: "error - Unavailable", err: store.Unavailable, wantCode: http.StatusServiceUnavailable, want: "unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := func() time.Time { return testNow }
			sessions := &mintingSessions{MemorySessions: auth.NewMemorySessionsWith(auth.MemoryConfig{Now: now})}
			c := newClient(t, mount(newInMemory(Config{Store: &recheckingStore{Store: memstore.New(nil), id: tt.id, err: tt.err}, Now: now, Sessions: sessions})))
			signUpAs(t, c, "Ada", "ada@example.com")
			rec := c.login()
			if rec.Code != tt.wantCode || !strings.Contains(rec.Body.String(), `"`+tt.want+`"`) {
				t.Errorf("status %d body %s, want %d %s", rec.Code, rec.Body.String(), tt.wantCode, tt.want)
			}
			assertEnded(t, sessions, sessions.minted)
		})
	}
}

// TestLoginAssertionSignsNoRecord: a login assertion's challenge is no
// record's digest, so it cannot sign one.
func TestLoginAssertionSignsNoRecord(t *testing.T) {
	s := newLoginScene(t)
	var session v1.Session
	decode(t, s.ada.login(), &session)
	s.ada.token = session.GetToken()

	topic := &v1.Topic{Name: "Elections"}
	interp, sig := s.ada.sign(topic)
	sig.Assertion = s.ada.assertLogin(s.ada.challenge())
	rec := s.ada.do("POST", "/topic", &v1.TopicCreateRequest{Content: topic, Interpretation: interp, UserSignature: sig})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"signature_invalid"`) {
		t.Errorf("status %d body %s, want 400 signature_invalid", rec.Code, rec.Body.String())
	}
}

// loginScene is a server on a clock the test moves, over a store the test
// reaches, Ada enrolled on it, and Eve, whose key no account holds.
type loginScene struct {
	t        *testing.T
	now      *time.Time
	store    *memstore.Store
	ada, eve *client
	adaID    string
}

func newLoginScene(t *testing.T) *loginScene {
	t.Helper()
	now := time.Unix(1_700_000_000, 0).UTC()
	st := memstore.New(nil)
	mux := mount(newInMemory(Config{Store: st, Now: func() time.Time { return now }}))
	s := &loginScene{t: t, now: &now, store: st, ada: newClient(t, mux), eve: newClient(t, mux)}
	user := &v1.User{Name: "Ada", Email: "ada@example.invalid", Country: "GB"}
	interp, sig := s.ada.sign(user)
	var session v1.Session
	decode(t, s.ada.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: interp, PublicKey: s.ada.publicKey(), CredentialId: s.ada.credentialID, UserHandle: s.ada.userHandle, UserSignature: sig,
	}), &session)
	s.ada.token = session.GetToken()
	s.adaID = s.ada.self()
	s.ada.token = ""
	return s
}

// TestMapErr pins every store.Kind to its HTTP status.
func TestMapErr(t *testing.T) {
	cases := []struct {
		kind store.Kind
		want int
		code routes.Code
	}{
		{store.NotFound, http.StatusNotFound, "not_found"},
		{store.AlreadyExists, http.StatusConflict, "already_exists"},
		{store.InvalidContent, http.StatusUnprocessableEntity, "invalid_content"},
		{store.SignatureInvalid, http.StatusBadRequest, "signature_invalid"},
		{store.SignatureStale, http.StatusBadRequest, "signature_stale"},
		{store.Unauthenticated, http.StatusUnauthorized, "unauthenticated"},
		{store.UnknownKey, http.StatusUnauthorized, "unknown_key"},
		{store.Unavailable, http.StatusServiceUnavailable, "unavailable"},
		{store.NotHolder, http.StatusForbidden, "not_holder"},
		{store.Submitted, http.StatusConflict, "submitted"},
		{store.Incomplete, http.StatusBadRequest, "incomplete"},
		{store.ReasonOmitted, http.StatusBadRequest, "reason_omitted"},
		{store.StaleRevision, http.StatusConflict, "stale_revision"},
		{store.Unconfirmed, http.StatusConflict, "unconfirmed"},
		{store.NotRunner, http.StatusForbidden, "not_runner"},
		{store.Finished, http.StatusConflict, "finished"},
		{store.SandboxRequired, http.StatusConflict, "sandbox_required"},
		{store.SandboxChanged, http.StatusConflict, "sandbox_changed"},
	}
	for _, tc := range cases {
		if got := mapErr(tc.kind); got.Status != tc.want || got.Code != tc.code {
			t.Errorf("mapErr(%s) = %d %q, want %d %q", tc.kind, got.Status, got.Code, tc.want, tc.code)
		}
	}
	// An error carrying no Kind is an internal 500.
	if got := mapErr(fmt.Errorf("raw backend boom")).Status; got != http.StatusInternalServerError {
		t.Errorf("unkinded error mapped to %d, want 500", got)
	}
}

// propsStore answers ListProps with a fixed set, which the filters of
// ListProps then narrow.
type propsStore struct {
	store.Store
	props []*v1.PropSigned
}

func (s propsStore) ListProps(context.Context, string) ([]*v1.PropSigned, error) {
	return s.props, nil
}

// TestListPropsFilters: type and paper_id each narrow the topic's props, a zero
// value filters nothing, and both together intersect.
func TestListPropsFilters(t *testing.T) {
	prop := func(id string, typ v1.Prop_Type, paperID string) *v1.PropSigned {
		p := &v1.Prop{TopicId: "topc:t", Type: typ}
		if paperID != "" {
			p.Subject = &v1.PropSubject{PaperId: paperID}
		}
		return &v1.PropSigned{Id: id, Content: p}
	}
	h := newInMemory(Config{Store: propsStore{props: []*v1.PropSigned{
		prop("a", v1.Prop_PaperScreen, "paper:1"),
		prop("b", v1.Prop_PaperEligible, "paper:1"),
		prop("c", v1.Prop_PaperScreen, "paper:2"),
		prop("d", v1.Prop_Statement, ""),
	}}})
	for _, tt := range []struct {
		name string
		req  *v1.PropListRequest
		want string
	}{
		{"no filter", &v1.PropListRequest{TopicId: "topc:t"}, "abcd"},
		{"type", &v1.PropListRequest{TopicId: "topc:t", Type: v1.Prop_PaperScreen}, "ac"},
		{"paper", &v1.PropListRequest{TopicId: "topc:t", PaperId: "paper:1"}, "ab"},
		{"both", &v1.PropListRequest{TopicId: "topc:t", Type: v1.Prop_PaperScreen, PaperId: "paper:1"}, "a"},
		{"none match", &v1.PropListRequest{TopicId: "topc:t", Type: v1.Prop_Statement, PaperId: "paper:1"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			list, err := h.ListProps(t.Context(), tt.req)
			if err != nil {
				t.Fatalf("ListProps: %v", err)
			}
			got := ""
			for _, p := range list.GetItems() {
				got += p.GetId()
			}
			if got != tt.want {
				t.Errorf("ListProps = %q, want %q", got, tt.want)
			}
		})
	}
}
