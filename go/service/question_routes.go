package service

import (
	"context"
	"net/http"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) ListQuestions(ctx context.Context, req *v1.QuestionListRequest) (*v1.QuestionList, error) {
	rs, _, rerr := h.reviewer(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	items, err := rs.ListQuestions(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.QuestionList{Items: items}, nil
}

func (h *Handlers) GetQuestion(ctx context.Context, req *v1.QuestionGetRequest) (*v1.Question, error) {
	rs, _, rerr := h.reviewer(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	q, err := rs.GetQuestion(ctx, req.GetTopicId(), req.GetQuestionId())
	if err != nil {
		return nil, mapErr(err)
	}
	return q, nil
}

// SetHold answers with the hold written and the holder's submitted. A failed
// read of the question after the write returns its error, though the hold was
// written.
func (h *Handlers) SetHold(ctx context.Context, req *v1.HoldSetRequest) (*v1.Hold, error) {
	rs, caller, rerr := h.reviewer(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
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
	q, err := rs.GetQuestion(ctx, req.GetTopicId(), req.GetQuestionId())
	if err != nil {
		return nil, mapErr(err)
	}
	for _, holder := range q.GetHolders() {
		if holder.GetUserId() == caller {
			record.Submitted = holder.GetSubmitted()
		}
	}
	return record, nil
}

func (h *Handlers) ListAnswers(ctx context.Context, req *v1.AnswerListRequest) (*v1.AnswerList, error) {
	rs, caller, rerr := h.reviewer(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	items, err := rs.ListAnswers(ctx, req.GetTopicId(), req.GetQuestionId(), caller, req.GetPaperId(), req.GetUserId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.AnswerList{Items: items}, nil
}

func (h *Handlers) SetAnswer(ctx context.Context, req *v1.AnswerSetRequest) (*v1.Answer, error) {
	rs, caller, rerr := h.reviewer(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	q, err := rs.GetQuestion(ctx, req.GetTopicId(), req.GetQuestionId())
	if err != nil {
		return nil, mapErr(err)
	}
	i := slices.IndexFunc(q.GetHolders(), func(hold *v1.Hold) bool { return hold.GetUserId() == caller })
	switch {
	case i < 0:
		return nil, mapErr(store.NotHolder)
	case q.GetHolders()[i].GetSubmitted() != nil:
		return nil, mapErr(store.Submitted)
	}
	if aerr := h.anchorsLieInThePapers(ctx, q, req); aerr != nil {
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
	rs, caller, rerr := h.reviewer(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	items, err := rs.ListGrades(ctx, req.GetTopicId(), req.GetQuestionId(), caller, req.GetUserId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.GradeList{Items: items}, nil
}

func (h *Handlers) SetGrade(ctx context.Context, req *v1.GradeSetRequest) (*v1.Grade, error) {
	rs, caller, rerr := h.reviewer(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	q, err := rs.GetQuestion(ctx, req.GetTopicId(), req.GetQuestionId())
	if err != nil {
		return nil, mapErr(err)
	}
	at := h.now()
	record := &v1.Grade{
		Recorded:    timestamppb.New(at),
		TopicId:     req.GetTopicId(),
		QuestionId:  req.GetQuestionId(),
		UserId:      caller,
		Grade:       req.GetGrade(),
		Reason:      req.GetReason(),
		PaperFilter: q.GetPaperFilter(),
	}
	if req.GetSubmit() {
		record.Submitted = timestamppb.New(at)
	}
	if err := rs.SetGrade(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// SetQuestionPaperFilter answers the question as it reads after the move. A
// failed read after the move returns its error, though the move was stored.
func (h *Handlers) SetQuestionPaperFilter(ctx context.Context, req *v1.QuestionPaperFilterSetRequest) (*v1.Question, error) {
	rs, _, rerr := h.reviewer(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	if _, err := rs.GetQuestion(ctx, req.GetTopicId(), req.GetQuestionId()); err != nil {
		return nil, mapErr(err)
	}
	runs, rerr := h.runStore()
	if rerr != nil {
		return nil, rerr
	}
	revision := req.GetPaperFilter()
	if revision.GetRevision() == 0 {
		return nil, invalidContent("a paper filter revision is never 0")
	}
	f, err := runs.GetPaperFilter(ctx, req.GetTopicId(), revision.GetPaperFilterId(), revision.GetRevision())
	if store.KindOf(err) == store.NotFound {
		return nil, invalidContent("the topic holds no such paper filter revision")
	}
	if err != nil {
		return nil, mapErr(err)
	}
	var kept []string
	for _, p := range f.GetPapers() {
		if p.GetOutcome() == v1.PaperFilter_Paper_Kept {
			kept = append(kept, p.GetPaperId())
		}
	}
	if err := rs.SetQuestionPaperFilter(ctx, req.GetTopicId(), req.GetQuestionId(), revision, kept); err != nil {
		if store.KindOf(err) == store.Submitted {
			return nil, &server.Error{Status: http.StatusConflict, Code: routes.CodeSubmitted, Message: "a holder has submitted their review of the question", Err: err}
		}
		return nil, mapErr(err)
	}
	q, err := rs.GetQuestion(ctx, req.GetTopicId(), req.GetQuestionId())
	if err != nil {
		return nil, mapErr(err)
	}
	return q, nil
}

// anchorsLieInThePapers is a 422 unless each anchor's version, and its file
// where it names one, belongs to the answer's paper, or to any of the
// question's where the answer has none.
func (h *Handlers) anchorsLieInThePapers(ctx context.Context, q *v1.Question, req *v1.AnswerSetRequest) *server.Error {
	if len(req.GetAnchors()) == 0 {
		return nil
	}
	us, uerr := h.unsignedStore()
	if uerr != nil {
		return uerr
	}
	paperIDs := q.GetPaperIds()
	if req.GetPaperId() != "" {
		paperIDs = []string{req.GetPaperId()}
	}
	var publicationIDs []string
	for _, id := range paperIDs {
		paper, err := us.GetPaper(ctx, req.GetTopicId(), id)
		if store.KindOf(err) == store.NotFound {
			return invalidContent("the answer's paper is none of the question's")
		}
		if err != nil {
			return mapErr(err)
		}
		publicationIDs = append(publicationIDs, paper.GetPublicationId())
	}
	for _, a := range req.GetAnchors() {
		version, err := us.GetPublicationVersion(ctx, a.GetPublicationVersionId())
		if err != nil && store.KindOf(err) != store.NotFound {
			return mapErr(err)
		}
		if err != nil || !slices.Contains(publicationIDs, version.GetPublicationId()) {
			return invalidContent("an anchor lies in no version of the answer's papers")
		}
		if a.GetPublicationFileId() == "" {
			continue
		}
		fs, ferr := h.fileStore()
		if ferr != nil {
			return ferr
		}
		file, err := fs.GetPublicationFile(ctx, version.GetPublicationId(), a.GetPublicationFileId())
		if err != nil && store.KindOf(err) != store.NotFound {
			return mapErr(err)
		}
		if err != nil || file.GetPublicationVersionId() != version.GetId() {
			return invalidContent("an anchor names a file that is none of its version's")
		}
	}
	return nil
}
