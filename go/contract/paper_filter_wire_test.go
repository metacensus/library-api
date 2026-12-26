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

// testdata/paper_filter holds a paper filter, its requests, and the question,
// grade and guideline that name one of its revisions, as the contract encodes
// them. Each file is named for its message, with an optional "-<case>" suffix.
var paperFilterExamples = map[string]func() proto.Message{
	"PaperFilter":                   func() proto.Message { return new(v1.PaperFilter) },
	"PaperFilterList":               func() proto.Message { return new(v1.PaperFilterList) },
	"PaperFilterListRequest":        func() proto.Message { return new(v1.PaperFilterListRequest) },
	"PaperFilterGetRequest":         func() proto.Message { return new(v1.PaperFilterGetRequest) },
	"PaperFilterCreateRequest":      func() proto.Message { return new(v1.PaperFilterCreateRequest) },
	"PaperFilterUpdateRequest":      func() proto.Message { return new(v1.PaperFilterUpdateRequest) },
	"PaperFilterPreviewRequest":     func() proto.Message { return new(v1.PaperFilterPreviewRequest) },
	"QuestionPaperFilterSetRequest": func() proto.Message { return new(v1.QuestionPaperFilterSetRequest) },
	"Question":                      func() proto.Message { return new(v1.Question) },
	"Grade":                         func() proto.Message { return new(v1.Grade) },
	"PropGuideline":                 func() proto.Message { return new(v1.PropGuideline) },
}

// Each example decodes and encodes back to the same document.
func TestPaperFilterExamplesRoundTrip(t *testing.T) {
	files, err := filepath.Glob("testdata/paper_filter/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples in testdata/paper_filter: %v", err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(name, func(t *testing.T) {
			newMessage, ok := paperFilterExamples[strings.SplitN(name, "-", 2)[0]]
			if !ok {
				t.Fatalf("%s names no message in paperFilterExamples", file)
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
