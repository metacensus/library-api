package store_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/metacensus/library-api/go/store"
)

// A bare Kind is an error, and a wrapped one still answers errors.Is for both
// its Kind and its cause — this is what lets the server switch on KindOf while
// the logs keep the backend reason.
func TestErrorCarriesKindAndCause(t *testing.T) {
	cause := errors.New("pq: duplicate key value violates unique constraint")
	err := store.Errf(store.AlreadyExists, "CreateAccount", cause)

	if !errors.Is(err, store.AlreadyExists) {
		t.Errorf("errors.Is(err, AlreadyExists) = false; want true")
	}
	if errors.Is(err, store.NotFound) {
		t.Errorf("errors.Is(err, NotFound) = true; want false")
	}
	if !errors.Is(err, cause) {
		t.Errorf("the backend cause did not survive wrapping")
	}
	if got := store.KindOf(err); got != store.AlreadyExists {
		t.Errorf("KindOf = %q; want %q", got, store.AlreadyExists)
	}
}

// A backend may also return a bare Kind, and KindOf must read it.
func TestKindOfBareKind(t *testing.T) {
	if got := store.KindOf(store.NotFound); got != store.NotFound {
		t.Errorf("KindOf(NotFound) = %q; want %q", got, store.NotFound)
	}
	if got := store.KindOf(fmt.Errorf("wrapped: %w", store.Unavailable)); got != store.Unavailable {
		t.Errorf("KindOf(wrapped Unavailable) = %q; want %q", got, store.Unavailable)
	}
}

// An error with no Kind reports the empty Kind, the server's signal to answer
// 500 rather than guess.
func TestKindOfUnclassified(t *testing.T) {
	if got := store.KindOf(errors.New("something else")); got != "" {
		t.Errorf("KindOf(plain error) = %q; want \"\"", got)
	}
	if got := store.KindOf(nil); got != "" {
		t.Errorf("KindOf(nil) = %q; want \"\"", got)
	}
}

// Wrap passes a classified error through, then asks the backend's table, then
// applies the shared rules, and wraps what is left with no Kind.
func TestWrap(t *testing.T) {
	driverDup := errors.New("driver: duplicate key")
	driverOther := errors.New("driver: something else")
	classify := func(err error) store.Kind {
		if errors.Is(err, driverDup) {
			return store.AlreadyExists
		}
		return ""
	}
	alreadyWrapped := store.Errf(store.NotFound, "Earlier", nil)
	netErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}

	tests := []struct {
		name     string
		err      error
		classify func(error) store.Kind
		wantKind store.Kind
		wantSame bool // the error passes through as it is
	}{
		{name: "nil is nil", err: nil, classify: classify},
		{name: "a bare Kind passes through", err: store.StaleRevision, classify: classify, wantKind: store.StaleRevision, wantSame: true},
		{name: "an *Error passes through", err: alreadyWrapped, classify: classify, wantKind: store.NotFound, wantSame: true},
		{name: "a wrapped Kind passes through", err: fmt.Errorf("tx: %w", store.Finished), classify: classify, wantKind: store.Finished, wantSame: true},
		{name: "the backend's table names a Kind", err: fmt.Errorf("exec: %w", driverDup), classify: classify, wantKind: store.AlreadyExists},
		{name: "the backend's table runs before the shared rules", err: context.Canceled, classify: func(error) store.Kind { return store.InvalidContent }, wantKind: store.InvalidContent},
		{name: "context cancelled is Unavailable", err: fmt.Errorf("query: %w", context.Canceled), classify: classify, wantKind: store.Unavailable},
		{name: "deadline exceeded is Unavailable", err: context.DeadlineExceeded, classify: classify, wantKind: store.Unavailable},
		{name: "a *net.OpError is Unavailable", err: fmt.Errorf("conn: %w", netErr), classify: classify, wantKind: store.Unavailable},
		{name: "a net.Error that timed out is Unavailable", err: &net.DNSError{Err: "i/o timeout", Name: "db", IsTimeout: true}, classify: classify, wantKind: store.Unavailable},
		{name: "a *net.AddrError carries no Kind", err: &net.AddrError{Err: "missing port", Addr: "db"}, classify: classify, wantKind: ""},
		{name: "a *net.ParseError carries no Kind", err: &net.ParseError{Type: "IP address", Text: "db"}, classify: classify, wantKind: ""},
		{name: "EOF is Unavailable", err: io.EOF, classify: classify, wantKind: store.Unavailable},
		{name: "unexpected EOF is Unavailable", err: io.ErrUnexpectedEOF, classify: classify, wantKind: store.Unavailable},
		{name: "a nil table applies the shared rules", err: io.EOF, classify: nil, wantKind: store.Unavailable},
		{name: "anything left carries no Kind", err: driverOther, classify: classify, wantKind: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := store.Wrap("CreateProp", tt.err, tt.classify)
			if tt.err == nil {
				if got != nil {
					t.Fatalf("Wrap(nil) = %v; want nil", got)
				}
				return
			}
			if tt.wantSame && got != tt.err {
				t.Errorf("Wrap = %v; want the error as it is", got)
			}
			if k := store.KindOf(got); k != tt.wantKind {
				t.Errorf("KindOf(Wrap) = %q; want %q", k, tt.wantKind)
			}
			if !errors.Is(got, tt.err) {
				t.Errorf("the cause did not survive Wrap")
			}
			if !tt.wantSame && !strings.Contains(got.Error(), "CreateProp") {
				t.Errorf("Wrap = %q; want it to name the op", got)
			}
		})
	}
}
