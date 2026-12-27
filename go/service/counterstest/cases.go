package counterstest

import (
	"crypto/rand"
	"sync"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/service"
)

type countersCase struct {
	name    string
	promise string
	run     func(*scene)
}

type scene struct {
	t       *testing.T
	c       service.Counters
	now     *time.Time
	promise string
}

// threeAMinute is the rate most cases count at.
var threeAMinute = service.Rate{Max: 3, Window: time.Minute}

var takeCases = []countersCase{
	{
		name:    "allows Max hits",
		promise: "Take counts a hit on key and allows it while key has had fewer than r.Max hits in its window",
		run: func(sc *scene) {
			key := sc.key()
			for range threeAMinute.Max {
				sc.allowed(key, threeAMinute)
			}
		},
	},
	{
		name:    "allows Max among parallel hits",
		promise: "Take counts a hit on key and allows it while key has had fewer than r.Max hits in its window",
		run: func(sc *scene) {
			key := sc.key()
			const n = 16
			allowed := make(chan bool, n)
			var wg sync.WaitGroup
			for range n {
				wg.Go(func() {
					ok, _, err := sc.c.Take(sc.t.Context(), key, threeAMinute)
					allowed <- ok && err == nil
				})
			}
			wg.Wait()
			close(allowed)
			count := 0
			for ok := range allowed {
				if ok {
					count++
				}
			}
			if count != threeAMinute.Max {
				sc.fail("%d of %d parallel hits allowed, want %d", count, n, threeAMinute.Max)
			}
		},
	},
	{
		name:    "refuses past Max until the window ends",
		promise: "Once key has r.Max hits, Take refuses every further hit until its window ends, counting none, with retryAfter the time from now to that end.",
		run: func(sc *scene) {
			key := sc.key()
			opened := *sc.now
			for range threeAMinute.Max {
				sc.allowed(key, threeAMinute)
			}
			sc.at(opened.Add(20 * time.Second))
			sc.refused(key, threeAMinute, 40*time.Second)
			sc.at(opened.Add(threeAMinute.Window - time.Second))
			sc.refused(key, threeAMinute, time.Second)
		},
	},
	{
		name:    "a refused hit counts none",
		promise: "Once key has r.Max hits, Take refuses every further hit until its window ends, counting none",
		run: func(sc *scene) {
			key := sc.key()
			opened := *sc.now
			for range threeAMinute.Max {
				sc.allowed(key, threeAMinute)
			}
			sc.refused(key, threeAMinute, threeAMinute.Window)
			sc.at(opened.Add(threeAMinute.Window))
			for range threeAMinute.Max {
				sc.allowed(key, threeAMinute)
			}
		},
	},
	{
		name:    "the window runs from the first hit",
		promise: "A key's first hit opens its window, r.Window long from that instant, and a hit at or after the window's end opens a new one.",
		run: func(sc *scene) {
			key := sc.key()
			opened := *sc.now
			sc.allowed(key, threeAMinute)
			sc.at(opened.Add(30 * time.Second))
			sc.allowed(key, threeAMinute)
			sc.allowed(key, threeAMinute)
			sc.refused(key, threeAMinute, 30*time.Second)
			sc.at(opened.Add(threeAMinute.Window))
			sc.allowed(key, threeAMinute)
			sc.at(opened.Add(threeAMinute.Window + 30*time.Second))
			sc.allowed(key, threeAMinute)
			sc.allowed(key, threeAMinute)
			sc.refused(key, threeAMinute, 30*time.Second)
		},
	},
	{
		name:    "keys apart",
		promise: "Keys are counted apart.",
		run: func(sc *scene) {
			first, second := sc.key(), sc.key()
			for range threeAMinute.Max {
				sc.allowed(first, threeAMinute)
			}
			sc.allowed(second, threeAMinute)
		},
	},
}

var giveCases = []countersCase{
	{
		name:    "returns a hit",
		promise: "Give returns one hit Take counted on key while its window is live.",
		run: func(sc *scene) {
			key := sc.key()
			for range threeAMinute.Max {
				sc.allowed(key, threeAMinute)
			}
			sc.give(key)
			sc.allowed(key, threeAMinute)
			sc.refused(key, threeAMinute, threeAMinute.Window)
		},
	},
	{
		name:    "a key with no hits",
		promise: "A key with no hits, or whose window has ended, is left as it is.",
		run: func(sc *scene) {
			key := sc.key()
			sc.give(key)
			sc.allowed(key, threeAMinute)
			sc.give(key)
			sc.give(key)
			for range threeAMinute.Max {
				sc.allowed(key, threeAMinute)
			}
			sc.refused(key, threeAMinute, threeAMinute.Window)
		},
	},
	{
		name:    "a key whose window has ended",
		promise: "A key with no hits, or whose window has ended, is left as it is.",
		run: func(sc *scene) {
			key := sc.key()
			opened := *sc.now
			for range threeAMinute.Max {
				sc.allowed(key, threeAMinute)
			}
			sc.at(opened.Add(threeAMinute.Window))
			sc.give(key)
			for range threeAMinute.Max {
				sc.allowed(key, threeAMinute)
			}
			sc.refused(key, threeAMinute, threeAMinute.Window)
		},
	},
}

func (sc *scene) key() string { return "counterstest-" + rand.Text() }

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

func (sc *scene) allowed(key string, r service.Rate) {
	sc.t.Helper()
	ok, retry, err := sc.c.Take(sc.t.Context(), key, r)
	if err != nil || !ok {
		sc.fail("Take = %v, %v, %v; want allowed", ok, retry, err)
	}
}

func (sc *scene) refused(key string, r service.Rate, retryAfter time.Duration) {
	sc.t.Helper()
	ok, retry, err := sc.c.Take(sc.t.Context(), key, r)
	if err != nil || ok || retry != retryAfter {
		sc.fail("Take = %v, %v, %v; want refused, retry after %v", ok, retry, err, retryAfter)
	}
}

func (sc *scene) give(key string) {
	sc.t.Helper()
	if err := sc.c.Give(sc.t.Context(), key); err != nil {
		sc.fail("Give: %v", err)
	}
}
