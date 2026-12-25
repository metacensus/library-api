package memstore

import (
	"context"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

// run is one run and what it holds, each in the order it was created: its
// approved revisions, oldest first, and each member's conversation, by user id,
// in seq order.
type run struct {
	run          *v1.Run
	results      []*v1.Result
	vocabularies []*v1.Vocabulary
	reviewSets   []*v1.ReviewSet
	judgments    []*v1.Judgment
	approved     []*v1.ApprovedRun
	chats        map[string][]*v1.RunChatMessage
}

// latestApproved is the revision of the run's latest approved version, 0 when
// none is saved.
func (r *run) latestApproved() uint32 { return uint32(len(r.approved)) } //nolint:gosec // revisions fit far under 2^32

// heldRun is the topic's run, or NotFound.
func (s *Store) heldRun(topicID, runID string) (*run, error) {
	r, ok := s.runs[runID]
	if !ok || r.run.GetTopicId() != topicID {
		return nil, store.NotFound
	}
	return r, nil
}

// minted reports whether id names any record of a run s holds.
func (s *Store) minted(id string) bool {
	for _, r := range s.runs {
		if r.run.GetId() == id ||
			slices.ContainsFunc(r.results, func(m *v1.Result) bool { return m.GetId() == id }) ||
			slices.ContainsFunc(r.vocabularies, func(m *v1.Vocabulary) bool { return m.GetId() == id }) ||
			slices.ContainsFunc(r.reviewSets, func(m *v1.ReviewSet) bool { return m.GetId() == id }) ||
			slices.ContainsFunc(r.judgments, func(m *v1.Judgment) bool { return m.GetId() == id }) {
			return true
		}
	}
	return false
}

// child is the topic's run that record names, once record's id is fresh.
func (s *Store) child(topicID, runID, id string) (*run, error) {
	r, err := s.heldRun(topicID, runID)
	if err != nil {
		return nil, err
	}
	if s.minted(id) {
		return nil, store.AlreadyExists
	}
	return r, nil
}

// open is child's, once the run is not complete.
func (s *Store) open(topicID, runID, id string) (*run, error) {
	r, err := s.child(topicID, runID, id)
	if err == nil && slices.ContainsFunc(r.reviewSets, func(m *v1.ReviewSet) bool { return m.GetPaperId() == "" }) {
		return nil, store.Finished
	}
	return r, err
}

func clones[M proto.Message](list []M, keep func(M) bool) []M {
	out := []M{}
	for _, m := range list {
		if keep(m) {
			out = append(out, proto.Clone(m).(M))
		}
	}
	return out
}

func (s *Store) CreateRun(_ context.Context, record *v1.Run) error {
	if s.minted(record.GetId()) {
		return store.AlreadyExists
	}
	s.runs[record.GetId()] = &run{run: proto.Clone(record).(*v1.Run), chats: map[string][]*v1.RunChatMessage{}}
	s.runOrder = append(s.runOrder, record.GetId())
	return nil
}

func (s *Store) GetRun(_ context.Context, topicID, runID string) (*v1.Run, error) {
	r, err := s.heldRun(topicID, runID)
	if err != nil {
		return nil, err
	}
	return proto.Clone(r.run).(*v1.Run), nil
}

func (s *Store) ListRuns(_ context.Context, topicID string) ([]*v1.Run, error) {
	out := []*v1.Run{}
	for _, id := range s.runOrder {
		if r := s.runs[id]; r.run.GetTopicId() == topicID {
			out = append(out, proto.Clone(r.run).(*v1.Run))
		}
	}
	return out, nil
}

func (s *Store) HoldsCell(_ context.Context, topicID, runID string, cell *v1.AnalysisCell) (bool, error) {
	r, err := s.heldRun(topicID, runID)
	if store.KindOf(err) == store.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, res := range r.results {
		for _, row := range res.GetRows() {
			if row.GetKey() == cell.GetRowId() && slices.ContainsFunc(row.GetCells(), func(c *v1.ResultCell) bool { return c.GetField() == cell.GetField() }) {
				return true, nil
			}
		}
	}
	return false, nil
}

func (s *Store) CreateResult(_ context.Context, record *v1.Result) error {
	r, err := s.open(record.GetTopicId(), record.GetRunId(), record.GetId())
	if err != nil {
		return err
	}
	if slices.ContainsFunc(r.results, func(m *v1.Result) bool { return m.GetPaperId() == record.GetPaperId() }) {
		return store.AlreadyExists
	}
	r.results = append(r.results, proto.Clone(record).(*v1.Result))
	return nil
}

func (s *Store) GetResult(_ context.Context, topicID, runID, resultID string) (*v1.Result, error) {
	r, err := s.heldRun(topicID, runID)
	if err != nil {
		return nil, err
	}
	m := find(r.results, func(m *v1.Result) bool { return m.GetId() == resultID })
	if m == nil {
		return nil, store.NotFound
	}
	return proto.Clone(m).(*v1.Result), nil
}

func (s *Store) ListResults(_ context.Context, topicID, runID, paperID string) ([]*v1.Result, error) {
	r, err := s.heldRun(topicID, runID)
	if err != nil {
		return []*v1.Result{}, nil
	}
	return clones(r.results, func(m *v1.Result) bool { return paperID == "" || m.GetPaperId() == paperID }), nil
}

func (s *Store) ListResultSummaries(ctx context.Context, topicID, runID, paperID string) ([]*v1.ResultSummary, error) {
	results, err := s.ListResults(ctx, topicID, runID, paperID)
	if err != nil {
		return nil, err
	}
	return summaries(results), nil
}

// summaries is each result as the summary of it; the rows are counted, not kept.
func summaries(results []*v1.Result) []*v1.ResultSummary {
	items := make([]*v1.ResultSummary, len(results))
	for i, r := range results {
		items[i] = &v1.ResultSummary{
			Id:            r.GetId(),
			Recorded:      r.GetRecorded(),
			PaperId:       r.GetPaperId(),
			SchemaVersion: r.GetSchemaVersion(),
			Rows:          uint32(len(r.GetRows())), //nolint:gosec // a result's rows fit a body far under 2^32
		}
	}
	return items
}

func (s *Store) CreateVocabulary(_ context.Context, record *v1.Vocabulary) error {
	r, err := s.open(record.GetTopicId(), record.GetRunId(), record.GetId())
	if err != nil {
		return err
	}
	if slices.ContainsFunc(r.vocabularies, func(m *v1.Vocabulary) bool { return m.GetName() == record.GetName() }) {
		return store.AlreadyExists
	}
	r.vocabularies = append(r.vocabularies, proto.Clone(record).(*v1.Vocabulary))
	return nil
}

func (s *Store) ListVocabularies(_ context.Context, topicID, runID, name string) ([]*v1.Vocabulary, error) {
	r, err := s.heldRun(topicID, runID)
	if err != nil {
		return []*v1.Vocabulary{}, nil
	}
	return clones(r.vocabularies, func(m *v1.Vocabulary) bool { return name == "" || m.GetName() == name }), nil
}

func (s *Store) CreateReviewSet(_ context.Context, record *v1.ReviewSet) error {
	r, err := s.open(record.GetTopicId(), record.GetRunId(), record.GetId())
	if err != nil {
		return err
	}
	if record.GetPaperId() == "" {
		return store.InvalidContent
	}
	if slices.ContainsFunc(r.reviewSets, func(m *v1.ReviewSet) bool { return m.GetPaperId() == record.GetPaperId() }) {
		return store.AlreadyExists
	}
	r.reviewSets = append(r.reviewSets, proto.Clone(record).(*v1.ReviewSet))
	return nil
}

func (s *Store) CompleteRun(_ context.Context, record *v1.ReviewSet, seal *v1.Seal) error {
	r, err := s.open(record.GetTopicId(), record.GetRunId(), record.GetId())
	if err != nil {
		return err
	}
	if record.GetPaperId() != "" {
		return store.InvalidContent
	}
	sets := append(slices.Clone(r.reviewSets), record)
	if err := store.CheckSeal(seal, r.run, r.results, r.vocabularies, sets); err != nil {
		return err
	}
	r.reviewSets = append(r.reviewSets, proto.Clone(record).(*v1.ReviewSet))
	r.run = proto.Clone(r.run).(*v1.Run)
	r.run.Seal = proto.Clone(seal).(*v1.Seal)
	return nil
}

func (s *Store) ListReviewSets(_ context.Context, topicID, runID, paperID string) ([]*v1.ReviewSet, error) {
	r, err := s.heldRun(topicID, runID)
	if err != nil {
		return []*v1.ReviewSet{}, nil
	}
	return clones(r.reviewSets, func(m *v1.ReviewSet) bool { return paperID == "" || m.GetPaperId() == paperID }), nil
}

func (s *Store) CreateJudgment(_ context.Context, record *v1.Judgment) error {
	r, err := s.child(record.GetTopicId(), record.GetRunId(), record.GetId())
	if err != nil {
		return err
	}
	r.judgments = append(r.judgments, proto.Clone(record).(*v1.Judgment))
	return nil
}

func (s *Store) ListJudgments(_ context.Context, topicID, runID, userID, itemKey string) ([]*v1.Judgment, error) {
	r, err := s.heldRun(topicID, runID)
	if err != nil {
		return []*v1.Judgment{}, nil
	}
	return clones(r.judgments, func(m *v1.Judgment) bool {
		return (userID == "" || m.GetUserId() == userID) && (itemKey == "" || m.GetItemKey() == itemKey)
	}), nil
}

func (s *Store) GetApprovedRun(_ context.Context, topicID, runID string, revision uint32) (*v1.ApprovedRun, error) {
	r, err := s.heldRun(topicID, runID)
	if err != nil {
		return nil, err
	}
	if revision == 0 {
		revision = r.latestApproved()
	}
	switch {
	case revision == 0:
		return &v1.ApprovedRun{TopicId: topicID, RunId: runID}, nil
	case revision > r.latestApproved():
		return nil, store.NotFound
	}
	return proto.Clone(r.approved[revision-1]).(*v1.ApprovedRun), nil
}

func (s *Store) UpdateApprovedRun(_ context.Context, record *v1.ApprovedRun, expectedRevision uint32) error {
	r, err := s.heldRun(record.GetTopicId(), record.GetRunId())
	switch {
	case err != nil:
		return err
	case r.run.GetSeal() == nil:
		return store.Incomplete
	case expectedRevision != r.latestApproved():
		return store.StaleRevision
	}
	record.Revision = expectedRevision + 1
	r.approved = append(r.approved, proto.Clone(record).(*v1.ApprovedRun))
	return nil
}

// paperFilter is the topic's filter's revisions, oldest first, or nil.
func (s *Store) paperFilter(topicID, id string) []*v1.PaperFilter {
	return find(s.paperFilters, func(revs []*v1.PaperFilter) bool {
		return revs[0].GetTopicId() == topicID && revs[0].GetId() == id
	})
}

func (s *Store) CreatePaperFilter(_ context.Context, record *v1.PaperFilter) error {
	if _, err := store.ParseID(store.PaperFilterID, record.GetId()); err != nil {
		return err
	}
	if record.GetRevision() != 1 {
		return store.InvalidContent
	}
	if slices.ContainsFunc(s.paperFilters, func(revs []*v1.PaperFilter) bool { return revs[0].GetId() == record.GetId() }) {
		return store.AlreadyExists
	}
	s.paperFilters = append(s.paperFilters, []*v1.PaperFilter{clone(record)})
	return nil
}

func (s *Store) UpdatePaperFilter(_ context.Context, record *v1.PaperFilter) error {
	i := slices.IndexFunc(s.paperFilters, func(revs []*v1.PaperFilter) bool {
		return revs[0].GetTopicId() == record.GetTopicId() && revs[0].GetId() == record.GetId()
	})
	if i < 0 {
		return store.NotFound
	}
	if record.GetRevision() != uint32(len(s.paperFilters[i]))+1 { //nolint:gosec // revisions fit far under 2^32
		return store.StaleRevision
	}
	s.paperFilters[i] = append(s.paperFilters[i], clone(record))
	return nil
}

func (s *Store) GetPaperFilter(_ context.Context, topicID, paperFilterID string, revision uint32) (*v1.PaperFilter, error) {
	revs := s.paperFilter(topicID, paperFilterID)
	if revision == 0 {
		revision = uint32(len(revs)) //nolint:gosec // revisions fit far under 2^32
	}
	if revision == 0 || int(revision) > len(revs) {
		return nil, store.NotFound
	}
	return clone(revs[revision-1]), nil
}

func (s *Store) ListPaperFilters(_ context.Context, topicID string) ([]*v1.PaperFilter, error) {
	out := []*v1.PaperFilter{}
	for _, revs := range s.paperFilters {
		if revs[0].GetTopicId() == topicID {
			out = append(out, clone(revs[len(revs)-1]))
		}
	}
	return out, nil
}
