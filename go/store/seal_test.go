package store_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
)

func TestCheckSeal(t *testing.T) {
	run := &v1.Run{Id: "run:a", Name: "r"}
	result := &v1.Result{Id: "result:a", RunId: run.GetId()}
	set := &v1.ReviewSet{Id: "review-set:a", RunId: run.GetId()}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sealOf := func(t *testing.T, edit func(*v1.SealSet)) *v1.Seal {
		t.Helper()
		content, err := store.RunSealSet(run, []*v1.Result{result}, nil, []*v1.ReviewSet{set})
		if err != nil {
			t.Fatal(err)
		}
		if edit != nil {
			edit(content)
		}
		seal, err := signing.Seal(key, "example.test", content, time.Unix(1700000000, 0))
		if err != nil {
			t.Fatal(err)
		}
		return seal
	}
	for _, tt := range []struct {
		name  string
		seal  func(*testing.T) *v1.Seal
		ok    bool
		names string // what the error says of the record that breaks the seal
	}{
		{name: "success - exactly the run's records", seal: func(t *testing.T) *v1.Seal { return sealOf(t, nil) }, ok: true},
		{name: "error - no seal", seal: func(*testing.T) *v1.Seal { return nil }},
		{name: "error - a record left out", seal: func(t *testing.T) *v1.Seal {
			return sealOf(t, func(c *v1.SealSet) { c.Entries = c.Entries[:len(c.Entries)-1] })
		}, names: "review-set:a has no entry"},
		{name: "error - a record's digest changed", seal: func(t *testing.T) *v1.Seal {
			return sealOf(t, func(c *v1.SealSet) { c.Entries[1].Sha256 = "sha256:0" })
		}, names: "result:a no longer matches its entry"},
		{name: "error - an entry for no record", seal: func(t *testing.T) *v1.Seal {
			return sealOf(t, func(c *v1.SealSet) {
				c.Entries = append(c.Entries, &v1.SealSet_Entry{ContentType: "metacensus.v1.Result", Id: "result:b", Sha256: "sha256:0"})
			})
		}, names: "the entry for result:b names no record the run holds"},
		{name: "error - another spec", seal: func(t *testing.T) *v1.Seal {
			s := sealOf(t, nil)
			s.Interpretation.Spec = "metacensus.sig/0"
			return s
		}},
		{name: "error - another content type", seal: func(t *testing.T) *v1.Seal {
			s := sealOf(t, nil)
			s.Interpretation.ContentType = "metacensus.v1.Run"
			return s
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := store.CheckSeal(tt.seal(t), run, []*v1.Result{result}, nil, []*v1.ReviewSet{set})
			switch {
			case tt.ok && err != nil:
				t.Errorf("CheckSeal = %v, want nil", err)
			case !tt.ok && !errors.Is(err, store.InvalidContent):
				t.Errorf("CheckSeal = %v, want InvalidContent", err)
			case !tt.ok && !strings.Contains(err.Error(), tt.names):
				t.Errorf("CheckSeal = %v, want it to say %q", err, tt.names)
			}
		})
	}
}
