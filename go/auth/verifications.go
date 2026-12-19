package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"math/big"
	"sync"
	"time"
)

// MemoryVerifications is the development-placeholder Verifications: each open
// verification held in memory. A restart forgets them, which verifies every
// account that had one, and it is not safe across processes (see the package
// doc).
//
// The zero value is not ready; use NewMemoryVerifications.
type MemoryVerifications struct {
	mu   sync.Mutex
	now  func() time.Time
	open map[string]*verification // by user id
}

// verification is one account's open verification: the latest code's salted
// hash, its expiry and wrong tries, and when each code of the last day was
// issued.
type verification struct {
	salt, hash [32]byte
	expires    time.Time
	tries      int
	issued     []time.Time
}

// NewMemoryVerifications returns a ready MemoryVerifications reading the time
// from now, or from time.Now when now is nil.
func NewMemoryVerifications(now func() time.Time) *MemoryVerifications {
	if now == nil {
		now = time.Now
	}
	return &MemoryVerifications{now: now, open: map[string]*verification{}}
}

func (m *MemoryVerifications) Start(_ context.Context, userID string) (Code, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := &verification{}
	m.open[userID] = v
	return v.issue(m.now())
}

func (m *MemoryVerifications) Issue(_ context.Context, userID string) (Code, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.open[userID]
	if !ok {
		return Code{}, ErrVerified
	}
	now := m.now()
	if now.Before(v.nextIssue(now)) {
		return Code{}, ErrTooSoon
	}
	return v.issue(now)
}

func (m *MemoryVerifications) Confirm(_ context.Context, userID, code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.open[userID]
	if !ok || v.tries >= MaxTries || !m.now().Before(v.expires) {
		return ErrCodeSpent
	}
	if h := sha256.Sum256(append(v.salt[:], code...)); subtle.ConstantTimeCompare(h[:], v.hash[:]) != 1 {
		v.tries++
		return ErrCodeWrong
	}
	delete(m.open, userID)
	return nil
}

func (m *MemoryVerifications) Status(_ context.Context, userID string) (Verification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.open[userID]
	if !ok {
		return Verification{Verified: true}, nil
	}
	now := m.now()
	return Verification{Expires: v.expires, NextIssue: v.nextIssue(now)}, nil
}

// issue replaces v's code with a fresh one issued at now.
func (v *verification) issue(now time.Time) (Code, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return Code{}, err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	if _, err := rand.Read(v.salt[:]); err != nil {
		return Code{}, err
	}
	v.hash = sha256.Sum256(append(v.salt[:], code...))
	v.expires = now.Add(CodeTTL)
	v.tries = 0
	v.issued = append(v.issued, now)
	return Code{Code: code, Expires: v.expires, NextIssue: v.nextIssue(now)}, nil
}

// nextIssue is when Issue next accepts: CodeInterval after the last code, or,
// with DailyCodes issued in the day before now, a day after the oldest of them.
// It drops the codes issued more than a day before now.
func (v *verification) nextIssue(now time.Time) time.Time {
	day := now.Add(-24 * time.Hour)
	for len(v.issued) > 0 && !v.issued[0].After(day) {
		v.issued = v.issued[1:]
	}
	if len(v.issued) == 0 {
		return now
	}
	next := v.issued[len(v.issued)-1].Add(CodeInterval)
	if len(v.issued) >= DailyCodes {
		next = later(next, v.issued[len(v.issued)-DailyCodes].Add(24*time.Hour))
	}
	return next
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
