package service

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) ListPapers(ctx context.Context, req *v1.PaperListRequest) (*v1.PaperList, error) {
	u, uerr := h.unsignedStore()
	if uerr != nil {
		return nil, uerr
	}
	papers, err := u.ListPapers(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	// Publications are never removed, so an unresolved one is a fault and the
	// read fails whole.
	for _, p := range papers {
		if err := fillPublication(ctx, u, p); err != nil {
			return nil, mapErr(err)
		}
	}
	return &v1.PaperList{Items: papers}, nil
}

func (h *Handlers) GetPaper(ctx context.Context, req *v1.PaperGetRequest) (*v1.Paper, error) {
	u, uerr := h.unsignedStore()
	if uerr != nil {
		return nil, uerr
	}
	paper, err := u.GetPaper(ctx, req.GetTopicId(), req.GetPaperId())
	if err != nil {
		return nil, mapErr(err)
	}
	// Publications are never removed, so an unresolved one is a fault and the
	// read fails whole.
	if err := fillPublication(ctx, u, paper); err != nil {
		return nil, mapErr(err)
	}
	return paper, nil
}

// CreatePaper mints the paper's id and recorded time, sets its author to the
// caller, and persists it under the request's topic_id. A topic that already
// includes the publication answers with its existing paper, which keeps the
// member who first took the publication up.
func (h *Handlers) CreatePaper(ctx context.Context, req *v1.PaperCreateRequest) (*v1.Paper, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	u, uerr := h.unsignedStore()
	if uerr != nil {
		return nil, uerr
	}
	record := &v1.Paper{
		TopicId:       req.GetTopicId(),
		PublicationId: req.GetPublicationId(),
		Id:            store.NewID(store.PaperID),
		Recorded:      timestamppb.New(h.now()),
		AuthorId:      id,
	}
	err := u.CreatePaper(ctx, record)
	if store.KindOf(err) == store.AlreadyExists {
		if existing, ferr := u.FindPaper(ctx, record.GetTopicId(), record.GetPublicationId()); ferr == nil {
			record, err = existing, nil
		}
	}
	if err != nil {
		return nil, mapErr(err)
	}
	// The paper stands: a failed read of its publication answers the paper
	// without one rather than an error for a paper that is held.
	_ = fillPublication(ctx, u, record)
	return record, nil
}

// fillPublication sets paper's publication to the one its publication_id
// names, as GetPublication answers it.
func fillPublication(ctx context.Context, u store.Unsigned, paper *v1.Paper) error {
	pub, err := u.GetPublication(ctx, paper.GetPublicationId())
	if err != nil {
		return err
	}
	paper.Publication = pub
	return nil
}
