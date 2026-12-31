package memstore

import (
	"context"
	"crypto/subtle"
	"slices"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
)

// WithClock sets the clock a key request's expiry is read against, which
// defaults to time.Now. It returns s.
func (s *Store) WithClock(now func() time.Time) *Store {
	s.now = now
	return s
}

// keyRequest is a stored key request, its session verifier, and whether its
// session was taken.
type keyRequest struct {
	request  *v1.KeyRequest
	verifier string
	spent    bool
}

// liveRequest is the request with the id, unless it has expired.
func (s *Store) liveRequest(id string) (*keyRequest, bool) {
	r, ok := s.keyRequests[id]
	if !ok || !s.now().Before(r.request.GetExpires().AsTime()) {
		return nil, false
	}
	return r, true
}

func (s *Store) CreateKeyRequest(_ context.Context, create store.KeyRequestCreate) error {
	for id, r := range s.keyRequests {
		if !s.now().Before(r.request.GetExpires().AsTime()) {
			delete(s.keyRequests, id)
		}
	}
	req := create.Request
	if _, taken := s.keyRequests[req.GetId()]; taken {
		return store.AlreadyExists
	}
	if !s.requestPossesses(req) {
		return store.SignatureInvalid
	}
	if err := store.Timely(&v1.Signature{Time: req.GetPossession().GetTime()}, req.GetRecorded()); err != nil {
		return err
	}
	s.keyRequests[req.GetId()] = &keyRequest{request: clone(req), verifier: create.SessionVerifier}
	return nil
}

func (s *Store) GetKeyRequest(_ context.Context, id string) (*v1.KeyRequest, error) {
	r, ok := s.liveRequest(id)
	if !ok {
		return nil, store.NotFound
	}
	return clone(r.request), nil
}

func (s *Store) SpendKeyRequest(_ context.Context, spend store.KeyRequestSpend) error {
	r, ok := s.liveRequest(spend.ID)
	if !ok {
		return store.NotFound
	}
	if subtle.ConstantTimeCompare([]byte(r.verifier), []byte(spend.SessionVerifier)) != 1 {
		return store.Unauthenticated
	}
	if r.spent {
		return store.AlreadyExists
	}
	r.spent = true
	return nil
}

func (s *Store) KeyRequestHoldsKey(_ context.Context, keyIDs []string) (bool, error) {
	for id := range s.keyRequests {
		r, ok := s.liveRequest(id)
		if !ok {
			continue
		}
		pub, err := signing.DecodePublicKey(r.request.GetPublicKey())
		if err != nil {
			continue
		}
		if keyID, err := signing.KeyID(pub); err == nil && slices.Contains(keyIDs, keyID) {
			return true, nil
		}
	}
	return false, nil
}

// requestPossesses reports whether the request's possession is its key's
// proof over Key{public_key, credential_id, user_id}: the challenge it
// carries is that content's under either policy, as EnrollKey holds a
// possession to, and under a verifying store it stands against the key.
func (s *Store) requestPossesses(req *v1.KeyRequest) bool {
	pub, err := signing.DecodePublicKey(req.GetPublicKey())
	if err != nil {
		return false
	}
	keyID, err := signing.KeyID(pub)
	if err != nil {
		return false
	}
	content := &v1.Key{PublicKey: req.GetPublicKey(), CredentialId: req.GetCredentialId(), UserId: req.GetUserId()}
	interp := signing.Interpretation(content)
	possession := req.GetPossession()
	sig := &v1.Signature{KeyId: keyID, Time: possession.GetTime(), Assertion: possession.GetAssertion()}
	challenge, err := signing.UserChallenge(content, interp, keyID, sig.GetTime())
	if err != nil || signing.CarriesChallenge(sig.GetAssertion(), challenge) != nil {
		return false
	}
	return s.stands(pub, content, interp, sig)
}
