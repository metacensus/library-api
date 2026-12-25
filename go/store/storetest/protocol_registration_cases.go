package storetest

import (
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var createProtocolRegistrationCases = []storeCase{
	{
		name:    "topic does not exist",
		promise: "InvalidContent if topic_id names a topic that does not exist",
		given:   []step{adaEnrolled, adaDraftsTopic, adaDraftsRegistrationInUnstoredTopic},
		call:    adaSubmitsRegistration,
		want:    store.InvalidContent,
	},
	{
		name:    "author_id is someone else",
		promise: "Checked after it, InvalidContent also if author_id is not callerID",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, adaDraftsRegistration, registrationNamesBobAuthor},
		call:    adaSubmitsRegistration,
		want:    store.InvalidContent,
		then:    []step{noRegistrations},
	},
	{
		name:    "caller is not the author",
		promise: "Unauthenticated if callerID is not the author",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, adaDraftsRegistration},
		call:    bobSubmitsRegistration,
		want:    store.Unauthenticated,
		then:    []step{noRegistrations},
	},
	{
		name:    "id collision",
		promise: "AlreadyExists on id collision.",
		given:   []step{adaEnrolled, adasTopicExists, adaRegistered, adaDraftsRegistrationUnderStandingID},
		call:    adaSubmitsRegistration,
		want:    store.AlreadyExists,
		then:    []step{registrationsAreTheStandingOnly},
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
		name:    "records a member's registration",
		promise: "CreateProtocolRegistration records a member's signed registration of a protocol's draft",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsRegistration},
		call:    adaSubmitsRegistration,
		then:    []step{registrationsAreTheDraftOnly},
	},
}

var listProtocolRegistrationsCases = []storeCase{
	{
		name:    "lists the protocol's registrations oldest first",
		promise: "ListProtocolRegistrations returns every registration of one protocol, oldest first.",
		given:   []step{adaEnrolled, adasTopicExists, adaRegistered, adaRegisteredAgain, adaRegisteredAnotherProtocol},
		call:    listRegistrations,
		then:    []step{listsTheProtocolsRegistrationsInOrder},
	},
}

func aRegistration(sc *scene, digit string) *v1.ProtocolRegistration {
	if sc.protocolID == "" {
		sc.protocolID = store.NewID(store.ProtocolID)
	}
	return &v1.ProtocolRegistration{
		TopicId: sc.storedTopic.GetId(), ProtocolId: sc.protocolID,
		ProtocolSha256: "sha256:" + strings.Repeat(digit, 64),
	}
}

func (sc *scene) registrationBy(p *participant, content *v1.ProtocolRegistration) *v1.ProtocolRegistrationSigned {
	sc.t.Helper()
	interp, sig := sc.sign(p.key, p.keyID, content)
	return &v1.ProtocolRegistrationSigned{
		Id: store.NewID(store.ProtocolRegistrationID), Recorded: timestamppb.New(recordedAt), AuthorId: p.account,
		Content: content, Interpretation: interp, UserSignature: sig,
	}
}

func adaDraftsRegistration(sc *scene) {
	sc.registration = sc.registrationBy(sc.ada, aRegistration(sc, "a"))
}

func adaDraftsRegistrationInUnstoredTopic(sc *scene) {
	content := aRegistration(&scene{storedTopic: sc.topic}, "a")
	sc.registration = sc.registrationBy(sc.ada, content)
}

func registrationNamesBobAuthor(sc *scene) { sc.registration.AuthorId = sc.bob.account }

func adaDraftsRegistrationUnderStandingID(sc *scene) {
	sc.registration = sc.registrationBy(sc.ada, aRegistration(sc, "b"))
	sc.registration.Id = sc.standingRegistration.GetId()
}

func registrationAltered(sc *scene) {
	sc.registration.Content.ProtocolSha256 = "sha256:" + strings.Repeat("f", 64)
}

func adaSubmitsRegistration(sc *scene) error {
	return sc.s.CreateProtocolRegistration(sc.ctx, sc.ada.user.GetId(), sc.registration)
}

func bobSubmitsRegistration(sc *scene) error {
	return sc.s.CreateProtocolRegistration(sc.ctx, sc.bob.user.GetId(), sc.registration)
}

func adaRegistered(sc *scene) {
	adaDraftsRegistration(sc)
	sc.must(adaSubmitsRegistration(sc), "record Ada's registration")
	sc.standingRegistration = sc.registration
}

func adaRegisteredAgain(sc *scene) {
	sc.registration = sc.registrationBy(sc.ada, aRegistration(sc, "b"))
	sc.must(adaSubmitsRegistration(sc), "record Ada's second registration")
}

func adaRegisteredAnotherProtocol(sc *scene) {
	content := aRegistration(sc, "c")
	content.ProtocolId = store.NewID(store.ProtocolID)
	sc.otherRegistration = sc.registrationBy(sc.ada, content)
	sc.must(sc.s.CreateProtocolRegistration(sc.ctx, sc.ada.user.GetId(), sc.otherRegistration), "record a registration of another protocol")
}

func listRegistrations(sc *scene) error {
	list, err := sc.s.ListProtocolRegistrations(sc.ctx, sc.storedTopic.GetId(), sc.protocolID)
	sc.gotList = messages(list)
	return err
}

func listsTheProtocolsRegistrationsInOrder(sc *scene) {
	assertInOrder(sc, sc.gotList, sc.standingRegistration, sc.registration)
}

func registrationsAreTheDraftOnly(sc *scene)    { sc.registrationsAre(sc.registration) }
func registrationsAreTheStandingOnly(sc *scene) { sc.registrationsAre(sc.standingRegistration) }
func noRegistrations(sc *scene)                 { sc.registrationsAre() }

func (sc *scene) registrationsAre(want ...*v1.ProtocolRegistrationSigned) {
	sc.t.Helper()
	sc.must(listRegistrations(sc), "list the protocol's registrations")
	assertExactly(sc, sc.gotList, messages(want)...)
}
