package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"
)

// DefaultChallengeTTL is how long a login challenge is accepted: long enough
// for a passkey prompt, short enough that an unspent one does not linger.
const DefaultChallengeTTL = 5 * time.Minute

// MemoryChallenges is the Challenges for tests and local runs: each unspent
// challenge held in memory until it is spent or expires. Its state lives in one
// process and dies with it, so a restart voids every open challenge. A deployed
// backend supplies a persistent Challenges (see the package doc).
//
// The zero value is not ready; use NewMemoryChallenges.
type MemoryChallenges struct {
	mu        sync.Mutex
	now       func() time.Time
	ttl       time.Duration
	expiry    map[string]time.Time // by challenge
	nextSweep time.Time
}

// ChallengeConfig tunes a MemoryChallenges; every field has a default.
type ChallengeConfig struct {
	Now func() time.Time // defaults to time.Now
	TTL time.Duration    // defaults to DefaultChallengeTTL
}

// NewMemoryChallenges returns a ready MemoryChallenges, filling defaults, for
// tests and local runs; its state dies with the process.
func NewMemoryChallenges(cfg ChallengeConfig) *MemoryChallenges {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.TTL == 0 {
		cfg.TTL = DefaultChallengeTTL
	}
	return &MemoryChallenges{now: cfg.Now, ttl: cfg.TTL, expiry: map[string]time.Time{}}
}

func (m *MemoryChallenges) Issue(context.Context) ([]byte, time.Time, error) {
	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		return nil, time.Time{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if !now.Before(m.nextSweep) {
		for c, exp := range m.expiry {
			if !now.Before(exp) {
				delete(m.expiry, c)
			}
		}
		m.nextSweep = now.Add(m.ttl)
	}
	expires := now.Add(m.ttl)
	m.expiry[string(challenge)] = expires
	return challenge, expires, nil
}

func (m *MemoryChallenges) Spend(_ context.Context, challenge []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	exp, ok := m.expiry[string(challenge)]
	if !ok {
		return errors.New("auth: challenge not issued, or already spent")
	}
	delete(m.expiry, string(challenge))
	if !m.now().Before(exp) {
		return errors.New("auth: challenge expired")
	}
	return nil
}
