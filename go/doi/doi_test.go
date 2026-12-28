package doi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/metacensus/library-api/go/kit"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/service"
	"google.golang.org/protobuf/proto"
)

// What doi.org answers a Crossref DOI with for Accept: CSL-JSON, trimmed to
// what a Publication reads plus fields around it that are ignored.
const crossref = `{
  "indexed": {"date-parts": [[2024, 5, 1]]},
  "publisher": "American Society of Clinical Oncology (ASCO)",
  "type": "journal-article",
  "title": "DPYD <i>genotyping</i> and fluoropyrimidine toxicity",
  "container-title": "Journal of Clinical Oncology",
  "issued": {"date-parts": [[2018, 11, 4]]},
  "abstract": "<jats:title>Abstract</jats:title><jats:sec><jats:title>Purpose</jats:title><jats:p>To test &lt;5% toxicity with\n   DPYD<jats:sup>*2A</jats:sup>.</jats:p></jats:sec><jats:p>Second paragraph.</jats:p>",
  "DOI": "10.1200/JCO.2018.79.5780",
  "author": [
    {"given": "Linda M", "family": "Henricks", "ORCID": "http://orcid.org/0000-0002-1825-0097", "authenticated-orcid": false, "sequence": "first"},
    {"given": "Jan", "family": "Schellens", "ORCID": "0000000218250097"},
    {"name": "DPYD Consortium", "literal": "DPYD Consortium"},
    {"given": "", "literal": ""}
  ]
}`

var want = &v1.Publication{
	Title:     "DPYD genotyping and fluoropyrimidine toxicity",
	Journal:   "Journal of Clinical Oncology",
	Published: &v1.PublicationDate{Year: "2018", Month: "Nov", Day: "4"},
	Abstract:  "Abstract\n\nPurpose\n\nTo test <5% toxicity with DPYD*2A.\n\nSecond paragraph.",
	Authors: []*v1.Author{
		{Family: "Henricks", Given: "Linda M", Orcid: "0000-0002-1825-0097"},
		{Family: "Schellens", Given: "Jan", Orcid: "0000-0002-1825-0097"},
		{Literal: "DPYD Consortium"},
	},
	Identifiers: []*v1.Identifier{{Scheme: v1.Identifier_Doi, Value: "10.1200/jco.2018.79.5780"}},
}

// doiOrg serves body at path, as doi.org does, from behind a redirect.
func doiOrg(t *testing.T, path, body string, status int) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var got []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r)
		switch {
		case r.URL.Path == "/agency"+path:
			if status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
			w.Header().Set("Content-Type", cslJSON)
			w.Write([]byte(body))
		case r.URL.Path == path:
			http.Redirect(w, r, "/agency"+path, http.StatusSeeOther)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func TestResolve(t *testing.T) {
	srv, got := doiOrg(t, "/10.1200/jco.2018.79.5780", crossref, http.StatusOK)
	c := New(Config{BaseURL: srv.URL})
	ctx := kit.WithRequestID(context.Background(), "req-1")
	pub, err := c.Resolve(ctx, &v1.Identifier{Scheme: v1.Identifier_Doi, Value: "10.1200/jco.2018.79.5780"})
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(pub, want) {
		t.Errorf("Resolve = %v, want %v", pub, want)
	}
	if len(*got) != 2 {
		t.Fatalf("requests = %d, want the DOI and its redirect", len(*got))
	}
	for _, r := range *got {
		if a := r.Header.Get("Accept"); a != cslJSON {
			t.Errorf("%s asked with Accept %q, want %q", r.URL.Path, a, cslJSON)
		}
		if id := r.Header.Get(kit.RequestIDHeader); id != "req-1" {
			t.Errorf("%s asked with request id %q, want the context's", r.URL.Path, id)
		}
	}
}

func TestResolve_DOIOfTheAnswer(t *testing.T) {
	const asked = "10.1000/old"
	for _, tt := range []struct {
		name    string
		body    string
		wantErr error
	}{
		{name: "error - an answer naming another DOI", body: `{"DOI": "10.1000/new", "title": "T"}`, wantErr: service.ErrUnresolved},
		{name: "success - the same DOI apart from case and space", body: `{"DOI": " 10.1000/OLD ", "title": "T"}`},
		{name: "success - an answer with no DOI", body: `{"title": "T"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := doiOrg(t, "/"+asked, tt.body, http.StatusOK)
			pub, err := New(Config{BaseURL: srv.URL}).Resolve(context.Background(), &v1.Identifier{Scheme: v1.Identifier_Doi, Value: asked})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Resolve error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if ids := pub.GetIdentifiers(); len(ids) != 1 || ids[0].GetValue() != asked {
				t.Errorf("Resolve identifiers = %v, want the DOI %q alone", ids, asked)
			}
		})
	}
}

func TestPublished(t *testing.T) {
	for in, want := range map[string]*v1.PublicationDate{
		`[[2018, 11, 4]]`: {Year: "2018", Month: "Nov", Day: "4"},
		`[[2018, 11]]`:    {Year: "2018", Month: "Nov"},
		`[[2018]]`:        {Year: "2018"},
		`[[2018, null]]`:  {Year: "2018"},
		`[[null]]`:        {},
		`[]`:              {},
		`[[2018, 13, 4]]`: {Year: "2018"},
	} {
		var r record
		if err := json.Unmarshal([]byte(`{"issued": {"date-parts": `+in+`}}`), &r); err != nil {
			t.Fatal(err)
		}
		if got := r.published(); !proto.Equal(got, want) {
			t.Errorf("date-parts %s = %v, want %v", in, got, want)
		}
	}
}

func TestResolveRefusals(t *testing.T) {
	doiID := &v1.Identifier{Scheme: v1.Identifier_Doi, Value: "10.1000/x"}
	for _, tc := range []struct {
		name    string
		id      *v1.Identifier
		status  int
		body    string
		wantErr error // nil for any other error
	}{
		{name: "a 404 is unresolved", id: doiID, status: http.StatusNotFound, wantErr: service.ErrUnresolved},
		{name: "a PMID is unresolved", id: &v1.Identifier{Scheme: v1.Identifier_Pmid, Value: "1"}, status: http.StatusOK, wantErr: service.ErrUnresolved},
		{name: "a 406 is unresolved", id: doiID, status: http.StatusNotAcceptable, wantErr: service.ErrUnresolved},
		{name: "a server error is not unresolved", id: doiID, status: http.StatusBadGateway},
		{name: "a malformed record is not unresolved", id: doiID, status: http.StatusOK, body: `{"title":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := doiOrg(t, "/10.1000/x", tc.body, tc.status)
			_, err := New(Config{BaseURL: srv.URL}).Resolve(context.Background(), tc.id)
			switch {
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
				t.Errorf("Resolve error = %v, want %v", err, tc.wantErr)
			case tc.wantErr == nil && (err == nil || errors.Is(err, service.ErrUnresolved)):
				t.Errorf("Resolve error = %v, want an error other than ErrUnresolved", err)
			}
		})
	}
}

// A 200 that is not JSON, doi.org's redirect to an agency's landing page, is
// unresolved and not a failure to retry.
func TestResolveHTMLLandingPageIsUnresolved(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<html></html>"))
	}))
	t.Cleanup(srv.Close)
	_, err := New(Config{BaseURL: srv.URL}).Resolve(context.Background(), &v1.Identifier{Scheme: v1.Identifier_Doi, Value: "10.1000/x"})
	if !errors.Is(err, service.ErrUnresolved) {
		t.Errorf("Resolve error = %v, want ErrUnresolved", err)
	}
}

func TestWaitGatesTheRequest(t *testing.T) {
	srv, got := doiOrg(t, "/10.1000/x", `{}`, http.StatusOK)
	limited := errors.New("limited")
	c := New(Config{BaseURL: srv.URL, Wait: func(context.Context) error { return limited }})
	if _, err := c.Resolve(context.Background(), &v1.Identifier{Scheme: v1.Identifier_Doi, Value: "10.1000/x"}); !errors.Is(err, limited) {
		t.Errorf("Resolve error = %v, want the Wait error", err)
	}
	if len(*got) != 0 {
		t.Errorf("a failed Wait still sent a request: %v", *got)
	}
}
