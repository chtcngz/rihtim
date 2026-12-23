package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestWaitingContainer(t *testing.T) {
	got := scripted(t, answers{
		"POST /containers/create":   {201, `{"Id":"c1"}`},
		"POST /containers/c1/start": {204, ""},
		"GET /containers/c1/json":   {200, `{"Id":"c1","State":{"Running":true}}`},
	})
	res, err := RunContainer(context.Background(), RunSpec{Image: "app:1", Name: "dbg", Debug: true,
		Command: "serve", Entrypoint: "/app", Restart: "always", Env: []string{"A=1"}, Ports: []string{"8080:80"}})
	if err != nil || res.ID != "c1" {
		t.Fatalf("%+v %v", res, err)
	}
	b := (*got)[0].body
	if !reflect.DeepEqual(b["Entrypoint"], []any{"/bin/sh"}) || !strings.Contains(fmt.Sprint(b["Cmd"]), "sleep") || b["OpenStdin"] != true || b["StopSignal"] != "SIGKILL" {
		t.Errorf("not waiting: %v", b)
	}
	if fmt.Sprint(b["Healthcheck"]) != "map[Test:[NONE]]" || fmt.Sprint(b["Labels"]) != "map[com.rihtim.debug:image]" || fmt.Sprint(b["Env"]) != "[A=1]" {
		t.Errorf("settings: %v", b)
	}
	if policy := b["HostConfig"].(map[string]any)["RestartPolicy"]; fmt.Sprint(policy) != "map[Name:no]" {
		t.Errorf("restart: %v", policy)
	}
}

// One that ends at once is removed and said so; an error that is not about the shell is not hidden
// behind a second try.
func TestWaitingContainerThatFails(t *testing.T) {
	got := scripted(t, answers{
		"POST /containers/create":   {201, `{"Id":"c1"}`},
		"POST /containers/c1/start": {204, ""},
		"GET /containers/c1/json":   {200, `{"Id":"c1","State":{"Running":false}}`},
		"DELETE /containers/c1":     {204, ""},
	})
	if _, err := RunContainer(context.Background(), RunSpec{Image: "app:1", Debug: true}); err == nil || !strings.Contains(err.Error(), "does not stay up") {
		t.Errorf("err = %v", err)
	}
	if last := (*got)[len(*got)-1]; last.method != "DELETE" {
		t.Errorf("left behind: %v", last)
	}
	got = scripted(t, answers{
		"POST /containers/create":   {201, `{"Id":"c1"}`},
		"POST /containers/c1/start": {500, `{"message":"port is already allocated"}`},
		"DELETE /containers/c1":     {204, ""},
	})
	if _, err := RunContainer(context.Background(), RunSpec{Image: "app:1", Debug: true}); err == nil || !strings.Contains(err.Error(), "allocated") || len(*got) != 3 {
		t.Errorf("err = %v after %d", err, len(*got))
	}
}

// The script waits with no program of the image's at all.
func TestWaitScriptNeedsOnlyTheShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	c := exec.Command(sh, "-c", waitScript)
	c.Env = []string{"PATH=/nowhere"}
	in, _ := c.StdinPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		t.Fatalf("ended: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	in.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		c.Process.Kill()
		t.Fatal("still there without an input")
	}
}

func TestRetarTools(t *testing.T) {
	var src, dst bytes.Buffer
	w := tar.NewWriter(&src)
	for _, h := range []tar.Header{
		{Typeflag: tar.TypeDir, Name: "bin/", Mode: 0o755},
		{Typeflag: tar.TypeReg, Name: "bin/[", Mode: 0o755, Size: 4},
		{Typeflag: tar.TypeLink, Name: "bin/sh", Linkname: "bin/["},
		{Typeflag: tar.TypeSymlink, Name: "bin/ls", Linkname: "/bin/["},
		{Typeflag: tar.TypeReg, Name: "../etc/passwd", Size: 4},
	} {
		w.WriteHeader(&h)
		if h.Size > 0 {
			io.WriteString(w, "body")
		}
	}
	w.Close()
	if err := retarTools(&dst, &src); err != nil {
		t.Fatal(err)
	}
	var got []string
	for r := tar.NewReader(&dst); ; {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, h.Name+">"+h.Linkname)
	}
	want := []string{".rihtim/>", ".rihtim/bin/>", ".rihtim/bin/[>", ".rihtim/bin/sh>.rihtim/bin/[", ".rihtim/bin/ls>["}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

// A terminal opens in an image with a shell and in one with nothing but its program.
func TestE2EDebugAnyImage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c, err := engineClient(ctx)
	if err != nil || c.DoJSON(ctx, "GET", "/info", nil, nil) != nil {
		t.Skip("no Docker engine")
	}
	for image, label := range map[string]string{"alpine:3.20": debugOwn, "hello-world:latest": debugTools} {
		if !c.ImageExists(ctx, image) {
			if err := c.ImagePull(ctx, image, nil); err != nil {
				t.Fatal(err)
			}
		}
		name := fmt.Sprintf("rihtim-e2e-wait-%d", time.Now().UnixNano())
		t.Cleanup(func() { exec.Command("docker", "rm", "-f", "-v", name).Run() })
		made, err := RunContainer(ctx, RunSpec{Image: image, Name: name, Debug: true})
		if err != nil {
			t.Fatalf("%s: %v", image, err)
		}
		if d, err := c.ContainerDetailsAPI(ctx, made.ID); err != nil || !d.Running || d.Labels[DebugLabel] != label {
			t.Errorf("%s: %+v %v", image, d.Labels, err)
		}
		s, err := Exec(ctx, name, ExecOptions{Shell: "auto", Cols: 80, Rows: 24})
		if err != nil {
			t.Fatalf("%s: %v", image, err)
		}
		io.WriteString(s, "ls / >/dev/null && echo here-$((40+2)); exit\n")
		out := make(chan string, 1)
		go func() { b, _ := io.ReadAll(s); out <- string(b) }()
		select {
		case text := <-out:
			if !strings.Contains(text, "here-42") {
				t.Errorf("%s said %q", image, text)
			}
		case <-time.After(20 * time.Second):
			t.Errorf("%s: the shell does not answer", image)
		}
		s.Close()
	}
}
