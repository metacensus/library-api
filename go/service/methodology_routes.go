package service

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/store"
)

func (h *Handlers) ListMethodologies(ctx context.Context, _ *v1.MethodologyListRequest) (*v1.MethodologyList, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	items, err := rs.ListMethodologies(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.MethodologyList{Items: items}, nil
}

func (h *Handlers) GetMethodology(ctx context.Context, req *v1.MethodologyGetRequest) (*v1.Methodology, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	m, err := rs.GetMethodology(ctx, req.GetMethodologyId())
	if err != nil {
		return nil, mapErr(err)
	}
	return m, nil
}

// reviewStore is the backend holding methodologies, questions and their
// reviews, or a 503 if none does.
func (h *Handlers) reviewStore() (store.Reviews, *server.Error) {
	if h.reviews == nil {
		return nil, unavailable("no store for reviews is configured", nil)
	}
	return h.reviews, nil
}
