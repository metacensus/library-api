package service

import (
	"context"
	"strings"
	"sync"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/proto"
)

// Answers holds what a bibliographic provider answered, so a repeated search
// or lookup asks it nothing. An entry is not a record: unsigned, unminted,
// naming no user or topic. So it sits beside store.Store, not in it.
// Freshness is the service's (termTTL, recordTTL); a backend may evict an
// entry at any time, and copies what it holds and what it returns.
type Answers interface {
	// Term returns the last answer for term, or nil if none is held.
	Term(ctx context.Context, term string) (*TermAnswer, error)

	// PutTerm holds a as the answer for term, replacing any before it.
	PutTerm(ctx context.Context, term string, a *TermAnswer) error

	// Records returns the records held under ids, by id; an id with none is
	// absent.
	Records(ctx context.Context, ids []string) (map[string]*ProviderRecord, error)

	// PutRecords holds each record under its id, replacing any before it.
	PutRecords(ctx context.Context, records map[string]*ProviderRecord) error
}

// TermAnswer is a provider's answer for a term: the ids of the works it
// matched, best match first, possibly none.
type TermAnswer struct {
	IDs      []string
	Searched time.Time
}

// ProviderRecord is a provider's record of one work, as Resolve returns it.
type ProviderRecord struct {
	Publication *v1.Publication
	Fetched     time.Time
}

// Freshness of what Answers holds: a term's answer changes as the
// provider indexes new works, a work's record rarely.
const (
	termTTL   = 24 * time.Hour
	recordTTL = 30 * 24 * time.Hour
)

// idKey is the id Answers keys an identifier by: its scheme lowercased, a
// colon, its value ("pmid:30279136").
func idKey(id *v1.Identifier) string {
	return strings.ToLower(id.GetScheme().String()) + ":" + id.GetValue()
}

// keyID is the identifier key names, nil for a scheme the contract does not
// recognize.
func keyID(key string) *v1.Identifier {
	scheme, value, _ := strings.Cut(key, ":")
	for n, name := range v1.Identifier_Scheme_name {
		if n != 0 && strings.EqualFold(name, scheme) {
			return &v1.Identifier{Scheme: v1.Identifier_Scheme(n), Value: value}
		}
	}
	return nil
}

func recordIDs(pub *v1.Publication) []string {
	ids := make([]string, len(pub.GetIdentifiers()))
	for i, id := range pub.GetIdentifiers() {
		ids[i] = idKey(id)
	}
	return ids
}

// MemoryAnswers is the in-memory, one-process Answers, for tests and local
// runs: it holds its state in one process's memory. Nothing is evicted, a
// restart forgets every answer, and replicas share nothing. A deployed backend
// supplies a persistent one.
type MemoryAnswers struct {
	mu      sync.Mutex
	terms   map[string]TermAnswer
	records map[string]ProviderRecord
}

var _ Answers = (*MemoryAnswers)(nil)

func NewMemoryAnswers() *MemoryAnswers {
	return &MemoryAnswers{terms: map[string]TermAnswer{}, records: map[string]ProviderRecord{}}
}

func (m *MemoryAnswers) Term(_ context.Context, term string) (*TermAnswer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.terms[term]
	if !ok {
		return nil, nil
	}
	a.IDs = append([]string(nil), a.IDs...)
	return &a, nil
}

func (m *MemoryAnswers) PutTerm(_ context.Context, term string, a *TermAnswer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.terms[term] = TermAnswer{IDs: append([]string(nil), a.IDs...), Searched: a.Searched}
	return nil
}

func (m *MemoryAnswers) Records(_ context.Context, ids []string) (map[string]*ProviderRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := make(map[string]*ProviderRecord, len(ids))
	for _, id := range ids {
		if r, ok := m.records[id]; ok {
			found[id] = &ProviderRecord{Publication: proto.Clone(r.Publication).(*v1.Publication), Fetched: r.Fetched}
		}
	}
	return found, nil
}

func (m *MemoryAnswers) PutRecords(_ context.Context, records map[string]*ProviderRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range records {
		m.records[id] = ProviderRecord{Publication: proto.Clone(r.Publication).(*v1.Publication), Fetched: r.Fetched}
	}
	return nil
}
