package docker

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// What is made by hand, on a real engine: a container run from the form, seen into from outside, a
// volume browsed, a network joined and left, an image named, saved and loaded.
func TestE2EHandmade(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c, err := engineClient(ctx)
	if err != nil || c.DoJSON(ctx, "GET", "/info", nil, nil) != nil {
		t.Skip("no Docker engine")
	}
	const image = "alpine:3.20"
	if ok, err := HasImage(ctx, image); err != nil {
		t.Fatal(err)
	} else if !ok {
		if err := c.ImagePull(ctx, image, nil); err != nil {
			t.Fatal(err)
		}
	}
	name := fmt.Sprintf("rihtim-e2e-%d", time.Now().UnixNano())
	tag := name + ":1"
	t.Cleanup(func() {
		exec.Command("docker", "rm", "-f", "-v", name).Run()
		exec.Command("docker", "network", "rm", name).Run()
		exec.Command("docker", "volume", "rm", "-f", name).Run()
		exec.Command("docker", "rmi", tag).Run()
	})
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	must("volume", CreateVolume(ctx, name))
	must("network", CreateNetwork(ctx, NetworkSpec{Name: name}))
	res, err := RunContainer(ctx, RunSpec{
		Image: image, Name: name, Command: `sh -c "echo hi > /data/hello.txt; echo x > /made; exec sleep 600"`,
		Env: []string{"WHO=me you"}, Mounts: []string{name + ":/data", "/anon"}, Restart: "unless-stopped", MemoryMB: 64, CPUs: 0.5,
	})
	must("run", err)

	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(200 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no %s", what)
			}
		}
	}
	until("sleep among its processes", func() bool {
		p, err := Top(ctx, res.ID)
		return err == nil && len(p.Rows) == 1 && strings.Contains(strings.Join(p.Rows[0], " "), "sleep 600")
	})
	ch, err := ContainerChanges(ctx, res.ID)
	must("changes", err)
	if !slices.Contains(ch.List, FileChange{"/made", "added"}) {
		t.Errorf("changes %+v", ch)
	}

	must("connect", ConnectNetwork(ctx, name, res.ID, []string{"friend"}))
	d, err := c.ContainerDetailsAPI(ctx, res.ID)
	must("details", err)
	if !slices.Contains(d.Networks[name].Aliases, "friend") || d.Env["WHO"] != "me you" {
		t.Errorf("details %+v", d)
	}
	must("disconnect", DisconnectNetwork(ctx, name, res.ID))

	// A shell beside it sees its processes and its files.
	dbg, err := StartDebug(ctx, res.ID)
	must("debug", err)
	out, err := exec.Command("docker", "exec", dbg, "sh", "-c", "cat /proc/1/root/made; ps").CombinedOutput()
	if err != nil || !strings.HasPrefix(string(out), "x\n") || !strings.Contains(string(out), "sleep 600") {
		t.Errorf("from the debug helper: %v %s", err, out)
	}
	list, err := Containers(ctx)
	must("list", err)
	for _, x := range list {
		if x.ID == dbg {
			t.Error("the helper is in the list")
		}
	}
	must("end debug", RemoveTool(ctx, dbg))

	// A volume's files; one without a name outlives its helper.
	volumes := []string{name}
	raw, err := exec.Command("docker", "inspect", "-f", `{{range .Mounts}}{{if eq .Destination "/anon"}}{{.Name}}{{end}}{{end}}`, name).Output()
	must("anonymous volume", err)
	volumes = append(volumes, strings.TrimSpace(string(raw)))
	for _, v := range volumes {
		h, err := OpenVolume(ctx, v)
		must("open "+v, err)
		info, err := ContainerFS(ctx, h)
		must("files", err)
		dir, err := ListDir(ctx, h, info.WorkDir)
		must("list", err)
		if v == name && (len(dir.Entries) != 1 || dir.Entries[0].Name != "hello.txt") {
			t.Errorf("the volume's files: %+v", dir)
		}
		must("close", RemoveTool(ctx, h))
		if !VolumeExists(ctx, v) {
			t.Errorf("%s went with its helper", v)
		}
	}

	must("tag", TagImage(ctx, image, tag))
	layers, err := ImageHistory(ctx, tag)
	if err != nil || len(layers) == 0 {
		t.Errorf("history %+v %v", layers, err)
	}
	file := filepath.Join(t.TempDir(), "a.tar")
	must("save", SaveImages(ctx, []string{tag}, file, Plain, nil))
	must("untag", RemoveImage(ctx, tag, false))
	if ok, _ := HasImage(ctx, tag); ok {
		t.Fatal("the tag is still there")
	}
	names, err := LoadImages(ctx, file, nil)
	must("load", err)
	if ok, _ := HasImage(ctx, tag); !ok {
		t.Errorf("loaded %v", names)
	}
}

// The shell of a debug session starts in the target's own files.
func TestE2EDebugShell(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := engineClient(ctx)
	if err != nil || c.DoJSON(ctx, "GET", "/info", nil, nil) != nil {
		t.Skip("no Docker engine")
	}
	name := fmt.Sprintf("rihtim-e2e-shell-%d", time.Now().UnixNano())
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", name).Run() })
	if out, err := exec.Command("docker", "run", "-d", "--name", name, "alpine:3.20", "sh", "-c", "echo mine > /only-here; exec sleep 600").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	h, err := StartDebug(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveTool(context.Background(), h)
	s, err := Exec(ctx, h, ExecOptions{Command: DebugShell, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Write([]byte("cat only-here && echo en''d\n")); err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	go func() {
		var all strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := s.Read(buf)
			all.Write(buf[:n])
			if err != nil || strings.Contains(all.String(), "\nend") {
				got <- all.String()
				return
			}
		}
	}()
	select {
	case text := <-got:
		if !strings.Contains(text, "\nmine") {
			t.Errorf("the shell said %q", text)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the shell does not answer")
	}
}
