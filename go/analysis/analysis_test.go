package analysis

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// testdata/rules.json is read by this test and by ts/test/analysis.test.mjs,
// so each language gives the same answers. Its messages are the contract's
// JSON. "derived" holds one frame and the fields asked of it; "refusal" holds
// one paper's rows at one schema version and, for each case, a selection, a
// key, the role it is read as, and the reason Refusal gives, "" when it keeps
// the row. Its "vocabularies" are the entries the run lists for each
// vocabulary, which no rule reads: they say which term is outside its field's.
type vectors struct {
	Derived struct {
		Frame json.RawMessage `json:"frame"`
		Cases []struct {
			Name    string `json:"name"`
			Entity  string `json:"entity"`
			Field   string `json:"field"`
			Derived bool   `json:"derived"`
		} `json:"cases"`
	} `json:"derived"`
	Refusal struct {
		Rows  []json.RawMessage `json:"rows"`
		Cases []struct {
			Name      string          `json:"name"`
			Selection json.RawMessage `json:"selection"`
			Key       string          `json:"key"`
			Role      string          `json:"role"`
			Refusal   string          `json:"refusal"`
		} `json:"cases"`
	} `json:"refusal"`
}

var roles = map[string]Role{"study": Study, "exposed": Exposed, "comparator": Comparator}

func readVectors(t *testing.T) vectors {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func unmarshal(t *testing.T, b []byte, m proto.Message) {
	t.Helper()
	if err := protojson.Unmarshal(b, m); err != nil {
		t.Fatal(err)
	}
}

func TestDerived(t *testing.T) {
	v := readVectors(t).Derived
	frame := &v1.RunFrame{}
	unmarshal(t, v.Frame, frame)
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if got := Derived(frame, c.Entity, c.Field); got != c.Derived {
				t.Errorf("Derived(%q, %q) = %v, want %v", c.Entity, c.Field, got, c.Derived)
			}
		})
	}
}

func TestRefusal(t *testing.T) {
	v := readVectors(t).Refusal
	result := &v1.Result{SchemaVersion: "1"}
	for _, b := range v.Rows {
		row := &v1.ResultRow{}
		unmarshal(t, b, row)
		result.Rows = append(result.Rows, row)
	}
	// The same rows at another version would hold every key twice.
	rows := RowsAt([]*v1.Result{result, {SchemaVersion: "2", Rows: result.GetRows()}}, "1")
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			role, ok := roles[c.Role]
			if !ok {
				t.Fatalf("no role %q", c.Role)
			}
			sel := &v1.AnalysisSelection{}
			unmarshal(t, c.Selection, sel)
			if got := Refusal(sel, rows, c.Key, role); got != c.Refusal {
				t.Errorf("Refusal(%q as %s) = %q, want %q", c.Key, c.Role, got, c.Refusal)
			}
		})
	}
}
