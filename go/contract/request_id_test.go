package contract_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/metacensus/library-api/go/kit"
)

// The generated TypeScript names the request id's header as the kit does,
// so a client reads the id the server logged.
func TestRequestIDHeaderMatchesTheKit(t *testing.T) {
	b, err := os.ReadFile("../../ts/src/route-manifest.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^export const requestIdHeader = "([^"]*)";$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("ts/src/route-manifest.ts declares no requestIdHeader")
	}
	if got := string(m[1]); got != kit.RequestIDHeader {
		t.Errorf("TypeScript requestIdHeader = %q, want kit.RequestIDHeader %q", got, kit.RequestIDHeader)
	}
}
