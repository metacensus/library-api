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
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Resolver looks a work up at a bibliographic provider (PubMed, doi.org): the
// key and rate limits are the backend's. Resolve returns the publication that
// id, normalized as the service normalizes posted ones, names, with every
// identifier the provider knows normalized the same way and id and recorded
// unset.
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
// so one resolution never yields a record thinner than the preferred provider
// would give. ErrUnresolved if none knows it. A fresh record Answers holds,
// from a search or an earlier resolution, answers a create before any
// Resolver is asked.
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
	return pub, nil
}

// CreatePublication asks a provider only when no publication holds the posted
// identifier and Answers holds no fresh record of it, and refuses a work the
// provider answers that does not hold it.
func (h *Handlers) CreatePublication(ctx context.Context, req *v1.PublicationCreateRequest) (*v1.Publication, error) {
	if _, cerr := h.caller(ctx); cerr != nil {
		return nil, cerr
	}
	if req.GetIdentifier() == nil {
		return nil, badRequest(routes.CodeIdentifierMissing, "a publication is created from an identifier")
	}
	posted, berr := readIdentifier(req.GetIdentifier())
	if berr != nil {
		return nil, berr
	}
	u, uerr := h.unsignedStore()
	if uerr != nil {
		return nil, uerr
	}
	if pub, err := h.findPublication(ctx, u, posted); pub != nil || err != nil {
		return pub, err
	}
	if h.resolver == nil {
		return nil, unavailable("no bibliographic provider is configured", nil)
	}
	resolved, err := h.resolve(ctx, posted)
	if err != nil {
		return nil, err
	}
	if pub, err := h.findPublication(ctx, u, resolved.GetIdentifiers()...); pub != nil || err != nil {
		return pub, err
	}
	record := proto.Clone(resolved).(*v1.Publication)
	record.Id = store.NewID(store.PublicationID)
	record.Recorded = timestamppb.New(h.now())
	if err := u.CreatePublication(ctx, record); err != nil {
		if store.KindOf(err) == store.AlreadyExists {
			// Another request added it first.
			if pub, ferr := h.findPublication(ctx, u, record.GetIdentifiers()...); pub != nil || ferr != nil {
				return pub, ferr
			}
		}
		return nil, mapErr(err)
	}
	return record, nil
}

// resolve answers id from a fresh record Answers holds, else the resolver,
// whose answer Answers then holds. A record that does not hold id is a 422,
// and is never returned or held.
func (h *Handlers) resolve(ctx context.Context, id *v1.Identifier) (*v1.Publication, error) {
	key := idKey(id)
	held, err := h.freshRecords(ctx, []string{key})
	if err != nil {
		return nil, err
	}
	pub := held[key]
	cached := pub != nil
	if !cached {
		pub, err = h.resolver.Resolve(ctx, id)
		if errors.Is(err, ErrUnresolved) {
			return nil, &server.Error{Status: http.StatusNotFound, Code: routes.CodeNotFound, Message: "no provider knows the identifier"}
		}
		if err != nil {
			return nil, unavailable("the bibliographic provider is unavailable", err)
		}
	}
	if !holds(pub, id) {
		return nil, invalidContent("the provider resolved the identifier to a work that does not hold it")
	}
	if cached {
		return pub, nil
	}
	if err := h.holdRecords(ctx, []*v1.Publication{pub}); err != nil {
		return nil, err
	}
	return pub, nil
}

// holds reports whether pub is known by id.
func holds(pub *v1.Publication, id *v1.Identifier) bool {
	return slices.ContainsFunc(pub.GetIdentifiers(), func(have *v1.Identifier) bool {
		return have.GetScheme() == id.GetScheme() && have.GetValue() == id.GetValue()
	})
}

// findPublication is u's FindPublicationByIdentifiers with NotFound as (nil, nil).
func (h *Handlers) findPublication(ctx context.Context, u store.Unsigned, ids ...*v1.Identifier) (*v1.Publication, error) {
	pub, err := u.FindPublicationByIdentifiers(ctx, ids)
	if store.KindOf(err) == store.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return pub, nil
}

var (
	doiPrefixes = []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"}
	doiShape    = regexp.MustCompile(`^10\.[0-9]{4,9}/\S+$`)
	pmidShape   = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	pmcidShape  = regexp.MustCompile(`^PMC[0-9]+$`)
	digitsOnly  = regexp.MustCompile(`^[0-9]+$`)
)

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
			return nil, badRequest(routes.CodeDOIInvalid, "the DOI is not of the form 10.<registrant>/<suffix>")
		}
	case v1.Identifier_Pmid:
		if !pmidShape.MatchString(v) {
			return nil, badRequest(routes.CodePMIDInvalid, "the PMID is not a positive integer")
		}
	case v1.Identifier_Pmcid:
		v = strings.ToUpper(v)
		if digitsOnly.MatchString(v) {
			v = "PMC" + v
		}
		if !pmcidShape.MatchString(v) {
			return nil, badRequest(routes.CodePMCIDInvalid, "the PMCID is not \"PMC\" and digits")
		}
	case v1.Identifier_Unspecified:
		return nil, badRequest(routes.CodeIdentifierInvalid, "the identifier names no scheme")
	default:
		if v == "" {
			return nil, badRequest(routes.CodeIdentifierInvalid, "the identifier is empty")
		}
	}
	return &v1.Identifier{Scheme: id.GetScheme(), Value: v}, nil
}

// readIdentifier is normalizeIdentifier over an identifier whose scheme, when
// Unspecified, is read from its value; a value of no reading, or one that fails
// its reading's shape, is identifier_invalid.
func readIdentifier(id *v1.Identifier) (*v1.Identifier, *server.Error) {
	if id.GetScheme() != v1.Identifier_Unspecified {
		return normalizeIdentifier(id)
	}
	scheme, v, ok := schemeOf(strings.TrimSpace(id.GetValue()))
	if !ok {
		return nil, badRequest(routes.CodeIdentifierInvalid, "the identifier is not a DOI, a PMID or a PMCID")
	}
	got, err := normalizeIdentifier(&v1.Identifier{Scheme: scheme, Value: v})
	if err != nil {
		return nil, badRequest(routes.CodeIdentifierInvalid, err.Message)
	}
	return got, nil
}

// schemeOf reads the scheme a bare entry writes: a DOI prefix or a "10."
// shape is a DOI, "PMC" and digits a PMCID, digits or "pmid:" and digits a
// PMID. It answers the entry with a "pmid:" prefix removed.
func schemeOf(v string) (v1.Identifier_Scheme, string, bool) {
	lower := strings.ToLower(v)
	for _, p := range doiPrefixes {
		if strings.HasPrefix(lower, p) {
			return v1.Identifier_Doi, v, true
		}
	}
	if strings.HasPrefix(lower, "10.") {
		return v1.Identifier_Doi, v, true
	}
	if rest, ok := strings.CutPrefix(lower, "pmid:"); ok {
		v = strings.TrimSpace(rest)
		if digitsOnly.MatchString(v) {
			return v1.Identifier_Pmid, v, true
		}
		return 0, v, false
	}
	if pmcidShape.MatchString(strings.ToUpper(v)) {
		return v1.Identifier_Pmcid, v, true
	}
	if digitsOnly.MatchString(v) {
		return v1.Identifier_Pmid, v, true
	}
	return 0, v, false
}
