// Package challengetest is the conformance suite for auth.Challenges: every
// implementation runs it to prove it honours the Challenges doc comment.
//
//	func TestConformance(t *testing.T) {
//		challengetest.Run(t, challengetest.Harness{
//			Open: func(t *testing.T, now func() time.Time) auth.Challenges { return myChallenges(t, now) },
//		})
//	}
//
// It asserts only what that comment promises: each case quotes its clause, and
// TestEveryPromiseIsQuoted fails on a quote go/auth does not contain.
//
// Time is the suite's: it starts at the wall clock and only moves forward, so
// expiry is tested without sleeping.
//
// Not covered, as not provokable through the interface: a backend failure.
package challengetest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
)

type Harness struct {
	// Open returns the Challenges one case runs against, which must read the
	// time from now. It is called once per case, with that case's t; every
	// call in a Run gets the same now, so it may return a fresh Challenges or
	// a shared one.
	Open func(t *testing.T, now func() time.Time) auth.Challenges
}

func (h Harness) validate() error {
	if h.Open == nil {
		return errors.New("challengetest: Harness.Open is nil")
	}
	return nil
}

// Run fails t on any case whose promise h's Challenges breaks.
func Run(t *testing.T, h Harness) {
	t.Helper()
	if err := h.validate(); err != nil {
		t.Fatal(err)
	}
	// Whole seconds, so a backend storing coarser timestamps still lands every
	// instant a case steps to exactly.
	now := time.Now().UTC().Truncate(time.Second)
	for _, method := range challengesMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range suite[method] {
				t.Run(c.name, func(t *testing.T) {
					c.run(&scene{
						t:       t,
						c:       h.Open(t, func() time.Time { return now }),
						now:     &now,
						promise: c.promise,
					})
				})
			}
		})
	}
}

var suite = map[string][]challengesCase{
	"Issue": issueCases,
	"Spend": spendCases,
}

func challengesMethods() []string {
	iface := reflect.TypeFor[auth.Challenges]()
	out := make([]string, iface.NumMethod())
	for i := range out {
		out[i] = iface.Method(i).Name
	}
	return out
}
