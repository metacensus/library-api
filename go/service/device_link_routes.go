package service

import (
	"context"
	"crypto/rand"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	// deviceLinkTTL is how long a link lives, from its recorded.
	deviceLinkTTL = 10 * time.Minute

	// deviceLinkAlphabet is the letters a code is drawn from: no vowels, so a
	// code spells no word, and no letter an eye takes for a digit.
	deviceLinkAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
	deviceLinkCodeLen  = 8

	// deviceLinkLabelMax is the longest device_label, in characters.
	deviceLinkLabelMax = 64

	// codeAttempts is how many codes CreateDeviceLink tries, 3 attempts, before
	// it gives up on collisions.
	codeAttempts = 3
)

// deviceLinkStore is the backend holding device links, or a 503 if none does.
func (h *Handlers) deviceLinkStore() (store.DeviceLinks, *server.Error) {
	if h.deviceLinks == nil {
		return nil, unavailable("no store for device links is configured", nil)
	}
	return h.deviceLinks, nil
}

// CreateDeviceLink opens a link for a key that holds no account yet. It needs
// no session, so it counts against the caller's address.
func (h *Handlers) CreateDeviceLink(ctx context.Context, req *v1.DeviceLinkCreateRequest) (*v1.DeviceLink, error) {
	ds, rerr := h.deviceLinkStore()
	if rerr != nil {
		return nil, rerr
	}
	if err := takeIP(ctx, h.linkIP); err != nil {
		return nil, err
	}
	if _, err := signing.DecodePublicKey(req.GetPublicKey()); err != nil {
		return nil, badRequest(routes.CodeFieldInvalid, "public_key must be a base64url SPKI DER P-256 key")
	}
	if req.GetCredentialId() == "" {
		return nil, badRequest(routes.CodeFieldInvalid, "credential_id is required")
	}
	if utf8.RuneCountInString(req.GetDeviceLabel()) > deviceLinkLabelMax {
		return nil, badRequest(routes.CodeFieldInvalid, "device_label is at most 64 characters")
	}
	now := h.now()
	link := &v1.DeviceLink{
		Id:           store.NewID(store.DeviceLinkID),
		Recorded:     timestamppb.New(now),
		PublicKey:    req.GetPublicKey(),
		CredentialId: req.GetCredentialId(),
		DeviceLabel:  req.GetDeviceLabel(),
		Expires:      timestamppb.New(now.Add(deviceLinkTTL)),
		State:        v1.DeviceLink_Pending,
	}
	for range codeAttempts {
		code, err := newDeviceLinkCode()
		if err != nil {
			return nil, internal(err)
		}
		link.Code = code
		err = ds.CreateDeviceLink(ctx, link)
		if store.KindOf(err) == store.AlreadyExists {
			continue
		}
		if err != nil {
			return nil, mapErr(err)
		}
		return link, nil
	}
	return nil, unavailable("no unused code could be minted; retry", nil)
}

// GetDeviceLink answers a link to whoever holds its id, both devices polling
// it.
func (h *Handlers) GetDeviceLink(ctx context.Context, req *v1.DeviceLinkGetRequest) (*v1.DeviceLink, error) {
	ds, rerr := h.deviceLinkStore()
	if rerr != nil {
		return nil, rerr
	}
	if err := h.linkPoll.take(ctx, req.GetDeviceLinkId()); err != nil {
		return nil, err
	}
	link, err := ds.GetDeviceLink(ctx, req.GetDeviceLinkId())
	if err != nil {
		return nil, mapErr(err)
	}
	return h.approval(ctx, link)
}

// LookupDeviceLink answers the Pending link a code names, or the one the
// caller claimed, and a 404 for every other code alike, so a guess learns
// nothing of a link another holds. Misses count against the caller's account,
// and an account that spent its misses is refused before the lookup.
func (h *Handlers) LookupDeviceLink(ctx context.Context, req *v1.DeviceLinkLookupRequest) (*v1.DeviceLink, error) {
	ds, rerr := h.deviceLinkStore()
	if rerr != nil {
		return nil, rerr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	code := normalizeDeviceLinkCode(req.GetCode())
	if code == "" {
		return nil, badRequest(routes.CodeFieldMissing, "code is required")
	}
	if err := takeIP(ctx, h.lookupIP); err != nil {
		return nil, err
	}
	// A lookup takes its miss before it runs and gives it back on a hit, so
	// concurrent guesses cannot all slip past an account's last miss.
	if err := h.lookupMiss.take(ctx, caller); err != nil {
		return nil, err
	}
	link, err := ds.LookupDeviceLink(ctx, code)
	if err == nil && link.GetState() != v1.DeviceLink_Pending && link.GetClaim().GetUserId() != caller {
		err = store.NotFound
	}
	if err != nil {
		return nil, mapErr(err)
	}
	h.lookupMiss.give(ctx, caller)
	return h.approval(ctx, link)
}

// CreateDeviceLinkClaim claims a Pending link for the caller's account, named
// as GetUser names it.
func (h *Handlers) CreateDeviceLinkClaim(ctx context.Context, req *v1.DeviceLinkClaimCreateRequest) (*v1.DeviceLinkClaim, error) {
	ds, rerr := h.deviceLinkStore()
	if rerr != nil {
		return nil, rerr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if err := takeIP(ctx, h.claimIP); err != nil {
		return nil, err
	}
	user, err := h.store.GetUser(ctx, caller)
	if err != nil {
		return nil, mapErr(err)
	}
	claim := &v1.DeviceLinkClaim{
		Recorded: timestamppb.New(h.now()),
		UserId:   caller,
		UserName: user.GetContent().GetName(),
	}
	if err := ds.ClaimDeviceLink(ctx, req.GetDeviceLinkId(), claim); err != nil {
		return nil, mapErr(err)
	}
	return claim, nil
}

// CreateDeviceLinkPossession relays the new key's possession proof. It needs
// no session, and the store checks the proof, so a poster who holds only the
// id cannot wedge the link with garbage.
func (h *Handlers) CreateDeviceLinkPossession(ctx context.Context, req *v1.DeviceLinkPossessionCreateRequest) (*v1.DeviceLinkPossession, error) {
	ds, rerr := h.deviceLinkStore()
	if rerr != nil {
		return nil, rerr
	}
	if err := h.linkPossession.take(ctx, "possession:"+req.GetDeviceLinkId()); err != nil {
		return nil, err
	}
	possession := &v1.DeviceLinkPossession{
		Recorded:  timestamppb.New(h.now()),
		Assertion: req.GetAssertion(),
		Time:      req.GetTime(),
	}
	if err := ds.ProveDeviceLink(ctx, req.GetDeviceLinkId(), possession); err != nil {
		return nil, mapErr(err)
	}
	return possession, nil
}

// approval is link, Approved if it is Proven and its key is among its
// claimant's keys and none of their revocations names it. Approved is derived
// on every read and never stored.
func (h *Handlers) approval(ctx context.Context, link *v1.DeviceLink) (*v1.DeviceLink, error) {
	if link.GetState() != v1.DeviceLink_Proven {
		return link, nil
	}
	userID := link.GetClaim().GetUserId()
	keys, err := h.store.ListKeys(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	if !slices.ContainsFunc(keys, func(k *v1.KeySigned) bool { return k.GetContent().GetPublicKey() == link.GetPublicKey() }) {
		return link, nil
	}
	revoked, serr := h.revokedKeys(ctx, userID)
	if serr != nil {
		return nil, serr
	}
	keyID, err := keyIDOf(link.GetPublicKey())
	if err != nil {
		return nil, internal(err)
	}
	if !revoked[keyID] {
		link.State = v1.DeviceLink_Approved
	}
	return link, nil
}

// newDeviceLinkCode mints a code from crypto/rand.
func newDeviceLinkCode() (string, error) {
	n := big.NewInt(int64(len(deviceLinkAlphabet)))
	code := make([]byte, deviceLinkCodeLen)
	for i := range code {
		r, err := rand.Int(rand.Reader, n)
		if err != nil {
			return "", err
		}
		code[i] = deviceLinkAlphabet[r.Int64()]
	}
	return string(code), nil
}

// normalizeDeviceLinkCode is code in the case and without the dashes a store
// holds it.
func normalizeDeviceLinkCode(code string) string {
	return strings.ToUpper(strings.ReplaceAll(code, "-", ""))
}
