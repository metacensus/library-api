package propagate_test

import (
	"context"
	"testing"
	"time"

	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/metacensus/library-api/go/kit/propagate"
)

type idKey struct{}

func getID(ctx context.Context) string {
	id, _ := ctx.Value(idKey{}).(string)
	return id
}

func setID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, idKey{}, id)
}

// header is the HeaderWriter a client fills before it starts a workflow.
type header map[string]*commonpb.Payload

func (h header) Set(k string, v *commonpb.Payload) { h[k] = v }

func activityID(ctx context.Context) (string, error) { return getID(ctx), nil }

func callActivity(ctx workflow.Context) (string, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute})
	var id string
	err := workflow.ExecuteActivity(ctx, activityID).Get(ctx, &id)
	return id, err
}

// The id a client's context holds reaches the context of an activity the
// workflow it starts schedules; with no id, none arrives.
func TestRequestID_ReachesActivity(t *testing.T) {
	tests := []struct {
		name string
		id   string
	}{
		{name: "an id travels", id: "0123abcd.req-1"},
		{name: "no id travels as none", id: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := propagate.RequestID(getID, setID)

			h := header{}
			ctx := context.Background()
			if tt.id != "" {
				ctx = setID(ctx, tt.id)
			}
			if err := p.Inject(ctx, h); err != nil {
				t.Fatalf("Inject: %v", err)
			}
			if _, ok := h[propagate.HeaderKey]; ok != (tt.id != "") {
				t.Fatalf("header %q set = %v; want %v", propagate.HeaderKey, ok, tt.id != "")
			}

			var s testsuite.WorkflowTestSuite
			env := s.NewTestWorkflowEnvironment()
			env.SetContextPropagators([]workflow.ContextPropagator{p})
			env.SetHeader(&commonpb.Header{Fields: h})
			env.RegisterActivity(activityID)
			env.ExecuteWorkflow(callActivity)

			if err := env.GetWorkflowError(); err != nil {
				t.Fatalf("workflow: %v", err)
			}
			var got string
			if err := env.GetWorkflowResult(&got); err != nil {
				t.Fatalf("result: %v", err)
			}
			if got != tt.id {
				t.Errorf("activity's request id = %q; want %q", got, tt.id)
			}
		})
	}
}

// A request-id header that does not decode arrives as no id, and the workflow
// and its activity run as if it were absent.
func TestRequestID_UndecodableHeaderIsNoID(t *testing.T) {
	p := propagate.RequestID(getID, setID)
	h := header{propagate.HeaderKey: {
		Metadata: map[string][]byte{"encoding": []byte("json/plain")},
		Data:     []byte("123"),
	}}

	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	env.SetContextPropagators([]workflow.ContextPropagator{p})
	env.SetHeader(&commonpb.Header{Fields: h})
	env.RegisterActivity(activityID)
	env.ExecuteWorkflow(callActivity)

	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow: %v", err)
	}
	var got string
	if err := env.GetWorkflowResult(&got); err != nil {
		t.Fatalf("result: %v", err)
	}
	if got != "" {
		t.Errorf("activity's request id = %q; want none", got)
	}
}
