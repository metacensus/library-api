// Package pubmed is a service.Resolver and service.Searcher over NCBI
// E-utilities: a DOI or a search term is searched with ESearch, PMIDs are
// fetched with EFetch, and each PubMed record becomes a v1.Publication.
// Standard library only, since every consumer of the module would carry a
// dependency here.
//
// The API key and rate limit are the caller's, passed in Config: NCBI
// allows 3 requests a second without a key and 10 with one, per key, so the
// limiter must be shared by everything that uses that key — something this
// package cannot see.
package pubmed

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/metacensus/library-api/go/kit"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/service"
)

// DefaultBaseURL is NCBI's E-utilities endpoint.
const DefaultBaseURL = "https://eutils.ncbi.nlm.nih.gov/entrez/eutils/"

// maxBody caps a response read; an EFetch of a search's 100 records, abstracts
// included, is well under it.
const maxBody = 4 << 20

// DefaultTimeout bounds each request to NCBI when Config names no HTTPClient.
const DefaultTimeout = 10 * time.Second

// maxMatches caps the PMIDs a DOI search fetches. A DOI names one work, but
// PubMed indexes errata and comments under their parent's DOI.
const maxMatches = 5

// Config is everything the backend owns. BaseURL and HTTPClient have defaults.
type Config struct {
	// BaseURL is DefaultBaseURL if empty; tests point it at a local server.
	BaseURL string

	// APIKey is sent as api_key when set.
	APIKey string

	// Tool and Email identify the caller to NCBI, which asks for both.
	Tool  string
	Email string

	// HTTPClient is kit.NewClient(DefaultTimeout) if nil. It must bound each
	// request.
	HTTPClient *http.Client

	// Wait is called before every request to NCBI and fails it on error —
	// rate.Limiter.Wait fits. Nil means no limit.
	Wait func(context.Context) error
}

// Client resolves DOIs and PMIDs at PubMed.
type Client struct {
	cfg  Config
	base string
}

var (
	_ service.Resolver = (*Client)(nil)
	_ service.Searcher = (*Client)(nil)
)

// New returns a Client over cfg.
func New(cfg Config) *Client {
	base := cfg.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = kit.NewClient(DefaultTimeout)
	}
	return &Client{cfg: cfg, base: strings.TrimSuffix(base, "/") + "/"}
}

// Resolve implements service.Resolver. A PMID is fetched; a DOI is searched
// for, keeping the record carrying exactly that DOI. PubMed resolves no other
// scheme, so those are service.ErrUnresolved.
func (c *Client) Resolve(ctx context.Context, id *v1.Identifier) (*v1.Publication, error) {
	var doi, pmid string
	switch id.GetScheme() {
	case v1.Identifier_Pmid:
		pmid = strings.TrimSpace(id.GetValue())
	case v1.Identifier_Doi:
		doi = normalizeDOI(id.GetValue())
	default:
		return nil, service.ErrUnresolved
	}
	if pmid != "" {
		return c.fetch(ctx, []string{pmid}, func(p *v1.Publication) bool { return valueOf(p, v1.Identifier_Pmid) == pmid })
	}
	ids, err := c.search(ctx, doi)
	if err != nil {
		return nil, err
	}
	return c.fetch(ctx, ids, func(p *v1.Publication) bool { return valueOf(p, v1.Identifier_Doi) == doi })
}

// Search implements service.Searcher: ESearch by relevance, each PMID as
// "pmid:<pmid>".
func (c *Client) Search(ctx context.Context, term string, max int) ([]string, error) {
	pmids, err := c.esearch(ctx, term, max)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(pmids))
	for i, pmid := range pmids {
		ids[i] = "pmid:" + pmid
	}
	return ids, nil
}

// Fetch implements service.Searcher: one EFetch of the "pmid:" ids. Any other
// id, and a book record (as Resolve skips them), is left out.
func (c *Client) Fetch(ctx context.Context, ids []string) ([]*v1.Publication, error) {
	var pmids []string
	for _, id := range ids {
		if pmid, ok := strings.CutPrefix(id, "pmid:"); ok {
			pmids = append(pmids, pmid)
		}
	}
	if len(pmids) == 0 {
		return nil, nil
	}
	set, err := c.efetch(ctx, pmids)
	if err != nil {
		return nil, err
	}
	pubs := make([]*v1.Publication, len(set.Articles))
	for i, a := range set.Articles {
		pubs[i] = a.publication()
	}
	return pubs, nil
}

// valueOf is the value of pub's first identifier of scheme, "" if it has none.
func valueOf(pub *v1.Publication, scheme v1.Identifier_Scheme) string {
	for _, id := range pub.GetIdentifiers() {
		if id.GetScheme() == scheme {
			return id.GetValue()
		}
	}
	return ""
}

// search returns the PMIDs whose record carries doi, or ErrUnresolved.
func (c *Client) search(ctx context.Context, doi string) ([]string, error) {
	ids, err := c.esearch(ctx, `"`+doi+`"[doi]`, maxMatches)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, service.ErrUnresolved
	}
	return ids, nil
}

// esearch returns up to max PMIDs matching term, best match first.
func (c *Client) esearch(ctx context.Context, term string, max int) ([]string, error) {
	q := url.Values{
		"term":    {term},
		"retmode": {"json"},
		"retmax":  {fmt.Sprint(max)},
		"sort":    {"relevance"},
	}
	body, err := c.get(ctx, "esearch.fcgi", q)
	if err != nil {
		return nil, err
	}
	var res struct {
		Result struct {
			IDList []string `json:"idlist"`
			Error  string   `json:"ERROR"`
		} `json:"esearchresult"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("pubmed: esearch: %w", err)
	}
	if res.Result.Error != "" {
		return nil, fmt.Errorf("pubmed: esearch: %s", res.Result.Error)
	}
	return res.Result.IDList, nil
}

// fetch returns the first of ids' records that keep accepts, or ErrUnresolved.
func (c *Client) fetch(ctx context.Context, ids []string, keep func(*v1.Publication) bool) (*v1.Publication, error) {
	set, err := c.efetch(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, a := range set.Articles {
		if pub := a.publication(); keep(pub) {
			return pub, nil
		}
	}
	return nil, service.ErrUnresolved
}

// efetch returns ids' records.
func (c *Client) efetch(ctx context.Context, ids []string) (*articleSet, error) {
	q := url.Values{"id": {strings.Join(ids, ",")}, "retmode": {"xml"}}
	body, err := c.get(ctx, "efetch.fcgi", q)
	if err != nil {
		return nil, err
	}
	var set articleSet
	if err := xml.Unmarshal(body, &set); err != nil {
		return nil, fmt.Errorf("pubmed: efetch: %w", err)
	}
	return &set, nil
}

func (c *Client) get(ctx context.Context, endpoint string, q url.Values) ([]byte, error) {
	if c.cfg.Wait != nil {
		if err := c.cfg.Wait(ctx); err != nil {
			return nil, err
		}
	}
	q.Set("db", "pubmed")
	for k, v := range map[string]string{"api_key": c.cfg.APIKey, "tool": c.cfg.Tool, "email": c.cfg.Email} {
		if v != "" {
			q.Set(k, v)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("pubmed: %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pubmed: %s: %s", endpoint, resp.Status)
	}
	body, err := kit.ReadAll(resp.Body, maxBody)
	if err != nil {
		return nil, fmt.Errorf("pubmed: %s: %w", endpoint, err)
	}
	return body, nil
}

// normalizeDOI lowercases a DOI and strips a resolver or `doi:` prefix, as
// the service normalizes a posted one.
func normalizeDOI(doi string) string {
	doi = strings.ToLower(strings.TrimSpace(doi))
	for _, p := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"} {
		doi = strings.TrimPrefix(doi, p)
	}
	return doi
}

// normalizeORCID gives an ORCID iD bare and hyphenated, from any of the forms
// PubMed carries ("https://orcid.org/…", unhyphenated); "" if it isn't one.
func normalizeORCID(id string) string {
	var d []byte
	for _, c := range strings.ToUpper(id) {
		if c >= '0' && c <= '9' || c == 'X' {
			d = append(d, byte(c))
		}
	}
	if len(d) != 16 {
		return ""
	}
	return string(d[0:4]) + "-" + string(d[4:8]) + "-" + string(d[8:12]) + "-" + string(d[12:16])
}

// The EFetch PubmedArticleSet, as much of it as a Publication reads. Book
// records (PubmedBookArticle) are skipped, so resolve as unknown.
type articleSet struct {
	Articles []article `xml:"PubmedArticle"`
}

type article struct {
	PMID    string `xml:"MedlineCitation>PMID"`
	Title   text   `xml:"MedlineCitation>Article>ArticleTitle"`
	Journal string `xml:"MedlineCitation>Article>Journal>Title"`
	PubDate struct {
		Year        string `xml:"Year"`
		Month       string `xml:"Month"`
		Day         string `xml:"Day"`
		Season      string `xml:"Season"`
		MedlineDate string `xml:"MedlineDate"`
	} `xml:"MedlineCitation>Article>Journal>JournalIssue>PubDate"`
	Abstract []abstractText `xml:"MedlineCitation>Article>Abstract>AbstractText"`
	Authors  []struct {
		LastName    string `xml:"LastName"`
		ForeName    string `xml:"ForeName"`
		Initials    string `xml:"Initials"`
		Collective  text   `xml:"CollectiveName"`
		Identifiers []struct {
			Source string `xml:"Source,attr"`
			Value  string `xml:",chardata"`
		} `xml:"Identifier"`
	} `xml:"MedlineCitation>Article>AuthorList>Author"`
	ELocationIDs []struct {
		Type  string `xml:"EIdType,attr"`
		Valid string `xml:"ValidYN,attr"`
		Value string `xml:",chardata"`
	} `xml:"MedlineCitation>Article>ELocationID"`
	ArticleIDs []struct {
		Type  string `xml:"IdType,attr"`
		Value string `xml:",chardata"`
	} `xml:"PubmedData>ArticleIdList>ArticleId"`
}

// publication is the record as a Publication: authors as their parts (the
// forename, or initials when PubMed has none), the date as the issue gives it, and a
// structured abstract's sections as "LABEL: text" paragraphs.
func (a article) publication() *v1.Publication {
	pub := &v1.Publication{
		Title:       string(a.Title),
		Journal:     strings.TrimSpace(a.Journal),
		Identifiers: a.identifiers(),
	}
	for _, au := range a.Authors {
		name := &v1.Author{Family: strings.TrimSpace(au.LastName)}
		if name.Family != "" {
			if name.Given = strings.TrimSpace(au.ForeName); name.Given == "" {
				name.Given = strings.TrimSpace(au.Initials)
			}
		} else if name.Literal = string(au.Collective); name.Literal == "" {
			continue
		}
		for _, id := range au.Identifiers {
			if id.Source == "ORCID" {
				name.Orcid = normalizeORCID(id.Value)
				break
			}
		}
		pub.Authors = append(pub.Authors, name)
	}
	d := a.PubDate
	pub.Published = &v1.PublicationDate{
		Year:        strings.TrimSpace(d.Year),
		Month:       strings.TrimSpace(d.Month),
		Day:         strings.TrimSpace(d.Day),
		Season:      strings.TrimSpace(d.Season),
		MedlineDate: strings.TrimSpace(d.MedlineDate),
	}
	var paras []string
	for _, p := range a.Abstract {
		if p.Text == "" {
			continue
		}
		if p.Label != "" {
			paras = append(paras, p.Label+": "+p.Text)
		} else {
			paras = append(paras, p.Text)
		}
	}
	pub.Abstract = strings.Join(paras, "\n\n")
	return pub
}

// text is an element's character data with its inline markup (<i>, <sup>)
// dropped and its whitespace collapsed.
type text string

func (t *text) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var b strings.Builder
	for depth := 1; depth > 0; {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			b.Write(tok)
		}
	}
	*t = text(strings.Join(strings.Fields(b.String()), " "))
	return nil
}

// abstractText is one AbstractText: a structured abstract labels each section.
type abstractText struct {
	Label string
	Text  string
}

func (a *abstractText) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	for _, attr := range start.Attr {
		if attr.Name.Local == "Label" {
			a.Label = attr.Value
		}
	}
	var t text
	if err := t.UnmarshalXML(d, start); err != nil {
		return err
	}
	a.Text = string(t)
	return nil
}

// pmcid is a PubMed Central id as Identifier_Pmcid holds it.
var pmcid = regexp.MustCompile(`^PMC[0-9]+$`)

// identifiers lists the work's persistent identifiers: its DOI, its PMID and
// its PMCID, each when PubMed lists it.
func (a article) identifiers() []*v1.Identifier {
	var ids []*v1.Identifier
	if doi := a.doi(); doi != "" {
		ids = append(ids, &v1.Identifier{Scheme: v1.Identifier_Doi, Value: doi})
	}
	if pmid := strings.TrimSpace(a.PMID); pmid != "" {
		ids = append(ids, &v1.Identifier{Scheme: v1.Identifier_Pmid, Value: pmid})
	}
	for _, id := range a.ArticleIDs {
		if v := strings.ToUpper(strings.TrimSpace(id.Value)); id.Type == "pmc" && pmcid.MatchString(v) {
			ids = append(ids, &v1.Identifier{Scheme: v1.Identifier_Pmcid, Value: v})
			break
		}
	}
	return ids
}

// doi is the work's DOI as its article ids list it, else as a valid
// ELocationID does; "" if PubMed lists none.
func (a article) doi() string {
	for _, id := range a.ArticleIDs {
		if id.Type == "doi" {
			return normalizeDOI(id.Value)
		}
	}
	for _, id := range a.ELocationIDs {
		if id.Type == "doi" && id.Valid != "N" {
			return normalizeDOI(id.Value)
		}
	}
	return ""
}
