package storetest

import (
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var createPublicationVersionCases = []storeCase{
	{
		name:    "persists the version",
		promise: "CreatePublicationVersion persists a new version of a publication; the record is fully minted",
		given:   []step{publicationExists, versionDrafted},
		call:    submitVersion,
		then:    []step{versionReadsBack},
	},
	{
		name:    "persists a version with no identifiers",
		promise: "CreatePublicationVersion persists a new version of a publication; the record is fully minted",
		given:   []step{publicationExists, versionDrafted, versionLosesIdentifiers},
		call:    submitVersion,
		then:    []step{versionReadsBack},
	},
	{
		name:    "persists a second version at the same stage, dated otherwise",
		promise: "CreatePublicationVersion persists a new version of a publication; the record is fully minted",
		given:   []step{publicationExists, versionExists, versionRedraftedAtSameStage},
		call:    submitVersion,
		then:    []step{versionReadsBack, storedVersionUnchanged},
	},
	{
		name:    "id is not a version id",
		promise: "InvalidContent if the id is not a version id",
		given:   []step{publicationExists, versionDrafted, versionIDIsAPublicationID},
		call:    submitVersion,
		want:    store.InvalidContent,
		then:    []step{versionUnknown},
	},
	{
		name:    "publication_id names no publication",
		promise: "if publication_id names no publication",
		given:   []step{publicationDrafted, versionDrafted},
		call:    submitVersion,
		want:    store.InvalidContent,
		then:    []step{versionUnknown},
	},
	{
		name:    "stage Unspecified",
		promise: "if the stage is Unspecified",
		given:   []step{publicationExists, versionDrafted, versionLosesStage},
		call:    submitVersion,
		want:    store.InvalidContent,
		then:    []step{versionUnknown},
	},
	{
		name:    "an identifier's scheme Unspecified",
		promise: "or if an identifier has an Unspecified scheme or an empty value",
		given:   []step{publicationExists, versionDrafted, versionIdentifierLosesScheme},
		call:    submitVersion,
		want:    store.InvalidContent,
		then:    []step{versionUnknown},
	},
	{
		name:    "an identifier's value empty",
		promise: "or if an identifier has an Unspecified scheme or an empty value",
		given:   []step{publicationExists, versionDrafted, versionIdentifierLosesValue},
		call:    submitVersion,
		want:    store.InvalidContent,
		then:    []step{versionUnknown},
	},
	{
		name:    "id collides",
		promise: "AlreadyExists on id collision",
		given:   []step{publicationExists, versionExists, versionRedraftedUnderSameID},
		call:    submitVersion,
		want:    store.AlreadyExists,
		then:    []step{storedVersionUnchanged},
	},
	{
		name:    "another version has its stage and published",
		promise: "if another version of the publication has the same stage and published",
		given:   []step{publicationExists, versionExists, versionRedraftedWithSameStageAndDate},
		call:    submitVersion,
		want:    store.AlreadyExists,
		then:    []step{versionUnknown, storedVersionUnchanged},
	},
	{
		name:    "another publication holds one of its identifiers",
		promise: "or if any publication or version already holds one of its identifiers",
		given:   []step{publicationExists, otherPublicationExists, versionDrafted, versionHoldsOtherPublicationsDOI},
		call:    submitVersion,
		want:    store.AlreadyExists,
		then:    []step{versionUnknown},
	},
	{
		name:    "its own publication holds one of its identifiers",
		promise: "its own publication included",
		given:   []step{publicationExists, versionDrafted, versionHoldsItsPublicationsDOI},
		call:    submitVersion,
		want:    store.AlreadyExists,
		then:    []step{versionUnknown},
	},
	{
		name:    "another version holds one of its identifiers",
		promise: "or if any publication or version already holds one of its identifiers",
		given:   []step{publicationExists, versionExists, otherPublicationExists, versionRedraftedForOtherWithSameIdentifier},
		call:    submitVersion,
		want:    store.AlreadyExists,
		then:    []step{versionUnknown, storedVersionUnchanged},
	},
}

var getPublicationVersionCases = []storeCase{
	{
		name:    "returns the version as written",
		promise: readsAsWritten,
		given:   []step{publicationExists, versionExists},
		call:    getVersion,
		then:    []step{gotVersion},
	},
	{
		name:    "no such id",
		promise: "GetPublicationVersion returns one version by id. NotFound if absent.",
		given:   []step{publicationExists, versionDrafted},
		call:    getVersion,
		want:    store.NotFound,
	},
}

var listPublicationVersionsCases = []storeCase{
	{
		name:    "lists exactly the publication's versions",
		promise: "ListPublicationVersions returns every version of one publication.",
		given:   []step{publicationExists, versionExists, secondVersionExists, otherPublicationExists, otherPublicationsVersionExists},
		call:    listVersions,
		then:    []step{listsBothVersionsOnly},
	},
	{
		name:    "a publication with none",
		promise: "ListPublicationVersions returns every version of one publication.",
		given:   []step{publicationExists},
		call:    listVersions,
		then:    []step{listsNothing},
	},
	{
		name:    "an unknown publication",
		promise: "NotFound for an unknown publication.",
		given:   []step{publicationDrafted},
		call:    listVersions,
		want:    store.NotFound,
	},
}

func aVersionOf(publication *v1.Publication) *v1.PublicationVersion {
	return &v1.PublicationVersion{
		Id:            store.NewID(store.PublicationVersionID),
		Recorded:      timestamppb.New(recordedAt),
		PublicationId: publication.GetId(),
		Stage:         v1.PublicationVersion_AcceptedManuscript,
		Identifiers: []*v1.Identifier{
			{Scheme: v1.Identifier_Doi, Value: newDOI()},
			{Scheme: v1.Identifier_Pmcid, Value: "PMC" + newPMID()},
		},
		Published: "2023 Oct 2",
	}
}

func versionDrafted(sc *scene) { sc.version = aVersionOf(sc.publication) }

func versionExists(sc *scene) {
	versionDrafted(sc)
	sc.must(submitVersion(sc), "create the version")
	sc.storedVersion = sc.version
}

func secondVersionExists(sc *scene) {
	sc.secondVersion = aVersionOf(sc.storedPublication)
	sc.secondVersion.Stage = v1.PublicationVersion_VersionOfRecord
	sc.must(sc.unsigned().CreatePublicationVersion(sc.ctx, sc.secondVersion), "create the second version")
}

func otherPublicationsVersionExists(sc *scene) {
	sc.otherVersion = aVersionOf(sc.otherPublication)
	sc.must(sc.unsigned().CreatePublicationVersion(sc.ctx, sc.otherVersion), "create the other publication's version")
}

func versionLosesIdentifiers(sc *scene)   { sc.version.Identifiers = nil }
func versionLosesStage(sc *scene)         { sc.version.Stage = v1.PublicationVersion_Unspecified }
func versionIDIsAPublicationID(sc *scene) { sc.version.Id = store.NewID(store.PublicationID) }

func versionIdentifierLosesScheme(sc *scene) {
	sc.version.Identifiers[0].Scheme = v1.Identifier_Unspecified
}

func versionIdentifierLosesValue(sc *scene) { sc.version.Identifiers[0].Value = "" }

func versionRedraftedUnderSameID(sc *scene) {
	sc.version = aVersionOf(sc.storedPublication)
	sc.version.Stage = v1.PublicationVersion_Proof
	sc.version.Id = sc.storedVersion.GetId()
}

func versionRedraftedAtSameStage(sc *scene) {
	sc.version = aVersionOf(sc.storedPublication)
	sc.version.Published = "2024 Jan 8"
}

func versionRedraftedWithSameStageAndDate(sc *scene) {
	sc.version = aVersionOf(sc.storedPublication)
}

func versionHoldsOtherPublicationsDOI(sc *scene) {
	sc.version.Identifiers[0] = &v1.Identifier{Scheme: v1.Identifier_Doi, Value: sc.otherPublication.GetIdentifiers()[0].GetValue()}
}

func versionHoldsItsPublicationsDOI(sc *scene) {
	sc.version.Identifiers[0] = &v1.Identifier{Scheme: v1.Identifier_Doi, Value: sc.storedPublication.GetIdentifiers()[0].GetValue()}
}

func versionRedraftedForOtherWithSameIdentifier(sc *scene) {
	sc.version = aVersionOf(sc.otherPublication)
	sc.version.Identifiers[1] = proto.Clone(sc.storedVersion.GetIdentifiers()[1]).(*v1.Identifier)
}

func submitVersion(sc *scene) error {
	return sc.unsigned().CreatePublicationVersion(sc.ctx, sc.version)
}

func getVersion(sc *scene) (err error) {
	sc.got, err = sc.unsigned().GetPublicationVersion(sc.ctx, sc.version.GetId())
	return err
}

func listVersions(sc *scene) error {
	list, err := sc.unsigned().ListPublicationVersions(sc.ctx, sc.publication.GetId())
	sc.gotList = messages(list)
	return err
}

func gotVersion(sc *scene) { assertRecord(sc, sc.got, sc.version) }
func listsBothVersionsOnly(sc *scene) {
	assertExactly(sc, sc.gotList, sc.storedVersion, sc.secondVersion)
}
func listsNothing(sc *scene) { assertExactly(sc, sc.gotList) }

func versionReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getVersion(sc), "read the version back")
	gotVersion(sc)
}

func versionUnknown(sc *scene) {
	sc.t.Helper()
	_, err := sc.unsigned().GetPublicationVersion(sc.ctx, sc.version.GetId())
	if store.KindOf(err) != store.NotFound {
		sc.t.Fatalf("the refused version is readable: got %v\n  promise: %s", err, atomicity)
	}
}

func storedVersionUnchanged(sc *scene) {
	sc.t.Helper()
	got, err := sc.unsigned().GetPublicationVersion(sc.ctx, sc.storedVersion.GetId())
	sc.must(err, "read the stored version back")
	if !proto.Equal(got, sc.storedVersion) {
		sc.t.Fatalf("a refused version overwrote the stored one\n  got:  %v\n  want: %v\n  promise: %s", got, sc.storedVersion, atomicity)
	}
}
