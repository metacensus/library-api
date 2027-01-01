package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"sync"
	"time"
)

// The access TTL bounds how long a leaked access token is good for; the refresh
// TTL, how long an idle session survives.
const (
	DefaultAccessTTL  = 15 * time.Minute
	DefaultRefreshTTL = 30 * 24 * time.Hour
)

// MemorySessions is the in-memory, one-process AccountSessions (see the package doc):
// opaque access and refresh tokens indexed to a caller and a session lineage.
//
// The zero value is not ready; use NewMemorySessions.
type MemorySessions struct {
	mu         sync.Mutex
	now        func() time.Time
	accessTTL  time.Duration
	refreshTTL time.Duration
	access     map[string]record // by access token
	refresh    map[string]record // by refresh token
}

var _ AccountSessions = (*MemorySessions)(nil)

// record is one stored token: whose it is, which login lineage it belongs to
// (so Revoke can drop the lineage's every token at once), the key the lineage
// records, and when it expires.
type record struct {
	caller  string
	session string
	key     string
	expiry  time.Time
}

// MemoryConfig tunes a MemorySessions, or another AccountSessions such as
// go/valkey's; every field has a default.
type MemoryConfig struct {
	Now        func() time.Time // defaults to time.Now
	AccessTTL  time.Duration    // defaults to DefaultAccessTTL
	RefreshTTL time.Duration    // defaults to DefaultRefreshTTL
}

// WithDefaults is cfg with each field left zero set to its default.
func (cfg MemoryConfig) WithDefaults() MemoryConfig {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.AccessTTL == 0 {
		cfg.AccessTTL = DefaultAccessTTL
	}
	if cfg.RefreshTTL == 0 {
		cfg.RefreshTTL = DefaultRefreshTTL
	}
	return cfg
}

// NewMemorySessions returns a ready MemorySessions with the default clock and
// lifetimes.
func NewMemorySessions() *MemorySessions {
	return NewMemorySessionsWith(MemoryConfig{})
}

// NewMemorySessionsWith returns a ready MemorySessions, filling defaults.
func NewMemorySessionsWith(cfg MemoryConfig) *MemorySessions {
	cfg = cfg.WithDefaults()
	return &MemorySessions{
		now:        cfg.Now,
		accessTTL:  cfg.AccessTTL,
		refreshTTL: cfg.RefreshTTL,
		access:     map[string]record{},
		refresh:    map[string]record{},
	}
}

func (m *MemorySessions) Issue(_ context.Context, callerID string) (Tokens, error) {
	return m.issue(callerID, "")
}

func (m *MemorySessions) IssueWithKey(_ context.Context, callerID, keyID string) (Tokens, error) {
	if keyID == "" {
		return Tokens{}, errors.New("auth: cannot issue tokens for an empty keyID")
	}
	return m.issue(callerID, keyID)
}

func (m *MemorySessions) issue(callerID, keyID string) (Tokens, error) {
	if callerID == "" {
		return Tokens{}, errors.New("auth: cannot issue tokens for an empty callerID")
	}
	session, err := randomToken()
	if err != nil {
		return Tokens{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mint(callerID, session, keyID)
}

func (m *MemorySessions) Resolve(_ context.Context, access string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.access[access]
	if !ok {
		return "", errors.New("auth: access token not found")
	}
	if !m.now().Before(rec.expiry) {
		delete(m.access, access)
		return "", errors.New("auth: access token expired")
	}
	return rec.caller, nil
}

func (m *MemorySessions) Refresh(ctx context.Context, refresh string) (string, Tokens, error) {
	caller, _, t, err := m.RenewWithKey(ctx, refresh)
	return caller, t, err
}

func (m *MemorySessions) RenewWithKey(_ context.Context, refresh string) (string, string, Tokens, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.refresh[refresh]
	if !ok {
		return "", "", Tokens{}, errors.New("auth: refresh token not found")
	}
	delete(m.refresh, refresh)
	if !m.now().Before(rec.expiry) {
		return "", "", Tokens{}, errors.New("auth: refresh token expired")
	}
	t, err := m.mint(rec.caller, rec.session, rec.key)
	if err != nil {
		return "", "", Tokens{}, err
	}
	return rec.caller, rec.key, t, nil
}

// Revoke cannot name a lineage from a refresh token already rotated away.
func (m *MemorySessions) Revoke(_ context.Context, refresh string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.refresh[refresh]
	if !ok {
		return nil
	}
	for tok, r := range m.access {
		if r.session == rec.session {
			delete(m.access, tok)
		}
	}
	for tok, r := range m.refresh {
		if r.session == rec.session {
			delete(m.refresh, tok)
		}
	}
	return nil
}

func (m *MemorySessions) RevokeCaller(_ context.Context, callerID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for tok, r := range m.access {
		if r.caller == callerID {
			delete(m.access, tok)
		}
	}
	for tok, r := range m.refresh {
		if r.caller == callerID {
			delete(m.refresh, tok)
		}
	}
	return nil
}

// mint issues one access+refresh pair on a lineage that records key. The
// caller holds m.mu.
func (m *MemorySessions) mint(caller, session, key string) (Tokens, error) {
	access, err := randomToken()
	if err != nil {
		return Tokens{}, err
	}
	refresh, err := randomToken()
	if err != nil {
		return Tokens{}, err
	}
	now := m.now()
	accessExp := now.Add(m.accessTTL)
	refreshExp := now.Add(m.refreshTTL)
	m.access[access] = record{caller: caller, session: session, key: key, expiry: accessExp}
	m.refresh[refresh] = record{caller: caller, session: session, key: key, expiry: refreshExp}
	return Tokens{Access: access, AccessExpiry: accessExp, Refresh: refresh, RefreshExpiry: refreshExp}, nil
}

// randomToken is 32 bytes of crypto/rand as base64url, unpadded — the same
// encoding the signing chain uses for everything else.
func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
