package storetest

import (
	"crypto/elliptic"
	"encoding/asn1"
	"encoding/base64"
	"math/big"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

// Clauses every replay case quotes.
const (
	acceptedOnce     = "a challenge is accepted once across the store, whatever the record's id"
	heldAfterRemoval = "it stays held after RemoveContent"
)

var enrollUserReplayCases = []storeCase{
	{
		name:    "a sign-up replayed under a fresh id",
		promise: acceptedOnce,
		given:   []step{adaEnrolled},
		call:    func(sc *scene) error { return sc.s.EnrollUser(sc.ctx, replayUser(sc, false), sc.ada.publicKey, "") },
		want:    store.AlreadyExists,
		then:    []step{adaReadsBack},
	},
	{
		name:    "a sign-up replayed under a fresh id, its signature re-encoded",
		promise: acceptedOnce,
		given:   []step{adaEnrolled},
		call:    func(sc *scene) error { return sc.s.EnrollUser(sc.ctx, replayUser(sc, true), sc.ada.publicKey, "") },
		want:    store.AlreadyExists,
		then:    []step{adaReadsBack},
	},
	{
		name:    "a sign-up replayed under a fresh id after its content was removed",
		promise: heldAfterRemoval,
		remover: true,
		given:   []step{adaEnrolled, targets(func(sc *scene) proto.Message { return sc.ada.user }), removeFirst},
		call:    func(sc *scene) error { return sc.s.EnrollUser(sc.ctx, replayUser(sc, false), sc.ada.publicKey, "") },
		want:    store.AlreadyExists,
	},
}

var enrollKeyReplayCases = []storeCase{
	{
		name:    "an enrolment replayed under a fresh id",
		promise: acceptedOnce,
		given:   []step{adaEnrolled, deviceKeyEnrolled, keyReplayed(false)},
		call:    adaEnrolsDevice,
		want:    store.AlreadyExists,
		then:    []step{adaHasOnlyTheDeviceKey},
	},
	{
		name:    "an enrolment replayed under a fresh id, its signature re-encoded",
		promise: acceptedOnce,
		given:   []step{adaEnrolled, deviceKeyEnrolled, keyReplayed(true)},
		call:    adaEnrolsDevice,
		want:    store.AlreadyExists,
		then:    []step{adaHasOnlyTheDeviceKey},
	},
}

var createTopicReplayCases = []storeCase{
	{
		name:    "a topic replayed under a fresh id",
		promise: acceptedOnce,
		given:   []step{adaEnrolled, adasTopicExists, topicReplayed(false)},
		call:    adaSubmitsTopic,
		want:    store.AlreadyExists,
		then:    []step{topicUnknown},
	},
	{
		name:    "a topic replayed under a fresh id, its signature re-encoded",
		promise: acceptedOnce,
		given:   []step{adaEnrolled, adasTopicExists, topicReplayed(true)},
		call:    adaSubmitsTopic,
		want:    store.AlreadyExists,
		then:    []step{topicUnknown},
	},
	{
		name:    "a topic replayed under a fresh id after its content was removed",
		promise: heldAfterRemoval,
		remover: true,
		given:   []step{adaEnrolled, adasTopicExists, targets(func(sc *scene) proto.Message { return sc.storedTopic }), removeFirst, topicReplayed(false)},
		call:    adaSubmitsTopic,
		want:    store.AlreadyExists,
		then:    []step{topicUnknown},
	},
}

var createPropReplayCases = []storeCase{
	{
		name:    "a prop replayed under a fresh id",
		promise: acceptedOnce,
		given:   []step{adaEnrolled, adasTopicAndPropExist, propReplayed(false)},
		call:    adaSubmitsProp,
		want:    store.AlreadyExists,
		then:    []step{propUnknown},
	},
	{
		name:    "a prop replayed under a fresh id, its signature re-encoded",
		promise: acceptedOnce,
		given:   []step{adaEnrolled, adasTopicAndPropExist, propReplayed(true)},
		call:    adaSubmitsProp,
		want:    store.AlreadyExists,
		then:    []step{propUnknown},
	},
	{
		name:    "a prop replayed under a fresh id after its content was removed",
		promise: heldAfterRemoval,
		remover: true,
		given:   []step{adaEnrolled, adasTopicAndPropExist, targets(func(sc *scene) proto.Message { return sc.storedProp }), removeFirst, propReplayed(false)},
		call:    adaSubmitsProp,
		want:    store.AlreadyExists,
		then:    []step{propUnknown},
	},
}

var setVoteReplayCases = []storeCase{
	{
		name:    "a vote replayed after a newer one, which stays",
		promise: acceptedOnce,
		given:   []step{adaEnrolled, adasTopicAndPropExist, adaVoted, adaVotedAgainst, voteReplayed(false)},
		call:    adaSubmitsVote,
		want:    store.AlreadyExists,
		then:    []step{votesAreTheNewerOnly},
	},
	{
		name:    "a vote replayed after a newer one, its signature re-encoded",
		promise: acceptedOnce,
		given:   []step{adaEnrolled, adasTopicAndPropExist, adaVoted, adaVotedAgainst, voteReplayed(true)},
		call:    adaSubmitsVote,
		want:    store.AlreadyExists,
		then:    []step{votesAreTheNewerOnly},
	},
}

// replayUser is Ada's stored sign-up under a fresh id, its signature
// re-encoded where reencode is set.
func replayUser(sc *scene, reencode bool) *v1.UserSigned {
	again := replayOf(sc, sc.ada.user, reencode)
	again.Id = store.NewID(store.UserID)
	return again
}

// keyReplayed, topicReplayed and propReplayed make the draft the call under
// test submits the stored record under a fresh id, its signature re-encoded
// where reencode is set.

func keyReplayed(reencode bool) step {
	return func(sc *scene) {
		sc.key = replayOf(sc, sc.storedKey, reencode)
		sc.key.Id = store.NewID(store.KeyID)
	}
}

func topicReplayed(reencode bool) step {
	return func(sc *scene) {
		sc.topic = replayOf(sc, sc.storedTopic, reencode)
		sc.topic.Id = store.NewID(store.TopicID)
	}
}

func propReplayed(reencode bool) step {
	return func(sc *scene) {
		sc.prop = replayOf(sc, sc.storedProp, reencode)
		sc.prop.Id = store.NewID(store.PropID)
	}
}

// voteReplayed makes the draft Ada's first vote, as stored.
func voteReplayed(reencode bool) step {
	return func(sc *scene) { sc.vote = replayOf(sc, sc.standingVote, reencode) }
}

// adaVotedAgainst replaces Ada's standing vote with a newer one.
func adaVotedAgainst(sc *scene) {
	adaDraftsVoteAgainst(sc)
	sc.must(adaSubmitsVote(sc), "record Ada's newer vote")
	sc.secondVote = sc.vote
}

func votesAreTheNewerOnly(sc *scene) { sc.votesAre(sc.secondVote) }

// replayOf is a copy of record, its user signature re-encoded where reencode
// is set.
func replayOf[M interface {
	proto.Message
	GetUserSignature() *v1.Signature
}](sc *scene, record M, reencode bool) M {
	sc.t.Helper()
	again := proto.Clone(record).(M)
	if reencode {
		a := again.GetUserSignature().GetAssertion()
		a.Signature = sc.otherS(a.GetSignature())
	}
	return again
}

// otherS is an ES256 signature, base64url of ASN.1 DER, with s replaced by
// n−s: different bytes that verify over the same challenge.
func (sc *scene) otherS(sig string) string {
	sc.t.Helper()
	der, err := base64.RawURLEncoding.DecodeString(sig)
	sc.must(err, "decode the signature")
	var rs struct{ R, S *big.Int }
	_, err = asn1.Unmarshal(der, &rs)
	sc.must(err, "parse the signature")
	rs.S = new(big.Int).Sub(elliptic.P256().Params().N, rs.S)
	der, err = asn1.Marshal(rs)
	sc.must(err, "re-encode the signature")
	return base64.RawURLEncoding.EncodeToString(der)
}
