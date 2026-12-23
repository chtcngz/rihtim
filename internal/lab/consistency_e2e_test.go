package lab

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/run"
)

// project is a throwaway workspace with Compose's labels on its volumes.
type project struct {
	t     *testing.T
	d     engine
	image string
	name  string
	c     *config.Config
	s     ArchiveStore
}

func newProject(t *testing.T, volumes ...string) project {
	t.Helper()
	d := engine{run.DockerEnv()}
	if _, e := d.query(t.Context(), "info", "--format", "{{.ID}}"); e != nil {
		t.Skip("no Docker engine")
	}
	image, e := d.helper(t.Context())
	if e != nil {
		t.Skip("no cached archive helper")
	}
	p := project{t: t, d: d, image: image, name: "rihtim-lab-" + strings.ToLower(rand.Text()), s: ArchiveStore{t.TempDir()}}
	root := t.TempDir()
	yaml := "project: " + p.name + "\nservices:\n  test:\n    image: demo\nvolumes:\n"
	for _, key := range volumes {
		yaml += "  " + key + ": {}\n"
	}
	p.c = &config.Config{Root: root, Project: p.name, File: filepath.Join(root, "rihtim.yaml")}
	if e := os.WriteFile(p.c.File, []byte(yaml), 0600); e != nil {
		t.Fatal(e)
	}
	for _, key := range volumes {
		p.docker("volume", "create", "--label", "com.docker.compose.project="+p.name, "--label", "com.docker.compose.volume="+key, p.name+"_"+key)
		p.after("volume", "rm", p.name+"_"+key)
	}
	return p
}

func (p project) docker(args ...string) string {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, e := p.d.query(ctx, args...)
	if e != nil {
		p.t.Error(args, e)
	}
	return out
}

func (p project) after(args ...string) {
	p.t.Cleanup(func() { p.docker(args...) })
}

// container adds a container of the project; how is "create" or "run".
func (p project) container(how, service string, args ...string) string {
	p.t.Helper()
	head := []string{how}
	if how == "run" {
		head = append(head, "-d")
	}
	id := p.docker(append(append(head, "--label", "com.docker.compose.project="+p.name, "--label", "com.docker.compose.service="+service,
		"--label", "com.docker.compose.project.working_dir="+p.c.Root), args...)...)
	p.after("rm", "-fv", id)
	return id
}

func (p project) sh(key, script string) string {
	p.t.Helper()
	return p.docker("run", "--rm", "--network=none", "-v", p.name+"_"+key+":/v", p.image, "sh", "-ec", script)
}

func fine() error { return nil }

// A writer the engine does not list as a user of the volume (it reaches the files by their path) is
// told all the same: a snapshot is one moment of all volumes, or none. What a file holds does not
// tell it: the same bytes may be written again, or be back by the next look.
func TestE2ECaptureRefusesUnseenWriter(t *testing.T) {
	t.Parallel()
	for name, script := range map[string]string{
		"counter":    "i=0; while :; do i=$((i+1)); echo $i >/v/n; done",
		"same bytes": "echo x >/v/n; while :; do echo x | dd of=/v/n conv=notrunc 2>/dev/null; done",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newProject(t, "a", "b")
			p.container("create", "test", "--network=none", "-v", p.name+"_a:/a", "-v", p.name+"_b:/b", p.image, "true")
			path := p.docker("volume", "inspect", "--format", "{{.Mountpoint}}", p.name+"_a")
			writer := p.docker("run", "-d", "--network=none", "-v", path+":/v", p.image, "sh", "-c", script)
			p.after("rm", "-f", writer)
			p.until(writer, "ok", "sh", "-c", "[ -e /v/n ] && echo ok")
			for range 3 {
				if _, e := p.s.Capture(t.Context(), p.c, true, fine); e == nil || !strings.Contains(e.Error(), p.name+"_a") {
					t.Fatal("captured while written to", e)
				}
			}
			p.docker("stop", "-t", "0", writer)
			if m, e := p.s.Capture(t.Context(), p.c, true, fine); e != nil || len(m.Volumes) != 2 {
				t.Fatal(m.Volumes, e)
			}
		})
	}
}

// A container that comes, writes and goes while a restore is under way.
func TestE2EInPlaceTellsPassingContainer(t *testing.T) {
	t.Parallel()
	p := newProject(t, "a")
	p.container("create", "test", "--network=none", "-v", p.name+"_a:/a", p.image, "true")
	p.sh("a", "echo saved >/v/v")
	m, e := p.s.Capture(t.Context(), p.c, true, fine)
	if e != nil {
		t.Fatal(e)
	}
	p.sh("a", "echo now >/v/v")
	for _, at := range []int{2, 3} { // before the first write, and after it
		calls := 0
		_, e = p.s.InPlace(t.Context(), p.c, m.ID, p.name, func() error {
			if calls++; calls == at {
				p.sh("a", "echo foreign >/v/other; rm /v/other")
			}
			return nil
		})
		if e == nil || !strings.Contains(e.Error(), "another container") {
			t.Fatalf("at %d: not told: %v", at, e)
		}
		if got := p.sh("a", "cat /v/v; ls /v"); got != "now\nv" {
			t.Fatalf("at %d: %q (%v)", at, got, e)
		}
	}
	if _, e = p.s.InPlace(t.Context(), p.c, m.ID, p.name, fine); e != nil {
		t.Fatal(e)
	}
	if got := p.sh("a", "cat /v/v"); got != "saved" {
		t.Fatal(got)
	}
}

// Data next to the volumes is not in a snapshot, and the snapshot says so.
func TestE2EOutsideDataIsNamed(t *testing.T) {
	t.Parallel()
	p := newProject(t, "a")
	external := p.name + "-external"
	p.docker("volume", "create", external)
	p.after("volume", "rm", external)
	p.container("create", "db", "--network=none", "-v", p.name+"_a:/a", "-v", "/anonymous", "-v", external+":/external",
		"-v", p.c.Root+":/bind:ro", "--tmpfs", "/tmp", p.image, "true")
	m, e := p.s.Capture(t.Context(), p.c, true, fine)
	if e != nil {
		t.Fatal(e)
	}
	list, e := p.s.List(p.c.Root, p.name)
	if e != nil || len(list) != 1 || !slices.Equal(list[0].Outside, m.Outside) {
		t.Fatal("not kept", list, e)
	}
	var got []string
	for _, o := range m.Outside {
		if o.Service != "db" || o.Source == "" {
			t.Error(o)
		}
		got = append(got, fmt.Sprint(o.Type, " ", o.Path, " ", o.Writable))
	}
	if want := []string{"volume /anonymous true", "bind /bind false", "volume /external true"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	if m, e = p.s.Capture(t.Context(), p.c, false, fine); e != nil || m.Outside != nil {
		t.Fatal("a snapshot without volumes tells nothing of them", m.Outside, e)
	}
}

// fork restores the snapshot of a stopped project to new volumes and returns that project.
func (p project) fork(volumes ...string) string {
	p.t.Helper()
	m, e := p.s.Capture(p.t.Context(), p.c, true, fine)
	if e != nil {
		p.t.Fatal(e)
	}
	dest, e := p.s.Fork(p.t.Context(), p.c.Root, p.name, m.ID, fine)
	if e != nil {
		p.t.Fatal(e)
	}
	c, e := config.Load(dest)
	if e != nil {
		p.t.Fatal(e)
	}
	for _, key := range volumes {
		p.after("volume", "rm", c.Project+"_"+key)
	}
	return c.Project
}

func (p project) network() string {
	p.t.Helper()
	name := "rihtim-lab-" + strings.ToLower(rand.Text())
	p.docker("network", "create", "--internal", name)
	p.after("network", "rm", name)
	return name
}

func (p project) cached(image string) {
	p.t.Helper()
	if _, e := p.d.query(p.t.Context(), "image", "inspect", image); e != nil {
		p.t.Skip("no cached " + image)
	}
}

// until runs a command in a container until it prints what is wanted.
func (p project) until(id, want string, args ...string) {
	p.t.Helper()
	var got string
	var e error
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		if got, e = p.d.query(p.t.Context(), append([]string{"exec", id}, args...)...); e == nil && got == want {
			return
		}
	}
	p.t.Fatalf("%v: %q, want %q (%v)\n%s", args, got, want, e, p.docker("logs", "--tail", "15", id))
}

// Three brokers, every record on all of them: the restored cluster has them all, in sync.
func TestE2EKafkaCluster(t *testing.T) {
	t.Parallel()
	nodes := []string{"k1", "k2", "k3"}
	p := newProject(t, nodes...)
	const image, bin = "apache/kafka:3.9.1", "/opt/kafka/bin/"
	p.cached(image)
	start := func(project string) (ids []string) {
		network := p.network()
		for i, n := range nodes {
			ids = append(ids, p.container("run", n, "--network="+network, "--hostname="+n, "--network-alias="+n, "-v", project+"_"+n+":/var/lib/kafka/data",
				"-e", fmt.Sprint("KAFKA_NODE_ID=", i+1), "-e", "KAFKA_PROCESS_ROLES=broker,controller", "-e", "KAFKA_HEAP_OPTS=-Xms128m -Xmx256m",
				"-e", "KAFKA_LISTENERS=PLAINTEXT://:9092,CONTROLLER://:9093", "-e", "KAFKA_ADVERTISED_LISTENERS=PLAINTEXT://"+n+":9092",
				"-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT",
				"-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER", "-e", "KAFKA_CONTROLLER_QUORUM_VOTERS=1@k1:9093,2@k2:9093,3@k3:9093",
				"-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=3", "-e", "KAFKA_LOG_DIRS=/var/lib/kafka/data", "-e", "CLUSTER_ID=MkU3OEVBNTcwNTJENDM2Qk", image))
		}
		return ids
	}
	ids := start(p.name)
	const at = " --bootstrap-server k1:9092,k2:9092,k3:9092 "
	p.until(ids[0], "Created topic proof.", "sh", "-ec", bin+"kafka-topics.sh"+at+"--create --topic proof --partitions 3 --replication-factor 3")
	p.docker("exec", ids[0], "sh", "-ec", "seq 1 500 | "+bin+"kafka-console-producer.sh"+at+"--topic proof --producer-property acks=all")
	p.docker(append([]string{"stop", "-t", "40"}, ids...)...)
	ids = start(p.fork(nodes...))
	p.until(ids[1], "500 125250", "sh", "-ec", bin+"kafka-console-consumer.sh"+at+"--topic proof --from-beginning --max-messages 500 --timeout-ms 20000 2>/dev/null | awk '{n++; s+=$1} END {print n, s}'")
	p.until(ids[2], "3", "sh", "-ec", bin+"kafka-topics.sh"+at+"--describe --topic proof | grep -cE 'Isr: [123],[123],[123]'")
}

// A primary and its streaming replica: both come back, and go on replicating.
func TestE2EPostgresReplica(t *testing.T) {
	t.Parallel()
	p := newProject(t, "primary", "replica")
	const image, data = "postgres:17-alpine", ":/var/lib/postgresql/data"
	p.cached(image)
	start := func(project, network, node string) string {
		return p.container("run", node, "--network="+network, "--network-alias="+node, "-e", "POSTGRES_HOST_AUTH_METHOD=trust", "-v", project+"_"+node+data, image)
	}
	sql := func(q string) []string { return []string{"psql", "-At", "-h", "127.0.0.1", "-U", "postgres", "-c", q} }
	network := p.network()
	primary := start(p.name, network, "primary")
	p.until(primary, "1", sql("SELECT 1")...)
	p.docker("exec", primary, "sh", "-ec", `echo "host replication all all trust" >>"$PGDATA/pg_hba.conf"`)
	p.docker(append([]string{"exec", primary}, sql("SELECT pg_reload_conf()")...)...)
	p.docker("run", "--rm", "--network="+network, "--user=postgres", "-v", p.name+"_replica"+data, image, "pg_basebackup", "-h", "primary", "-U", "postgres", "-D", "/var/lib/postgresql/data", "-R")
	replica := start(p.name, network, "replica")
	p.docker(append([]string{"exec", primary}, sql("CREATE TABLE proof AS SELECT generate_series(1,1000) AS id")...)...)
	p.until(replica, "1000|t", sql("SELECT count(*), pg_is_in_recovery() FROM proof")...)
	p.docker("stop", "-t", "40", primary, replica)

	next := p.fork("primary", "replica")
	network = p.network()
	primary, replica = start(next, network, "primary"), start(next, network, "replica")
	p.until(primary, "1000|f", sql("SELECT count(*), pg_is_in_recovery() FROM proof")...)
	p.docker(append([]string{"exec", primary}, sql("INSERT INTO proof VALUES (1001)")...)...)
	p.until(replica, "1001|t", sql("SELECT count(*), pg_is_in_recovery() FROM proof")...)
}

// RIHTIM_LAB_LARGE=1: past 4 GiB for a whole restore, and a file past the 8 GiB a plain tar header
// can tell. The latter is sparse and only read, so it takes no room.
func TestE2ELargeVolumes(t *testing.T) {
	if os.Getenv("RIHTIM_LAB_LARGE") != "1" {
		t.Skip("set RIHTIM_LAB_LARGE=1: needs 15 GiB and some minutes")
	}
	t.Run("in place", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "a")
		p.container("create", "test", "--network=none", "-v", p.name+"_a:/a", p.image, "true")
		p.sh("a", "dd if=/dev/urandom of=/v/big bs=1M count=4200 2>/dev/null; echo saved >/v/v")
		sum := p.sh("a", "sha256sum /v/big")
		step := time.Now()
		lap := func(what string) { t.Log(what, time.Since(step).Round(time.Second)); step = time.Now() }
		m, e := p.s.Capture(t.Context(), p.c, true, fine)
		if e != nil || m.Bytes < 4200<<20 {
			t.Fatal(m.Bytes, e)
		}
		lap("capture")
		p.sh("a", "echo damaged | dd of=/v/big bs=1 seek=4300000000 conv=notrunc 2>/dev/null; echo now >/v/v")
		step = time.Now()
		if _, e = p.s.InPlace(t.Context(), p.c, m.ID, p.name, fine); e != nil {
			t.Fatal(e)
		}
		lap("in place")
		if got := p.sh("a", "cat /v/v; sha256sum /v/big"); got != "saved\n"+sum {
			t.Fatal(got)
		}
	})
	t.Run("file past 8 GiB", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "a")
		p.container("create", "test", "--network=none", "-v", p.name+"_a:/a", p.image, "true")
		p.sh("a", "echo tail | dd of=/v/huge bs=1 seek=8589934600 2>/dev/null")
		m, e := p.s.Capture(t.Context(), p.c, true, fine)
		if e != nil || m.Bytes != 8589934605 {
			t.Fatal(m.Bytes, e)
		}
		// The helper's own tar reads it back as it does in a restore, here without writing it.
		f, e := os.Open(filepath.Join(p.s.Base, m.ID, "volumes", p.name+"_a.tar.gz"))
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		cmd := run.Command(t.Context(), "docker", "run", "--rm", "-i", "--network=none", p.image, "sh", "-c", "tar xzOf - | tail -c 13")
		cmd.Env, cmd.Stdin = p.d.env, f
		if out, e := cmd.Output(); e != nil || string(out) != "\x00\x00\x00\x00\x00\x00\x00\x00tail\n" {
			t.Fatalf("%q %v", out, e)
		}
	})
}
