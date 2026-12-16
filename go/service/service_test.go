package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

func newTestServer(t *testing.T) (*memstore.Store, http.Handler) {
	t.Helper()
	mem := memstore.New(nil)
	h := New(Config{
		Store:      mem,
		Now:        func() time.Time { return time.Unix(1_700_000_000, 0).UTC() },
		BcryptCost: 4, // bcrypt.MinCost: fast, this is a test
	})
	return mem, mount(h)
}

// TestRegisterMountsEveryRoute: every route in the manifest resolves to a
// handler Register mounted, so a route with no store behind it answers 501,
// never 404.
func TestRegisterMountsEveryRoute(t *testing.T) {
	mux := http.NewServeMux()
	New(Config{Store: memstore.New(nil)}).Register(server.StdMux{ServeMux: mux}, &server.Runtime{Prefix: routes.Prefix})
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

// TestRefreshTTLDrivesCookieMaxAge: Config.RefreshTTL sets the refresh cookie's
// Max-Age, so it cannot fall back to a hardcoded default and drift from the
// TTL the store actually enforces.
func TestRefreshTTLDrivesCookieMaxAge(t *testing.T) {
	const ttl = 3 * time.Hour
	mem := memstore.New(nil)
	h := New(Config{
		Store:      mem,
		Now:        func() time.Time { return time.Unix(1_700_000_000, 0).UTC() },
		BcryptCost: 4,
		RefreshTTL: ttl,
	})

	c := newClient(t, mount(h))
	user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
	suInterp, suSig := c.sign(user)
	signup := c.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Password: testPassword, Interpretation: suInterp, PublicKey: c.publicKey(), UserSignature: suSig,
	})
	cookie := refreshCookie(signup)
	if cookie == nil {
		t.Fatal("sign-up set no refresh cookie")
	}
	if want := int(ttl / time.Second); cookie.MaxAge != want {
		t.Errorf("cookie Max-Age = %d, want %d (Config.RefreshTTL)", cookie.MaxAge, want)
	}
}

// client is a signing API client over an in-process handler.
type client struct {
	t     *testing.T
	mux   http.Handler
	priv  *ecdsa.PrivateKey
	token string
}

func newClient(t *testing.T, mux http.Handler) *client {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return &client{t: t, mux: mux, priv: priv}
}

// testOrigin is the origin the test client's participant assertions carry.
const testOrigin = "http://localhost"

// testPassword is a fixture password every sign-up in these tests uses.
const testPassword = "correct horse battery staple"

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
	t := timestamppb.New(time.Unix(1_699_000_000, 0).UTC())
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
		Password:       testPassword,
		Interpretation: suInterp,
		PublicKey:      c.publicKey(),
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
		Content: user, Password: testPassword, Interpretation: suInterp, PublicKey: c.publicKey(), UserSignature: suSig,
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
		Content: user, Password: testPassword, Interpretation: suInterp, PublicKey: c.publicKey(), UserSignature: suSig,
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
		Content: user, Password: testPassword, Interpretation: suInterp, PublicKey: c.publicKey(), UserSignature: suSig,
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
	if rec := c.do("POST", "/signup", &v1.SignUpRequest{Content: user, Password: testPassword, Interpretation: interp, UserSignature: sig}); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing key: status = %d, want 400", rec.Code)
	}
	// key_id does not thumbprint public_key: refused by the store's binding.
	interp2, sig2 := c.sign(user)
	sig2.KeyId = "not-the-thumbprint"
	if rec := c.do("POST", "/signup", &v1.SignUpRequest{Content: user, Password: testPassword, Interpretation: interp2, PublicKey: c.publicKey(), UserSignature: sig2}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("mismatched key_id: status = %d, want 422", rec.Code)
	}
}

// TestLoginUnknownAndWrongAreIdentical: an unknown email and a wrong password
// return the same status, so login cannot be used to probe which emails exist.
func TestLoginUnknownAndWrongAreIdentical(t *testing.T) {
	_, mux := newTestServer(t)
	c := newClient(t, mux)
	user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
	interp, sig := c.sign(user)
	var session v1.Session
	decode(t, c.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Password: testPassword, Interpretation: interp, PublicKey: c.publicKey(), UserSignature: sig,
	}), &session)

	unknown := c.do("POST", "/login", &v1.LoginRequest{Email: "nobody@example.com", Password: "x"})
	wrong := c.do("POST", "/login", &v1.LoginRequest{Email: "ada@example.com", Password: "wrong"})
	if unknown.Code != http.StatusUnauthorized || wrong.Code != http.StatusUnauthorized {
		t.Fatalf("unknown=%d wrong=%d, want both 401", unknown.Code, wrong.Code)
	}
	// And the right password works.
	ok := c.do("POST", "/login", &v1.LoginRequest{Email: "ada@example.com", Password: testPassword})
	if ok.Code != http.StatusOK {
		t.Fatalf("correct login: status = %d, want 200; body %s", ok.Code, ok.Body.String())
	}
}

// TestMapErr pins every store.Kind to its HTTP status.
func TestMapErr(t *testing.T) {
	cases := []struct {
		kind store.Kind
		want int
		code string
	}{
		{store.NotFound, http.StatusNotFound, "not_found"},
		{store.AlreadyExists, http.StatusConflict, "already_exists"},
		{store.InvalidContent, http.StatusUnprocessableEntity, "invalid_content"},
		{store.SignatureInvalid, http.StatusBadRequest, "signature_invalid"},
		{store.Unauthenticated, http.StatusUnauthorized, "unauthenticated"},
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
	h := New(Config{Store: propsStore{props: []*v1.PropSigned{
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
