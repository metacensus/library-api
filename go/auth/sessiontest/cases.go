package sessiontest

import (
	"crypto/rand"
	"sync"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
)

type sessionsCase struct {
	name    string
	promise string
	account bool // runs only against an auth.AccountSessions
	run     func(*scene)
}

type scene struct {
	t       *testing.T
	s       auth.Sessions
	now     *time.Time
	promise string
}

var issueCases = []sessionsCase{
	{
		name:    "mints a pair for the caller",
		promise: "Issue opens a new session lineage for a freshly authenticated caller (login, sign-up) and mints its first pair",
		run: func(sc *scene) {
			ada := sc.caller()
			tok := sc.issue(ada)
			sc.resolves(tok.Access, ada)
			sc.refresh(tok.Refresh, ada)
		},
	},
	{
		name:    "empty callerID",
		promise: "it refuses an empty callerID",
		run: func(sc *scene) {
			if _, err := sc.s.Issue(sc.t.Context(), ""); err == nil {
				sc.fail("Issue(\"\") succeeded")
			}
		},
	},
	{
		name:    "records no key",
		promise: "The lineage records no key.",
		run: func(sc *scene) {
			ada := sc.caller()
			sc.renew(sc.issue(ada).Refresh, ada, "")
		},
	},
}

var issueWithKeyCases = []sessionsCase{
	{
		name:    "mints a pair for the caller, recording the key",
		promise: "IssueWithKey is Issue for a caller who signed in with keyID: the lineage records the key",
		run: func(sc *scene) {
			ada, key := sc.caller(), sc.key()
			tok := sc.issueWithKey(ada, key)
			sc.resolves(tok.Access, ada)
			sc.renew(tok.Refresh, ada, key)
		},
	},
	{
		name:    "empty callerID",
		promise: "it refuses an empty callerID",
		run: func(sc *scene) {
			if _, err := sc.s.IssueWithKey(sc.t.Context(), "", sc.key()); err == nil {
				sc.fail("IssueWithKey(\"\", key) succeeded")
			}
		},
	},
	{
		name:    "empty keyID",
		promise: "and it refuses an empty keyID",
		run: func(sc *scene) {
			if _, err := sc.s.IssueWithKey(sc.t.Context(), sc.caller(), ""); err == nil {
				sc.fail("IssueWithKey(caller, \"\") succeeded")
			}
		},
	},
}

var resolveCases = []sessionsCase{
	{
		name:    "live until AccessExpiry",
		promise: "An access token resolves until its AccessExpiry",
		run: func(sc *scene) {
			ada := sc.caller()
			tok := sc.issue(ada)
			sc.at(tok.AccessExpiry.Add(-time.Second))
			sc.resolves(tok.Access, ada)
		},
	},
	{
		name:    "refused from AccessExpiry",
		promise: "and is refused from that instant on",
		run: func(sc *scene) {
			tok := sc.issue(sc.caller())
			sc.at(tok.AccessExpiry)
			sc.resolveRefused(tok.Access)
		},
	},
	{
		name:    "unknown",
		promise: "an unknown access token is refused",
		run:     func(sc *scene) { sc.resolveRefused(rand.Text()) },
	},
}

var refreshCases = []sessionsCase{
	{
		name:    "rotates the pair",
		promise: "Refresh consumes a refresh token and mints a new pair for the same caller",
		run: func(sc *scene) {
			ada := sc.caller()
			first := sc.issue(ada)
			second := sc.refresh(first.Refresh, ada)
			if second.Access == first.Access || second.Refresh == first.Refresh {
				sc.fail("Refresh handed back a token it was minted from")
			}
			sc.resolves(second.Access, ada)
		},
	},
	{
		name:    "consumed token reused",
		promise: "A refresh token is single-use: once consumed it is refused.",
		run: func(sc *scene) {
			ada := sc.caller()
			tok := sc.issue(ada)
			sc.refresh(tok.Refresh, ada)
			sc.refreshRefused(tok.Refresh)
		},
	},
	{
		name:    "live until RefreshExpiry, as Issue minted it",
		promise: "A refresh token is accepted until its RefreshExpiry",
		run: func(sc *scene) {
			ada := sc.caller()
			tok := sc.issue(ada)
			sc.at(sc.refreshExpiry(tok).Add(-time.Second))
			sc.refresh(tok.Refresh, ada)
		},
	},
	{
		name:    "live until RefreshExpiry, as Refresh minted it",
		promise: "A refresh token is accepted until its RefreshExpiry",
		run: func(sc *scene) {
			ada := sc.caller()
			tok := sc.refresh(sc.issue(ada).Refresh, ada)
			sc.at(sc.refreshExpiry(tok).Add(-time.Second))
			sc.refresh(tok.Refresh, ada)
		},
	},
	{
		name:    "refused from RefreshExpiry, as Issue minted it",
		promise: "and refused from that instant on",
		run: func(sc *scene) {
			tok := sc.issue(sc.caller())
			sc.at(sc.refreshExpiry(tok))
			sc.refreshRefused(tok.Refresh)
		},
	},
	{
		name:    "refused from RefreshExpiry, as Refresh minted it",
		promise: "and refused from that instant on",
		run: func(sc *scene) {
			ada := sc.caller()
			tok := sc.refresh(sc.issue(ada).Refresh, ada)
			sc.at(sc.refreshExpiry(tok))
			sc.refreshRefused(tok.Refresh)
		},
	},
	{
		name:    "unknown",
		promise: "and refused when it is unknown",
		run:     func(sc *scene) { sc.refreshRefused(rand.Text()) },
	},
	// Omitted: whether replaying a consumed token also ends its lineage is unstated.
	// Omitted: whether Refresh ends the access token minted beside the one it consumes is unstated.
}

var renewWithKeyCases = []sessionsCase{
	{
		name:    "the same key on every pair",
		promise: "RenewWithKey is Refresh that also returns the key its lineage records, the same on every pair the lineage mints",
		run: func(sc *scene) {
			ada, key := sc.caller(), sc.key()
			first := sc.renew(sc.issueWithKey(ada, key).Refresh, ada, key)
			second := sc.renew(first.Refresh, ada, key)
			sc.resolves(second.Access, ada)
			sc.refresh(second.Refresh, ada)
		},
	},
	{
		name:    "each lineage its own key",
		promise: "RenewWithKey is Refresh that also returns the key its lineage records",
		run: func(sc *scene) {
			ada, adas, others := sc.caller(), sc.key(), sc.key()
			first, second := sc.issueWithKey(ada, adas), sc.issueWithKey(ada, others)
			sc.renew(first.Refresh, ada, adas)
			sc.renew(second.Refresh, ada, others)
		},
	},
	{
		name:    "empty for a lineage Issue opened",
		promise: "and empty for a lineage Issue opened",
		run: func(sc *scene) {
			ada := sc.caller()
			sc.renew(sc.issue(ada).Refresh, ada, "")
		},
	},
	{
		name:    "consumed token reused",
		promise: "A refresh token is single-use: once consumed it is refused.",
		run: func(sc *scene) {
			ada, key := sc.caller(), sc.key()
			tok := sc.issueWithKey(ada, key)
			sc.renew(tok.Refresh, ada, key)
			if _, _, _, err := sc.s.RenewWithKey(sc.t.Context(), tok.Refresh); err == nil {
				sc.fail("RenewWithKey of a consumed token succeeded")
			}
		},
	},
}

var revokeCases = []sessionsCase{
	{
		name:    "ends the lineage",
		promise: "every access and refresh token minted on it is refused from then on",
		run: func(sc *scene) {
			ada := sc.caller()
			first := sc.issue(ada)
			second := sc.refresh(first.Refresh, ada)
			sc.revoke(second.Refresh)
			sc.resolveRefused(first.Access)
			sc.resolveRefused(second.Access)
			sc.refreshRefused(second.Refresh)
		},
	},
	{
		name:    "leaves other lineages",
		promise: "every other lineage, the same caller's included, is untouched",
		run: func(sc *scene) {
			ada, bob := sc.caller(), sc.caller()
			revoked, adas, bobs := sc.issue(ada), sc.issue(ada), sc.issue(bob)
			sc.revoke(revoked.Refresh)
			sc.resolves(adas.Access, ada)
			sc.resolves(bobs.Access, bob)
			sc.refresh(adas.Refresh, ada)
			sc.refresh(bobs.Refresh, bob)
		},
	},
	{
		name:    "a token it does not hold",
		promise: "Revoking a token it does not hold is not an error",
		run:     func(sc *scene) { sc.revoke(rand.Text()) },
	},
	{
		name:    "double logout",
		promise: "so a double logout is idempotent",
		run: func(sc *scene) {
			tok := sc.issue(sc.caller())
			sc.revoke(tok.Refresh)
			sc.revoke(tok.Refresh)
		},
	},
	// Omitted: whether a consumed refresh token still names its lineage to Revoke is unstated.
}

// Each case runs only against an auth.AccountSessions.
var revokeCallerCases = []sessionsCase{
	{
		name:    "ends every lineage of the caller",
		promise: "every access and refresh token minted for it is refused from then on",
		account: true,
		run: func(sc *scene) {
			ada := sc.caller()
			first := sc.issue(ada)
			rotated := sc.refresh(first.Refresh, ada)
			other := sc.issue(ada)
			sc.revokeCaller(ada)
			sc.resolveRefused(first.Access)
			sc.resolveRefused(rotated.Access)
			sc.resolveRefused(other.Access)
			sc.refreshRefused(rotated.Refresh)
			sc.refreshRefused(other.Refresh)
		},
	},
	{
		name:    "leaves other callers",
		promise: "every other caller's lineages are untouched",
		account: true,
		run: func(sc *scene) {
			ada, bob := sc.caller(), sc.caller()
			sc.issue(ada)
			bobs := sc.issue(bob)
			sc.revokeCaller(ada)
			sc.resolves(bobs.Access, bob)
			sc.refresh(bobs.Refresh, bob)
		},
	},
	{
		name:    "a lineage opened after it",
		promise: "A lineage Issue opens after it is untouched too.",
		account: true,
		run: func(sc *scene) {
			ada := sc.caller()
			sc.issue(ada)
			sc.revokeCaller(ada)
			after := sc.issue(ada)
			sc.resolves(after.Access, ada)
			sc.refresh(after.Refresh, ada)
		},
	},
	{
		name:    "a concurrent refresh",
		promise: "A Refresh concurrent with it mints nothing that outlives it.",
		account: true,
		run: func(sc *scene) {
			for range 20 {
				ada := sc.caller()
				tok := sc.issue(ada)
				var wg sync.WaitGroup
				var minted auth.Tokens
				var err error
				wg.Go(func() { _, minted, err = sc.s.Refresh(sc.t.Context(), tok.Refresh) })
				sc.revokeCaller(ada)
				wg.Wait()
				if err == nil {
					sc.resolveRefused(minted.Access)
					sc.refreshRefused(minted.Refresh)
				}
			}
		},
	},
	{
		name:    "a caller with no session",
		promise: "Revoking a caller with no session is not an error.",
		account: true,
		run:     func(sc *scene) { sc.revokeCaller(sc.caller()) },
	},
}

func (sc *scene) caller() string { return "sessiontest-" + rand.Text() }

func (sc *scene) key() string { return "sessiontest-key-" + rand.Text() }

func (sc *scene) fail(format string, args ...any) {
	sc.t.Helper()
	sc.t.Fatalf(format+"\n  promise: %s", append(args, sc.promise)...)
}

func (sc *scene) at(instant time.Time) {
	sc.t.Helper()
	if instant.Before(*sc.now) {
		sc.fail("clock cannot move back from %v to %v", *sc.now, instant)
	}
	*sc.now = instant
}

// refreshExpiry is tok's RefreshExpiry, which must lie ahead of the suite's
// clock: a zero or past one cannot be stepped to, since the clock never moves
// back.
func (sc *scene) refreshExpiry(tok auth.Tokens) time.Time {
	sc.t.Helper()
	if !tok.RefreshExpiry.After(*sc.now) {
		sc.fail("RefreshExpiry = %v, not after the clock's %v", tok.RefreshExpiry, *sc.now)
	}
	return tok.RefreshExpiry
}

func (sc *scene) issue(caller string) auth.Tokens {
	sc.t.Helper()
	tok, err := sc.s.Issue(sc.t.Context(), caller)
	if err != nil {
		sc.fail("Issue(%q): %v", caller, err)
	}
	return tok
}

func (sc *scene) issueWithKey(caller, key string) auth.Tokens {
	sc.t.Helper()
	tok, err := sc.s.IssueWithKey(sc.t.Context(), caller, key)
	if err != nil {
		sc.fail("IssueWithKey(%q, %q): %v", caller, key, err)
	}
	return tok
}

// renew renews refresh through RenewWithKey, which must answer caller and key.
func (sc *scene) renew(refresh, caller, key string) auth.Tokens {
	sc.t.Helper()
	got, gotKey, tok, err := sc.s.RenewWithKey(sc.t.Context(), refresh)
	if err != nil || got != caller || gotKey != key {
		sc.fail("RenewWithKey = %q, %q, %v; want %q, %q", got, gotKey, err, caller, key)
	}
	return tok
}

func (sc *scene) resolves(access, caller string) {
	sc.t.Helper()
	got, err := sc.s.Resolve(sc.t.Context(), access)
	if err != nil || got != caller {
		sc.fail("Resolve = %q, %v; want %q", got, err, caller)
	}
}

func (sc *scene) resolveRefused(access string) {
	sc.t.Helper()
	if got, err := sc.s.Resolve(sc.t.Context(), access); err == nil {
		sc.fail("Resolve = %q; want it refused", got)
	}
}

func (sc *scene) refresh(refresh, caller string) auth.Tokens {
	sc.t.Helper()
	got, tok, err := sc.s.Refresh(sc.t.Context(), refresh)
	if err != nil || got != caller {
		sc.fail("Refresh = %q, %v; want %q", got, err, caller)
	}
	return tok
}

func (sc *scene) refreshRefused(refresh string) {
	sc.t.Helper()
	if got, _, err := sc.s.Refresh(sc.t.Context(), refresh); err == nil {
		sc.fail("Refresh = %q; want it refused", got)
	}
}

func (sc *scene) revokeCaller(caller string) {
	sc.t.Helper()
	if err := sc.s.(auth.AccountSessions).RevokeCaller(sc.t.Context(), caller); err != nil {
		sc.fail("RevokeCaller(%q): %v", caller, err)
	}
}

func (sc *scene) revoke(refresh string) {
	sc.t.Helper()
	if err := sc.s.Revoke(sc.t.Context(), refresh); err != nil {
		sc.fail("Revoke: %v", err)
	}
}
