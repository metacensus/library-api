package contract_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/metacensus/library-api/go/contract"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/proto"
)

// testdata/upload holds what a client reads from the server before it uploads
// or posts an identifier: the healthcheck's file cap, and an identifier whose
// scheme the server reads from its value. Each file is named for its message,
// with an optional "-<case>" suffix.
var uploadExamples = map[string]func() proto.Message{
	"HealthcheckResponse":      func() proto.Message { return new(v1.HealthcheckResponse) },
	"PublicationCreateRequest": func() proto.Message { return new(v1.PublicationCreateRequest) },
}

// Each example decodes and encodes back to the same document.
func TestUploadExamplesRoundTrip(t *testing.T) {
	files, err := filepath.Glob("testdata/upload/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples in testdata/upload: %v", err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(name, func(t *testing.T) {
			newMessage, ok := uploadExamples[strings.SplitN(name, "-", 2)[0]]
			if !ok {
				t.Fatalf("%s names no message in uploadExamples", file)
			}
			golden, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			m := newMessage()
			if err := contract.Unmarshal(golden, m); err != nil {
				t.Fatalf("decode: %v", err)
			}
			encoded, err := contract.Marshal(m)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			var want, got any
			if err := json.Unmarshal(golden, &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s does not round-trip; the contract encodes it as\n%s", file, encoded)
			}
		})
	}
}
