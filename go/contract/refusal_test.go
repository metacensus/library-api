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
)

// The compiled descriptors carry no comments, so these tests read the .proto
// text under protoDir: a route's `Refuses:` block, and `Failure`'s two lists.

type refusal struct {
	status int
	code   string
	cond   string // the condition or meaning, continuations joined; empty for a bare entry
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
	// problems are the block's malformed lines, each naming file, line and rpc.
	problems []string
}

func (b routeBlock) where() string { return fmt.Sprintf("%s:%d %s", b.file, b.line, b.rpc) }

// failureLists is `Failure`'s comment: the codes a route names, and the codes
// every route can answer.
type failureLists struct {
	file     string
	routes   []refusal
	everyone []refusal
	span     map[int]bool // 1-based lines of the whole comment
	problems []string
}

// scanned is every .proto file read once.
type scanned struct {
	files   []string
	lines   map[string][]string
	blocks  []routeBlock
	failure failureLists
	err     error
}

const (
	refusesHeader = "  // Refuses:"
	everyRouteTop = "// Every route can also answer these"
)

var (
	serviceDecl  = regexp.MustCompile(`^service (\w+) \{`)
	rpcDecl      = regexp.MustCompile(`^  rpc (\w+)\(`)
	routeEntry   = regexp.MustCompile("^  //   - ([1-5]\\d\\d) `([a-z][a-z0-9_]*)`(?:: (.+))?$")
	routeCont    = regexp.MustCompile(`^  //     (\S.*)$`)
	failureEntry = regexp.MustCompile("^//   - ([1-5]\\d\\d) `([a-z][a-z0-9_]*)`: (.+)$")
	failureCont  = regexp.MustCompile(`^//     (\S.*)$`)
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
	if len(s.failure.span) == 0 && s.err == nil {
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
			b.refuses = append(b.refuses, refusal{status: status, code: m[2], cond: m[3], line: k + 1})
			continue
		}
		if m := routeCont.FindStringSubmatch(l); m != nil && len(b.refuses) > 0 && b.refuses[len(b.refuses)-1].cond != "" {
			b.refuses[len(b.refuses)-1].cond += " " + m[1]
			continue
		}
		problem(k, "line %q is not in the `Refuses:` block's format: `  //   - <status> `<code>`[: <condition>]`, continuations indented four", l)
	}
	if len(b.refuses) == 0 {
		problem(at, "`Refuses:` names no refusal")
	}
	for i := 1; i < len(b.refuses); i++ {
		if !b.refuses[i-1].less(b.refuses[i]) {
			problem(b.refuses[i].line-1, "%s follows %s; entries are ordered by status, then code, each once",
				b.refuses[i], b.refuses[i-1])
		}
	}
}

func (s *scanned) scanFailure() {
	for _, file := range s.files {
		lines := s.lines[file]
		for i, l := range lines {
			if !strings.HasPrefix(l, "message Failure {") {
				continue
			}
			f := &s.failure
			*f = failureLists{file: file, span: map[int]bool{}}
			second := false
			var last *refusal
			for k := commentAbove(lines, i); k < i; k++ {
				f.span[k+1] = true
				l := lines[k]
				if strings.HasPrefix(l, everyRouteTop) {
					second = true
					last = nil
					continue
				}
				if m := failureEntry.FindStringSubmatch(l); m != nil {
					status, _ := strconv.Atoi(m[1])
					e := refusal{status: status, code: m[2], cond: m[3], line: k + 1}
					if second {
						f.everyone = append(f.everyone, e)
						last = &f.everyone[len(f.everyone)-1]
					} else {
						f.routes = append(f.routes, e)
						last = &f.routes[len(f.routes)-1]
					}
					continue
				}
				if m := failureCont.FindStringSubmatch(l); m != nil && last != nil {
					last.cond += " " + m[1]
					continue
				}
				if strings.HasPrefix(l, "//   - ") {
					f.problems = append(f.problems, fmt.Sprintf("%s:%d Failure: entry %q is not `- <status> `<code>`: <meaning>`", file, k+1, l))
				}
			}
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
	for _, p := range f.problems {
		t.Error(p)
	}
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
	for _, e := range s.failure.routes {
		meaning[e.String()] = e.cond
	}
	for _, e := range s.failure.everyone {
		meaning[e.String()] = e.cond
		every[e.String()] = true
	}
	for _, b := range s.blocks {
		for _, e := range b.refuses {
			m, known := meaning[e.String()]
			switch {
			case !known:
				t.Errorf("%s:%d %s: %s is not an entry of Failure", b.file, e.line, b.rpc, e)
			case every[e.String()] && e.cond == "":
				t.Errorf("%s:%d %s: %s is answered by every route; a route names it only with its own condition",
					b.file, e.line, b.rpc, e)
			case e.cond != "" && strings.TrimSuffix(e.cond, ".") == strings.TrimSuffix(m, "."):
				t.Errorf("%s:%d %s: the condition of %s is Failure's meaning; write the bare line", b.file, e.line, b.rpc, e)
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
	for _, e := range s.failure.routes {
		if !named[e.String()] {
			t.Errorf("%s:%d Failure: %s is named by no route", s.failure.file, e.line, e)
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
			if !strings.HasPrefix(strings.TrimSpace(l), "//") || inBlock[file][n] || (file == s.failure.file && s.failure.span[n]) {
				continue
			}
			if refusalProse.MatchString(l) {
				t.Errorf("%s:%d: a refusal's status and code belong in the route's `Refuses:` block or in Failure: %q", file, n, strings.TrimSpace(l))
			}
		}
	}
}
