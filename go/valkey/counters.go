package valkey

import (
	"context"
	"strconv"
	"time"

	vk "github.com/valkey-io/valkey-go"

	"github.com/metacensus/library-api/go/service"
)

// Counters is service.Counters in the store: each key's window a hash of its
// end and its hits, expiring at that end. Take and Give each run as one
// script, so replicas counting one key at once count every hit.
type Counters struct {
	c   *Client
	now func() time.Time
}

var _ service.Counters = (*Counters)(nil)

// NewCounters returns the Counters c holds, on the clock now (time.Now when
// nil): the one the service the Counters serve runs on.
func NewCounters(c *Client, now func() time.Time) *Counters {
	if now == nil {
		now = time.Now
	}
	return &Counters{c: c, now: now}
}

var (
	// takeScript counts a hit, answering {1, 0} for one allowed and
	// {0, milliseconds to the window's end} for one refused.
	// KEYS: the window. ARGV: now in Unix milliseconds, Max, Window in
	// milliseconds.
	takeScript = vk.NewLuaScript(`
local now = tonumber(ARGV[1])
local w = redis.call('HMGET', KEYS[1], 'ends', 'hits')
local ends, hits = tonumber(w[1]), tonumber(w[2])
if not ends or now >= ends then
  ends = string.format('%d', now + tonumber(ARGV[3]))
  redis.call('HSET', KEYS[1], 'ends', ends, 'hits', 1)
  redis.call('PEXPIREAT', KEYS[1], ends)
  return {1, 0}
end
if hits >= tonumber(ARGV[2]) then return {0, ends - now} end
redis.call('HINCRBY', KEYS[1], 'hits', 1)
return {1, 0}
`)

	// giveScript returns a hit to a live window that holds one.
	// KEYS: the window. ARGV: now in Unix milliseconds.
	giveScript = vk.NewLuaScript(`
local w = redis.call('HMGET', KEYS[1], 'ends', 'hits')
local ends, hits = tonumber(w[1]), tonumber(w[2])
if ends and tonumber(ARGV[1]) < ends and hits > 0 then
  redis.call('HINCRBY', KEYS[1], 'hits', -1)
end
return 1
`)
)

func (c *Counters) Take(ctx context.Context, key string, r service.Rate) (bool, time.Duration, error) {
	call, cancel := c.c.bound(ctx)
	defer cancel()
	got, err := takeScript.Exec(call, c.c.vk,
		[]string{c.key(key)},
		[]string{millis(c.now()), strconv.Itoa(r.Max), strconv.FormatInt(r.Window.Milliseconds(), 10)},
	).AsIntSlice()
	if err != nil {
		return false, 0, failed(ctx, err)
	}
	return got[0] == 1, time.Duration(got[1]) * time.Millisecond, nil
}

func (c *Counters) Give(ctx context.Context, key string) error {
	call, cancel := c.c.bound(ctx)
	defer cancel()
	if err := giveScript.Exec(call, c.c.vk, []string{c.key(key)}, []string{millis(c.now())}).Error(); err != nil {
		return failed(ctx, err)
	}
	return nil
}

func (c *Counters) key(key string) string { return c.c.key("count", key) }
