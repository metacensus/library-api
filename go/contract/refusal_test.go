package contract_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The compiled descriptors carry no comments, so these tests read the .proto
// text under protoDir: a route's `Refuses:` block, and `Failure`'s two lists.

type refusal struct {
	status int
	code   string
	cond   string // empty for a bare entry
	line   int
}

func (r refusal) String() string { return fmt.Sprintf("%d `%s`", r.status, r.code) }

func (r refusal) less(o refusal) bool {
	if r.status != o.status {
		return r.status < o.status
	}
	return r.code < o.code
}

// routeBlock is one rpc's comment as the scanner found it.
type routeBlock struct {
	file    string
	rpc     string // "Service.Method"
	line    int    // the rpc's line
	refuses []refusal
	// span holds the 1-based line numbers of the `Refuses:` block's lines.
	span map[int]bool
}

func (b routeBlock) where() string { return fmt.Sprintf("%s:%d %s", b.file, b.line, b.rpc) }

const (
	refusesHeader = "  // Refuses:"
	everyRouteTop = "// Every route can also answer these"
)

var (
	serviceDecl  = regexp.MustCompile(`^service (\w+) \{`)
	rpcDecl      = regexp.MustCompile(`^  rpc (\w+)\(`)
	routeEntry   = regexp.MustCompile("^  //   - ([1-5]\\d\\d) `([a-z][a-z0-9_]*)`(?:: (.+))?$")
	routeCont    = regexp.MustCompile(`^  //     \S`)
	failureEntry = regexp.MustCompile("^//   - ([1-5]\\d\\d) `([a-z][a-z0-9_]*)`: (.+)$")
	failureCont  = regexp.MustCompile(`^//     \S`)
	// A status and a code in prose, or "answers 404" and its kin.
	refusalProse = regexp.MustCompile("(?i)\\b[1-5]\\d\\d `[a-z_]+`|\\b(answers?|refuses|refused) [1-5]\\d\\d\\b")
)

func protoFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(protoDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".proto") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	return files
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(string(b), "\n")
}

// commentAbove is the first and last 0-based index of the comment lines
// directly above lines[i], or (i, i) when there are none.
func commentAbove(lines []string, i int) (int, int) {
	j := i
	for j > 0 && strings.HasPrefix(strings.TrimSpace(lines[j-1]), "//") {
		j--
	}
	return j, i
}

// scanRoutes parses every rpc's comment; a malformed block is reported on t.
func scanRoutes(t *testing.T) []routeBlock {
	t.Helper()
	var out []routeBlock
	for _, file := range protoFiles(t) {
		lines := readLines(t, file)
		service := ""
		for i, l := range lines {
			if m := serviceDecl.FindStringSubmatch(l); m != nil {
				service = m[1]
				continue
			}
			m := rpcDecl.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			b := routeBlock{file: file, rpc: service + "." + m[1], line: i + 1, span: map[int]bool{}}
			first, last := commentAbove(lines, i)
			at := -1
			for k := first; k < last; k++ {
				if lines[k] == refusesHeader {
					at = k
				}
			}
			if at >= 0 {
				for k := at; k < last; k++ {
					b.span[k+1] = true
				}
				b.refuses = parseRouteBlock(t, &b, lines, at, last)
			}
			out = append(out, b)
		}
	}
	return out
}

func parseRouteBlock(t *testing.T, b *routeBlock, lines []string, at, last int) []refusal {
	t.Helper()
	var out []refusal
	for k := at + 1; k < last; k++ {
		l := lines[k]
		if m := routeEntry.FindStringSubmatch(l); m != nil {
			status, _ := strconv.Atoi(m[1])
			out = append(out, refusal{status: status, code: m[2], cond: m[3], line: k + 1})
			continue
		}
		if routeCont.MatchString(l) && len(out) > 0 && out[len(out)-1].cond != "" {
			continue
		}
		t.Errorf("%s:%d %s: line %q is not in the `Refuses:` block's format, which is the last paragraph of the rpc's comment: `  //   - <status> `<code>`[: <condition>]`, continuations indented four",
			b.file, k+1, b.rpc, l)
	}
	if len(out) == 0 && at+1 <= last {
		t.Errorf("%s: `Refuses:` names no refusal", b.where())
	}
	for i := 1; i < len(out); i++ {
		if !out[i-1].less(out[i]) {
			t.Errorf("%s:%d %s: %s follows %s; entries are ordered by status, then code, each once",
				b.file, out[i].line, b.rpc, out[i], out[i-1])
		}
	}
	return out
}

// failureLists is `Failure`'s comment: the codes a route names, and the codes
// every route can answer.
type failureLists struct {
	file     string
	routes   []refusal
	everyone []refusal
	span     map[int]bool // 1-based lines of the whole comment
	file0    []string
}

func scanFailure(t *testing.T) failureLists {
	t.Helper()
	for _, file := range protoFiles(t) {
		lines := readLines(t, file)
		for i, l := range lines {
			if !strings.HasPrefix(l, "message Failure {") {
				continue
			}
			f := failureLists{file: file, span: map[int]bool{}}
			first, last := commentAbove(lines, i)
			second := false
			for k := first; k < last; k++ {
				f.span[k+1] = true
				l := lines[k]
				if strings.HasPrefix(l, everyRouteTop) {
					second = true
					continue
				}
				if m := failureEntry.FindStringSubmatch(l); m != nil {
					status, _ := strconv.Atoi(m[1])
					e := refusal{status: status, code: m[2], cond: m[3], line: k + 1}
					if second {
						f.everyone = append(f.everyone, e)
					} else {
						f.routes = append(f.routes, e)
					}
					continue
				}
				if strings.HasPrefix(l, "//   - ") {
					t.Errorf("%s:%d Failure: entry %q is not `- <status> `<code>`: <meaning>`", file, k+1, l)
				}
			}
			return f
		}
	}
	t.Fatal("no `message Failure` found")
	return failureLists{}
}

func TestScannedRPCsAreTheManifest(t *testing.T) {
	declared := declaredRPCs(t)
	scanned := map[string]bool{}
	for _, b := range scanRoutes(t) {
		scanned[b.rpc] = true
		if !declared[b.rpc] {
			t.Errorf("%s: not an rpc the contract registers", b.where())
		}
	}
	for rpc := range declared {
		if !scanned[rpc] {
			t.Errorf("%s: registered, but no .proto text under %s declares it", rpc, protoDir)
		}
	}
}

func TestFailureListsEachRefusalOnce(t *testing.T) {
	f := scanFailure(t)
	if len(f.routes) == 0 || len(f.everyone) == 0 {
		t.Fatalf("%s: Failure holds %d route entries and %d every-route entries; both lists are needed",
			f.file, len(f.routes), len(f.everyone))
	}
	seen := map[string]bool{}
	for name, list := range map[string][]refusal{"first": f.routes, "every-route": f.everyone} {
		for i, e := range list {
			if seen[e.String()] {
				t.Errorf("%s:%d Failure: %s is listed twice", f.file, e.line, e)
			}
			seen[e.String()] = true
			if i > 0 && !list[i-1].less(e) {
				t.Errorf("%s:%d Failure: %s follows %s in the %s list; entries are ordered by status, then code",
					f.file, e.line, e, list[i-1], name)
			}
		}
	}
	every := map[string]refusal{}
	for _, e := range f.everyone {
		every[e.code] = e
	}
	for _, e := range f.routes {
		if o, ok := every[e.code]; ok {
			t.Errorf("%s:%d Failure: `%s` is in both lists (also line %d)", f.file, e.line, e.code, o.line)
		}
	}
}

func TestRouteRefusalsParse(t *testing.T) {
	// scanRoutes reports every malformed block.
	scanRoutes(t)
}

func TestRouteRefusalsAreFailures(t *testing.T) {
	f := scanFailure(t)
	known := map[string]bool{}
	for _, e := range f.routes {
		known[e.String()] = true
	}
	every := map[string]bool{}
	for _, e := range f.everyone {
		known[e.String()] = true
		every[e.String()] = true
	}
	for _, b := range scanRoutes(t) {
		for _, e := range b.refuses {
			switch {
			case !known[e.String()]:
				t.Errorf("%s:%d %s: %s is not an entry of Failure", b.file, e.line, b.rpc, e)
			case every[e.String()] && e.cond == "":
				t.Errorf("%s:%d %s: %s is answered by every route; a route names it only with its own condition",
					b.file, e.line, b.rpc, e)
			}
		}
	}
}

func TestEveryFailureIsAnswered(t *testing.T) {
	f := scanFailure(t)
	named := map[string]bool{}
	for _, b := range scanRoutes(t) {
		for _, e := range b.refuses {
			named[e.String()] = true
		}
	}
	for _, e := range f.routes {
		if !named[e.String()] {
			t.Errorf("%s:%d Failure: %s is named by no route", f.file, e.line, e)
		}
	}
}

func TestRefusalsLiveOnRoutes(t *testing.T) {
	blocks := map[string]map[int]bool{}
	for _, b := range scanRoutes(t) {
		if blocks[b.file] == nil {
			blocks[b.file] = map[int]bool{}
		}
		for n := range b.span {
			blocks[b.file][n] = true
		}
	}
	f := scanFailure(t)
	for _, file := range protoFiles(t) {
		for i, l := range readLines(t, file) {
			n := i + 1
			if !strings.HasPrefix(strings.TrimSpace(l), "//") || blocks[file][n] || (file == f.file && f.span[n]) {
				continue
			}
			if refusalProse.MatchString(l) {
				t.Errorf("%s:%d: a refusal's status and code belong in the route's `Refuses:` block or in Failure: %q", file, n, strings.TrimSpace(l))
			}
		}
	}
}
