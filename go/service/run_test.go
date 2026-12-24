package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// runRig is a topic of ada and bob with two papers; cat belongs to no topic.
// Ada records the run.
type runRig struct {
	ada, bob, cat *client
	bobID         string
	topicID       string
	papers        [2]string
	extractBoth   bool // the run extracted its second paper too
	runs          *tamperedRuns
	cfg           Config // the service's, whose sessions another service over it can share
}

func recording(t *testing.T) *runRig {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return recordingWith(t, key)
}

// recordingWith is recording over a service holding key, or none, and the
// earlier keys it replaced.
func recordingWith(t *testing.T, key *ecdsa.PrivateKey, earlier ...*ecdsa.PublicKey) *runRig {
	t.Helper()
	m := memstore.New(nil)
	s := &crew{Store: m}
	works := []*v1.Publication{dpyd, ugt}
	r := &runRig{runs: &tamperedRuns{Runs: m}}
	r.cfg = Config{Store: s, Runs: r.runs, Files: m, Resolver: &fakeResolver{works: works}, Sessions: auth.NewMemorySessions(),
		InstitutionKey: key, EarlierInstitutionKeys: earlier, InstitutionRPID: "example.test", Now: func() time.Time { return testNow }}
	r.ada = signedUpWith(t, r.cfg)
	r.bob, r.cat = newClient(t, r.ada.mux), newClient(t, r.ada.mux)
	signUpAs(t, r.bob, "Bob", "bob@example.com")
	signUpAs(t, r.cat, "Cat", "cat@example.com")
	r.bobID = r.bob.self()
	s.members = []string{r.bobID}
	r.topicID = r.ada.topic()
	for i, w := range works {
		pub := r.ada.publication(doiID(doiOf(w)))
		r.papers[i] = r.ada.paper(r.topicID, pub.GetId()).GetId()
	}
	return r
}

func runDigest(hex string) string {
	out := "sha256:"
	for range 64 {
		out += hex
	}
	return out
}

// runPosted is a run of the first paper extracted and the second failed, one
// frame of a batch whose material draws on a vocabulary.
func (r *runRig) runPosted() *v1.RunCreateRequest {
	second := &v1.RunPaper{PaperId: r.papers[1], InputSha256: runDigest("d"), Outcome: v1.RunPaper_Failed, Reason: "no tables"}
	if r.extractBoth {
		second = &v1.RunPaper{PaperId: r.papers[1], InputSha256: runDigest("d"), Outcome: v1.RunPaper_Extracted}
	}
	return &v1.RunCreateRequest{
		TopicId: r.topicID,
		Name:    "pi-v3-r1",
		Engine:  &v1.RunEngine{Name: "comparanda-dev", Version: "abc123", SourceSha256: runDigest("a")},
		Roles:   []*v1.RunRole{{Name: "extractor", Model: &v1.Model{Provider: "anthropic", Name: "m"}, PromptSha256: runDigest("b")}},
		Papers: []*v1.RunPaper{
			{PaperId: r.papers[0], InputSha256: runDigest("c"), Outcome: v1.RunPaper_Extracted},
			second,
		},
		Pins: []*v1.RunPin{{Role: "ir", Name: "ir.json", Sha256: runDigest("e")}},
		Frames: []*v1.RunFrame{{Version: "s001", Sha256: runDigest("f"), Entities: []*v1.RunFrame_Entity{{
			Name: "batch", Key: []string{"label"},
			Fields: []*v1.RunFrame_Field{{Name: "label", Type: "string"}, {Name: "material", Type: "string", Vocabulary: "batch.material"}},
		}}}},
	}
}

func (r *runRig) resultPosted(runID string) *v1.ResultCreateRequest {
	return r.resultPostedFor(runID, r.papers[0])
}

func (r *runRig) resultPostedFor(runID, paperID string) *v1.ResultCreateRequest {
	return &v1.ResultCreateRequest{
		TopicId: r.topicID, RunId: runID, PaperId: paperID, SchemaVersion: "s001",
		Evidence: []*v1.ResultEvidence{{Key: "counts", Kind: v1.ResultEvidence_Quote, Text: "Batch A, AL-10"}},
		Rows: []*v1.ResultRow{{Entity: "batch", Key: "batch/1", Cells: []*v1.ResultCell{
			{Field: "label", Values: []*v1.Value{{Kind: v1.Value_Text, Text: "A"}}, EvidenceKeys: []string{"counts"}},
			{Field: "material", Values: []*v1.Value{{Kind: v1.Value_Term, Term: &v1.ValueTerm{Vocabulary: "batch.material", Id: "foil", Printed: "AL-10"}}}, Migration: &v1.ResultCell_Migration{Version: "s001"}, Derivations: []*v1.ResultCell_Derivation{{Rule: "normalizer_alias", Version: "1", EvidenceKeys: []string{"counts"}, Fields: []string{"label"}}, {Rule: "alias_fold"}}},
		}}},
	}
}

func (r *runRig) vocabularyPosted(runID string) *v1.VocabularyCreateRequest {
	return &v1.VocabularyCreateRequest{
		TopicId: r.topicID, RunId: runID, Name: "batch.material", Version: "v001", Sha256: runDigest("7"),
		Entries: []*v1.VocabularyEntry{{Id: "foil", Label: "Metal foil", Status: v1.VocabularyEntry_Active}},
	}
}

func (r *runRig) reviewSetPosted(runID string) *v1.ReviewSetCreateRequest {
	return &v1.ReviewSetCreateRequest{TopicId: r.topicID, RunId: runID, PaperId: r.papers[0], ReviewItems: []*v1.ReviewItem{
		{Key: `["atom","counts"]`, Kind: "atom", Selected: true, ContentSha256: runDigest("8"), Mandatory: true, EvidenceKeys: []string{"counts"}, Covers: []*v1.ReviewItem_Claim{{RowKey: "batch/1", Field: "label"}}},
		{Key: `["value","batch/1","label"]`, Kind: "value", Covers: []*v1.ReviewItem_Claim{{RowKey: "batch/1", Field: "label"}}},
	}}
}

func (r *runRig) runWidePosted(runID string) *v1.ReviewSetCreateRequest {
	return &v1.ReviewSetCreateRequest{TopicId: r.topicID, RunId: runID, ReviewItems: []*v1.ReviewItem{
		{Key: `["vocabEntry","material","foil"]`, Kind: "vocabEntry", Covers: []*v1.ReviewItem_Claim{{RowKey: "batch/1", Field: "material"}}},
	}}
}

func (r *runRig) judgmentPosted(userID, runID string) *v1.JudgmentCreateRequest {
	return &v1.JudgmentCreateRequest{
		TopicId: r.topicID, RunId: runID, ItemKey: `["value","batch/1","label"]`,
		Acts:      []*v1.Provenance{{Producer: &v1.Producer{UserId: userID}, Act: v1.Provenance_Corrected, Method: "read", Time: timestamppb.Now()}},
		Corrected: []*v1.Value{{Kind: v1.Value_Text, Text: "B"}},
	}
}

func runPath(topicID, runID, rest string) string {
	return "/topic/" + topicID + "/run/" + runID + rest
}

// recorded is a run ada recorded, with its vocabulary, its paper's result
// and review set, and, when complete, its run-wide review set, which seals it: the run is as a read returns it then.
func (r *runRig) recorded(t *testing.T, complete bool) *v1.Run {
	t.Helper()
	var run v1.Run
	decode(t, r.ada.do("POST", "/topic/"+r.topicID+"/run", r.runPosted()), &run)
	decode(t, r.ada.do("POST", runPath(r.topicID, run.GetId(), "/vocabulary"), r.vocabularyPosted(run.GetId())), &v1.Vocabulary{})
	decode(t, r.ada.do("POST", runPath(r.topicID, run.GetId(), "/result"), r.resultPosted(run.GetId())), &v1.Result{})
	if r.extractBoth {
		second := r.resultPostedFor(run.GetId(), r.papers[1])
		second.Rows[0].Key = "batch/2"
		decode(t, r.ada.do("POST", runPath(r.topicID, run.GetId(), "/result"), second), &v1.Result{})
		set := r.reviewSetPosted(run.GetId())
		set.PaperId = r.papers[1]
		for _, item := range set.ReviewItems {
			item.Covers[0].RowKey = "batch/2"
		}
		set.ReviewItems[0].Key, set.ReviewItems[1].Key = `["atom","counts2"]`, `["value","batch/2","label"]`
		set.ReviewItems[0].ContentSha256 = runDigest("9")
		decode(t, r.ada.do("POST", runPath(r.topicID, run.GetId(), "/review-set"), set), &v1.ReviewSet{})
	}
	decode(t, r.ada.do("POST", runPath(r.topicID, run.GetId(), "/review-set"), r.reviewSetPosted(run.GetId())), &v1.ReviewSet{})
	if complete {
		decode(t, r.ada.do("POST", runPath(r.topicID, run.GetId(), "/review-set"), r.runWidePosted(run.GetId())), &v1.ReviewSet{})
		decode(t, r.ada.do("GET", runPath(r.topicID, run.GetId(), ""), nil), &run) // sealed now
	}
	return &run
}

// TestRunJourney: ada records a run and what it holds; bob, a member, reads
// it all and judges an item.
func TestRunJourney(t *testing.T) {
	r := recording(t)
	run := r.recorded(t, true)
	if _, err := store.ParseID(store.RunID, run.GetId()); err != nil {
		t.Fatalf("minted run id: %v", err)
	}
	if run.GetUserId() != r.ada.self() {
		t.Errorf("run's user_id = %q, want its recorder's", run.GetUserId())
	}

	var runs v1.RunList
	decode(t, r.bob.do("GET", "/topic/"+r.topicID+"/run", nil), &runs)
	if len(runs.GetItems()) != 1 || !proto.Equal(runs.GetItems()[0], run) {
		t.Fatalf("ListRuns = %v, want the recorded run", &runs)
	}
	var got v1.Run
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), ""), nil), &got)
	if !proto.Equal(&got, run) {
		t.Fatalf("GetRun = %v, want %v", &got, run)
	}

	var results v1.ResultList
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), "/result?paperId="+r.papers[0]), nil), &results)
	if len(results.GetItems()) != 1 || results.GetItems()[0].GetRows() != 1 {
		t.Fatalf("ListResults = %v, want a summary of the paper's one-row result", &results)
	}
	var result v1.Result
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), "/result/"+results.GetItems()[0].GetId()), nil), &result)
	if result.GetPaperId() != r.papers[0] || len(result.GetRows()) != 1 || len(result.GetEvidence()) != 1 {
		t.Fatalf("GetResult = %v, want the result whole", &result)
	}

	var vocabularies v1.VocabularyList
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), "/vocabulary?name=batch.material"), nil), &vocabularies)
	if len(vocabularies.GetItems()) != 1 {
		t.Fatalf("ListVocabularies = %v", &vocabularies)
	}
	var sets v1.ReviewSetList
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), "/review-set"), nil), &sets)
	if len(sets.GetItems()) != 2 || sets.GetItems()[1].GetPaperId() != "" {
		t.Fatalf("ListReviewSets = %v, want the paper's set then the run-wide one", &sets)
	}
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), "/review-set?paperId="+r.papers[0]), nil), &sets)
	if len(sets.GetItems()) != 1 {
		t.Fatalf("ListReviewSets of the paper = %v", &sets)
	}

	var judgment v1.Judgment
	decode(t, r.bob.do("POST", runPath(r.topicID, run.GetId(), "/judgment"), r.judgmentPosted(r.bobID, run.GetId())), &judgment)
	if judgment.GetUserId() != r.bobID || len(judgment.GetCorrected()) != 1 {
		t.Errorf("judgment = %v, want bob's correction", &judgment)
	}
	var judgments v1.JudgmentList
	decode(t, r.ada.do("GET", runPath(r.topicID, run.GetId(), "/judgment?userId="+r.bobID), nil), &judgments)
	if len(judgments.GetItems()) != 1 || !proto.Equal(judgments.GetItems()[0], &judgment) {
		t.Fatalf("ListJudgments = %v, want bob's judgment", &judgments)
	}
}

// TestRunSeal: the run-wide set seals the run: the run reads back with the
// seal, the key the service serves verifies it, and it commits to each record
// the run holds and to no judgment.
func TestRunSeal(t *testing.T) {
	r := recording(t)
	unfinished := r.recorded(t, false)
	var open v1.Run
	decode(t, r.ada.do("GET", runPath(r.topicID, unfinished.GetId(), ""), nil), &open)
	if open.GetSeal() != nil {
		t.Fatalf("GetRun of an unfinished run = %v, want no seal", &open)
	}
	decode(t, r.ada.do("POST", runPath(r.topicID, unfinished.GetId(), "/review-set"), r.runWidePosted(unfinished.GetId())), &v1.ReviewSet{})

	var run v1.Run
	decode(t, r.bob.do("GET", runPath(r.topicID, unfinished.GetId(), ""), nil), &run)
	seal := run.GetSeal()
	if seal == nil {
		t.Fatal("a finished run holds no seal")
	}

	var keys v1.InstitutionKeyList
	decode(t, newClient(t, r.ada.mux).do("GET", "/institution/key", nil), &keys)
	if len(keys.GetItems()) != 1 || keys.GetItems()[0].GetKeyId() != seal.GetInstitutionalSignature().GetKeyId() {
		t.Fatalf("ListInstitutionKeys = %v, want the key the seal names", &keys)
	}
	pub, err := signing.DecodePublicKey(keys.GetItems()[0].GetPublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if err := signing.VerifyUser(pub, seal.GetContent(), seal.GetInterpretation(), seal.GetInstitutionalSignature(), signing.SealPolicy()); err != nil {
		t.Fatalf("the seal does not verify: %v", err)
	}

	var results v1.ResultList
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), "/result"), nil), &results)
	var result v1.Result
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), "/result/"+results.GetItems()[0].GetId()), nil), &result)
	var sets v1.ReviewSetList
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), "/review-set"), nil), &sets)
	var vocabularies v1.VocabularyList
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), "/vocabulary"), nil), &vocabularies)
	want, err := store.RunSealSet(&run, []*v1.Result{&result}, vocabularies.GetItems(), sets.GetItems())
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(seal.GetContent(), want) {
		t.Fatalf("the seal commits to %v, want the run's records %v", seal.GetContent(), want)
	}

	// A judgment is no part of the seal: judging a finished run leaves the
	// run as it was.
	decode(t, r.bob.do("POST", runPath(r.topicID, run.GetId(), "/judgment"), r.judgmentPosted(r.bobID, run.GetId())), &v1.Judgment{})
	var after v1.Run
	decode(t, r.bob.do("GET", runPath(r.topicID, run.GetId(), ""), nil), &after)
	if !proto.Equal(&after, &run) {
		t.Errorf("the run changed when a member judged it: %v, was %v", &after, &run)
	}
}

// A service with no institution key serves none, and cannot finish a run: the
// run-wide set is answered 501 and the run stays open.
func TestRunSealNeedsAKey(t *testing.T) {
	r := recordingWith(t, nil)
	run := r.recorded(t, false)
	if rec := r.ada.do("GET", "/institution/key", nil); rec.Code != http.StatusNotImplemented {
		t.Errorf("GET /institution/key with no key = %d, want 501", rec.Code)
	}
	rec := r.ada.do("POST", runPath(r.topicID, run.GetId(), "/review-set"), r.runWidePosted(run.GetId()))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("the run-wide set with no key = %d, want 501: %s", rec.Code, rec.Body)
	}
	var sets v1.ReviewSetList
	decode(t, r.ada.do("GET", runPath(r.topicID, run.GetId(), "/review-set"), nil), &sets)
	if len(sets.GetItems()) != 1 {
		t.Errorf("ListReviewSets = %v, want the paper's set alone", &sets)
	}
}

func TestRunRefuses(t *testing.T) {
	// A rigged write is the client, path and body of one refused POST, over
	// a run whose paper's result and set are held and whose run-wide set is
	// held only when the case says complete.
	type rigged = func(r *runRig, runID string) (*client, string, proto.Message)
	post := func(rest string, body func(r *runRig, runID string) proto.Message) rigged {
		return func(r *runRig, runID string) (*client, string, proto.Message) {
			return r.ada, runPath(r.topicID, runID, rest), body(r, runID)
		}
	}
	run := func(edit func(*v1.RunCreateRequest)) rigged {
		return func(r *runRig, _ string) (*client, string, proto.Message) {
			req := r.runPosted()
			edit(req)
			return r.ada, "/topic/" + r.topicID + "/run", req
		}
	}
	// result posts to a fresh run of ada's, which holds no result yet.
	result := func(edit func(*v1.ResultCreateRequest)) rigged {
		return func(r *runRig, _ string) (*client, string, proto.Message) {
			var run v1.Run
			decode(r.ada.t, r.ada.do("POST", "/topic/"+r.topicID+"/run", r.runPosted()), &run)
			req := r.resultPosted(run.GetId())
			edit(req)
			return r.ada, runPath(r.topicID, run.GetId(), "/result"), req
		}
	}
	again := func(edit func(*v1.ResultCreateRequest)) rigged {
		return post("/result", func(r *runRig, runID string) proto.Message {
			req := r.resultPosted(runID)
			edit(req)
			return req
		})
	}
	vocabulary := func(edit func(*v1.VocabularyCreateRequest)) rigged {
		return post("/vocabulary", func(r *runRig, runID string) proto.Message {
			req := r.vocabularyPosted(runID)
			edit(req)
			return req
		})
	}
	runWide := func(edit func(*v1.ReviewSetCreateRequest)) rigged {
		return post("/review-set", func(r *runRig, runID string) proto.Message {
			req := r.runWidePosted(runID)
			edit(req)
			return req
		})
	}
	judged := func(edit func(*v1.JudgmentCreateRequest)) rigged {
		return func(r *runRig, runID string) (*client, string, proto.Message) {
			req := r.judgmentPosted(r.bobID, runID)
			edit(req)
			return r.bob, runPath(r.topicID, runID, "/judgment"), req
		}
	}
	none := func(*v1.ResultCreateRequest) {}

	for _, tt := range []struct {
		name     string
		complete bool
		do       rigged
		want     int
		code     string
	}{
		{name: "error - a run without an engine name", want: http.StatusBadRequest, code: "run_invalid", do: run(func(q *v1.RunCreateRequest) { q.Engine.Name = "" })},
		{name: "error - a role twice", want: http.StatusBadRequest, code: "run_invalid", do: run(func(q *v1.RunCreateRequest) { q.Roles = append(q.Roles, q.Roles[0]) })},
		{name: "error - a paper twice", want: http.StatusBadRequest, code: "run_invalid", do: run(func(q *v1.RunCreateRequest) { q.Papers[1].PaperId = q.Papers[0].PaperId })},
		{name: "error - a failed paper without a reason", want: http.StatusBadRequest, code: "run_invalid", do: run(func(q *v1.RunCreateRequest) { q.Papers[1].Reason = "" })},
		{name: "error - a failed paper with pins", want: http.StatusBadRequest, code: "run_invalid", do: run(func(q *v1.RunCreateRequest) { q.Papers[1].Pins = q.Pins })},
		{name: "error - an Unspecified outcome", want: http.StatusBadRequest, code: "run_invalid", do: run(func(q *v1.RunCreateRequest) { q.Papers[0].Outcome = v1.RunPaper_Unspecified })},
		{name: "error - a bare hex digest", want: http.StatusBadRequest, code: "run_invalid", do: run(func(q *v1.RunCreateRequest) { q.Pins[0].Sha256 = q.Pins[0].Sha256[len("sha256:"):] })},
		{name: "error - a paper not the topic's", want: http.StatusUnprocessableEntity, code: "invalid_content", do: run(func(q *v1.RunCreateRequest) { q.Papers[0].PaperId = store.NewID(store.PaperID) })},
		{name: "error - a file not the paper's", want: http.StatusUnprocessableEntity, code: "invalid_content", do: run(func(q *v1.RunCreateRequest) { q.Papers[0].PublicationFileId = store.NewID(store.PublicationFileID) })},

		{name: "error - a result by bob, who did not record the run", want: http.StatusForbidden, code: "not_recorder", do: func(r *runRig, runID string) (*client, string, proto.Message) {
			return r.bob, runPath(r.topicID, runID, "/result"), r.resultPosted(runID)
		}},
		{name: "error - a second result of the paper", want: http.StatusConflict, code: "already_exists", do: again(func(q *v1.ResultCreateRequest) { q.Rows[0].Key = "batch/2" })},
		{name: "error - a verbatim second post of the result", want: http.StatusConflict, code: "already_exists", do: again(none)},
		{name: "error - a verbatim second post of the paper's set", want: http.StatusConflict, code: "already_exists", do: post("/review-set", func(r *runRig, runID string) proto.Message { return r.reviewSetPosted(runID) })},
		{name: "error - a child row with no parent", want: http.StatusBadRequest, code: "run_invalid", do: func(r *runRig, _ string) (*client, string, proto.Message) {
			req := r.runPosted()
			req.Frames[0].Entities = append(req.Frames[0].Entities, &v1.RunFrame_Entity{Name: "lot", Parent: "batch", Fields: []*v1.RunFrame_Field{{Name: "label", Type: "string"}}})
			var run v1.Run
			decode(r.ada.t, r.ada.do("POST", "/topic/"+r.topicID+"/run", req), &run)
			res := r.resultPosted(run.GetId())
			res.Rows = append(res.Rows, &v1.ResultRow{Entity: "lot", Key: "lot/1"})
			return r.ada, runPath(r.topicID, run.GetId(), "/result"), res
		}},
		{name: "error - a result once the run is complete", complete: true, want: http.StatusConflict, code: "finished", do: again(none)},
		{name: "error - evidence twice", want: http.StatusBadRequest, code: "run_invalid", do: result(func(q *v1.ResultCreateRequest) { q.Evidence = append(q.Evidence, q.Evidence[0]) })},
		{name: "error - a cell citing no evidence held", want: http.StatusBadRequest, code: "run_invalid", do: result(func(q *v1.ResultCreateRequest) { q.Rows[0].Cells[0].EvidenceKeys = []string{"elsewhere"} })},
		{name: "error - a derivation without a rule", want: http.StatusBadRequest, code: "run_invalid", do: result(func(q *v1.ResultCreateRequest) {
			q.Rows[0].Cells[0].Derivations = []*v1.ResultCell_Derivation{{Version: "1"}}
		})},
		{name: "error - a derivation citing no evidence held", want: http.StatusBadRequest, code: "run_invalid", do: result(func(q *v1.ResultCreateRequest) {
			q.Rows[0].Cells[0].Derivations = []*v1.ResultCell_Derivation{{Rule: "alias_fold", EvidenceKeys: []string{"elsewhere"}}}
		})},
		{name: "error - a migration beside evidence keys", want: http.StatusBadRequest, code: "run_invalid", do: result(func(q *v1.ResultCreateRequest) {
			q.Rows[0].Cells[0].Migration = &v1.ResultCell_Migration{Version: "s001"}
		})},
		{name: "error - a row before its parent", want: http.StatusBadRequest, code: "run_invalid", do: result(func(q *v1.ResultCreateRequest) { q.Rows[0].ParentKey = "later" })},
		{name: "error - two cells of one field", want: http.StatusBadRequest, code: "run_invalid", do: result(func(q *v1.ResultCreateRequest) { q.Rows[0].Cells[1].Field = "label" })},
		{name: "error - a value with another kind's field", want: http.StatusBadRequest, code: "run_invalid", do: result(func(q *v1.ResultCreateRequest) { q.Rows[0].Cells[0].Values[0].Number = "2" })},
		{name: "error - a value without its kind's field", want: http.StatusBadRequest, code: "run_invalid", do: result(func(q *v1.ResultCreateRequest) { q.Rows[0].Cells[0].Values[0].Kind = v1.Value_Quantity })},
		{name: "error - a paper the run did not extract", want: http.StatusUnprocessableEntity, code: "invalid_content", do: post("/result", func(r *runRig, runID string) proto.Message {
			req := r.resultPosted(runID)
			req.PaperId = r.papers[1]
			return req
		})},
		{name: "error - a schema version with no frame", want: http.StatusUnprocessableEntity, code: "invalid_content", do: result(func(q *v1.ResultCreateRequest) { q.SchemaVersion = "s002" })},
		{name: "error - a derivation naming a field the entity does not hold", want: http.StatusUnprocessableEntity, code: "invalid_content", do: result(func(q *v1.ResultCreateRequest) {
			q.Rows[0].Cells[0].Derivations = []*v1.ResultCell_Derivation{{Rule: "alias_fold", Fields: []string{""}}}
		})},
		{name: "error - a migration to a version with no frame", want: http.StatusUnprocessableEntity, code: "invalid_content", do: result(func(q *v1.ResultCreateRequest) {
			q.Rows[0].Cells[0].EvidenceKeys = nil
			q.Rows[0].Cells[0].Migration = &v1.ResultCell_Migration{Version: "s002"}
		})},
		{name: "error - a field the frame does not hold", want: http.StatusUnprocessableEntity, code: "invalid_content", do: result(func(q *v1.ResultCreateRequest) { q.Rows[0].Cells[0].Field = "colour" })},
		{name: "error - a vocabulary the frame does not hold", want: http.StatusUnprocessableEntity, code: "invalid_content", do: result(func(q *v1.ResultCreateRequest) { q.Rows[0].Cells[1].Values[0].Term.Vocabulary = "batch.colour" })},
		{name: "error - a missing value's reason not its field's", want: http.StatusUnprocessableEntity, code: "invalid_content", do: result(func(q *v1.ResultCreateRequest) {
			q.Rows[0].Cells[0].Values[0] = &v1.Value{Kind: v1.Value_Missing, Missing: "not_reported"}
		})},

		{name: "error - a second vocabulary of the name", want: http.StatusConflict, code: "already_exists", do: vocabulary(func(*v1.VocabularyCreateRequest) {})},
		{name: "error - a vocabulary once the run is complete", complete: true, want: http.StatusConflict, code: "finished", do: vocabulary(func(*v1.VocabularyCreateRequest) {})},
		{name: "error - a vocabulary no frame names", want: http.StatusUnprocessableEntity, code: "invalid_content", do: vocabulary(func(q *v1.VocabularyCreateRequest) { q.Name = "batch.colour" })},
		{name: "error - an entry with no status", want: http.StatusBadRequest, code: "run_invalid", do: vocabulary(func(q *v1.VocabularyCreateRequest) { q.Entries[0].Status = v1.VocabularyEntry_Unspecified })},
		{name: "error - an id both live and retired", want: http.StatusBadRequest, code: "run_invalid", do: vocabulary(func(q *v1.VocabularyCreateRequest) {
			q.Retired = []*v1.Vocabulary_Retired{{OldId: "foil", Reason: "duplicate"}}
		})},
		{name: "error - replaced by an id not held", want: http.StatusBadRequest, code: "run_invalid", do: vocabulary(func(q *v1.VocabularyCreateRequest) {
			q.Retired = []*v1.Vocabulary_Retired{{OldId: "tin", Reason: "duplicate", ReplacedBy: "lead"}}
		})},

		{name: "error - a second set of the paper", want: http.StatusConflict, code: "already_exists", do: post("/review-set", func(r *runRig, runID string) proto.Message {
			req := r.reviewSetPosted(runID)
			for _, item := range req.ReviewItems {
				item.Key += "'"
			}
			return req
		})},
		{name: "error - a set once the run is complete", complete: true, want: http.StatusConflict, code: "finished", do: runWide(func(*v1.ReviewSetCreateRequest) {})},
		{name: "error - an item without a kind", want: http.StatusBadRequest, code: "run_invalid", do: runWide(func(q *v1.ReviewSetCreateRequest) { q.ReviewItems[0].Kind = "" })},
		{name: "error - evidence on a run-wide item", want: http.StatusBadRequest, code: "run_invalid", do: runWide(func(q *v1.ReviewSetCreateRequest) { q.ReviewItems[0].EvidenceKeys = []string{"counts"} })},
		{name: "error - an item another set holds", want: http.StatusUnprocessableEntity, code: "invalid_content", do: runWide(func(q *v1.ReviewSetCreateRequest) { q.ReviewItems[0].Key = `["atom","counts"]` })},
		{name: "error - an item covering a row no result holds", want: http.StatusUnprocessableEntity, code: "invalid_content", do: runWide(func(q *v1.ReviewSetCreateRequest) { q.ReviewItems[0].Covers[0].RowKey = "batch/9" })},
		{name: "error - a set of a paper with no result", want: http.StatusUnprocessableEntity, code: "invalid_content", do: runWide(func(q *v1.ReviewSetCreateRequest) { q.PaperId = store.NewID(store.PaperID) })},
		{name: "error - the run-wide set before a vocabulary", want: http.StatusUnprocessableEntity, code: "incomplete", do: func(r *runRig, _ string) (*client, string, proto.Message) {
			var run v1.Run
			decode(r.ada.t, r.ada.do("POST", "/topic/"+r.topicID+"/run", r.runPosted()), &run)
			return r.ada, runPath(r.topicID, run.GetId(), "/review-set"), r.runWidePosted(run.GetId())
		}},

		{name: "error - a judgment by cat, no member", want: http.StatusForbidden, code: "not_member", do: func(r *runRig, runID string) (*client, string, proto.Message) {
			return r.cat, runPath(r.topicID, runID, "/judgment"), r.judgmentPosted(r.cat.self(), runID)
		}},
		{name: "error - a judgment of two acts", want: http.StatusBadRequest, code: "run_invalid", do: judged(func(q *v1.JudgmentCreateRequest) { q.Acts = append(q.Acts, q.Acts[0]) })},
		{name: "error - a judgment acted for another", want: http.StatusBadRequest, code: "run_invalid", do: judged(func(q *v1.JudgmentCreateRequest) { q.Acts[0].Producer.UserId = store.NewID(store.UserID) })},
		{name: "error - a judgment that names a run", want: http.StatusBadRequest, code: "run_invalid", do: judged(func(q *v1.JudgmentCreateRequest) { q.Acts[0].Producer.RunId = q.RunId })},
		{name: "error - a judgment's method neither read nor recomputed", want: http.StatusBadRequest, code: "run_invalid", do: judged(func(q *v1.JudgmentCreateRequest) { q.Acts[0].Method = "guessed" })},
		{name: "error - a Produced judgment", want: http.StatusBadRequest, code: "run_invalid", do: judged(func(q *v1.JudgmentCreateRequest) { q.Acts[0].Act = v1.Provenance_Produced })},
		{name: "error - a Confirmed judgment with a correction", want: http.StatusBadRequest, code: "run_invalid", do: judged(func(q *v1.JudgmentCreateRequest) { q.Acts[0].Act = v1.Provenance_Confirmed })},
		{name: "error - a Corrected judgment without one", want: http.StatusBadRequest, code: "run_invalid", do: judged(func(q *v1.JudgmentCreateRequest) { q.Corrected = nil })},
		{name: "error - an item no set holds", want: http.StatusUnprocessableEntity, code: "invalid_content", do: judged(func(q *v1.JudgmentCreateRequest) { q.ItemKey = `["atom","elsewhere"]` })},
		{name: "error - a correction of an item that is no value", want: http.StatusUnprocessableEntity, code: "invalid_content", do: judged(func(q *v1.JudgmentCreateRequest) { q.ItemKey = `["atom","counts"]` })},
		{name: "error - a judgment on an unknown run", want: http.StatusNotFound, code: "not_found", do: func(r *runRig, _ string) (*client, string, proto.Message) {
			runID := store.NewID(store.RunID)
			return r.bob, runPath(r.topicID, runID, "/judgment"), r.judgmentPosted(r.bobID, runID)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := recording(t)
			held := r.recorded(t, tt.complete)
			c, path, body := tt.do(r, held.GetId())
			rec := c.do("POST", path, body)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
			if code := errorCode(t, rec); code != tt.code {
				t.Errorf("code = %q, want %q", code, tt.code)
			}
		})
	}
}

// TestRunReadsNeedAMember: cat, who is no member, reads none of the topic's
// runs, and an unknown run is a 404.
func TestRunReadsNeedAMember(t *testing.T) {
	r := recording(t)
	run := r.recorded(t, true)
	for _, path := range []string{
		"/topic/" + r.topicID + "/run",
		runPath(r.topicID, run.GetId(), ""),
		runPath(r.topicID, run.GetId(), "/result"),
		runPath(r.topicID, run.GetId(), "/vocabulary"),
		runPath(r.topicID, run.GetId(), "/review-set"),
		runPath(r.topicID, run.GetId(), "/judgment"),
	} {
		if rec := r.cat.do("GET", path, nil); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s by a non-member = %d, want 403", path, rec.Code)
		}
	}
	unknown := store.NewID(store.RunID)
	for _, rest := range []string{"", "/result", "/vocabulary", "/review-set", "/judgment", "/result/" + store.NewID(store.ResultID)} {
		if rec := r.bob.do("GET", runPath(r.topicID, unknown, rest), nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET an unknown run's %q = %d, want 404", rest, rec.Code)
		}
	}
}

// With no runs store, every run route answers 501.
func TestRunRoutesWithoutAStore(t *testing.T) {
	c := signedUpWith(t, Config{})
	topicID := c.topic()
	runID := store.NewID(store.RunID)
	for _, tt := range []struct{ method, path string }{
		{"GET", "/topic/" + topicID + "/run"},
		{"POST", "/topic/" + topicID + "/run"},
		{"GET", runPath(topicID, runID, "")},
		{"GET", runPath(topicID, runID, "/result")},
		{"POST", runPath(topicID, runID, "/result")},
		{"GET", runPath(topicID, runID, "/result/"+store.NewID(store.ResultID))},
		{"GET", runPath(topicID, runID, "/vocabulary")},
		{"POST", runPath(topicID, runID, "/vocabulary")},
		{"GET", runPath(topicID, runID, "/review-set")},
		{"POST", runPath(topicID, runID, "/review-set")},
		{"GET", runPath(topicID, runID, "/judgment")},
		{"POST", runPath(topicID, runID, "/judgment")},
		{"GET", runPath(topicID, runID, "/approved-run")},
		{"POST", runPath(topicID, runID, "/approved-run")},
	} {
		var body proto.Message
		if tt.method == "POST" {
			body = &v1.RunListRequest{}
		}
		if rec := c.do(tt.method, tt.path, body); rec.Code != http.StatusNotImplemented {
			t.Errorf("%s %s = %d, want 501: %s", tt.method, tt.path, rec.Code, rec.Body)
		}
	}
}
