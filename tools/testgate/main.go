// testgate is the test gate of pull requests (.github/workflows/test-gate.yml, CLAUDE.md):
//
//	testgate changes  [-base REF] [-head REF]       code changed, so must its tests
//	testgate coverage -base FILE -head FILE [-tolerance PCT]   total Go coverage must not drop
//
// It exits 1 when the gate fails, with the reason on stderr, and 2 on a usage or I/O error.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: testgate changes|coverage [flags]")
		return 2
	}
	switch args[0] {
	case "changes":
		fs := flag.NewFlagSet("changes", flag.ContinueOnError)
		fs.SetOutput(stderr)
		base := fs.String("base", "origin/main", "base revision")
		head := fs.String("head", "HEAD", "head revision")
		if fs.Parse(args[1:]) != nil {
			return 2
		}
		out, err := exec.Command("git", "diff", "--name-only", "--diff-filter=ACMR", *base+"..."+*head).Output()
		if err != nil {
			fmt.Fprintf(stderr, "git diff %s...%s: %v\n", *base, *head, err)
			return 2
		}
		return report(CheckChanges(strings.Fields(string(out))), stdout, stderr)
	case "coverage":
		fs := flag.NewFlagSet("coverage", flag.ContinueOnError)
		fs.SetOutput(stderr)
		base := fs.String("base", "", "cover profile of the base")
		head := fs.String("head", "", "cover profile of the head")
		tolerance := fs.Float64("tolerance", 0.1, "drop allowed, in percentage points")
		if fs.Parse(args[1:]) != nil || *base == "" || *head == "" {
			fmt.Fprintln(stderr, "usage: testgate coverage -base FILE -head FILE [-tolerance PCT]")
			return 2
		}
		b, err := profileFile(*base)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		h, err := profileFile(*head)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		return report(CheckCoverage(b, h, *tolerance), stdout, stderr)
	}
	fmt.Fprintf(stderr, "unknown command %q\n", args[0])
	return 2
}

// Result is a gate's verdict: Problems empty when it passes; Notes what it saw, either way.
type Result struct {
	Notes    []string
	Problems []string
}

func report(r Result, stdout, stderr io.Writer) int {
	for _, n := range r.Notes {
		fmt.Fprintln(stdout, n)
	}
	if len(r.Problems) == 0 {
		fmt.Fprintln(stdout, "OK")
		return 0
	}
	for _, p := range r.Problems {
		fmt.Fprintln(stderr, "FAIL: "+p)
	}
	return 1
}

// Kind is what a changed file is to the gate.
type Kind int

const (
	Other Kind = iota
	GoCode
	GoTest
	FrontendCode
	FrontendTest
)

const frontendDir = "cmd/rihtim-desktop/frontend/"

// Classify tells which kind of file a repository path is. Go code under tools/ (this gate among
// them) and examples/ counts too; generated Go files and testdata do not count as code.
func Classify(p string) Kind {
	switch {
	case strings.HasSuffix(p, "_test.go"):
		return GoTest
	case strings.Contains("/"+p, "/testdata/"):
		return GoTest
	case strings.HasSuffix(p, ".go"):
		if strings.HasSuffix(p, "_gen.go") || strings.HasSuffix(p, ".pb.go") {
			return Other
		}
		return GoCode
	case strings.HasSuffix(p, ".test.cjs") || strings.HasSuffix(p, ".test.js") || strings.HasSuffix(p, ".test.mjs"):
		return FrontendTest
	case strings.HasPrefix(p, frontendDir) && path.Ext(p) == ".js":
		return FrontendCode
	}
	return Other
}

// CheckChanges fails when Go code changed with no Go test changed, or frontend code with no
// frontend test changed.
func CheckChanges(files []string) Result {
	count := map[Kind][]string{}
	for _, f := range files {
		k := Classify(f)
		count[k] = append(count[k], f)
	}
	var r Result
	r.Notes = append(r.Notes, fmt.Sprintf("changed: %d Go code, %d Go test, %d frontend code, %d frontend test, %d other",
		len(count[GoCode]), len(count[GoTest]), len(count[FrontendCode]), len(count[FrontendTest]), len(count[Other])))
	if len(count[GoCode]) > 0 && len(count[GoTest]) == 0 {
		r.Problems = append(r.Problems, "Go code changed with no *_test.go changed: "+strings.Join(count[GoCode], ", "))
	}
	if len(count[FrontendCode]) > 0 && len(count[FrontendTest]) == 0 {
		r.Problems = append(r.Problems, "frontend code changed with no cmd/rihtim-desktop/tests/*.test.cjs changed: "+strings.Join(count[FrontendCode], ", "))
	}
	return r
}

// Profile is a Go cover profile's total: statements, and of them those covered.
type Profile struct {
	Statements, Covered int
}

// Percent is the coverage in percent; 0 of no statements.
func (p Profile) Percent() float64 {
	if p.Statements == 0 {
		return 0
	}
	return 100 * float64(p.Covered) / float64(p.Statements)
}

// ParseProfile reads a cover profile (go test -coverprofile). A block listed more than once (one
// package's tests covering another's code, with -coverpkg) counts once, covered if any says so.
func ParseProfile(r io.Reader) (Profile, error) {
	type block struct {
		stmts   int
		covered bool
	}
	blocks := map[string]*block{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "mode:") {
			continue
		}
		// name.go:line.col,line.col numStmts count
		fields := strings.Fields(text)
		if len(fields) != 3 {
			return Profile{}, fmt.Errorf("cover profile line %d: %q", line, text)
		}
		stmts, err1 := strconv.Atoi(fields[1])
		count, err2 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil {
			return Profile{}, fmt.Errorf("cover profile line %d: %q", line, text)
		}
		b := blocks[fields[0]]
		if b == nil {
			b = &block{stmts: stmts}
			blocks[fields[0]] = b
		}
		b.covered = b.covered || count > 0
	}
	if err := sc.Err(); err != nil {
		return Profile{}, err
	}
	var p Profile
	for _, b := range blocks {
		p.Statements += b.stmts
		if b.covered {
			p.Covered += b.stmts
		}
	}
	return p, nil
}

func profileFile(name string) (Profile, error) {
	f, err := os.Open(name)
	if err != nil {
		return Profile{}, err
	}
	defer f.Close()
	p, err := ParseProfile(f)
	if err != nil {
		return Profile{}, fmt.Errorf("%s: %w", name, err)
	}
	return p, nil
}

// CheckCoverage fails when the head's total coverage is more than tolerance points below the base's.
func CheckCoverage(base, head Profile, tolerance float64) Result {
	b, h := base.Percent(), head.Percent()
	r := Result{Notes: []string{fmt.Sprintf("coverage: base %.2f%% (%d/%d), head %.2f%% (%d/%d), change %+.2f points",
		b, base.Covered, base.Statements, h, head.Covered, head.Statements, h-b)}}
	if h < b-tolerance {
		r.Problems = append(r.Problems, fmt.Sprintf("total Go coverage dropped from %.2f%% to %.2f%% (more than %.2f points)", b, h, tolerance))
	}
	return r
}
