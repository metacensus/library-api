package challengetest

import (
	"bytes"
	"crypto/rand"
	"sync"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
)

type challengesCase struct {
	name    string
	promise string
	run     func(*scene)
}

type scene struct {
	t       *testing.T
	c       auth.Challenges
	now     *time.Time
	promise string
}

var issueCases = []challengesCase{
	{
		name:    "32 bytes",
		promise: "Issue mints a challenge for one login: 32 random bytes",
		run: func(sc *scene) {
			if c, _ := sc.issue(); len(c) != 32 {
				sc.fail("Issue minted %d bytes", len(c))
			}
		},
	},
	{
		name:    "a new one every call",
		promise: "a new one every call",
		run: func(sc *scene) {
			first, _ := sc.issue()
			second, _ := sc.issue()
			if bytes.Equal(first, second) {
				sc.fail("Issue minted the same challenge twice")
			}
		},
	},
	{
		name:    "expires in the future",
		promise: "and the instant it expires",
		run: func(sc *scene) {
			if _, expires := sc.issue(); !expires.After(*sc.now) {
				sc.fail("Issue's challenge expires at %v, not after now (%v)", expires, *sc.now)
			}
		},
	},
}

var spendCases = []challengesCase{
	{
		name:    "accepted before it expires",
		promise: "Spend accepts a challenge Issue minted, once, before it expires",
		run: func(sc *scene) {
			c, expires := sc.issue()
			sc.at(expires.Add(-time.Second))
			sc.spends(c)
		},
	},
	{
		name:    "spent",
		promise: "the first Spend uses it up whether or not the login it carries succeeds. A challenge already spent is refused",
		run: func(sc *scene) {
			c, _ := sc.issue()
			sc.spends(c)
			sc.spendRefused(c)
		},
	},
	{
		name:    "once among parallel Spends",
		promise: "Spend accepts a challenge Issue minted, once",
		run: func(sc *scene) {
			c, _ := sc.issue()
			const n = 16
			accepted := make(chan bool, n)
			var wg sync.WaitGroup
			for range n {
				wg.Go(func() { accepted <- sc.c.Spend(sc.t.Context(), c) == nil })
			}
			wg.Wait()
			close(accepted)
			count := 0
			for ok := range accepted {
				if ok {
					count++
				}
			}
			if count != 1 {
				sc.fail("%d of %d parallel Spends of one challenge succeeded, want 1", count, n)
			}
		},
	},
	{
		name:    "at its expiry",
		promise: "and so is one presented at or after its expiry",
		run: func(sc *scene) {
			c, expires := sc.issue()
			sc.at(expires)
			sc.spendRefused(c)
		},
	},
	{
		name:    "never minted",
		promise: "and one Issue never minted",
		run: func(sc *scene) {
			c := make([]byte, 32)
			_, _ = rand.Read(c)
			sc.spendRefused(c)
		},
	},
	{
		name:    "leaves other challenges",
		promise: "Spend accepts a challenge Issue minted, once, before it expires",
		run: func(sc *scene) {
			first, _ := sc.issue()
			second, _ := sc.issue()
			sc.spends(first)
			sc.spends(second)
		},
	},
}

func (sc *scene) fail(format string, args ...any) {
	sc.t.Helper()
	sc.t.Fatalf(format+"\n  promise: %s", append(args, sc.promise)...)
}

func (sc *scene) at(instant time.Time) {
	sc.t.Helper()
	if instant.Before(*sc.now) {
		sc.fail("clock cannot move back from %v to %v", *sc.now, instant)
	}
	*sc.now = instant
}

func (sc *scene) issue() ([]byte, time.Time) {
	sc.t.Helper()
	c, expires, err := sc.c.Issue(sc.t.Context())
	if err != nil {
		sc.fail("Issue: %v", err)
	}
	return c, expires
}

func (sc *scene) spends(c []byte) {
	sc.t.Helper()
	if err := sc.c.Spend(sc.t.Context(), c); err != nil {
		sc.fail("Spend: %v", err)
	}
}

func (sc *scene) spendRefused(c []byte) {
	sc.t.Helper()
	if err := sc.c.Spend(sc.t.Context(), c); err == nil {
		sc.fail("Spend succeeded; want it refused")
	}
}
