package storetest

import (
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// analysisScene is what a RunAnalyses case drafts and stores: the spec the
// call writes and its revisions held, the confirmation and analysis it writes,
// and who writes them.
type analysisScene struct {
	spec         *v1.AnalysisSpec   // the revision the call under test writes
	held         []*v1.AnalysisSpec // the spec's stored revisions, oldest first
	confirmation *v1.AnalysisConfirmation
	analysis     *v1.Analysis
	heldAnalysis *v1.Analysis
	runner       string // the runner the analysis is created with
	caller       string // the caller UpdateAnalysis posts as
	revision     uint32 // the revision GetAnalysisSpec reads
	topicID      string // the topic a read or write is addressed to

	message *v1.AnalysisChatMessage   // the message the call under test writes
	sent    []*v1.AnalysisChatMessage // the spec's stored messages, oldest first
	sandbox v1.AnalysisSandbox_Kind   // what AnalysisSessionSandbox returned
	session *v1.AnalysisSession       // what GetAnalysisSession returned
}

const createAnalysisSpecRefusals = "InvalidContent if the id is not an analysis spec id or the revision is not 1. AlreadyExists on id collision."

var createAnalysisSpecCases = []storeCase{
	{
		name:    "persists the first revision",
		promise: "CreateAnalysisSpec persists a spec's first revision.",
		given:   []step{specDrafted},
		call:    createSpec,
		then:    []step{specReadsBack},
	},
	{
		name:    "not an analysis spec id",
		promise: createAnalysisSpecRefusals,
		given:   []step{specDrafted, func(sc *scene) { sc.an.spec.Id = store.NewID(store.QuestionID) }},
		call:    createSpec,
		want:    store.InvalidContent,
	},
	{
		name:    "a revision other than 1",
		promise: createAnalysisSpecRefusals,
		given:   []step{specDrafted, func(sc *scene) { sc.an.spec.Revision = 2 }},
		call:    createSpec,
		want:    store.InvalidContent,
	},
	{
		name:    "id collision",
		promise: createAnalysisSpecRefusals,
		given:   []step{specHeld, specDrafted, sameSpecID},
		call:    createSpec,
		want:    store.AlreadyExists,
		then:    []step{heldSpecReadsBack},
	},
}

var updateAnalysisSpecCases = []storeCase{
	{
		name:    "the next revision, keeping the earlier",
		promise: "UpdateAnalysisSpec persists record as the spec's next revision, keeping every earlier one.",
		given:   []step{specHeld, specEdited},
		call:    updateSpec,
		then:    []step{specReadsBack, heldSpecReadsBack},
	},
	{
		name:    "another topic's spec",
		promise: "NotFound if the topic holds no such spec. StaleRevision if record's revision is not one more than the spec's latest.",
		given:   []step{specHeld, specEdited, func(sc *scene) { sc.an.spec.TopicId = store.NewID(store.TopicID) }},
		call:    updateSpec,
		want:    store.NotFound,
	},
	{
		name:    "the latest revision again",
		promise: "StaleRevision if record's revision is not one more than the spec's latest.",
		given:   []step{specHeld, specEdited, func(sc *scene) { sc.an.spec.Revision = 1 }},
		call:    updateSpec,
		want:    store.StaleRevision,
		then:    []step{latestIsHeld},
	},
	{
		name:    "a revision past the next",
		promise: "StaleRevision if record's revision is not one more than the spec's latest.",
		given:   []step{specHeld, specEdited, func(sc *scene) { sc.an.spec.Revision = 3 }},
		call:    updateSpec,
		want:    store.StaleRevision,
		then:    []step{latestIsHeld},
	},
}

var getAnalysisSpecCases = []storeCase{
	{
		name:    "an earlier revision",
		promise: "GetAnalysisSpec returns a spec at revision",
		given:   []step{specHeld, specUpdated, readRevision(1)},
		call:    getSpec,
		then:    []step{gotRevision(0, nil)},
	},
	{
		name:    "the latest when revision is 0",
		promise: "or at its latest when revision is 0",
		given:   []step{specHeld, specUpdated, readRevision(0)},
		call:    getSpec,
		then:    []step{gotRevision(1, nil)},
	},
	{
		name:    "a confirmed revision with its confirmation",
		promise: "with confirmation set to that revision's",
		given:   []step{specHeld, specConfirmed, specUpdated, readRevision(1)},
		call:    getSpec,
		then:    []step{func(sc *scene) { gotRevision(0, sc.an.confirmation)(sc) }},
	},
	{
		name:    "the confirmed latest with its confirmation",
		promise: "or at its latest when revision is 0, with confirmation set to that revision's",
		given:   []step{specHeld, specUpdated, specConfirmed, readRevision(0)},
		call:    getSpec,
		then:    []step{func(sc *scene) { gotRevision(1, sc.an.confirmation)(sc) }},
	},
	{
		name:    "an unconfirmed revision without one",
		promise: "or unset when no member has confirmed it.",
		given:   []step{specHeld, specConfirmed, specUpdated, readRevision(2)},
		call:    getSpec,
		then:    []step{gotRevision(1, nil)},
	},
	{
		name:    "an unknown spec",
		promise: "NotFound if the topic holds no such spec or the spec no such revision.",
		given:   []step{specDrafted, readRevision(0)},
		call:    getSpec,
		want:    store.NotFound,
	},
	{
		name:    "another topic's spec",
		promise: "NotFound if the topic holds no such spec or the spec no such revision.",
		given:   []step{specHeld, readRevision(0), func(sc *scene) { sc.an.topicID = store.NewID(store.TopicID) }},
		call:    getSpec,
		want:    store.NotFound,
	},
	{
		name:    "a revision the spec does not hold",
		promise: "NotFound if the topic holds no such spec or the spec no such revision.",
		given:   []step{specHeld, readRevision(2)},
		call:    getSpec,
		want:    store.NotFound,
	},
}

var listAnalysisSpecsCases = []storeCase{
	{
		name:    "each at its latest, in creation order, of the topic alone",
		promise: "ListAnalysisSpecs returns each of a topic's specs at its latest revision, as GetAnalysisSpec returns it, in creation order.",
		given:   []step{specHeld},
		call: func(sc *scene) error {
			firstHeld := sc.an.held
			secondSpecHeld(sc)
			second := sc.an.held[0]
			sc.an.held = firstHeld
			specUpdated(sc)
			specConfirmed(sc)
			first := proto.Clone(sc.an.held[1]).(*v1.AnalysisSpec)
			first.Confirmation = sc.an.confirmation
			specDrafted(sc)
			sc.must(createSpec(sc), "create a spec of another topic")
			list, err := sc.as.ListAnalysisSpecs(sc.ctx, first.GetTopicId())
			if err == nil {
				assertInOrder(sc, messages(list), first, second)
			}
			return err
		},
	},
}

var setAnalysisConfirmationCases = []storeCase{
	{
		name:    "sets the first",
		promise: "SetAnalysisConfirmation replaces the confirmation of (analysis_spec_id, revision), or sets the first.",
		given:   []step{specHeld, confirmationDrafted},
		call:    setConfirmation,
		then:    []step{readRevision(1), confirmationReadsBack},
	},
	{
		name:    "replaces the first",
		promise: "SetAnalysisConfirmation replaces the confirmation of (analysis_spec_id, revision), or sets the first.",
		given: []step{specHeld, specConfirmed, confirmationDrafted, func(sc *scene) {
			sc.an.confirmation.UserId = store.NewID(store.UserID)
			sc.an.confirmation.Recorded = timestamppb.New(recordedAt.Add(time.Minute))
		}},
		call: setConfirmation,
		then: []step{readRevision(1), confirmationReadsBack},
	},
	{
		name:    "an unknown spec",
		promise: "NotFound if the topic holds no such spec. StaleRevision if revision is not the spec's latest.",
		given:   []step{specDrafted, confirmationDrafted},
		call:    setConfirmation,
		want:    store.NotFound,
	},
	{
		name:    "another topic's spec",
		promise: "NotFound if the topic holds no such spec. StaleRevision if revision is not the spec's latest.",
		given:   []step{specHeld, confirmationDrafted, func(sc *scene) { sc.an.confirmation.TopicId = store.NewID(store.TopicID) }},
		call:    setConfirmation,
		want:    store.NotFound,
		then:    []step{readRevision(1), firstRevisionUnconfirmed},
	},
	{
		name:    "a revision before the latest",
		promise: "StaleRevision if revision is not the spec's latest.",
		given:   []step{specHeld, specUpdated, confirmationDrafted, func(sc *scene) { sc.an.confirmation.Revision = 1 }},
		call:    setConfirmation,
		want:    store.StaleRevision,
		then:    []step{readRevision(1), firstRevisionUnconfirmed},
	},
	{
		name:    "a revision past the latest",
		promise: "StaleRevision if revision is not the spec's latest.",
		given:   []step{specHeld, confirmationDrafted, func(sc *scene) { sc.an.confirmation.Revision = 2 }},
		call:    setConfirmation,
		want:    store.StaleRevision,
		then:    []step{readRevision(1), firstRevisionUnconfirmed},
	},
}

const createAnalysisRefusals = "InvalidContent if the id is not an analysis id. NotFound if the topic holds no such spec or the spec no such revision. Unconfirmed if no member has confirmed the revision. AlreadyExists on id collision."

var createAnalysisCases = []storeCase{
	{
		name:    "persists an analysis",
		promise: "CreateAnalysis persists an analysis bound to runnerID",
		given:   []step{specHeld, specConfirmed, analysisDrafted},
		call:    createAnalysis,
		then:    []step{analysisReadsBack},
	},
	{
		name:    "not an analysis id",
		promise: createAnalysisRefusals,
		given:   []step{specHeld, specConfirmed, analysisDrafted, func(sc *scene) { sc.an.analysis.Id = store.NewID(store.AnalysisSpecID) }},
		call:    createAnalysis,
		want:    store.InvalidContent,
	},
	{
		name:    "an unknown spec",
		promise: createAnalysisRefusals,
		given:   []step{specHeld, specConfirmed, analysisDrafted, func(sc *scene) { sc.an.analysis.AnalysisSpecId = store.NewID(store.AnalysisSpecID) }},
		call:    createAnalysis,
		want:    store.NotFound,
	},
	{
		name:    "another topic's spec",
		promise: createAnalysisRefusals,
		given:   []step{specHeld, specConfirmed, analysisDrafted, func(sc *scene) { sc.an.analysis.TopicId = store.NewID(store.TopicID) }},
		call:    createAnalysis,
		want:    store.NotFound,
		then:    []step{analysisAbsent},
	},
	{
		name:    "revision 0",
		promise: createAnalysisRefusals,
		given:   []step{specHeld, specConfirmed, analysisDrafted, func(sc *scene) { sc.an.analysis.SpecRevision = 0 }},
		call:    createAnalysis,
		want:    store.NotFound,
	},
	{
		name:    "a revision the spec does not hold",
		promise: createAnalysisRefusals,
		given:   []step{specHeld, specConfirmed, analysisDrafted, func(sc *scene) { sc.an.analysis.SpecRevision = 2 }},
		call:    createAnalysis,
		want:    store.NotFound,
	},
	{
		name:    "an unconfirmed revision",
		promise: createAnalysisRefusals,
		given:   []step{specHeld, specConfirmed, specUpdated, analysisDrafted, func(sc *scene) { sc.an.analysis.SpecRevision = 2 }},
		call:    createAnalysis,
		want:    store.Unconfirmed,
		then:    []step{analysisAbsent},
	},
	{
		name:    "id collision",
		promise: createAnalysisRefusals,
		given:   []step{analysisHeld, analysisDrafted, func(sc *scene) { sc.an.analysis.Id = sc.an.heldAnalysis.GetId() }},
		call:    createAnalysis,
		want:    store.AlreadyExists,
		then:    []step{heldAnalysisReadsBack},
	},
}

var getAnalysisCases = []storeCase{
	{
		name:    "returns the analysis as written",
		promise: "GetAnalysis returns one analysis of a topic.",
		given:   []step{analysisHeld},
		call:    getHeldAnalysis,
		then:    []step{func(sc *scene) { assertRecord(sc, sc.got, sc.an.heldAnalysis) }},
	},
	{
		name:    "another topic's analysis",
		promise: "NotFound if the topic holds no such analysis.",
		given:   []step{analysisHeld},
		call: func(sc *scene) (err error) {
			sc.got, err = sc.as.GetAnalysis(sc.ctx, store.NewID(store.TopicID), sc.an.heldAnalysis.GetId())
			return err
		},
		want: store.NotFound,
	},
}

var analysisRunnerCases = []storeCase{
	{
		name:    "the runner it was created with",
		promise: "AnalysisRunner returns the runner an analysis was created with.",
		given:   []step{analysisHeld},
		call: func(sc *scene) error {
			got, err := sc.as.AnalysisRunner(sc.ctx, sc.an.heldAnalysis.GetTopicId(), sc.an.heldAnalysis.GetId())
			if err == nil && got != sc.an.runner {
				sc.t.Fatalf("runner = %q, want %q\n  promise: %s", got, sc.an.runner, sc.c.promise)
			}
			return err
		},
	},
	{
		name:    "another topic's analysis",
		promise: "NotFound if the topic holds no such analysis.",
		given:   []step{analysisHeld},
		call: func(sc *scene) error {
			_, err := sc.as.AnalysisRunner(sc.ctx, store.NewID(store.TopicID), sc.an.heldAnalysis.GetId())
			return err
		},
		want: store.NotFound,
	},
}

var listAnalysesCases = []storeCase{
	{
		name:    "every analysis of the topic, in creation order, of the topic alone",
		promise: "ListAnalyses returns every analysis of a topic, in creation order.",
		given:   []step{analysisHeld},
		call: func(sc *scene) error {
			first, runner := sc.an.heldAnalysis, sc.an.runner
			analysisDrafted(sc)
			second := proto.Clone(sc.an.analysis).(*v1.Analysis)
			sc.must(createAnalysis(sc), "create a second analysis")
			sc.an.heldAnalysis, sc.an.caller = first, runner
			analysisFinished(sc)
			sc.must(updateAnalysis(sc), "finish the first analysis")
			finished := sc.an.analysis
			analysisHeld(sc)
			list, err := sc.as.ListAnalyses(sc.ctx, first.GetTopicId())
			if err == nil {
				assertInOrder(sc, messages(list), finished, second)
			}
			return err
		},
	},
}

var updateAnalysisCases = []storeCase{
	{
		name:    "the runner replaces it whole",
		promise: "UpdateAnalysis replaces an analysis whole with record, posted by callerID.",
		given:   []step{analysisHeld, analysisFinished},
		call:    updateAnalysis,
		then:    []step{analysisReadsBack},
	},
	{
		name:    "another topic's analysis",
		promise: "NotFound if the topic holds no such analysis.",
		given:   []step{analysisHeld, analysisFinished, func(sc *scene) { sc.an.analysis.TopicId = store.NewID(store.TopicID) }},
		call:    updateAnalysis,
		want:    store.NotFound,
		then:    []step{heldAnalysisReadsBack},
	},
	{
		name:    "a caller other than the runner",
		promise: "NotRunner if callerID is not the runner it was created with",
		given:   []step{analysisHeld, analysisFinished, func(sc *scene) { sc.an.caller = store.NewID(store.UserID) }},
		call:    updateAnalysis,
		want:    store.NotRunner,
		then:    []step{heldAnalysisReadsBack},
	},
	{
		name:    "a caller other than the runner, once finished",
		promise: "NotRunner if callerID is not the runner it was created with, then Finished if it is no longer Running",
		given: []step{analysisHeld, analysisFinished, func(sc *scene) {
			sc.must(updateAnalysis(sc), "finish the analysis")
			sc.an.heldAnalysis = proto.Clone(sc.an.analysis).(*v1.Analysis)
			sc.an.caller = store.NewID(store.UserID)
		}},
		call: updateAnalysis,
		want: store.NotRunner,
		then: []step{heldAnalysisReadsBack},
	},
	{
		name:    "the runner, once finished",
		promise: "then Finished if it is no longer Running; a refusal stores nothing.",
		given: []step{analysisHeld, analysisFinished, func(sc *scene) {
			sc.must(updateAnalysis(sc), "finish the analysis")
			sc.an.heldAnalysis = proto.Clone(sc.an.analysis).(*v1.Analysis)
			sc.an.analysis.Status = v1.Analysis_Failed
			sc.an.analysis.Error = "posted again"
			sc.an.analysis.Findings = nil
		}},
		call: updateAnalysis,
		want: store.Finished,
		then: []step{heldAnalysisReadsBack},
	},
}

// specDrafted is the first revision of a spec of a topic of its own.
func specDrafted(sc *scene) {
	filter := func(field string, values ...string) *v1.AnalysisFilter {
		return &v1.AnalysisFilter{Field: field, Operator: v1.AnalysisFilter_In, Values: values}
	}
	sc.an.spec = &v1.AnalysisSpec{
		Id:       store.NewID(store.AnalysisSpecID),
		Recorded: timestamppb.New(recordedAt),
		TopicId:  store.NewID(store.TopicID),
		Revision: 1,
		UserId:   store.NewID(store.UserID),
		Question: "Does DPYD*2A raise the odds of grade 3+ toxicity?",
		Selection: &v1.AnalysisSelection{
			RunId:         "run-1",
			SchemaVersion: "1",
			Outcome:       filter("outcome", "grade_3_toxicity"),
			Exposure:      filter("genotype", "DPYD*2A"),
			Comparator:    filter("comparator", "non_carriers"),
			Measure:       v1.AnalysisMeasure_OddsRatio,
		},
		Comparability: &v1.AnalysisComparability{
			Variants: []*v1.AnalysisComparability_Variant{{Name: "DPYD*2A", Raw: []string{"IVS14+1G>A"}}},
			Studies:  []*v1.AnalysisComparability_Study{{PaperId: store.NewID(store.PaperID), RowId: "row-1"}},
		},
		Plan: []*v1.AnalysisStep{{Step: "s1", Call: "pool", Params: []*v1.AnalysisStep_Param{{Name: "model", Value: "random_effects"}}}},
	}
	sc.an.topicID = sc.an.spec.GetTopicId()
}

func specHeld(sc *scene) {
	specDrafted(sc)
	sc.must(createSpec(sc), "create the spec")
	sc.an.held = []*v1.AnalysisSpec{proto.Clone(sc.an.spec).(*v1.AnalysisSpec)}
}

// secondSpecHeld is a second spec of the held spec's topic; held holds its
// revisions from here on.
func secondSpecHeld(sc *scene) {
	topicID := sc.an.topicID
	specDrafted(sc)
	sc.an.spec.TopicId, sc.an.topicID = topicID, topicID
	sc.must(createSpec(sc), "create a second spec")
	sc.an.held = []*v1.AnalysisSpec{proto.Clone(sc.an.spec).(*v1.AnalysisSpec)}
}

// specEdited is the next revision of the held spec, its question and plan
// changed.
func specEdited(sc *scene) {
	s := proto.Clone(sc.an.held[len(sc.an.held)-1]).(*v1.AnalysisSpec)
	s.Revision++
	s.Recorded = timestamppb.New(recordedAt.Add(time.Second))
	s.Question = "Does DPYD*2A raise the odds of any toxicity?"
	s.Plan = append(s.Plan, &v1.AnalysisStep{Step: "s2", Call: "heterogeneity"})
	s.Changes = []*v1.AnalysisSpec_Change{
		{Part: v1.AnalysisSpec_Question, Kind: v1.AnalysisSpec_Change_Changed},
		{Part: v1.AnalysisSpec_Step, Key: "s2", Kind: v1.AnalysisSpec_Change_Added},
	}
	sc.an.spec = s
}

// specUpdated stores specEdited's revision.
func specUpdated(sc *scene) {
	specEdited(sc)
	sc.must(updateSpec(sc), "update the spec")
	sc.an.held = append(sc.an.held, proto.Clone(sc.an.spec).(*v1.AnalysisSpec))
}

func sameSpecID(sc *scene) {
	sc.an.spec.Id = sc.an.held[0].GetId()
	sc.an.spec.TopicId = sc.an.held[0].GetTopicId()
}

// confirmationDrafted confirms the held spec's latest revision.
func confirmationDrafted(sc *scene) {
	s := sc.an.spec
	if len(sc.an.held) > 0 {
		s = sc.an.held[len(sc.an.held)-1]
	}
	sc.an.confirmation = &v1.AnalysisConfirmation{
		Recorded:       timestamppb.New(recordedAt),
		TopicId:        s.GetTopicId(),
		AnalysisSpecId: s.GetId(),
		Revision:       s.GetRevision(),
		UserId:         store.NewID(store.UserID),
	}
}

func specConfirmed(sc *scene) {
	confirmationDrafted(sc)
	sc.must(setConfirmation(sc), "confirm the spec")
}

func readRevision(r uint32) step { return func(sc *scene) { sc.an.revision = r } }

// analysisDrafted is a Running analysis of the held spec's revision 1, bound
// to a runner of its own.
func analysisDrafted(sc *scene) {
	s := sc.an.held[0]
	sc.an.runner = store.NewID(store.UserID)
	sc.an.caller = sc.an.runner
	sc.an.analysis = &v1.Analysis{
		Id:             store.NewID(store.AnalysisID),
		Recorded:       timestamppb.New(recordedAt),
		TopicId:        s.GetTopicId(),
		AnalysisSpecId: s.GetId(),
		SpecRevision:   1,
		UserId:         store.NewID(store.UserID),
		Sandbox:        v1.AnalysisSandbox_StatsPython,
		Status:         v1.Analysis_Running,
	}
}

func analysisHeld(sc *scene) {
	specHeld(sc)
	specConfirmed(sc)
	analysisDrafted(sc)
	sc.must(createAnalysis(sc), "create the analysis")
	sc.an.heldAnalysis = proto.Clone(sc.an.analysis).(*v1.Analysis)
}

// analysisFinished is the held analysis as its runner posts it Complete.
func analysisFinished(sc *scene) {
	a := proto.Clone(sc.an.heldAnalysis).(*v1.Analysis)
	a.Recorded = timestamppb.New(recordedAt.Add(time.Minute))
	a.Status = v1.Analysis_Complete
	a.Receipt = &v1.AnalysisReceipt{
		Manifest: "sha256:00",
		Library:  "stats-0.1.0",
		Fits:     []*v1.AnalysisReceipt_Fit{{SpecRevision: 1, Time: timestamppb.New(recordedAt)}},
		Values:   []*v1.AnalysisReceipt_Value{{Ref: "s1/estimate", Value: "3.21"}},
	}
	a.Findings = []*v1.AnalysisFinding{{
		Kind:      v1.AnalysisFinding_Narrative,
		Narrative: &v1.AnalysisNarrative{Text: "The pooled odds ratio is {s1/estimate}."},
	}}
	sc.an.analysis = a
}

func createSpec(sc *scene) error {
	return sc.as.CreateAnalysisSpec(sc.ctx, proto.Clone(sc.an.spec).(*v1.AnalysisSpec))
}

func updateSpec(sc *scene) error {
	return sc.as.UpdateAnalysisSpec(sc.ctx, proto.Clone(sc.an.spec).(*v1.AnalysisSpec))
}

func getSpec(sc *scene) (err error) {
	id := sc.an.spec.GetId()
	if len(sc.an.held) > 0 {
		id = sc.an.held[0].GetId()
	}
	sc.got, err = sc.as.GetAnalysisSpec(sc.ctx, sc.an.topicID, id, sc.an.revision)
	return err
}

func setConfirmation(sc *scene) error {
	return sc.as.SetAnalysisConfirmation(sc.ctx, proto.Clone(sc.an.confirmation).(*v1.AnalysisConfirmation))
}

func createAnalysis(sc *scene) error {
	return sc.as.CreateAnalysis(sc.ctx, proto.Clone(sc.an.analysis).(*v1.Analysis), sc.an.runner)
}

func updateAnalysis(sc *scene) error {
	return sc.as.UpdateAnalysis(sc.ctx, sc.an.caller, proto.Clone(sc.an.analysis).(*v1.Analysis))
}

func getHeldAnalysis(sc *scene) (err error) {
	sc.got, err = sc.as.GetAnalysis(sc.ctx, sc.an.heldAnalysis.GetTopicId(), sc.an.heldAnalysis.GetId())
	return err
}

// gotRevision holds the read to the held revision at index i, carrying
// confirmation.
func gotRevision(i int, confirmation *v1.AnalysisConfirmation) step {
	return func(sc *scene) {
		sc.t.Helper()
		want := proto.Clone(sc.an.held[i]).(*v1.AnalysisSpec)
		want.Confirmation = confirmation
		assertRecord(sc, sc.got, want)
	}
}

// specReadsBack reads the call's revision back as written, at its revision
// and as the latest.
func specReadsBack(sc *scene) {
	sc.t.Helper()
	for _, r := range []uint32{sc.an.spec.GetRevision(), 0} {
		var err error
		sc.got, err = sc.as.GetAnalysisSpec(sc.ctx, sc.an.spec.GetTopicId(), sc.an.spec.GetId(), r)
		sc.must(err, "read the spec back")
		assertRecord(sc, sc.got, sc.an.spec)
	}
}

// heldSpecReadsBack reads the first held revision back unchanged.
func heldSpecReadsBack(sc *scene) {
	sc.t.Helper()
	var err error
	h := sc.an.held[0]
	sc.got, err = sc.as.GetAnalysisSpec(sc.ctx, h.GetTopicId(), h.GetId(), 1)
	sc.must(err, "read the held spec back")
	assertRecord(sc, sc.got, h)
}

// latestIsHeld reads the latest revision back as the last held.
func latestIsHeld(sc *scene) {
	sc.t.Helper()
	sc.an.revision = 0
	sc.must(getSpec(sc), "read the latest revision")
	gotRevision(len(sc.an.held)-1, nil)(sc)
}

// firstRevisionUnconfirmed reads revision 1 back with no confirmation.
func firstRevisionUnconfirmed(sc *scene) {
	sc.t.Helper()
	sc.must(getSpec(sc), "read revision 1")
	gotRevision(0, nil)(sc)
}

func confirmationReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getSpec(sc), "read the confirmed revision")
	gotRevision(0, sc.an.confirmation)(sc)
}

func analysisReadsBack(sc *scene) {
	sc.t.Helper()
	var err error
	sc.got, err = sc.as.GetAnalysis(sc.ctx, sc.an.analysis.GetTopicId(), sc.an.analysis.GetId())
	sc.must(err, "read the analysis back")
	assertRecord(sc, sc.got, sc.an.analysis)
}

func heldAnalysisReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getHeldAnalysis(sc), "read the held analysis back")
	assertRecord(sc, sc.got, sc.an.heldAnalysis)
}

func analysisAbsent(sc *scene) {
	sc.t.Helper()
	_, err := sc.as.GetAnalysis(sc.ctx, sc.an.analysis.GetTopicId(), sc.an.analysis.GetId())
	assertKind(sc, err, store.NotFound)
}
