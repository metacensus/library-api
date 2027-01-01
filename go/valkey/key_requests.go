package valkey

import (
	"context"
	"fmt"
	"time"

	vk "github.com/valkey-io/valkey-go"

	"github.com/metacensus/library-api/go/contract"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
)

// KeyRequests is store.KeyRequests in the store, so every replica reads the
// same requests and none outlives its expiry. Each request is a hash under its
// id, holding its record, its expiry, the digest of its session verifier and
// whether its session was taken, and expiring then; each key a request names
// is a key under its thumbprint, holding the latest expiry of the requests
// naming it, and expiring then. A store that cannot answer is Unavailable,
// wrapping auth.ErrUnavailable; a caller's own context ending is that
// context's error, as is.
type KeyRequests struct {
	c      *Client
	policy signing.Policy
	now    func() time.Time
}

var _ store.KeyRequests = (*KeyRequests)(nil)

// NewKeyRequests returns the KeyRequests c holds, verifying each possession
// under policy on the clock now (time.Now when nil).
func NewKeyRequests(c *Client, policy signing.Policy, now func() time.Time) *KeyRequests {
	if now == nil {
		now = time.Now
	}
	return &KeyRequests{c: c, policy: policy, now: now}
}

var (
	// createScript writes a request unless a live one holds its id, and keeps
	// its key held at least as long. It answers 1, or nil while the id is
	// held. A request already expired is written nowhere. KEYS: the request,
	// its key. ARGV: now and expires in Unix milliseconds, the record, the
	// verifier's digest.
	createScript = vk.NewLuaScript(`
local now, expires = tonumber(ARGV[1]), tonumber(ARGV[2])
local held = tonumber(redis.call('HGET', KEYS[1], 'expires'))
if held and held > now then return false end
if expires <= now then return 1 end
redis.call('DEL', KEYS[1])
redis.call('HSET', KEYS[1], 'record', ARGV[3], 'expires', ARGV[2], 'verifier', ARGV[4], 'spent', '0')
redis.call('PEXPIREAT', KEYS[1], ARGV[2])
local key = tonumber(redis.call('GET', KEYS[2]))
if not key or key < expires then redis.call('SET', KEYS[2], ARGV[2], 'PXAT', ARGV[2]) end
return 1
`)

	// spendScript marks a live request's session taken under its verifier.
	// It answers 1 for the spend, -1 for another verifier, 0 for a request
	// already spent, and nil for none live. KEYS: the request. ARGV: now in
	// Unix milliseconds, the verifier's digest.
	spendScript = vk.NewLuaScript(`
local rec = redis.call('HMGET', KEYS[1], 'expires', 'verifier', 'spent')
if not rec[1] or tonumber(rec[1]) <= tonumber(ARGV[1]) then return false end
if rec[2] ~= ARGV[2] then return -1 end
if rec[3] == '1' then return 0 end
redis.call('HSET', KEYS[1], 'spent', '1')
return 1
`)
)

// CreateKeyRequest verifies the possession, then writes the request in one
// script, so of concurrent creates under one id one is stored. A possession
// that fails is AlreadyExists still while a live request holds the id.
func (k *KeyRequests) CreateKeyRequest(ctx context.Context, create store.KeyRequestCreate) error {
	const op = "CreateKeyRequest"
	req := create.Request
	keyID, err := k.possesses(req)
	if err == nil {
		err = store.Timely(&v1.Signature{Time: req.GetPossession().GetTime()}, req.GetRecorded())
	}
	if err != nil {
		if _, lerr := k.live(ctx, op, req.GetId()); lerr == nil {
			return store.AlreadyExists
		}
		return err
	}
	doc, err := contract.Marshal(req)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	call, cancel := k.c.bound(ctx)
	defer cancel()
	err = createScript.Exec(call, k.c.vk,
		[]string{k.c.key("keyrequest", req.GetId()), k.c.key("keyrequest-key", keyID)},
		[]string{millis(k.now()), millis(req.GetExpires().AsTime()), string(doc), digest([]byte(create.SessionVerifier))},
	).Error()
	if refused(err) {
		return store.AlreadyExists
	}
	return k.failed(ctx, op, err)
}

func (k *KeyRequests) GetKeyRequest(ctx context.Context, id string) (*v1.KeyRequest, error) {
	return k.live(ctx, "GetKeyRequest", id)
}

func (k *KeyRequests) SpendKeyRequest(ctx context.Context, spend store.KeyRequestSpend) error {
	const op = "SpendKeyRequest"
	call, cancel := k.c.bound(ctx)
	defer cancel()
	spent, err := spendScript.Exec(call, k.c.vk,
		[]string{k.c.key("keyrequest", spend.ID)},
		[]string{millis(k.now()), digest([]byte(spend.SessionVerifier))},
	).AsInt64()
	switch {
	case refused(err):
		return store.NotFound
	case err != nil:
		return k.failed(ctx, op, err)
	case spent < 0:
		return store.Unauthenticated
	case spent == 0:
		return store.AlreadyExists
	}
	return nil
}

// KeyRequestHoldsKey reads each key's latest expiry in one command.
func (k *KeyRequests) KeyRequestHoldsKey(ctx context.Context, keyIDs []string) (bool, error) {
	if len(keyIDs) == 0 {
		return false, nil
	}
	keys := make([]string, len(keyIDs))
	for i, id := range keyIDs {
		keys[i] = k.c.key("keyrequest-key", id)
	}
	call, cancel := k.c.bound(ctx)
	defer cancel()
	held, err := k.c.vk.Do(call, k.c.vk.B().Mget().Key(keys...).Build()).ToArray()
	if err != nil {
		return false, k.failed(ctx, "KeyRequestHoldsKey", err)
	}
	now := k.now().UnixMilli()
	for _, h := range held {
		if expires, err := h.AsInt64(); err == nil && now < expires {
			return true, nil
		}
	}
	return false, nil
}

// live is the request under id unless it has expired: NotFound if there is
// none.
func (k *KeyRequests) live(ctx context.Context, op, id string) (*v1.KeyRequest, error) {
	call, cancel := k.c.bound(ctx)
	defer cancel()
	rec, err := k.c.vk.Do(call, k.c.vk.B().Hmget().Key(k.c.key("keyrequest", id)).Field("record", "expires").Build()).ToArray()
	if err != nil {
		return nil, k.failed(ctx, op, err)
	}
	doc, derr := rec[0].ToString()
	expires, eerr := rec[1].AsInt64()
	if derr != nil || eerr != nil || k.now().UnixMilli() >= expires {
		return nil, store.NotFound
	}
	req := &v1.KeyRequest{}
	if err := contract.Unmarshal([]byte(doc), req); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return req, nil
}

// possesses verifies the request's possession as its key's signature over
// Key{public_key, credential_id, user_id}, answering the key's thumbprint.
func (k *KeyRequests) possesses(req *v1.KeyRequest) (string, error) {
	const op = "CreateKeyRequest"
	pub, err := signing.DecodePublicKey(req.GetPublicKey())
	if err != nil {
		return "", store.Errf(store.SignatureInvalid, op, err)
	}
	keyID, err := signing.KeyID(pub)
	if err != nil {
		return "", store.Errf(store.SignatureInvalid, op, err)
	}
	content := &v1.Key{PublicKey: req.GetPublicKey(), CredentialId: req.GetCredentialId(), UserId: req.GetUserId()}
	possession := req.GetPossession()
	sig := &v1.Signature{KeyId: keyID, Time: possession.GetTime(), Assertion: possession.GetAssertion()}
	if err := signing.VerifyUser(pub, content, signing.Interpretation(content), sig, k.policy); err != nil {
		return "", store.Errf(store.SignatureInvalid, op, err)
	}
	return keyID, nil
}

// failed is err from the call op made under ctx: ctx's own error once the
// caller's context has ended, and otherwise the store's failure to answer,
// Unavailable.
func (k *KeyRequests) failed(ctx context.Context, op string, err error) error {
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return store.Errf(store.Unavailable, op, unavailable(err))
}
