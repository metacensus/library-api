package storetest

import (
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// paperFilterScene is what a RunRuns case drafts and stores as a topic's paper
// filters.
type paperFilterScene struct {
	draft    *v1.PaperFilter   // the revision the call under test writes
	held     []*v1.PaperFilter // the filter's stored revisions, oldest first
	revision uint32            // the revision GetPaperFilter reads
	topicID  string            // the topic a read is addressed to, when not the filter's
}

const (
	createPaperFilterRefusals = "InvalidContent if the id is not a paper filter id or the revision is not 1. AlreadyExists on id collision."
	updatePaperFilterPromise  = "UpdatePaperFilter persists record as the filter's next revision, keeping every earlier one."
	updatePaperFilterRefusals = "NotFound if the topic holds no such filter. StaleRevision if record's revision is not one more than the filter's latest; a refusal stores nothing."
	getPaperFilterRefusals    = "NotFound if the topic holds no such filter or the filter no such revision."
)

var createPaperFilterCases = []storeCase{
	{
		name:    "persists the first revision",
		promise: "CreatePaperFilter persists a paper filter's first revision.",
		given:   []step{paperFilterDrafted},
		call:    createPaperFilter,
		then:    []step{paperFilterReadsBack},
	},
	{
		name:    "not a paper filter id",
		promise: createPaperFilterRefusals,
		given:   []step{paperFilterDrafted, func(sc *scene) { sc.pf.draft.Id = store.NewID(store.AnalysisSpecID) }},
		call:    createPaperFilter,
		want:    store.InvalidContent,
	},
	{
		name:    "a revision other than 1",
		promise: createPaperFilterRefusals,
		given:   []step{paperFilterDrafted, func(sc *scene) { sc.pf.draft.Revision = 2 }},
		call:    createPaperFilter,
		want:    store.InvalidContent,
	},
	{
		name:    "id collision",
		promise: createPaperFilterRefusals,
		given: []step{paperFilterHeld, paperFilterDrafted, func(sc *scene) {
			sc.pf.draft.Id, sc.pf.draft.TopicId = sc.pf.held[0].GetId(), sc.pf.held[0].GetTopicId()
		}},
		call: createPaperFilter,
		want: store.AlreadyExists,
		then: []step{latestPaperFilterIsHeld},
	},
	{
		name:    "the id of another topic's filter",
		promise: "keys a paper filter by its id under the topic_id it is given",
		given:   []step{paperFilterHeld, paperFilterDrafted, func(sc *scene) { sc.pf.draft.Id = sc.pf.held[0].GetId() }},
		call:    createPaperFilter,
		then:    []step{paperFilterReadsBack, latestPaperFilterIsHeld},
	},
}

var updatePaperFilterCases = []storeCase{
	{
		name:    "the next revision, keeping the earlier",
		promise: updatePaperFilterPromise,
		given:   []step{paperFilterHeld, paperFilterEdited},
		call:    updatePaperFilter,
		then:    []step{paperFilterReadsBack, readPaperFilter(1), firstPaperFilterRead},
	},
	{
		name:    "another topic's filter",
		promise: updatePaperFilterRefusals,
		given:   []step{paperFilterHeld, paperFilterEdited, func(sc *scene) { sc.pf.draft.TopicId = store.NewID(store.TopicID) }},
		call:    updatePaperFilter,
		want:    store.NotFound,
		then:    []step{latestPaperFilterIsHeld},
	},
	{
		name:    "the latest revision again",
		promise: updatePaperFilterRefusals,
		given:   []step{paperFilterHeld, paperFilterEdited, func(sc *scene) { sc.pf.draft.Revision = 1 }},
		call:    updatePaperFilter,
		want:    store.StaleRevision,
		then:    []step{latestPaperFilterIsHeld},
	},
	{
		name:    "a revision past the next",
		promise: updatePaperFilterRefusals,
		given:   []step{paperFilterHeld, paperFilterEdited, func(sc *scene) { sc.pf.draft.Revision = 3 }},
		call:    updatePaperFilter,
		want:    store.StaleRevision,
		then:    []step{latestPaperFilterIsHeld},
	},
}

var getPaperFilterCases = []storeCase{
	{
		name:    "an earlier revision",
		promise: "GetPaperFilter returns a paper filter at revision",
		given:   []step{paperFilterHeld, paperFilterUpdated, readPaperFilter(1)},
		call:    getPaperFilter,
		then:    []step{gotPaperFilter(0)},
	},
	{
		name:    "the latest when revision is 0",
		promise: "or at its latest when revision is 0.",
		given:   []step{paperFilterHeld, paperFilterUpdated, readPaperFilter(0)},
		call:    getPaperFilter,
		then:    []step{gotPaperFilter(1)},
	},
	{
		name:    "an unknown filter",
		promise: getPaperFilterRefusals,
		given:   []step{paperFilterDrafted, func(sc *scene) { sc.pf.held = []*v1.PaperFilter{sc.pf.draft} }},
		call:    getPaperFilter,
		want:    store.NotFound,
	},
	{
		name:    "another topic's filter",
		promise: getPaperFilterRefusals,
		given:   []step{paperFilterHeld, func(sc *scene) { sc.pf.topicID = store.NewID(store.TopicID) }},
		call:    getPaperFilter,
		want:    store.NotFound,
	},
	{
		name:    "a revision the filter does not hold",
		promise: getPaperFilterRefusals,
		given:   []step{paperFilterHeld, readPaperFilter(2)},
		call:    getPaperFilter,
		want:    store.NotFound,
	},
}

var listPaperFiltersCases = []storeCase{
	{
		name:    "each at its latest, in creation order, of the topic alone",
		promise: "ListPaperFilters returns each of a topic's paper filters at its latest revision, in creation order.",
		given:   []step{paperFilterHeld, paperFilterUpdated},
		call: func(sc *scene) error {
			first := sc.pf.held[1]
			paperFilterDrafted(sc)
			sc.pf.draft.TopicId = first.GetTopicId()
			sc.must(createPaperFilter(sc), "create a second filter")
			second := sc.pf.draft
			paperFilterDrafted(sc)
			sc.must(createPaperFilter(sc), "create a filter of another topic")
			list, err := sc.runs.ListPaperFilters(sc.ctx, first.GetTopicId())
			if err == nil {
				assertInOrder(sc, messages(list), first, second)
			}
			return err
		},
	},
}

// paperFilterDrafted is a first revision of a topic of its own, keeping one
// paper of two.
func paperFilterDrafted(sc *scene) {
	sc.pf.draft = &v1.PaperFilter{
		Id:               store.NewID(store.PaperFilterID),
		Recorded:         timestamppb.New(recordedAt),
		TopicId:          store.NewID(store.TopicID),
		Revision:         1,
		UserId:           store.NewID(store.UserID),
		Name:             "Metal foil",
		RunId:            store.NewID(store.RunID),
		ApprovedRevision: 1,
		SchemaVersion:    "s001",
		Filters:          []*v1.AnalysisFilter{{Field: "material", Operator: v1.AnalysisFilter_In, Values: []string{"foil"}}},
		Papers: []*v1.PaperFilter_Paper{
			{PaperId: store.NewID(store.PaperID), Outcome: v1.PaperFilter_Paper_Kept, RowIds: []string{"batch/1"}},
			{PaperId: store.NewID(store.PaperID), Outcome: v1.PaperFilter_Paper_Filtered, DroppedBy: []string{"material"}},
		},
	}
}

func paperFilterHeld(sc *scene) {
	paperFilterDrafted(sc)
	sc.must(createPaperFilter(sc), "create the filter")
	sc.pf.held = []*v1.PaperFilter{proto.Clone(sc.pf.draft).(*v1.PaperFilter)}
}

// paperFilterEdited is the held filter's next revision, renamed and keeping
// both papers.
func paperFilterEdited(sc *scene) {
	f := proto.Clone(sc.pf.held[len(sc.pf.held)-1]).(*v1.PaperFilter)
	f.Revision++
	f.Recorded = timestamppb.New(recordedAt.Add(time.Second))
	f.Name = "Any material"
	f.ApprovedRevision++
	f.Filters = nil
	f.Papers[1] = &v1.PaperFilter_Paper{PaperId: f.GetPapers()[1].GetPaperId(), Outcome: v1.PaperFilter_Paper_Kept, RowIds: []string{"batch/2"}}
	sc.pf.draft = f
}

// paperFilterUpdated stores paperFilterEdited's revision.
func paperFilterUpdated(sc *scene) {
	paperFilterEdited(sc)
	sc.must(updatePaperFilter(sc), "update the filter")
	sc.pf.held = append(sc.pf.held, proto.Clone(sc.pf.draft).(*v1.PaperFilter))
}

func readPaperFilter(r uint32) step { return func(sc *scene) { sc.pf.revision = r } }

func createPaperFilter(sc *scene) error {
	return sc.runs.CreatePaperFilter(sc.ctx, proto.Clone(sc.pf.draft).(*v1.PaperFilter))
}

func updatePaperFilter(sc *scene) error {
	return sc.runs.UpdatePaperFilter(sc.ctx, proto.Clone(sc.pf.draft).(*v1.PaperFilter))
}

// getPaperFilter reads the held filter at the scene's revision, under the
// scene's topic or else its own.
func getPaperFilter(sc *scene) (err error) {
	held := sc.pf.held[0]
	topicID := held.GetTopicId()
	if sc.pf.topicID != "" {
		topicID = sc.pf.topicID
	}
	sc.got, err = sc.runs.GetPaperFilter(sc.ctx, topicID, held.GetId(), sc.pf.revision)
	return err
}

func gotPaperFilter(i int) step {
	return func(sc *scene) {
		sc.t.Helper()
		assertRecord(sc, sc.got, sc.pf.held[i])
	}
}

// paperFilterReadsBack reads the call's revision back as written, at its
// revision and as the latest.
func paperFilterReadsBack(sc *scene) {
	sc.t.Helper()
	for _, r := range []uint32{sc.pf.draft.GetRevision(), 0} {
		got, err := sc.runs.GetPaperFilter(sc.ctx, sc.pf.draft.GetTopicId(), sc.pf.draft.GetId(), r)
		sc.must(err, "read the filter back")
		assertRecord(sc, got, sc.pf.draft)
	}
}

func firstPaperFilterRead(sc *scene) {
	sc.t.Helper()
	sc.must(getPaperFilter(sc), "read the first revision")
	gotPaperFilter(0)(sc)
}

// latestPaperFilterIsHeld reads the latest revision back as the last held.
func latestPaperFilterIsHeld(sc *scene) {
	sc.t.Helper()
	sc.pf.revision = 0
	sc.must(getPaperFilter(sc), "read the latest revision")
	gotPaperFilter(len(sc.pf.held) - 1)(sc)
}
