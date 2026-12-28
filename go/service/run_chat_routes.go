package service

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) SendRunChatMessage(ctx context.Context, req *v1.RunChatMessageSendRequest) (*v1.RunChatMessage, error) {
	cs, cerr := h.runChatStore()
	if cerr != nil {
		return nil, cerr
	}
	rs, caller, rerr := h.runner(ctx)
	if rerr != nil {
		return nil, rerr
	}
	// A backend serves this route outside Register, calling this method
	// from its own handler, so it re-checks what the gate does.
	if _, merr := h.member(ctx, req.GetTopicId()); merr != nil {
		return nil, merr
	}
	if h.runWorker == "" {
		return nil, unavailable("no agent is bound to answer", nil)
	}
	if strings.TrimSpace(req.GetText()) == "" {
		return nil, badRequest(routes.CodeMessageInvalid, "a message needs text")
	}
	if _, err := rs.GetRun(ctx, req.GetTopicId(), req.GetRunId()); err != nil {
		return nil, mapErr(err)
	}
	if cell := req.GetAbout(); cell != nil {
		if herr := h.heldCells(ctx, rs, req.GetTopicId(), req.GetRunId(), cell); herr != nil {
			return nil, herr
		}
	}
	if rerr := h.runChatUser.take(ctx, caller); rerr != nil {
		return nil, rerr
	}
	record := &v1.RunChatMessage{
		Recorded: timestamppb.New(h.now()),
		TopicId:  req.GetTopicId(),
		RunId:    req.GetRunId(),
		UserId:   caller,
		Role:     v1.AnalysisChatMessage_Member,
		Text:     req.GetText(),
		About:    req.GetAbout(),
	}
	if err := cs.SendRunChatMessage(ctx, record); err != nil {
		h.runChatUser.give(ctx, caller)
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ReplyRunChatMessage(ctx context.Context, req *v1.RunChatMessageReplyRequest) (*v1.RunChatMessage, error) {
	cs, cerr := h.runChatStore()
	if cerr != nil {
		return nil, cerr
	}
	rs, rerr := h.runStore()
	if rerr != nil {
		return nil, rerr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if _, err := h.store.GetTopic(ctx, req.GetTopicId()); err != nil {
		return nil, mapErr(err)
	}
	if h.runWorker == "" || caller != h.runWorker {
		return nil, mapErr(store.NotRunner)
	}
	if err := replyShaped(req); err != nil {
		return nil, badRequest(routes.CodeMessageInvalid, err.Error())
	}
	run, err := rs.GetRun(ctx, req.GetTopicId(), req.GetRunId())
	if err != nil {
		return nil, mapErr(err)
	}
	for _, cell := range req.GetCites() {
		if herr := h.heldCells(ctx, rs, req.GetTopicId(), req.GetRunId(), cell); herr != nil {
			return nil, herr
		}
	}
	for _, r := range req.GetProposal().GetRemoved() {
		if !extracted(run, r.GetPaperId()) {
			return nil, invalidContent(fmt.Sprintf("the run did not extract paper %s", r.GetPaperId()))
		}
	}
	if p := req.GetProposal(); p != nil {
		latest, err := rs.GetApprovedRun(ctx, req.GetTopicId(), req.GetRunId(), 0)
		if err != nil {
			return nil, mapErr(err)
		}
		// A proposal on an earlier base is judged by the store alone, which
		// answers 404 for a member with no conversation ahead of 409.
		if p.GetBaseRevision() == latest.GetRevision() {
			if err := proposedActsShaped(p, latest, req.GetUserId()); err != nil {
				return nil, badRequest(routes.CodeMessageInvalid, err.Error())
			}
		}
	}
	record := &v1.RunChatMessage{
		Recorded:  timestamppb.New(h.now()),
		TopicId:   req.GetTopicId(),
		RunId:     req.GetRunId(),
		UserId:    req.GetUserId(),
		Role:      v1.AnalysisChatMessage_Agent,
		Text:      req.GetText(),
		Cites:     req.GetCites(),
		Proposal:  req.GetProposal(),
		InReplyTo: req.GetInReplyTo(),
	}
	if err := cs.ReplyRunChatMessage(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListRunChatMessages(ctx context.Context, req *v1.RunChatMessageListRequest) (*v1.RunChatMessageList, error) {
	cs, cerr := h.runChatStore()
	if cerr != nil {
		return nil, cerr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	userID := req.GetUserId()
	if h.runWorker != "" && caller == h.runWorker {
		// The agent is no member: it reads the conversation it names.
		if _, err := h.store.GetTopic(ctx, req.GetTopicId()); err != nil {
			return nil, mapErr(err)
		}
		if userID == "" {
			return nil, badRequest(routes.CodeMessageInvalid, "the agent names the member whose conversation it reads")
		}
	} else {
		if _, merr := h.member(ctx, req.GetTopicId()); merr != nil {
			return nil, merr
		}
		if userID != "" && userID != caller {
			return nil, notMember("a member reads only their own conversation")
		}
		userID = caller
	}
	items, err := cs.ListRunChatMessages(ctx, req.GetTopicId(), req.GetRunId(), userID, req.GetAfter())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.RunChatMessageList{Items: items}, nil
}

// runChatStore is the backend holding runs' conversations, or a 501 if none
// does.
func (h *Handlers) runChatStore() (store.RunChats, *server.Error) {
	if h.runChats == nil {
		return nil, &server.Error{Status: http.StatusNotImplemented, Code: routes.CodeUnimplemented, Message: "no store for run conversations is configured"}
	}
	return h.runChats, nil
}

// heldCells is a 422 unless a result of the run holds cell.
func (h *Handlers) heldCells(ctx context.Context, rs store.Runs, topicID, runID string, cell *v1.AnalysisCell) *server.Error {
	held, err := rs.HoldsCell(ctx, topicID, runID, cell)
	if err != nil {
		return mapErr(err)
	}
	if !held {
		return invalidContent("the run holds no such cell")
	}
	return nil
}

// replyShaped is an error for a reply no agent can post: empty text, no
// member, a cell cited twice, or a proposal whose removals list a paper twice
// or give no reason.
func replyShaped(req *v1.RunChatMessageReplyRequest) error {
	if strings.TrimSpace(req.GetText()) == "" {
		return fmt.Errorf("a reply needs text")
	}
	if req.GetUserId() == "" {
		return fmt.Errorf("a reply names the member whose conversation it answers")
	}
	cited := map[string]bool{}
	for _, c := range req.GetCites() {
		key := c.GetRowId() + "\x00" + c.GetField()
		if cited[key] {
			return fmt.Errorf("cell %q of row %q is cited twice", c.GetField(), c.GetRowId())
		}
		cited[key] = true
	}
	papers := map[string]bool{}
	for _, r := range req.GetProposal().GetRemoved() {
		switch {
		case papers[r.GetPaperId()]:
			return fmt.Errorf("the proposal lists paper %s twice", r.GetPaperId())
		case strings.TrimSpace(r.GetWhy()) == "":
			return fmt.Errorf("the proposal's removal of paper %s gives no reason", r.GetPaperId())
		}
		papers[r.GetPaperId()] = true
	}
	return nil
}

// proposedActsShaped is an error for a proposal removal that neither stands
// in the latest approved version as it is, with its acts, nor holds exactly
// one Produced act by the member the reply answers, naming no run.
func proposedActsShaped(p *v1.RunChatMessage_Proposal, latest *v1.ApprovedRun, userID string) error {
	for _, r := range p.GetRemoved() {
		if slices.ContainsFunc(latest.GetRemoved(), func(held *v1.ApprovedRun_Removal) bool { return proto.Equal(held, r) }) {
			continue
		}
		if len(r.GetActs()) != 1 || r.GetActs()[0].GetAct() != v1.Provenance_Produced ||
			r.GetActs()[0].GetProducer().GetUserId() != userID || r.GetActs()[0].GetProducer().GetRunId() != "" {
			return fmt.Errorf("the proposal's removal of paper %s is neither held as it is nor one Produced act by the member", r.GetPaperId())
		}
	}
	return nil
}
