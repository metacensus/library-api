package service

import (
	"context"
	"net/http"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
)

// Calls lists the stats library's calls; an error means the stats worker
// could not be reached.
type Calls interface {
	ListAnalysisCalls(ctx context.Context) ([]*v1.AnalysisCall, error)
}

func (h *Handlers) ListAnalysisCalls(ctx context.Context, _ *v1.AnalysisCallListRequest) (*v1.AnalysisCallList, error) {
	if _, cerr := h.caller(ctx); cerr != nil {
		return nil, cerr
	}
	if h.calls == nil {
		return nil, &server.Error{Status: http.StatusNotImplemented, Code: routes.CodeUnimplemented, Message: "no list of the stats library's calls is configured"}
	}
	items, err := h.calls.ListAnalysisCalls(ctx)
	if err != nil {
		return nil, unavailable("the stats worker is unavailable", err)
	}
	return &v1.AnalysisCallList{Items: items}, nil
}
