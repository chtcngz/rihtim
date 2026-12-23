package natsstudio

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func dockerTest(t *testing.T, args ...string) string {
	t.Helper()
	out, e := exec.Command("docker", args...).CombinedOutput()
	if e != nil {
		t.Fatalf("docker %s: %v %s", args[0], e, out)
	}
	return strings.TrimSpace(string(out))
}

// Only a missing engine is a reason to skip. A missing image is pulled by
// docker run, otherwise a fresh CI runner would silently test nothing.
func needDocker(t *testing.T) {
	t.Helper()
	if exec.Command("docker", "version").Run() != nil {
		t.Skip("no Docker engine")
	}
}

func testServer(t *testing.T, opts, flags []string) int {
	t.Helper()
	needDocker(t)
	args := append([]string{"run", "-d", "-p", "127.0.0.1::4222"}, opts...)
	image := "nats:2.11-alpine"
	if os.Getenv("RIHTIM_TEST_NATS") == "2.12" {
		image = "nats:2.12-alpine"
	}
	if os.Getenv("RIHTIM_TEST_NATS") == "2.15" {
		image = "nats:2.15.4-alpine"
	}
	args = append(args, image)
	out := strings.Split(dockerTest(t, append(args, flags...)...), "\n")
	id := out[len(out)-1]
	t.Cleanup(func() {
		if e := exec.Command("docker", "rm", "-f", id).Run(); e != nil {
			t.Error(e)
		}
	})
	port, e := strconv.Atoi(strings.TrimPrefix(dockerTest(t, "port", id, "4222/tcp"), "127.0.0.1:"))
	if e != nil {
		t.Fatal(e)
	}
	awaitServer(t, port)
	return port
}

// Docker accepts connections on the port before the server in it is up, and
// then ends them. Wait for the greeting.
func awaitServer(t *testing.T, port int) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		c, e := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
		if e != nil {
			continue
		}
		c.SetReadDeadline(time.Now().Add(time.Second))
		greeting := make([]byte, 5)
		_, e = io.ReadFull(c, greeting)
		c.Close()
		if e == nil && string(greeting) == "INFO " {
			return
		}
	}
	t.Fatal("NATS did not start")
}

func TestCluster(t *testing.T) {
	needDocker(t)
	network := "rihtim-nats-" + strings.ToLower(rand.Text()[:10])
	dockerTest(t, "network", "create", network)
	t.Cleanup(func() {
		if e := exec.Command("docker", "network", "rm", network).Run(); e != nil {
			t.Error(e)
		}
	})
	var port int
	for _, name := range []string{"node1", "node2", "node3"} {
		flags := []string{"-js", "-n", name, "--cluster_name", "studio", "--cluster", "nats://0.0.0.0:6222", "--routes", "nats://node1:6222,nats://node2:6222,nats://node3:6222"}
		port = testServer(t, []string{"--network", network, "--network-alias", name}, flags)
	}
	var m Manager
	defer m.Close("")
	s, e := m.Open(context.Background(), Profile{Host: "127.0.0.1", Port: port, Write: true})
	if e != nil {
		t.Fatal(e)
	}
	if s.Cluster != "studio" {
		t.Fatal("wrong cluster")
	}
	until := time.Now().Add(25 * time.Second)
	for {
		r, e := m.Run(s.ID, Command{Op: "account"})
		var a struct{ Type string }
		if e == nil && json.Unmarshal([]byte(r.Text), &a) == nil && a.Type != "" {
			break
		}
		if time.Now().After(until) {
			t.Fatal("no metadata leader", e)
		}
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(2 * time.Second)
	apply := func(c Command) {
		t.Helper()
		r, e := m.Run(s.ID, c)
		if e != nil {
			t.Fatal(c.Op, e)
		}
		if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != nil {
			t.Fatal(c.Op, e)
		}
	}
	apply(Command{Op: "createStream", Stream: "CLUSTER", Body: `{"subjects":["cluster.test"],"num_replicas":3,"storage":"memory"}`})
	apply(Command{Op: "send", Stream: "CLUSTER", Subject: "cluster.test", Name: "cluster1", Sequence: "0", Body: "one"})
	leader := func() string {
		r, e := m.Run(s.ID, Command{Op: "stream", Stream: "CLUSTER"})
		var v struct {
			Cluster struct {
				Leader   string
				Replicas []struct{ Current bool }
			}
		}
		if e != nil || json.Unmarshal([]byte(r.Text), &v) != nil || len(v.Cluster.Replicas) != 2 {
			return ""
		}
		for _, peer := range v.Cluster.Replicas {
			if !peer.Current {
				return ""
			}
		}
		return v.Cluster.Leader
	}
	wait := func(old string) string {
		for i := 0; i < 70; i++ {
			if l := leader(); l != "" && l != old {
				return l
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatal("no new leader with two current replicas")
		return ""
	}
	old := wait("")
	apply(Command{Op: "streamLeader", Stream: "CLUSTER"})
	t.Log(old, "->", wait(old))
	r, e := m.Run(s.ID, Command{Op: "streams"})
	if e != nil || r.Inventory.Status != "ok" || len(r.Inventory.Streams) != 1 || r.Inventory.Streams[0].Messages != "1" {
		t.Fatal("replicas counted", e)
	}
	compareCLI(t, port, "CLUSTER", r.Inventory)
	deleteUnderWrites(t, &m, s, port)
}

// With three replicas a message is on its way for longer before it is stored.
func deleteUnderWrites(t *testing.T, m *Manager, s Connection, port int) {
	nc, e := nats.Connect(fmt.Sprintf("nats://127.0.0.1:%d", port), nats.NoReconnect())
	if e != nil {
		t.Fatal(e)
	}
	defer nc.Close()
	j, e := nc.JetStream()
	if e != nil {
		t.Fatal(e)
	}
	deleted, saved := 0, 0
	for i := 0; i < 30; i++ {
		name := fmt.Sprintf("R%d", i)
		if _, e := j.AddStream(&nats.StreamConfig{Name: name, Subjects: []string{name}, Storage: nats.MemoryStorage, Replicas: 3}); e != nil {
			t.Fatal(e)
		}
		if _, e := j.Publish(name, []byte("old")); e != nil {
			t.Fatal(e)
		}
		r, e := m.Run(s.ID, Command{Op: "deleteStream", Stream: name})
		if e != nil {
			t.Fatal(e)
		}
		stored := make(chan bool)
		done := make(chan struct{})
		go func() {
			if i%10 == 9 {
				<-done
			}
			time.Sleep(time.Duration(i%10) * time.Millisecond)
			_, e := j.Publish(name, []byte("new"), nats.RetryAttempts(0), nats.AckWait(2*time.Second))
			stored <- e == nil
		}()
		_, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge})
		close(done)
		confirmed := <-stored
		info, missing := j.StreamInfo(name)
		switch {
		case e == nil && !confirmed && missing == nats.ErrStreamNotFound:
			deleted++
		case (e == kept || e == changed) && missing == nil && info.Config.Subjects[0] == name:
			saved++
		default:
			t.Fatal(i, "commit:", e, "message confirmed:", confirmed, "stream:", missing)
		}
	}
	t.Logf("three replicas: deleted %d, kept %d", deleted, saved)
	if deleted == 0 {
		t.Error("nothing was deleted")
	}
}

func TestTLSAccounts(t *testing.T) {
	dir := t.TempDir()
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, e := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		t.Fatal(e)
	}
	save := func(name string, data []byte) {
		if e := os.WriteFile(filepath.Join(dir, name), data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	save("cert.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	save("key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))
	save("nats.conf", []byte(`
tls {cert_file:"/test/cert.pem", key_file:"/test/key.pem"}
jetstream {store_dir:"/tmp/store",domain:"LOCAL"}
accounts {
 SYS {users:[{user:monitor,password:test}]}
 A {jetstream:enabled, users:[{user:alpha,password:test}]}
 B {jetstream:enabled, users:[{user:beta,password:test}]}
 C {users:[{user:reader,password:test,permissions:{publish:{deny:["$JS.>"]}}}]}
}
system_account:SYS
`))
	port := testServer(t, []string{"-v", dir + ":/test:ro"}, []string{"-c", "/test/nats.conf"})
	var m Manager
	defer m.Close("")
	p := Profile{Host: "127.0.0.1", Port: port, User: "alpha", Password: "test", TLS: true, Write: true}
	if _, e = m.Open(context.Background(), p); e == nil {
		t.Fatal("untrusted certificate accepted")
	}
	p.CA = filepath.Join(dir, "cert.pem")
	p.Domain = "LOCAL"
	// The certificate names 127.0.0.1 only.
	p.Host = "localhost"
	if _, e = m.Open(context.Background(), p); e == nil {
		t.Fatal("certificate of another host accepted")
	}
	p.Host = "127.0.0.1"
	open := func(user string) Connection {
		t.Helper()
		p.User = user
		s, e := m.Open(context.Background(), p)
		if e != nil {
			t.Fatal(user, e)
		}
		return s
	}
	for _, u := range []string{"alpha", "beta"} {
		s := open(u)
		if s.Account != map[string]string{"alpha": "A", "beta": "B"}[u] {
			t.Fatal("unexpected account", s.Account)
		}
		r, e := m.Run(s.ID, Command{Op: "streams"})
		if e != nil || r.Inventory.Status != "ok" || len(r.Inventory.Streams) != 0 {
			t.Fatal("account isolation", e)
		}
		r, e = m.Run(s.ID, Command{Op: "createStream", Stream: "SAME", Body: `{"subjects":["same"]}`})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != nil {
			t.Fatal(e)
		}
	}
	p.Domain = "OTHER"
	wrong := open("alpha")
	if r, e := m.Run(wrong.ID, Command{Op: "streams"}); e == nil && r.Inventory.Status == "ok" {
		t.Fatal("domain fell back to local")
	}
	p.Domain = ""
	admin := open("monitor")
	for op := range monitors {
		r, e := m.Run(admin.ID, Command{Op: op})
		if e != nil || strings.Contains(r.Text, `"error": {`) {
			t.Fatal(op, e, r.Text)
		}
	}
	viewer := open("reader")
	if _, e = m.Run(viewer.ID, Command{Op: "streams"}); e == nil || e.Error() != "denied" {
		t.Fatal("permission", e)
	}
}
