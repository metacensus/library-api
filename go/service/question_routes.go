package service

import (
	"context"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) ListQuestions(ctx context.Context, req *v1.QuestionListRequest) (*v1.QuestionList, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	if merr := h.member(ctx, req.GetTopicId()); merr != nil {
		return nil, merr
	}
	items, err := rs.ListQuestions(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.QuestionList{Items: items}, nil
}

func (h *Handlers) GetQuestion(ctx context.Context, req *v1.QuestionGetRequest) (*v1.Question, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	if merr := h.member(ctx, req.GetTopicId()); merr != nil {
		return nil, merr
	}
	q, err := rs.GetQuestion(ctx, req.GetTopicId(), req.GetQuestionId())
	if err != nil {
		return nil, mapErr(err)
	}
	return q, nil
}

func (h *Handlers) SetHold(ctx context.Context, req *v1.HoldSetRequest) (*v1.Hold, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	if merr := h.member(ctx, req.GetTopicId()); merr != nil {
		return nil, merr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	record := &v1.Hold{
		Recorded:   timestamppb.New(h.now()),
		TopicId:    req.GetTopicId(),
		QuestionId: req.GetQuestionId(),
		UserId:     caller,
		Held:       req.GetHeld(),
	}
	if err := rs.SetHold(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListAnswers(ctx context.Context, req *v1.AnswerListRequest) (*v1.AnswerList, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	if merr := h.member(ctx, req.GetTopicId()); merr != nil {
		return nil, merr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	items, err := rs.ListAnswers(ctx, req.GetTopicId(), req.GetQuestionId(), caller, req.GetPaperId(), req.GetUserId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.AnswerList{Items: items}, nil
}

func (h *Handlers) SetAnswer(ctx context.Context, req *v1.AnswerSetRequest) (*v1.Answer, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	if merr := h.member(ctx, req.GetTopicId()); merr != nil {
		return nil, merr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if aerr := h.anchorsLieInThePapers(ctx, rs, req.GetTopicId(), req.GetQuestionId(), req.GetAnchors()); aerr != nil {
		return nil, aerr
	}
	record := &v1.Answer{
		Recorded:    timestamppb.New(h.now()),
		TopicId:     req.GetTopicId(),
		QuestionId:  req.GetQuestionId(),
		PaperId:     req.GetPaperId(),
		CriterionId: req.GetCriterionId(),
		UserId:      caller,
		Value:       req.GetValue(),
		Reason:      req.GetReason(),
		Anchors:     req.GetAnchors(),
	}
	if err := rs.SetAnswer(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListGrades(ctx context.Context, req *v1.GradeListRequest) (*v1.GradeList, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	if merr := h.member(ctx, req.GetTopicId()); merr != nil {
		return nil, merr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	items, err := rs.ListGrades(ctx, req.GetTopicId(), req.GetQuestionId(), caller, req.GetUserId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.GradeList{Items: items}, nil
}

func (h *Handlers) SetGrade(ctx context.Context, req *v1.GradeSetRequest) (*v1.Grade, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	if merr := h.member(ctx, req.GetTopicId()); merr != nil {
		return nil, merr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	record := &v1.Grade{
		Recorded:   timestamppb.New(h.now()),
		TopicId:    req.GetTopicId(),
		QuestionId: req.GetQuestionId(),
		UserId:     caller,
		Grade:      req.GetGrade(),
		Reason:     req.GetReason(),
	}
	if req.GetSubmit() {
		record.Submitted = timestamppb.New(record.GetRecorded().AsTime())
	}
	if err := rs.SetGrade(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// anchorsLieInThePapers is nil when each anchor names a version of the
// publication of one of the question's papers, and a 422 when one names a
// version that is not, or none that exists.
func (h *Handlers) anchorsLieInThePapers(ctx context.Context, rs store.Reviews, topicID, questionID string, anchors []*v1.Anchor) *server.Error {
	if len(anchors) == 0 {
		return nil
	}
	us, uerr := h.unsignedStore()
	if uerr != nil {
		return uerr
	}
	q, err := rs.GetQuestion(ctx, topicID, questionID)
	if err != nil {
		return mapErr(err)
	}
	var publicationIDs []string
	for _, id := range q.GetPaperIds() {
		paper, err := h.store.GetPaper(ctx, topicID, id)
		if err != nil {
			return mapErr(err)
		}
		publicationIDs = append(publicationIDs, paper.GetContent().GetPublicationId())
	}
	for _, a := range anchors {
		version, err := us.GetPublicationVersion(ctx, a.GetPublicationVersionId())
		switch {
		case store.KindOf(err) == store.NotFound:
			return invalidContent("an anchor lies in no version of the question's papers")
		case err != nil:
			return mapErr(err)
		case !slices.Contains(publicationIDs, version.GetPublicationId()):
			return invalidContent("an anchor lies in no version of the question's papers")
		}
	}
	return nil
}
