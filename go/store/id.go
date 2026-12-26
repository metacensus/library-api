package store

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// IDKind is the prefix naming what an id identifies. An id is
// "<kind>:<UUIDv7>", e.g. "topc:0192a642-817d-7a3e-a282-d7a282ebd482", so an id
// carries its kind and sorts by when it was minted. The wire still types ids as
// plain strings.
type IDKind string

const (
	UserID          IDKind = "user"
	TopicID         IDKind = "topc"
	PropID          IDKind = "prop"
	KeyID           IDKind = "key"
	KeyRevocationID IDKind = "key-revocation"

	PublicationID        IDKind = "publ"
	PublicationVersionID IDKind = "version"
	PublicationFileID    IDKind = "file"
	PaperID              IDKind = "papr"

	ProtocolID        IDKind = "prtc"
	ProtocolSectionID IDKind = "psec"
	ProtocolElementID IDKind = "pelm"

	// A signed registration of a protocol's draft.
	ProtocolRegistrationID IDKind = "preg"

	MethodologyID IDKind = "methodology"
	QuestionID    IDKind = "question"

	AnalysisSpecID IDKind = "analysisspec"
	AnalysisID     IDKind = "analysis"

	PaperFilterID IDKind = "paperfilter"

	// The parts of a methodology.
	MethodologyScaleID     IDKind = "scal"
	MethodologyGroupID     IDKind = "mgrp"
	MethodologyCriterionID IDKind = "crit"

	// A run, and what it holds.
	RunID        IDKind = "run"
	ResultID     IDKind = "result"
	VocabularyID IDKind = "vocabulary"
	ReviewSetID  IDKind = "review-set"
	JudgmentID   IDKind = "judgment"

	// A device's request to join an account.
	DeviceLinkID IDKind = "link"
)

// Kinds is every kind an id is minted under.
var Kinds = []IDKind{
	UserID,
	TopicID,
	PropID,
	KeyID,
	KeyRevocationID,
	PublicationID,
	PublicationVersionID,
	PublicationFileID,
	PaperID,
	ProtocolID,
	ProtocolSectionID,
	ProtocolElementID,
	ProtocolRegistrationID,
	MethodologyID,
	QuestionID,
	AnalysisSpecID,
	AnalysisID,
	PaperFilterID,
	MethodologyScaleID,
	MethodologyGroupID,
	MethodologyCriterionID,
	RunID,
	ResultID,
	VocabularyID,
	ReviewSetID,
	JudgmentID,
	DeviceLinkID,
}

// NewID mints a fresh id of kind k.
func NewID(k IDKind) string {
	// uuid.NewV7 fails only if crypto/rand does; a panic is better than
	// minting a predictable id.
	return string(k) + ":" + uuid.Must(uuid.NewV7()).String()
}

// ParseID returns the UUIDv7 suffix of an id of kind k. Anything else — another
// kind, another UUID version, or a UUID not in canonical lowercase form — is
// InvalidContent.
func ParseID(k IDKind, id string) (uuid.UUID, error) {
	suffix, ok := strings.CutPrefix(id, string(k)+":")
	if !ok {
		return uuid.UUID{}, fmt.Errorf("%w: %q is not a %s id", InvalidContent, id, k)
	}
	u, err := uuid.Parse(suffix)
	if err != nil || u.String() != suffix || u.Version() != 7 || u.Variant() != uuid.RFC4122 {
		return uuid.UUID{}, fmt.Errorf("%w: %q is not a %s id", InvalidContent, id, k)
	}
	return u, nil
}
