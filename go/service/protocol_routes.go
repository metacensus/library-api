package service

import (
	"context"
	"fmt"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) GetProtocol(ctx context.Context, req *v1.ProtocolGetRequest) (*v1.Protocol, error) {
	ps, perr := h.protocolStore()
	if perr != nil {
		return nil, perr
	}
	p, err := ps.GetProtocol(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	return p, nil
}

func (h *Handlers) CreateProtocol(ctx context.Context, req *v1.ProtocolCreateRequest) (*v1.Protocol, error) {
	ps, perr := h.protocolStore()
	if perr != nil {
		return nil, perr
	}
	record := &v1.Protocol{
		Id:       store.NewID(store.ProtocolID),
		Recorded: timestamppb.New(h.now()),
		TopicId:  req.GetTopicId(),
		Sections: req.GetSections(),
	}
	for _, s := range record.GetSections() {
		s.SectionId = ""
		for _, e := range s.GetElements() {
			e.ElementId = ""
		}
	}
	if err := mintParts(record, &v1.Protocol{}); err != nil {
		return nil, badRequest(routes.CodeProtocolInvalid, err.Error())
	}
	if err := ps.CreateProtocol(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) UpdateProtocol(ctx context.Context, req *v1.ProtocolUpdateRequest) (*v1.Protocol, error) {
	ps, perr := h.protocolStore()
	if perr != nil {
		return nil, perr
	}
	held, herr := topicProtocol(ctx, ps, req.GetTopicId(), req.GetProtocolId())
	if herr != nil {
		return nil, herr
	}
	record := &v1.Protocol{
		Id:       held.GetId(),
		Recorded: timestamppb.New(h.now()),
		TopicId:  held.GetTopicId(),
		Sections: req.GetSections(),
	}
	if err := mintParts(record, held); err != nil {
		return nil, badRequest(routes.CodeProtocolInvalid, err.Error())
	}
	if err := ps.UpdateProtocol(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// CreateProtocolRegistration mints the registration's id and recorded time,
// sets its author to the caller, and persists it once its digest is the
// topic's draft's as the protocol store answers it now.
func (h *Handlers) CreateProtocolRegistration(ctx context.Context, req *v1.ProtocolRegistrationCreateRequest) (*v1.ProtocolRegistrationSigned, error) {
	ps, perr := h.protocolStore()
	if perr != nil {
		return nil, perr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	draft, herr := topicProtocol(ctx, ps, req.GetTopicId(), req.GetProtocolId())
	if herr != nil {
		return nil, herr
	}
	digest, err := signing.Leaf(draft)
	if err != nil {
		return nil, mapErr(err)
	}
	if req.GetContent().GetProtocolSha256() != digest {
		return nil, invalidContent("protocolSha256 is not the digest of the protocol's draft")
	}
	record := &v1.ProtocolRegistrationSigned{
		Id:             store.NewID(store.ProtocolRegistrationID),
		Recorded:       timestamppb.New(h.now()),
		AuthorId:       caller,
		Content:        req.GetContent(),
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	if err := h.store.CreateProtocolRegistration(ctx, caller, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// ListProtocolRegistrations answers the protocol's registrations oldest first,
// once the protocol is the topic's.
func (h *Handlers) ListProtocolRegistrations(ctx context.Context, req *v1.ProtocolRegistrationListRequest) (*v1.ProtocolRegistrationList, error) {
	ps, perr := h.protocolStore()
	if perr != nil {
		return nil, perr
	}
	if _, herr := topicProtocol(ctx, ps, req.GetTopicId(), req.GetProtocolId()); herr != nil {
		return nil, herr
	}
	items, err := h.store.ListProtocolRegistrations(ctx, req.GetTopicId(), req.GetProtocolId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.ProtocolRegistrationList{Items: items}, nil
}

// topicProtocol is the topic's protocol when its id is protocolID, and a 404
// otherwise.
func topicProtocol(ctx context.Context, ps store.Protocols, topicID, protocolID string) (*v1.Protocol, *server.Error) {
	held, err := ps.GetProtocol(ctx, topicID)
	if err != nil {
		return nil, mapErr(err)
	}
	if held.GetId() != protocolID {
		return nil, mapErr(fmt.Errorf("%w: %s is not the topic's protocol", store.NotFound, protocolID))
	}
	return held, nil
}

// protocolStore is the backend holding protocols, or a 503 if none does.
func (h *Handlers) protocolStore() (store.Protocols, *server.Error) {
	if h.protocols == nil {
		return nil, unavailable("no store for protocols is configured", nil)
	}
	return h.protocols, nil
}

// member is the caller when they are a member of the topic: a 404 for an
// unknown topic, and a 403 for a caller who is not its member. A Member gate
// asks it; so do the two Session routes whose body or caller decides
// membership, CreateProp and ListRunChatMessages, and the two Member routes a
// backend serves outside Register (see gates).
func (h *Handlers) member(ctx context.Context, topicID string) (string, *server.Error) {
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return "", cerr
	}
	if _, err := h.store.GetTopic(ctx, topicID); err != nil {
		return "", mapErr(err)
	}
	_, err := h.store.GetMember(ctx, topicID, caller)
	if store.KindOf(err) == store.NotFound {
		return "", notMember("only a topic's member may use this route")
	}
	if err != nil {
		return "", mapErr(err)
	}
	return caller, nil
}

// mintParts gives each of record's sections and elements posted without an id
// a new one, and checks the rest: a posted id names a part of held, the
// protocol record replaces, and is posted once; an element has a type, and
// options exactly when it is a Radio or Checkbox.
func mintParts(record, held *v1.Protocol) error {
	heldSections, heldElements := map[string]bool{}, map[string]bool{}
	for _, s := range held.GetSections() {
		heldSections[s.GetSectionId()] = true
		for _, e := range s.GetElements() {
			heldElements[e.GetElementId()] = true
		}
	}
	seen := map[string]bool{}
	mint := func(id *string, kind store.IDKind, held map[string]bool) error {
		switch {
		case *id == "":
			*id = store.NewID(kind)
		case !held[*id]:
			return fmt.Errorf("%s names no part of the protocol", *id)
		case seen[*id]:
			return fmt.Errorf("%s is posted twice", *id)
		}
		seen[*id] = true
		return nil
	}
	for _, s := range record.GetSections() {
		if err := mint(&s.SectionId, store.ProtocolSectionID, heldSections); err != nil {
			return err
		}
		for _, e := range s.GetElements() {
			if err := mint(&e.ElementId, store.ProtocolElementID, heldElements); err != nil {
				return err
			}
			choice := e.GetType() == v1.ProtocolElement_Radio || e.GetType() == v1.ProtocolElement_Checkbox
			switch {
			case e.GetType() == v1.ProtocolElement_Unspecified:
				return fmt.Errorf("element %s has no type", e.GetElementId())
			case choice && len(e.GetOptions()) == 0:
				return fmt.Errorf("element %s is a %s with no options", e.GetElementId(), e.GetType())
			case !choice && len(e.GetOptions()) > 0:
				return fmt.Errorf("element %s is a %s, which has no options", e.GetElementId(), e.GetType())
			}
		}
	}
	return nil
}
