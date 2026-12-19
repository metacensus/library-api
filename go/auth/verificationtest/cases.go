package verificationtest

import (
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
)

type verificationsCase struct {
	name    string
	promise string
	run     func(*scene)
}

type scene struct {
	t       *testing.T
	v       auth.Verifications
	now     *time.Time
	user    string
	promise string
}

var sixDigits = regexp.MustCompile(`^[0-9]{6}$`)

var startCases = []verificationsCase{
	{
		name:    "six digits",
		promise: "Start opens a verification for a new account and sends it its first code: six decimal digits",
		run: func(sc *scene) {
			if c := sc.start(); !sixDigits.MatchString(c.Code) {
				sc.fail("Start issued %q", c.Code)
			}
		},
	},
	{
		name:    "expires after CodeTTL",
		promise: "which expire CodeTTL after it is issued",
		run: func(sc *scene) {
			if c := sc.start(); !c.Expires.Equal(sc.now.Add(auth.CodeTTL)) {
				sc.fail("Start's code expires at %v, want %v", c.Expires, sc.now.Add(auth.CodeTTL))
			}
		},
	},
	{
		name:    "unverified",
		promise: "The account is unverified until Confirm accepts a code",
		run: func(sc *scene) {
			sc.start()
			if sc.status().Verified {
				sc.fail("Status says verified after Start")
			}
		},
	},
}

var issueCases = []verificationsCase{
	{
		name:    "replaces the code",
		promise: "Issue replaces the account's code with a new one, and the last is wrong from then on",
		run: func(sc *scene) {
			first := sc.start()
			sc.at(sc.now.Add(auth.CodeInterval))
			second := sc.issue()
			if first.Code != second.Code {
				sc.confirmRefused(first.Code, auth.ErrCodeWrong)
			}
			sc.confirms(second.Code)
		},
	},
	{
		name:    "too soon",
		promise: "It is refused with ErrTooSoon within CodeInterval of the last code",
		run: func(sc *scene) {
			sc.start()
			sc.at(sc.now.Add(auth.CodeInterval - time.Second))
			sc.issueRefused(auth.ErrTooSoon)
		},
	},
	{
		name:    "daily codes",
		promise: "or once DailyCodes codes were issued in the 24 hours before; Start's code counts toward both",
		run: func(sc *scene) {
			first := *sc.now
			sc.start()
			for range auth.DailyCodes - 1 {
				sc.at(sc.now.Add(auth.CodeInterval))
				sc.issue()
			}
			sc.at(sc.now.Add(auth.CodeInterval))
			sc.issueRefused(auth.ErrTooSoon)
			if next := sc.status().NextIssue; !next.Equal(first.Add(24 * time.Hour)) {
				sc.fail("Status's NextIssue is %v, want a day after Start's code, %v", next, first.Add(24*time.Hour))
			}
			sc.at(first.Add(24 * time.Hour))
			sc.issue()
		},
	},
	{
		name:    "verified",
		promise: "It is refused with ErrVerified for an account with no open verification",
		run: func(sc *scene) {
			sc.issueRefused(auth.ErrVerified)
		},
	},
}

var confirmCases = []verificationsCase{
	{
		name:    "verifies",
		promise: "Confirm accepts the account's latest code before it expires, and the account is verified from then on",
		run: func(sc *scene) {
			c := sc.start()
			sc.at(c.Expires.Add(-time.Second))
			sc.confirms(c.Code)
			if !sc.status().Verified {
				sc.fail("Status says unverified after Confirm accepted")
			}
		},
	},
	{
		name:    "wrong",
		promise: "A wrong code is refused with ErrCodeWrong",
		run: func(sc *scene) {
			c := sc.start()
			sc.confirmRefused(wrong(c.Code), auth.ErrCodeWrong)
			sc.confirms(c.Code)
		},
	},
	{
		name:    "tries",
		promise: "the MaxTries-th wrong code ends the code it was tried against",
		run: func(sc *scene) {
			c := sc.start()
			for range auth.MaxTries {
				sc.confirmRefused(wrong(c.Code), auth.ErrCodeWrong)
			}
			sc.confirmRefused(c.Code, auth.ErrCodeSpent)
		},
	},
	{
		name:    "a new code has its own tries",
		promise: "the MaxTries-th wrong code ends the code it was tried against",
		run: func(sc *scene) {
			first := sc.start()
			for range auth.MaxTries - 1 {
				sc.confirmRefused(wrong(first.Code), auth.ErrCodeWrong)
			}
			sc.at(sc.now.Add(auth.CodeInterval))
			second := sc.issue()
			sc.confirmRefused(wrong(second.Code), auth.ErrCodeWrong)
			sc.confirms(second.Code)
		},
	},
	{
		name:    "expired",
		promise: "A code that expired or was ended is refused with ErrCodeSpent",
		run: func(sc *scene) {
			c := sc.start()
			sc.at(c.Expires)
			sc.confirmRefused(c.Code, auth.ErrCodeSpent)
		},
	},
	{
		name:    "verified",
		promise: "as is every code once the account is verified",
		run: func(sc *scene) {
			c := sc.start()
			sc.confirms(c.Code)
			sc.confirmRefused(c.Code, auth.ErrCodeSpent)
		},
	},
}

var statusCases = []verificationsCase{
	{
		name:    "no open verification",
		promise: "Status says whether the account is verified, as every account with no open verification is",
		run: func(sc *scene) {
			if !sc.status().Verified {
				sc.fail("Status says unverified for an account never started")
			}
		},
	},
	{
		name:    "open",
		promise: "and otherwise when its code expires and when Issue next accepts",
		run: func(sc *scene) {
			c := sc.start()
			got := sc.status()
			if got.Verified || !got.Expires.Equal(c.Expires) || !got.NextIssue.Equal(sc.now.Add(auth.CodeInterval)) {
				sc.fail("Status = %+v, want unverified, expiring %v, next issue %v", got, c.Expires, sc.now.Add(auth.CodeInterval))
			}
		},
	},
}

// wrong is a six-digit code other than code.
func wrong(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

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

func (sc *scene) start() auth.Code {
	sc.t.Helper()
	c, err := sc.v.Start(sc.t.Context(), sc.user)
	if err != nil {
		sc.fail("Start: %v", err)
	}
	return c
}

func (sc *scene) issue() auth.Code {
	sc.t.Helper()
	c, err := sc.v.Issue(sc.t.Context(), sc.user)
	if err != nil {
		sc.fail("Issue: %v", err)
	}
	return c
}

func (sc *scene) issueRefused(want error) {
	sc.t.Helper()
	if _, err := sc.v.Issue(sc.t.Context(), sc.user); !errors.Is(err, want) {
		sc.fail("Issue = %v, want %v", err, want)
	}
}

func (sc *scene) confirms(code string) {
	sc.t.Helper()
	if err := sc.v.Confirm(sc.t.Context(), sc.user, code); err != nil {
		sc.fail("Confirm: %v", err)
	}
}

func (sc *scene) confirmRefused(code string, want error) {
	sc.t.Helper()
	if err := sc.v.Confirm(sc.t.Context(), sc.user, code); !errors.Is(err, want) {
		sc.fail("Confirm = %v, want %v", err, want)
	}
}

func (sc *scene) status() auth.Verification {
	sc.t.Helper()
	v, err := sc.v.Status(sc.t.Context(), sc.user)
	if err != nil {
		sc.fail("Status: %v", err)
	}
	return v
}
