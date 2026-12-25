package counterstest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/service"
)

// The suite proves itself on MemoryCounters both ways: fresh and shared show
// no case leans on an empty Counters or on a clock no other case has moved.
func TestRun_MemoryCounters(t *testing.T) {
	for _, tt := range []struct {
		name   string
		shared bool
	}{
		{name: "fresh per case"},
		{name: "one shared Counters", shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var c service.Counters
			Run(t, Harness{
				Open: func(_ *testing.T, now func() time.Time) service.Counters {
					if c == nil || !tt.shared {
						c = service.NewMemoryCounters(now)
					}
					return c
				},
			})
		})
	}
}

func TestHarness_Validate(t *testing.T) {
	open := func(_ *testing.T, now func() time.Time) service.Counters { return service.NewMemoryCounters(now) }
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

func TestSuiteCoversEveryCountersMethod(t *testing.T) {
	methods := countersMethods()
	for _, m := range methods {
		if len(suite[m]) == 0 {
			t.Errorf("service.Counters.%s has no conformance cases", m)
		}
	}
	for m := range suite {
		if !slices.Contains(methods, m) {
			t.Errorf("suite has cases for %s, which service.Counters does not declare", m)
		}
	}
}

func TestEveryPromiseIsQuoted(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "rate_limit.go"))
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
				t.Errorf("promise %q is not quoted from go/service's doc comments", c.promise)
			}
		}
	}
}

func normalize(s string) string { return strings.Join(strings.Fields(s), " ") }
