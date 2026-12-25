package service

import (
	"context"
	"errors"
	"net/http"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/proto"
)

// fakeCalls serves list, or fails with err.
type fakeCalls struct {
	list []*v1.AnalysisCall
	err  error
}

func (f fakeCalls) ListAnalysisCalls(context.Context) ([]*v1.AnalysisCall, error) {
	return f.list, f.err
}

var pool = &v1.AnalysisCall{
	Call: "pool", Reads: "Pool the studies of {effect_sizes} by {method}",
	Params: []*v1.AnalysisCall_Param{
		{Name: "effect_sizes", Required: true, Refers: "effect_sizes"},
		{Name: "method", DefaultValue: "random_effects", OneOf: []string{"fixed_effect", "random_effects"}},
	},
}

// Any signed-in caller reads the list Calls serves, a member of no topic
// among them.
func TestListAnalysisCalls(t *testing.T) {
	c := signedUpWith(t, Config{Calls: fakeCalls{list: []*v1.AnalysisCall{pool}}})
	var list v1.AnalysisCallList
	decode(t, c.do("GET", "/analysis-call", nil), &list)
	if want := (&v1.AnalysisCallList{Items: []*v1.AnalysisCall{pool}}); !proto.Equal(&list, want) {
		t.Errorf("list = %v, want %v", &list, want)
	}
}

func TestListAnalysisCallsRefuses(t *testing.T) {
	for _, tt := range []struct {
		name  string
		calls Calls
		token bool
		want  int
	}{
		{name: "error - no Calls", token: true, want: http.StatusNotImplemented},
		{name: "error - the worker unreachable", calls: fakeCalls{err: errors.New("down")}, token: true, want: http.StatusServiceUnavailable},
		{name: "error - no session", calls: fakeCalls{list: []*v1.AnalysisCall{pool}}, want: http.StatusUnauthorized},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := signedUpWith(t, Config{Calls: tt.calls})
			if !tt.token {
				c.token = ""
			}
			if rec := c.do("GET", "/analysis-call", nil); rec.Code != tt.want {
				t.Errorf("ListAnalysisCalls = %d %s, want %d", rec.Code, rec.Body.String(), tt.want)
			}
		})
	}
}
