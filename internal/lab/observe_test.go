package lab

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/state"
)

func TestReadMembers(t *testing.T) {
	c := &config.Config{Services: config.Services{{Name: "api"}, {Name: "db"}}}
	one := func(id, service, status, mode, oneoff string) string {
		return fmt.Sprintf(`{"Id":%q,"Image":"sha256:1","State":{"Status":%q,"StartedAt":"2026-12-23T10:00:00.5Z"},"HostConfig":{"NetworkMode":%q},
			"Config":{"Env":["A=1"],"Labels":{"com.docker.compose.service":%q,"com.docker.compose.oneoff":%q}},
			"NetworkSettings":{"Networks":{"n":{"IPAddress":"172.18.0.2","NetworkID":"net"}}}}`, id, status, mode, service, oneoff)
	}
	// A service in a crash loop, a one-off run and one that is no service do not get in the way.
	ms, err := readMembers("["+strings.Join([]string{one("2", "api", "running", "n", "False"), one("1", "db", "running", "host", ""),
		one("3", "db", "restarting", "n", ""), one("4", "db", "running", "n", "True"), one("5", "gone", "running", "n", "")}, ",")+"]", c)
	if err != nil || len(ms) != 2 {
		t.Fatal(ms, err)
	}
	if db := ms[0]; db.Name != "db" || !db.Shared || len(db.IP) != 0 {
		t.Fatal(db)
	}
	if api := ms[1]; api.Name != "api" || api.Shared || api.IP["net"] != "172.18.0.2" || api.Env[0] != "A=1" || api.Started.IsZero() {
		t.Fatal(api)
	}
	if _, err := only(append(ms, ms[1]), "api"); err == nil {
		t.Fatal("two containers taken for one")
	}
	if _, err := only(ms, "web"); err == nil {
		t.Fatal("no container taken for one")
	}
}

func TestConnections(t *testing.T) {
	api := member{ID: "1", Name: "api", IP: map[string]string{"net": "172.18.0.2"}}
	ms := []member{api, {ID: "2", Name: "db", IP: map[string]string{"net": "172.18.0.3"}}, {ID: "3", Name: "far", IP: map[string]string{"other": "172.18.0.4"}}}
	// local, remote, state: 5432 is 1538, 8080 is 1F90.
	table := `  sl  local_address rem_address   st
   0: 00000000:1F90 00000000:0000 0A
   1: 020012AC:C001 030012AC:1538 01
   2: 020012AC:C002 030012AC:1538 01
   3: 020012AC:1F90 030012AC:D001 01
   4: 020012AC:C003 040012AC:1538 01
   5: 020012AC:C004 030012AC:1538 06
   6: 0100007F:C005 030012AC:1539 01
   7: 0000000000000000FFFF0000020012AC:C006 0000000000000000FFFF0000030012AC:1F90 01
   8: broken`
	// Two to one port are one; an incoming one, another network's, a closed one and loopback are none.
	want := []Observation{{"api", "db", 5432}, {"api", "db", 8080}}
	if got := connections(table, api, ms); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestE2EContainers(t *testing.T) {
	if docker.DefaultManager().ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	image := ""
	for _, i := range []string{"alpine:3.22", "alpine:3.20", "alpine:latest"} {
		if exec.Command("docker", "image", "inspect", i).Run() == nil {
			image = i
			break
		}
	}
	if image == "" {
		if out, err := exec.Command("docker", "pull", "alpine:3.22").CombinedOutput(); err != nil {
			t.Skipf("no Alpine image: %s", out)
		}
		image = "alpine:3.22"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	root := t.TempDir()
	project := fmt.Sprintf("rihtim-lab-%d", time.Now().UnixNano())
	c := &config.Config{Root: root, Project: project, Services: config.Services{
		{Name: "server", Port: 8888}, {Name: "broken"},
		{Name: "client", Env: config.Pairs{{Key: "MODE", Value: "before"}, {Key: "SAME", Value: "x"}, {Key: "ADDED", Value: "since"}}},
	}}
	file := filepath.Join(root, "compose.yaml")
	text := strings.ReplaceAll(`services:
  server:
    image: IMAGE
    init: true
    command: ["nc","-lk","-p","8888","-e","/bin/cat"]
  client:
    image: IMAGE
    init: true
    environment: { MODE: started, SAME: x }
    command: ["sh","-c","sleep 600 | nc server 8888"]
    depends_on: [server]
  broken:
    image: IMAGE
    restart: always
    command: ["false"]
`, "IMAGE", image)
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	compose := func(args ...string) *exec.Cmd {
		return exec.Command("docker", append([]string{"compose", "-p", project, "-f", file}, args...)...)
	}
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("no Docker Compose")
	}
	t.Cleanup(func() { _ = compose("down", "-v", "--timeout", "1").Run() })
	if out, err := compose("up", "-d").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	rows, err := CompareContainer(ctx, c, state.State{}, "client")
	if err != nil {
		t.Fatal(err)
	}
	// PATH is the image's own: nobody configured it.
	want := []Variable{{"ADDED", masked, absent, oneSided, ""}, {"MODE", masked, masked, different, ""}, {"SAME", masked, masked, equal, ""}}
	got := slices.DeleteFunc(rows, func(v Variable) bool { return v.Key == "HOSTNAME" })
	if !slices.Equal(got, want) {
		t.Fatal(rows)
	}

	// broken goes on restarting, which must not stop the others from being read.
	var links []Observation
	for range 20 {
		if links, err = Observe(ctx, c, "client"); err == nil && len(links) > 0 {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err != nil || !slices.Equal(links, []Observation{{"client", "server", 8888}}) {
		t.Fatal(links, err)
	}
	// A restart of broken's in the middle of a read asks for another try, here too.
	back, err := Observe(ctx, c, "server")
	for range 20 {
		if err == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
		back, err = Observe(ctx, c, "server")
	}
	if err != nil || len(back) != 0 {
		t.Fatal("an incoming connection counted as the server's", back, err)
	}

	if _, err := CompareReport(ctx, c, state.State{}, "client"); err == nil || !strings.Contains(err.Error(), reportFile) {
		t.Fatal(err)
	}
	m, err := running(ctx, c, "client")
	if err != nil {
		t.Fatal(err)
	}
	report, _ := json.Marshal(report{Service: "client", At: time.Now().UTC(), Values: map[string]string{"MODE": "before"}})
	if out, err := exec.Command("docker", "exec", m.ID, "sh", "-ec", `mkdir -p /run/rihtim; printf %s "$1" >`+reportFile, "sh", string(report)).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if rows, err := CompareReport(ctx, c, state.State{}, "client"); err != nil || len(rows) != 1 || rows[0].Comparison != equal {
		t.Fatal(rows, err)
	}
}
