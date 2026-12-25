package valkey

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/metacensus/library-api/go/auth"
)

// Challenges is auth.Challenges in the store: each unspent challenge a key
// under its digest, holding its expiry and expiring then. Spend reads and
// deletes it in one command, so a challenge is spent once however many
// replicas present it.
type Challenges struct {
	c   *Client
	now func() time.Time
	ttl time.Duration
}

var _ auth.Challenges = (*Challenges)(nil)

// NewChallenges returns the Challenges c holds, filling cfg's defaults as
// auth.NewMemoryChallenges does.
func NewChallenges(c *Client, cfg auth.ChallengeConfig) *Challenges {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.TTL == 0 {
		cfg.TTL = auth.DefaultChallengeTTL
	}
	return &Challenges{c: c, now: cfg.Now, ttl: cfg.TTL}
}

func (ch *Challenges) Issue(ctx context.Context) ([]byte, time.Time, error) {
	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		return nil, time.Time{}, err
	}
	expires := ch.now().Add(ch.ttl)
	call, cancel := ch.c.bound(ctx)
	defer cancel()
	vk := ch.c.vk
	err := vk.Do(call, vk.B().Set().Key(ch.key(challenge)).Value(millis(expires)).Pxat(expires).Build()).Error()
	if err != nil {
		return nil, time.Time{}, failed(ctx, err)
	}
	return challenge, expires, nil
}

func (ch *Challenges) Spend(ctx context.Context, challenge []byte) error {
	call, cancel := ch.c.bound(ctx)
	defer cancel()
	vk := ch.c.vk
	expires, err := vk.Do(call, vk.B().Getdel().Key(ch.key(challenge)).Build()).AsInt64()
	if refused(err) {
		return errors.New("valkey: challenge not issued, or already spent")
	}
	if err != nil {
		return failed(ctx, err)
	}
	if ch.now().UnixMilli() >= expires {
		return errors.New("valkey: challenge expired")
	}
	return nil
}

func (ch *Challenges) key(challenge []byte) string { return ch.c.key("challenge", digest(challenge)) }
