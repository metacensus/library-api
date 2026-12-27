package valkey

import (
	"context"
	"strconv"
	"time"

	vk "github.com/valkey-io/valkey-go"
)

// Pacer spaces calls to an outside provider at one interval, whichever
// replica makes them: each Wait takes the next free slot in the store and
// sleeps until it. Its Wait fits pubmed.Config.Wait and doi.Config.Wait.
type Pacer struct {
	c        *Client
	key      string
	interval time.Duration
	fallback func(context.Context) error
}

// NewPacer returns the Pacer c holds under name, letting one call through
// every interval. While the store cannot answer, Wait is fallback, such as a
// rate.Limiter's Wait at this process's share of the rate; a nil fallback
// fails the call with an error wrapping auth.ErrUnavailable.
func NewPacer(c *Client, name string, interval time.Duration, fallback func(context.Context) error) *Pacer {
	return &Pacer{c: c, key: c.key("pace", name), interval: interval, fallback: fallback}
}

// paceScript takes the next free slot, at the store's clock, and answers how
// many milliseconds from now it is. KEYS: the next free slot. ARGV: the
// interval in milliseconds.
var paceScript = vk.NewLuaScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local slot = tonumber(redis.call('GET', KEYS[1])) or now
if slot < now then slot = now end
local after = string.format('%d', slot + tonumber(ARGV[1]))
redis.call('SET', KEYS[1], after, 'PXAT', after)
return slot - now
`)

// Wait returns once the call it precedes may go, or with ctx's error.
func (p *Pacer) Wait(ctx context.Context) error {
	call, cancel := p.c.bound(ctx)
	ms, err := paceScript.Exec(call, p.c.vk, []string{p.key}, []string{strconv.FormatInt(p.interval.Milliseconds(), 10)}).AsInt64()
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p.fallback != nil {
			return p.fallback(ctx)
		}
		return failed(ctx, err)
	}
	if ms <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
