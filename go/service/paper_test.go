package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
)

// fakeResolver knows works by any identifier, and counts how often it was
// asked. A set answer is returned for every identifier.
type fakeResolver struct {
	works  []*v1.Publication
	answer *v1.Publication
	err    error
	asked  int
}

func (f *fakeResolver) Resolve(_ context.Context, id *v1.Identifier) (*v1.Publication, error) {
	f.asked++
	if f.err != nil {
		return nil, f.err
	}
	if f.answer != nil {
		return f.answer, nil
	}
	for _, w := range f.works {
		if holds(w, id) {
			return w, nil
		}
	}
	return nil, ErrUnresolved
}

var testNow = time.Unix(1_700_000_000, 0).UTC()

var (
	dpyd = work("10.1200/jco.2018.79.5780", "30348537", "DPYD genotyping", &v1.Author{Family: "Henricks", Given: "LM"})
	ugt  = work("10.1000/ugt1a1", "11111111", "UGT1A1")
)

func doiID(v string) *v1.Identifier  { return &v1.Identifier{Scheme: v1.Identifier_Doi, Value: v} }
func pmidID(v string) *v1.Identifier { return &v1.Identifier{Scheme: v1.Identifier_Pmid, Value: v} }

// work is a publication known by its DOI and PMID.
func work(doi, pmid, title string, authors ...*v1.Author) *v1.Publication {
	return &v1.Publication{Title: title, Authors: authors, Identifiers: []*v1.Identifier{doiID(doi), pmidID(pmid)}}
}

// valueOf is the value of pub's identifier of scheme, "" if it holds none.
func valueOf(pub *v1.Publication, scheme v1.Identifier_Scheme) string {
	for _, id := range pub.GetIdentifiers() {
		if id.GetScheme() == scheme {
			return id.GetValue()
		}
	}
	return ""
}

func doiOf(pub *v1.Publication) string  { return valueOf(pub, v1.Identifier_Doi) }
func pmidOf(pub *v1.Publication) string { return valueOf(pub, v1.Identifier_Pmid) }

// signedUp mounts a service over res and returns a client signed up on it.
func signedUp(t *testing.T, res Resolver) *client {
	t.Helper()
	return signedUpWith(t, Config{Resolver: res})
}

// signedUpWith mounts a service over cfg, with a fresh store unless cfg
// names one and the test clock, and returns a client signed up on it.
func signedUpWith(t *testing.T, cfg Config) *client {
	t.Helper()
	if cfg.Store == nil {
		cfg.Store = memstore.New(nil)
	}
	cfg.Now = func() time.Time { return testNow }
	return signedUpOn(t, mount(New(cfg)), "ada@example.com")
}

// signedUpOn returns a client signed up on mux as the member of email.
func signedUpOn(t *testing.T, mux http.Handler, email string) *client {
	t.Helper()
	c := newClient(t, mux)
	user := &v1.User{Name: "Ada", Email: email, Country: "GB"}
	interp, sig := c.sign(user)
	var session v1.Session
	decode(t, c.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: interp, PublicKey: c.publicKey(), UserSignature: sig,
	}), &session)
	c.token = session.GetToken()
	return c
}

func (c *client) publication(id *v1.Identifier) *v1.Publication {
	c.t.Helper()
	var pub v1.Publication
	decode(c.t, c.do("POST", "/publication", &v1.PublicationCreateRequest{Identifier: id}), &pub)
	return &pub
}

func (c *client) topic() string {
	c.t.Helper()
	content := &v1.Topic{Name: "DPYD"}
	interp, sig := c.sign(content)
	var rec v1.TopicSigned
	decode(c.t, c.do("POST", "/topic", &v1.TopicCreateRequest{Content: content, Interpretation: interp, UserSignature: sig}), &rec)
	return rec.GetId()
}

func (c *client) paper(topicID, publicationID string) *v1.Paper {
	c.t.Helper()
	var rec v1.Paper
	decode(c.t, c.do("POST", "/topic/"+topicID+"/paper", &v1.PaperCreateRequest{TopicId: topicID, PublicationId: publicationID}), &rec)
	return &rec
}

// TestCreatePublication_UnresolvedLeavesStoredPublications: an unresolved DOI creates nothing and leaves the publication held under another DOI as it was.
func TestCreatePublication_UnresolvedLeavesStoredPublications(t *testing.T) {
	c := signedUp(t, &fakeResolver{works: []*v1.Publication{dpyd}})
	held := c.publication(doiID(doiOf(dpyd)))

	rec := c.do("POST", "/publication", &v1.PublicationCreateRequest{Identifier: doiID("10.1000/other")})
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Fatalf("status %d, body %s, want 404 not_found", rec.Code, rec.Body.String())
	}
	var got v1.Publication
	decode(t, c.do("GET", "/publication/"+held.GetId(), nil), &got)
	if !proto.Equal(&got, held) {
		t.Errorf("stored publication = %v, want %v", &got, held)
	}
}

// TestCreatePublication_AnswerWithoutTheAskedIDIsNotCached: a resolver answer that does not hold the asked id is a 422, and Answers holds nothing of it.
func TestCreatePublication_AnswerWithoutTheAskedIDIsNotCached(t *testing.T) {
	answers := NewMemoryAnswers()
	res := &fakeResolver{answer: dpyd}
	c := signedUpWith(t, Config{Resolver: res, Answers: answers})

	asked := doiID("10.1000/other")
	rec := c.do("POST", "/publication", &v1.PublicationCreateRequest{Identifier: asked})
	if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "invalid_content" {
		t.Fatalf("status %d, body %s, want 422 invalid_content", rec.Code, rec.Body.String())
	}
	held, err := answers.Records(t.Context(), []string{idKey(asked), idKey(doiID(doiOf(dpyd)))})
	if err != nil {
		t.Fatalf("Answers.Records: %v", err)
	}
	if len(held) != 0 {
		t.Errorf("Answers holds %v, want nothing of a refused answer", held)
	}
}

// TestCreatePaperNamesItsAuthor: a paper's author is the member who added it,
// and a second member adding the same publication gets the
// existing paper, which keeps the first.
func TestCreatePaperNamesItsAuthor(t *testing.T) {
	m := memstore.New(nil)
	h := New(Config{Store: m, Now: func() time.Time { return testNow }, Resolver: &fakeResolver{works: []*v1.Publication{dpyd}}})
	ada := signedUpOn(t, mount(h), "ada@example.com")
	bob := signedUpOn(t, mount(h), "bob@example.com")
	pub := ada.publication(doiID(doiOf(dpyd)))
	topicID := ada.topic()

	first := ada.paper(topicID, pub.GetId())
	if first.GetAuthorId() != ada.self() {
		t.Fatalf("paper author_id = %q, want the caller %q", first.GetAuthorId(), ada.self())
	}
	if first.GetRecorded().AsTime() != testNow {
		t.Errorf("paper recorded = %v, want %v", first.GetRecorded().AsTime(), testNow)
	}
	if again := bob.paper(topicID, pub.GetId()); again.GetId() != first.GetId() || again.GetAuthorId() != ada.self() {
		t.Fatalf("a second member's add = paper %s by %q, want %s by %q", again.GetId(), again.GetAuthorId(), first.GetId(), ada.self())
	}

}

// A paper of a publication or a topic that does not exist is 422, and
// stores nothing.
func TestCreatePaperRefusesWhatDoesNotExist(t *testing.T) {
	c := signedUp(t, &fakeResolver{works: []*v1.Publication{dpyd}})
	pub := c.publication(doiID(doiOf(dpyd)))
	topicID := c.topic()
	for _, tt := range []struct {
		name                   string
		topicID, publicationID string
	}{
		{"error - unknown publication", topicID, store.NewID(store.PublicationID)},
		{"error - unknown topic", store.NewID(store.TopicID), pub.GetId()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := c.do("POST", "/topic/"+tt.topicID+"/paper", &v1.PaperCreateRequest{TopicId: tt.topicID, PublicationId: tt.publicationID})
			if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "invalid_content" {
				t.Fatalf("status %d, want 422 invalid_content: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestPaperJourney adds a work to a topic by its DOI, then by its PMID and
// again by a resolver URL: one publication and one paper throughout.
func TestPaperJourney(t *testing.T) {
	res := &fakeResolver{works: []*v1.Publication{dpyd, ugt}}
	c := signedUp(t, res)

	pub := c.publication(pmidID(pmidOf(dpyd)))
	if _, err := store.ParseID(store.PublicationID, pub.GetId()); err != nil {
		t.Fatalf("minted publication id: %v", err)
	}
	if doiOf(pub) != doiOf(dpyd) || pub.GetTitle() != dpyd.GetTitle() || pub.GetRecorded() == nil {
		t.Fatalf("publication not filled in from the provider: %+v", pub)
	}

	byDOI := c.publication(doiID("https://doi.org/10.1200/JCO.2018.79.5780"))
	if byDOI.GetId() != pub.GetId() {
		t.Fatalf("the DOI of a work added by its PMID made a second publication: %s, want %s", byDOI.GetId(), pub.GetId())
	}
	if res.asked != 1 {
		t.Errorf("provider asked %d times, want 1: a held id needs no lookup", res.asked)
	}

	var got v1.Publication
	decode(t, c.do("GET", "/publication/"+pub.GetId(), nil), &got)
	if got.GetId() != pub.GetId() {
		t.Fatalf("GET /publication/%s = %s", pub.GetId(), got.GetId())
	}

	topicID := c.topic()
	paper := c.paper(topicID, pub.GetId())
	if _, err := store.ParseID(store.PaperID, paper.GetId()); err != nil {
		t.Fatalf("minted paper id: %v", err)
	}
	if paper.GetPublication().GetId() != pub.GetId() {
		t.Fatalf("created paper's publication = %v, want %s", paper.GetPublication(), pub.GetId())
	}
	if again := c.paper(topicID, pub.GetId()); again.GetId() != paper.GetId() || again.GetPublication().GetId() != pub.GetId() {
		t.Fatalf("adding the paper twice made a second one: %s, want %s", again.GetId(), paper.GetId())
	}

	var list v1.PaperList
	decode(t, c.do("GET", "/topic/"+topicID+"/paper", nil), &list)
	if len(list.GetItems()) != 1 || list.GetItems()[0].GetId() != paper.GetId() {
		t.Fatalf("GET /topic/%s/paper = %v, want only %s", topicID, list.GetItems(), paper.GetId())
	}
	if got := list.GetItems()[0].GetPublication(); got.GetId() != pub.GetId() || got.GetTitle() != dpyd.GetTitle() || len(got.GetIdentifiers()) == 0 {
		t.Fatalf("listed paper's publication = %v, want GetPublication's answer for %s", got, pub.GetId())
	}
	var gotPaper v1.Paper
	decode(t, c.do("GET", "/topic/"+topicID+"/paper/"+paper.GetId(), nil), &gotPaper)
	if gotPaper.GetId() != paper.GetId() {
		t.Fatalf("GET /topic/%s/paper/%s = %s", topicID, paper.GetId(), gotPaper.GetId())
	}
	if !proto.Equal(gotPaper.GetPublication(), list.GetItems()[0].GetPublication()) {
		t.Fatalf("GetPaper's publication = %v, want the list's %v", gotPaper.GetPublication(), list.GetItems()[0].GetPublication())
	}
}

// TestPaperPublicationIsOutsideTheStoredRecord: the publication is filled on
// the answer only, so the record the store holds stays as written, and a
// service with no unsigned store answers 503.
func TestPaperPublicationIsOutsideTheStoredRecord(t *testing.T) {
	m := memstore.New(nil)
	c := signedUpWith(t, Config{Store: m, Resolver: &fakeResolver{works: []*v1.Publication{dpyd}}})
	pub := c.publication(doiID(doiOf(dpyd)))
	topicID := c.topic()
	paper := c.paper(topicID, pub.GetId())

	held, err := m.GetPaper(t.Context(), topicID, paper.GetId())
	if err != nil {
		t.Fatalf("store.GetPaper: %v", err)
	}
	if held.GetPublication() != nil {
		t.Errorf("the stored paper carries a publication: %v", held.GetPublication())
	}

	bare := New(Config{Store: struct {
		store.Store
		store.Remover
	}{m, m}})
	_, err = bare.GetPaper(t.Context(), &v1.PaperGetRequest{TopicId: topicID, PaperId: paper.GetId()})
	if se, ok := err.(*server.Error); !ok || se.Status != http.StatusServiceUnavailable {
		t.Errorf("GetPaper without an unsigned store = %v, want 503", err)
	}
}

// TestUnsignedStoreResolves holds New's choice of where unsigned records go:
// Config.Unsigned, else a Store that is a store.Unsigned, else nowhere, and
// the routes that need one answer 503.
func TestUnsignedStoreResolves(t *testing.T) {
	notUnsigned := func(m *memstore.Store) store.Store {
		return struct {
			store.Store
			store.Remover
		}{m, m}
	}
	for _, tt := range []struct {
		name       string
		cfg        func(*memstore.Store) Config
		wantStatus int
	}{
		{name: "Config.Unsigned", cfg: func(m *memstore.Store) Config {
			return Config{Store: notUnsigned(m), Unsigned: m}
		}, wantStatus: http.StatusOK},
		{name: "a Store that is one", cfg: func(m *memstore.Store) Config {
			return Config{Store: m}
		}, wantStatus: http.StatusOK},
		{name: "none", cfg: func(m *memstore.Store) Config {
			return Config{Store: notUnsigned(m)}
		}, wantStatus: http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.cfg(memstore.New(nil))
			cfg.Resolver = &fakeResolver{works: []*v1.Publication{dpyd}}
			cfg.Searcher = &fakeSearcher{works: []*v1.Publication{dpyd}}
			c := signedUpWith(t, cfg)
			topicID := c.topic()

			created := c.do("POST", "/publication", &v1.PublicationCreateRequest{Identifier: pmidID(pmidOf(dpyd))})
			pub := &v1.Publication{Id: store.NewID(store.PublicationID)}
			if created.Code == http.StatusOK {
				decode(t, created, pub)
			}
			for route, rec := range map[string]*httptest.ResponseRecorder{
				"POST /publication":     created,
				"GET /publication/{id}": c.do("GET", "/publication/"+pub.GetId(), nil),
				"GET /topic/{id}/hit":   c.do("GET", "/topic/"+topicID+"/hit?term=dpyd", nil),
			} {
				if rec.Code != tt.wantStatus {
					t.Errorf("%s: status %d, want %d; body %s", route, rec.Code, tt.wantStatus, rec.Body.String())
				}
			}
		})
	}
}

func TestCreatePublicationRefuses(t *testing.T) {
	for _, tt := range []struct {
		name       string
		res        Resolver
		identifier *v1.Identifier
		wantStatus int
		wantCode   string
	}{
		{name: "no identifier", res: &fakeResolver{}, wantStatus: http.StatusBadRequest, wantCode: "identifier_missing"},
		{name: "not a DOI", res: &fakeResolver{}, identifier: doiID("jco.2018"), wantStatus: http.StatusBadRequest, wantCode: "doi_invalid"},
		{name: "not a PMID", res: &fakeResolver{}, identifier: pmidID("PMC123"), wantStatus: http.StatusBadRequest, wantCode: "pmid_invalid"},
		{name: "unknown to the provider", res: &fakeResolver{}, identifier: pmidID("42"), wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "a scheme no provider resolves", res: &fakeResolver{}, identifier: &v1.Identifier{Scheme: v1.Identifier_Arxiv, Value: "2101.00001"}, wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "no scheme", res: &fakeResolver{}, identifier: &v1.Identifier{Value: "42"}, wantStatus: http.StatusBadRequest, wantCode: "identifier_invalid"},
		{name: "an empty value", res: &fakeResolver{}, identifier: &v1.Identifier{Scheme: v1.Identifier_Handle, Value: " "}, wantStatus: http.StatusBadRequest, wantCode: "identifier_invalid"},
		{name: "not a PMCID", res: &fakeResolver{}, identifier: &v1.Identifier{Scheme: v1.Identifier_Pmcid, Value: "PMCx"}, wantStatus: http.StatusBadRequest, wantCode: "pmcid_invalid"},
		{name: "a work that does not hold the identifier", res: &fakeResolver{works: []*v1.Publication{dpyd}, answer: ugt}, identifier: pmidID(pmidOf(dpyd)), wantStatus: http.StatusUnprocessableEntity, wantCode: "invalid_content"},
		{name: "provider unreachable", res: &fakeResolver{err: errors.New("dial tcp: timeout")}, identifier: pmidID("42"), wantStatus: http.StatusServiceUnavailable, wantCode: "unavailable"},
		{name: "no provider configured", identifier: pmidID("42"), wantStatus: http.StatusServiceUnavailable, wantCode: "unavailable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := signedUp(t, tt.res)
			rec := c.do("POST", "/publication", &v1.PublicationCreateRequest{Identifier: tt.identifier})
			if rec.Code != tt.wantStatus {
				t.Fatalf("status %d, want %d; body %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if code := errorCode(t, rec); code != tt.wantCode {
				t.Errorf("code %q, want %q", code, tt.wantCode)
			}
		})
	}
}

// TestCreatePublicationFromAnIdentifier holds that a posted identifier is
// normalized, resolved by its scheme and stored under every identifier the
// provider knows.
func TestCreatePublicationFromAnIdentifier(t *testing.T) {
	withPMC := &v1.Publication{Title: "PMC", Identifiers: []*v1.Identifier{
		{Scheme: v1.Identifier_Doi, Value: "10.1000/pmc"},
		{Scheme: v1.Identifier_Pmid, Value: "22222222"},
		{Scheme: v1.Identifier_Pmcid, Value: "PMC123"},
	}}
	preprint := &v1.Publication{Title: "A preprint", Identifiers: []*v1.Identifier{{Scheme: v1.Identifier_Doi, Value: "10.48550/arxiv.2101.00001"}, {Scheme: v1.Identifier_Arxiv, Value: "2101.00001"}}}
	res := &fakeResolver{works: []*v1.Publication{dpyd, ugt, withPMC, preprint}}
	c := signedUp(t, res)
	create := func(req *v1.PublicationCreateRequest) *httptest.ResponseRecorder {
		return c.do("POST", "/publication", req)
	}

	// The fake resolver answers a PMCID itself; a real one resolves it through its own source.
	var got v1.Publication
	decode(t, create(&v1.PublicationCreateRequest{Identifier: &v1.Identifier{Scheme: v1.Identifier_Pmcid, Value: " 123 "}}), &got)
	if got.GetTitle() != "PMC" || len(got.GetIdentifiers()) != 3 {
		t.Errorf("by PMCID: %v, want the work with its three identifiers", &got)
	}

	var again v1.Publication
	decode(t, create(&v1.PublicationCreateRequest{Identifier: &v1.Identifier{Scheme: v1.Identifier_Doi, Value: "DOI:10.1000/PMC"}}), &again)
	if again.GetId() != got.GetId() || res.asked != 1 {
		t.Errorf("by its DOI: id %q after %d lookups, want %q after 1", again.GetId(), res.asked, got.GetId())
	}

	var arxiv v1.Publication
	decode(t, create(&v1.PublicationCreateRequest{Identifier: &v1.Identifier{Scheme: v1.Identifier_Arxiv, Value: "2101.00001"}}), &arxiv)
	if arxiv.GetTitle() != "A preprint" || arxiv.GetId() == "" {
		t.Errorf("by arXiv id: %v, want the stored preprint", &arxiv)
	}

	decode(t, create(&v1.PublicationCreateRequest{Identifier: doiID(doiOf(dpyd))}), &got)
	if got.GetTitle() != dpyd.GetTitle() {
		t.Errorf("by DOI: %v, want DPYD", &got)
	}
}

// TestResolversOrder holds that Resolvers asks in order, moves on only past
// ErrUnresolved, and never skips a provider that cannot be reached.
func TestResolversOrder(t *testing.T) {
	id := doiID(doiOf(dpyd))
	down := errors.New("dial tcp: timeout")
	for _, tt := range []struct {
		name      string
		rs        func() (Resolvers, []*fakeResolver)
		want      *v1.Publication
		wantErr   error
		wantAsked []int
	}{
		{name: "the first that knows answers", want: dpyd, wantAsked: []int{1, 0}, rs: func() (Resolvers, []*fakeResolver) {
			a, b := &fakeResolver{works: []*v1.Publication{dpyd}}, &fakeResolver{works: []*v1.Publication{ugt}}
			return Resolvers{a, b}, []*fakeResolver{a, b}
		}},
		{name: "unresolved moves on", want: dpyd, wantAsked: []int{1, 1}, rs: func() (Resolvers, []*fakeResolver) {
			a, b := &fakeResolver{}, &fakeResolver{works: []*v1.Publication{dpyd}}
			return Resolvers{a, b}, []*fakeResolver{a, b}
		}},
		{name: "an outage is never skipped", wantErr: down, wantAsked: []int{1, 0}, rs: func() (Resolvers, []*fakeResolver) {
			a, b := &fakeResolver{err: down}, &fakeResolver{works: []*v1.Publication{dpyd}}
			return Resolvers{a, b}, []*fakeResolver{a, b}
		}},
		{name: "none knows it", wantErr: ErrUnresolved, wantAsked: []int{1, 1}, rs: func() (Resolvers, []*fakeResolver) {
			a, b := &fakeResolver{}, &fakeResolver{}
			return Resolvers{a, b}, []*fakeResolver{a, b}
		}},
		{name: "no providers", wantErr: ErrUnresolved, rs: func() (Resolvers, []*fakeResolver) { return nil, nil }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rs, fakes := tt.rs()
			got, err := rs.Resolve(t.Context(), id)
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("Resolve = %v, %v; want %v, %v", got, err, tt.want, tt.wantErr)
			}
			for i, f := range fakes {
				if f.asked != tt.wantAsked[i] {
					t.Errorf("provider %d asked %d times, want %d", i, f.asked, tt.wantAsked[i])
				}
			}
		})
	}
}

// An outage at the first provider answers 503 and creates nothing, though a
// later one knows the work.
func TestCreatePublicationOutageIsNotSkipped(t *testing.T) {
	down := &fakeResolver{err: errors.New("dial tcp: timeout")}
	later := &fakeResolver{works: []*v1.Publication{dpyd}}
	c := signedUp(t, Resolvers{down, later})
	rec := c.do("POST", "/publication", &v1.PublicationCreateRequest{Identifier: doiID(doiOf(dpyd))})
	if rec.Code != http.StatusServiceUnavailable || later.asked != 0 {
		t.Errorf("status %d, later asked %d times; want 503 and 0", rec.Code, later.asked)
	}
}

// errorCode is the `code` of an error envelope.
func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not the envelope: %v: %s", err, rec.Body.String())
	}
	return body.Code
}

// When Store is a store.Unsigned too and Config.Unsigned is another store, a
// created publication lands in Config.Unsigned and never in Store.
func TestUnsignedConfigOverridesAStoreThatIsOne(t *testing.T) {
	signed, unsigned := memstore.New(nil), memstore.New(nil)
	c := signedUpWith(t, Config{
		Store:    signed,
		Unsigned: unsigned,
		Resolver: &fakeResolver{works: []*v1.Publication{dpyd}},
	})

	pub := c.publication(doiID(doiOf(dpyd)))

	if _, err := unsigned.GetPublication(t.Context(), pub.GetId()); err != nil {
		t.Errorf("Config.Unsigned.GetPublication = %v, want the publication", err)
	}
	if _, err := signed.GetPublication(t.Context(), pub.GetId()); store.KindOf(err) != store.NotFound {
		t.Errorf("Store.GetPublication = %v, want NotFound", err)
	}
}

// TestCreatePublication_CachedRecordWithoutTheAskedIDIsRefused: a record Answers holds under an id it does not hold is a 422, and Answers holds nothing new.
func TestCreatePublication_CachedRecordWithoutTheAskedIDIsRefused(t *testing.T) {
	answers := NewMemoryAnswers()
	asked := doiID("10.1000/other")
	if err := answers.PutRecords(t.Context(), map[string]*ProviderRecord{idKey(asked): {Publication: dpyd, Fetched: testNow}}); err != nil {
		t.Fatalf("Answers.PutRecords: %v", err)
	}
	res := &fakeResolver{works: []*v1.Publication{dpyd}}
	c := signedUpWith(t, Config{Resolver: res, Answers: answers})

	rec := c.do("POST", "/publication", &v1.PublicationCreateRequest{Identifier: asked})
	if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "invalid_content" {
		t.Fatalf("status %d, body %s, want 422 invalid_content", rec.Code, rec.Body.String())
	}
	held, err := answers.Records(t.Context(), []string{idKey(asked), idKey(doiID(doiOf(dpyd)))})
	if err != nil {
		t.Fatalf("Answers.Records: %v", err)
	}
	if len(held) != 1 {
		t.Errorf("Answers holds %v, want only the record seeded", held)
	}
}
