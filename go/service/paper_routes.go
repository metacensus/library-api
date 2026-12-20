package service

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) ListPapers(ctx context.Context, req *v1.PaperListRequest) (*v1.PaperList, error) {
	papers, err := h.store.ListPapers(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	items := make([]*v1.PaperSigned, len(papers))
	for i, p := range papers {
		if items[i], err = h.withPublication(ctx, p); err != nil {
			return nil, mapErr(err)
		}
	}
	return &v1.PaperList{Items: items}, nil
}

func (h *Handlers) GetPaper(ctx context.Context, req *v1.PaperGetRequest) (*v1.PaperSigned, error) {
	paper, err := h.store.GetPaper(ctx, req.GetTopicId(), req.GetPaperId())
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := h.withPublication(ctx, paper)
	if err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// CreatePaper mints the paper's id and recorded time, wraps the client's
// content and signature, and persists it under content.topic_id. A topic that
// already includes the publication answers with its existing paper; the store
// refuses the duplicate only after the signature stands, so a forged request
// learns nothing it could not read. Content that sets a field the server owns
// is refused, so a member cannot sign one into a paper.
func (h *Handlers) CreatePaper(ctx context.Context, req *v1.PaperCreateRequest) (*v1.PaperSigned, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if c := req.GetContent(); c.GetId() != "" || c.GetRecorded() != nil || c.GetAuthorId() != "" {
		return nil, invalidContent("content sets id, recorded or author_id, which the server owns")
	}
	record := &v1.PaperSigned{
		Id:             store.NewID(store.PaperID),
		Recorded:       timestamppb.New(h.now()),
		Content:        req.GetContent(),
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	err := h.store.CreatePaper(ctx, id, record)
	if store.KindOf(err) == store.AlreadyExists {
		c := req.GetContent()
		if existing, ferr := h.store.FindPaper(ctx, c.GetTopicId(), c.GetPublicationId()); ferr == nil {
			record, err = existing, nil
		}
	}
	if err != nil {
		return nil, mapErr(err)
	}
	// The paper stands: a failed read of its publication answers the paper
	// without one rather than an error for a paper that is held.
	if out, perr := h.withPublication(ctx, record); perr == nil {
		return out, nil
	}
	return record, nil
}

// withPublication is a copy of paper carrying the publication its content
// names, as GetPublication answers it; the stored record stays as signed. A
// removed paper, which names none, and a service with no unsigned store answer
// it unset.
func (h *Handlers) withPublication(ctx context.Context, paper *v1.PaperSigned) (*v1.PaperSigned, error) {
	id := paper.GetContent().GetPublicationId()
	if h.unsigned == nil || id == "" {
		return paper, nil
	}
	pub, err := h.unsigned.GetPublication(ctx, id)
	if err != nil {
		return nil, err
	}
	out := proto.Clone(paper).(*v1.PaperSigned)
	out.Publication = pub
	return out, nil
}
