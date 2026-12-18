package challengetest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
)

// The suite proves itself on MemoryChallenges both ways: fresh and shared show
// no case leans on an empty Challenges or on a clock no other case has moved.
func TestRun_MemoryChallenges(t *testing.T) {
	for _, tt := range []struct {
		name   string
		shared bool
	}{
		{name: "fresh per case"},
		{name: "one shared Challenges", shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var c auth.Challenges
			Run(t, Harness{
				Open: func(_ *testing.T, now func() time.Time) auth.Challenges {
					if c == nil || !tt.shared {
						c = auth.NewMemoryChallenges(auth.ChallengeConfig{Now: now})
					}
					return c
				},
			})
		})
	}
}

func TestHarness_Validate(t *testing.T) {
	open := func(*testing.T, func() time.Time) auth.Challenges {
		return auth.NewMemoryChallenges(auth.ChallengeConfig{})
	}
	for _, tt := range []struct {
		name    string
		harness Harness
		wantErr bool
	}{
		{name: "error - no Open", wantErr: true},
		{name: "success", harness: Harness{Open: open}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.harness.validate(); (err != nil) != tt.wantErr {
				t.Errorf("validate() = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestSuiteCoversEveryChallengesMethod(t *testing.T) {
	methods := challengesMethods()
	for _, m := range methods {
		if len(suite[m]) == 0 {
			t.Errorf("auth.Challenges.%s has no conformance cases", m)
		}
	}
	for m := range suite {
		if !slices.Contains(methods, m) {
			t.Errorf("suite has cases for %s, which auth.Challenges does not declare", m)
		}
	}
}

func TestEveryPromiseIsQuoted(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "auth.go"))
	if err != nil {
		t.Fatal(err)
	}
	var doc strings.Builder
	for _, line := range strings.Split(string(b), "\n") {
		if text, ok := strings.CutPrefix(strings.TrimSpace(line), "//"); ok {
			doc.WriteString(text + " ")
		}
	}
	quoted := normalize(doc.String())

	for _, cases := range suite {
		for _, c := range cases {
			if c.promise == "" || !strings.Contains(quoted, normalize(c.promise)) {
				t.Errorf("promise %q is not quoted from go/auth's doc comments", c.promise)
			}
		}
	}
}

func normalize(s string) string { return strings.Join(strings.Fields(s), " ") }
