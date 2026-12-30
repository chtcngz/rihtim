package ownengine

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFacts(t *testing.T) {
	good := Facts{Hypervisor: true, Root: true, WSL: "2.6.1.0", Admin: true}
	for name, c := range map[string]struct {
		do   func(*Facts)
		want string // ! for one that stops the setup
	}{
		"Hyper-V runs":                                  {func(*Facts) {}, ""},
		"virtualization on, not used yet":               {func(f *Facts) { f.Hypervisor, f.Root, f.Firmware = false, false, true }, ""},
		"virtualization off":                            {func(f *Facts) { f.Hypervisor, f.Root = false, false }, "!virtualization"},
		"a virtual machine without virtualization":      {func(f *Facts) { f.Root = false }, "!nested"},
		"a virtual machine that is given it":            {func(f *Facts) { f.Root, f.Firmware = false, true }, ""},
		"WSL forbidden, and nobody asked for passwords": {func(f *Facts) { f.WSLForbidden, f.Admin, f.WSL = true, false, "" }, "!wsl-policy"},
		"no administrator, but WSL is there":            {func(f *Facts) { f.Admin, f.Denied = false, true }, ""},
		"no administrator, no WSL":                      {func(f *Facts) { f.Admin, f.WSL = false, "" }, "asks-admin"},
		"no administrator, an old WSL":                  {func(f *Facts) { f.Admin, f.WSL = false, "2.0.9.0" }, "asks-admin"},
		"no administrator, who is never asked":          {func(f *Facts) { f.Admin, f.Denied, f.WSL = false, true, "" }, "!no-admin"},
		"an administrator, no WSL":                      {func(f *Facts) { f.Denied, f.WSL = true, "" }, ""},
		"two at once":                                   {func(f *Facts) { f.Root, f.WSLForbidden = false, true }, "!nested !wsl-policy"},
	} {
		f := good
		c.do(&f)
		var got []string
		for _, x := range f.found() {
			mark := ""
			if x.Stops {
				mark = "!"
			}
			if x.Anyway != x.Stops || x.Text == "" {
				t.Errorf("%s: %+v", name, x)
			}
			got = append(got, mark+x.Code)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Nothing is installed, downloaded or asked for where something is in the way.
func TestSetupStopsBeforeAnythingIsInstalled(t *testing.T) {
	for code, do := range map[string]func(*bench){
		NoVirtualization: func(b *bench) { b.pc.facts.Hypervisor, b.pc.facts.Root = false, false },
		WSLForbidden:     func(b *bench) { b.pc.facts.WSLForbidden = true },
		Blocked:          func(b *bench) { b.pc.blocked = &Problem{Code: Blocked, Text: "x"} },
		NoNetwork:        func(b *bench) { b.shut = http.StatusForbidden },
	} {
		b := newBench(t)
		do(b)
		problem(t, b.Run(t.Context()), code)
		if left, _ := os.ReadDir(b.Dir); len(b.pc.calls) != 0 || b.asked != 0 || len(left) != 0 {
			t.Error(code, b.pc.calls, b.asked, left)
		}
		if got := b.states(); !strings.HasPrefix(got, "computer:failed wsl:todo") {
			t.Error(code, got)
		}
		b.Anyway = true
		if err := b.Run(t.Context()); (err == nil) != (code != NoNetwork) {
			t.Error(code, "anyway:", err)
		}
	}
}

func TestAnywayIsNotForWhatIsCertain(t *testing.T) {
	b := newBench(t)
	b.Anyway, b.pc.build = true, 17763
	problem(t, b.Run(t.Context()), OldWindows)
}

func TestReach(t *testing.T) {
	b := newBench(t)
	b.shut = http.StatusMethodNotAllowed // a proxy that knows no HEAD
	if err := b.reach(t.Context()); err != nil || b.heads != 1 {
		t.Error(err, b.heads, "one question for each place")
	}
	composeFile.URL = "http://127.0.0.1:1/compose"
	var p *Problem
	if err := b.reach(t.Context()); !errors.As(err, &p) || p.Code != NoNetwork || len(p.Rows) != 1 || !strings.HasPrefix(p.Rows[0], "127.0.0.1:1: ") {
		t.Errorf("%+v", p)
	}
	// What is here already needs no network.
	b.shut = http.StatusForbidden
	if err := os.MkdirAll(b.cache(), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []File{rootFile, engineFile, cliFile, composeFile, buildxFile} {
		if err := os.WriteFile(filepath.Join(b.cache(), f.Name), b.served[f.Name], 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.reach(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestLook(t *testing.T) {
	b := newBench(t)
	b.pc.free, b.pc.facts.WSLForbidden = 1<<30, true
	list, err := b.look()
	if err != nil || !slices.EqualFunc(list, []string{DiskFull, WSLForbidden}, func(f Found, code string) bool { return f.Code == code }) || list[0].Anyway || !list[1].Anyway {
		t.Error(list, err)
	}
	b.pc.arch = "arm64"
	if list, _ = b.look(); len(list) != 1 || list[0].Code != OtherArch {
		t.Error(list)
	}
}
