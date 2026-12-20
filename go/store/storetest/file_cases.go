package storetest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

var createPublicationFileCases = []storeCase{
	{
		name:    "persists the file under its version",
		promise: "CreatePublicationFile persists a new file of the version its publication_version_id names; the record carries its seal as given.",
		given:   []step{adaDrafted, publicationExists, versionExists, adaDraftsFile},
		call:    adaSubmitsFile,
		then:    []step{fileReadsBack},
	},
	{
		name:    "persists a second file of one version",
		promise: "CreatePublicationFile persists a new file of the version its publication_version_id names; the record carries its seal as given.",
		given:   []step{adaDrafted, publicationExists, versionExists, adasFileExists, adaDraftsFile},
		call:    adaSubmitsFile,
		then:    []step{fileReadsBack, storedFileUnchanged},
	},
	{
		name:    "persists one sha256 in two versions",
		promise: "CreatePublicationFile persists a new file of the version its publication_version_id names; the record carries its seal as given.",
		given:   []step{adaDrafted, publicationExists, versionExists, adasFileExists, secondVersionExists, adaDraftsSameFileOfSecondVersion},
		call:    adaSubmitsFile,
		then:    []step{fileReadsBack, storedFileUnchanged},
	},
	{
		name:    "no seal",
		promise: "or if the seal does not commit to exactly this record, as CheckFileSeal says.",
		given:   []step{adaDrafted, publicationExists, versionExists, adaDraftsFile, fileLosesSeal},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "file altered after sealing",
		promise: "or if the seal does not commit to exactly this record, as CheckFileSeal says.",
		given:   []step{adaDrafted, publicationExists, versionExists, adaDraftsFile, fileAltered},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "seal of another spec",
		promise: "or if the seal does not commit to exactly this record, as CheckFileSeal says.",
		given:   []step{adaDrafted, publicationExists, versionExists, adaDraftsFile, sealUnderAnotherSpecOfFile},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "seal beside another record",
		promise: "or if the seal does not commit to exactly this record, as CheckFileSeal says.",
		given:   []step{adaDrafted, publicationExists, versionExists, adaDraftsFile, sealBesideAnotherFile},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "id is not a file id",
		promise: "InvalidContent if the id is not a file id",
		given:   []step{adaDrafted, publicationExists, versionExists, adaDraftsFile, fileIDIsAPaperID},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "publication_version_id names no version",
		promise: "if publication_version_id names no version",
		given:   []step{adaDrafted, publicationExists, versionDrafted, adaDraftsFile},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "sha256 in uppercase",
		promise: "if sha256 is not 64 lowercase hex characters",
		given:   []step{adaDrafted, publicationExists, versionExists, adaDraftsFileWithSHA256(strings.ToUpper)},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "sha256 short",
		promise: "if sha256 is not 64 lowercase hex characters",
		given:   []step{adaDrafted, publicationExists, versionExists, adaDraftsFileWithSHA256(func(s string) string { return s[:63] })},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "sha256 not hex",
		promise: "if sha256 is not 64 lowercase hex characters",
		given:   []step{adaDrafted, publicationExists, versionExists, adaDraftsFileWithSHA256(func(s string) string { return "g" + s[1:] })},
		call:    adaSubmitsFile,
		want:    store.InvalidContent,
		then:    []step{fileUnknown},
	},
	{
		name:    "id collides",
		promise: "AlreadyExists on id collision",
		given:   []step{adaDrafted, publicationExists, versionExists, adasFileExists, adaRedraftsFileUnderSameID},
		call:    adaSubmitsFile,
		want:    store.AlreadyExists,
		then:    []step{storedFileUnchanged},
	},
	{
		name:    "id collides under another publication's version",
		promise: "AlreadyExists on id collision",
		given: []step{adaDrafted, publicationExists, versionExists, adasFileExists, otherPublicationExists, otherPublicationsVersionExists,
			adaRedraftsFileUnderSameIDOfOtherPublication},
		call: adaSubmitsFile,
		want: store.AlreadyExists,
		then: []step{storedFileUnchanged, fileUnknownUnderOtherPublication},
	},
	{
		name:    "the version already holds the sha256",
		promise: "or if the version already holds a file of that sha256",
		given:   []step{adaDrafted, publicationExists, versionExists, adasFileExists, adaRedraftsSameFile},
		call:    adaSubmitsFile,
		want:    store.AlreadyExists,
		then:    []step{fileUnknown, storedFileUnchanged},
	},
}

var getPublicationFileCases = []storeCase{
	{
		name:    "returns the file as written",
		promise: readsAsWritten,
		given:   []step{adaDrafted, publicationExists, versionExists, adasFileExists},
		call:    getFile,
		then:    []step{gotFile},
	},
	{
		name:    "no such file",
		promise: "NotFound if absent",
		given:   []step{adaDrafted, publicationExists, versionExists, adaDraftsFile},
		call:    getFile,
		want:    store.NotFound,
	},
	{
		name:    "the file under another publication",
		promise: "or if it is a file of none of that publication's versions",
		given:   []step{adaDrafted, publicationExists, versionExists, adasFileExists, otherPublicationExists},
		call:    getFileUnderOtherPublication,
		want:    store.NotFound,
	},
}

var listPublicationFilesCases = []storeCase{
	{
		name:    "lists exactly the files of the publication's versions",
		promise: "ListPublicationFiles returns every file of every version of one publication.",
		given: []step{adaDrafted, publicationExists, versionExists, adasFileExists, secondVersionExists, adasFileOfSecondVersionExists,
			otherPublicationExists, otherPublicationsVersionExists, adasFileOfOtherPublicationExists},
		call: listFiles,
		then: []step{listsBothFilesOnly},
	},
	{
		name:    "a publication with none",
		promise: "ListPublicationFiles returns every file of every version of one publication.",
		given:   []step{adaDrafted, publicationExists, versionExists},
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

// fileBy drafts a fully-minted file by the member p uploaded, sealed by an
// institution key made for it.
func (sc *scene) fileBy(p *participant, file *v1.PublicationFile) *v1.PublicationFile {
	sc.t.Helper()
	file.Id, file.Recorded, file.AuthorId = store.NewID(store.PublicationFileID), timestamppb.New(recordedAt), p.account
	sc.sealFile(file)
	return file
}

// sealFile sets file's seal to the institution's over the file as it is.
func (sc *scene) sealFile(file *v1.PublicationFile) {
	sc.t.Helper()
	content, err := store.FileSealSet(file)
	sc.must(err, "name what the seal commits to")
	sc.sealSet(file, content)
}

// sealSet seals content as the institution, with a key made for it, as file's
// seal.
func (sc *scene) sealSet(file *v1.PublicationFile, content *v1.SealSet) {
	sc.t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sc.must(err, "generate the institution key")
	file.Seal, err = signing.Seal(key, RPID, content, recordedAt)
	sc.must(err, "seal the file")
}

func aFileOf(version *v1.PublicationVersion) *v1.PublicationFile {
	return &v1.PublicationFile{PublicationVersionId: version.GetId(), Sha256: newSHA256(), Name: wrapperspb.String("paper.pdf")}
}

func adaDraftsFile(sc *scene) { sc.file = sc.fileBy(sc.ada, aFileOf(sc.version)) }

func adaDraftsFileWithSHA256(change func(string) string) step {
	return func(sc *scene) {
		content := aFileOf(sc.version)
		content.Sha256 = change(content.GetSha256())
		sc.file = sc.fileBy(sc.ada, content)
	}
}

func adaDraftsSameFileOfSecondVersion(sc *scene) {
	sc.file = sc.fileBy(sc.ada, &v1.PublicationFile{PublicationVersionId: sc.secondVersion.GetId(), Sha256: sc.storedFile.GetSha256()})
}

func adasFileExists(sc *scene) {
	adaDraftsFile(sc)
	sc.must(adaSubmitsFile(sc), "create Ada's file")
	sc.storedFile = sc.file
}

func adasFileOfSecondVersionExists(sc *scene) {
	sc.secondFile = sc.fileBy(sc.ada, aFileOf(sc.secondVersion))
	sc.must(sc.f.CreatePublicationFile(sc.ctx, sc.secondFile), "create Ada's file of the second version")
}

func adasFileOfOtherPublicationExists(sc *scene) {
	elsewhere := sc.fileBy(sc.ada, aFileOf(sc.otherVersion))
	sc.must(sc.f.CreatePublicationFile(sc.ctx, elsewhere), "create Ada's file of the other publication")
}

// fileAltered points the sealed file at other bytes, still well formed, so
// only the seal is wrong.
func fileAltered(sc *scene) { sc.file.Sha256 = newSHA256() }

func fileLosesSeal(sc *scene) { sc.file.Seal = nil }

func sealUnderAnotherSpecOfFile(sc *scene) { sc.file.Seal.Interpretation.Spec = "metacensus.sig/0" }

// sealBesideAnotherFile seals the file together with a record it is not.
func sealBesideAnotherFile(sc *scene) {
	content, err := store.FileSealSet(sc.file)
	sc.must(err, "name what the seal commits to")
	content.Entries = append(content.Entries, &v1.SealSet_Entry{ContentType: "metacensus.v1.PublicationFile", Id: store.NewID(store.PublicationFileID), Sha256: "sha256:" + newSHA256()})
	sc.sealSet(sc.file, content)
}

func fileIDIsAPaperID(sc *scene) {
	sc.file.Id = store.NewID(store.PaperID)
	sc.sealFile(sc.file)
}

func adaRedraftsFileUnderSameID(sc *scene) {
	sc.file = sc.fileBy(sc.ada, aFileOf(sc.storedVersion))
	sc.file.Id = sc.storedFile.GetId()
	sc.sealFile(sc.file)
}

func adaRedraftsFileUnderSameIDOfOtherPublication(sc *scene) {
	sc.file = sc.fileBy(sc.ada, aFileOf(sc.otherVersion))
	sc.file.Id = sc.storedFile.GetId()
	sc.sealFile(sc.file)
}

func adaRedraftsSameFile(sc *scene) {
	sc.file = sc.fileBy(sc.ada, &v1.PublicationFile{PublicationVersionId: sc.storedFile.GetPublicationVersionId(), Sha256: sc.storedFile.GetSha256(), Name: sc.storedFile.GetName()})
}

func adaSubmitsFile(sc *scene) error {
	return sc.f.CreatePublicationFile(sc.ctx, sc.file)
}

// sealHolds fails the case if a file read back no longer carries a seal that
// commits to it: a backend that loses a field's precision, or alters any
// field, changes the record's leaf.
func sealHolds(sc *scene, files ...*v1.PublicationFile) {
	sc.t.Helper()
	for _, f := range files {
		if err := store.CheckFileSeal(f); err != nil {
			sc.t.Fatalf("a file read back no longer matches its seal: %v\n  file: %v", err, f)
		}
	}
}

func getFile(sc *scene) (err error) {
	sc.got, err = sc.f.GetPublicationFile(sc.ctx, sc.publication.GetId(), sc.file.GetId())
	if err == nil {
		sealHolds(sc, sc.got.(*v1.PublicationFile))
	}
	return err
}

func getFileUnderOtherPublication(sc *scene) (err error) {
	sc.got, err = sc.f.GetPublicationFile(sc.ctx, sc.otherPublication.GetId(), sc.storedFile.GetId())
	if err == nil {
		sealHolds(sc, sc.got.(*v1.PublicationFile))
	}
	return err
}

func listFiles(sc *scene) error {
	list, err := sc.f.ListPublicationFiles(sc.ctx, sc.publication.GetId())
	if err == nil {
		sealHolds(sc, list...)
	}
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
	_, err := sc.f.GetPublicationFile(sc.ctx, sc.publication.GetId(), sc.file.GetId())
	if store.KindOf(err) != store.NotFound {
		sc.t.Fatalf("the refused file is readable: got %v\n  promise: %s", err, atomicity)
	}
}

func fileUnknownUnderOtherPublication(sc *scene) {
	sc.t.Helper()
	_, err := sc.f.GetPublicationFile(sc.ctx, sc.otherPublication.GetId(), sc.file.GetId())
	if store.KindOf(err) != store.NotFound {
		sc.t.Fatalf("the refused file is readable under the other publication: got %v\n  promise: %s", err, atomicity)
	}
}

func storedFileUnchanged(sc *scene) {
	sc.t.Helper()
	got, err := sc.f.GetPublicationFile(sc.ctx, sc.storedPublication.GetId(), sc.storedFile.GetId())
	sc.must(err, "read the stored file back")
	sealHolds(sc, got)
	if !proto.Equal(got, sc.storedFile) {
		sc.t.Fatalf("a refused file overwrote the stored one\n  got:  %v\n  want: %v\n  promise: %s", got, sc.storedFile, atomicity)
	}
}
