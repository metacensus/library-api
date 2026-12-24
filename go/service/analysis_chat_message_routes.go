package service

import (
	"context"
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) SendAnalysisChatMessage(ctx context.Context, req *v1.AnalysisChatMessageSendRequest) (*v1.AnalysisChatMessage, error) {
	as, caller, aerr := h.analyst(ctx, req.GetTopicId())
	if aerr != nil {
		return nil, aerr
	}
	if merr := checkMessage(req.GetText(), req.GetAbout()); merr != nil {
		return nil, merr
	}
	if herr := h.heldAbout(ctx, as, req.GetTopicId(), req.GetAnalysisSpecId(), req.GetAbout()); herr != nil {
		return nil, herr
	}
	record := &v1.AnalysisChatMessage{
		Recorded:       timestamppb.New(h.now()),
		TopicId:        req.GetTopicId(),
		AnalysisSpecId: req.GetAnalysisSpecId(),
		Role:           v1.AnalysisChatMessage_Member,
		UserId:         caller,
		Text:           req.GetText(),
		About:          req.GetAbout(),
	}
	if err := as.SendAnalysisChatMessage(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ReplyAnalysisChatMessage(ctx context.Context, req *v1.AnalysisChatMessageReplyRequest) (*v1.AnalysisChatMessage, error) {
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
	if h.worker == "" || caller != h.worker {
		return nil, mapErr(store.NotRunner)
	}
	if merr := checkMessage(req.GetText(), req.GetAbout()); merr != nil {
		return nil, merr
	}
	if p := req.GetProposal(); p != nil {
		if err := checkSpec(&v1.AnalysisSpec{
			Question: p.GetQuestion(), Selection: p.GetSelection(), Comparability: p.GetComparability(),
			Plan: p.GetPlan(), Sandbox: p.GetSandbox(),
		}); err != nil {
			return nil, badRequest("message_invalid", "the proposal: "+err.Error())
		}
	}
	if herr := h.heldAbout(ctx, as, req.GetTopicId(), req.GetAnalysisSpecId(), req.GetAbout()); herr != nil {
		return nil, herr
	}
	if p := req.GetProposal(); p != nil {
		if rerr := h.heldProposal(ctx, as, req); rerr != nil {
			return nil, rerr
		}
		if rerr := h.checkRun(ctx, req.GetTopicId(), &v1.AnalysisSpec{Selection: p.GetSelection(), Comparability: p.GetComparability()}); rerr != nil {
			return nil, rerr
		}
	}
	record := &v1.AnalysisChatMessage{
		Recorded:       timestamppb.New(h.now()),
		TopicId:        req.GetTopicId(),
		AnalysisSpecId: req.GetAnalysisSpecId(),
		Role:           v1.AnalysisChatMessage_Agent,
		Text:           req.GetText(),
		About:          req.GetAbout(),
		Proposal:       req.GetProposal(),
		InReplyTo:      req.GetInReplyTo(),
	}
	if err := as.ReplyAnalysisChatMessage(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListAnalysisChatMessages(ctx context.Context, req *v1.AnalysisChatMessageListRequest) (*v1.AnalysisChatMessageList, error) {
	as, _, aerr := h.analyst(ctx, req.GetTopicId())
	if aerr != nil {
		return nil, aerr
	}
	items, err := as.ListAnalysisChatMessages(ctx, req.GetTopicId(), req.GetAnalysisSpecId(), req.GetAfter())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.AnalysisChatMessageList{Items: items}, nil
}

// checkMessage refuses what the contract answers 400 message_invalid.
func checkMessage(text string, about *v1.AnalysisChatMessage_About) *server.Error {
	switch {
	case strings.TrimSpace(text) == "":
		return badRequest("message_invalid", "a message needs text")
	case about == nil:
		return nil
	case about.GetCell() == nil && about.GetAnalysisId() == "" && about.GetQuote() == "":
		return badRequest("message_invalid", "an about needs a cell, an analysis or a quote")
	case (about.GetStep() != "" || about.GetRef() != "") && about.GetAnalysisId() == "":
		return badRequest("message_invalid", "an about with a step or a ref needs its analysis")
	case about.GetRef() != "" && !strings.HasPrefix(about.GetRef(), about.GetStep()+"/"):
		return badRequest("message_invalid", "an about's ref does not start with its step")
	}
	return nil
}

// heldAbout refuses an about naming what the spec does not hold: 404 for an
// unknown spec or analysis, 422 for a cell its latest revision's run does not
// hold, another spec's analysis, or a ref that analysis's receipt does not
// hold. It reads before the store's write: a revision landing between the two
// leaves a cell checked against the run the message was written about.
func (h *Handlers) heldAbout(ctx context.Context, as store.Analyses, topicID, specID string, about *v1.AnalysisChatMessage_About) *server.Error {
	spec, err := as.GetAnalysisSpec(ctx, topicID, specID, 0)
	if err != nil {
		return mapErr(err)
	}
	if cell := about.GetCell(); cell != nil {
		rs, rerr := h.runStore()
		if rerr != nil {
			return rerr
		}
		held, err := rs.HoldsCell(ctx, topicID, spec.GetSelection().GetRunId(), cell)
		if err != nil {
			return mapErr(err)
		}
		if !held {
			return invalidContent("the latest revision's run holds no such cell")
		}
	}
	if id := about.GetAnalysisId(); id != "" {
		a, err := as.GetAnalysis(ctx, topicID, id)
		if err != nil {
			return mapErr(err)
		}
		if a.GetAnalysisSpecId() != specID {
			return invalidContent("the analysis is another spec's")
		}
		if ref := about.GetRef(); ref != "" && !holdsRef(a.GetReceipt(), ref) {
			return invalidContent("the analysis's receipt holds no such ref")
		}
	}
	return nil
}

func holdsRef(receipt *v1.AnalysisReceipt, ref string) bool {
	for _, v := range receipt.GetValues() {
		if v.GetRef() == ref {
			return true
		}
	}
	return false
}

// heldProposal refuses a proposal the store would refuse on write, so that a
// refusal of the spec's session, revision or sandbox answers before one of the
// proposal's content: 403 for a spec with no session, 409 for a base_revision
// that is not the spec's latest or a sandbox that is not the session's.
func (h *Handlers) heldProposal(ctx context.Context, as store.Analyses, req *v1.AnalysisChatMessageReplyRequest) *server.Error {
	session, err := as.AnalysisSessionSandbox(ctx, req.GetTopicId(), req.GetAnalysisSpecId())
	if err != nil {
		return mapErr(err)
	}
	if session == v1.AnalysisSandbox_Unspecified {
		return mapErr(store.NotRunner)
	}
	latest, err := as.GetAnalysisSpec(ctx, req.GetTopicId(), req.GetAnalysisSpecId(), 0)
	if err != nil {
		return mapErr(err)
	}
	p := req.GetProposal()
	switch {
	case p.GetBaseRevision() != latest.GetRevision():
		return mapErr(store.StaleRevision)
	case p.GetSandbox() != session:
		return mapErr(store.SandboxChanged)
	}
	return nil
}
