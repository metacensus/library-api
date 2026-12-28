// Package propagate carries a service's request id through Temporal: from the
// context a client starts a workflow with, through the workflow, into every
// activity and child workflow it schedules. Every Temporal client and worker
// registers RequestID's propagator.
package propagate

import (
	"context"

	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/workflow"
)

// HeaderKey is the Temporal header that carries the request id.
const HeaderKey = "request-id"

// RequestID returns the propagator for the request id. get reads the id from a
// context.Context, and set returns a context.Context holding it; they are the
// service's own request-id accessors, so an activity reads the id the way a
// handler does. An empty id travels as no header, and a header that does not
// decode arrives as no id, so a log field never fails a workflow task.
func RequestID(get func(context.Context) string, set func(context.Context, string) context.Context) workflow.ContextPropagator {
	return requestID{get: get, set: set}
}

type requestID struct {
	get func(context.Context) string
	set func(context.Context, string) context.Context
}

// workflowKey holds the id in a workflow.Context, which no service accessor
// reads.
type workflowKey struct{}

func (p requestID) Inject(ctx context.Context, w workflow.HeaderWriter) error {
	return inject(p.get(ctx), w)
}

func (p requestID) Extract(ctx context.Context, r workflow.HeaderReader) (context.Context, error) {
	id := extract(r)
	if id == "" {
		return ctx, nil
	}
	return p.set(ctx, id), nil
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
	w.Set(HeaderKey, payload)
	return nil
}

// extract returns the id the header carries, or "" when it carries none or
// one that does not decode.
func extract(r workflow.HeaderReader) string {
	payload, ok := r.Get(HeaderKey)
	if !ok {
		return ""
	}
	var id string
	if err := converter.GetDefaultDataConverter().FromPayload(payload, &id); err != nil {
		return ""
	}
	return id
}
