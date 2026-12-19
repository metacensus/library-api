package contract_test

import (
	"bytes"
	"cmp"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/contract"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

var update = flag.Bool("update", false, "rebuild the generated testdata files (make seal-testdata, make registration-testdata)")

// testInstitutionKey is the key testdata/run's seal is made with: a fixed
// scalar, so the key id and public key in InstitutionKey.json stay the same
// whenever the sealed run is rebuilt. It signs nothing outside these tests.
func testInstitutionKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	d, err := hex.DecodeString("5f2c9a3e7b1d4c68a0e9f3b25d7c1a4e8b6f0d2c9e3a7b5148d6f0c2a9e1b374")
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), d)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// TestRunSeal_Update rebuilds Run-sealed.json and InstitutionKey.json from the
// other records in testdata/run, so a field added to a run record is a rebuild
// and not a hand edit. It runs only under -update.
func TestRunSeal_Update(t *testing.T) {
	if !*update {
		t.Skip("run with -update to rebuild the sealed run")
	}
	s := loadSealedRun(t)
	key := testInstitutionKey(t)
	at, err := time.Parse(time.RFC3339Nano, "2026-12-14T17:09:40.512344Z")
	if err != nil {
		t.Fatal(err)
	}
	seal, err := signing.Seal(key, "metacensus.test", s.set(t), at)
	if err != nil {
		t.Fatal(err)
	}
	sealed := proto.Clone(s.run).(*v1.Run)
	sealed.Seal = seal
	keyID, err := signing.KeyID(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := signing.EncodePublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]proto.Message{
		"Run-sealed":     sealed,
		"InstitutionKey": &v1.InstitutionKey{KeyId: keyID, PublicKey: pub},
	} {
		raw, err := contract.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var compact, out bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
			t.Fatal(err)
		}
		out.WriteByte('\n')
		if err := os.WriteFile("testdata/run/"+name+".json", out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// sealedRun is testdata/run's records and the seal its Run-sealed.json holds
// over them, with the key InstitutionKey.json names.
type sealedRun struct {
	run       *v1.Run
	result    *v1.Result
	vocab     *v1.Vocabulary
	paperSet  *v1.ReviewSet
	runWide   *v1.ReviewSet
	judgment  *v1.Judgment
	key       *v1.InstitutionKey
	sealedRun *v1.Run
}

func loadSealedRun(t *testing.T) *sealedRun {
	t.Helper()
	load := func(name string, m proto.Message) {
		t.Helper()
		b, err := os.ReadFile("testdata/run/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if err := contract.Unmarshal(b, m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	s := &sealedRun{
		run: new(v1.Run), result: new(v1.Result), vocab: new(v1.Vocabulary),
		paperSet: new(v1.ReviewSet), runWide: new(v1.ReviewSet), judgment: new(v1.Judgment),
		key: new(v1.InstitutionKey), sealedRun: new(v1.Run),
	}
	load("Run", s.run)
	load("Result", s.result)
	load("Vocabulary", s.vocab)
	load("ReviewSet", s.paperSet)
	load("ReviewSet-run-wide", s.runWide)
	load("Judgment", s.judgment)
	load("InstitutionKey", s.key)
	load("Run-sealed", s.sealedRun)
	return s
}

func (s *sealedRun) set(t *testing.T) *v1.SealSet {
	t.Helper()
	set, err := store.RunSealSet(s.run, []*v1.Result{s.result}, []*v1.Vocabulary{s.vocab}, []*v1.ReviewSet{s.paperSet, s.runWide})
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// The sealed run in testdata verifies under the institution's key, commits to
// the other testdata records and to no judgment, and is the unsealed run with
// its seal set.
func TestRunSeal_VerifiesTestdata(t *testing.T) {
	s := loadSealedRun(t)
	seal := s.sealedRun.GetSeal()

	pub, err := signing.DecodePublicKey(s.key.GetPublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if err := signing.VerifyUser(pub, seal.GetContent(), seal.GetInterpretation(), seal.GetInstitutionalSignature(), signing.SealPolicy()); err != nil {
		t.Fatalf("the sealed run's seal does not verify: %v", err)
	}
	if got := seal.GetInstitutionalSignature().GetKeyId(); got != s.key.GetKeyId() {
		t.Errorf("seal key_id = %q, want the institution key's %q", got, s.key.GetKeyId())
	}

	want := s.set(t)
	if !proto.Equal(seal.GetContent(), want) {
		t.Errorf("the seal commits to %v, want the testdata's records %v", seal.GetContent(), want)
	}
	entries := seal.GetContent().GetEntries()
	if !slices.IsSortedFunc(entries[1:], func(a, b *v1.SealSet_Entry) int {
		if c := cmp.Compare(a.GetContentType(), b.GetContentType()); c != 0 {
			return c
		}
		return cmp.Compare(a.GetId(), b.GetId())
	}) {
		t.Errorf("the seal's entries after the run are not ordered by content_type and id: %v", entries[1:])
	}
	if head := entries[0]; head.GetContentType() != "metacensus.v1.Run" || head.GetId() != s.run.GetId() {
		t.Errorf("the seal's first entry is %v, want the run", head)
	}
	for _, e := range seal.GetContent().GetEntries() {
		if e.GetId() == s.judgment.GetId() {
			t.Errorf("the seal commits to the judgment %s, which is outside it", e.GetId())
		}
	}

	unsealed := proto.Clone(s.sealedRun).(*v1.Run)
	unsealed.Seal = nil
	if !proto.Equal(unsealed, s.run) {
		t.Errorf("Run-sealed.json is %v without its seal, want Run.json's run", unsealed)
	}
}

// One changed record no longer matches its entry, and a changed entry or
// content no longer verifies.
func TestRunSeal_ChangedRecord(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*sealedRun)
		record func(*sealedRun) proto.Message
		id     func(*sealedRun) string
	}{
		{
			name:   "error - the run",
			change: func(s *sealedRun) { s.run.Name = "another-name" },
			record: func(s *sealedRun) proto.Message { return s.run },
			id:     func(s *sealedRun) string { return s.run.GetId() },
		},
		{
			name:   "error - a result",
			change: func(s *sealedRun) { s.result.SchemaVersion = "s002" },
			record: func(s *sealedRun) proto.Message { return s.result },
			id:     func(s *sealedRun) string { return s.result.GetId() },
		},
		{
			name:   "error - a vocabulary",
			change: func(s *sealedRun) { s.vocab.Version = "v002" },
			record: func(s *sealedRun) proto.Message { return s.vocab },
			id:     func(s *sealedRun) string { return s.vocab.GetId() },
		},
		{
			name:   "error - a paper's review set",
			change: func(s *sealedRun) { s.paperSet.ReviewItems[0].Summary = "another summary" },
			record: func(s *sealedRun) proto.Message { return s.paperSet },
			id:     func(s *sealedRun) string { return s.paperSet.GetId() },
		},
		{
			name:   "error - the run-wide review set",
			change: func(s *sealedRun) { s.runWide.ReviewItems[0].Summary = "another summary" },
			record: func(s *sealedRun) proto.Message { return s.runWide },
			id:     func(s *sealedRun) string { return s.runWide.GetId() },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := loadSealedRun(t)
			entry := func(id string) string {
				for _, e := range s.sealedRun.GetSeal().GetContent().GetEntries() {
					if e.GetId() == id {
						return e.GetSha256()
					}
				}
				t.Fatalf("no entry for %s", id)
				return ""
			}
			held, err := signing.Leaf(tt.record(s))
			if err != nil {
				t.Fatal(err)
			}
			if held != entry(tt.id(s)) {
				t.Fatalf("the unchanged record's leaf %s is not its entry %s", held, entry(tt.id(s)))
			}
			tt.change(s)
			changed, err := signing.Leaf(tt.record(s))
			if err != nil {
				t.Fatal(err)
			}
			if changed == entry(tt.id(s)) {
				t.Errorf("the changed record's leaf still matches its entry")
			}
			if err := store.CheckSeal(s.sealedRun.GetSeal(), s.run, []*v1.Result{s.result}, []*v1.Vocabulary{s.vocab}, []*v1.ReviewSet{s.paperSet, s.runWide}); err == nil {
				t.Errorf("CheckSeal accepts the seal over the changed record")
			}
		})
	}

	t.Run("error - an entry's digest", func(t *testing.T) {
		s := loadSealedRun(t)
		seal := s.sealedRun.GetSeal()
		seal.GetContent().GetEntries()[1].Sha256 = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
		pub, err := signing.DecodePublicKey(s.key.GetPublicKey())
		if err != nil {
			t.Fatal(err)
		}
		if err := signing.VerifyUser(pub, seal.GetContent(), seal.GetInterpretation(), seal.GetInstitutionalSignature(), signing.SealPolicy()); err == nil {
			t.Error("a seal with a changed entry verifies")
		}
	})

	t.Run("success - the seal does not change the run's leaf", func(t *testing.T) {
		s := loadSealedRun(t)
		bare, err := signing.Leaf(s.run)
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := signing.Leaf(s.sealedRun)
		if err != nil {
			t.Fatal(err)
		}
		if bare != sealed {
			t.Errorf("the run's leaf is %s with its seal and %s without", sealed, bare)
		}
	})
}
