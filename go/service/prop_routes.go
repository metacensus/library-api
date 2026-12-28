package service

import (
	"context"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) ListProps(ctx context.Context, req *v1.PropListRequest) (*v1.PropList, error) {
	props, err := h.store.ListProps(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	items := make([]*v1.PropSigned, 0, len(props))
	for _, p := range props {
		c := p.GetContent()
		if t := req.GetType(); t != v1.Prop_Unspecified && c.GetType() != t {
			continue
		}
		if id := req.GetPaperId(); id != "" && c.GetSubject().GetPaperId() != id {
			continue
		}
		items = append(items, p)
	}
	return &v1.PropList{Items: items}, nil
}

func (h *Handlers) GetProp(ctx context.Context, req *v1.PropGetRequest) (*v1.PropSigned, error) {
	prop, err := h.store.GetProp(ctx, req.GetTopicId(), req.GetPropId())
	if err != nil {
		return nil, mapErr(err)
	}
	return prop, nil
}

// CreateProp mints the prop's id and recorded time, sets its author to the
// caller, wraps the client's content and signature, persists under
// content.topic_id, and echoes the record. The topic-id agreement between path
// and signed content is already enforced by the generated binding; the topic's
// existence is the store's to check.
func (h *Handlers) CreateProp(ctx context.Context, req *v1.PropCreateRequest) (*v1.PropSigned, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if gerr := h.checkGuideline(ctx, req.GetContent()); gerr != nil {
		return nil, gerr
	}
	record := &v1.PropSigned{
		Id:             store.NewID(store.PropID),
		Recorded:       timestamppb.New(h.now()),
		AuthorId:       id,
		Content:        req.GetContent(),
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	if err := h.store.CreateProp(ctx, id, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// checkGuideline enforces CreateProp's guideline rules in prop.proto.
func (h *Handlers) checkGuideline(ctx context.Context, c *v1.Prop) *server.Error {
	g := c.GetGuideline()
	if (c.GetType() == v1.Prop_GuidelineStatement) != (g != nil) {
		return badRequest(routes.CodeGuidelineInvalid, "a guideline is set on a GuidelineStatement and on no other type")
	}
	if g == nil {
		return nil
	}
	if g.GetLevel() == "" || len(g.GetEvidence()) == 0 {
		return badRequest(routes.CodeGuidelineInvalid, "a guideline names its level and at least one question")
	}
	ids := make([]string, len(g.GetEvidence()))
	for i, e := range g.GetEvidence() {
		ids[i] = e.GetQuestionId()
	}
	if len(slices.Compact(slices.Sorted(slices.Values(ids)))) != len(ids) {
		return badRequest(routes.CodeGuidelineInvalid, "a guideline names each question once")
	}
	differs := g.GetPublishedLevel() != "" && g.GetPublishedLevel() != g.GetLevel()
	if differs != (g.GetReason() != "") {
		return badRequest(routes.CodeGuidelineInvalid, "a guideline's reason is set exactly when its published level differs")
	}
	// Only a GuidelineStatement asks membership, so the body, not the route,
	// decides it, and the route's gate is Session.
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return rerr
	}
	if _, merr := h.member(ctx, c.GetTopicId()); merr != nil {
		return merr
	}
	var methodologyID string
	for _, e := range g.GetEvidence() {
		q, err := rs.GetQuestion(ctx, c.GetTopicId(), e.GetQuestionId())
		if store.KindOf(err) == store.NotFound {
			return invalidContent("a guideline's question is not the topic's")
		}
		if err != nil {
			return mapErr(err)
		}
		if !submittedByAll(q) {
			return invalidContent("a guideline's question has no holder, or a holder who has not submitted")
		}
		if !proto.Equal(e.GetPaperFilter(), q.GetPaperFilter()) {
			return invalidContent("a guideline's question rests on another paper filter revision than its evidence names")
		}
		if methodologyID != "" && q.GetMethodologyId() != methodologyID {
			return invalidContent("a guideline's questions are under different methodologies")
		}
		methodologyID = q.GetMethodologyId()
	}
	m, err := rs.GetMethodology(ctx, methodologyID)
	if err != nil {
		return mapErr(err)
	}
	grades := scaleValues(m, m.GetGrade().GetScaleId())
	if !grades[g.GetLevel()] || (g.GetPublishedLevel() != "" && !grades[g.GetPublishedLevel()]) {
		return invalidContent("a guideline's level is not on the methodology's grade scale")
	}
	if m.GetStrengthScaleId() == "" {
		if g.GetStrength() != "" {
			return invalidContent("a guideline's methodology grades no strength")
		}
	} else if !scaleValues(m, m.GetStrengthScaleId())[g.GetStrength()] {
		return invalidContent("a guideline's strength is not on the methodology's strength scale")
	}
	return nil
}

func submittedByAll(q *v1.Question) bool {
	if len(q.GetHolders()) == 0 {
		return false
	}
	for _, h := range q.GetHolders() {
		if h.GetSubmitted() == nil {
			return false
		}
	}
	return true
}

// scaleValues is the set of option values of the methodology's scale scaleID,
// its not_applicable option aside.
func scaleValues(m *v1.Methodology, scaleID string) map[string]bool {
	values := map[string]bool{}
	for _, s := range m.GetScales() {
		if s.GetScaleId() == scaleID {
			for _, o := range s.GetOptions() {
				values[o.GetValue()] = !o.GetNotApplicable()
			}
		}
	}
	return values
}

func (h *Handlers) ListVotes(ctx context.Context, req *v1.VoteListRequest) (*v1.VoteList, error) {
	votes, err := h.store.ListVotes(ctx, req.GetTopicId(), req.GetPropId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.VoteList{Items: votes}, nil
}

func (h *Handlers) ListTopicVotes(ctx context.Context, req *v1.TopicVoteListRequest) (*v1.VoteList, error) {
	votes, err := h.store.ListTopicVotes(ctx, req.GetTopicId(), req.GetUserId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.VoteList{Items: votes}, nil
}

// SetVote records the caller's position on one prop. A vote carries no id — it
// is keyed by (prop, user) — so the server mints only recorded. The vote's
// user_id must be the session caller (re-checked in the store, which also binds
// the author key to the caller).
func (h *Handlers) SetVote(ctx context.Context, req *v1.VoteSetRequest) (*v1.VoteSigned, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if req.GetContent().GetUserId() != id {
		return nil, unauthenticated("the vote's user_id is not the session caller")
	}
	record := &v1.VoteSigned{
		Recorded:       timestamppb.New(h.now()),
		Content:        req.GetContent(),
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	if err := h.store.SetVote(ctx, id, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}
