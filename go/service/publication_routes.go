package service

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Resolver looks a work up at a bibliographic provider (PubMed, doi.org): the
// key, rate limits and caching are the backend's. Resolve returns the
// publication that id, normalized as the service normalizes posted ones,
// names, with every identifier the provider knows normalized the same way and
// id and recorded unset.
//
// ErrUnresolved if the provider knows no such work, a scheme it does not
// resolve included. Any other error means it could not be reached, and the
// request creates nothing.
type Resolver interface {
	Resolve(ctx context.Context, id *v1.Identifier) (*v1.Publication, error)
}

// Resolvers is a Resolver over several providers, tried in order: the first
// that knows the work answers, and ErrUnresolved moves to the next. Any other
// error ends the resolution at once, never skipping an unreachable provider,
// so a work is never recorded thinner than the preferred provider would
// record it. ErrUnresolved if none knows it.
type Resolvers []Resolver

// Resolve implements Resolver.
func (rs Resolvers) Resolve(ctx context.Context, id *v1.Identifier) (*v1.Publication, error) {
	for _, r := range rs {
		pub, err := r.Resolve(ctx, id)
		if errors.Is(err, ErrUnresolved) {
			continue
		}
		return pub, err
	}
	return nil, ErrUnresolved
}

// ErrUnresolved is the Resolver's answer for an id the provider does not know.
var ErrUnresolved = errors.New("service: the provider knows no such work")

func (h *Handlers) GetPublication(ctx context.Context, req *v1.PublicationGetRequest) (*v1.Publication, error) {
	u, uerr := h.unsignedStore()
	if uerr != nil {
		return nil, uerr
	}
	pub, err := u.GetPublication(ctx, req.GetPublicationId())
	if err != nil {
		return nil, mapErr(err)
	}
	return withIdentifiers(pub), nil
}

// CreatePublication answers with the publication the posted identifiers name.
// A publication already holding a posted DOI or PMID is returned without
// asking a provider; otherwise the provider resolves the work, which must hold
// every posted identifier, and a publication holding the DOI or PMID it
// resolved to (a DOI posted for a work first added by its PMID) is returned
// instead of a second one.
func (h *Handlers) CreatePublication(ctx context.Context, req *v1.PublicationCreateRequest) (*v1.Publication, error) {
	if _, cerr := h.caller(ctx); cerr != nil {
		return nil, cerr
	}
	posted, berr := postedIdentifiers(req)
	if berr != nil {
		return nil, berr
	}
	u, uerr := h.unsignedStore()
	if uerr != nil {
		return nil, uerr
	}
	var doi, pmid string
	for _, id := range posted {
		switch id.GetScheme() {
		case v1.Identifier_Doi:
			doi = id.GetValue()
		case v1.Identifier_Pmid:
			pmid = id.GetValue()
		}
	}
	if pub, err := h.findPublication(ctx, u, doi, pmid); pub != nil || err != nil {
		return pub, err
	}
	if h.resolver == nil {
		return nil, unavailable("no bibliographic provider is configured", nil)
	}
	resolved, err := h.resolveAny(ctx, posted)
	if errors.Is(err, ErrUnresolved) {
		return nil, &server.Error{Status: http.StatusNotFound, Code: "not_found", Message: "no provider knows the identifier"}
	}
	if err != nil {
		return nil, unavailable("the bibliographic provider is unavailable", err)
	}
	for _, id := range posted {
		if !holds(resolved, id) {
			return nil, invalidContent("the identifiers name different works")
		}
	}
	if pub, err := h.findPublication(ctx, u, resolved.GetDoi(), resolved.GetPmid()); pub != nil || err != nil {
		return pub, err
	}
	record := proto.Clone(resolved).(*v1.Publication)
	record.Id = store.NewID(store.PublicationID)
	record.Recorded = timestamppb.New(h.now())
	if err := u.CreatePublication(ctx, record); err != nil {
		if store.KindOf(err) == store.AlreadyExists {
			// Another request added it first.
			if pub, ferr := h.findPublication(ctx, u, record.GetDoi(), record.GetPmid()); pub != nil || ferr != nil {
				return pub, ferr
			}
		}
		return nil, mapErr(err)
	}
	return record, nil
}

// resolveAny resolves the first of ids the resolver knows; ErrUnresolved if it
// knows none, and any other error at once.
func (h *Handlers) resolveAny(ctx context.Context, ids []*v1.Identifier) (*v1.Publication, error) {
	for _, id := range ids {
		pub, err := h.resolver.Resolve(ctx, id)
		if errors.Is(err, ErrUnresolved) {
			continue
		}
		return pub, err
	}
	return nil, ErrUnresolved
}

// holds reports whether pub is known by id.
func holds(pub *v1.Publication, id *v1.Identifier) bool {
	for _, have := range withIdentifiers(pub).GetIdentifiers() {
		if have.GetScheme() == id.GetScheme() && have.GetValue() == id.GetValue() {
			return true
		}
	}
	return id.GetScheme() == v1.Identifier_Doi && pub.GetDoi() == id.GetValue() ||
		id.GetScheme() == v1.Identifier_Pmid && pub.GetPmid() == id.GetValue()
}

// findPublication is u's FindPublication with NotFound as (nil, nil).
func (h *Handlers) findPublication(ctx context.Context, u store.Unsigned, doi, pmid string) (*v1.Publication, error) {
	pub, err := u.FindPublication(ctx, doi, pmid)
	if store.KindOf(err) == store.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return withIdentifiers(pub), nil
}

// withIdentifiers is pub with its DOI and PMID listed in identifiers, which a
// publication stored before identifiers existed lacks.
func withIdentifiers(pub *v1.Publication) *v1.Publication {
	if len(pub.GetIdentifiers()) > 0 || pub.GetDoi() == "" && pub.GetPmid() == "" {
		return pub
	}
	pub = proto.Clone(pub).(*v1.Publication)
	if pub.GetDoi() != "" {
		pub.Identifiers = append(pub.Identifiers, &v1.Identifier{Scheme: v1.Identifier_Doi, Value: pub.GetDoi()})
	}
	if pub.GetPmid() != "" {
		pub.Identifiers = append(pub.Identifiers, &v1.Identifier{Scheme: v1.Identifier_Pmid, Value: pub.GetPmid()})
	}
	return pub
}

var (
	doiPrefixes = []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"}
	doiShape    = regexp.MustCompile(`^10\.[0-9]{4,9}/\S+$`)
	pmidShape   = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	pmcidShape  = regexp.MustCompile(`^PMC[0-9]+$`)
	digitsOnly  = regexp.MustCompile(`^[0-9]+$`)
)

// postedIdentifiers is the request's identifiers, normalized and without
// repeats, in the order they are tried: PMID, DOI, then the identifier. A
// posted `doi` or `pmid` reads as an identifier of that scheme. 400 if there
// are none or one is malformed.
func postedIdentifiers(req *v1.PublicationCreateRequest) ([]*v1.Identifier, *server.Error) {
	var posted []*v1.Identifier
	if req.GetPmid() != "" {
		posted = append(posted, &v1.Identifier{Scheme: v1.Identifier_Pmid, Value: req.GetPmid()})
	}
	if req.GetDoi() != "" {
		posted = append(posted, &v1.Identifier{Scheme: v1.Identifier_Doi, Value: req.GetDoi()})
	}
	if req.GetIdentifier() != nil {
		posted = append(posted, req.GetIdentifier())
	}
	if len(posted) == 0 {
		return nil, badRequest("external_id_missing", "a publication is created from an identifier")
	}
	var ids []*v1.Identifier
	for _, id := range posted {
		id, err := normalizeIdentifier(id)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(ids, func(have *v1.Identifier) bool { return proto.Equal(have, id) }) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// normalizeIdentifier writes id as its scheme's comment says: a DOI
// lowercased and stripped of every resolver or `doi:` prefix and the space
// after it, a PMID as bare digits, a PMCID as "PMC" and digits, any other
// scheme trimmed.
func normalizeIdentifier(id *v1.Identifier) (*v1.Identifier, *server.Error) {
	v := strings.TrimSpace(id.GetValue())
	switch id.GetScheme() {
	case v1.Identifier_Doi:
		v = strings.ToLower(v)
		for stripped := true; stripped; {
			stripped = false
			for _, p := range doiPrefixes {
				if rest, ok := strings.CutPrefix(v, p); ok {
					v, stripped = strings.TrimSpace(rest), true
				}
			}
		}
		if !doiShape.MatchString(v) {
			return nil, badRequest("doi_invalid", "the DOI is not of the form 10.<registrant>/<suffix>")
		}
	case v1.Identifier_Pmid:
		if !pmidShape.MatchString(v) {
			return nil, badRequest("pmid_invalid", "the PMID is not a positive integer")
		}
	case v1.Identifier_Pmcid:
		v = strings.ToUpper(v)
		if digitsOnly.MatchString(v) {
			v = "PMC" + v
		}
		if !pmcidShape.MatchString(v) {
			return nil, badRequest("pmcid_invalid", "the PMCID is not \"PMC\" and digits")
		}
	case v1.Identifier_Unspecified:
		return nil, badRequest("identifier_invalid", "the identifier names no scheme")
	default:
		if v == "" {
			return nil, badRequest("identifier_invalid", "the identifier is empty")
		}
	}
	return &v1.Identifier{Scheme: id.GetScheme(), Value: v}, nil
}
