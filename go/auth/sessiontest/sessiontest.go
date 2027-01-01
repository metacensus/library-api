// Package sessiontest is the conformance suite for auth.Sessions and
// auth.AccountSessions: every implementation runs it to prove it honours their
// doc comments. The cases of AccountSessions' own method run only against a
// Sessions that is one.
//
//	func TestConformance(t *testing.T) {
//		sessiontest.Run(t, sessiontest.Harness{
//			Open: func(t *testing.T, now func() time.Time) auth.Sessions { return mySessions(t, now) },
//		})
//	}
//
// It asserts only what those comments promise: each case quotes its clause, and
// TestEveryPromiseIsQuoted fails on a quote go/auth does not contain. Where it is
// silent, the case is omitted and marked where it would sit.
//
// Time is the suite's: it starts at the wall clock and only moves forward, so
// expiry is tested without sleeping.
//
// Not covered, as not provokable through the interface: a backend failure.
package sessiontest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
)

type Harness struct {
	// Open returns the Sessions one case runs against, which must read the time
	// from now. It is called once per case, with that case's t; every call in a
	// Run gets the same now, so it may return a fresh Sessions or a shared one.
	Open func(t *testing.T, now func() time.Time) auth.Sessions
}

func (h Harness) validate() error {
	if h.Open == nil {
		return errors.New("sessiontest: Harness.Open is nil")
	}
	return nil
}

// Run fails t on any case whose promise h's Sessions breaks.
func Run(t *testing.T, h Harness) {
	t.Helper()
	if err := h.validate(); err != nil {
		t.Fatal(err)
	}
	// Whole seconds, so a backend storing coarser timestamps still lands every
	// instant a case steps to exactly.
	now := time.Now().UTC().Truncate(time.Second)
	for _, method := range sessionsMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range suite[method] {
				t.Run(c.name, func(t *testing.T) {
					s := h.Open(t, func() time.Time { return now })
					if _, ok := s.(auth.AccountSessions); c.account && !ok {
						t.Skip("runs only against an auth.AccountSessions; this one is not")
					}
					c.run(&scene{t: t, s: s, now: &now, promise: c.promise})
				})
			}
		})
	}
}

var suite = map[string][]sessionsCase{
	"Issue":        issueCases,
	"IssueWithKey": issueWithKeyCases,
	"Resolve":      resolveCases,
	"Refresh":      refreshCases,
	"RenewWithKey": renewWithKeyCases,
	"Revoke":       revokeCases,

	"RevokeCaller": revokeCallerCases,
}

// sessionsMethods is every method of auth.AccountSessions, auth.Sessions' among
// them.
func sessionsMethods() []string {
	iface := reflect.TypeFor[auth.AccountSessions]()
	out := make([]string, iface.NumMethod())
	for i := range out {
		out[i] = iface.Method(i).Name
	}
	return out
}
