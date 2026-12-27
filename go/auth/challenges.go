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

// MemoryChallenges is the in-memory, one-process Challenges (see the package
// doc): each unspent challenge held until it is spent or expires.
//
// The zero value is not ready; use NewMemoryChallenges.
type MemoryChallenges struct {
	mu        sync.Mutex
	now       func() time.Time
	ttl       time.Duration
	expiry    map[string]time.Time // by challenge
	nextSweep time.Time
}

// ChallengeConfig tunes a MemoryChallenges, or another Challenges such as
// go/valkey's; every field has a default.
type ChallengeConfig struct {
	Now func() time.Time // defaults to time.Now
	TTL time.Duration    // defaults to DefaultChallengeTTL
}

// WithDefaults is cfg with each field left zero set to its default.
func (cfg ChallengeConfig) WithDefaults() ChallengeConfig {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.TTL == 0 {
		cfg.TTL = DefaultChallengeTTL
	}
	return cfg
}

// NewMemoryChallenges returns a ready MemoryChallenges, filling defaults.
func NewMemoryChallenges(cfg ChallengeConfig) *MemoryChallenges {
	cfg = cfg.WithDefaults()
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
