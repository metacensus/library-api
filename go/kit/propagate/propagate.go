// Package propagate carries a service's request id through Temporal: from the
// context a client starts a workflow with, through the workflow, into every
// activity and child workflow it schedules. Every Temporal client and worker
// registers RequestID's propagator.
package propagate

import (
	"context"

	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/workflow"

	"github.com/metacensus/library-api/go/kit"
)

// headerKey is the Temporal header that carries the request id.
const headerKey = "request-id"

// RequestID returns the propagator for the id kit.RequestID reads; an
// activity's context holds it through kit.WithRequestID. An empty id sends no
// header; an undecodable one arrives as none.
func RequestID() workflow.ContextPropagator { return requestID{} }

type requestID struct{}

// workflowKey holds the id in a workflow.Context, which kit's accessors do
// not read.
type workflowKey struct{}

func (requestID) Inject(ctx context.Context, w workflow.HeaderWriter) error {
	return inject(kit.RequestID(ctx), w)
}

func (requestID) Extract(ctx context.Context, r workflow.HeaderReader) (context.Context, error) {
	id := extract(r)
	if id == "" {
		return ctx, nil
	}
	return kit.WithRequestID(ctx, id), nil
}

func (requestID) InjectFromWorkflow(ctx workflow.Context, w workflow.HeaderWriter) error {
	id, _ := ctx.Value(workflowKey{}).(string)
	return inject(id, w)
}

func (requestID) ExtractToWorkflow(ctx workflow.Context, r workflow.HeaderReader) (workflow.Context, error) {
	id := extract(r)
	if id == "" {
		return ctx, nil
	}
	return workflow.WithValue(ctx, workflowKey{}, id), nil
}

func inject(id string, w workflow.HeaderWriter) error {
	if id == "" {
		return nil
	}
	payload, err := converter.GetDefaultDataConverter().ToPayload(id)
	if err != nil {
		return err
	}
	w.Set(headerKey, payload)
	return nil
}

// extract returns the id the header carries, or "" when it carries none or
// one that does not decode.
func extract(r workflow.HeaderReader) string {
	payload, ok := r.Get(headerKey)
	if !ok {
		return ""
	}
	var id string
	if err := converter.GetDefaultDataConverter().FromPayload(payload, &id); err != nil {
		return ""
	}
	return id
}
