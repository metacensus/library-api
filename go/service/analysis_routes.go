package service

import (
	"context"
	"fmt"
	"net/http"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) ListAnalysisSpecs(ctx context.Context, req *v1.AnalysisSpecListRequest) (*v1.AnalysisSpecList, error) {
	as, _, aerr := h.analyst(ctx)
	if aerr != nil {
		return nil, aerr
	}
	specs, err := as.ListAnalysisSpecs(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.AnalysisSpecList{Items: specs}, nil
}

func (h *Handlers) GetAnalysisSpec(ctx context.Context, req *v1.AnalysisSpecGetRequest) (*v1.AnalysisSpec, error) {
	as, _, aerr := h.analyst(ctx)
	if aerr != nil {
		return nil, aerr
	}
	spec, err := as.GetAnalysisSpec(ctx, req.GetTopicId(), req.GetAnalysisSpecId(), req.GetRevision())
	if err != nil {
		return nil, mapErr(err)
	}
	return spec, nil
}

func (h *Handlers) CreateAnalysisSpec(ctx context.Context, req *v1.AnalysisSpecCreateRequest) (*v1.AnalysisSpec, error) {
	as, caller, aerr := h.analyst(ctx)
	if aerr != nil {
		return nil, aerr
	}
	record := &v1.AnalysisSpec{
		Id:            store.NewID(store.AnalysisSpecID),
		Recorded:      timestamppb.New(h.now()),
		TopicId:       req.GetTopicId(),
		Revision:      1,
		UserId:        caller,
		Question:      req.GetQuestion(),
		Selection:     req.GetSelection(),
		Comparability: req.GetComparability(),
		Plan:          req.GetPlan(),
		Sandbox:       req.GetSandbox(),
	}
	if err := checkSpec(record); err != nil {
		return nil, badRequest(routes.CodeSpecInvalid, err.Error())
	}
	if rerr := h.checkRun(ctx, req.GetTopicId(), record); rerr != nil {
		return nil, rerr
	}
	if rerr := h.previewSpec(ctx, req.GetTopicId(), record); rerr != nil {
		return nil, rerr
	}
	if err := as.CreateAnalysisSpec(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) UpdateAnalysisSpec(ctx context.Context, req *v1.AnalysisSpecUpdateRequest) (*v1.AnalysisSpec, error) {
	as, caller, aerr := h.analyst(ctx)
	if aerr != nil {
		return nil, aerr
	}
	held, err := as.GetAnalysisSpec(ctx, req.GetTopicId(), req.GetAnalysisSpecId(), 0)
	if err != nil {
		return nil, mapErr(err)
	}
	if req.GetExpectedRevision() != held.GetRevision() {
		return nil, mapErr(store.StaleRevision)
	}
	record := &v1.AnalysisSpec{
		Id:            held.GetId(),
		Recorded:      timestamppb.New(h.now()),
		TopicId:       held.GetTopicId(),
		Revision:      held.GetRevision() + 1,
		UserId:        caller,
		Question:      req.GetQuestion(),
		Selection:     req.GetSelection(),
		Comparability: req.GetComparability(),
		Plan:          req.GetPlan(),
		Sandbox:       req.GetSandbox(),
		FromProposal:  req.GetFromProposal(),
	}
	if err := checkSpec(record); err != nil {
		return nil, badRequest(routes.CodeSpecInvalid, err.Error())
	}
	if rerr := h.checkRun(ctx, req.GetTopicId(), record); rerr != nil {
		return nil, rerr
	}
	if rerr := h.previewSpec(ctx, req.GetTopicId(), record); rerr != nil {
		return nil, rerr
	}
	record.Changes = changes(held, record)
	if rerr := h.checkFromProposal(ctx, as, req, held, record); rerr != nil {
		return nil, rerr
	}
	if err := as.UpdateAnalysisSpec(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// checkFromProposal refuses as UpdateAnalysisSpec's comment says. A part the
// update changes is compared with the parts the proposal changes from the
// revision it was made at, which is the revision held, and must hold the
// proposal's value, so applying a subset of the proposal passes.
func (h *Handlers) checkFromProposal(ctx context.Context, as store.Analyses, req *v1.AnalysisSpecUpdateRequest, held, record *v1.AnalysisSpec) *server.Error {
	seq := req.GetFromProposal()
	if seq == 0 {
		return nil
	}
	msgs, err := as.ListAnalysisChatMessages(ctx, req.GetTopicId(), req.GetAnalysisSpecId(), seq-1)
	if err != nil {
		return mapErr(err)
	}
	var proposal *v1.AnalysisChatMessage_Proposal
	for _, m := range msgs {
		if m.GetSeq() == seq && m.GetRole() == v1.AnalysisChatMessage_Agent {
			proposal = m.GetProposal()
		}
	}
	switch {
	case proposal == nil:
		return invalidContent("from_proposal names no agent proposal of the spec")
	case proposal.GetBaseRevision() != req.GetExpectedRevision():
		return invalidContent("the proposal was made at another revision than expected_revision")
	}
	type part struct {
		part v1.AnalysisSpec_Part
		key  string
	}
	proposedSpec := &v1.AnalysisSpec{
		Question: proposal.GetQuestion(), Selection: proposal.GetSelection(), Comparability: proposal.GetComparability(),
		Plan: proposal.GetPlan(), Sandbox: proposal.GetSandbox(),
	}
	proposed := map[part]bool{}
	for _, c := range changes(held, proposedSpec) {
		proposed[part{c.GetPart(), c.GetKey()}] = true
	}
	// A part the update holds as the proposal does differs from the proposal's
	// in no change, a removed step's included.
	differs := map[part]bool{}
	for _, c := range changes(record, proposedSpec) {
		differs[part{c.GetPart(), c.GetKey()}] = true
	}
	for _, c := range record.GetChanges() {
		at := part{c.GetPart(), c.GetKey()}
		switch {
		case !proposed[at]:
			return invalidContent(fmt.Sprintf("the update changes a part the proposal does not: %s", c.GetPart()))
		case differs[at]:
			return invalidContent(fmt.Sprintf("the update holds %s %q other than the proposal does", c.GetPart(), c.GetKey()))
		}
	}
	return nil
}

func (h *Handlers) SetAnalysisConfirmation(ctx context.Context, req *v1.AnalysisConfirmationSetRequest) (*v1.AnalysisConfirmation, error) {
	as, caller, aerr := h.analyst(ctx)
	if aerr != nil {
		return nil, aerr
	}
	latest, err := as.GetAnalysisSpec(ctx, req.GetTopicId(), req.GetAnalysisSpecId(), 0)
	if err != nil {
		return nil, mapErr(err)
	}
	// A stale revision is the store's 409, so only the latest is read here.
	if req.GetRevision() == latest.GetRevision() {
		if why := confirmedParts(latest); why != "" {
			return nil, incomplete(why)
		}
	}
	record := &v1.AnalysisConfirmation{
		Recorded:       timestamppb.New(h.now()),
		TopicId:        req.GetTopicId(),
		AnalysisSpecId: req.GetAnalysisSpecId(),
		Revision:       req.GetRevision(),
		UserId:         caller,
	}
	if err := as.SetAnalysisConfirmation(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListAnalyses(ctx context.Context, req *v1.AnalysisListRequest) (*v1.AnalysisList, error) {
	as, _, aerr := h.analyst(ctx)
	if aerr != nil {
		return nil, aerr
	}
	analyses, err := as.ListAnalyses(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.AnalysisList{Items: analyses}, nil
}

func (h *Handlers) GetAnalysis(ctx context.Context, req *v1.AnalysisGetRequest) (*v1.Analysis, error) {
	as, _, aerr := h.analyst(ctx)
	if aerr != nil {
		return nil, aerr
	}
	a, err := as.GetAnalysis(ctx, req.GetTopicId(), req.GetAnalysisId())
	if err != nil {
		return nil, mapErr(err)
	}
	return a, nil
}

// CreateAnalysis refuses what the contract refuses, then answers 503: no
// runner for analyses is configured, so nothing starts and nothing is stored.
func (h *Handlers) CreateAnalysis(ctx context.Context, req *v1.AnalysisCreateRequest) (*v1.Analysis, error) {
	as, _, aerr := h.analyst(ctx)
	if aerr != nil {
		return nil, aerr
	}
	if _, err := CheckAnalysisCreate(ctx, as, req); err != nil {
		return nil, err
	}
	return nil, unavailable("no runner for analyses is configured", nil)
}

func (h *Handlers) UpdateAnalysis(ctx context.Context, req *v1.AnalysisUpdateRequest) (*v1.Analysis, error) {
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	as, aerr := h.analysisStore()
	if aerr != nil {
		return nil, aerr
	}
	if _, err := h.store.GetTopic(ctx, req.GetTopicId()); err != nil {
		return nil, mapErr(err)
	}
	runner, err := as.AnalysisRunner(ctx, req.GetTopicId(), req.GetAnalysisId())
	if err != nil {
		return nil, mapErr(err)
	}
	if caller != runner {
		return nil, mapErr(store.NotRunner)
	}
	held, err := as.GetAnalysis(ctx, req.GetTopicId(), req.GetAnalysisId())
	if err != nil {
		return nil, mapErr(err)
	}
	if held.GetStatus() != v1.Analysis_Running {
		return nil, mapErr(store.Finished)
	}
	record := proto.Clone(held).(*v1.Analysis)
	record.Recorded = timestamppb.New(h.now())
	record.Status = req.GetStatus()
	if record.GetStatus() == v1.Analysis_Failed {
		record.Error = req.GetError()
	}
	record.Receipt = req.GetReceipt()
	record.Findings = req.GetFindings()
	if rerr := checkResult(ctx, as, record); rerr != nil {
		return nil, rerr
	}
	caution(record.GetFindings())
	if err := markAfterResult(ctx, as, record); err != nil {
		return nil, err
	}
	if err := as.UpdateAnalysis(ctx, caller, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// analysisStore is the backend holding analyses, or a 501 if none does.
func (h *Handlers) analysisStore() (store.Analyses, *server.Error) {
	if h.analyses == nil {
		return nil, &server.Error{Status: http.StatusNotImplemented, Code: routes.CodeUnimplemented, Message: "no store for analyses is configured"}
	}
	return h.analyses, nil
}

// analyst is the analyses backend and the caller.
func (h *Handlers) analyst(ctx context.Context) (store.Analyses, string, *server.Error) {
	as, aerr := h.analysisStore()
	if aerr != nil {
		return nil, "", aerr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, "", cerr
	}
	return as, caller, nil
}

// anyRemaining reports whether a study's paper is neither an exclusion's
// paper nor an overlap's dropped paper.
func anyRemaining(c *v1.AnalysisComparability) bool {
	left := map[string]bool{}
	for _, e := range c.GetExclusions() {
		left[e.GetPaperId()] = true
	}
	for _, o := range c.GetOverlaps() {
		left[o.GetDroppedPaperId()] = true
	}
	for _, s := range c.GetStudies() {
		if !left[s.GetPaperId()] {
			return true
		}
	}
	return false
}

// CheckAnalysisCreate refuses a request CreateAnalysis answers with a 400, 404,
// 409 or 422, and answers the sandbox the analysis runs in: the session's once
// the spec has one, else the revision's, or the request's when the revision
// names none. A revision and a request that name none take the session's; any
// other kind is refused once there is a session. A service that starts the
// analysis's worker calls it before storing anything.
func CheckAnalysisCreate(ctx context.Context, as store.Analyses, req *v1.AnalysisCreateRequest) (v1.AnalysisSandbox_Kind, error) {
	if req.GetSpecRevision() == 0 {
		return 0, badRequest(routes.CodeAnalysisInvalid, "an analysis needs a spec revision")
	}
	if req.GetSandbox() != v1.AnalysisSandbox_Unspecified && !known(req.GetSandbox()) {
		return 0, badRequest(routes.CodeAnalysisInvalid, "the sandbox is not one the contract names")
	}
	spec, err := as.GetAnalysisSpec(ctx, req.GetTopicId(), req.GetAnalysisSpecId(), req.GetSpecRevision())
	if err != nil {
		return 0, mapErr(err)
	}
	if spec.GetConfirmation() == nil {
		return 0, mapErr(store.Unconfirmed)
	}
	if why := confirmedParts(spec); why != "" {
		return 0, incomplete(why)
	}
	if len(spec.GetPlan()) == 0 {
		return 0, badRequest(routes.CodeAnalysisInvalid, "the revision's plan has no steps")
	}
	switch c := spec.GetComparability(); {
	case len(c.GetStudies()) == 0:
		return 0, badRequest(routes.CodeAnalysisInvalid, "the revision names no study")
	case !anyRemaining(c):
		return 0, badRequest(routes.CodeAnalysisInvalid, "every study the revision names is excluded or dropped for an overlap")
	}
	session, err := as.AnalysisSessionSandbox(ctx, req.GetTopicId(), req.GetAnalysisSpecId())
	if err != nil {
		return 0, mapErr(err)
	}
	sandbox, want := spec.GetSandbox(), req.GetSandbox()
	switch {
	case want != v1.AnalysisSandbox_Unspecified && sandbox != v1.AnalysisSandbox_Unspecified && want != sandbox:
		return 0, invalidContent("the sandbox differs from the revision's")
	case sandbox == v1.AnalysisSandbox_Unspecified:
		sandbox = want
	}
	switch {
	case session == v1.AnalysisSandbox_Unspecified && sandbox == v1.AnalysisSandbox_Unspecified:
		return 0, &server.Error{Status: http.StatusConflict, Code: routes.CodeSandboxRequired, Message: "neither the request nor the revision names a sandbox"}
	case session == v1.AnalysisSandbox_Unspecified:
	case sandbox == v1.AnalysisSandbox_Unspecified:
		sandbox = session
	case sandbox != session:
		return 0, invalidContent("the sandbox differs from the spec's session's")
	}
	return sandbox, nil
}
