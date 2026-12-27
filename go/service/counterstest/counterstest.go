// Package counterstest is the conformance suite for service.Counters: every
// implementation runs it to prove it honours the Counters doc comment.
//
//	func TestConformance(t *testing.T) {
//		counterstest.Run(t, counterstest.Harness{
//			Open: func(t *testing.T, now func() time.Time) service.Counters { return myCounters(t, now) },
//		})
//	}
//
// It asserts only what that comment promises: each case quotes its clause, and
// TestEveryPromiseIsQuoted fails on a quote go/service does not contain.
//
// Time is the suite's: it starts at the wall clock and only moves forward, so
// windows are tested without sleeping. Each case counts under keys of its own.
//
// Not covered, as not provokable through the interface: a backend failure.
package counterstest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/service"
)

type Harness struct {
	// Open returns the Counters one case runs against, which must read the
	// time from now. It is called once per case, with that case's t; every
	// call in a Run gets the same now, so it may return a fresh Counters or a
	// shared one.
	Open func(t *testing.T, now func() time.Time) service.Counters
}

func (h Harness) validate() error {
	if h.Open == nil {
		return errors.New("counterstest: Harness.Open is nil")
	}
	return nil
}

// Run fails t on any case whose promise h's Counters breaks.
func Run(t *testing.T, h Harness) {
	t.Helper()
	if err := h.validate(); err != nil {
		t.Fatal(err)
	}
	// Whole seconds, so a backend storing coarser instants still lands every
	// instant a case steps to exactly.
	now := time.Now().UTC().Truncate(time.Second)
	for _, method := range countersMethods() {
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

var suite = map[string][]countersCase{
	"Take": takeCases,
	"Give": giveCases,
}

func countersMethods() []string {
	iface := reflect.TypeFor[service.Counters]()
	out := make([]string, iface.NumMethod())
	for i := range out {
		out[i] = iface.Method(i).Name
	}
	return out
}
