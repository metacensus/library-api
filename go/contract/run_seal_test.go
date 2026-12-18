package contract_test

import (
	"os"
	"testing"

	"github.com/metacensus/library-api/go/contract"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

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
	if head := seal.GetContent().GetEntries()[0]; head.GetContentType() != "metacensus.v1.Run" || head.GetId() != s.run.GetId() {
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
