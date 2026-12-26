// Package verificationtest is the conformance suite for auth.Verifications:
// every implementation runs it to prove it honours the Verifications doc
// comment.
//
//	func TestConformance(t *testing.T) {
//		verificationtest.Run(t, verificationtest.Harness{
//			Open: func(t *testing.T, now func() time.Time) auth.Verifications { return myVerifications(t, now) },
//		})
//	}
//
// It asserts only what that comment promises: each case quotes its clause, and
// TestEveryPromiseIsQuoted fails on a quote go/auth does not contain. Each case
// starts its own account, so a shared Verifications serves.
//
// Time is the suite's: it starts at the wall clock and only moves forward, so
// expiry and the limits are tested without sleeping.
//
// Not covered, as not provokable through the interface: a backend failure, and
// that only a code's hash is kept.
package verificationtest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
)

type Harness struct {
	// Open returns the Verifications one case runs against, which must read
	// the time from now. It is called once per case, with that case's t; every
	// call in a Run gets the same now, so it may return a fresh Verifications
	// or a shared one.
	Open func(t *testing.T, now func() time.Time) auth.Verifications
}

func (h Harness) validate() error {
	if h.Open == nil {
		return errors.New("verificationtest: Harness.Open is nil")
	}
	return nil
}

// Run fails t on any case whose promise h's Verifications breaks.
func Run(t *testing.T, h Harness) {
	t.Helper()
	if err := h.validate(); err != nil {
		t.Fatal(err)
	}
	// Whole seconds, so a backend storing coarser timestamps still lands every
	// instant a case steps to exactly.
	now := time.Now().UTC().Truncate(time.Second)
	for _, method := range verificationsMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range suite[method] {
				t.Run(c.name, func(t *testing.T) {
					c.run(&scene{
						t:       t,
						v:       h.Open(t, func() time.Time { return now }),
						now:     &now,
						user:    "user:" + t.Name(),
						promise: c.promise,
					})
				})
			}
		})
	}
}

var suite = map[string][]verificationsCase{
	"Start":   startCases,
	"Issue":   issueCases,
	"Confirm": confirmCases,
	"Status":  statusCases,
}

func verificationsMethods() []string {
	iface := reflect.TypeFor[auth.Verifications]()
	out := make([]string, iface.NumMethod())
	for i := range out {
		out[i] = iface.Method(i).Name
	}
	return out
}
