package storetest

import (
	"crypto/rand"
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

var createAccountCases = []storeCase{
	{
		name:    "publicKey absent",
		promise: "InvalidContent if publicKey is absent",
		given:   []step{adaDrafted, adaOffersNoKey},
		call:    enrolAda,
		want:    store.InvalidContent,
		then:    []step{adaIDUnknown, adaEmailFree},
	},
	{
		name:    "key_id does not thumbprint publicKey",
		promise: "InvalidContent if publicKey is absent or key_id does not thumbprint it",
		given:   []step{adaDrafted, bobDrafted, adaOffersBobsKey},
		call:    enrolAda,
		want:    store.InvalidContent,
		then:    []step{adaIDUnknown, adaEmailFree},
	},
	{
		name:    "id is not a user id",
		promise: "or if the id is not a user id",
		given:   []step{adaDrafted, adaIDIsATopicID},
		call:    enrolAda,
		want:    store.InvalidContent,
		then:    []step{adaEmailFree, adaKeyUnbound},
	},
	{
		name:    "enrolling assertion does not stand",
		promise: "SignatureInvalid if the enrolling assertion does not stand",
		hard:    true,
		given:   []step{adaDrafted, adaEnrolmentAltered},
		call:    enrolAda,
		want:    store.SignatureInvalid,
		then:    []step{adaIDUnknown, adaEmailFree},
	},

	{
		name:    "persists the user and binds their key",
		promise: "CreateAccount persists a new user and, with it, the signing key every later write of theirs is verified against",
		given:   []step{adaDrafted},
		call:    enrolAda,
		then:    []step{adaReadsBack, adaLogsIn, adaKeyBound},
	},

	{
		name:    "email taken",
		promise: "AlreadyExists if the email is taken",
		given:   []step{bobEnrolled, adaDrafted, adaTakesBobsEmail},
		call:    enrolAda,
		want:    store.AlreadyExists,
		then:    []step{bobUnchanged, adaIDUnknown, adaKeyUnbound},
	},
	{
		name:    "id collides",
		promise: "the minted id collides",
		given:   []step{bobEnrolled, adaDrafted, adaTakesBobsID},
		call:    enrolAda,
		want:    store.AlreadyExists,
		then:    []step{bobUnchanged, adaEmailFree, adaKeyUnbound},
	},
	{
		name:    "key_id already bound",
		promise: "or key_id is already bound",
		given:   []step{bobEnrolled, adaDrafted, adaOffersBobsEnrolledKey},
		call:    enrolAda,
		want:    store.AlreadyExists,
		then:    []step{bobUnchanged, bobKeyBound, adaIDUnknown, adaEmailFree},
	},
	{
		name:    "email differs only in case",
		promise: "compared byte-exact: no case folding or normalization",
		given:   []step{bobEnrolled, adaDrafted, adaTakesBobsEmailUpperCased},
		call:    enrolAda,
		then:    []step{adaReadsBack, adaLogsIn, bobUnchanged},
	},
	{
		name:    "key_id revoked",
		promise: "or key_id is already bound, a revoked key included",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked, bobOffersTheRevokedDeviceKey},
		call:    enrolBob,
		want:    store.AlreadyExists,
		then:    []step{bobIDUnknown},
	},
	// Omitted: an empty email has no Kind stated.
}

var authenticateCases = []storeCase{
	{
		name:    "keyIDs empty",
		promise: "Unauthenticated if keyIDs is empty",
		given:   []step{adaEnrolled, adaAssertsLogin, noKeyIDs},
		call:    authenticate,
		want:    store.Unauthenticated,
	},
	{
		name:    "owner's content removed",
		promise: "the enrolled key's owner's content a Remover removed",
		remover: true,
		given:   []step{adaEnrolled, adaAssertsLogin, targets(func(sc *scene) proto.Message { return sc.ada.user }), removeFirst},
		call:    authenticate,
		want:    store.UnknownKey,
	},
	{
		name:    "owner's content removed, assertion from another origin",
		promise: "whether or not the assertion stands",
		hard:    true,
		remover: true,
		given:   []step{adaEnrolled, adaAssertsLoginFromAnotherOrigin, targets(func(sc *scene) proto.Message { return sc.ada.user }), removeFirst},
		call:    authenticate,
		want:    store.UnknownKey,
	},
	{
		name:    "no key enrolled",
		promise: "UnknownKey if none of keyIDs is enrolled",
		given:   []step{adaDrafted, adaAssertsLogin},
		call:    authenticate,
		want:    store.UnknownKey,
	},
	{
		name:    "assertion over another challenge",
		promise: "a webauthn.get whose clientDataJSON.challenge is challenge",
		hard:    true,
		given:   []step{adaEnrolled, adaAssertsLogin, challengeChanged},
		call:    authenticate,
		want:    store.Unauthenticated,
	},
	{
		name:    "assertion from another origin",
		promise: "its origin and user verification included",
		hard:    true,
		given:   []step{adaEnrolled, adaAssertsLoginFromAnotherOrigin},
		call:    authenticate,
		want:    store.Unauthenticated,
	},
	{
		name:    "assertion without user verification",
		promise: "its origin and user verification included",
		hard:    true,
		given:   []step{adaEnrolled, adaAssertsLoginUnverified},
		call:    authenticate,
		want:    store.Unauthenticated,
	},
	{
		name:    "enrolled key revoked",
		promise: "or the enrolled key is revoked and its owner's content stands",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked, deviceAssertsLogin},
		call:    authenticate,
		want:    store.Unauthenticated,
	},
	{
		name:    "the first enrolled id is not the signer's",
		promise: "A later id is not tried once one is enrolled",
		hard:    true,
		given:   []step{adaEnrolled, bobEnrolled, bobAssertsLogin, adasKeyIDFirst},
		call:    authenticate,
		want:    store.Unauthenticated,
	},

	{
		name:    "enrolled key",
		promise: "Authenticate returns the owner of the first of keyIDs that is enrolled",
		given:   []step{adaEnrolled, adaAssertsLogin},
		call:    authenticate,
		then:    []step{authenticatedAda},
	},
	{
		name:    "the second of two ids is enrolled",
		promise: "Authenticate returns the owner of the first of keyIDs that is enrolled",
		given:   []step{bobDrafted, adaEnrolled, adaAssertsLogin, bobsKeyIDFirst},
		call:    authenticate,
		then:    []step{authenticatedAda},
	},
}

var getUserCases = []storeCase{
	{
		name:    "returns the user as written",
		promise: readsAsWritten,
		given:   []step{adaEnrolled},
		call:    getAda,
		then:    []step{gotAda},
	},
	{
		name:    "no such id",
		promise: "NotFound if absent",
		given:   []step{adaDrafted},
		call:    getAda,
		want:    store.NotFound,
	},
}

var listUsersCases = []storeCase{
	{
		name:    "lists each user once",
		promise: "ListUsers returns every user",
		given:   []step{adaEnrolled, bobEnrolled},
		call:    listUsers,
		then:    []step{listsAdaOnce, listsBobOnce},
	},
}

func adaDrafted(sc *scene) { sc.ada = sc.newParticipant("Ada") }
func bobDrafted(sc *scene) { sc.bob = sc.newParticipant("Bob") }

func adaEnrolled(sc *scene) {
	adaDrafted(sc)
	sc.must(enrolAda(sc), "enrol Ada")
}

func bobEnrolled(sc *scene) {
	bobDrafted(sc)
	sc.must(sc.s.CreateAccount(sc.ctx, sc.bob.user, sc.bob.publicKey, sc.bob.credentialID, sc.bob.userHandle), "enrol Bob")
}

func adaOffersNoKey(sc *scene)   { sc.ada.publicKey = "" }
func adaOffersBobsKey(sc *scene) { sc.ada.publicKey = sc.bob.publicKey }
func adaTakesBobsID(sc *scene)   { sc.ada.user.Id = sc.bob.user.GetId() }
func adaIDIsATopicID(sc *scene)  { sc.ada.user.Id = store.NewID(store.TopicID) }

func adaOffersBobsEnrolledKey(sc *scene) {
	sc.ada.key, sc.ada.keyID, sc.ada.publicKey = sc.bob.key, sc.bob.keyID, sc.bob.publicKey
	sc.ada.user.Interpretation, sc.ada.user.UserSignature = sc.sign(sc.ada.key, sc.ada.keyID, sc.ada.user.GetContent())
}

func adaTakesBobsEmail(sc *scene) { sc.takeEmail(sc.ada, sc.bob.user.GetContent().GetEmail()) }

func adaTakesBobsEmailUpperCased(sc *scene) {
	sc.takeEmail(sc.ada, strings.ToUpper(sc.bob.user.GetContent().GetEmail()))
}

// takeEmail re-signs p's sign-up over email.
func (sc *scene) takeEmail(p *participant, email string) {
	content := proto.Clone(p.user.GetContent()).(*v1.User)
	content.Email = email
	p.user.Content = content
	p.user.Interpretation, p.user.UserSignature = sc.sign(p.key, p.keyID, content)
}

func adaEnrolmentAltered(sc *scene) { sc.ada.user.Content.Name += " (altered)" }

func enrolAda(sc *scene) error {
	return sc.s.CreateAccount(sc.ctx, sc.ada.user, sc.ada.publicKey, sc.ada.credentialID, sc.ada.userHandle)
}

func authenticate(sc *scene) (err error) {
	sc.gotID, err = sc.s.Authenticate(sc.ctx, sc.keyIDs, sc.challenge, sc.assertion)
	return err
}

func adaAssertsLogin(sc *scene) { sc.assertLogin(sc.ada, Origin, signing.FlagUP|signing.FlagUV) }
func bobAssertsLogin(sc *scene) { sc.assertLogin(sc.bob, Origin, signing.FlagUP|signing.FlagUV) }

func adaAssertsLoginFromAnotherOrigin(sc *scene) {
	sc.assertLogin(sc.ada, "https://other.invalid", signing.FlagUP|signing.FlagUV)
}

func adaAssertsLoginUnverified(sc *scene) { sc.assertLogin(sc.ada, Origin, signing.FlagUP) }

// assertLogin has p assert a login over a fresh challenge, naming p's key.
func (sc *scene) assertLogin(p *participant, origin string, flags byte) {
	sc.t.Helper()
	sc.challenge = []byte(rand.Text())
	sc.assertion = sc.login(p, sc.challenge, origin, flags)
	sc.keyIDs = []string{p.keyID}
}

func noKeyIDs(sc *scene)         { sc.keyIDs = nil }
func challengeChanged(sc *scene) { sc.challenge = []byte(rand.Text()) }
func adasKeyIDFirst(sc *scene)   { sc.keyIDs = []string{sc.ada.keyID, sc.bob.keyID} }
func bobsKeyIDFirst(sc *scene)   { sc.keyIDs = []string{sc.bob.keyID, sc.ada.keyID} }

func authenticatedAda(sc *scene) {
	sc.t.Helper()
	if sc.gotID != sc.ada.user.GetId() {
		sc.t.Fatalf("authenticated %q, want Ada, %q\n  promise: %s", sc.gotID, sc.ada.user.GetId(), sc.c.promise)
	}
}

func getAda(sc *scene) (err error) {
	sc.got, err = sc.s.GetUser(sc.ctx, sc.ada.user.GetId())
	return err
}

func listUsers(sc *scene) error {
	list, err := sc.s.ListUsers(sc.ctx)
	sc.gotList = messages(list)
	return err
}

func gotAda(sc *scene)       { assertRecord(sc, sc.got, sc.ada.user) }
func listsAdaOnce(sc *scene) { assertOnceIn(sc, sc.gotList, sc.ada.user) }
func listsBobOnce(sc *scene) { assertOnceIn(sc, sc.gotList, sc.bob.user) }

func adaReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getAda(sc), "read Ada back")
	gotAda(sc)
}

func adaLogsIn(sc *scene) { sc.logsIn(sc.ada) }

// logsIn: p's key, bound at enrolment, logs in as p.
func (sc *scene) logsIn(p *participant) {
	sc.t.Helper()
	challenge := []byte(rand.Text())
	id, err := sc.s.Authenticate(sc.ctx, []string{p.keyID}, challenge, sc.login(p, challenge, Origin, signing.FlagUP|signing.FlagUV))
	sc.must(err, p.user.GetContent().GetName()+" logs in")
	if id != p.user.GetId() {
		sc.t.Fatalf("%s's key logs in as %q, want %q\n  promise: %s", p.user.GetContent().GetName(), id, p.user.GetId(), sc.c.promise)
	}
}

func adaKeyBound(sc *scene) { sc.keyBound(sc.ada) }
func bobKeyBound(sc *scene) { sc.keyBound(sc.bob) }

func (sc *scene) keyBound(p *participant) {
	sc.t.Helper()
	sc.must(sc.s.CreateTopic(sc.ctx, p.user.GetId(), sc.topicBy(p, aTopic())), "create a topic with "+p.user.GetContent().GetName()+"'s key")
}

// adaKeyUnbound: a refused enrolment bound no key; either disputed Kind is
// accepted (see createTopicCases).
func adaKeyUnbound(sc *scene) {
	sc.t.Helper()
	err := sc.s.CreateTopic(sc.ctx, sc.ada.user.GetId(), sc.topicBy(sc.ada, aTopic()))
	if k := store.KindOf(err); k != store.Unauthenticated && k != store.SignatureInvalid {
		sc.t.Fatalf("a topic signed with the refused enrolment's key: got %v (Kind %q), want it refused\n  promise: %s", err, k, atomicity)
	}
}

func adaIDUnknown(sc *scene) {
	sc.t.Helper()
	_, err := sc.s.GetUser(sc.ctx, sc.ada.user.GetId())
	if store.KindOf(err) != store.NotFound {
		sc.t.Fatalf("the refused user is readable by id: got %v\n  promise: %s", err, atomicity)
	}
}

// adaEmailFree: a refused enrolment kept no email, so another may enrol with it.
func adaEmailFree(sc *scene) {
	sc.t.Helper()
	carol := sc.newParticipant("Carol")
	sc.takeEmail(carol, sc.ada.user.GetContent().GetEmail())
	if err := sc.s.CreateAccount(sc.ctx, carol.user, carol.publicKey, carol.credentialID, carol.userHandle); err != nil {
		sc.t.Fatalf("the refused user's email is taken: %v\n  promise: %s", err, atomicity)
	}
}

func bobUnchanged(sc *scene) {
	sc.t.Helper()
	got, err := sc.s.GetUser(sc.ctx, sc.bob.user.GetId())
	sc.must(err, "read Bob back")
	assertRecord(sc, got, sc.bob.user)
	sc.logsIn(sc.bob)
}
