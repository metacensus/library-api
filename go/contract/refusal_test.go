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
	"sync"
	"testing"

	"github.com/metacensus/library-api/internal/protoscan"
)

// The compiled descriptors carry no comments, so these tests read the .proto
// text under protoDir: a route's `Refuses:` block, and `Failure`'s two lists.

// refusal is one entry of a route's `Refuses:` block or of `Failure`'s lists.
type refusal = protoscan.Refusal

// routeBlock is one rpc's comment as the scanner found it.
type routeBlock struct {
	file    string
	rpc     string // "Service.Method"
	line    int    // the rpc's line
	refuses []refusal
	// span holds the 1-based line numbers of the `Refuses:` block's lines.
	span map[int]bool
	// problems are the block's malformed lines, each naming file, line and rpc.
	problems []string
}

func (b routeBlock) where() string { return fmt.Sprintf("%s:%d %s", b.file, b.line, b.rpc) }

// scanned is every .proto file read once.
type scanned struct {
	files   []string
	lines   map[string][]string
	blocks  []routeBlock
	failure protoscan.Failure
	err     error
}

const refusesHeader = "  // Refuses:"

var (
	serviceDecl = regexp.MustCompile(`^service (\w+) \{`)
	rpcDecl     = regexp.MustCompile(`^  rpc (\w+)\(`)
	routeEntry  = regexp.MustCompile("^  //   - ([1-5]\\d\\d) `([a-z][a-z0-9_]*)`(?:: (.+))?$")
	routeCont   = regexp.MustCompile(`^  //     (\S.*)$`)
	// A status and a code in prose, backticked or not, or "answers 404" and its kin.
	refusalProse = regexp.MustCompile("(?i)\\b[1-5]\\d\\d `?[a-z]+(_[a-z0-9]+)+`?|\\b(answers?|refuses|refused) [1-5]\\d\\d\\b")
)

var (
	scanOnce sync.Once
	scanData scanned
)

// scan reads the tree once, so a malformed block is reported by one test.
func scan(t *testing.T) *scanned {
	t.Helper()
	scanOnce.Do(func() { scanData = doScan() })
	if scanData.err != nil {
		t.Fatal(scanData.err)
	}
	return &scanData
}

func doScan() scanned {
	s := scanned{lines: map[string][]string{}}
	err := filepath.WalkDir(protoDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".proto") {
			s.files = append(s.files, path)
		}
		return nil
	})
	if err != nil {
		s.err = err
		return s
	}
	sort.Strings(s.files)
	for _, file := range s.files {
		b, err := os.ReadFile(file)
		if err != nil {
			s.err = err
			return s
		}
		s.lines[file] = strings.Split(string(b), "\n")
	}
	for _, file := range s.files {
		s.scanRoutes(file)
	}
	s.scanFailure()
	if len(s.failure.Span) == 0 && s.err == nil {
		s.err = fmt.Errorf("no `message Failure` found under %s", protoDir)
	}
	return s
}

// commentAbove is the first index of the comment lines directly above
// lines[i], or i when there are none.
func commentAbove(lines []string, i int) int {
	j := i
	for j > 0 && strings.HasPrefix(strings.TrimSpace(lines[j-1]), "//") {
		j--
	}
	return j
}

func (s *scanned) scanRoutes(file string) {
	lines := s.lines[file]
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
		first := commentAbove(lines, i)
		at := -1
		for k := first; k < i; k++ {
			if lines[k] == refusesHeader {
				at = k
			}
		}
		if at >= 0 {
			for k := at; k < i; k++ {
				b.span[k+1] = true
			}
			parseRouteBlock(&b, lines, first, at, i)
		}
		s.blocks = append(s.blocks, b)
	}
}

func parseRouteBlock(b *routeBlock, lines []string, first, at, last int) {
	problem := func(k int, format string, args ...any) {
		b.problems = append(b.problems, fmt.Sprintf("%s:%d %s: ", b.file, k+1, b.rpc)+fmt.Sprintf(format, args...))
	}
	if at != first && lines[at-1] != "  //" {
		problem(at, "`Refuses:` is the last paragraph of the rpc's comment, after a blank `//` line")
	}
	for k := at + 1; k < last; k++ {
		l := lines[k]
		if m := routeEntry.FindStringSubmatch(l); m != nil {
			status, _ := strconv.Atoi(m[1])
			b.refuses = append(b.refuses, refusal{Status: status, Code: m[2], Cond: m[3], Line: k + 1})
			continue
		}
		if m := routeCont.FindStringSubmatch(l); m != nil && len(b.refuses) > 0 && b.refuses[len(b.refuses)-1].Cond != "" {
			b.refuses[len(b.refuses)-1].Cond += " " + m[1]
			continue
		}
		problem(k, "line %q is not in the `Refuses:` block's format: `  //   - <status> `<code>`[: <condition>]`, continuations indented four", l)
	}
	if len(b.refuses) == 0 {
		problem(at, "`Refuses:` names no refusal")
	}
	for i := 1; i < len(b.refuses); i++ {
		if !b.refuses[i-1].Less(b.refuses[i]) {
			problem(b.refuses[i].Line-1, "%s follows %s; entries are ordered by status, then code, each once",
				b.refuses[i], b.refuses[i-1])
		}
	}
}

func (s *scanned) scanFailure() {
	for _, file := range s.files {
		if f, ok := protoscan.FailureIn(file, s.lines[file]); ok {
			s.failure = f
			return
		}
	}
}

func TestRefusalRPCsAreTheManifest(t *testing.T) {
	declared := declaredRPCs(t)
	seen := map[string]bool{}
	for _, b := range scan(t).blocks {
		seen[b.rpc] = true
		if !declared[b.rpc] {
			t.Errorf("%s: not an rpc the contract registers", b.where())
		}
	}
	for rpc := range declared {
		if !seen[rpc] {
			t.Errorf("%s: registered, but no .proto text under %s declares it", rpc, protoDir)
		}
	}
}

func TestFailureListsEachRefusalOnce(t *testing.T) {
	f := scan(t).failure
	for _, p := range f.Problems {
		t.Error(p)
	}
	if len(f.Routes) == 0 || len(f.Everyone) == 0 {
		t.Fatalf("%s: Failure holds %d route entries and %d every-route entries; both lists are needed",
			f.File, len(f.Routes), len(f.Everyone))
	}
	seen := map[string]bool{}
	for name, list := range map[string][]refusal{"first": f.Routes, "every-route": f.Everyone} {
		for i, e := range list {
			if seen[e.String()] {
				t.Errorf("%s:%d Failure: %s is listed twice", f.File, e.Line, e)
			}
			seen[e.String()] = true
			if i > 0 && !list[i-1].Less(e) {
				t.Errorf("%s:%d Failure: %s follows %s in the %s list; entries are ordered by status, then code",
					f.File, e.Line, e, list[i-1], name)
			}
		}
	}
	every := map[string]refusal{}
	for _, e := range f.Everyone {
		every[e.Code] = e
	}
	for _, e := range f.Routes {
		if o, ok := every[e.Code]; ok {
			t.Errorf("%s:%d Failure: `%s` is in both lists (also line %d)", f.File, e.Line, e.Code, o.Line)
		}
	}
}

func TestRouteRefusalsParse(t *testing.T) {
	for _, b := range scan(t).blocks {
		for _, p := range b.problems {
			t.Error(p)
		}
	}
}

func TestRouteRefusalsAreFailures(t *testing.T) {
	s := scan(t)
	meaning := map[string]string{}
	every := map[string]bool{}
	for _, e := range s.failure.Routes {
		meaning[e.String()] = e.Cond
	}
	for _, e := range s.failure.Everyone {
		meaning[e.String()] = e.Cond
		every[e.String()] = true
	}
	for _, b := range s.blocks {
		for _, e := range b.refuses {
			m, known := meaning[e.String()]
			switch {
			case !known:
				t.Errorf("%s:%d %s: %s is not an entry of Failure", b.file, e.Line, b.rpc, e)
			case every[e.String()] && e.Cond == "":
				t.Errorf("%s:%d %s: %s is answered by every route; a route names it only with its own condition",
					b.file, e.Line, b.rpc, e)
			case e.Cond != "" && strings.TrimSuffix(e.Cond, ".") == strings.TrimSuffix(m, "."):
				t.Errorf("%s:%d %s: the condition of %s is Failure's meaning; write the bare line", b.file, e.Line, b.rpc, e)
			}
		}
	}
}

func TestEveryFailureIsAnswered(t *testing.T) {
	s := scan(t)
	named := map[string]bool{}
	for _, b := range s.blocks {
		for _, e := range b.refuses {
			named[e.String()] = true
		}
	}
	for _, e := range s.failure.Routes {
		if !named[e.String()] {
			t.Errorf("%s:%d Failure: %s is named by no route", s.failure.File, e.Line, e)
		}
	}
}

func TestRefusalsLiveOnRoutes(t *testing.T) {
	s := scan(t)
	inBlock := map[string]map[int]bool{}
	for _, b := range s.blocks {
		if inBlock[b.file] == nil {
			inBlock[b.file] = map[int]bool{}
		}
		for n := range b.span {
			inBlock[b.file][n] = true
		}
	}
	for _, file := range s.files {
		for i, l := range s.lines[file] {
			n := i + 1
			if !strings.HasPrefix(strings.TrimSpace(l), "//") || inBlock[file][n] || (file == s.failure.File && s.failure.Span[n]) {
				continue
			}
			if refusalProse.MatchString(l) {
				t.Errorf("%s:%d: a refusal's status and code belong in the route's `Refuses:` block or in Failure: %q", file, n, strings.TrimSpace(l))
			}
		}
	}
}
