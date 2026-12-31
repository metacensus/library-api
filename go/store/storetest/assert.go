package storetest

import (
	"context"
	"slices"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

// Clauses more than one case or step quotes.
const (
	atomicity      = "One method is one atomic unit of work"
	readsAsWritten = "a read returns the record exactly as it was written"
)

type storeCase struct {
	name     string
	promise  string // the clause of store.go/errors.go/doc.go this enforces, verbatim
	hard     bool   // runs only against a Hard store
	remover  bool   // runs only against a store.Remover
	topics   bool   // runs against a store that holds the case's topics too, which is a store.Store: RunUnsigned's paper cases
	tamper   bool   // runs only against a store whose Harness sets Tamper
	verifier bool   // runs only against a key-requests store whose KeyRequestsHarness sets SessionVerifier
	alter    bool   // runs only against a store whose Harness sets Alter
	author   bool   // runs only against a store whose Harness sets RefusesForeignTopicAuthor
	oneKey   bool   // runs only against a store whose Harness sets OneKeyFloor

	given []step             // state built through the interface; each must succeed
	call  func(*scene) error // the one call under test
	want  store.Kind         // "" for success
	then  []step
}

func (c storeCase) title() string {
	if c.tamper || c.alter {
		return c.name
	}
	if c.want == "" {
		return "success - " + c.name
	}
	return "error - " + string(c.want) + ": " + c.name
}

// A step builds or observes state, failing the case on its own.
type step func(*scene)

type scene struct {
	t      *testing.T
	ctx    context.Context
	s      store.Store
	u      store.Unsigned
	f      store.Files
	tamper func(*testing.T, store.Store, proto.Message) func()
	emails *emails
	c      *storeCase

	// signatures counts what sign has made in the scene, so the nth signs n
	// milliseconds past signedAt: no two of a key's drafts share a challenge,
	// and every signature stays within a few seconds of recordedAt, well inside
	// store.SignatureWindow.
	signatures int

	ada, bob *participant

	// The key the call under test enrols: dev holds it, key is the record the
	// caller submits and possession the key's own signature over it; storedKey
	// and secondKey are what earlier steps enrolled.
	dev                       *participant
	key, storedKey, secondKey *v1.KeySigned
	possession                *v1.Signature

	// The second device a revocation case holds beside dev, the revocation the
	// call under test submits, and what earlier steps stored.
	dev2, dev3                   *participant
	revocation, storedRevocation *v1.KeyRevocationSigned

	// The draft the call under test submits, and what earlier steps stored.
	topic, storedTopic, otherTopic, secondTopic *v1.TopicSigned
	prop, storedProp, secondProp                *v1.PropSigned
	vote, standingVote, otherVote               *v1.VoteSigned
	secondVote                                  *v1.VoteSigned
	registration, storedRegistration            *v1.ProtocolRegistrationSigned

	publication, storedPublication, otherPublication *v1.Publication
	paper, storedPaper, secondPaper                  *v1.Paper

	version, storedVersion, secondVersion, otherVersion *v1.PublicationVersion
	file, storedFile, secondFile                        *v1.PublicationFile

	// The bytes store a RunBytes case runs against, and the body it puts.
	b      store.Bytes
	sha256 string
	body   []byte

	gotBytes []byte

	// The protocols store a RunProtocols case runs against, the protocol the
	// call under test writes, and what earlier steps stored.
	ps                     store.Protocols
	protocol, heldProtocol *v1.Protocol

	// The reviews store a RunReviews case runs against, and what it drafts and
	// stores there.
	rs store.Reviews
	rv reviewScene

	// The analyses store a RunAnalyses case runs against, and what it drafts
	// and stores there.
	as store.Analyses
	an analysisScene

	// The runs store a RunRuns case runs against, and what it drafts and
	// stores there.
	runs store.Runs
	rn   runScene
	ar   approvedScene
	pf   paperFilterScene

	// The run conversations store a RunRunChats case runs against, and what it
	// drafts and stores there.
	chats store.RunChats
	rc    chatScene

	// The key-requests store a RunKeyRequests case runs against, and what it
	// drafts and holds there.
	kr  store.KeyRequests
	krs keyRequestScene

	// The record the call under test removes the content of, and the removal.
	target  proto.Message
	removal *v1.Removal

	// The login the call under test authenticates: the candidate key ids, the
	// challenge, and the assertion over it.
	keyIDs    []string
	challenge []byte
	assertion *v1.Signature_Assertion

	got     proto.Message
	gotList []proto.Message
	gotID   string
}

func (c *storeCase) run(t *testing.T, h Harness, emails *emails) {
	if c.hard && h.Signatures != Hard {
		t.Skipf("runs only against a Hard store; this one declares %v", h.Signatures)
	}
	sc := &scene{t: t, ctx: t.Context(), s: h.Open(t), emails: emails, c: c}
	if _, ok := sc.s.(store.Remover); c.remover && !ok {
		t.Skip("runs only against a store.Remover; this one is not")
	}
	if c.tamper && h.Tamper == nil {
		t.Skip("runs only against a store whose Harness sets Tamper; this one sets none")
	}
	if c.author && !h.RefusesForeignTopicAuthor {
		t.Skip("runs only against a store whose Harness sets RefusesForeignTopicAuthor; this one does not")
	}
	if c.oneKey && !h.OneKeyFloor {
		t.Skip("runs only against a store whose Harness sets OneKeyFloor; this one does not")
	}
	sc.tamper = h.Tamper
	if c.alter {
		if h.Alter == nil {
			t.Skip("runs only against a store whose Harness sets Alter; this one sets none")
		}
		sc.tamper = h.Alter
	}
	sc.u = h.unsigned(t, sc.s)
	c.play(sc)
}

func (c *storeCase) runUnsigned(t *testing.T, h UnsignedHarness) {
	sc := &scene{t: t, ctx: t.Context(), u: h.Open(t), c: c}
	if c.topics {
		var ok bool
		if sc.s, ok = sc.u.(store.Store); !ok {
			t.Fatal("setup: the case needs a topic for its papers, but the store UnsignedHarness.Open returns is no store.Store")
		}
		sc.emails = newEmails()
	}
	c.play(sc)
}

func (c *storeCase) runFiles(t *testing.T, h FilesHarness) {
	sc := &scene{t: t, ctx: t.Context(), f: h.Open(t), emails: newEmails(), c: c}
	if h.Unsigned != nil {
		sc.u = h.Unsigned(t)
	} else {
		sc.u, _ = sc.f.(store.Unsigned)
	}
	c.play(sc)
}

func (c *storeCase) runBytes(t *testing.T, h BytesHarness) {
	c.play(&scene{t: t, ctx: t.Context(), b: h.Open(t), c: c})
}

func (c *storeCase) runProtocols(t *testing.T, h ProtocolsHarness) {
	c.play(&scene{t: t, ctx: t.Context(), ps: h.Open(t), c: c})
}

func (c *storeCase) runReviews(t *testing.T, h ReviewsHarness) {
	c.play(&scene{t: t, ctx: t.Context(), rs: h.Open(t), c: c})
}

func (c *storeCase) runAnalyses(t *testing.T, h AnalysesHarness) {
	c.play(&scene{t: t, ctx: t.Context(), as: h.Open(t), c: c})
}

func (c *storeCase) runRuns(t *testing.T, h RunsHarness) {
	c.play(&scene{t: t, ctx: t.Context(), runs: h.Open(t), c: c})
}

func (c *storeCase) runRunChats(t *testing.T, h RunChatsHarness) {
	st := h.Open(t)
	c.play(&scene{t: t, ctx: t.Context(), runs: st, chats: st, c: c})
}

func (c *storeCase) runKeyRequests(t *testing.T, h KeyRequestsHarness) {
	if c.hard && h.Signatures != Hard {
		t.Skipf("runs only against a Hard store; this one declares %v", h.Signatures)
	}
	if c.verifier && !h.SessionVerifier {
		t.Skip("runs only against a store whose harness sets SessionVerifier")
	}
	c.play(&scene{t: t, ctx: t.Context(), kr: h.Open(t), c: c})
}

func (c *storeCase) play(sc *scene) {
	for _, given := range c.given {
		given(sc)
	}
	assertKind(sc, c.call(sc), c.want)
	for _, then := range c.then {
		then(sc)
	}
}

// unsigned is the unsigned store the case creates and reads publications in.
func (sc *scene) unsigned() store.Unsigned {
	sc.t.Helper()
	if sc.u == nil {
		sc.t.Fatal("setup: the case needs a publication, but Harness.Unsigned is nil and Open's store is no store.Unsigned")
	}
	return sc.u
}

// withTopics marks cases as holding topics in the store they run against.
func withTopics(cases []storeCase) []storeCase {
	out := slices.Clone(cases)
	for i := range out {
		out[i].topics = true
	}
	return out
}

func (sc *scene) must(err error, what string) {
	sc.t.Helper()
	if err != nil {
		sc.t.Fatalf("setup: %s: %v", what, err)
	}
}

// assertKind holds an error to the Kind a promise names, by identity; "" means
// the call must succeed.
func assertKind(sc *scene, err error, want store.Kind) {
	sc.t.Helper()
	got := store.KindOf(err)
	if want == "" && err == nil || want != "" && got == want {
		return
	}
	if want == "" {
		sc.t.Fatalf("want success, got %v (Kind %q)\n  promise: %s", err, got, sc.c.promise)
	}
	sc.t.Fatalf("want Kind %q, got %v (Kind %q)\n  promise: %s", want, err, got, sc.c.promise)
}

func assertRecord(sc *scene, got, want proto.Message) {
	sc.t.Helper()
	if !proto.Equal(got, want) {
		sc.t.Fatalf("read back a different record\n  got:  %v\n  want: %v\n  promise: %s", got, want, sc.c.promise)
	}
}

// assertOnceIn holds a global list to containing want exactly once, by id; the
// rest of the list is whatever a shared store holds.
func assertOnceIn[M interface {
	proto.Message
	GetId() string
}](sc *scene, list []proto.Message, want M) {
	sc.t.Helper()
	var found []proto.Message
	for _, m := range list {
		if r, ok := m.(M); ok && r.GetId() == want.GetId() {
			found = append(found, m)
		}
	}
	if len(found) != 1 {
		sc.t.Fatalf("want %s listed once, found %d times\n  promise: %s", want.GetId(), len(found), sc.c.promise)
	}
	assertRecord(sc, found[0], want)
}

// assertExactly holds a list the case owns entirely to exactly want, in any
// order: no order is promised.
func assertExactly(sc *scene, list []proto.Message, want ...proto.Message) {
	sc.t.Helper()
	rest := slices.Clone(list)
	for _, w := range want {
		i := slices.IndexFunc(rest, func(m proto.Message) bool { return proto.Equal(m, w) })
		if i < 0 {
			sc.t.Fatalf("want listed, not found: %v\n  in: %v\n  promise: %s", w, list, sc.c.promise)
		}
		rest = slices.Delete(rest, i, i+1)
	}
	if len(rest) > 0 {
		sc.t.Fatalf("listed %d record(s) beyond the %d expected: %v\n  promise: %s", len(rest), len(want), rest, sc.c.promise)
	}
}

func messages[M proto.Message](list []M) []proto.Message {
	out := make([]proto.Message, len(list))
	for i, m := range list {
		out[i] = m
	}
	return out
}

// assertInOrder holds a list the case owns entirely to exactly want, in that
// order.
func assertInOrder(sc *scene, list []proto.Message, want ...proto.Message) {
	sc.t.Helper()
	if len(list) != len(want) {
		sc.t.Fatalf("listed %d record(s), want %d: %v\n  promise: %s", len(list), len(want), list, sc.c.promise)
	}
	for i, w := range want {
		assertRecord(sc, list[i], w)
	}
}
