package protoscan

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Refusal is one entry of a refusal list: a status, a code, and the meaning or
// condition after it, continuation lines joined.
type Refusal struct {
	Status int
	Code   string
	Cond   string // empty for a bare entry
	Line   int    // 1-based
}

func (r Refusal) String() string { return fmt.Sprintf("%d `%s`", r.Status, r.Code) }

// Less orders refusals by status, then code.
func (r Refusal) Less(o Refusal) bool {
	if r.Status != o.Status {
		return r.Status < o.Status
	}
	return r.Code < o.Code
}

// Failure is `message Failure`'s comment: the refusals a route names, and the
// ones every route can answer.
type Failure struct {
	File     string
	Routes   []Refusal
	Everyone []Refusal
	Span     map[int]bool // 1-based lines of the whole comment
	Problems []string     // entries not in the list's format, each naming file and line
}

// EveryRouteTop opens the comment's second list.
const EveryRouteTop = "// Every route can also answer these"

var (
	failureEntry = regexp.MustCompile("^//   - ([1-5]\\d\\d) `([a-z][a-z0-9_]*)`: (.+)$")
	failureCont  = regexp.MustCompile(`^//     (\S.*)$`)
)

// FailureIn reads `message Failure`'s comment from one file's lines, and
// reports whether the file declares it.
func FailureIn(file string, lines []string) (Failure, bool) {
	for i, l := range lines {
		if !strings.HasPrefix(l, "message Failure {") {
			continue
		}
		f := Failure{File: file, Span: map[int]bool{}}
		second := false
		var last *Refusal
		first := i
		for first > 0 && strings.HasPrefix(strings.TrimSpace(lines[first-1]), "//") {
			first--
		}
		for k := first; k < i; k++ {
			f.Span[k+1] = true
			l := lines[k]
			if strings.HasPrefix(l, EveryRouteTop) {
				second = true
				last = nil
				continue
			}
			if m := failureEntry.FindStringSubmatch(l); m != nil {
				status, _ := strconv.Atoi(m[1])
				e := Refusal{Status: status, Code: m[2], Cond: m[3], Line: k + 1}
				if second {
					f.Everyone = append(f.Everyone, e)
					last = &f.Everyone[len(f.Everyone)-1]
				} else {
					f.Routes = append(f.Routes, e)
					last = &f.Routes[len(f.Routes)-1]
				}
				continue
			}
			if m := failureCont.FindStringSubmatch(l); m != nil && last != nil {
				last.Cond += " " + m[1]
				continue
			}
			if strings.HasPrefix(l, "//   - ") {
				f.Problems = append(f.Problems, fmt.Sprintf("%s:%d Failure: entry %q is not `- <status> `<code>`: <meaning>`", file, k+1, l))
			}
		}
		return f, true
	}
	return Failure{}, false
}

// ReadFailure finds `message Failure` under root and reads its comment.
func ReadFailure(root string) (Failure, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".proto") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return Failure{}, err
	}
	sort.Strings(files)
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			return Failure{}, err
		}
		if f, ok := FailureIn(file, strings.Split(string(b), "\n")); ok {
			return f, nil
		}
	}
	return Failure{}, fmt.Errorf("no `message Failure` found under %s", root)
}
