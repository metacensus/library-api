package storetest

import (
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var createProtocolCases = []storeCase{
	{
		name:    "persists a topic's first protocol",
		promise: "CreateProtocol persists a topic's first protocol.",
		given:   []step{protocolDrafted},
		call:    createProtocol,
		then:    []step{protocolReadsBack},
	},
	{
		name:    "the topic already has a protocol",
		promise: "AlreadyExists if the topic already has one",
		given:   []step{protocolHeld, protocolDrafted, sameTopic},
		call:    createProtocol,
		want:    store.AlreadyExists,
		then:    []step{heldProtocolReadsBack},
	},
	{
		name:    "id collision",
		promise: "AlreadyExists if the topic already has one, or on id collision.",
		given:   []step{protocolHeld, protocolDrafted, sameProtocolID},
		call:    createProtocol,
		want:    store.AlreadyExists,
		then:    []step{heldProtocolReadsBack},
	},
}

var getProtocolCases = []storeCase{
	{
		name:    "returns the topic's protocol as written",
		promise: "GetProtocol returns the topic's protocol.",
		given:   []step{protocolHeld},
		call:    getHeldProtocol,
		then:    []step{gotHeldProtocol},
	},
	{
		name:    "the topic has none",
		promise: "NotFound if it has none.",
		given:   []step{protocolDrafted},
		call:    getProtocol,
		want:    store.NotFound,
	},
}

var updateProtocolCases = []storeCase{
	{
		name:    "replaces the protocol whole",
		promise: "UpdateProtocol replaces the topic's protocol whole with record.",
		given:   []step{protocolHeld, protocolEdited},
		call:    updateProtocol,
		then:    []step{protocolReadsBack},
	},
	{
		name:    "the topic has no protocol",
		promise: "NotFound if the topic has no protocol whose id is record's.",
		given:   []step{protocolDrafted},
		call:    updateProtocol,
		want:    store.NotFound,
	},
	{
		name:    "another protocol's id",
		promise: "NotFound if the topic has no protocol whose id is record's.",
		given:   []step{protocolHeld, protocolEdited, otherProtocolID},
		call:    updateProtocol,
		want:    store.NotFound,
		then:    []step{heldProtocolReadsBack},
	},
}

// protocolDrafted is a protocol of a topic of its own, one section holding a
// Text and a Radio element.
func protocolDrafted(sc *scene) {
	sc.protocol = &v1.Protocol{
		Id:       store.NewID(store.ProtocolID),
		Recorded: timestamppb.New(recordedAt),
		TopicId:  store.NewID(store.TopicID),
		Sections: []*v1.ProtocolSection{{
			SectionId: store.NewID(store.ProtocolSectionID),
			Title:     "Study",
			Elements: []*v1.ProtocolElement{
				{ElementId: store.NewID(store.ProtocolElementID), Type: v1.ProtocolElement_Text, Name: "first_author", Label: "First author", Placeholder: "Surname", Required: true},
				{ElementId: store.NewID(store.ProtocolElementID), Type: v1.ProtocolElement_Radio, Name: "design", Label: "Study design", Options: []*v1.ProtocolOption{
					{Value: "rct", Label: "Randomized controlled trial"},
					{Value: "cohort", Label: "Cohort"},
				}},
			},
		}},
	}
}

func protocolHeld(sc *scene) {
	protocolDrafted(sc)
	sc.must(createProtocol(sc), "create the protocol")
	sc.heldProtocol = proto.Clone(sc.protocol).(*v1.Protocol)
}

// protocolEdited is the held protocol with its second element dropped, a
// section added and a new recorded.
func protocolEdited(sc *scene) {
	p := proto.Clone(sc.heldProtocol).(*v1.Protocol)
	p.Recorded = timestamppb.New(recordedAt.Add(time.Second))
	p.Sections[0].Elements = p.Sections[0].Elements[:1]
	p.Sections = append(p.Sections, &v1.ProtocolSection{
		SectionId: store.NewID(store.ProtocolSectionID),
		Title:     "Outcomes",
		Elements: []*v1.ProtocolElement{
			{ElementId: store.NewID(store.ProtocolElementID), Type: v1.ProtocolElement_Number, Name: "patients", Label: "Patients", Placeholder: "0"},
		},
	})
	sc.protocol = p
}

func sameTopic(sc *scene)       { sc.protocol.TopicId = sc.heldProtocol.GetTopicId() }
func sameProtocolID(sc *scene)  { sc.protocol.Id = sc.heldProtocol.GetId() }
func otherProtocolID(sc *scene) { sc.protocol.Id = store.NewID(store.ProtocolID) }

func createProtocol(sc *scene) error {
	return sc.ps.CreateProtocol(sc.ctx, proto.Clone(sc.protocol).(*v1.Protocol))
}

func updateProtocol(sc *scene) error {
	return sc.ps.UpdateProtocol(sc.ctx, proto.Clone(sc.protocol).(*v1.Protocol))
}

func getProtocol(sc *scene) (err error) {
	sc.got, err = sc.ps.GetProtocol(sc.ctx, sc.protocol.GetTopicId())
	return err
}

func getHeldProtocol(sc *scene) (err error) {
	sc.got, err = sc.ps.GetProtocol(sc.ctx, sc.heldProtocol.GetTopicId())
	return err
}

func gotHeldProtocol(sc *scene) {
	sc.t.Helper()
	assertRecord(sc, sc.got, sc.heldProtocol)
}

// protocolReadsBack reads the topic's protocol back as the call wrote it.
func protocolReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getProtocol(sc), "read the protocol back")
	assertRecord(sc, sc.got, sc.protocol)
}

// heldProtocolReadsBack reads the held protocol back unchanged.
func heldProtocolReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getHeldProtocol(sc), "read the held protocol back")
	gotHeldProtocol(sc)
}
