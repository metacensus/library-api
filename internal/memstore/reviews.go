package memstore

import (
	"context"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
)

// review is one question's holds, answers and grades, each in the order it
// was first set.
type review struct {
	holds   []*v1.Hold
	answers []*v1.Answer
	grades  []*v1.Grade
}

func (r *review) hold(userID string) *v1.Hold {
	return find(r.holds, func(h *v1.Hold) bool { return h.GetUserId() == userID })
}

func (r *review) grade(userID string) *v1.Grade {
	return find(r.grades, func(g *v1.Grade) bool { return g.GetUserId() == userID })
}

func (r *review) answer(paperID, criterionID, userID string) *v1.Answer {
	return find(r.answers, func(a *v1.Answer) bool {
		return a.GetPaperId() == paperID && a.GetCriterionId() == criterionID && a.GetUserId() == userID
	})
}

// find is the element of list that same selects, or its zero value.
func find[M any](list []M, same func(M) bool) M {
	var none M
	if i := slices.IndexFunc(list, same); i >= 0 {
		return list[i]
	}
	return none
}

// put replaces the element of list that same selects with record, or appends
// it.
func put[M any](list []M, record M, same func(M) bool) []M {
	if i := slices.IndexFunc(list, same); i >= 0 {
		list[i] = record
		return list
	}
	return append(list, record)
}

func (s *Store) CreateMethodology(_ context.Context, record *v1.Methodology) error {
	if _, err := store.ParseID(store.MethodologyID, record.GetId()); err != nil {
		return err
	}
	if record.GetGrade() == nil {
		return store.InvalidContent
	}
	known := func(scaleID string) bool {
		return slices.ContainsFunc(record.GetScales(), func(sc *v1.MethodologyScale) bool { return sc.GetScaleId() == scaleID })
	}
	if !partsAreWellFormed(record) {
		return store.InvalidContent
	}
	if record.GetStrengthScaleId() != "" && !known(record.GetStrengthScaleId()) {
		return store.InvalidContent
	}
	criteria := []*v1.MethodologyCriterion{record.GetGrade()}
	var sawQuestion bool
	for _, g := range record.GetGroups() {
		switch g.GetScope() {
		case v1.MethodologyGroup_Paper:
			if sawQuestion {
				return store.InvalidContent
			}
		case v1.MethodologyGroup_Question:
			sawQuestion = true
		default:
			return store.InvalidContent
		}
		criteria = append(criteria, g.GetCriteria()...)
	}
	for _, c := range criteria {
		if c.GetReason() == v1.MethodologyCriterion_Unspecified || !known(c.GetScaleId()) {
			return store.InvalidContent
		}
	}
	if s.methodology(record.GetId()) != nil {
		return store.AlreadyExists
	}
	s.methodologies = append(s.methodologies, clone(record))
	return nil
}

// partsAreWellFormed reports whether m's scales, groups and criteria, the
// grade criterion included, carry ids of their kind, each once, and whether
// every scale holds an option, at most one not applicable, and every group a
// criterion.
func partsAreWellFormed(m *v1.Methodology) bool {
	seen := map[string]bool{}
	fresh := func(kind store.IDKind, id string) bool {
		_, err := store.ParseID(kind, id)
		ok := err == nil && !seen[id]
		seen[id] = true
		return ok
	}
	for _, sc := range m.GetScales() {
		na := 0
		for _, o := range sc.GetOptions() {
			if o.GetNotApplicable() {
				na++
			}
		}
		if !fresh(store.MethodologyScaleID, sc.GetScaleId()) || len(sc.GetOptions()) == 0 || na > 1 {
			return false
		}
	}
	for _, g := range m.GetGroups() {
		if !fresh(store.MethodologyGroupID, g.GetGroupId()) || len(g.GetCriteria()) == 0 {
			return false
		}
		for _, c := range g.GetCriteria() {
			if !fresh(store.MethodologyCriterionID, c.GetCriterionId()) {
				return false
			}
		}
	}
	return fresh(store.MethodologyCriterionID, m.GetGrade().GetCriterionId())
}

func (s *Store) methodology(id string) *v1.Methodology {
	return find(s.methodologies, func(m *v1.Methodology) bool { return m.GetId() == id })
}

func (s *Store) GetMethodology(_ context.Context, id string) (*v1.Methodology, error) {
	m := s.methodology(id)
	if m == nil {
		return nil, store.NotFound
	}
	return clone(m), nil
}

func (s *Store) ListMethodologies(_ context.Context) ([]*v1.Methodology, error) {
	out := make([]*v1.Methodology, len(s.methodologies))
	for i, m := range s.methodologies {
		out[i] = clone(m)
	}
	return out, nil
}

func (s *Store) CreateQuestion(_ context.Context, record *v1.Question) error {
	if _, err := store.ParseID(store.QuestionID, record.GetId()); err != nil {
		return err
	}
	if s.methodology(record.GetMethodologyId()) == nil {
		return store.InvalidContent
	}
	if slices.ContainsFunc(s.questions, func(q *v1.Question) bool { return q.GetId() == record.GetId() }) {
		return store.AlreadyExists
	}
	q := clone(record)
	q.Holders = nil
	s.questions = append(s.questions, q)
	s.reviews[q.GetId()] = &review{}
	return nil
}

// question is the stored question of a topic, without its holders.
func (s *Store) question(topicID, questionID string) *v1.Question {
	return find(s.questions, func(q *v1.Question) bool { return q.GetId() == questionID && q.GetTopicId() == topicID })
}

// holders are the question's holds whose held is true, oldest first, each
// with submitted taken from that member's grade.
func (s *Store) holders(q *v1.Question) []*v1.Hold {
	var out []*v1.Hold
	rv := s.reviews[q.GetId()]
	for _, h := range rv.holds {
		if h.GetHeld() {
			h = clone(h)
			h.Submitted = rv.grade(h.GetUserId()).GetSubmitted()
			out = append(out, h)
		}
	}
	return out
}

// filled returns q as a read answers it: a copy with holders.
func (s *Store) filled(q *v1.Question) *v1.Question {
	q = clone(q)
	q.Holders = s.holders(q)
	return q
}

func (s *Store) GetQuestion(_ context.Context, topicID, questionID string) (*v1.Question, error) {
	q := s.question(topicID, questionID)
	if q == nil {
		return nil, store.NotFound
	}
	return s.filled(q), nil
}

func (s *Store) ListQuestions(_ context.Context, topicID string) ([]*v1.Question, error) {
	var out []*v1.Question
	for _, q := range s.questions {
		if q.GetTopicId() == topicID {
			out = append(out, s.filled(q))
		}
	}
	return out, nil
}

func (s *Store) SetQuestionPaperFilter(_ context.Context, topicID, questionID string, revision *v1.PaperFilterRevision, paperIDs []string) (*v1.Question, error) {
	q := s.question(topicID, questionID)
	if q == nil {
		return nil, store.NotFound
	}
	if slices.ContainsFunc(s.reviews[q.GetId()].grades, func(g *v1.Grade) bool { return g.GetSubmitted() != nil }) {
		return nil, store.Submitted
	}
	q.PaperFilter = clone(revision)
	q.PaperIds = slices.Clone(paperIDs)
	return s.filled(q), nil
}

func (s *Store) SetHold(_ context.Context, record *v1.Hold) error {
	q := s.question(record.GetTopicId(), record.GetQuestionId())
	if q == nil {
		return store.NotFound
	}
	rv := s.reviews[q.GetId()]
	if !record.GetHeld() {
		if rv.hold(record.GetUserId()) == nil {
			return nil
		}
		if rv.grade(record.GetUserId()).GetSubmitted() != nil {
			return store.Submitted
		}
	}
	rv.holds = put(rv.holds, clone(record), func(h *v1.Hold) bool { return h.GetUserId() == record.GetUserId() })
	return nil
}

// criterion is the criterion of m with id, and the scope of the group it sits
// in.
func criterion(m *v1.Methodology, id string) (*v1.MethodologyCriterion, v1.MethodologyGroup_Scope) {
	for _, g := range m.GetGroups() {
		for _, c := range g.GetCriteria() {
			if c.GetCriterionId() == id {
				return c, g.GetScope()
			}
		}
	}
	return nil, v1.MethodologyGroup_Unspecified
}

// onScale reports whether value is an option of the scale of m named scaleID.
func onScale(m *v1.Methodology, scaleID, value string) bool {
	for _, sc := range m.GetScales() {
		if sc.GetScaleId() == scaleID {
			return slices.ContainsFunc(sc.GetOptions(), func(o *v1.MethodologyOption) bool { return o.GetValue() == value })
		}
	}
	return false
}

// writable is the question a user may write to, and its review: NotHolder if
// the user does not hold it, Submitted once they have submitted.
func (s *Store) writable(topicID, questionID, userID string) (*v1.Question, *review, error) {
	q := s.question(topicID, questionID)
	if q == nil {
		return nil, nil, store.NotFound
	}
	rv := s.reviews[q.GetId()]
	if h := rv.hold(userID); h == nil || !h.GetHeld() {
		return nil, nil, store.NotHolder
	}
	if rv.grade(userID).GetSubmitted() != nil {
		return nil, nil, store.Submitted
	}
	return q, rv, nil
}

func (s *Store) SetAnswer(_ context.Context, record *v1.Answer) error {
	q, rv, err := s.writable(record.GetTopicId(), record.GetQuestionId(), record.GetUserId())
	if err != nil {
		return err
	}
	m := s.methodology(q.GetMethodologyId())
	c, scope := criterion(m, record.GetCriterionId())
	switch {
	case c == nil,
		scope == v1.MethodologyGroup_Paper && !slices.Contains(q.GetPaperIds(), record.GetPaperId()),
		scope == v1.MethodologyGroup_Question && record.GetPaperId() != "",
		record.GetValue() != "" && !onScale(m, c.GetScaleId(), record.GetValue()):
		return store.InvalidContent
	}
	if record.GetReason() != "" && c.GetReason() == v1.MethodologyCriterion_Omitted {
		return store.ReasonOmitted
	}
	for _, a := range record.GetAnchors() {
		if !anchorIsWellFormed(a, record.GetUserId()) {
			return store.InvalidContent
		}
	}
	rv.answers = put(rv.answers, clone(record), func(a *v1.Answer) bool {
		return a.GetPaperId() == record.GetPaperId() && a.GetCriterionId() == record.GetCriterionId() && a.GetUserId() == record.GetUserId()
	})
	return nil
}

// anchorIsWellFormed reports whether a locates its passage one way, names a
// file exactly when it has quads, each of eight centipoints, and carries only
// well-formed Produced acts of userID.
func anchorIsWellFormed(a *v1.Anchor, userID string) bool {
	if a.GetPage() == 0 && len(a.GetQuads()) == 0 && a.GetExact() == "" ||
		a.GetPage() != 0 && len(a.GetQuads()) != 0 ||
		(len(a.GetQuads()) != 0) != (a.GetPublicationFileId() != "") ||
		len(a.GetActs()) == 0 {
		return false
	}
	for _, q := range a.GetQuads() {
		if len(q.GetCentipoints()) != 8 {
			return false
		}
	}
	for _, act := range a.GetActs() {
		if act.GetAct() != v1.Provenance_Produced || act.GetTime() == nil || !producerIsWellFormed(act.GetProducer(), userID) {
			return false
		}
	}
	return true
}

// producerIsWellFormed reports whether p is userID alone or with a model
// (provider and name set) or a tool.
func producerIsWellFormed(p *v1.Producer, userID string) bool {
	m := p.GetModel()
	return p.GetUserId() == userID && p.GetRunId() == "" && p.GetRole() == "" &&
		(m == nil || m.GetProvider() != "" && m.GetName() != "" && p.GetTool() == "")
}

// readsOnlyOwn reports whether callerID has a review of the topic pending,
// which limits them to their own records on every question of it: a question
// of the topic they hold and have not submitted their grade for.
func (s *Store) readsOnlyOwn(topicID, callerID string) bool {
	return slices.ContainsFunc(s.questions, func(q *v1.Question) bool {
		rv := s.reviews[q.GetId()]
		return q.GetTopicId() == topicID && rv.hold(callerID).GetHeld() && rv.grade(callerID).GetSubmitted() == nil
	})
}

func (s *Store) ListAnswers(_ context.Context, topicID, questionID, callerID, paperID, userID string) ([]*v1.Answer, error) {
	q := s.question(topicID, questionID)
	if q == nil {
		return nil, store.NotFound
	}
	own := s.readsOnlyOwn(topicID, callerID)
	var out []*v1.Answer
	for _, a := range s.reviews[q.GetId()].answers {
		onItsPapers := a.GetPaperId() == "" || slices.Contains(q.GetPaperIds(), a.GetPaperId())
		if onItsPapers && (!own || a.GetUserId() == callerID) && (paperID == "" || a.GetPaperId() == paperID) && (userID == "" || a.GetUserId() == userID) {
			out = append(out, clone(a))
		}
	}
	return out, nil
}

func (s *Store) SetGrade(_ context.Context, record *v1.Grade) error {
	q, rv, err := s.writable(record.GetTopicId(), record.GetQuestionId(), record.GetUserId())
	if err != nil {
		return err
	}
	m := s.methodology(q.GetMethodologyId())
	if record.GetGrade() != "" && !onScale(m, m.GetGrade().GetScaleId(), record.GetGrade()) {
		return store.InvalidContent
	}
	if record.GetReason() != "" && m.GetGrade().GetReason() == v1.MethodologyCriterion_Omitted {
		return store.ReasonOmitted
	}
	if record.GetSubmitted() != nil && !complete(m, q, rv, record) {
		return store.Incomplete
	}
	record.PaperFilter = clone(q.GetPaperFilter())
	rv.grades = put(rv.grades, clone(record), func(g *v1.Grade) bool { return g.GetUserId() == record.GetUserId() })
	return nil
}

// complete reports whether grade, with its user's answers, may be submitted. A
// required criterion's answer needs a value, so the reason Required asks for
// is checked only where there is one.
func complete(m *v1.Methodology, q *v1.Question, rv *review, grade *v1.Grade) bool {
	if grade.GetGrade() == "" || grade.GetReason() == "" && m.GetGrade().GetReason() == v1.MethodologyCriterion_Required {
		return false
	}
	for _, g := range m.GetGroups() {
		papers := []string{""}
		if g.GetScope() == v1.MethodologyGroup_Paper {
			papers = q.GetPaperIds()
		}
		for _, c := range g.GetCriteria() {
			for _, paperID := range papers {
				a := rv.answer(paperID, c.GetCriterionId(), grade.GetUserId())
				if c.GetRequired() && a.GetValue() == "" {
					return false
				}
				if a.GetValue() != "" && a.GetReason() == "" && c.GetReason() == v1.MethodologyCriterion_Required {
					return false
				}
			}
		}
	}
	return true
}

func (s *Store) ListGrades(_ context.Context, topicID, questionID, callerID, userID string) ([]*v1.Grade, error) {
	q := s.question(topicID, questionID)
	if q == nil {
		return nil, store.NotFound
	}
	own := s.readsOnlyOwn(topicID, callerID)
	var out []*v1.Grade
	for _, g := range s.reviews[q.GetId()].grades {
		if (!own || g.GetUserId() == callerID) && (userID == "" || g.GetUserId() == userID) {
			out = append(out, clone(g))
		}
	}
	return out, nil
}
