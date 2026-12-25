package service

import (
	"context"
	"net/http"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
)

// Calls lists the stats library's calls, as the stats worker serves them: the
// worker and how it is reached are the backend's. An error means the worker
// could not be reached.
type Calls interface {
	ListAnalysisCalls(ctx context.Context) ([]*v1.AnalysisCall, error)
}

// ListAnalysisCalls answers any signed-in caller with the list Calls serves,
// 501 when the service has none.
func (h *Handlers) ListAnalysisCalls(ctx context.Context, _ *v1.AnalysisCallListRequest) (*v1.AnalysisCallList, error) {
	if _, cerr := h.caller(ctx); cerr != nil {
		return nil, cerr
	}
	if h.calls == nil {
		return nil, &server.Error{Status: http.StatusNotImplemented, Code: "unimplemented", Message: "no list of the stats library's calls is configured"}
	}
	items, err := h.calls.ListAnalysisCalls(ctx)
	if err != nil {
		return nil, unavailable("the stats worker is unavailable", err)
	}
	return &v1.AnalysisCallList{Items: items}, nil
}
