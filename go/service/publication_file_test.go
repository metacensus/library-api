package service

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

var aPDF = []byte("%PDF-1.7\n1 0 obj << >> endobj\n%%EOF\n")

func digestOf(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// withFiles mounts a service whose one memstore holds records and bytes, and
// returns it with a client signed up on it and a stored publication.
func withFiles(t *testing.T) (*memstore.Store, *client, *v1.Publication) {
	t.Helper()
	mem := memstore.New(nil)
	c := signedUpWith(t, Config{Store: mem, Bytes: mem, Resolver: &fakeResolver{works: []*v1.Publication{dpyd, ugt}}})
	return mem, c, c.publication(doiID(doiOf(dpyd)))
}

func (c *client) postVersion(publicationID string, req *v1.PublicationVersionCreateRequest) *v1.PublicationVersion {
	c.t.Helper()
	req.PublicationId = publicationID
	var v v1.PublicationVersion
	decode(c.t, c.do("POST", "/publication/"+publicationID+"/version", req), &v)
	return &v
}

func (c *client) upload(versionID string, body []byte, sha string) *httptest.ResponseRecorder {
	c.t.Helper()
	content := &v1.PublicationFile{PublicationVersionId: versionID, Sha256: sha}
	interp, sig := c.sign(content)
	return c.do("POST", "/publication-version/"+versionID+"/file", &v1.PublicationFileCreateRequest{
		PublicationVersionId: versionID, Content: content, Interpretation: interp, UserSignature: sig, Bytes: body,
	})
}

func (c *client) file(versionID string, body []byte) *v1.PublicationFileSigned {
	c.t.Helper()
	content := &v1.PublicationFile{PublicationVersionId: versionID, Sha256: digestOf(body), Name: wrapperspb.String("paper.pdf")}
	interp, sig := c.sign(content)
	var f v1.PublicationFileSigned
	decode(c.t, c.do("POST", "/publication-version/"+versionID+"/file", &v1.PublicationFileCreateRequest{
		PublicationVersionId: versionID, Content: content, Interpretation: interp, UserSignature: sig, Bytes: body,
	}), &f)
	return &f
}

// TestPublicationFileJourney finds or creates a version three ways, uploads
// its PDF twice, and reads it back: one version and one file throughout.
func TestPublicationFileJourney(t *testing.T) {
	_, c, pub := withFiles(t)
	arxiv := &v1.Identifier{Scheme: v1.Identifier_Arxiv, Value: "2101.00001v2"}

	v := c.postVersion(pub.GetId(), &v1.PublicationVersionCreateRequest{
		Stage: v1.PublicationVersion_AcceptedManuscript, Identifiers: []*v1.Identifier{arxiv}, Published: "2021 Jan 4",
	})
	if _, err := store.ParseID(store.PublicationVersionID, v.GetId()); err != nil {
		t.Fatalf("minted version id: %v", err)
	}
	byID := c.postVersion(pub.GetId(), &v1.PublicationVersionCreateRequest{Stage: v1.PublicationVersion_Proof, Identifiers: []*v1.Identifier{arxiv}})
	byStage := c.postVersion(pub.GetId(), &v1.PublicationVersionCreateRequest{Stage: v1.PublicationVersion_AcceptedManuscript, Published: "2021 Jan 4"})
	if byID.GetId() != v.GetId() || byStage.GetId() != v.GetId() {
		t.Fatalf("finding the version made another: by identifier %s, by stage %s, want %s", byID.GetId(), byStage.GetId(), v.GetId())
	}
	var versions v1.PublicationVersionList
	decode(t, c.do("GET", "/publication/"+pub.GetId()+"/version", nil), &versions)
	if len(versions.GetItems()) != 1 || versions.GetItems()[0].GetId() != v.GetId() {
		t.Fatalf("GET versions = %v, want only %s", versions.GetItems(), v.GetId())
	}

	f := c.file(v.GetId(), aPDF)
	if _, err := store.ParseID(store.PublicationFileID, f.GetId()); err != nil {
		t.Fatalf("minted file id: %v", err)
	}
	if again := c.file(v.GetId(), aPDF); again.GetId() != f.GetId() {
		t.Fatalf("uploading the bytes twice made a second file: %s, want %s", again.GetId(), f.GetId())
	}
	if f.GetAuthorId() == "" || f.GetContent().GetName().GetValue() != "paper.pdf" {
		t.Fatalf("file = author %q, name %v, want its uploader and \"paper.pdf\"", f.GetAuthorId(), f.GetContent().GetName())
	}
	var files v1.PublicationFileList
	decode(t, c.do("GET", "/publication/"+pub.GetId()+"/file", nil), &files)
	if len(files.GetItems()) != 1 || files.GetItems()[0].GetId() != f.GetId() {
		t.Fatalf("GET files = %v, want only %s", files.GetItems(), f.GetId())
	}

	rec := c.do("GET", "/publication/"+pub.GetId()+"/file/"+f.GetId(), nil)
	if rec.Code != http.StatusOK || rec.Body.String() != string(aPDF) {
		t.Fatalf("GET file: status %d, body %q", rec.Code, rec.Body.String())
	}
	for header, want := range map[string]string{"Content-Type": "application/pdf", "X-Content-Type-Options": "nosniff"} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

// An identifier the publication holds names the publication, not a version,
// so a version posted with it does not take it.
func TestCreatePublicationVersionLeavesThePublicationsIdentifiers(t *testing.T) {
	_, c, pub := withFiles(t)
	v := c.postVersion(pub.GetId(), &v1.PublicationVersionCreateRequest{
		Stage:       v1.PublicationVersion_VersionOfRecord,
		Identifiers: []*v1.Identifier{{Scheme: v1.Identifier_Doi, Value: "https://doi.org/" + doiOf(dpyd)}},
	})
	if len(v.GetIdentifiers()) != 0 {
		t.Errorf("identifiers = %v, want none", v.GetIdentifiers())
	}
}

func TestCreatePublicationVersionRefuses(t *testing.T) {
	_, c, pub := withFiles(t)
	other := c.publication(doiID(doiOf(ugt)))
	for _, tt := range []struct {
		name          string
		publicationID string
		req           *v1.PublicationVersionCreateRequest
		status        int
	}{
		{"error - stage Unspecified", pub.GetId(), &v1.PublicationVersionCreateRequest{}, http.StatusBadRequest},
		{"error - an identifier malformed", pub.GetId(), &v1.PublicationVersionCreateRequest{
			Stage: v1.PublicationVersion_Proof, Identifiers: []*v1.Identifier{{Scheme: v1.Identifier_Doi, Value: "not a doi"}},
		}, http.StatusBadRequest},
		{"error - unknown publication", store.NewID(store.PublicationID), &v1.PublicationVersionCreateRequest{Stage: v1.PublicationVersion_Proof}, http.StatusNotFound},
		{"error - another publication holds an identifier", pub.GetId(), &v1.PublicationVersionCreateRequest{
			Stage: v1.PublicationVersion_Proof, Identifiers: []*v1.Identifier{{Scheme: v1.Identifier_Doi, Value: doiOf(other)}},
		}, http.StatusConflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.req.PublicationId = tt.publicationID
			if rec := c.do("POST", "/publication/"+tt.publicationID+"/version", tt.req); rec.Code != tt.status {
				t.Errorf("status %d, want %d: %s", rec.Code, tt.status, rec.Body.String())
			}
		})
	}
}

func TestCreatePublicationFileRefuses(t *testing.T) {
	_, c, pub := withFiles(t)
	v := c.postVersion(pub.GetId(), &v1.PublicationVersionCreateRequest{Stage: v1.PublicationVersion_Proof})
	notPDF := []byte("<html></html>")
	for _, tt := range []struct {
		name      string
		versionID string
		body      []byte
		sha       string
		status    int
		code      string
	}{
		{"error - SHA-256 differs", v.GetId(), aPDF, digestOf(notPDF), http.StatusBadRequest, "sha256_mismatch"},
		{"error - not a PDF", v.GetId(), notPDF, digestOf(notPDF), http.StatusBadRequest, "not_pdf"},
		{"error - unknown version", store.NewID(store.PublicationVersionID), aPDF, digestOf(aPDF), http.StatusNotFound, "not_found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := c.upload(tt.versionID, tt.body, tt.sha)
			if rec.Code != tt.status || errorCode(t, rec) != tt.code {
				t.Fatalf("status %d, want %d %s: %s", rec.Code, tt.status, tt.code, rec.Body.String())
			}
		})
	}
	var files v1.PublicationFileList
	decode(t, c.do("GET", "/publication/"+pub.GetId()+"/file", nil), &files)
	if len(files.GetItems()) != 0 {
		t.Errorf("a refused upload left files: %v", files.GetItems())
	}
}

// TestCreatePublicationFileRefusesServerOwnedFields uploads signed content that
// sets each field the server owns: 422, and no file.
func TestCreatePublicationFileRefusesServerOwnedFields(t *testing.T) {
	_, c, pub := withFiles(t)
	v := c.postVersion(pub.GetId(), &v1.PublicationVersionCreateRequest{Stage: v1.PublicationVersion_Proof})
	for _, tt := range []struct {
		name string
		set  func(*v1.PublicationFile)
	}{
		{"error - id", func(f *v1.PublicationFile) { f.Id = store.NewID(store.PublicationFileID) }},
		{"error - recorded", func(f *v1.PublicationFile) { f.Recorded = timestamppb.Now() }},
		{"error - author_id", func(f *v1.PublicationFile) { f.AuthorId = "user:someone-else" }},
		{"error - seal", func(f *v1.PublicationFile) { f.Seal = &v1.Seal{} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			content := &v1.PublicationFile{PublicationVersionId: v.GetId(), Sha256: digestOf(aPDF)}
			tt.set(content)
			interp, sig := c.sign(content)
			rec := c.do("POST", "/publication-version/"+v.GetId()+"/file", &v1.PublicationFileCreateRequest{
				PublicationVersionId: v.GetId(), Content: content, Interpretation: interp, UserSignature: sig, Bytes: aPDF,
			})
			if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "invalid_content" {
				t.Fatalf("status %d, want 422 invalid_content: %s", rec.Code, rec.Body.String())
			}
		})
	}
	var files v1.PublicationFileList
	decode(t, c.do("GET", "/publication/"+pub.GetId()+"/file", nil), &files)
	if len(files.GetItems()) != 0 {
		t.Errorf("a refused upload left files: %v", files.GetItems())
	}
}

// Without Config.Bytes, uploading and reading a file answer 503; listing
// needs no bytes.
func TestFilesWithoutABytesStore(t *testing.T) {
	mem := memstore.New(nil)
	c := signedUpWith(t, Config{Store: mem, Resolver: &fakeResolver{works: []*v1.Publication{dpyd}}})
	pub := c.publication(doiID(doiOf(dpyd)))
	v := c.postVersion(pub.GetId(), &v1.PublicationVersionCreateRequest{Stage: v1.PublicationVersion_Proof})

	if rec := c.upload(v.GetId(), aPDF, digestOf(aPDF)); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("upload: status %d, want 503", rec.Code)
	}
	if rec := c.do("GET", "/publication/"+pub.GetId()+"/file/"+store.NewID(store.PublicationFileID), nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("read: status %d, want 503", rec.Code)
	}
	if rec := c.do("GET", "/publication/"+pub.GetId()+"/file", nil); rec.Code != http.StatusOK {
		t.Errorf("list: status %d, want 200", rec.Code)
	}
}

// A file whose content was removed names no bytes, and reading it answers
// 404.
func TestGetPublicationFileRemoved(t *testing.T) {
	mem, c, pub := withFiles(t)
	v := c.postVersion(pub.GetId(), &v1.PublicationVersionCreateRequest{Stage: v1.PublicationVersion_Proof})
	f := c.file(v.GetId(), aPDF)
	if err := mem.RemoveContent(t.Context(), f, &v1.Removal{UserId: "user:x", Recorded: timestamppb.Now()}); err != nil {
		t.Fatal(err)
	}
	if rec := c.do("GET", "/publication/"+pub.GetId()+"/file/"+f.GetId(), nil); rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
}
