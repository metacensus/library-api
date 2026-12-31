package storetest

import (
	"time"

	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Each user-signed write, and ProveDeviceLink's and CreateKeyRequest's
// possession, is held to store.SignatureWindow: a case moves the draft's
// recorded so its signature lies at the window, or a millisecond past it, on
// either side.
var (
	createAccountWindowCases = windowCases(windowed{
		given: []step{adaDrafted},
		draft: func(sc *scene) (*timestamppb.Timestamp, *timestamppb.Timestamp) {
			return sc.ada.user.GetRecorded(), sc.ada.user.GetUserSignature().GetTime()
		},
		forge:   adaEnrolmentAltered,
		invalid: "SignatureInvalid if the enrolling assertion does not stand",
		stale:   staleWrite,
		call:    enrolAda,
		landed:  []step{adaReadsBack},
		refused: []step{adaIDUnknown, adaEmailFree},
	})
	enrollKeyWindowCases = append(windowCases(windowed{
		given: []step{adaEnrolled, deviceDrafted, keyDrafted},
		draft: func(sc *scene) (*timestamppb.Timestamp, *timestamppb.Timestamp) {
			return sc.key.GetRecorded(), sc.key.GetUserSignature().GetTime()
		},
		forge:   keyAltered,
		invalid: "SignatureInvalid if either signature does not stand.",
		stale:   staleWrite,
		call:    adaEnrolsDevice,
		landed:  []step{deviceKeyBound, adaListsTheDeviceKey},
		refused: []step{deviceKeyUnbound, adaHasNoKeys},
	}), storeCase{
		name:    "possession signed an hour before recorded",
		promise: "is checked for possession, not time",
		given:   []step{adaEnrolled, deviceDrafted, keyDrafted, possessionSignedAnHourEarly},
		call:    adaEnrolsDevice,
		then:    []step{deviceKeyBound, adaListsTheDeviceKey},
	})
	createKeyRevocationWindowCases = windowCases(windowed{
		given: []step{adaEnrolled, adaHoldsTwoDevices, revocationOfDevice},
		draft: func(sc *scene) (*timestamppb.Timestamp, *timestamppb.Timestamp) {
			return sc.revocation.GetRecorded(), sc.revocation.GetUserSignature().GetTime()
		},
		forge:   revocationAltered,
		invalid: "SignatureInvalid if the signature does not stand.",
		stale:   staleWrite,
		call:    adaRevokes,
		landed:  []step{adaListsTheRevocation, deviceSignsNothing},
		refused: refusedRevocation,
	})
	createTopicWindowCases = windowCases(windowed{
		given: []step{adaEnrolled, adaDraftsTopic},
		draft: func(sc *scene) (*timestamppb.Timestamp, *timestamppb.Timestamp) {
			return sc.topic.GetRecorded(), sc.topic.GetUserSignature().GetTime()
		},
		forge:   topicAltered,
		invalid: "SignatureInvalid if the signature does not stand",
		stale:   staleWrite,
		call:    adaSubmitsTopic,
		landed:  []step{topicReadsBack},
		refused: []step{topicUnknown},
	})
	createPropWindowCases = windowCases(windowed{
		given: []step{adaEnrolled, adasTopicExists, adaDraftsProp},
		draft: func(sc *scene) (*timestamppb.Timestamp, *timestamppb.Timestamp) {
			return sc.prop.GetRecorded(), sc.prop.GetUserSignature().GetTime()
		},
		forge:   propAltered,
		invalid: "SignatureInvalid if the signature does not stand",
		stale:   staleWrite,
		call:    adaSubmitsProp,
		landed:  []step{propReadsBack},
		refused: []step{propUnknown},
	})
	setVoteWindowCases = windowCases(windowed{
		given: []step{adaEnrolled, adasTopicAndPropExist, adaDraftsVote},
		draft: func(sc *scene) (*timestamppb.Timestamp, *timestamppb.Timestamp) {
			return sc.vote.GetRecorded(), sc.vote.GetUserSignature().GetTime()
		},
		forge:   voteAltered,
		invalid: "SignatureInvalid if the signature does not stand",
		stale:   staleWrite,
		call:    adaSubmitsVote,
		landed:  []step{votesAreTheDraftOnly},
		refused: []step{noVotes},
	})
	createProtocolRegistrationWindowCases = windowCases(windowed{
		given: []step{adaEnrolled, adasTopicExists, adaDraftsRegistration},
		draft: func(sc *scene) (*timestamppb.Timestamp, *timestamppb.Timestamp) {
			return sc.registration.GetRecorded(), sc.registration.GetUserSignature().GetTime()
		},
		forge:   registrationAltered,
		invalid: "SignatureInvalid if the signature does not stand",
		stale:   staleWrite,
		call:    adaSubmitsRegistration,
		landed:  []step{registrationsAreTheDraftOnly},
		refused: []step{noRegistrations},
	})
	proveDeviceLinkWindowCases = windowCases(windowed{
		given: []step{linkHeld, claimDrafted, linkClaimed, linkPossessionDrafted},
		draft: func(sc *scene) (*timestamppb.Timestamp, *timestamppb.Timestamp) {
			return sc.dls.possession.GetRecorded(), sc.dls.possession.GetTime()
		},
		forge:   linkPossessionByAnotherKey,
		invalid: "SignatureInvalid if it does not verify",
		stale:   "SignatureStale if it verifies but its time is more than SignatureWindow from its recorded",
		call:    proveHeldLink,
		landed:  []step{heldLinkIsProven},
		refused: []step{heldLinkReadsBack},
	})
)

// windowed is one write's window cases: given drafts the record, draft names
// its recorded and its signature's time, forge leaves its signature standing
// no more, and landed and refused observe the write taken and refused.
type windowed struct {
	given           []step
	draft           func(*scene) (recorded, signed *timestamppb.Timestamp)
	forge           step
	invalid         string // the method's SignatureInvalid clause
	stale           string // the method's SignatureStale clause
	call            func(*scene) error
	landed, refused []step
}

const (
	staleWrite = "SignatureStale if its time is more than SignatureWindow from recorded"
	timely     = "nil at the window itself"
)

func windowCases(w windowed) []storeCase {
	at := func(d time.Duration) []step {
		return append(w.given[:len(w.given):len(w.given)], signedFromRecorded(d, w.draft))
	}
	past := store.SignatureWindow + time.Millisecond
	return []storeCase{
		{name: "signed the window before recorded", promise: timely, given: at(-store.SignatureWindow), call: w.call, then: w.landed},
		{name: "signed the window after recorded", promise: timely, given: at(store.SignatureWindow), call: w.call, then: w.landed},
		{name: "signed a millisecond more than the window before recorded", promise: w.stale, given: at(-past), call: w.call, want: store.SignatureStale, then: w.refused},
		{name: "signed a millisecond more than the window after recorded", promise: w.stale, given: at(past), call: w.call, want: store.SignatureStale, then: w.refused},
		{
			name:    "forged and signed an hour before recorded",
			promise: w.invalid,
			hard:    true,
			given:   append(w.given[:len(w.given):len(w.given)], w.forge, signedFromRecorded(-time.Hour, w.draft)),
			call:    w.call,
			want:    store.SignatureInvalid,
			then:    w.refused,
		},
	}
}

// signedFromRecorded moves the draft's recorded so that its signature's time
// lies d from it: before it when d is negative. The signature is untouched,
// as recorded is not part of its challenge.
func signedFromRecorded(d time.Duration, draft func(*scene) (recorded, signed *timestamppb.Timestamp)) step {
	return func(sc *scene) {
		recorded, signed := draft(sc)
		t := signed.AsTime().Add(-d)
		recorded.Seconds, recorded.Nanos = t.Unix(), int32(t.Nanosecond())
	}
}

// possessionSignedAnHourEarly re-signs the enrolment's possession an hour
// before its record's recorded, its user_signature still inside the window.
func possessionSignedAnHourEarly(sc *scene) {
	_, sc.possession = sc.signAt(sc.dev.key, sc.dev.keyID, sc.key.GetContent(), recordedAt.Add(-time.Hour))
}
