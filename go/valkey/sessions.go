package valkey

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strconv"
	"time"

	vk "github.com/valkey-io/valkey-go"

	"github.com/metacensus/library-api/go/auth"
)

// Sessions is auth.AccountSessions in the store. Each token is a hash under its
// digest, holding its caller, its lineage and its expiry, and expiring then,
// and each refresh token the key its lineage records, empty for none; a
// lineage is the set of its tokens' keys, expiring with its latest refresh
// token; a caller's lineages are the set of their ids, expiring with the latest
// of them, and Issue drops the ids of those gone, so it holds no more than the
// lineages live at the caller's latest Issue. Each method that writes runs as
// one script, so a refresh token is consumed once however many replicas
// present it.
type Sessions struct {
	c          *Client
	now        func() time.Time
	accessTTL  time.Duration
	refreshTTL time.Duration
}

var _ auth.AccountSessions = (*Sessions)(nil)

// NewSessions returns the Sessions c holds, filling cfg's defaults.
func NewSessions(c *Client, cfg auth.MemoryConfig) *Sessions {
	cfg = cfg.WithDefaults()
	return &Sessions{c: c, now: cfg.Now, accessTTL: cfg.AccessTTL, refreshTTL: cfg.RefreshTTL}
}

// The scripts build a lineage's key and a caller's from the prefixes they are
// passed, since a token's lineage and caller are known only once a hash or the
// caller's set is read; the store is one primary, never a cluster, so a key a script did not
// declare is reachable.
var (
	// issueScript writes a new pair on a new lineage, adds the lineage to its
	// caller's, and drops the caller's lineages that have expired.
	// KEYS: access, refresh, lineage, the caller's lineages. ARGV: caller,
	// lineage id, access expiry and refresh expiry in Unix milliseconds, the
	// lineage prefix, the key the lineage records.
	issueScript = vk.NewLuaScript(`
redis.call('HSET', KEYS[1], 'caller', ARGV[1], 'lineage', ARGV[2], 'expires', ARGV[3])
redis.call('PEXPIREAT', KEYS[1], ARGV[3])
redis.call('HSET', KEYS[2], 'caller', ARGV[1], 'lineage', ARGV[2], 'expires', ARGV[4], 'key', ARGV[6])
redis.call('PEXPIREAT', KEYS[2], ARGV[4])
redis.call('SADD', KEYS[3], KEYS[1], KEYS[2])
redis.call('PEXPIREAT', KEYS[3], ARGV[4])
for _, id in ipairs(redis.call('SMEMBERS', KEYS[4])) do
  if redis.call('EXISTS', ARGV[5] .. id) == 0 then redis.call('SREM', KEYS[4], id) end
end
redis.call('SADD', KEYS[4], ARGV[2])
if redis.call('PEXPIRETIME', KEYS[4]) < tonumber(ARGV[4]) then redis.call('PEXPIREAT', KEYS[4], ARGV[4]) end
return 1
`)

	// refreshScript consumes a refresh token and, while it is live, writes a
	// new pair on its lineage, dropping the lineage's members that have
	// expired, and adds it to the caller's lineages, keeping them as long as
	// it. It answers the caller and the key the lineage records, or nil for a
	// refusal.
	// KEYS: the consumed refresh, the new access, the new refresh. ARGV: now,
	// access expiry and refresh expiry in Unix milliseconds, the lineage
	// prefix, the caller prefix.
	refreshScript = vk.NewLuaScript(`
local rec = redis.call('HMGET', KEYS[1], 'caller', 'lineage', 'expires', 'key')
local key = rec[4] or ''
if not rec[1] then return false end
redis.call('DEL', KEYS[1])
local lineage = ARGV[4] .. rec[2]
redis.call('SREM', lineage, KEYS[1])
if tonumber(ARGV[1]) >= tonumber(rec[3]) then return false end
for _, k in ipairs(redis.call('SMEMBERS', lineage)) do
  if redis.call('EXISTS', k) == 0 then redis.call('SREM', lineage, k) end
end
redis.call('HSET', KEYS[2], 'caller', rec[1], 'lineage', rec[2], 'expires', ARGV[2])
redis.call('PEXPIREAT', KEYS[2], ARGV[2])
redis.call('HSET', KEYS[3], 'caller', rec[1], 'lineage', rec[2], 'expires', ARGV[3], 'key', key)
redis.call('PEXPIREAT', KEYS[3], ARGV[3])
redis.call('SADD', lineage, KEYS[2], KEYS[3])
redis.call('PEXPIREAT', lineage, ARGV[3])
local callers = ARGV[5] .. rec[1]
redis.call('SADD', callers, rec[2])
if redis.call('PEXPIRETIME', callers) < tonumber(ARGV[3]) then redis.call('PEXPIREAT', callers, ARGV[3]) end
return {rec[1], key}
`)

	// revokeScript deletes the lineage a refresh token belongs to, every token
	// on it with it, and drops it from its caller's. KEYS: the refresh. ARGV:
	// the lineage prefix, the caller prefix.
	revokeScript = vk.NewLuaScript(`
local rec = redis.call('HMGET', KEYS[1], 'caller', 'lineage')
if not rec[2] then return 0 end
local lineage = ARGV[1] .. rec[2]
for _, k in ipairs(redis.call('SMEMBERS', lineage)) do redis.call('DEL', k) end
redis.call('DEL', lineage)
redis.call('SREM', ARGV[2] .. rec[1], rec[2])
return 1
`)

	// revokeCallerScript deletes every lineage of a caller, every token on
	// each with it, and the caller's lineages. KEYS: the caller's lineages.
	// ARGV: the lineage prefix.
	revokeCallerScript = vk.NewLuaScript(`
for _, id in ipairs(redis.call('SMEMBERS', KEYS[1])) do
  local lineage = ARGV[1] .. id
  for _, k in ipairs(redis.call('SMEMBERS', lineage)) do redis.call('DEL', k) end
  redis.call('DEL', lineage)
end
redis.call('DEL', KEYS[1])
return 1
`)
)

func (s *Sessions) Issue(ctx context.Context, callerID string) (auth.Tokens, error) {
	return s.issue(ctx, callerID, "")
}

func (s *Sessions) IssueWithKey(ctx context.Context, callerID, keyID string) (auth.Tokens, error) {
	if keyID == "" {
		return auth.Tokens{}, errors.New("valkey: cannot issue tokens for an empty keyID")
	}
	return s.issue(ctx, callerID, keyID)
}

func (s *Sessions) issue(ctx context.Context, callerID, keyID string) (auth.Tokens, error) {
	if callerID == "" {
		return auth.Tokens{}, errors.New("valkey: cannot issue tokens for an empty callerID")
	}
	lineage, t, err := s.mint()
	if err != nil {
		return auth.Tokens{}, err
	}
	call, cancel := s.c.bound(ctx)
	defer cancel()
	err = issueScript.Exec(call, s.c.vk,
		[]string{s.accessKey(t.Access), s.refreshKey(t.Refresh), s.c.key("session:lineage", lineage), s.c.key("session:caller", callerID)},
		[]string{callerID, lineage, millis(t.AccessExpiry), millis(t.RefreshExpiry), s.c.key("session:lineage", ""), keyID},
	).Error()
	if err != nil {
		return auth.Tokens{}, failed(ctx, err)
	}
	return t, nil
}

func (s *Sessions) Resolve(ctx context.Context, access string) (string, error) {
	call, cancel := s.c.bound(ctx)
	defer cancel()
	rec, err := s.c.vk.Do(call, s.c.vk.B().Hmget().Key(s.accessKey(access)).Field("caller", "expires").Build()).ToArray()
	if err != nil {
		return "", failed(ctx, err)
	}
	caller, cerr := rec[0].ToString()
	expires, eerr := rec[1].AsInt64()
	if cerr != nil || eerr != nil {
		return "", errors.New("valkey: access token not found")
	}
	if s.now().UnixMilli() >= expires {
		return "", errors.New("valkey: access token expired")
	}
	return caller, nil
}

func (s *Sessions) Refresh(ctx context.Context, refresh string) (string, auth.Tokens, error) {
	caller, _, t, err := s.RenewWithKey(ctx, refresh)
	return caller, t, err
}

func (s *Sessions) RenewWithKey(ctx context.Context, refresh string) (string, string, auth.Tokens, error) {
	_, t, err := s.mint()
	if err != nil {
		return "", "", auth.Tokens{}, err
	}
	call, cancel := s.c.bound(ctx)
	defer cancel()
	rec, err := refreshScript.Exec(call, s.c.vk,
		[]string{s.refreshKey(refresh), s.accessKey(t.Access), s.refreshKey(t.Refresh)},
		[]string{millis(s.now()), millis(t.AccessExpiry), millis(t.RefreshExpiry), s.c.key("session:lineage", ""), s.c.key("session:caller", "")},
	).AsStrSlice()
	if refused(err) {
		return "", "", auth.Tokens{}, errors.New("valkey: refresh token not found, consumed or expired")
	}
	if err == nil && len(rec) != 2 {
		err = errors.New("valkey: a renewal answered no caller and key")
	}
	if err != nil {
		return "", "", auth.Tokens{}, failed(ctx, err)
	}
	return rec[0], rec[1], t, nil
}

func (s *Sessions) Revoke(ctx context.Context, refresh string) error {
	call, cancel := s.c.bound(ctx)
	defer cancel()
	err := revokeScript.Exec(call, s.c.vk, []string{s.refreshKey(refresh)}, []string{s.c.key("session:lineage", ""), s.c.key("session:caller", "")}).Error()
	if err != nil {
		return failed(ctx, err)
	}
	return nil
}

func (s *Sessions) RevokeCaller(ctx context.Context, callerID string) error {
	call, cancel := s.c.bound(ctx)
	defer cancel()
	err := revokeCallerScript.Exec(call, s.c.vk, []string{s.c.key("session:caller", callerID)}, []string{s.c.key("session:lineage", "")}).Error()
	if err != nil {
		return failed(ctx, err)
	}
	return nil
}

// mint draws a lineage id and a pair of tokens expiring from now.
func (s *Sessions) mint() (lineage string, t auth.Tokens, err error) {
	var tokens [3]string
	for i := range tokens {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return "", auth.Tokens{}, err
		}
		tokens[i] = base64.RawURLEncoding.EncodeToString(b)
	}
	now := s.now()
	return tokens[0], auth.Tokens{
		Access:        tokens[1],
		AccessExpiry:  now.Add(s.accessTTL),
		Refresh:       tokens[2],
		RefreshExpiry: now.Add(s.refreshTTL),
	}, nil
}

func (s *Sessions) accessKey(token string) string {
	return s.c.key("session:access", digest([]byte(token)))
}

func (s *Sessions) refreshKey(token string) string {
	return s.c.key("session:refresh", digest([]byte(token)))
}

func millis(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) }
