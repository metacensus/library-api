package storetest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"sync"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	liveLinkClause    = "A link whose `expires` has passed, read against the store's clock, reads as absent (NotFound) everywhere."
	linkTakenClause   = "AlreadyExists if the id, or the code among live links, is taken."
	linkTransitClause = "ClaimDeviceLink moves a Pending link to Claimed, atomically."
)

var createDeviceLinkCases = []storeCase{
	{
		name:    "stores a Pending link",
		promise: "CreateDeviceLink stores a minted Pending link",
		given:   []step{linkDrafted},
		call:    createLink,
		then:    []step{linkReadsBack},
	},
	{
		name:    "the id is taken",
		promise: linkTakenClause,
		given:   []step{linkHeld, linkDrafted, sameLinkID},
		call:    createLink,
		want:    store.AlreadyExists,
		then:    []step{heldLinkReadsBack},
	},
	{
		name:    "the code is held by a live link",
		promise: linkTakenClause,
		given:   []step{linkHeld, linkDrafted, sameCode},
		call:    createLink,
		want:    store.AlreadyExists,
		then:    []step{heldLinkReadsBack},
	},
	{
		name:    "the code was held by a link that has expired",
		promise: linkTakenClause,
		given:   []step{linkHeldExpired, linkDrafted, sameCode},
		call:    createLink,
		then:    []step{linkReadsBack, linkLookedUpByItsCode},
	},
}

var getDeviceLinkCases = []storeCase{
	{
		name:    "returns the link as written",
		promise: "GetDeviceLink returns the live link with the id.",
		given:   []step{linkHeld},
		call:    getHeldLink,
		then:    []step{gotHeldLink},
	},
	{
		name:    "no link has the id",
		promise: "NotFound if there is none.",
		given:   []step{linkDrafted},
		call:    getLink,
		want:    store.NotFound,
	},
	{
		name:    "the link has expired",
		promise: liveLinkClause,
		given:   []step{linkHeldExpired},
		call:    getHeldLink,
		want:    store.NotFound,
	},
}

var lookupDeviceLinkCases = []storeCase{
	{
		name:    "finds a Pending link by its code",
		promise: "LookupDeviceLink finds the live link holding a normalised code.",
		given:   []step{linkHeld},
		call:    lookupHeldLink,
		then:    []step{gotHeldLink},
	},
	{
		name:    "finds a Claimed link by its code",
		promise: "LookupDeviceLink finds the live link holding a normalised code.",
		given:   []step{linkHeld, claimDrafted, linkClaimed},
		call:    lookupHeldLink,
		then:    []step{gotHeldLink},
	},
	{
		name:    "no link holds the code",
		promise: "NotFound if there is none.",
		given:   []step{linkDrafted},
		call:    lookupLink,
		want:    store.NotFound,
	},
	{
		name:    "the link has expired",
		promise: liveLinkClause,
		given:   []step{linkHeldExpired},
		call:    lookupHeldLink,
		want:    store.NotFound,
	},
}

var claimDeviceLinkCases = []storeCase{
	{
		name:    "moves a Pending link to Claimed",
		promise: linkTransitClause,
		given:   []step{linkHeld, claimDrafted},
		call:    claimHeldLink,
		then:    []step{heldLinkIsClaimed},
	},
	{
		name:    "the link is already Claimed",
		promise: "AlreadyExists if it is not Pending.",
		given:   []step{linkHeld, claimDrafted, linkClaimed, claimDraftedByAnother},
		call:    claimHeldLink,
		want:    store.AlreadyExists,
		then:    []step{heldLinkReadsBack},
	},
	{
		name:    "the link is already Proven",
		promise: "AlreadyExists if it is not Pending.",
		given:   []step{linkHeld, claimDrafted, linkClaimed, linkPossessionDrafted, linkProven, claimDraftedByAnother},
		call:    claimHeldLink,
		want:    store.AlreadyExists,
		then:    []step{heldLinkReadsBack},
	},
	{
		name:    "no link has the id",
		promise: "NotFound if there is no live link with the id.",
		given:   []step{linkDrafted, claimDrafted},
		call:    claimUnheldLink,
		want:    store.NotFound,
	},
	{
		name:    "the link has expired",
		promise: liveLinkClause,
		given:   []step{linkHeldExpired, claimDrafted},
		call:    claimHeldLink,
		want:    store.NotFound,
	},
}

var proveDeviceLinkCases = []storeCase{
	{
		name:    "moves a Claimed link to Proven",
		promise: "ProveDeviceLink moves a Claimed link to Proven",
		given:   []step{linkHeld, claimDrafted, linkClaimed, linkPossessionDrafted},
		call:    proveHeldLink,
		then:    []step{heldLinkIsProven},
	},
	{
		name:    "the link is Pending",
		promise: "InvalidContent while Pending",
		given:   []step{linkHeld, claimDrafted, linkPossessionDrafted},
		call:    proveHeldLink,
		want:    store.InvalidContent,
		then:    []step{heldLinkReadsBack},
	},
	{
		name:    "the link is already Proven",
		promise: "AlreadyExists once Proven.",
		given:   []step{linkHeld, claimDrafted, linkClaimed, linkPossessionDrafted, linkProven},
		call:    proveHeldLink,
		want:    store.AlreadyExists,
		then:    []step{heldLinkReadsBack},
	},
	{
		name:    "the possession is signed over another account",
		promise: "SignatureInvalid if it does not verify",
		given:   []step{linkHeld, claimDrafted, linkClaimed, linkPossessionOverAnotherAccount},
		call:    proveHeldLink,
		want:    store.SignatureInvalid,
		then:    []step{heldLinkReadsBack},
	},
	{
		name:    "the possession is absent",
		promise: "SignatureInvalid if it does not verify",
		given:   []step{linkHeld, claimDrafted, linkClaimed, linkPossessionAbsent},
		call:    proveHeldLink,
		want:    store.SignatureInvalid,
		then:    []step{heldLinkReadsBack},
	},
	{
		name:    "the possession does not verify against the link's key",
		promise: "SignatureInvalid if it does not verify",
		hard:    true,
		given:   []step{linkHeld, claimDrafted, linkClaimed, linkPossessionByAnotherKey},
		call:    proveHeldLink,
		want:    store.SignatureInvalid,
		then:    []step{heldLinkReadsBack},
	},
	{
		name:    "no link has the id",
		promise: "NotFound if there is no live link with the id.",
		given:   []step{linkDrafted, claimDrafted, linkPossessionDrafted},
		call:    proveUnheldLink,
		want:    store.NotFound,
	},
	{
		name:    "the link has expired",
		promise: liveLinkClause,
		given:   []step{linkHeldExpired, claimDrafted, linkPossessionDrafted},
		call:    proveHeldLink,
		want:    store.NotFound,
	},
}

const holdsKeyClause = "DeviceLinkHoldsKey reports whether a live link, in any state, holds a key whose key_id, its public key's thumbprint, is among keyIDs. A link holds its key until it expires, whatever becomes of the account."

var deviceLinkHoldsKeyCases = []storeCase{
	{
		name:    "a Pending link holds the key",
		promise: holdsKeyClause,
		given:   []step{linkHeld},
		call:    holdsHeldKey,
		then:    []step{keyIsHeld(true)},
	},
	{
		name:    "a Claimed link holds the key",
		promise: holdsKeyClause,
		given:   []step{linkHeld, claimDrafted, linkClaimed},
		call:    holdsHeldKey,
		then:    []step{keyIsHeld(true)},
	},
	{
		name:    "a Proven link holds the key",
		promise: holdsKeyClause,
		given:   []step{linkHeld, claimDrafted, linkClaimed, linkPossessionDrafted, linkProven},
		call:    holdsHeldKey,
		then:    []step{keyIsHeld(true)},
	},
	{
		name:    "the link holding the key has expired",
		promise: liveLinkClause,
		given:   []step{linkHeldExpired},
		call:    holdsHeldKey,
		then:    []step{keyIsHeld(false)},
	},
	{
		name:    "no link holds the key",
		promise: holdsKeyClause,
		given:   []step{linkHeld, linkDrafted},
		call:    holdsHeldKey,
		then:    []step{keyIsHeld(false)},
	},
}

// deviceLinkScene is what a RunDeviceLinks case drafts and holds: the new
// device's key, the link and claim the call under test submits, the possession
// it proves with, and the link as earlier steps left it.
type deviceLinkScene struct {
	dev        *ecdsa.PrivateKey
	link       *v1.DeviceLink
	claim      *v1.DeviceLinkClaim
	possession *v1.DeviceLinkPossession
	held       *v1.DeviceLink
	holds      bool
}

const linkAlphabet = "BCDFGHJKLMNPQRSTVWXZ"

// aLinkCode is a code unique to one case, so that a shared store never
// refuses it as held by another's.
func aLinkCode() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = linkAlphabet[int(b[i])%len(linkAlphabet)]
	}
	return string(b)
}

func linkTime(d time.Duration) *timestamppb.Timestamp {
	return timestamppb.New(time.Now().Add(d).Truncate(time.Microsecond))
}

// linkDrafted is a live Pending link naming a new device's key.
func linkDrafted(sc *scene) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sc.must(err, "generate a key")
	public, err := signing.EncodePublicKey(&key.PublicKey)
	sc.must(err, "encode the key")
	sc.dls.dev = key
	sc.dls.link = &v1.DeviceLink{
		Id:           store.NewID(store.DeviceLinkID),
		Recorded:     timestamppb.New(recordedAt),
		PublicKey:    public,
		CredentialId: "Y3JlZGVudGlhbA",
		DeviceLabel:  "Conformance phone",
		Code:         aLinkCode(),
		Expires:      linkTime(10 * time.Minute),
		State:        v1.DeviceLink_Pending,
	}
}

func linkHeld(sc *scene) {
	linkDrafted(sc)
	sc.must(createLink(sc), "create the link")
	sc.dls.held = proto.Clone(sc.dls.link).(*v1.DeviceLink)
}

// linkHeldExpired holds a link that has already expired.
func linkHeldExpired(sc *scene) {
	linkDrafted(sc)
	sc.dls.link.Expires = linkTime(-time.Minute)
	sc.must(createLink(sc), "create the expired link")
	sc.dls.held = proto.Clone(sc.dls.link).(*v1.DeviceLink)
}

// sameLinkID and sameCode make the drafted link collide with the held one.
func sameLinkID(sc *scene) { sc.dls.link.Id = sc.dls.held.GetId() }
func sameCode(sc *scene)   { sc.dls.link.Code = sc.dls.held.GetCode() }

func claimDrafted(sc *scene) {
	sc.dls.claim = &v1.DeviceLinkClaim{Recorded: timestamppb.New(recordedAt), UserId: store.NewID(store.UserID), UserName: "Ada"}
}

func claimDraftedByAnother(sc *scene) {
	sc.dls.claim = &v1.DeviceLinkClaim{Recorded: timestamppb.New(recordedAt), UserId: store.NewID(store.UserID), UserName: "Bob"}
}

// linkClaimed claims the held link with the drafted claim, and holds it so.
func linkClaimed(sc *scene) {
	sc.must(claimHeldLink(sc), "claim the link")
	sc.dls.held = claimed(sc.dls.held, sc.dls.claim)
}

// linkProven proves the held link with the drafted possession, and holds it
// so.
func linkProven(sc *scene) {
	sc.must(proveHeldLink(sc), "prove the link")
	sc.dls.held = proven(sc.dls.held, sc.dls.possession)
}

func claimed(l *v1.DeviceLink, c *v1.DeviceLinkClaim) *v1.DeviceLink {
	l = proto.Clone(l).(*v1.DeviceLink)
	l.State, l.Claim = v1.DeviceLink_Claimed, proto.Clone(c).(*v1.DeviceLinkClaim)
	return l
}

func proven(l *v1.DeviceLink, p *v1.DeviceLinkPossession) *v1.DeviceLink {
	l = proto.Clone(l).(*v1.DeviceLink)
	l.State, l.Possession = v1.DeviceLink_Proven, proto.Clone(p).(*v1.DeviceLinkPossession)
	return l
}

// linkPossessionBy is the possession key makes over Key{the held link's key, its
// credential, userID}, naming keyID.
func (sc *scene) linkPossessionBy(key *ecdsa.PrivateKey, keyID, userID string) *v1.DeviceLinkPossession {
	sc.t.Helper()
	link := sc.dls.held
	content := &v1.Key{PublicKey: link.GetPublicKey(), CredentialId: link.GetCredentialId(), UserId: userID}
	_, sig := sc.sign(key, keyID, content)
	return &v1.DeviceLinkPossession{Recorded: timestamppb.New(recordedAt), Assertion: sig.GetAssertion(), Time: sig.GetTime()}
}

func (sc *scene) devKeyID() string {
	sc.t.Helper()
	id, err := signing.KeyID(&sc.dls.dev.PublicKey)
	sc.must(err, "thumbprint the key")
	return id
}

// linkPossessionDrafted is the new device's possession for the claimed account.
func linkPossessionDrafted(sc *scene) {
	sc.dls.possession = sc.linkPossessionBy(sc.dls.dev, sc.devKeyID(), sc.dls.claim.GetUserId())
}

func linkPossessionOverAnotherAccount(sc *scene) {
	sc.dls.possession = sc.linkPossessionBy(sc.dls.dev, sc.devKeyID(), store.NewID(store.UserID))
}

// linkPossessionByAnotherKey is a possession over the right content, naming the
// link's key, signed by a key that is not it.
func linkPossessionByAnotherKey(sc *scene) {
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sc.must(err, "generate another key")
	sc.dls.possession = sc.linkPossessionBy(other, sc.devKeyID(), sc.dls.claim.GetUserId())
}

func linkPossessionAbsent(sc *scene) {
	sc.dls.possession = &v1.DeviceLinkPossession{Recorded: timestamppb.New(recordedAt)}
}

func createLink(sc *scene) error {
	return sc.dl.CreateDeviceLink(sc.ctx, proto.Clone(sc.dls.link).(*v1.DeviceLink))
}

func getLink(sc *scene) (err error) {
	sc.got, err = sc.dl.GetDeviceLink(sc.ctx, sc.dls.link.GetId())
	return err
}

func getHeldLink(sc *scene) (err error) {
	sc.got, err = sc.dl.GetDeviceLink(sc.ctx, sc.dls.held.GetId())
	return err
}

func lookupLink(sc *scene) (err error) {
	sc.got, err = sc.dl.LookupDeviceLink(sc.ctx, sc.dls.link.GetCode())
	return err
}

func lookupHeldLink(sc *scene) (err error) {
	sc.got, err = sc.dl.LookupDeviceLink(sc.ctx, sc.dls.held.GetCode())
	return err
}

func claimHeldLink(sc *scene) error {
	return sc.dl.ClaimDeviceLink(sc.ctx, sc.dls.held.GetId(), proto.Clone(sc.dls.claim).(*v1.DeviceLinkClaim))
}

func claimUnheldLink(sc *scene) error {
	return sc.dl.ClaimDeviceLink(sc.ctx, sc.dls.link.GetId(), proto.Clone(sc.dls.claim).(*v1.DeviceLinkClaim))
}

func proveHeldLink(sc *scene) error {
	return sc.dl.ProveDeviceLink(sc.ctx, sc.dls.held.GetId(), proto.Clone(sc.dls.possession).(*v1.DeviceLinkPossession))
}

func proveUnheldLink(sc *scene) error {
	return sc.dl.ProveDeviceLink(sc.ctx, sc.dls.link.GetId(), proto.Clone(sc.dls.possession).(*v1.DeviceLinkPossession))
}

// holdsHeldKey asks whether a link holds the drafted link's key, among an id
// no key has.
func holdsHeldKey(sc *scene) (err error) {
	sc.dls.holds, err = sc.dl.DeviceLinkHoldsKey(sc.ctx, []string{"no-such-key", sc.devKeyID()})
	return err
}

func keyIsHeld(want bool) step {
	return func(sc *scene) {
		sc.t.Helper()
		if sc.dls.holds != want {
			sc.t.Errorf("DeviceLinkHoldsKey = %v, want %v\n  promise: %s", sc.dls.holds, want, sc.c.promise)
		}
	}
}

func gotHeldLink(sc *scene) {
	sc.t.Helper()
	assertRecord(sc, sc.got, sc.dls.held)
}

// linkReadsBack reads the drafted link back as the call wrote it.
func linkReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getLink(sc), "read the link back")
	assertRecord(sc, sc.got, sc.dls.link)
}

// linkLookedUpByItsCode finds the drafted link by its code, though an expired
// link held the code before it.
func linkLookedUpByItsCode(sc *scene) {
	sc.t.Helper()
	sc.must(lookupLink(sc), "look the link up by its code")
	assertRecord(sc, sc.got, sc.dls.link)
}

// heldLinkReadsBack reads the held link back as earlier steps left it.
func heldLinkReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getHeldLink(sc), "read the held link back")
	gotHeldLink(sc)
}

func heldLinkIsClaimed(sc *scene) {
	sc.t.Helper()
	sc.dls.held = claimed(sc.dls.held, sc.dls.claim)
	heldLinkReadsBack(sc)
}

func heldLinkIsProven(sc *scene) {
	sc.t.Helper()
	sc.dls.held = proven(sc.dls.held, sc.dls.possession)
	heldLinkReadsBack(sc)
}

// concurrentClaims has several accounts claim one link at once: exactly one
// claim succeeds, the rest are AlreadyExists, and the link holds the winner's.
func concurrentClaims(t *testing.T, h DeviceLinksHarness) {
	const claimants = 8
	sc := &scene{t: t, ctx: t.Context(), dl: h.Open(t), c: &storeCase{promise: linkTransitClause}}
	linkHeld(sc)

	claims := make([]*v1.DeviceLinkClaim, claimants)
	errs := make([]error, claimants)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range claimants {
		claims[i] = &v1.DeviceLinkClaim{Recorded: timestamppb.New(recordedAt), UserId: store.NewID(store.UserID), UserName: "Claimant"}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = sc.dl.ClaimDeviceLink(sc.ctx, sc.dls.held.GetId(), proto.Clone(claims[i]).(*v1.DeviceLinkClaim))
		}()
	}
	close(start)
	wg.Wait()

	winner := -1
	for i, err := range errs {
		switch {
		case err == nil && winner < 0:
			winner = i
		case err == nil:
			t.Fatalf("claims %d and %d both succeeded\n  promise: %s", winner, i, linkTransitClause)
		case store.KindOf(err) != store.AlreadyExists:
			t.Fatalf("claim %d = %v, want AlreadyExists\n  promise: %s", i, err, linkTransitClause)
		}
	}
	if winner < 0 {
		t.Fatalf("no claim succeeded\n  promise: %s", linkTransitClause)
	}
	sc.dls.claim = claims[winner]
	heldLinkIsClaimed(sc)
}
