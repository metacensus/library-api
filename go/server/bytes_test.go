package server_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"google.golang.org/genproto/googleapis/api/httpbody"
)

// fakePublications takes a file and serves one, so the routes that carry
// bytes run end to end.
type fakePublications struct {
	server.UnimplementedPublicationRoutes
	got *v1.PublicationFileCreateRequest
}

func (f *fakePublications) CreatePublicationFile(_ context.Context, req *v1.PublicationFileCreateRequest) (*v1.PublicationFileSigned, error) {
	f.got = req
	return &v1.PublicationFileSigned{Id: "file", Content: req.Content, UserSignature: req.UserSignature}, nil
}

func (f *fakePublications) GetPublicationFile(_ context.Context, req *v1.PublicationFileGetRequest) (*httpbody.HttpBody, error) {
	return &httpbody.HttpBody{ContentType: "application/pdf", Data: []byte("%PDF " + req.PublicationFileId)}, nil
}

func publicationsMux(rt *server.Runtime, impl server.PublicationRoutes) *http.ServeMux {
	mux := http.NewServeMux()
	server.RegisterPublicationRoutes(server.StdMux{ServeMux: mux}, rt, impl)
	return mux
}

func uploadBody(file []byte) string {
	return `{"content":{"publicationVersionId":"v1","sha256":"x"},"userSignature":{},"bytes":"` +
		base64.StdEncoding.EncodeToString(file) + `"}`
}

func TestBytesAreServedAsTheyAre(t *testing.T) {
	mux := publicationsMux(&server.Runtime{Prefix: routes.Prefix}, &fakePublications{})

	rec := do(t, mux, "GET", "/publication/p1/file/f1", "")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/pdf" {
		t.Errorf("Content-Type %q", ct)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options %q, want nosniff", got)
	}
	if got := rec.Body.String(); got != "%PDF f1" {
		t.Errorf("body %q", got)
	}
}

// An upload's body is capped at its file in base64 beside the rest of a
// request, and its file at MaxFileBytes; every other body keeps MaxBodyBytes.
func TestUploadCaps(t *testing.T) {
	rt := &server.Runtime{Prefix: routes.Prefix, MaxBodyBytes: 128, MaxFileBytes: 300}
	for _, tc := range []struct {
		name     string
		size     int
		status   int
		wantCode string
	}{
		{"a file at the cap", 300, 200, ""},
		{"a file past the cap, within the body's", 330, http.StatusRequestEntityTooLarge, "file_too_large"},
		{"a body past its cap", 400, http.StatusRequestEntityTooLarge, "body_too_large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			impl := &fakePublications{}
			file := []byte(strings.Repeat("x", tc.size))
			rec := do(t, publicationsMux(rt, impl), "POST", "/publication-version/v1/file", uploadBody(file))
			if rec.Code != tc.status {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if tc.wantCode != "" {
				if code, _ := errorBody(t, rec); code != tc.wantCode {
					t.Errorf("code %q", code)
				}
				return
			}
			if string(impl.got.GetBytes()) != string(file) {
				t.Errorf("bound %d bytes, sent %d", len(impl.got.GetBytes()), len(file))
			}
		})
	}
}
