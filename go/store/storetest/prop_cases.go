package storetest

import (
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

var createPropCases = []storeCase{
	{
		name:    "topic_id absent",
		promise: "InvalidContent if topic_id is absent",
		given:   []step{adaEnrolled, adaDraftsPropWithoutTopic},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "caller is not the author",
		promise: "Unauthenticated if callerID is not the author",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, adaDraftsProp},
		call:    bobSubmitsProp,
		want:    store.Unauthenticated,
		then:    []step{propUnknown},
	},
	{
		name:    "content altered after signing",
		promise: "SignatureInvalid if the signature does not stand",
		hard:    true,
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsProp, propAltered},
		call:    adaSubmitsProp,
		want:    store.SignatureInvalid,
		then:    []step{propUnknown},
	},

	{
		name:    "persists the prop under its topic",
		promise: "CreateProp persists a new prop under its content.topic_id; the record is fully minted.",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsProp},
		call:    adaSubmitsProp,
		then:    []step{propReadsBack},
	},

	{
		name:    "author_id is not the caller",
		promise: "an author_id that is not callerID",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, adaDraftsProp, propAuthoredByBob},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a UserAdmit with no target",
		promise: "a UserAdmit whose target is unset or has an empty user_id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsAdmitWithoutTarget},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a UserAdmit with an empty user_id",
		promise: "a UserAdmit whose target is unset or has an empty user_id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsAdmitOfNobody},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a UserAdmit naming no enrolled user",
		promise: "names no enrolled user",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsAdmitOfStranger},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a UserAdmit naming a member",
		promise: "names a current member of content.topic_id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsAdmitOfAda},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a UserAdmit naming an enrolled non-member",
		promise: "CreateProp persists a new prop under its content.topic_id",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, adaDraftsAdmitOfBob},
		call:    adaSubmitsProp,
		then:    []step{propReadsBack},
	},
	{
		name:    "a UserExpulse with no target",
		promise: "a UserExpulse whose target is unset or has an empty user_id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsExpulseWithoutTarget},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a UserExpulse with an empty user_id",
		promise: "a UserExpulse whose target is unset or has an empty user_id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsExpulseOfNobody},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a UserExpulse naming a non-member",
		promise: "names no current member of the topic",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, adaDraftsExpulseOfBob},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a UserExpulse naming a member",
		promise: "CreateProp persists a new prop under its content.topic_id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsExpulseOfAda},
		call:    adaSubmitsProp,
		then:    []step{propReadsBack},
	},
	{
		name:    "a Statement with a target",
		promise: "any other type with target set",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, adaDraftsStatementWithTarget},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},

	{
		name:    "a PaperScreen with no subject",
		promise: "a PaperScreen, PaperEligible, PaperExtractionComplete or PaperIncludeMetaAnalysis whose subject is unset or has an empty paper_id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsScreenWithoutSubject},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a PaperEligible with an empty paper_id",
		promise: "a PaperScreen, PaperEligible, PaperExtractionComplete or PaperIncludeMetaAnalysis whose subject is unset or has an empty paper_id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsEligibleOfNoPaper},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a PaperExtractionComplete naming no paper",
		promise: "or names no paper of content.topic_id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsExtractionOfAStranger},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a PaperIncludeMetaAnalysis naming another topic's paper",
		promise: "or names no paper of content.topic_id",
		given:   []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperElsewhereExists, adaDraftsIncludeOfThePaperElsewhere},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "a PaperScreen naming a paper of its topic",
		promise: "CreateProp persists a new prop under its content.topic_id",
		given:   []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists, adaDraftsPropAbout(v1.Prop_PaperScreen, herPaper)},
		call:    adaSubmitsProp,
		then:    []step{propReadsBack},
	},
	{
		name:    "a PaperEligible naming a paper of its topic",
		promise: "CreateProp persists a new prop under its content.topic_id",
		given:   []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists, adaDraftsPropAbout(v1.Prop_PaperEligible, herPaper)},
		call:    adaSubmitsProp,
		then:    []step{propReadsBack},
	},
	{
		name:    "a PaperExtractionComplete naming a paper of its topic",
		promise: "CreateProp persists a new prop under its content.topic_id",
		given:   []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists, adaDraftsPropAbout(v1.Prop_PaperExtractionComplete, herPaper)},
		call:    adaSubmitsProp,
		then:    []step{propReadsBack},
	},
	{
		name:    "a PaperIncludeMetaAnalysis naming a paper of its topic",
		promise: "CreateProp persists a new prop under its content.topic_id",
		given:   []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists, adaDraftsPropAbout(v1.Prop_PaperIncludeMetaAnalysis, herPaper)},
		call:    adaSubmitsProp,
		then:    []step{propReadsBack},
	},
	{
		name:    "a PaperScreen naming a removed paper of its topic",
		promise: "a paper whose content is removed is still one",
		remover: true,
		given:   []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists, adasPaperRemoved, adaDraftsPropAbout(v1.Prop_PaperScreen, herPaper)},
		call:    adaSubmitsProp,
		then:    []step{propReadsBack},
	},
	{
		name:    "a Statement with a subject",
		promise: "any other type with subject set",
		given:   []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists, adaDraftsStatementOfHerPaper},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},

	{
		name:    "topic does not exist",
		promise: "InvalidContent if topic_id is absent or names a topic that does not exist",
		given:   []step{adaEnrolled, adaDraftsTopic, adaDraftsPropInUnstoredTopic},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "id is not a prop id",
		promise: "or if the id is not a prop id",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsProp, propIDIsATopicID},
		call:    adaSubmitsProp,
		want:    store.InvalidContent,
		then:    []step{propUnknown},
	},
	{
		name:    "id collides within its topic",
		promise: "AlreadyExists on id collision",
		given:   []step{adaEnrolled, adasTopicExists, adasPropExists, adaRedraftsPropUnderSameID},
		call:    adaSubmitsProp,
		want:    store.AlreadyExists,
		then:    []step{storedPropUnchanged},
	},
	// Omitted: whether one prop id under two topics collides — how the two ids
	// compose into a stored key is each backend's business.
}

var getPropCases = []storeCase{
	{
		name:    "returns the prop as written",
		promise: readsAsWritten,
		given:   []step{adaEnrolled, adasTopicExists, adasPropExists},
		call:    getProp,
		then:    []step{gotProp},
	},
	{
		name:    "no such prop",
		promise: "NotFound if absent",
		given:   []step{adaEnrolled, adasTopicExists, adaDraftsProp},
		call:    getProp,
		want:    store.NotFound,
	},
	{
		name:    "the prop's id under another topic",
		promise: "GetProp returns one prop, addressed by the (topic, prop) tuple",
		given:   []step{adaEnrolled, adasTopicExists, adasPropExists, adasOtherTopicExists},
		call:    getPropUnderOtherTopic,
		want:    store.NotFound,
	},
}

var listPropsCases = []storeCase{
	{
		name:    "lists exactly the props in the topic",
		promise: "ListProps returns every prop in one topic.",
		given:   []step{adaEnrolled, adasTopicExists, adasPropExists, adasSecondPropExists, adasPropElsewhereExists},
		call:    listProps,
		then:    []step{listsBothPropsOnly},
	},
	// Omitted: a topic that does not exist — an empty list or NotFound is
	// unstated.
}

func adaDraftsProp(sc *scene) { sc.prop = sc.propBy(sc.ada, aPropIn(sc.storedTopic)) }

func adaDraftsPropWithoutTopic(sc *scene) {
	content := aPropIn(nil)
	content.TopicId = ""
	sc.prop = sc.propBy(sc.ada, content)
}

func adaDraftsPropInUnstoredTopic(sc *scene) { sc.prop = sc.propBy(sc.ada, aPropIn(sc.topic)) }

func adasPropExists(sc *scene) {
	adaDraftsProp(sc)
	sc.must(adaSubmitsProp(sc), "create Ada's prop")
	sc.storedProp = sc.prop
}

func adasSecondPropExists(sc *scene) {
	sc.secondProp = sc.propBy(sc.ada, aPropIn(sc.storedTopic))
	sc.must(sc.s.CreateProp(sc.ctx, sc.ada.user.GetId(), sc.secondProp), "create Ada's second prop")
}

func adasPropElsewhereExists(sc *scene) {
	adasOtherTopicExists(sc)
	elsewhere := sc.propBy(sc.ada, aPropIn(sc.otherTopic))
	sc.must(sc.s.CreateProp(sc.ctx, sc.ada.user.GetId(), elsewhere), "create a prop in Ada's other topic")
}

// adaDraftsPropOf drafts Ada's prop of the type in the stored topic, its
// target the user, or unset where user is nil.
func adaDraftsPropOf(typ v1.Prop_Type, user func(*scene) *v1.PropTarget) step {
	return func(sc *scene) {
		content := aPropIn(sc.storedTopic)
		content.Type = typ
		content.Target = user(sc)
		sc.prop = sc.propBy(sc.ada, content)
	}
}

func nobody(*scene) *v1.PropTarget { return nil }

func theUser(id func(*scene) string) func(*scene) *v1.PropTarget {
	return func(sc *scene) *v1.PropTarget { return &v1.PropTarget{UserId: id(sc)} }
}

var (
	noUserID  = theUser(func(*scene) string { return "" })
	aStranger = theUser(func(*scene) string { return store.NewID(store.UserID) })
	ada       = theUser(func(sc *scene) string { return sc.ada.user.GetId() })
	bob       = theUser(func(sc *scene) string { return sc.bob.user.GetId() })

	adaDraftsAdmitWithoutTarget   = adaDraftsPropOf(v1.Prop_UserAdmit, nobody)
	adaDraftsAdmitOfNobody        = adaDraftsPropOf(v1.Prop_UserAdmit, noUserID)
	adaDraftsAdmitOfStranger      = adaDraftsPropOf(v1.Prop_UserAdmit, aStranger)
	adaDraftsAdmitOfAda           = adaDraftsPropOf(v1.Prop_UserAdmit, ada)
	adaDraftsAdmitOfBob           = adaDraftsPropOf(v1.Prop_UserAdmit, bob)
	adaDraftsExpulseWithoutTarget = adaDraftsPropOf(v1.Prop_UserExpulse, nobody)
	adaDraftsExpulseOfNobody      = adaDraftsPropOf(v1.Prop_UserExpulse, noUserID)
	adaDraftsExpulseOfBob         = adaDraftsPropOf(v1.Prop_UserExpulse, bob)
	adaDraftsExpulseOfAda         = adaDraftsPropOf(v1.Prop_UserExpulse, ada)
	adaDraftsStatementWithTarget  = adaDraftsPropOf(v1.Prop_Statement, bob)
)

func propAuthoredByBob(sc *scene) { sc.prop.AuthorId = sc.bob.user.GetId() }

func propIDIsATopicID(sc *scene) { sc.prop.Id = store.NewID(store.TopicID) }

func adaRedraftsPropUnderSameID(sc *scene) {
	content := aPropIn(sc.storedTopic)
	content.Description = "Another prop, same id"
	sc.prop = sc.propBy(sc.ada, content)
	sc.prop.Id = sc.storedProp.GetId()
}

func propAltered(sc *scene) { sc.prop.Content.Description += " (altered)" }

func adaSubmitsProp(sc *scene) error {
	return sc.s.CreateProp(sc.ctx, sc.ada.user.GetId(), sc.prop)
}

func bobSubmitsProp(sc *scene) error {
	return sc.s.CreateProp(sc.ctx, sc.bob.user.GetId(), sc.prop)
}

func getProp(sc *scene) (err error) {
	sc.got, err = sc.s.GetProp(sc.ctx, sc.prop.GetContent().GetTopicId(), sc.prop.GetId())
	return err
}

func getPropUnderOtherTopic(sc *scene) (err error) {
	sc.got, err = sc.s.GetProp(sc.ctx, sc.otherTopic.GetId(), sc.storedProp.GetId())
	return err
}

func listProps(sc *scene) error {
	list, err := sc.s.ListProps(sc.ctx, sc.storedTopic.GetId())
	sc.gotList = messages(list)
	return err
}

func gotProp(sc *scene)            { assertRecord(sc, sc.got, sc.prop) }
func listsBothPropsOnly(sc *scene) { assertExactly(sc, sc.gotList, sc.storedProp, sc.secondProp) }

func propReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getProp(sc), "read the prop back")
	gotProp(sc)
}

func propUnknown(sc *scene) {
	sc.t.Helper()
	_, err := sc.s.GetProp(sc.ctx, sc.prop.GetContent().GetTopicId(), sc.prop.GetId())
	if store.KindOf(err) != store.NotFound {
		sc.t.Fatalf("the refused prop is readable: got %v\n  promise: %s", err, atomicity)
	}
}

func storedPropUnchanged(sc *scene) {
	sc.t.Helper()
	got, err := sc.s.GetProp(sc.ctx, sc.storedTopic.GetId(), sc.storedProp.GetId())
	sc.must(err, "read the stored prop back")
	if !proto.Equal(got, sc.storedProp) {
		sc.t.Fatalf("a refused prop overwrote the stored one\n  got:  %v\n  want: %v\n  promise: %s", got, sc.storedProp, atomicity)
	}
}

// adaDraftsPropAbout drafts Ada's prop of the type in the stored topic, its
// subject the paper, or unset where paper is nil.
func adaDraftsPropAbout(typ v1.Prop_Type, paper func(*scene) *v1.PropSubject) step {
	return func(sc *scene) {
		content := aPropIn(sc.storedTopic)
		content.Type = typ
		content.Subject = paper(sc)
		sc.prop = sc.propBy(sc.ada, content)
	}
}

func thePaper(id func(*scene) string) func(*scene) *v1.PropSubject {
	return func(sc *scene) *v1.PropSubject { return &v1.PropSubject{PaperId: id(sc)} }
}

var (
	noPaper           = func(*scene) *v1.PropSubject { return nil }
	noPaperID         = thePaper(func(*scene) string { return "" })
	aStrangePaper     = thePaper(func(*scene) string { return store.NewID(store.PaperID) })
	herPaper          = thePaper(func(sc *scene) string { return sc.storedPaper.GetId() })
	thePaperElsewhere = thePaper(func(sc *scene) string { return sc.paper.GetId() })

	adaDraftsScreenWithoutSubject       = adaDraftsPropAbout(v1.Prop_PaperScreen, noPaper)
	adaDraftsEligibleOfNoPaper          = adaDraftsPropAbout(v1.Prop_PaperEligible, noPaperID)
	adaDraftsExtractionOfAStranger      = adaDraftsPropAbout(v1.Prop_PaperExtractionComplete, aStrangePaper)
	adaDraftsIncludeOfThePaperElsewhere = adaDraftsPropAbout(v1.Prop_PaperIncludeMetaAnalysis, thePaperElsewhere)
	adaDraftsScreenOfHerPaper           = adaDraftsPropAbout(v1.Prop_PaperScreen, herPaper)
	adaDraftsStatementOfHerPaper        = adaDraftsPropAbout(v1.Prop_Statement, herPaper)
)
