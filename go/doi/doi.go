// Package doi is a service.Resolver over doi.org's content negotiation: a DOI
// is asked for as CSL-JSON, which doi.org answers from the registration agency
// that holds it (Crossref, DataCite, mEDRA, and the rest), and the record
// becomes a v1.Publication. It needs no key. Standard library only, since
// every consumer of the module would carry a dependency here (as go/pubmed).
//
// The rate limit and timeouts are the caller's, passed in Config.
package doi

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/service"
)

// DefaultBaseURL is doi.org's resolver.
const DefaultBaseURL = "https://doi.org/"

// cslJSON is the media type that asks doi.org for a work's CSL-JSON.
const cslJSON = "application/vnd.citationstyles.csl+json"

// maxBody caps a response read; a record with its abstract is far smaller.
const maxBody = 4 << 20

// Config is everything the backend owns. Only BaseURL has a default.
type Config struct {
	// BaseURL is DefaultBaseURL if empty; tests point it at a local server.
	BaseURL string

	// HTTPClient is http.DefaultClient if nil. It must follow redirects, which
	// doi.org answers with. Timeouts are the caller's, or the context's.
	HTTPClient *http.Client

	// Wait is called before every request to doi.org and fails it on error —
	// rate.Limiter.Wait fits. Nil means no limit.
	Wait func(context.Context) error
}

// Client resolves DOIs at doi.org.
type Client struct {
	cfg  Config
	base string
}

var _ service.Resolver = (*Client)(nil)

// New returns a Client over cfg.
func New(cfg Config) *Client {
	base := cfg.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = http.DefaultClient
	}
	return &Client{cfg: cfg, base: strings.TrimSuffix(base, "/") + "/"}
}

// Resolve implements service.Resolver. doi.org knows DOIs only, so any other
// scheme is service.ErrUnresolved, as is a DOI doi.org answers 404 for and one
// whose answer names another DOI. The Publication holds the DOI asked alone.
func (c *Client) Resolve(ctx context.Context, id *v1.Identifier) (*v1.Publication, error) {
	if id.GetScheme() != v1.Identifier_Doi {
		return nil, service.ErrUnresolved
	}
	doi := strings.ToLower(strings.TrimSpace(id.GetValue()))
	if doi == "" {
		return nil, service.ErrUnresolved
	}
	if c.cfg.Wait != nil {
		if err := c.cfg.Wait(ctx); err != nil {
			return nil, err
		}
	}
	u := c.base + (&url.URL{Path: doi}).EscapedPath()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", cslJSON)
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("doi: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusNotAcceptable:
		// 406: the DOI's agency serves no CSL-JSON.
		return nil, service.ErrUnresolved
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("doi: %s: %s", doi, resp.Status)
	}
	// An agency without CSL-JSON can redirect to an HTML landing page.
	if mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || (mt != cslJSON && !strings.HasSuffix(mt, "json")) {
		return nil, service.ErrUnresolved
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("doi: %s: %w", doi, err)
	}
	if len(body) > maxBody {
		return nil, fmt.Errorf("doi: %s: response over %d bytes", doi, maxBody)
	}
	var rec record
	if err := json.Unmarshal(body, &rec); err != nil {
		return nil, fmt.Errorf("doi: %s: %w", doi, err)
	}
	if got := strings.ToLower(strings.TrimSpace(rec.DOI)); got != "" && got != doi {
		return nil, service.ErrUnresolved
	}
	return rec.publication(doi), nil
}

// record is the CSL-JSON a Publication reads.
type record struct {
	DOI            string          `json:"DOI"`
	Title          string          `json:"title"`
	ContainerTitle json.RawMessage `json:"container-title"`
	Abstract       string          `json:"abstract"`
	Issued         struct {
		DateParts [][]*int `json:"date-parts"`
	} `json:"issued"`
	Author []struct {
		Family  string `json:"family"`
		Given   string `json:"given"`
		Literal string `json:"literal"`
		ORCID   string `json:"ORCID"`
	} `json:"author"`
}

// publication is the record as a Publication known by the DOI asked, which
// Resolve has checked the record does not contradict.
func (r record) publication(asked string) *v1.Publication {
	pub := &v1.Publication{
		Title:       text(r.Title),
		Journal:     r.journal(),
		Published:   r.published(),
		Abstract:    abstract(r.Abstract),
		Identifiers: []*v1.Identifier{{Scheme: v1.Identifier_Doi, Value: asked}},
	}
	for _, a := range r.Author {
		name := &v1.Author{Family: strings.TrimSpace(a.Family), Given: strings.TrimSpace(a.Given)}
		if name.Family == "" {
			name.Given = ""
			if name.Literal = strings.TrimSpace(a.Literal); name.Literal == "" {
				continue
			}
		}
		name.Orcid = normalizeORCID(a.ORCID)
		pub.Authors = append(pub.Authors, name)
	}
	return pub
}

// journal is the container title, which CSL-JSON gives as a string or, from
// some agencies, a list of them.
func (r record) journal() string {
	var one string
	if json.Unmarshal(r.ContainerTitle, &one) == nil {
		return text(one)
	}
	var many []string
	if json.Unmarshal(r.ContainerTitle, &many) == nil && len(many) > 0 {
		return text(many[0])
	}
	return ""
}

var months = [...]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

// published is the issued date as PubMed writes one: "2018 Nov 4", "2018 Nov"
// or "2018".
func (r record) published() string {
	if len(r.Issued.DateParts) == 0 {
		return ""
	}
	var parts []string
	for i, p := range r.Issued.DateParts[0] {
		if p == nil {
			break
		}
		switch {
		case i == 0:
			parts = append(parts, fmt.Sprint(*p))
		case i == 1 && *p >= 1 && *p <= 12:
			parts = append(parts, months[*p-1])
		case i == 2 && *p >= 1:
			parts = append(parts, fmt.Sprint(*p))
		default:
			return strings.Join(parts, " ")
		}
	}
	return strings.Join(parts, " ")
}

var (
	tag       = regexp.MustCompile(`<[^>]*>`)
	paragraph = regexp.MustCompile(`(?i)</(jats:)?(p|title|sec)>|<br\s*/?>`)
)

// text is s without inline markup (<i>, <sub>) and character references, its
// whitespace collapsed.
func text(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tag.ReplaceAllString(s, ""))), " ")
}

// abstract is a JATS abstract as plain paragraphs: its tags dropped, a
// closing paragraph, title or section the end of a paragraph.
func abstract(s string) string {
	var paras []string
	for _, p := range strings.Split(paragraph.ReplaceAllString(s, "\x00"), "\x00") {
		if p = text(p); p != "" {
			paras = append(paras, p)
		}
	}
	return strings.Join(paras, "\n\n")
}

// normalizeORCID gives an ORCID iD bare and hyphenated, from any of the forms
// CSL-JSON carries ("http://orcid.org/…", unhyphenated); "" if it isn't one.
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
