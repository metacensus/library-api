package service

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ListProps answers the topic's props, filtered by the request's type and
// paper_id where set.
func (h *Handlers) ListProps(ctx context.Context, req *v1.PropListRequest) (*v1.PropList, error) {
	props, err := h.store.ListProps(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	items := make([]*v1.PropSigned, 0, len(props))
	for _, p := range props {
		c := p.GetContent()
		if t := req.GetType(); t != v1.Prop_Unspecified && c.GetType() != t {
			continue
		}
		if id := req.GetPaperId(); id != "" && c.GetSubject().GetPaperId() != id {
			continue
		}
		items = append(items, p)
	}
	return &v1.PropList{Items: items}, nil
}

func (h *Handlers) GetProp(ctx context.Context, req *v1.PropGetRequest) (*v1.PropSigned, error) {
	prop, err := h.store.GetProp(ctx, req.GetTopicId(), req.GetPropId())
	if err != nil {
		return nil, mapErr(err)
	}
	return prop, nil
}

// CreateProp mints the prop's id and recorded time, sets its author to the
// caller, wraps the client's content and signature, persists under
// content.topic_id, and echoes the record. The topic-id agreement between path
// and signed content is already enforced by the generated binding; the topic's
// existence is the store's to check.
func (h *Handlers) CreateProp(ctx context.Context, req *v1.PropCreateRequest) (*v1.PropSigned, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	record := &v1.PropSigned{
		Id:             store.NewID(store.PropID),
		Recorded:       timestamppb.New(h.now()),
		AuthorId:       id,
		Content:        req.GetContent(),
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	if err := h.store.CreateProp(ctx, id, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListVotes(ctx context.Context, req *v1.VoteListRequest) (*v1.VoteList, error) {
	votes, err := h.store.ListVotes(ctx, req.GetTopicId(), req.GetPropId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.VoteList{Items: votes}, nil
}

func (h *Handlers) ListTopicVotes(ctx context.Context, req *v1.TopicVoteListRequest) (*v1.VoteList, error) {
	votes, err := h.store.ListTopicVotes(ctx, req.GetTopicId(), req.GetUserId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.VoteList{Items: votes}, nil
}

// SetVote records the caller's position on one prop. A vote carries no id — it
// is keyed by (prop, user) — so the server mints only recorded. The vote's
// user_id must be the session caller (re-checked in the store, which also binds
// the author key to the caller).
func (h *Handlers) SetVote(ctx context.Context, req *v1.VoteSetRequest) (*v1.VoteSigned, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if req.GetContent().GetUserId() != id {
		return nil, unauthenticated("the vote's user_id is not the session caller")
	}
	record := &v1.VoteSigned{
		Recorded:       timestamppb.New(h.now()),
		Content:        req.GetContent(),
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	if err := h.store.SetVote(ctx, id, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}
