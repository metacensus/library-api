package storetest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

var createPublicationFileCases = []storeCase{
	{
		name:    "persists the file under its version",
		promise: "CreatePublicationFile persists a new file of the version its content.publication_version_id names; the record is fully minted.",
		given:   []step{adaEnrolled, publicationExists, versionExists, adaDraftsFile},
		call:    adaSubmitsFile,
		then:    []step{fileReadsBack},
	},
	{
		name:    "persists a second file of one version",
		promise: "CreatePublicationFile persists a new file of the version its content.publication_version_id names; the record is fully minted.",
		given:   []step{adaEnrolled, publicationExists, versionExists, adasFileExists, adaDraftsFile},
		call:    adaSubmitsFile,
		then:    []step{fileReadsBack, storedFileUnchanged},
	},
	{
		name:    "persists one sha256 in two versions",
		promise: "CreatePublicationFile persists a new file of the version its content.publication_version_id names; the record is fully minted.",
		given:   []step{adaEnrolled, publicationExists, versionExists, adasFileExists, secondVersionExists, adaDraftsSameFileOfSecondVersion},
		call:    adaSubmitsFile,
		then:    []step{fileReadsBack, storedFileUnchanged},
	},
	{
		name:    "caller is not the author",
		promise: "Unauthenticated if callerID is not the author",
		given:   []step{adaEnrolled, bobEnrolled, publicationExists, versionExists, adaDraftsFile},
		call:    bobSubmitsFile,
		want:    store.Unauthenticated,
		then:    []step{fileUnknown},
	},
	{
		name:    "author_id is not the caller",
		promise: "an author_id that is not callerID",
		given:   []step{adaEnrolled, bobEnrolled, publicationExists, versionExists, adaDraftsFile, fileAuthoredByBob},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "content altered after signing",
		promise: "SignatureInvalid if the signature does not stand",
		hard:    true,
		given:   []step{adaEnrolled, publicationExists, versionExists, adaDraftsFile, fileAltered},
		call:    adaSubmitsFile,
		want:    store.SignatureInvalid,
		then:    []step{fileUnknown},
	},
	{
		name:    "id is not a file id",
		promise: "InvalidContent if the id is not a file id",
		given:   []step{adaEnrolled, publicationExists, versionExists, adaDraftsFile, fileIDIsAPaperID},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "publication_version_id names no version",
		promise: "if publication_version_id names no version",
		given:   []step{adaEnrolled, publicationExists, versionDrafted, adaDraftsFile},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "sha256 in uppercase",
		promise: "or if sha256 is not 64 lowercase hex characters",
		given:   []step{adaEnrolled, publicationExists, versionExists, adaDraftsFileWithSHA256(strings.ToUpper)},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "sha256 short",
		promise: "or if sha256 is not 64 lowercase hex characters",
		given:   []step{adaEnrolled, publicationExists, versionExists, adaDraftsFileWithSHA256(func(s string) string { return s[:63] })},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "sha256 not hex",
		promise: "or if sha256 is not 64 lowercase hex characters",
		given:   []step{adaEnrolled, publicationExists, versionExists, adaDraftsFileWithSHA256(func(s string) string { return "g" + s[1:] })},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "id collides",
		promise: "AlreadyExists on id collision",
		given:   []step{adaEnrolled, publicationExists, versionExists, adasFileExists, adaRedraftsFileUnderSameID},
		call:    adaSubmitsFile,
		want:    store.AlreadyExists,
		then:    []step{storedFileUnchanged},
	},
	{
		name:    "id collides under another publication's version",
		promise: "AlreadyExists on id collision",
		given: []step{adaEnrolled, publicationExists, versionExists, adasFileExists, otherPublicationExists, otherPublicationsVersionExists,
			adaRedraftsFileUnderSameIDOfOtherPublication},
		call: adaSubmitsFile,
		want: store.AlreadyExists,
		then: []step{storedFileUnchanged, fileUnknownUnderOtherPublication},
	},
	{
		name:    "the version already holds the sha256",
		promise: "or if the version already holds a file of that sha256",
		given:   []step{adaEnrolled, publicationExists, versionExists, adasFileExists, adaRedraftsSameFile},
		call:    adaSubmitsFile,
		want:    store.AlreadyExists,
		then:    []step{fileUnknown, storedFileUnchanged},
	},
}

var getPublicationFileCases = []storeCase{
	{
		name:    "returns the file as written",
		promise: readsAsWritten,
		given:   []step{adaEnrolled, publicationExists, versionExists, adasFileExists},
		call:    getFile,
		then:    []step{gotFile},
	},
	{
		name:    "no such file",
		promise: "NotFound if absent",
		given:   []step{adaEnrolled, publicationExists, versionExists, adaDraftsFile},
		call:    getFile,
		want:    store.NotFound,
	},
	{
		name:    "the file under another publication",
		promise: "or if it is a file of none of that publication's versions",
		given:   []step{adaEnrolled, publicationExists, versionExists, adasFileExists, otherPublicationExists},
		call:    getFileUnderOtherPublication,
		want:    store.NotFound,
	},
}

var listPublicationFilesCases = []storeCase{
	{
		name:    "lists exactly the files of the publication's versions",
		promise: "ListPublicationFiles returns every file of every version of one publication.",
		given: []step{adaEnrolled, publicationExists, versionExists, adasFileExists, secondVersionExists, adasFileOfSecondVersionExists,
			otherPublicationExists, otherPublicationsVersionExists, adasFileOfOtherPublicationExists},
		call: listFiles,
		then: []step{listsBothFilesOnly},
	},
	{
		name:    "a publication with none",
		promise: "ListPublicationFiles returns every file of every version of one publication.",
		given:   []step{adaEnrolled, publicationExists, versionExists},
		call:    listFiles,
		then:    []step{listsNothing},
	},
	{
		name:    "an unknown publication",
		promise: "NotFound for an unknown publication.",
		given:   []step{publicationDrafted},
		call:    listFiles,
		want:    store.NotFound,
	},
}

// newSHA256 is the digest of bytes unique to this process, so cases never
// collide in a shared store.
func newSHA256() string {
	sum := sha256.Sum256([]byte(rand.Text()))
	return hex.EncodeToString(sum[:])
}

func (sc *scene) fileBy(p *participant, content *v1.PublicationFile) *v1.PublicationFileSigned {
	sc.t.Helper()
	interp, sig := sc.sign(p.key, p.keyID, content)
	return &v1.PublicationFileSigned{Id: store.NewID(store.PublicationFileID), Recorded: timestamppb.New(recordedAt), AuthorId: p.user.GetId(), Content: content, Interpretation: interp, UserSignature: sig}
}

func aFileOf(version *v1.PublicationVersion) *v1.PublicationFile {
	return &v1.PublicationFile{PublicationVersionId: version.GetId(), Sha256: newSHA256(), Name: wrapperspb.String("paper.pdf")}
}

func fileAuthoredByBob(sc *scene) { sc.file.AuthorId = sc.bob.user.GetId() }

func adaDraftsFile(sc *scene) { sc.file = sc.fileBy(sc.ada, aFileOf(sc.version)) }

func adaDraftsFileWithSHA256(change func(string) string) step {
	return func(sc *scene) {
		content := aFileOf(sc.version)
		content.Sha256 = change(content.GetSha256())
		sc.file = sc.fileBy(sc.ada, content)
	}
}

func adaDraftsSameFileOfSecondVersion(sc *scene) {
	sc.file = sc.fileBy(sc.ada, &v1.PublicationFile{PublicationVersionId: sc.secondVersion.GetId(), Sha256: sc.storedFile.GetContent().GetSha256()})
}

func adasFileExists(sc *scene) {
	adaDraftsFile(sc)
	sc.must(adaSubmitsFile(sc), "create Ada's file")
	sc.storedFile = sc.file
}

func adasFileOfSecondVersionExists(sc *scene) {
	sc.secondFile = sc.fileBy(sc.ada, aFileOf(sc.secondVersion))
	sc.must(sc.s.CreatePublicationFile(sc.ctx, sc.ada.user.GetId(), sc.secondFile), "create Ada's file of the second version")
}

func adasFileOfOtherPublicationExists(sc *scene) {
	elsewhere := sc.fileBy(sc.ada, aFileOf(sc.otherVersion))
	sc.must(sc.s.CreatePublicationFile(sc.ctx, sc.ada.user.GetId(), elsewhere), "create Ada's file of the other publication")
}

// fileAltered points the signed file at other bytes, still well formed, so
// only the signature is wrong.
func fileAltered(sc *scene) { sc.file.Content.Sha256 = newSHA256() }

func fileIDIsAPaperID(sc *scene) { sc.file.Id = store.NewID(store.PaperID) }

func adaRedraftsFileUnderSameID(sc *scene) {
	sc.file = sc.fileBy(sc.ada, aFileOf(sc.storedVersion))
	sc.file.Id = sc.storedFile.GetId()
}

func adaRedraftsFileUnderSameIDOfOtherPublication(sc *scene) {
	sc.file = sc.fileBy(sc.ada, aFileOf(sc.otherVersion))
	sc.file.Id = sc.storedFile.GetId()
}

func adaRedraftsSameFile(sc *scene) {
	sc.file = sc.fileBy(sc.ada, proto.Clone(sc.storedFile.GetContent()).(*v1.PublicationFile))
}

func adaSubmitsFile(sc *scene) error {
	return sc.s.CreatePublicationFile(sc.ctx, sc.ada.user.GetId(), sc.file)
}

func bobSubmitsFile(sc *scene) error {
	return sc.s.CreatePublicationFile(sc.ctx, sc.bob.user.GetId(), sc.file)
}

func getFile(sc *scene) (err error) {
	sc.got, err = sc.s.GetPublicationFile(sc.ctx, sc.publication.GetId(), sc.file.GetId())
	return err
}

func getFileUnderOtherPublication(sc *scene) (err error) {
	sc.got, err = sc.s.GetPublicationFile(sc.ctx, sc.otherPublication.GetId(), sc.storedFile.GetId())
	return err
}

func listFiles(sc *scene) error {
	list, err := sc.s.ListPublicationFiles(sc.ctx, sc.publication.GetId())
	sc.gotList = messages(list)
	return err
}

func gotFile(sc *scene)            { assertRecord(sc, sc.got, sc.file) }
func listsBothFilesOnly(sc *scene) { assertExactly(sc, sc.gotList, sc.storedFile, sc.secondFile) }

func fileReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getFile(sc), "read the file back")
	gotFile(sc)
}

func fileUnknown(sc *scene) {
	sc.t.Helper()
	_, err := sc.s.GetPublicationFile(sc.ctx, sc.publication.GetId(), sc.file.GetId())
	if store.KindOf(err) != store.NotFound {
		sc.t.Fatalf("the refused file is readable: got %v\n  promise: %s", err, atomicity)
	}
}

func fileUnknownUnderOtherPublication(sc *scene) {
	sc.t.Helper()
	_, err := sc.s.GetPublicationFile(sc.ctx, sc.otherPublication.GetId(), sc.file.GetId())
	if store.KindOf(err) != store.NotFound {
		sc.t.Fatalf("the refused file is readable under the other publication: got %v\n  promise: %s", err, atomicity)
	}
}

func storedFileUnchanged(sc *scene) {
	sc.t.Helper()
	got, err := sc.s.GetPublicationFile(sc.ctx, sc.storedPublication.GetId(), sc.storedFile.GetId())
	sc.must(err, "read the stored file back")
	if !proto.Equal(got, sc.storedFile) {
		sc.t.Fatalf("a refused file overwrote the stored one\n  got:  %v\n  want: %v\n  promise: %s", got, sc.storedFile, atomicity)
	}
}
