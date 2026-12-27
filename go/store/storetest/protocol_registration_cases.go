package storetest

import (
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const persistsRegistration = "CreateProtocolRegistration persists a member's registration of a protocol's draft under its content's (topic_id, protocol_id); the record is fully minted."

var createProtocolRegistrationCases = []storeCase{
	{
		name:    "persists the registration under its protocol",
		promise: persistsRegistration,
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsRegistration},
		call:    adaSubmitsRegistration,
		then:    []step{registrationsAreTheDraftOnly},
	},
	{
		name:    "the same draft registered again",
		promise: persistsRegistration,
		given:   []step{adaEnrolled, adasTopicExists, adasRegistrationExists, adaRegistersTheSameDraft},
		call:    adaSubmitsRegistration,
		then:    []step{registrationsAreTheStoredThenTheDraft},
	},
	{
		name:    "caller is not the author",
		promise: "Unauthenticated if callerID is not the author.",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, adaDraftsRegistration},
		call:    bobSubmitsRegistration,
		want:    store.Unauthenticated,
		then:    []step{noRegistrations},
	},
	{
		name:    "content altered after signing",
		promise: "SignatureInvalid if the signature does not stand.",
		hard:    true,
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsRegistration, registrationAltered},
		call:    adaSubmitsRegistration,
		want:    store.SignatureInvalid,
		then:    []step{noRegistrations},
	},
	{
		name:    "topic does not exist",
		promise: "InvalidContent if topic_id names a topic that does not exist",
		given:   []step{adaEnrolled, adaDraftsTopic, adaDraftsRegistrationWith(func(sc *scene) *v1.ProtocolRegistration { return aRegistrationIn(sc.topic) })},
		call:    adaSubmitsRegistration,
		want:    store.InvalidContent,
		then:    []step{noRegistrationsInUnstoredTopic},
	},
	{
		name:    "protocol_id is not a protocol id",
		promise: "if protocol_id is not a protocol id",
		given: []step{adaEnrolled, adasTopicExists, adaDraftsRegistrationWith(func(sc *scene) *v1.ProtocolRegistration {
			c := aRegistrationIn(sc.storedTopic)
			c.ProtocolId = store.NewID(store.PropID)
			return c
		})},
		call: adaSubmitsRegistration,
		want: store.InvalidContent,
		then: []step{noRegistrations},
	},
	registrationWithDigest("a digest without its prefix", strings.Repeat("c", 64)),
	registrationWithDigest("a digest in uppercase hex", "sha256:"+strings.Repeat("C", 64)),
	registrationWithDigest("a digest one character short", "sha256:"+strings.Repeat("c", 63)),
	{
		name:    "author_id is not the caller",
		promise: "if author_id is not callerID",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, adaDraftsRegistration, registrationAuthoredByBob},
		call:    adaSubmitsRegistration,
		want:    store.InvalidContent,
		then:    []step{noRegistrations},
	},
	{
		name:    "id is not a protocol registration id",
		promise: "or if the id is not a protocol registration id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsRegistration, registrationIDIsAProtocolID},
		call:    adaSubmitsRegistration,
		want:    store.InvalidContent,
		then:    []step{noRegistrations},
	},
	{
		name:    "id collides",
		promise: "AlreadyExists on id collision",
		given:   []step{adaEnrolled, adasTopicExists, adasRegistrationExists, adaRegistersTheSameDraft, registrationIDIsTheStoredOnes},
		call:    adaSubmitsRegistration,
		want:    store.AlreadyExists,
		then:    []step{registrationsAreTheStoredOnly},
	},
	{
		name:    "a signed registration replayed under a fresh id",
		promise: "or if the topic holds a registration whose user signature has the same challenge",
		given:   []step{adaEnrolled, adasTopicExists, adasRegistrationExists, adaReplaysTheStoredRegistration},
		call:    adaSubmitsRegistration,
		want:    store.AlreadyExists,
		then:    []step{registrationsAreTheStoredOnly},
	},
}

var listProtocolRegistrationsCases = []storeCase{
	{
		name:    "lists the protocol's registrations oldest first",
		promise: "ListProtocolRegistrations returns one protocol's registrations oldest first",
		given:   []step{adaEnrolled, adasTopicExists, adasRegistrationExists, adaRegistersTheSameDraft, adaSubmitsRegistrationStep, adasRegistrationElsewhereExists},
		call:    listRegistrations,
		then:    []step{listsTheStoredThenTheDraft},
	},
	{
		name:    "a protocol with none",
		promise: "none for a protocol with none.",
		given:   []step{adaEnrolled, adasTopicExists, adasRegistrationElsewhereExists, adaDraftsRegistration},
		call:    listRegistrations,
		then:    []step{listsNone},
	},
}

// aRegistrationIn is a registration of a protocol of topic, its digest well
// formed.
func aRegistrationIn(topic *v1.TopicSigned) *v1.ProtocolRegistration {
	return &v1.ProtocolRegistration{TopicId: topic.GetId(), ProtocolId: store.NewID(store.ProtocolID), ProtocolSha256: "sha256:" + strings.Repeat("a", 64)}
}

func (sc *scene) registrationBy(p *participant, content *v1.ProtocolRegistration) *v1.ProtocolRegistrationSigned {
	sc.t.Helper()
	interp, sig := sc.sign(p.key, p.keyID, content)
	return &v1.ProtocolRegistrationSigned{Id: store.NewID(store.ProtocolRegistrationID), Recorded: timestamppb.New(recordedAt), AuthorId: p.account, Content: content, Interpretation: interp, UserSignature: sig}
}

// registrationWithDigest is the case of Ada's registration whose digest is
// digest, which is not of the form a digest takes.
func registrationWithDigest(name, digest string) storeCase {
	return storeCase{
		name:    name,
		promise: `if protocol_sha256 is not "sha256:" and 64 lowercase hex characters`,
		given: []step{adaEnrolled, adasTopicExists, adaDraftsRegistrationWith(func(sc *scene) *v1.ProtocolRegistration {
			c := aRegistrationIn(sc.storedTopic)
			c.ProtocolSha256 = digest
			return c
		})},
		call: adaSubmitsRegistration,
		want: store.InvalidContent,
		then: []step{noRegistrations},
	}
}

func adaDraftsRegistrationWith(content func(*scene) *v1.ProtocolRegistration) step {
	return func(sc *scene) { sc.registration = sc.registrationBy(sc.ada, content(sc)) }
}

func adaDraftsRegistration(sc *scene) {
	sc.registration = sc.registrationBy(sc.ada, aRegistrationIn(sc.storedTopic))
}

func adasRegistrationExists(sc *scene) {
	adaDraftsRegistration(sc)
	adaSubmitsRegistrationStep(sc)
	sc.storedRegistration = sc.registration
}

// adaRegistersTheSameDraft signs the stored registration's content anew.
func adaRegistersTheSameDraft(sc *scene) {
	sc.registration = sc.registrationBy(sc.ada, proto.Clone(sc.storedRegistration.GetContent()).(*v1.ProtocolRegistration))
}

func adasRegistrationElsewhereExists(sc *scene) {
	elsewhere := sc.registrationBy(sc.ada, aRegistrationIn(sc.storedTopic))
	sc.must(sc.s.CreateProtocolRegistration(sc.ctx, sc.ada.user.GetId(), elsewhere), "register another protocol of Ada's topic")
}

func adaReplaysTheStoredRegistration(sc *scene) {
	sc.registration = proto.Clone(sc.storedRegistration).(*v1.ProtocolRegistrationSigned)
	sc.registration.Id = store.NewID(store.ProtocolRegistrationID)
}

func registrationAltered(sc *scene) {
	sc.registration.Content.ProtocolSha256 = "sha256:" + strings.Repeat("b", 64)
}

func registrationAuthoredByBob(sc *scene) { sc.registration.AuthorId = sc.bob.user.GetId() }

func registrationIDIsAProtocolID(sc *scene) { sc.registration.Id = store.NewID(store.ProtocolID) }

func registrationIDIsTheStoredOnes(sc *scene) { sc.registration.Id = sc.storedRegistration.GetId() }

func adaSubmitsRegistration(sc *scene) error {
	return sc.s.CreateProtocolRegistration(sc.ctx, sc.ada.user.GetId(), sc.registration)
}

func adaSubmitsRegistrationStep(sc *scene) {
	sc.must(adaSubmitsRegistration(sc), "create Ada's registration")
}

func bobSubmitsRegistration(sc *scene) error {
	return sc.s.CreateProtocolRegistration(sc.ctx, sc.bob.user.GetId(), sc.registration)
}

// listRegistrations lists the registrations of the drafted registration's
// protocol.
func listRegistrations(sc *scene) error {
	c := sc.registration.GetContent()
	list, err := sc.s.ListProtocolRegistrations(sc.ctx, c.GetTopicId(), c.GetProtocolId())
	sc.gotList = messages(list)
	return err
}

func listsTheStoredThenTheDraft(sc *scene) {
	assertInOrder(sc, sc.gotList, sc.storedRegistration, sc.registration)
}

func listsNone(sc *scene) {
	sc.t.Helper()
	if sc.gotList == nil {
		sc.t.Fatalf("listed nil, want an empty list\n  promise: %s", sc.c.promise)
	}
	assertInOrder(sc, sc.gotList)
}

// registrationsAre observes the drafted registration's protocol through
// ListProtocolRegistrations.
func registrationsAre(want func(*scene) []proto.Message) step {
	return func(sc *scene) {
		sc.t.Helper()
		sc.must(listRegistrations(sc), "list the protocol's registrations")
		assertInOrder(sc, sc.gotList, want(sc)...)
	}
}

var (
	registrationsAreTheDraftOnly  = registrationsAre(func(sc *scene) []proto.Message { return []proto.Message{sc.registration} })
	registrationsAreTheStoredOnly = registrationsAre(func(sc *scene) []proto.Message {
		return []proto.Message{sc.storedRegistration}
	})
	registrationsAreTheStoredThenTheDraft = registrationsAre(func(sc *scene) []proto.Message {
		return []proto.Message{sc.storedRegistration, sc.registration}
	})
	noRegistrations = registrationsAre(func(*scene) []proto.Message { return nil })
)

// noRegistrationsInUnstoredTopic observes the refused registration's protocol
// in a topic no store holds: an empty list, or NotFound for the topic, as
// ListProtocolRegistrations leaves an unknown topic unstated.
func noRegistrationsInUnstoredTopic(sc *scene) {
	sc.t.Helper()
	err := listRegistrations(sc)
	if store.KindOf(err) == store.NotFound {
		return
	}
	sc.must(err, "list the protocol's registrations")
	assertInOrder(sc, sc.gotList)
}
