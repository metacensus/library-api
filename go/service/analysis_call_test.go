package service

import (
	"context"
	"errors"
	"net/http"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/proto"
)

type fakeCalls struct {
	list []*v1.AnalysisCall
	err  error
}

func (f fakeCalls) ListAnalysisCalls(context.Context) ([]*v1.AnalysisCall, error) {
	return f.list, f.err
}

var poolCall = &v1.AnalysisCall{
	Call: "pool", Reads: "Pool the studies of {effect_sizes} into one estimate, {method}",
	Params: []*v1.AnalysisCall_Param{
		{Name: "effect_sizes", Required: true, Refers: "effect_sizes"},
		{Name: "method", DefaultValue: "random_effects", Choices: []*v1.AnalysisCall_Param_Choice{
			{Value: "fixed_effect", Reads: "treating them as sharing one true effect"},
			{Value: "random_effects", Reads: "letting each study have its own true effect"},
		}},
	},
}

func TestListAnalysisCalls(t *testing.T) {
	c := signedUpWith(t, Config{Calls: fakeCalls{list: []*v1.AnalysisCall{poolCall}}})
	var list v1.AnalysisCallList
	decode(t, c.do("GET", "/analysis-call", nil), &list)
	if want := (&v1.AnalysisCallList{Items: []*v1.AnalysisCall{poolCall}}); !proto.Equal(&list, want) {
		t.Errorf("list = %v, want %v", &list, want)
	}
}

func TestListAnalysisCallsRefuses(t *testing.T) {
	for _, tt := range []struct {
		name  string
		calls Calls
		anon  bool
		want  int
	}{
		{name: "error - no Calls", want: http.StatusNotImplemented},
		{name: "error - the worker unreachable", calls: fakeCalls{err: errors.New("down")}, want: http.StatusServiceUnavailable},
		{name: "error - no session", calls: fakeCalls{list: []*v1.AnalysisCall{poolCall}}, anon: true, want: http.StatusUnauthorized},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := signedUpWith(t, Config{Calls: tt.calls})
			if tt.anon {
				c.token = ""
			}
			if rec := c.do("GET", "/analysis-call", nil); rec.Code != tt.want {
				t.Errorf("ListAnalysisCalls = %d %s, want %d", rec.Code, rec.Body.String(), tt.want)
			}
		})
	}
}
