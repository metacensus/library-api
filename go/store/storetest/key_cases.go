package storetest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var enrollKeyCases = []storeCase{
	{
		name:    "user_signature absent",
		promise: "Unauthenticated if callerID is not the author.",
		given:   []step{adaEnrolled, deviceDrafted, keyVouchedByNobody},
		call:    adaEnrolsDevice,
		want:    store.Unauthenticated,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "owner's content removed",
		promise: "A key whose owner's content a Remover removed matches no callerID",
		remover: true,
		given:   []step{adaEnrolled, deviceDrafted, keyDrafted, targets(func(sc *scene) proto.Message { return sc.ada.user }), removeFirst},
		call:    adaEnrolsDevice,
		want:    store.Unauthenticated,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "user_signature by a key of another account",
		promise: "Unauthenticated if callerID is not the author.",
		given:   []step{adaEnrolled, bobEnrolled, deviceDrafted, keyVouchedByBob},
		call:    adaEnrolsDevice,
		want:    store.Unauthenticated,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "caller is not the voucher's owner",
		promise: "Unauthenticated if callerID is not the author.",
		given:   []step{adaEnrolled, bobEnrolled, deviceDrafted, keyDrafted},
		call:    bobEnrolsDevice,
		want:    store.Unauthenticated,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "user_signature by a revoked key",
		promise: "or if the vouching key is revoked",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked, keyVouchedByDevice},
		call:    adaEnrolsDevice,
		want:    store.Unauthenticated,
		then:    []step{deviceKeyUnbound, adaListsTheTwoDeviceKeys},
	},
	{
		name:    "user_signature does not stand",
		promise: "SignatureInvalid if either signature does not stand.",
		hard:    true,
		given:   []step{adaEnrolled, deviceDrafted, keyDrafted, keyAltered},
		call:    adaEnrolsDevice,
		want:    store.SignatureInvalid,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "possession does not verify against public_key",
		promise: "SignatureInvalid if either signature does not stand.",
		hard:    true,
		given:   []step{adaEnrolled, deviceDrafted, keyDrafted, possessionByAnotherKey},
		call:    adaEnrolsDevice,
		want:    store.SignatureInvalid,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		// A nil possession carries an empty key_id, which thumbprints nothing;
		// the handler refuses it first, as 400.
		name:    "possession absent",
		promise: "if possession.key_id does not thumbprint it",
		given:   []step{adaEnrolled, deviceDrafted, keyDrafted, possessionAbsent},
		call:    adaEnrolsDevice,
		want:    store.InvalidContent,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "possession.key_id does not thumbprint public_key",
		promise: "if possession.key_id does not thumbprint it",
		given:   []step{adaEnrolled, bobDrafted, deviceDrafted, keyDrafted, possessionNamesBobsKey},
		call:    adaEnrolsDevice,
		want:    store.InvalidContent,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "possession signed over another account",
		promise: "SignatureInvalid if either signature does not stand.",
		given:   []step{adaEnrolled, bobEnrolled, deviceDrafted, keyDrafted, possessionOverBobsAccount},
		call:    adaEnrolsDevice,
		want:    store.SignatureInvalid,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "public_key absent",
		promise: "InvalidContent if public_key is absent",
		given:   []step{adaEnrolled, deviceDrafted, keyDraftedWithoutPublicKey},
		call:    adaEnrolsDevice,
		want:    store.InvalidContent,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "user_id is another account",
		promise: "if content.user_id is not callerID",
		given:   []step{adaEnrolled, bobEnrolled, deviceDrafted, keyDraftedForBob},
		call:    adaEnrolsDevice,
		want:    store.InvalidContent,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "user_id absent",
		promise: "if content.user_id is not callerID",
		given:   []step{adaEnrolled, deviceDrafted, keyDraftedForNobody},
		call:    adaEnrolsDevice,
		want:    store.InvalidContent,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "id is not a key id",
		promise: "or if the id is not a key id.",
		given:   []step{adaEnrolled, deviceDrafted, keyDrafted, keyIDIsATopicID},
		call:    adaEnrolsDevice,
		want:    store.InvalidContent,
		then:    []step{deviceKeyUnbound, adaHasNoKeys},
	},
	{
		name:    "key already bound to another account",
		promise: "or if the key is already bound to any account.",
		given:   []step{adaEnrolled, bobEnrolled, bobIsTheDevice, keyDrafted},
		call:    adaEnrolsDevice,
		want:    store.AlreadyExists,
		then:    []step{bobKeyBound, adaHasNoKeys},
	},
	{
		name:    "key already bound to the same account",
		promise: "or if the key is already bound to any account.",
		given:   []step{adaEnrolled, deviceKeyEnrolled, deviceDraftedAgain},
		call:    adaEnrolsDevice,
		want:    store.AlreadyExists,
		then:    []step{adaHasOnlyTheDeviceKey},
	},
	{
		name:    "the sign-up key is already bound",
		promise: "or if the key is already bound to any account.",
		given:   []step{adaEnrolled, adaIsTheDevice, keyDrafted},
		call:    adaEnrolsDevice,
		want:    store.AlreadyExists,
		then:    []step{adaKeyBound, adaHasNoKeys},
	},
	{
		name:    "key enrolled on one account offered to another",
		promise: "or if the key is already bound to any account.",
		given:   []step{adaEnrolled, bobEnrolled, deviceKeyEnrolled, deviceDraftedForBob},
		call:    bobEnrolsDevice,
		want:    store.AlreadyExists,
		then:    []step{adaHasOnlyTheDeviceKey, bobHasNoKeys},
	},
	{
		name:    "key revoked",
		promise: "A revoked key is still bound.",
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked, deviceDraftedAgain},
		call:    adaEnrolsDevice,
		want:    store.AlreadyExists,
		then:    []step{adaListsTheTwoDeviceKeys},
	},
	{
		name:    "id collides",
		promise: "AlreadyExists on id collision",
		given:   []step{adaEnrolled, deviceKeyEnrolled, secondDeviceDrafted, keyTakesStoredID},
		call:    adaEnrolsDevice,
		want:    store.AlreadyExists,
		then:    []step{adaHasOnlyTheDeviceKey, deviceKeyUnbound},
	},

	{
		name:    "binds the key to the account",
		promise: "Once bound, the key resolves to callerID on every later write and login.",
		given:   []step{adaEnrolled, deviceDrafted, keyDrafted},
		call:    adaEnrolsDevice,
		then:    []step{deviceKeyBound, adaKeyBound, adaListsTheDeviceKey, deviceLogsInAsAda},
	},
	{
		name:    "the new key vouches for a further key",
		promise: "user_signature is by a key callerID already holds",
		given:   []step{adaEnrolled, deviceKeyEnrolled, keyVouchedByDevice},
		call:    adaEnrolsDevice,
		then:    []step{adaListsBothKeys},
	},
}

var listKeysCases = []storeCase{
	{
		name:    "lists the enrolled key",
		promise: "ListKeys returns the keys userID enrolled through EnrollKey, oldest first.",
		given:   []step{adaEnrolled, deviceKeyEnrolled},
		call:    listAdasKeys,
		then:    []step{listsTheDeviceKeyOnly},
	},
	{
		name:    "oldest first",
		promise: "oldest first.",
		given:   []step{adaEnrolled, deviceKeyEnrolled, secondDeviceKeyEnrolled},
		call:    listAdasKeys,
		then:    []step{listsBothKeysOldestFirst},
	},
	{
		name:    "not the sign-up key",
		promise: "The sign-up key is not among them.",
		given:   []step{adaEnrolled},
		call:    listAdasKeys,
		then:    []step{listsNoKeys},
	},
	{
		name:    "not another account's keys",
		promise: "ListKeys returns the keys userID enrolled through EnrollKey",
		given:   []step{adaEnrolled, bobEnrolled, deviceKeyEnrolled},
		call:    listBobsKeys,
		then:    []step{listsNoKeys},
	},
}

// deviceDrafted is a further key Ada's account is about to enrol.
func deviceDrafted(sc *scene) { sc.dev = sc.newParticipant("Ada's device") }

func deviceDraftedAgain(sc *scene) { sc.keyBy(sc.ada, sc.dev, sc.ada.user.GetId(), recordedAt) }

func secondDeviceDrafted(sc *scene) {
	sc.storedKey = sc.key
	sc.dev = sc.newParticipant("Ada's second device")
	sc.keyBy(sc.ada, sc.dev, sc.ada.user.GetId(), recordedAt.Add(time.Second))
}

// keyDrafted drafts the enrolment of sc.dev, vouched for by Ada's sign-up key.
func keyDrafted(sc *scene) { sc.keyBy(sc.ada, sc.dev, sc.ada.user.GetId(), recordedAt) }

// keyBy drafts the enrolment of device onto the account userID, vouched for by
// voucher and proved by device; both sign the same content.
func (sc *scene) keyBy(voucher, device *participant, userID string, recorded time.Time) {
	sc.t.Helper()
	content := &v1.Key{PublicKey: device.publicKey, CredentialId: "credential-of-" + device.keyID, UserId: userID}
	interp, sig := sc.sign(voucher.key, voucher.keyID, content)
	_, possession := sc.sign(device.key, device.keyID, content)
	sc.key = &v1.KeySigned{Id: store.NewID(store.KeyID), Recorded: timestamppb.New(recorded), Content: content, Interpretation: interp, UserSignature: sig}
	sc.possession = possession
}

func (sc *scene) redraft(content *v1.Key) {
	sc.t.Helper()
	sc.key.Content = content
	sc.key.Interpretation, sc.key.UserSignature = sc.sign(sc.ada.key, sc.ada.keyID, content)
	_, sc.possession = sc.sign(sc.dev.key, sc.dev.keyID, content)
}

func keyVouchedByNobody(sc *scene) {
	keyDrafted(sc)
	sc.key.UserSignature = nil
}

func keyVouchedByBob(sc *scene) { sc.keyBy(sc.bob, sc.dev, sc.ada.user.GetId(), recordedAt) }

func keyVouchedByDevice(sc *scene) {
	// sc.storedKey's device holds a key now; the next one is vouched for by it.
	first := sc.dev
	sc.dev = sc.newParticipant("Ada's second device")
	sc.keyBy(first, sc.dev, sc.ada.user.GetId(), recordedAt.Add(time.Second))
}

func possessionOverBobsAccount(sc *scene) {
	content := proto.Clone(sc.key.GetContent()).(*v1.Key)
	content.UserId = sc.bob.user.GetId()
	_, sc.possession = sc.sign(sc.dev.key, sc.dev.keyID, content)
}

func deviceDraftedForBob(sc *scene) { sc.keyBy(sc.bob, sc.dev, sc.bob.user.GetId(), recordedAt) }

func keyAltered(sc *scene) {
	keyDrafted(sc)
	sc.key.Content.CredentialId += " (altered)"
	_, sc.possession = sc.sign(sc.dev.key, sc.dev.keyID, sc.key.GetContent())
}

func possessionByAnotherKey(sc *scene) {
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sc.must(err, "generate a key")
	_, sc.possession = sc.sign(other, sc.dev.keyID, sc.key.GetContent())
}

func possessionAbsent(sc *scene) { sc.possession = nil }

func possessionNamesBobsKey(sc *scene) {
	_, sc.possession = sc.sign(sc.bob.key, sc.bob.keyID, sc.key.GetContent())
}

func keyDraftedWithoutPublicKey(sc *scene) {
	keyDrafted(sc)
	sc.redraft(&v1.Key{CredentialId: "credential", UserId: sc.ada.user.GetId()})
}

func keyDraftedForBob(sc *scene) { sc.keyBy(sc.ada, sc.dev, sc.bob.user.GetId(), recordedAt) }

func keyDraftedForNobody(sc *scene) { sc.keyBy(sc.ada, sc.dev, "", recordedAt) }

func keyIDIsATopicID(sc *scene) { sc.key.Id = store.NewID(store.TopicID) }

func keyTakesStoredID(sc *scene) { sc.key.Id = sc.storedKey.GetId() }

// bobIsTheDevice offers Bob's sign-up key as the key to enrol.
func bobIsTheDevice(sc *scene) { sc.dev = sc.bob }

func adaIsTheDevice(sc *scene) { sc.dev = sc.ada }

func adaEnrolsDevice(sc *scene) error { return sc.enrol(sc.ada) }

func bobEnrolsDevice(sc *scene) error { return sc.enrol(sc.bob) }

// enrol enrols sc.key as caller. A device speaks for an account only once its
// enrolment succeeds.
func (sc *scene) enrol(caller *participant) error {
	err := sc.s.EnrollKey(sc.ctx, caller.user.GetId(), sc.key, sc.possession)
	if err == nil {
		sc.dev.account = sc.key.GetContent().GetUserId()
	}
	return err
}

func deviceKeyEnrolled(sc *scene) {
	deviceDrafted(sc)
	keyDrafted(sc)
	sc.must(adaEnrolsDevice(sc), "enrol Ada's device key")
	sc.storedKey = sc.key
}

func secondDeviceKeyEnrolled(sc *scene) {
	secondDeviceDrafted(sc)
	sc.must(adaEnrolsDevice(sc), "enrol Ada's second device key")
	sc.secondKey = sc.key
}

func listAdasKeys(sc *scene) error {
	list, err := sc.s.ListKeys(sc.ctx, sc.ada.user.GetId())
	sc.gotList = messages(list)
	return err
}

func listBobsKeys(sc *scene) error {
	list, err := sc.s.ListKeys(sc.ctx, sc.bob.user.GetId())
	sc.gotList = messages(list)
	return err
}

func listsTheDeviceKeyOnly(sc *scene) { assertInOrder(sc, sc.gotList, sc.storedKey) }

func listsBothKeysOldestFirst(sc *scene) {
	assertInOrder(sc, sc.gotList, sc.storedKey, sc.secondKey)
}

func listsNoKeys(sc *scene) { assertInOrder(sc, sc.gotList) }

func adaListsTheDeviceKey(sc *scene) {
	sc.t.Helper()
	sc.must(listAdasKeys(sc), "list Ada's keys")
	assertInOrder(sc, sc.gotList, sc.key)
}

func adaListsBothKeys(sc *scene) {
	sc.t.Helper()
	sc.must(listAdasKeys(sc), "list Ada's keys")
	assertInOrder(sc, sc.gotList, sc.storedKey, sc.key)
}

func adaHasNoKeys(sc *scene) {
	sc.t.Helper()
	sc.must(listAdasKeys(sc), "list Ada's keys")
	assertInOrder(sc, sc.gotList)
}

func bobHasNoKeys(sc *scene) {
	sc.t.Helper()
	sc.must(listBobsKeys(sc), "list Bob's keys")
	assertInOrder(sc, sc.gotList)
}

// deviceLogsInAsAda: a login asserted by the enrolled key authenticates Ada.
func deviceLogsInAsAda(sc *scene) {
	sc.t.Helper()
	sc.assertLogin(sc.dev, Origin, signing.FlagUP|signing.FlagUV)
	sc.must(authenticate(sc), "authenticate with the enrolled key")
	authenticatedAda(sc)
}

func adaHasOnlyTheDeviceKey(sc *scene) {
	sc.t.Helper()
	sc.must(listAdasKeys(sc), "list Ada's keys")
	assertInOrder(sc, sc.gotList, sc.storedKey)
}

// deviceKeyBound: a write signed by the enrolled key verifies and is Ada's.
func deviceKeyBound(sc *scene) {
	sc.t.Helper()
	sc.must(sc.s.CreateTopic(sc.ctx, sc.ada.user.GetId(), sc.topicBy(sc.dev, aTopic())), "create a topic with the enrolled key")
	sc.must(sc.s.CreateTopic(sc.ctx, sc.ada.user.GetId(), sc.topicBy(sc.ada, aTopic())), "create a topic with the sign-up key")
}

// deviceKeyUnbound: a refused enrolment bound no key; either disputed Kind is
// accepted (see createTopicCases).
func deviceKeyUnbound(sc *scene) {
	sc.t.Helper()
	err := sc.s.CreateTopic(sc.ctx, sc.ada.user.GetId(), sc.topicBy(sc.dev, aTopic()))
	if k := store.KindOf(err); k != store.Unauthenticated && k != store.SignatureInvalid {
		sc.t.Fatalf("a topic signed with the refused enrolment's key: got %v (Kind %q), want it refused\n  promise: %s", err, k, atomicity)
	}
}
