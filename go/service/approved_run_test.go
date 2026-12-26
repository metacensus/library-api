package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"net/http"
	"strings"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func approvedPath(r *runRig, runID, query string) string {
	return runPath(r.topicID, runID, "/approved-run"+query)
}

// confirmedAct is a person's Confirmed act.
func confirmedAct(userID string) *v1.Provenance {
	return &v1.Provenance{Producer: &v1.Producer{UserId: userID}, Act: v1.Provenance_Confirmed, Time: timestamppb.New(testNow)}
}

// producedAct is a model's Produced act for a person.
func producedAct(userID string) *v1.Provenance {
	return &v1.Provenance{
		Producer: &v1.Producer{UserId: userID, Model: &v1.Model{Provider: "anthropic", Name: "m"}},
		Act:      v1.Provenance_Produced, Time: timestamppb.New(testNow),
	}
}

func removal(paperID, why string, acts ...*v1.Provenance) *v1.ApprovedRun_Removal {
	return &v1.ApprovedRun_Removal{PaperId: paperID, Why: why, Acts: acts}
}

func (r *runRig) approve(c *client, runID string, expected uint32, removed ...*v1.ApprovedRun_Removal) *v1.ApprovedRunUpdateRequest {
	return &v1.ApprovedRunUpdateRequest{TopicId: r.topicID, RunId: runID, ExpectedRevision: expected, Removed: removed}
}

// TestApprovedRunJourney: a run with none saved reads at revision 0; ada saves
// the first, bob the second, which carries ada's removal as it stands; each
// revision reads back.
func TestApprovedRunJourney(t *testing.T) {
	r := recording(t)
	run := r.recorded(t, true)

	var none v1.ApprovedRun
	decode(t, r.bob.do("GET", approvedPath(r, run.GetId(), ""), nil), &none)
	if want := (&v1.ApprovedRun{TopicId: r.topicID, RunId: run.GetId()}); !proto.Equal(&none, want) {
		t.Fatalf("GetApprovedRun with none saved = %v, want %v", &none, want)
	}

	adas := removal(r.papers[0], "A different population.", confirmedAct(r.ada.self()))
	var first v1.ApprovedRun
	decode(t, r.ada.do("POST", approvedPath(r, run.GetId(), ""), r.approve(r.ada, run.GetId(), 0, adas)), &first)
	if first.GetRevision() != 1 || first.GetUserId() != r.ada.self() || first.GetTopicId() != r.topicID || first.GetRunId() != run.GetId() ||
		first.GetRecorded() == nil || len(first.GetRemoved()) != 1 {
		t.Fatalf("first = %v", &first)
	}

	var second v1.ApprovedRun
	decode(t, r.bob.do("POST", approvedPath(r, run.GetId(), ""), r.approve(r.bob, run.GetId(), 1, adas)), &second)
	if second.GetRevision() != 2 || second.GetUserId() != r.bobID || !proto.Equal(second.GetRemoved()[0], adas) {
		t.Fatalf("second = %v, want revision 2 by bob carrying ada's removal as it stands", &second)
	}

	for _, tt := range []struct {
		name  string
		query string
		want  *v1.ApprovedRun
	}{
		{"success - the latest", "", &second},
		{"success - the latest, named", "?revision=2", &second},
		{"success - an earlier revision", "?revision=1", &first},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got v1.ApprovedRun
			decode(t, r.ada.do("GET", approvedPath(r, run.GetId(), tt.query), nil), &got)
			if !proto.Equal(&got, tt.want) {
				t.Errorf("GetApprovedRun%s = %v, want %v", tt.query, &got, tt.want)
			}
		})
	}

	var cleared v1.ApprovedRun
	decode(t, r.ada.do("POST", approvedPath(r, run.GetId(), ""), r.approve(r.ada, run.GetId(), 2)), &cleared)
	if cleared.GetRevision() != 3 || len(cleared.GetRemoved()) != 0 {
		t.Errorf("a save with no removals = %v, want revision 3 approving every paper", &cleared)
	}
}

func TestGetApprovedRunRefuses(t *testing.T) {
	r := recording(t)
	run := r.recorded(t, true)
	decode(t, r.ada.do("POST", approvedPath(r, run.GetId(), ""), r.approve(r.ada, run.GetId(), 0,
		removal(r.papers[0], "A different population.", confirmedAct(r.ada.self())))), &v1.ApprovedRun{})
	for _, tt := range []struct {
		name string
		c    *client
		path string
		want int
		code string
	}{
		{"error - a revision the run does not hold", r.bob, approvedPath(r, run.GetId(), "?revision=2"), http.StatusNotFound, "not_found"},
		{"error - an unknown run", r.bob, approvedPath(r, store.NewID(store.RunID), ""), http.StatusNotFound, "not_found"},
		{"error - a non-member", r.cat, approvedPath(r, run.GetId(), ""), http.StatusForbidden, "not_member"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := tt.c.do("GET", tt.path, nil)
			if rec.Code != tt.want || errorCode(t, rec) != tt.code {
				t.Errorf("GET = %d %q, want %d %q", rec.Code, errorCode(t, rec), tt.want, tt.code)
			}
		})
	}
}

// An unfinished run reads at revision 0, and takes no version.
func TestApprovedRunOfAnUnfinishedRun(t *testing.T) {
	r := recording(t)
	run := r.recorded(t, false)
	var none v1.ApprovedRun
	decode(t, r.bob.do("GET", approvedPath(r, run.GetId(), ""), nil), &none)
	if none.GetRevision() != 0 {
		t.Errorf("GetApprovedRun of an unfinished run = %v, want revision 0", &none)
	}
	rec := r.bob.do("POST", approvedPath(r, run.GetId(), ""), r.approve(r.bob, run.GetId(), 0))
	if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "incomplete" {
		t.Errorf("UpdateApprovedRun of an unfinished run = %d %q, want 422 incomplete", rec.Code, errorCode(t, rec))
	}
}

func TestUpdateApprovedRun(t *testing.T) {
	type rigged = func(r *runRig, runID string) (*client, *v1.ApprovedRunUpdateRequest)
	// by is bob's request, over ada's removal of the first paper held as the
	// first revision.
	by := func(expected uint32, removed func(r *runRig) []*v1.ApprovedRun_Removal) rigged {
		return func(r *runRig, runID string) (*client, *v1.ApprovedRunUpdateRequest) {
			return r.bob, r.approve(r.bob, runID, expected, removed(r)...)
		}
	}
	bobs := func(edit func(r *runRig, rm *v1.ApprovedRun_Removal)) func(r *runRig) []*v1.ApprovedRun_Removal {
		return func(r *runRig) []*v1.ApprovedRun_Removal {
			rm := removal(r.papers[0], "Not the question.", confirmedAct(r.bobID))
			if edit != nil {
				edit(r, rm)
			}
			return []*v1.ApprovedRun_Removal{rm}
		}
	}
	adas := func(edit func(rm *v1.ApprovedRun_Removal)) func(r *runRig) []*v1.ApprovedRun_Removal {
		return func(r *runRig) []*v1.ApprovedRun_Removal {
			rm := removal(r.papers[0], "A different population.", confirmedAct(r.ada.self()))
			if edit != nil {
				edit(rm)
			}
			return []*v1.ApprovedRun_Removal{rm}
		}
	}

	for _, tt := range []struct {
		name  string
		saved bool // ada has saved her removal of the first paper as revision 1
		open  bool // the run is unfinished
		do    rigged
		want  int
		code  string
	}{
		{name: "success - a removal Confirmed by the caller", do: by(0, bobs(nil)), want: http.StatusOK},
		{name: "success - a removal Produced for the caller, then Confirmed", do: by(0, bobs(func(r *runRig, rm *v1.ApprovedRun_Removal) {
			rm.Acts = []*v1.Provenance{producedAct(r.bobID), confirmedAct(r.bobID)}
		})), want: http.StatusOK},
		{name: "success - another member's removal as it stands", saved: true, do: by(1, adas(nil)), want: http.StatusOK},
		{name: "success - none, approving every paper", saved: true, do: by(1, func(*runRig) []*v1.ApprovedRun_Removal { return nil }), want: http.StatusOK},

		{name: "error - a non-member", do: func(r *runRig, runID string) (*client, *v1.ApprovedRunUpdateRequest) {
			return r.cat, r.approve(r.cat, runID, 0)
		}, want: http.StatusForbidden, code: "not_member"},
		{name: "error - a paper twice", do: by(0, func(r *runRig) []*v1.ApprovedRun_Removal {
			return append(bobs(nil)(r), bobs(nil)(r)...)
		}), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - no reason", do: by(0, bobs(func(_ *runRig, rm *v1.ApprovedRun_Removal) { rm.Why = " " })), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - no acts", do: by(0, bobs(func(_ *runRig, rm *v1.ApprovedRun_Removal) { rm.Acts = nil })), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - a Produced act alone", do: by(0, bobs(func(r *runRig, rm *v1.ApprovedRun_Removal) { rm.Acts = []*v1.Provenance{producedAct(r.bobID)} })), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - Confirmed, then Produced", do: by(0, bobs(func(r *runRig, rm *v1.ApprovedRun_Removal) {
			rm.Acts = []*v1.Provenance{confirmedAct(r.bobID), producedAct(r.bobID)}
		})), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - a Produced act by another user", do: by(0, bobs(func(r *runRig, rm *v1.ApprovedRun_Removal) {
			rm.Acts = []*v1.Provenance{producedAct(r.ada.self()), confirmedAct(r.bobID)}
		})), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - a Produced act naming a run", do: by(0, bobs(func(r *runRig, rm *v1.ApprovedRun_Removal) {
			produced := producedAct(r.bobID)
			produced.Producer.RunId = store.NewID(store.RunID)
			rm.Acts = []*v1.Provenance{produced, confirmedAct(r.bobID)}
		})), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - a Corrected act", do: by(0, bobs(func(_ *runRig, rm *v1.ApprovedRun_Removal) { rm.Acts[0].Act = v1.Provenance_Corrected })), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - a Confirmed act by no user", do: by(0, bobs(func(_ *runRig, rm *v1.ApprovedRun_Removal) { rm.Acts[0].Producer.UserId = "" })), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - a Confirmed act naming a run", do: by(0, bobs(func(_ *runRig, rm *v1.ApprovedRun_Removal) { rm.Acts[0].Producer.RunId = store.NewID(store.RunID) })), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - a Confirmed act by another member", do: by(0, bobs(func(r *runRig, rm *v1.ApprovedRun_Removal) { rm.Acts[0].Producer.UserId = r.ada.self() })), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - another member's removal, edited", saved: true, do: by(1, adas(func(rm *v1.ApprovedRun_Removal) { rm.Why = "Not the question." })), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - a removal the latest version never held, as another member's", do: by(0, adas(nil)), want: http.StatusBadRequest, code: "run_invalid"},
		{name: "error - a stale writer, over another member's edited removal", saved: true, do: by(0, adas(func(rm *v1.ApprovedRun_Removal) { rm.Why = "Not the question." })), want: http.StatusConflict, code: "stale_revision"},
		{name: "error - revision 1 expected with none saved", do: by(1, bobs(nil)), want: http.StatusConflict, code: "stale_revision"},
		{name: "error - revision 0 expected once one is saved", saved: true, do: by(0, bobs(nil)), want: http.StatusConflict, code: "stale_revision"},
		{name: "error - a revision past the latest", saved: true, do: by(2, bobs(nil)), want: http.StatusConflict, code: "stale_revision"},
		{name: "error - a paper the run failed", do: by(0, bobs(func(r *runRig, rm *v1.ApprovedRun_Removal) { rm.PaperId = r.papers[1] })), want: http.StatusUnprocessableEntity, code: "invalid_content"},
		{name: "error - a paper the run does not name", do: by(0, bobs(func(_ *runRig, rm *v1.ApprovedRun_Removal) { rm.PaperId = store.NewID(store.PaperID) })), want: http.StatusUnprocessableEntity, code: "invalid_content"},
		{name: "error - an unfinished run", open: true, do: by(0, bobs(nil)), want: http.StatusUnprocessableEntity, code: "incomplete"},
		{name: "error - an unknown run", do: func(r *runRig, _ string) (*client, *v1.ApprovedRunUpdateRequest) {
			return r.bob, r.approve(r.bob, store.NewID(store.RunID), 0)
		}, want: http.StatusNotFound, code: "not_found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := recording(t)
			run := r.recorded(t, !tt.open)
			if tt.saved {
				decode(t, r.ada.do("POST", approvedPath(r, run.GetId(), ""), r.approve(r.ada, run.GetId(), 0,
					removal(r.papers[0], "A different population.", confirmedAct(r.ada.self())))), &v1.ApprovedRun{})
			}
			c, req := tt.do(r, run.GetId())
			rec := c.do("POST", approvedPath(r, req.GetRunId(), ""), req)
			if rec.Code != tt.want || (tt.code != "" && errorCode(t, rec) != tt.code) {
				t.Fatalf("UpdateApprovedRun = %d %s, want %d %q", rec.Code, rec.Body, tt.want, tt.code)
			}
			if tt.open {
				return
			}
			var latest v1.ApprovedRun
			decode(t, r.ada.do("GET", approvedPath(r, run.GetId(), ""), nil), &latest)
			wantRevision := map[bool]uint32{false: 0, true: 1}[tt.saved]
			if tt.want == http.StatusOK {
				wantRevision++
			}
			if latest.GetRevision() != wantRevision {
				t.Errorf("latest revision = %d after an answer of %d, want %d", latest.GetRevision(), rec.Code, wantRevision)
			}
		})
	}
}

// tamperedRuns serves what its Runs holds, but with its edits applied, which
// stand for a store changed under a sealed run.
type tamperedRuns struct {
	store.Runs
	run        func(*v1.Run)
	result     func(*v1.Result)
	vocabulary func(*v1.Vocabulary)
	reviewSet  func(*v1.ReviewSet)
}

// tampered is items, each a copy edit has changed, or items as they are with
// no edit.
func tampered[M proto.Message](items []M, err error, edit func(M)) ([]M, error) {
	if err != nil || edit == nil {
		return items, err
	}
	for i, m := range items {
		items[i] = proto.Clone(m).(M)
		edit(items[i])
	}
	return items, nil
}

func (s *tamperedRuns) GetRun(ctx context.Context, topicID, runID string) (*v1.Run, error) {
	run, err := s.Runs.GetRun(ctx, topicID, runID)
	if err != nil || s.run == nil {
		return run, err
	}
	run = proto.Clone(run).(*v1.Run)
	s.run(run)
	return run, nil
}

func (s *tamperedRuns) ListResults(ctx context.Context, topicID, runID, paperID string) ([]*v1.Result, error) {
	items, err := s.Runs.ListResults(ctx, topicID, runID, paperID)
	return tampered(items, err, s.result)
}

func (s *tamperedRuns) ListVocabularies(ctx context.Context, topicID, runID, name string) ([]*v1.Vocabulary, error) {
	items, err := s.Runs.ListVocabularies(ctx, topicID, runID, name)
	return tampered(items, err, s.vocabulary)
}

func (s *tamperedRuns) ListReviewSets(ctx context.Context, topicID, runID, paperID string) ([]*v1.ReviewSet, error) {
	items, err := s.Runs.ListReviewSets(ctx, topicID, runID, paperID)
	return tampered(items, err, s.reviewSet)
}

// TestUpdateApprovedRun_ChecksTheSeal: a run approves only while its seal
// verifies: each record as its entry holds it, and the signature under a key
// the service serves.
func TestUpdateApprovedRun_ChecksTheSeal(t *testing.T) {
	current, earlier, other := institutionKey(t, elliptic.P256()), institutionKey(t, elliptic.P256()), institutionKey(t, elliptic.P256())
	keyID := func(pub *ecdsa.PublicKey) string {
		id, err := signing.KeyID(pub)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// resealed is the seal's content signed again with key.
	resealed := func(key *ecdsa.PrivateKey) func(*v1.Run) {
		return func(run *v1.Run) {
			held := run.GetSeal()
			seal, err := signing.Seal(key, "example.test", held.GetContent(), held.GetInstitutionalSignature().GetTime().AsTime())
			if err != nil {
				panic(err)
			}
			run.Seal = seal
		}
	}
	// signedAs is the seal's content, its challenge under keyID's name, signed
	// with key: it binds to the record and fails only on the signature.
	signedAs := func(key *ecdsa.PrivateKey, keyID string) func(*v1.Run) {
		return func(run *v1.Run) {
			sig := run.GetSeal().GetInstitutionalSignature()
			challenge, err := signing.UserChallenge(run.GetSeal().GetContent(), run.GetSeal().GetInterpretation(), keyID, sig.GetTime())
			if err != nil {
				panic(err)
			}
			assertion, err := signing.Assert(key, challenge, signing.AuthenticatorData("example.test", signing.FlagUP), signing.ClientData{Type: signing.TypeSeal})
			if err != nil {
				panic(err)
			}
			sig.KeyId, sig.Assertion = keyID, assertion
		}
	}
	for _, tt := range []struct {
		name    string
		runs    tamperedRuns
		keyless bool // a service holding no key serves the sealed run
		want    int
		says    string
		names   func(r *runRig, run *v1.Run) string // the record the refusal names
	}{
		{name: "success - sealed under an earlier key the service serves", runs: tamperedRuns{run: resealed(earlier)}, want: http.StatusOK},
		{name: "error - a result edited after the run was sealed", runs: tamperedRuns{result: func(r *v1.Result) { r.Rows[0].Key = "batch/9" }},
			want: http.StatusUnprocessableEntity, says: "no longer matches its entry", names: func(r *runRig, run *v1.Run) string {
				var results v1.ResultList
				decode(t, r.ada.do("GET", runPath(r.topicID, run.GetId(), "/result"), nil), &results)
				return results.GetItems()[0].GetId()
			}},
		{name: "error - a vocabulary edited after the run was sealed", runs: tamperedRuns{vocabulary: func(v *v1.Vocabulary) { v.Version = "edited" }},
			want: http.StatusUnprocessableEntity, says: "no longer matches its entry", names: func(r *runRig, run *v1.Run) string {
				var vocabularies v1.VocabularyList
				decode(t, r.ada.do("GET", runPath(r.topicID, run.GetId(), "/vocabulary"), nil), &vocabularies)
				return vocabularies.GetItems()[0].GetId()
			}},
		{name: "error - a review set edited after the run was sealed", runs: tamperedRuns{reviewSet: func(s *v1.ReviewSet) {
			if s.GetPaperId() == "" {
				s.ReviewItems[0].Kind = "edited"
			}
		}}, want: http.StatusUnprocessableEntity, says: "no longer matches its entry", names: func(r *runRig, run *v1.Run) string {
			var sets v1.ReviewSetList
			decode(t, r.ada.do("GET", runPath(r.topicID, run.GetId(), "/review-set?paperId="), nil), &sets)
			return sets.GetItems()[len(sets.GetItems())-1].GetId()
		}},
		{name: "error - the run edited after it was sealed", runs: tamperedRuns{run: func(run *v1.Run) { run.Name = "edited" }},
			want: http.StatusUnprocessableEntity, says: "no longer matches its entry", names: func(_ *runRig, run *v1.Run) string { return run.GetId() }},
		{name: "error - sealed under a key the service does not serve", runs: tamperedRuns{run: resealed(other)},
			want: http.StatusUnprocessableEntity, says: "its key " + keyID(&other.PublicKey) + " is not one the service serves"},
		{name: "error - a seal naming no key", runs: tamperedRuns{run: func(run *v1.Run) { run.Seal.InstitutionalSignature.KeyId = "" }},
			want: http.StatusUnprocessableEntity, says: "its signature names no key"},
		{name: "error - another key's signature under the served key's name", runs: tamperedRuns{run: signedAs(other, keyID(&current.PublicKey))},
			want: http.StatusUnprocessableEntity, says: "its signature does not verify under key " + keyID(&current.PublicKey) + ": signing: signature does not verify"},
		{name: "error - a sealed run on a service that holds no key", keyless: true,
			want: http.StatusUnprocessableEntity, says: "is not one the service serves"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := recordingWith(t, current, &earlier.PublicKey)
			run := r.recorded(t, true)
			var names string
			if tt.names != nil {
				names = tt.names(r, run)
			}
			r.runs.run, r.runs.result, r.runs.vocabulary, r.runs.reviewSet = tt.runs.run, tt.runs.result, tt.runs.vocabulary, tt.runs.reviewSet
			if tt.keyless {
				cfg := r.cfg
				cfg.InstitutionKey, cfg.EarlierInstitutionKeys = nil, nil
				r.bob.mux = mount(newInMemory(cfg))
			}

			rec := r.bob.do("POST", approvedPath(r, run.GetId(), ""), r.approve(r.bob, run.GetId(), 0))
			if rec.Code != tt.want {
				t.Fatalf("UpdateApprovedRun = %d %s, want %d", rec.Code, rec.Body, tt.want)
			}
			if tt.want == http.StatusOK {
				return
			}
			if errorCode(t, rec) != "seal_unverified" || !strings.Contains(rec.Body.String(), "the run's seal does not verify: ") || !strings.Contains(rec.Body.String(), tt.says) {
				t.Errorf("UpdateApprovedRun = %s, want seal_unverified saying the seal does not verify: %q", rec.Body, tt.says)
			}
			if names != "" && !strings.Contains(rec.Body.String(), names+" no longer matches its entry") {
				t.Errorf("UpdateApprovedRun = %s, want it to name %s", rec.Body, names)
			}
			var latest v1.ApprovedRun
			decode(t, r.ada.do("GET", approvedPath(r, run.GetId(), ""), nil), &latest)
			if latest.GetRevision() != 0 {
				t.Errorf("latest revision = %d after a refusal, want 0", latest.GetRevision())
			}
		})
	}
}
