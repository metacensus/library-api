package memstore

import (
	"context"
	"slices"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
)

// WithClock sets the clock a device link's or a key request's expiry is read
// against, which defaults to time.Now. It returns s.
func (s *Store) WithClock(now func() time.Time) *Store {
	s.now = now
	return s
}

// live is the link with the id, unless it has expired.
func (s *Store) live(id string) (*v1.DeviceLink, bool) {
	l, ok := s.links[id]
	if !ok || !s.now().Before(l.GetExpires().AsTime()) {
		return nil, false
	}
	return l, true
}

func (s *Store) CreateDeviceLink(_ context.Context, link *v1.DeviceLink) error {
	for id, l := range s.links {
		if !s.now().Before(l.GetExpires().AsTime()) {
			delete(s.links, id)
		}
	}
	if _, err := store.ParseID(store.DeviceLinkID, link.GetId()); err != nil {
		return err
	}
	if _, taken := s.links[link.GetId()]; taken {
		return store.AlreadyExists
	}
	for _, l := range s.links {
		if l.GetCode() == link.GetCode() {
			return store.AlreadyExists
		}
	}
	s.links[link.GetId()] = clone(link)
	return nil
}

func (s *Store) GetDeviceLink(_ context.Context, id string) (*v1.DeviceLink, error) {
	l, ok := s.live(id)
	if !ok {
		return nil, store.NotFound
	}
	return clone(l), nil
}

func (s *Store) LookupDeviceLink(_ context.Context, code string) (*v1.DeviceLink, error) {
	for id := range s.links {
		if l, ok := s.live(id); ok && l.GetCode() == code {
			return clone(l), nil
		}
	}
	return nil, store.NotFound
}

func (s *Store) ClaimDeviceLink(_ context.Context, id string, claim *v1.DeviceLinkClaim) error {
	l, ok := s.live(id)
	if !ok {
		return store.NotFound
	}
	if l.GetState() != v1.DeviceLink_Pending {
		return store.AlreadyExists
	}
	l.State, l.Claim = v1.DeviceLink_Claimed, clone(claim)
	return nil
}

func (s *Store) ProveDeviceLink(_ context.Context, id string, possession *v1.DeviceLinkPossession) error {
	l, ok := s.live(id)
	if !ok {
		return store.NotFound
	}
	switch l.GetState() {
	case v1.DeviceLink_Pending:
		return store.InvalidContent
	case v1.DeviceLink_Proven:
		return store.AlreadyExists
	}
	if !s.possesses(l, possession) {
		return store.SignatureInvalid
	}
	if err := store.Timely(&v1.Signature{Time: possession.GetTime()}, possession.GetRecorded()); err != nil {
		return err
	}
	l.State, l.Possession = v1.DeviceLink_Proven, clone(possession)
	return nil
}

func (s *Store) DeviceLinkHoldsKey(_ context.Context, keyIDs []string) (bool, error) {
	for id := range s.links {
		l, ok := s.live(id)
		if !ok {
			continue
		}
		pub, err := signing.DecodePublicKey(l.GetPublicKey())
		if err != nil {
			continue
		}
		if keyID, err := signing.KeyID(pub); err == nil && slices.Contains(keyIDs, keyID) {
			return true, nil
		}
	}
	return false, nil
}

// possesses reports whether possession is the link's key's proof over the
// account that claimed it: the challenge it carries is that content's under
// either policy, as EnrollKey holds a possession to, and under a verifying
// store it stands against the key.
func (s *Store) possesses(l *v1.DeviceLink, possession *v1.DeviceLinkPossession) bool {
	pub, err := signing.DecodePublicKey(l.GetPublicKey())
	if err != nil {
		return false
	}
	keyID, err := signing.KeyID(pub)
	if err != nil {
		return false
	}
	content := &v1.Key{PublicKey: l.GetPublicKey(), CredentialId: l.GetCredentialId(), UserId: l.GetClaim().GetUserId()}
	interp := signing.Interpretation(content)
	sig := &v1.Signature{KeyId: keyID, Time: possession.GetTime(), Assertion: possession.GetAssertion()}
	challenge, err := signing.UserChallenge(content, interp, keyID, sig.GetTime())
	if err != nil || signing.CarriesChallenge(sig.GetAssertion(), challenge) != nil {
		return false
	}
	return s.stands(pub, content, interp, sig)
}
