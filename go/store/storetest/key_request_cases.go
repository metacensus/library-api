package storetest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"sync"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	liveRequestClause  = "A request whose `expires` has passed, read against the store's clock, reads as absent (NotFound) everywhere, and its id may be posted again."
	requestTakenClause = "AlreadyExists while a request under the id lives, spent or not."
	requestSpendClause = "SpendKeyRequest marks the live request's session taken, atomically, so it is taken once."
	requestHoldsClause = "KeyRequestHoldsKey reports whether a live request, spent or not, holds a key whose key_id, its public key's thumbprint, is among keyIDs. A request holds its key until it expires, whatever becomes of the account."
	requestInvalid     = "SignatureInvalid if it does not verify"
	requestStale       = "SignatureStale if it verifies but its time is more than SignatureWindow from the request's recorded."
	requestVerifier    = "Unauthenticated if the session verifier is not the one the request was created with, which leaves it unspent;"
)

var createKeyRequestCases = append([]storeCase{
	{
		name:    "stores a Pending request",
		promise: "CreateKeyRequest stores a minted Pending request",
		given:   []step{requestDrafted},
		call:    createRequest,
		then:    []step{requestReadsBack},
	},
	{
		name:    "a live request holds the id",
		promise: requestTakenClause,
		given:   []step{requestHeld, requestDrafted, sameRequestID},
		call:    createRequest,
		want:    store.AlreadyExists,
		then:    []step{heldRequestReadsBack},
	},
	{
		name:    "a spent request holds the id",
		promise: requestTakenClause,
		given:   []step{requestHeld, requestSpent, requestDrafted, sameRequestID},
		call:    createRequest,
		want:    store.AlreadyExists,
		then:    []step{heldRequestReadsBack},
	},
	{
		name:    "a request that has expired held the id",
		promise: liveRequestClause,
		given:   []step{requestHeldExpired, requestDrafted, sameRequestID},
		call:    createRequest,
		then:    []step{requestReadsBack},
	},
	{
		name:    "the possession is signed over another account",
		promise: requestInvalid,
		given:   []step{requestDrafted, requestPossessionOverAnotherAccount},
		call:    createRequest,
		want:    store.SignatureInvalid,
		then:    []step{requestUnknown},
	},
	{
		name:    "the possession is absent",
		promise: requestInvalid,
		given:   []step{requestDrafted, requestPossessionAbsent},
		call:    createRequest,
		want:    store.SignatureInvalid,
		then:    []step{requestUnknown},
	},
	{
		name:    "the possession does not verify against the request's key",
		promise: requestInvalid,
		hard:    true,
		given:   []step{requestDrafted, requestPossessionByAnotherKey},
		call:    createRequest,
		want:    store.SignatureInvalid,
		then:    []step{requestUnknown},
	},
}, windowCases(windowed{
	given: []step{requestDrafted},
	draft: func(sc *scene) (*timestamppb.Timestamp, *timestamppb.Timestamp) {
		return sc.krs.request.GetRecorded(), sc.krs.request.GetPossession().GetTime()
	},
	forge:   requestPossessionByAnotherKey,
	invalid: requestInvalid,
	stale:   requestStale,
	call:    createRequest,
	landed:  []step{requestReadsBack},
	refused: []step{requestUnknown},
})...)

var getKeyRequestCases = []storeCase{
	{
		name:    "returns the request as written",
		promise: "GetKeyRequest returns the live request with the id, spent or not.",
		given:   []step{requestHeld},
		call:    getHeldRequest,
		then:    []step{gotHeldRequest},
	},
	{
		name:    "returns a spent request",
		promise: "GetKeyRequest returns the live request with the id, spent or not.",
		given:   []step{requestHeld, requestSpent},
		call:    getHeldRequest,
		then:    []step{gotHeldRequest},
	},
	{
		name:    "no request has the id",
		promise: "NotFound if there is none.",
		given:   []step{requestDrafted},
		call:    getRequest,
		want:    store.NotFound,
	},
	{
		name:    "the request has expired",
		promise: liveRequestClause,
		given:   []step{requestHeldExpired},
		call:    getHeldRequest,
		want:    store.NotFound,
	},
}

var spendKeyRequestCases = []storeCase{
	{
		name:    "spends a live request, which still reads",
		promise: requestSpendClause,
		given:   []step{requestHeld},
		call:    spendHeldRequest,
		then:    []step{heldRequestReadsBack, heldRequestIsSpent},
	},
	{
		name:    "the request is already spent",
		promise: "AlreadyExists if it is already spent.",
		given:   []step{requestHeld, requestSpent},
		call:    spendHeldRequest,
		want:    store.AlreadyExists,
		then:    []step{heldRequestReadsBack},
	},
	{
		name:    "the session verifier is not the request's",
		promise: requestVerifier,
		given:   []step{requestHeld},
		call:    spendHeldRequestAsAnother,
		want:    store.Unauthenticated,
		then:    []step{heldRequestReadsBack, heldRequestSpends},
	},
	{
		name:    "the session verifier is not the request's, which is spent",
		promise: requestVerifier,
		given:   []step{requestHeld, requestSpent},
		call:    spendHeldRequestAsAnother,
		want:    store.Unauthenticated,
		then:    []step{heldRequestReadsBack, heldRequestIsSpent},
	},
	{
		name:    "no request has the id",
		promise: "NotFound if there is no live request with the id",
		given:   []step{requestDrafted},
		call:    spendUnheldRequest,
		want:    store.NotFound,
	},
	{
		name:    "the request has expired",
		promise: liveRequestClause,
		given:   []step{requestHeldExpired},
		call:    spendHeldRequest,
		want:    store.NotFound,
	},
}

var keyRequestHoldsKeyCases = []storeCase{
	{
		name:    "a live request holds the key",
		promise: requestHoldsClause,
		given:   []step{requestHeld},
		call:    holdsRequestKey,
		then:    []step{requestKeyIsHeld(true)},
	},
	{
		name:    "a spent request holds the key",
		promise: requestHoldsClause,
		given:   []step{requestHeld, requestSpent},
		call:    holdsRequestKey,
		then:    []step{requestKeyIsHeld(true)},
	},
	{
		name:    "the request holding the key has expired",
		promise: liveRequestClause,
		given:   []step{requestHeldExpired},
		call:    holdsRequestKey,
		then:    []step{requestKeyIsHeld(false)},
	},
	{
		name:    "no request holds the key",
		promise: requestHoldsClause,
		given:   []step{requestHeld, requestDrafted},
		call:    holdsRequestKey,
		then:    []step{requestKeyIsHeld(false)},
	},
}

// keyRequestScene is what a RunKeyRequests case drafts and holds: the new
// device's key, the request the call under test submits with its session
// verifier, and the request as earlier steps left it with its verifier.
type keyRequestScene struct {
	dev                    *ecdsa.PrivateKey
	request                *v1.KeyRequest
	verifier, heldVerifier string
	held                   *v1.KeyRequest
	holds                  bool
}

// aRequestID is 32 random bytes, base64url, as a signed-in browser mints a
// request's id.
func aRequestID() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// fromNow is the store's clock d from now, at the microsecond a timestamp
// holds, for a request's expiry.
func fromNow(d time.Duration) *timestamppb.Timestamp {
	return timestamppb.New(time.Now().Add(d).Truncate(time.Microsecond))
}

// requestDrafted is a live Pending request naming a new device's key, with
// its possession over a fresh account.
func requestDrafted(sc *scene) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sc.must(err, "generate a key")
	public, err := signing.EncodePublicKey(&key.PublicKey)
	sc.must(err, "encode the key")
	sc.krs.dev = key
	sc.krs.verifier = aRequestID()
	sc.krs.request = &v1.KeyRequest{
		Id:           aRequestID(),
		Recorded:     timestamppb.New(recordedAt),
		Expires:      fromNow(10 * time.Minute),
		UserId:       store.NewID(store.UserID),
		PublicKey:    public,
		CredentialId: "Y3JlZGVudGlhbA",
		UserAgent:    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36",
		Network:      "203.0.113.0/24",
		State:        v1.KeyRequest_Pending,
	}
	sc.krs.request.Possession = sc.requestPossessionBy(key, sc.requestKeyID(), sc.krs.request.GetUserId())
}

func requestHeld(sc *scene) {
	requestDrafted(sc)
	sc.must(createRequest(sc), "create the request")
	sc.krs.held, sc.krs.heldVerifier = proto.Clone(sc.krs.request).(*v1.KeyRequest), sc.krs.verifier
}

// requestHeldExpired holds a request that has already expired.
func requestHeldExpired(sc *scene) {
	requestDrafted(sc)
	sc.krs.request.Expires = fromNow(-time.Minute)
	sc.must(createRequest(sc), "create the expired request")
	sc.krs.held, sc.krs.heldVerifier = proto.Clone(sc.krs.request).(*v1.KeyRequest), sc.krs.verifier
}

// requestSpent spends the held request.
func requestSpent(sc *scene) { sc.must(spendHeldRequest(sc), "spend the request") }

// sameRequestID makes the drafted request collide with the held one.
func sameRequestID(sc *scene) { sc.krs.request.Id = sc.krs.held.GetId() }

// requestPossessionBy is the possession key makes over Key{the drafted
// request's key, its credential, userID}, naming keyID.
func (sc *scene) requestPossessionBy(key *ecdsa.PrivateKey, keyID, userID string) *v1.KeyRequest_Possession {
	sc.t.Helper()
	req := sc.krs.request
	content := &v1.Key{PublicKey: req.GetPublicKey(), CredentialId: req.GetCredentialId(), UserId: userID}
	_, sig := sc.sign(key, keyID, content)
	return &v1.KeyRequest_Possession{Assertion: sig.GetAssertion(), Time: sig.GetTime()}
}

func (sc *scene) requestKeyID() string {
	sc.t.Helper()
	id, err := signing.KeyID(&sc.krs.dev.PublicKey)
	sc.must(err, "thumbprint the key")
	return id
}

func requestPossessionOverAnotherAccount(sc *scene) {
	sc.krs.request.Possession = sc.requestPossessionBy(sc.krs.dev, sc.requestKeyID(), store.NewID(store.UserID))
}

// requestPossessionByAnotherKey is a possession over the right content, naming
// the request's key, signed by a key that is not it.
func requestPossessionByAnotherKey(sc *scene) {
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sc.must(err, "generate another key")
	sc.krs.request.Possession = sc.requestPossessionBy(other, sc.requestKeyID(), sc.krs.request.GetUserId())
}

func requestPossessionAbsent(sc *scene) { sc.krs.request.Possession = nil }

func createRequest(sc *scene) error {
	return sc.kr.CreateKeyRequest(sc.ctx, store.KeyRequestCreate{Request: proto.Clone(sc.krs.request).(*v1.KeyRequest), SessionVerifier: sc.krs.verifier})
}

func getRequest(sc *scene) (err error) {
	sc.got, err = sc.kr.GetKeyRequest(sc.ctx, sc.krs.request.GetId())
	return err
}

func getHeldRequest(sc *scene) (err error) {
	sc.got, err = sc.kr.GetKeyRequest(sc.ctx, sc.krs.held.GetId())
	return err
}

func spendHeldRequest(sc *scene) error {
	return sc.kr.SpendKeyRequest(sc.ctx, store.KeyRequestSpend{ID: sc.krs.held.GetId(), SessionVerifier: sc.krs.heldVerifier})
}

// spendHeldRequestAsAnother spends the held request with a verifier it was
// not created with.
func spendHeldRequestAsAnother(sc *scene) error {
	return sc.kr.SpendKeyRequest(sc.ctx, store.KeyRequestSpend{ID: sc.krs.held.GetId(), SessionVerifier: aRequestID()})
}

func spendUnheldRequest(sc *scene) error {
	return sc.kr.SpendKeyRequest(sc.ctx, store.KeyRequestSpend{ID: sc.krs.request.GetId(), SessionVerifier: sc.krs.verifier})
}

// holdsRequestKey asks whether a request holds the drafted request's key,
// among an id no key has.
func holdsRequestKey(sc *scene) (err error) {
	sc.krs.holds, err = sc.kr.KeyRequestHoldsKey(sc.ctx, []string{"no-such-key", sc.requestKeyID()})
	return err
}

func requestKeyIsHeld(want bool) step {
	return func(sc *scene) {
		sc.t.Helper()
		if sc.krs.holds != want {
			sc.t.Errorf("KeyRequestHoldsKey = %v, want %v\n  promise: %s", sc.krs.holds, want, sc.c.promise)
		}
	}
}

func gotHeldRequest(sc *scene) {
	sc.t.Helper()
	assertRecord(sc, sc.got, sc.krs.held)
}

// requestReadsBack reads the drafted request back as the call wrote it.
func requestReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getRequest(sc), "read the request back")
	assertRecord(sc, sc.got, sc.krs.request)
}

// requestUnknown finds no request under the drafted id.
func requestUnknown(sc *scene) {
	sc.t.Helper()
	assertKind(sc, getRequest(sc), store.NotFound)
}

// heldRequestReadsBack reads the held request back as earlier steps left it.
func heldRequestReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getHeldRequest(sc), "read the held request back")
	gotHeldRequest(sc)
}

// heldRequestSpends spends the held request with its own verifier: a refused
// spend left it unspent.
func heldRequestSpends(sc *scene) {
	sc.t.Helper()
	assertKind(sc, spendHeldRequest(sc), "")
}

// heldRequestIsSpent finds the held request's session taken: a second spend
// is AlreadyExists.
func heldRequestIsSpent(sc *scene) {
	sc.t.Helper()
	assertKind(sc, spendHeldRequest(sc), store.AlreadyExists)
}

// concurrentSpends spends one request several times at once: exactly one
// spend succeeds, and the rest are AlreadyExists.
func concurrentSpends(t *testing.T, h KeyRequestsHarness) {
	const spenders = 8
	sc := &scene{t: t, ctx: t.Context(), kr: h.Open(t), c: &storeCase{promise: requestSpendClause}}
	requestHeld(sc)

	errs := make([]error, spenders)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range spenders {
		wg.Go(func() {
			<-start
			errs[i] = spendHeldRequest(sc)
		})
	}
	close(start)
	wg.Wait()

	won := 0
	for i, err := range errs {
		switch {
		case err == nil:
			won++
		case store.KindOf(err) != store.AlreadyExists:
			t.Fatalf("spend %d = %v, want AlreadyExists\n  promise: %s", i, err, requestSpendClause)
		}
	}
	if won != 1 {
		t.Fatalf("%d spends succeeded, want exactly one\n  promise: %s", won, requestSpendClause)
	}
}

// KeyRequest is a Pending request recorded at recorded and expiring at
// expires, naming key under a fresh id and account, its possession signed by
// key at recorded from rpID, as a passkey on that domain makes it. A backend's
// own tests build a request with it.
func KeyRequest(t testing.TB, key *ecdsa.PrivateKey, rpID string, recorded, expires time.Time) *v1.KeyRequest {
	t.Helper()
	public, err := signing.EncodePublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("storetest: encode the key: %v", err)
	}
	keyID, err := signing.KeyID(&key.PublicKey)
	if err != nil {
		t.Fatalf("storetest: thumbprint the key: %v", err)
	}
	req := &v1.KeyRequest{
		Id:           aRequestID(),
		Recorded:     timestamppb.New(recorded),
		Expires:      timestamppb.New(expires),
		UserId:       store.NewID(store.UserID),
		PublicKey:    public,
		CredentialId: "Y3JlZGVudGlhbA",
		State:        v1.KeyRequest_Pending,
	}
	content := &v1.Key{PublicKey: public, CredentialId: req.GetCredentialId(), UserId: req.GetUserId()}
	at := timestamppb.New(recorded)
	challenge, err := signing.UserChallenge(content, signing.Interpretation(content), keyID, at)
	if err != nil {
		t.Fatalf("storetest: compute the challenge: %v", err)
	}
	assertion, err := signing.Assert(key, challenge, signing.AuthenticatorData(rpID, signing.FlagUP|signing.FlagUV),
		signing.ClientData{Type: signing.TypeGet, Origin: "https://" + rpID})
	if err != nil {
		t.Fatalf("storetest: assert: %v", err)
	}
	req.Possession = &v1.KeyRequest_Possession{Assertion: assertion, Time: at}
	return req
}
