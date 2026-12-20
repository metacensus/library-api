package service

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) ListTopics(ctx context.Context, req *v1.TopicListRequest) (*v1.TopicList, error) {
	var topics []*v1.TopicSigned
	var err error
	if req.GetMemberId() != "" {
		topics, err = h.store.ListMemberTopics(ctx, req.GetMemberId())
	} else {
		topics, err = h.store.ListTopics(ctx)
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.TopicList{Items: topics}, nil
}

func (h *Handlers) GetTopic(ctx context.Context, req *v1.TopicGetRequest) (*v1.TopicSigned, error) {
	topic, err := h.store.GetTopic(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	return topic, nil
}

// CreateTopic mints the id and recorded time, sets its author to the caller,
// wraps the client's content and signature into the record, persists it, and
// echoes it back.
func (h *Handlers) CreateTopic(ctx context.Context, req *v1.TopicCreateRequest) (*v1.TopicSigned, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	record := &v1.TopicSigned{
		Id:             store.NewID(store.TopicID),
		Recorded:       timestamppb.New(h.now()),
		AuthorId:       id,
		Content:        req.GetContent(),
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	if err := h.store.CreateTopic(ctx, id, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListMembers(ctx context.Context, req *v1.MemberListRequest) (*v1.MemberList, error) {
	members, err := h.store.ListMembers(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.MemberList{Items: members}, nil
}

func (h *Handlers) GetMember(ctx context.Context, req *v1.MemberGetRequest) (*v1.Member, error) {
	member, err := h.store.GetMember(ctx, req.GetTopicId(), req.GetUserId())
	if err != nil {
		return nil, mapErr(err)
	}
	return member, nil
}
