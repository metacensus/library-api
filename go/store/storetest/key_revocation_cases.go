package storetest

import (
	"crypto/rand"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	revokedFirst = "Unauthenticated if the signing key is not a live key of callerID's account; that is checked first."
	revokedSigns = "it matches no callerID, so every write refuses it as signer"
	namedSigns   = "A live key of the account signs it, a named key included."
	floor        = "or if the revocation would leave the account fewer than two live keys"
)

// refusedRevocation observes a refused revocation: it is not listed, and the
// device key it named still signs.
var refusedRevocation = []step{adaHasNoRevocations, deviceStillSigns}

var createKeyRevocationCases = []storeCase{
	{
		name:    "user_signature absent",
		promise: revokedFirst,
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDevice, revocationUnsigned},
		call:    adaRevokes,
		want:    store.Unauthenticated,
		then:    refusedRevocation,
	},
	{
		name:    "signed by a key of another account",
		promise: revokedFirst,
		given:   []step{adaEnrolled, bobEnrolled, adaHoldsTwoDevices, revocationOfDeviceByBob},
		call:    adaRevokes,
		want:    store.Unauthenticated,
		then:    refusedRevocation,
	},
	{
		name:    "caller is not the signer's owner",
		promise: revokedFirst,
		given:   []step{adaEnrolled, bobEnrolled, adaHoldsTwoDevices, revocationOfDevice},
		call:    bobRevokes,
		want:    store.Unauthenticated,
		then:    refusedRevocation,
	},
	{
		name:    "signed by a revoked key",
		promise: revokedFirst,
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked, revocationOfSecondDeviceByDevice},
		call:    adaRevokes,
		want:    store.Unauthenticated,
		then:    []step{adaListsOnlyTheStoredRevocation, secondDeviceStillSigns},
	},
	{
		name:    "owner's content removed",
		promise: "A key whose owner's content a Remover removed matches no callerID",
		remover: true,
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDevice, targets(func(sc *scene) proto.Message { return sc.ada.user }), removeFirst},
		call:    adaRevokes,
		want:    store.Unauthenticated,
		then:    []step{adaHasNoRevocations},
	},
	{
		name:    "signature does not stand",
		promise: "SignatureInvalid if the signature does not stand.",
		hard:    true,
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDevice, revocationAltered},
		call:    adaRevokes,
		want:    store.SignatureInvalid,
		then:    refusedRevocation,
	},
	{
		name:    "key_ids empty",
		promise: "InvalidContent if key_ids is empty or names a key twice",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfNoKey},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    refusedRevocation,
	},
	{
		name:    "a key named twice",
		promise: "InvalidContent if key_ids is empty or names a key twice",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDeviceTwice},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    refusedRevocation,
	},
	{
		name:    "a key of another account",
		promise: "if a named key is not bound to callerID's account",
		given:   []step{adaEnrolled, bobEnrolled, adaHoldsTwoDevices, revocationOfBobsKey},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    []step{adaHasNoRevocations, bobKeyBound},
	},
	{
		name:    "a key bound to no account",
		promise: "if a named key is not bound to callerID's account",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfAnUnboundKey},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    refusedRevocation,
	},
	{
		name:    "user_id is another account",
		promise: "if content.user_id is not callerID, if the id is not a key revocation id",
		given:   []step{adaEnrolled, bobEnrolled, adaHoldsTwoDevices, revocationOfDeviceForBob},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    refusedRevocation,
	},
	{
		name:    "user_id absent",
		promise: "if content.user_id is not callerID, if the id is not a key revocation id",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDeviceForNobody},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    refusedRevocation,
	},
	{
		name:    "id is not a key revocation id",
		promise: "if the id is not a key revocation id",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDevice, revocationIDIsAKeyID},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    refusedRevocation,
	},
	{
		name:    "recorded at the zero time",
		promise: "if recorded is the zero time",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDevice, revocationRecordedAtTheZeroTime},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    refusedRevocation,
	},
	{
		name:    "the sign-up key, the account's only key",
		promise: floor,
		given:   []step{adaEnrolled, revocationOfSignUpKey},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    []step{adaHasNoRevocations, adaKeyBound, adaLogsIn},
	},
	{
		name:    "one of two keys",
		promise: floor,
		given:   []step{adaEnrolled, deviceKeyEnrolled, revocationOfDevice},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    refusedRevocation,
	},
	{
		name:    "two of three keys",
		promise: floor,
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfBothKeys},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    []step{adaHasNoRevocations, deviceStillSigns, adaKeyBound},
	},
	{
		name:    "a second revocation of another key leaving one live key",
		promise: "so of two concurrent revocations the one stored second is refused if together they cross it",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked, revocationOfSecondDevice},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    []step{adaListsOnlyTheStoredRevocation, secondDeviceStillSigns, adaKeyBound},
	},
	{
		name:    "every key the account holds live",
		promise: floor,
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked, revocationOfSignUpKeyAndSecondDevice},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    []step{adaListsOnlyTheStoredRevocation, secondDeviceStillSigns, adaKeyBound},
	},
	{
		name:    "a live key beside another account's",
		promise: "if a named key is not bound to callerID's account",
		given:   []step{adaEnrolled, bobEnrolled, adaHoldsTwoDevices, revocationOfDeviceAndBobsKey},
		call:    adaRevokes,
		want:    store.InvalidContent,
		then:    []step{adaHasNoRevocations, deviceStillSigns, bobKeyBound},
	},

	{
		name:    "a key revokes another of its account",
		promise: revokedSigns,
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDevice},
		call:    adaRevokes,
		then:    []step{adaListsTheRevocation, deviceSignsNothing, adaKeyBound},
	},
	{
		name:    "a key revokes itself",
		promise: namedSigns,
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDeviceByDevice},
		call:    adaRevokes,
		then:    []step{adaListsTheRevocation, deviceSignsNothing, adaKeyBound},
	},
	{
		name:    "a key revokes the sign-up key",
		promise: namedSigns,
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfSignUpKeyByDevice},
		call:    adaRevokes,
		then:    []step{adaListsTheRevocation, signUpKeySignsNothing, deviceStillSigns},
	},
	{
		name:    "a revoked key logs in to nothing",
		promise: "Authenticate logs it in to nothing",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDevice},
		call:    adaRevokes,
		then:    []step{deviceLogsInToNothing, adaLogsIn},
	},
	{
		name:    "a revoked key vouches for no key",
		promise: "EnrollKey as voucher (Unauthenticated)",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDevice},
		call:    adaRevokes,
		then:    []step{deviceVouchesForNoKey},
	},
	{
		name:    "a revoked key is never enrolled again",
		promise: "EnrollKey and CreateAccount refuse it as the key enrolled (AlreadyExists), since it stays bound",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDevice},
		call:    adaRevokes,
		then:    []step{deviceIsNeverEnrolledAgain},
	},
	{
		name:    "what a revoked key signed still reads whole",
		promise: "A read still resolves it, so what it signed verifies.",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceSignedATopic, revocationOfDevice},
		call:    adaRevokes,
		then:    []step{storedTopicUnchanged, adaListsTheTwoDeviceKeys},
	},

	{
		name:    "a named key already revoked",
		promise: "or if a named key is already revoked",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked, revocationOfDevice},
		call:    adaRevokes,
		want:    store.AlreadyExists,
		then:    []step{adaListsOnlyTheStoredRevocation, secondDeviceStillSigns},
	},
	{
		name:    "a live key beside one already revoked",
		promise: "or if a named key is already revoked",
		given:   []step{adaEnrolled, adaHoldsThreeDevices, deviceRevoked, revocationOfSecondDeviceAndDevice},
		call:    adaRevokes,
		want:    store.AlreadyExists,
		then:    []step{adaListsOnlyTheStoredRevocation, secondDeviceStillSigns},
	},
	{
		name:    "id collides",
		promise: "AlreadyExists on id collision",
		given:   []step{adaEnrolled, adaHoldsThreeDevices, deviceRevoked, revocationOfSecondDevice, revocationTakesStoredID},
		call:    adaRevokes,
		want:    store.AlreadyExists,
		then:    []step{adaListsOnlyTheStoredRevocation, secondDeviceStillSigns},
	},
}

var listKeyRevocationsCases = []storeCase{
	{
		name:    "lists the revocation",
		promise: "ListKeyRevocations returns userID's revocations",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked},
		call:    listAdasRevocations,
		then:    []step{listsTheStoredRevocationOnly},
	},
	{
		name:    "oldest first",
		promise: "ListKeyRevocations returns userID's revocations, oldest first",
		given:   []step{adaEnrolled, adaHoldsThreeDevices, deviceRevoked, secondDeviceRevoked},
		call:    listAdasRevocations,
		then:    []step{listsBothRevocationsOldestFirst},
	},
	{
		name:    "none for a user with none",
		promise: "none for a user with none.",
		given:   []step{adaEnrolled, deviceKeyEnrolled},
		call:    listAdasRevocations,
		then:    []step{listsNoRevocations},
	},
	{
		name:    "not another account's revocations",
		promise: "ListKeyRevocations returns userID's revocations",
		given:   []step{adaEnrolled, bobEnrolled, adaHoldsTwoDevices, deviceRevoked},
		call:    listBobsRevocations,
		then:    []step{listsNoRevocations},
	},
}

// adaHoldsTwoDevices enrols two device keys on Ada's account: dev's, then
// dev2's.
func adaHoldsTwoDevices(sc *scene) {
	deviceKeyEnrolled(sc)
	first := sc.dev
	secondDeviceKeyEnrolled(sc)
	sc.dev, sc.dev2 = first, sc.dev
}

// adaHoldsThreeDevices enrols a third device key, dev3's, beside
// adaHoldsTwoDevices'.
func adaHoldsThreeDevices(sc *scene) {
	adaHoldsTwoDevices(sc)
	sc.dev3 = sc.newParticipant("Ada's third device")
	sc.keyBy(sc.ada, sc.dev3, sc.ada.user.GetId(), recordedAt.Add(2*time.Second))
	sc.must(sc.s.EnrollKey(sc.ctx, sc.ada.user.GetId(), sc.key, sc.possession), "enrol Ada's third device key")
	sc.dev3.account = sc.ada.user.GetId()
}

func adaListsTheTwoDeviceKeys(sc *scene) {
	sc.t.Helper()
	sc.must(listAdasKeys(sc), "list Ada's keys")
	assertInOrder(sc, sc.gotList, sc.storedKey, sc.secondKey)
}

// revocationBy drafts the revocation of keyIDs on Ada's account, signed by
// signer.
func (sc *scene) revocationBy(signer *participant, keyIDs ...string) {
	sc.revocationFor(signer, sc.ada.user.GetId(), keyIDs...)
}

func (sc *scene) revocationFor(signer *participant, userID string, keyIDs ...string) {
	sc.t.Helper()
	content := &v1.KeyRevocation{KeyIds: keyIDs, UserId: userID}
	interp, sig := sc.sign(signer.key, signer.keyID, content)
	sc.revocation = &v1.KeyRevocationSigned{Id: store.NewID(store.KeyRevocationID), Recorded: timestamppb.New(recordedAt), Content: content, Interpretation: interp, UserSignature: sig}
}

func revocationOfDevice(sc *scene)         { sc.revocationBy(sc.ada, sc.dev.keyID) }
func revocationOfDeviceByDevice(sc *scene) { sc.revocationBy(sc.dev, sc.dev.keyID) }
func revocationOfDeviceByBob(sc *scene)    { sc.revocationBy(sc.bob, sc.dev.keyID) }
func revocationOfDeviceTwice(sc *scene)    { sc.revocationBy(sc.ada, sc.dev.keyID, sc.dev.keyID) }
func revocationOfNoKey(sc *scene)          { sc.revocationBy(sc.ada) }
func revocationOfBobsKey(sc *scene)        { sc.revocationBy(sc.ada, sc.bob.keyID) }
func revocationOfSignUpKey(sc *scene)      { sc.revocationBy(sc.ada, sc.ada.keyID) }
func revocationOfBothKeys(sc *scene)       { sc.revocationBy(sc.ada, sc.ada.keyID, sc.dev.keyID) }
func revocationOfSecondDevice(sc *scene)   { sc.revocationBy(sc.ada, sc.dev2.keyID) }

func revocationOfSignUpKeyByDevice(sc *scene) { sc.revocationBy(sc.dev, sc.ada.keyID) }

func revocationOfSecondDeviceByDevice(sc *scene) { sc.revocationBy(sc.dev, sc.dev2.keyID) }

func revocationOfDeviceAndBobsKey(sc *scene) { sc.revocationBy(sc.ada, sc.dev.keyID, sc.bob.keyID) }

func revocationOfSecondDeviceAndDevice(sc *scene) {
	sc.revocationBy(sc.ada, sc.dev2.keyID, sc.dev.keyID)
}

func revocationOfSignUpKeyAndSecondDevice(sc *scene) {
	sc.revocationBy(sc.ada, sc.ada.keyID, sc.dev2.keyID)
}

func revocationOfAnUnboundKey(sc *scene) {
	sc.revocationBy(sc.ada, sc.newParticipant("Nobody").keyID)
}

func revocationOfDeviceForBob(sc *scene) {
	sc.revocationFor(sc.ada, sc.bob.user.GetId(), sc.dev.keyID)
}

func revocationOfDeviceForNobody(sc *scene) { sc.revocationFor(sc.ada, "", sc.dev.keyID) }

func revocationUnsigned(sc *scene) { sc.revocation.UserSignature = nil }

// revocationAltered names the sign-up key in place of the device's, under a
// signature over the device's: the content still holds, the signature no
// longer stands.
func revocationAltered(sc *scene) { sc.revocation.Content.KeyIds = []string{sc.ada.keyID} }

func revocationIDIsAKeyID(sc *scene) { sc.revocation.Id = store.NewID(store.KeyID) }

// revocationRecordedAtTheZeroTime records the revocation at the zero time,
// signed then, so its signature stands and is timely.
func revocationRecordedAtTheZeroTime(sc *scene) {
	sc.revocation.Interpretation, sc.revocation.UserSignature = sc.signAt(sc.ada.key, sc.ada.keyID, sc.revocation.GetContent(), time.Time{})
	sc.revocation.Recorded = timestamppb.New(time.Time{})
}

func revocationTakesStoredID(sc *scene) { sc.revocation.Id = sc.storedRevocation.GetId() }

func adaRevokes(sc *scene) error {
	return sc.s.CreateKeyRevocation(sc.ctx, sc.ada.user.GetId(), sc.revocation)
}

func bobRevokes(sc *scene) error {
	return sc.s.CreateKeyRevocation(sc.ctx, sc.bob.user.GetId(), sc.revocation)
}

func deviceRevoked(sc *scene) {
	revocationOfDevice(sc)
	sc.must(adaRevokes(sc), "revoke Ada's device key")
	sc.storedRevocation = sc.revocation
}

// secondDeviceRevoked revokes dev2's key a second after the stored
// revocation, leaving it in sc.revocation.
func secondDeviceRevoked(sc *scene) {
	revocationOfSecondDevice(sc)
	sc.revocation.Recorded = timestamppb.New(recordedAt.Add(time.Second))
	sc.must(adaRevokes(sc), "revoke Ada's second device key")
}

func deviceSignedATopic(sc *scene) {
	sc.storedTopic = sc.topicBy(sc.dev, aTopic())
	sc.must(sc.s.CreateTopic(sc.ctx, sc.ada.user.GetId(), sc.storedTopic), "create a topic with the device key")
}

func listAdasRevocations(sc *scene) error {
	list, err := sc.s.ListKeyRevocations(sc.ctx, sc.ada.user.GetId())
	sc.gotList = messages(list)
	return err
}

func listBobsRevocations(sc *scene) error {
	list, err := sc.s.ListKeyRevocations(sc.ctx, sc.bob.user.GetId())
	sc.gotList = messages(list)
	return err
}

func listsTheStoredRevocationOnly(sc *scene) { assertInOrder(sc, sc.gotList, sc.storedRevocation) }

func listsBothRevocationsOldestFirst(sc *scene) {
	assertInOrder(sc, sc.gotList, sc.storedRevocation, sc.revocation)
}

func listsNoRevocations(sc *scene) { assertInOrder(sc, sc.gotList) }

func adaListsTheRevocation(sc *scene) {
	sc.t.Helper()
	sc.must(listAdasRevocations(sc), "list Ada's revocations")
	assertInOrder(sc, sc.gotList, sc.revocation)
}

func adaListsOnlyTheStoredRevocation(sc *scene) {
	sc.t.Helper()
	sc.must(listAdasRevocations(sc), "list Ada's revocations")
	assertInOrder(sc, sc.gotList, sc.storedRevocation)
}

func adaHasNoRevocations(sc *scene) {
	sc.t.Helper()
	sc.must(listAdasRevocations(sc), "list Ada's revocations")
	assertInOrder(sc, sc.gotList)
}

func deviceStillSigns(sc *scene)       { sc.stillSigns(sc.dev) }
func secondDeviceStillSigns(sc *scene) { sc.stillSigns(sc.dev2) }

// stillSigns: every write p's key signs for Ada's account is taken.
func (sc *scene) stillSigns(p *participant) {
	sc.t.Helper()
	for _, w := range sc.writesBy(p, p) {
		if w.err != nil {
			sc.t.Fatalf("%s signed by a live key of Ada's: %v\n  promise: %s", w.what, w.err, sc.c.promise)
		}
	}
}

func deviceSignsNothing(sc *scene)    { sc.signsNothing(sc.dev, sc.ada) }
func signUpKeySignsNothing(sc *scene) { sc.signsNothing(sc.ada, sc.dev) }

// signsNothing: every write p's revoked key signs for Ada's account is
// refused, beside a topic and prop live, a live key, holds.
func (sc *scene) signsNothing(p, live *participant) {
	sc.t.Helper()
	for _, w := range sc.writesBy(p, live) {
		if k := store.KindOf(w.err); k != store.Unauthenticated {
			sc.t.Fatalf("%s signed by a revoked key: got %v (Kind %q), want Unauthenticated\n  promise: %s", w.what, w.err, k, sc.c.promise)
		}
	}
}

type write struct {
	what string
	err  error
}

// writesBy makes, with p's key for Ada's account, each signed write the
// fixtures draft: a topic, and a prop, a vote and a protocol registration in a
// topic and prop live's key stores first, and the enrolment of a new key p
// vouches for.
func (sc *scene) writesBy(p, live *participant) []write {
	sc.t.Helper()
	ada := sc.ada.user.GetId()
	topic := sc.topicBy(live, aTopic())
	sc.must(sc.s.CreateTopic(sc.ctx, ada, topic), "create a topic with a live key of Ada's")
	prop := sc.propBy(live, aPropIn(topic))
	sc.must(sc.s.CreateProp(sc.ctx, ada, prop), "create a prop with a live key of Ada's")

	next := sc.newParticipant("Ada's next device")
	content := &v1.Key{PublicKey: next.publicKey, CredentialId: "credential-of-" + next.keyID, UserId: ada}
	interp, sig := sc.sign(p.key, p.keyID, content)
	_, possession := sc.sign(next.key, next.keyID, content)
	key := &v1.KeySigned{Id: store.NewID(store.KeyID), Recorded: timestamppb.New(recordedAt), Content: content, Interpretation: interp, UserSignature: sig}

	vote := &v1.Vote{TopicId: topic.GetId(), PropId: prop.GetId(), UserId: ada, Position: v1.Vote_For}
	return []write{
		{"a topic", sc.s.CreateTopic(sc.ctx, ada, sc.topicBy(p, aTopic()))},
		{"a prop", sc.s.CreateProp(sc.ctx, ada, sc.propBy(p, aPropIn(topic)))},
		{"a vote", sc.s.SetVote(sc.ctx, ada, sc.voteBy(p, vote))},
		{"a protocol registration", sc.s.CreateProtocolRegistration(sc.ctx, ada, sc.registrationBy(p, aRegistrationIn(topic)))},
		{"an enrolment it vouches for", sc.s.EnrollKey(sc.ctx, ada, key, possession)},
	}
}

// deviceLogsInToNothing: a login the revoked device key asserts is refused as
// Unauthenticated, never UnknownKey.
func deviceLogsInToNothing(sc *scene) {
	sc.t.Helper()
	challenge := []byte(rand.Text())
	_, err := sc.s.Authenticate(sc.ctx, []string{sc.dev.keyID}, challenge, sc.login(sc.dev, challenge, Origin, signing.FlagUP|signing.FlagUV))
	if k := store.KindOf(err); k != store.Unauthenticated {
		sc.t.Fatalf("a login by a revoked key: got %v (Kind %q), want Unauthenticated\n  promise: %s", err, k, sc.c.promise)
	}
}

// deviceVouchesForNoKey: an enrolment the revoked device key vouches for is
// refused.
func deviceVouchesForNoKey(sc *scene) {
	sc.t.Helper()
	sc.keyBy(sc.dev, sc.newParticipant("Ada's next device"), sc.ada.user.GetId(), recordedAt)
	err := sc.s.EnrollKey(sc.ctx, sc.ada.user.GetId(), sc.key, sc.possession)
	if k := store.KindOf(err); k != store.Unauthenticated {
		sc.t.Fatalf("an enrolment vouched for by a revoked key: got %v (Kind %q), want Unauthenticated\n  promise: %s", err, k, sc.c.promise)
	}
}

// deviceIsNeverEnrolledAgain: the revoked device key is enrolled neither on
// its own account again nor as a new user's sign-up key.
func deviceIsNeverEnrolledAgain(sc *scene) {
	sc.t.Helper()
	sc.keyBy(sc.ada, sc.dev, sc.ada.user.GetId(), recordedAt)
	if err := sc.s.EnrollKey(sc.ctx, sc.ada.user.GetId(), sc.key, sc.possession); store.KindOf(err) != store.AlreadyExists {
		sc.t.Fatalf("the revoked key enrolled again: got %v, want AlreadyExists\n  promise: %s", err, sc.c.promise)
	}
	carol := sc.offersTheDeviceKey("Carol")
	if err := sc.s.CreateAccount(sc.ctx, carol.user, carol.publicKey, carol.credentialID, carol.userHandle); store.KindOf(err) != store.AlreadyExists {
		sc.t.Fatalf("a user signed up with the revoked key: got %v, want AlreadyExists\n  promise: %s", err, sc.c.promise)
	}
}

// offersTheDeviceKey drafts a new user signing up with dev's key.
func (sc *scene) offersTheDeviceKey(name string) *participant {
	sc.t.Helper()
	p := sc.newParticipant(name)
	p.key, p.keyID, p.publicKey = sc.dev.key, sc.dev.keyID, sc.dev.publicKey
	p.user.Interpretation, p.user.UserSignature = sc.sign(p.key, p.keyID, p.user.GetContent())
	return p
}

func deviceAssertsLogin(sc *scene) { sc.assertLogin(sc.dev, Origin, signing.FlagUP|signing.FlagUV) }

func bobOffersTheRevokedDeviceKey(sc *scene) { sc.bob = sc.offersTheDeviceKey("Bob") }

func enrolBob(sc *scene) error {
	return sc.s.CreateAccount(sc.ctx, sc.bob.user, sc.bob.publicKey, sc.bob.credentialID, sc.bob.userHandle)
}

func bobIDUnknown(sc *scene) {
	sc.t.Helper()
	if _, err := sc.s.GetUser(sc.ctx, sc.bob.user.GetId()); store.KindOf(err) != store.NotFound {
		sc.t.Fatalf("the refused user is readable by id: got %v\n  promise: %s", err, atomicity)
	}
}

// readStoredRevocation reads back Ada's one revocation, whose content a
// removal has cleared.
func readStoredRevocation(sc *scene) (proto.Message, error) {
	list, err := sc.s.ListKeyRevocations(sc.ctx, sc.ada.user.GetId())
	if err != nil || len(list) != 1 {
		return nil, err
	}
	return list[0], nil
}
