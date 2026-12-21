package storetest

import (
	"crypto/rand"
	"math/big"
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var createPublicationCases = []storeCase{
	{
		name:    "persists the publication",
		promise: "CreatePublication persists a new publication; the record is fully minted",
		given:   []step{publicationDrafted},
		call:    submitPublication,
		then:    []step{publicationReadsBack},
	},
	{
		name:    "persists a publication with a single identifier",
		promise: "CreatePublication persists a new publication; the record is fully minted",
		given:   []step{publicationDrafted, publicationKeepsOnlyItsPMID},
		call:    submitPublication,
		then:    []step{publicationReadsBack},
	},
	{
		name:    "id is not a publication id",
		promise: "InvalidContent if the id is not a publication id",
		given:   []step{publicationDrafted, publicationIDIsATopicID},
		call:    submitPublication,
		want:    store.InvalidContent,
		then:    []step{publicationUnknown},
	},
	{
		name:    "no identifier",
		promise: "or if the record has no identifier",
		given:   []step{publicationDrafted, publicationLosesItsIdentifiers},
		call:    submitPublication,
		want:    store.InvalidContent,
		then:    []step{publicationUnknown},
	},
	{
		name:    "an identifier's scheme Unspecified",
		promise: "or if an identifier has an Unspecified scheme or an empty value",
		given:   []step{publicationDrafted, publicationIdentifierLosesScheme},
		call:    submitPublication,
		want:    store.InvalidContent,
		then:    []step{publicationUnknown},
	},
	{
		name:    "an identifier's value empty",
		promise: "or if an identifier has an Unspecified scheme or an empty value",
		given:   []step{publicationDrafted, publicationIdentifierLosesValue},
		call:    submitPublication,
		want:    store.InvalidContent,
		then:    []step{publicationUnknown},
	},
	{
		name:    "id collides",
		promise: "AlreadyExists on id collision",
		given:   []step{publicationExists, publicationRedraftedUnderSameID},
		call:    submitPublication,
		want:    store.AlreadyExists,
		then:    []step{storedPublicationUnchanged},
	},
	{
		name:    "another publication holds its DOI",
		promise: "or if any publication or version already holds one of its identifiers",
		given:   []step{publicationExists, publicationRedraftedWithSameDOI},
		call:    submitPublication,
		want:    store.AlreadyExists,
		then:    []step{publicationUnknown, storedPublicationUnchanged},
	},
	{
		name:    "another publication holds its PMID",
		promise: "or if any publication or version already holds one of its identifiers",
		given:   []step{publicationExists, publicationRedraftedWithSamePMID},
		call:    submitPublication,
		want:    store.AlreadyExists,
		then:    []step{publicationUnknown, storedPublicationUnchanged},
	},
	{
		name:    "another publication holds its PMCID",
		promise: "or if any publication or version already holds one of its identifiers",
		given:   []step{publicationExists, publicationRedraftedWithSamePMCID},
		call:    submitPublication,
		want:    store.AlreadyExists,
		then:    []step{publicationUnknown, storedPublicationUnchanged},
	},
	{
		name:    "a version holds its DOI",
		promise: "or if any publication or version already holds one of its identifiers",
		given:   []step{publicationExists, versionExists, publicationRedraftedWithVersionsDOI},
		call:    submitPublication,
		want:    store.AlreadyExists,
		then:    []step{publicationUnknown, storedVersionUnchanged},
	},
	{
		name:    "a DOI held in other case is another DOI",
		promise: "identifiers are compared byte-exact, by scheme and value",
		given:   []step{publicationExists, publicationRedraftedWithUppercasedDOI},
		call:    submitPublication,
		then:    []step{publicationReadsBack, storedPublicationUnchanged},
	},
}

var getPublicationCases = []storeCase{
	{
		name:    "returns the publication as written",
		promise: readsAsWritten,
		given:   []step{publicationExists},
		call:    getPublication,
		then:    []step{gotPublication},
	},
	{
		name:    "no such id",
		promise: "GetPublication returns one publication by id. NotFound if absent.",
		given:   []step{publicationDrafted},
		call:    getPublication,
		want:    store.NotFound,
	},
}

var findPublicationCases = []storeCase{
	{
		name:    "by its DOI",
		promise: "FindPublicationByIdentifiers returns the publication holding any of ids",
		given:   []step{publicationExists},
		call:    findPublicationByDOI,
		then:    []step{foundStoredPublication},
	},
	{
		name:    "by its PMID",
		promise: "FindPublicationByIdentifiers returns the publication holding any of ids",
		given:   []step{publicationExists},
		call:    findPublicationByPMID,
		then:    []step{foundStoredPublication},
	},
	{
		name:    "by one of several identifiers",
		promise: "FindPublicationByIdentifiers returns the publication holding any of ids",
		given:   []step{publicationExists, publicationDrafted},
		call:    findPublicationByDraftsDOIAndStoredPMCID,
		then:    []step{foundStoredPublication},
	},
	{
		name:    "the first identifier's holder when each is held by another publication",
		promise: "the holder of the first of ids that any publication holds",
		given:   []step{publicationExists, otherPublicationExists},
		call:    findPublicationByStoredDOIThenOthersPMID,
		then:    []step{foundStoredPublication},
	},
	{
		name:    "none held",
		promise: "NotFound if none is held.",
		given:   []step{publicationExists, publicationDrafted},
		call:    findPublicationByDraftsIdentifiers,
		want:    store.NotFound,
	},
	{
		name:    "an identifier with no value",
		promise: "identifier with no scheme or no value matches nothing",
		given:   []step{publicationExists},
		call:    findPublicationByValuelessIdentifier,
		want:    store.NotFound,
	},
	{
		name:    "an identifier with no scheme",
		promise: "identifier with no scheme or no value matches nothing",
		given:   []step{publicationExists},
		call:    findPublicationBySchemelessIdentifier,
		want:    store.NotFound,
	},
	{
		name:    "no identifiers",
		promise: "identifier with no scheme or no value matches nothing",
		given:   []step{publicationExists},
		call:    findPublicationByNothing,
		want:    store.NotFound,
	},
}

// external ids unique to this process, so cases never collide in a shared
// store.
func newDOI() string { return "10.5555/conformance-" + strings.ToLower(rand.Text()) }

func newPMID() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1e15))
	if err != nil {
		panic(err)
	}
	return "9" + n.String()
}

func aPublication() *v1.Publication {
	doi, pmid := newDOI(), newPMID()
	return &v1.Publication{
		Id:       store.NewID(store.PublicationID),
		Recorded: timestamppb.New(recordedAt),
		Identifiers: []*v1.Identifier{
			{Scheme: v1.Identifier_Doi, Value: doi},
			{Scheme: v1.Identifier_Pmid, Value: pmid},
			{Scheme: v1.Identifier_Pmcid, Value: "PMC" + newPMID()},
		},
		Title:     "A publication the conformance suite drafted",
		Authors:   []*v1.Author{{Family: "Lovelace", Given: "Ada"}, {Literal: "Analytical Society"}},
		Journal:   "Conformance",
		Published: &v1.PublicationDate{Year: "2023", Month: "Nov", Day: "14"},
		Abstract:  "Nothing at all.",
	}
}

func publicationDrafted(sc *scene) { sc.publication = aPublication() }

func publicationSubmitted(sc *scene) {
	sc.must(submitPublication(sc), "create the publication")
	sc.storedPublication = sc.publication
}

func publicationExists(sc *scene) {
	publicationDrafted(sc)
	publicationSubmitted(sc)
}

func otherPublicationExists(sc *scene) {
	sc.otherPublication = aPublication()
	sc.must(sc.unsigned().CreatePublication(sc.ctx, sc.otherPublication), "create the other publication")
}

func publicationKeepsOnlyItsPMID(sc *scene) {
	sc.publication.Identifiers = sc.publication.Identifiers[1:2]
}
func publicationIdentifierLosesScheme(sc *scene) {
	sc.publication.Identifiers[0].Scheme = v1.Identifier_Unspecified
}

func publicationIdentifierLosesValue(sc *scene) { sc.publication.Identifiers[0].Value = "" }

func publicationLosesItsIdentifiers(sc *scene) { sc.publication.Identifiers = nil }
func publicationIDIsATopicID(sc *scene)        { sc.publication.Id = store.NewID(store.TopicID) }

func publicationRedraftedUnderSameID(sc *scene) {
	sc.publication = aPublication()
	sc.publication.Id = sc.storedPublication.GetId()
}

// publicationRedraftedHolding holds the stored publication's identifier at
// index i, the others its own: 0 is a DOI, 1 a PMID, 2 a PMCID.
func publicationRedraftedHolding(i int) step {
	return func(sc *scene) {
		sc.publication = aPublication()
		sc.publication.Identifiers[i] = proto.Clone(sc.storedPublication.GetIdentifiers()[i]).(*v1.Identifier)
	}
}

var (
	publicationRedraftedWithSameDOI   = publicationRedraftedHolding(0)
	publicationRedraftedWithSamePMID  = publicationRedraftedHolding(1)
	publicationRedraftedWithSamePMCID = publicationRedraftedHolding(2)
)

func publicationRedraftedWithVersionsDOI(sc *scene) {
	sc.publication = aPublication()
	sc.publication.Identifiers[0] = proto.Clone(sc.storedVersion.GetIdentifiers()[0]).(*v1.Identifier)
}

func publicationRedraftedWithUppercasedDOI(sc *scene) {
	sc.publication = aPublication()
	sc.publication.Identifiers[0].Value = strings.ToUpper(sc.storedPublication.GetIdentifiers()[0].GetValue())
}

func submitPublication(sc *scene) error {
	return sc.unsigned().CreatePublication(sc.ctx, sc.publication)
}

func getPublication(sc *scene) (err error) {
	sc.got, err = sc.unsigned().GetPublication(sc.ctx, sc.publication.GetId())
	return err
}

func findPublication(sc *scene, ids ...*v1.Identifier) (err error) {
	sc.got, err = sc.unsigned().FindPublicationByIdentifiers(sc.ctx, ids)
	return err
}

func findPublicationByDOI(sc *scene) error {
	return findPublication(sc, sc.storedPublication.GetIdentifiers()[0])
}

func findPublicationByPMID(sc *scene) error {
	return findPublication(sc, sc.storedPublication.GetIdentifiers()[1])
}

func findPublicationByDraftsDOIAndStoredPMCID(sc *scene) error {
	return findPublication(sc, sc.publication.GetIdentifiers()[0], sc.storedPublication.GetIdentifiers()[2])
}

func findPublicationByStoredDOIThenOthersPMID(sc *scene) error {
	return findPublication(sc, sc.storedPublication.GetIdentifiers()[0], sc.otherPublication.GetIdentifiers()[1])
}

func findPublicationByDraftsIdentifiers(sc *scene) error {
	return findPublication(sc, sc.publication.GetIdentifiers()...)
}

func findPublicationByValuelessIdentifier(sc *scene) error {
	return findPublication(sc, &v1.Identifier{Scheme: v1.Identifier_Doi})
}

func findPublicationBySchemelessIdentifier(sc *scene) error {
	return findPublication(sc, &v1.Identifier{Value: sc.storedPublication.GetIdentifiers()[0].GetValue()})
}

func findPublicationByNothing(sc *scene) error { return findPublication(sc) }

func gotPublication(sc *scene)         { assertRecord(sc, sc.got, sc.publication) }
func foundStoredPublication(sc *scene) { assertRecord(sc, sc.got, sc.storedPublication) }

func publicationReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getPublication(sc), "read the publication back")
	gotPublication(sc)
}

func publicationUnknown(sc *scene) {
	sc.t.Helper()
	_, err := sc.unsigned().GetPublication(sc.ctx, sc.publication.GetId())
	if store.KindOf(err) != store.NotFound {
		sc.t.Fatalf("the refused publication is readable: got %v\n  promise: %s", err, atomicity)
	}
}

func storedPublicationUnchanged(sc *scene) {
	sc.t.Helper()
	got, err := sc.unsigned().GetPublication(sc.ctx, sc.storedPublication.GetId())
	sc.must(err, "read the stored publication back")
	if !proto.Equal(got, sc.storedPublication) {
		sc.t.Fatalf("a refused publication overwrote the stored one\n  got:  %v\n  want: %v\n  promise: %s", got, sc.storedPublication, atomicity)
	}
}
