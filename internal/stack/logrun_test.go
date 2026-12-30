package stack

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const day = "2026-12-30T10:00:"

func marked(t *testing.T, from string, ends []runEnd, chunks ...string) (string, string) {
	t.Helper()
	var out bytes.Buffer
	w := &startMarker{out: &out, ends: ends, last: from, skip: from, ready: make(chan struct{})}
	close(w.ready)
	for _, c := range chunks {
		if n, err := w.Write([]byte(c)); n != len(c) || err != nil {
			t.Fatal(n, err)
		}
	}
	w.close()
	return strings.ReplaceAll(out.String(), day, ""), strings.TrimPrefix(w.last, day)
}

func TestStartMarker(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339Nano, day+s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	line := func(sec, text string) string { return day + sec + ".000000000Z " + text + "\n" }
	log := line("01", "one") + line("02", "ERROR boom") + line("04", "one") + line("05", "ERROR boom")
	ends := func() []runEnd {
		return []runEnd{{at("00Z"), "9"}, {at("03Z"), "1"}, {at("03.5Z"), ""}, {at("06Z"), "1"}}
	}
	mark := StartMark + " 1\n"
	whole := "01.000000000Z one\n02.000000000Z ERROR boom\n" + mark + "04.000000000Z one\n05.000000000Z ERROR boom\n"
	cases := []struct {
		name, from string
		ends       []runEnd
		chunks     []string
		want       string
	}{
		{"one mark for a stop and its start, none before the first line", "", ends(), []string{log}, whole},
		{"lines cut anywhere", "", ends(), []string{log[:40], log[40:41], log[41:90], log[90:]}, whole},
		{"no ends known", "", nil, []string{log}, strings.ReplaceAll(whole, mark, "")},
		{"on from the last line read", day + "02.000000000Z", ends(), []string{log}, whole[strings.Index(whole, mark):]},
		{"nothing new", day + "05.000000000Z", ends(), []string{log}, ""},
		{"a last line with no end, and one Docker did not stamp", "", nil, []string{"warning: x\n", line("01", "one")[:len(line("01", "one"))-1]}, "warning: x\n01.000000000Z one\n"},
	}
	for _, tc := range cases {
		got, last := marked(t, tc.from, tc.ends, tc.chunks...)
		if got != tc.want {
			t.Errorf("%s:\n%q\nwant\n%q", tc.name, got, tc.want)
		}
		if tc.chunks[0] == log && last != "05.000000000Z" {
			t.Errorf("%s: last %q", tc.name, last)
		}
	}
}

func TestRunEnds(t *testing.T) {
	got := runEnds("2026-12-30T10:00:05.5Z", "1798624803000000000 1\nnot a time\n\n1798624801000000000 137\n")
	var codes []string
	for _, e := range got {
		codes = append(codes, e.at.UTC().Format("05.0")+" "+e.code)
	}
	if want := []string{"01.0 137", "03.0 1", "05.5 "}; !reflect.DeepEqual(codes, want) {
		t.Errorf("%q, want %q", codes, want)
	}
	if got := runEnds("0001-01-01T00:00:00Z", ""); got != nil {
		t.Errorf("never started: %v", got)
	}
}

// A container that fails at each start: its log is read on from run to run, no line twice or lost.
func TestE2EFollowLogOverRestarts(t *testing.T) {
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("no Docker engine")
	}
	project := fmt.Sprintf("rihtim-crash-%d", time.Now().UnixNano())
	dir := t.TempDir()
	e2eWrite(t, dir, "main.go", "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"time\"\n)\n\nfunc main() {\n\tfmt.Println(\"INFO starting\")\n\ttime.Sleep(300 * time.Millisecond)\n\tfmt.Println(\"ERROR it failed\")\n\tos.Exit(3)\n}\n")
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "crash"), filepath.Join(dir, "main.go"))
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+e2eDocker(t, "version", "-f", "{{.Server.Arch}}"))
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	e2eWrite(t, dir, "Dockerfile", "FROM scratch\nCOPY crash /crash\nENTRYPOINT [\"/crash\"]\n")
	image := project + ":test"
	t.Cleanup(func() {
		exec.Command("docker", "rm", "-f", project).Run()
		exec.Command("docker", "rmi", "-f", image).Run()
	})
	e2eDocker(t, "build", "-q", "-t", image, dir)
	root := t.TempDir()
	e2eWrite(t, root, "docker-compose.yml", "services:\n  web:\n    image: "+image+"\n")
	e2eWrite(t, root, "rihtim.yaml", "project: "+project+"\ncompose:\n  files: [docker-compose.yml]\ngateway:\n  kind: none\n")
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	create := func() {
		e2eDocker(t, "run", "-d", "--name", project, "--restart", "always", "--label", "com.docker.compose.project="+project,
			"--label", "com.docker.compose.service=web", image)
	}
	create()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var out bytes.Buffer
	var place LogPlace
	waited := 0
	for strings.Count(out.String(), "ERROR it failed") < 5 && ctx.Err() == nil {
		if place.Container != "" {
			if next := s.LogNext(ctx, place); next == LogWaits {
				waited++
				time.Sleep(100 * time.Millisecond)
				continue
			} else if next != LogGoesOn {
				t.Fatalf("next: %v", next)
			}
		}
		if place, err = s.FollowLog(ctx, &out, "web", 1000, place); err != nil {
			t.Fatal(err)
		}
	}
	// The exit code is there when Docker told it in time; on a busy machine a mark may come without.
	var got []string
	codes := strings.Count(out.String(), StartMark+" 3\n")
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if !strings.HasPrefix(l, StartMark) {
			_, l, _ = strings.Cut(l, " ")
		} else if l == StartMark+" 3" {
			l = StartMark
		}
		got = append(got, l)
	}
	want := []string{"INFO starting", "ERROR it failed"}
	for len(want) < len(got) {
		want = append(want, StartMark, "INFO starting", "ERROR it failed")
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s", strings.Join(got, "\n"))
	}
	if codes == 0 {
		t.Error("no mark has the exit code")
	}
	if waited == 0 {
		t.Error("Docker waits longer before each start: that was never seen")
	}

	e2eDocker(t, "rm", "-f", project)
	if next := s.LogNext(ctx, place); next != LogIsNew {
		t.Errorf("a container that is gone: %v", next)
	}
}
