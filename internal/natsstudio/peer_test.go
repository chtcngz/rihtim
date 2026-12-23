package natsstudio

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func TestRetireGuard(t *testing.T) {
	m := membership{Size: 4, Leader: "leader", Peer: "id", Quorum: 3, Replicas: []metaPeer{{Name: "lost", Peer: "a", Offline: true}, {Name: "b", Peer: "b", Current: true}, {Name: "c", Peer: "c", Current: true}}}
	if !m.removable("lost", "a") || m.removable("leader", "id") || m.removable("lost", "other") || m.removable("b", "b") {
		t.Fatal("unexpected peer choice")
	}
	m.Replicas[2].Lag = 1
	if m.removable("lost", "a") {
		t.Fatal("surviving member behind")
	}
}

// Four disposable servers of this test only. The Docker name and network are
// unique per run.
func peerCluster(t *testing.T) (string, map[string]int) {
	t.Helper()
	needDocker(t)
	t.Setenv("RIHTIM_TEST_NATS", "2.15")
	network := "rihtim-peer-" + strings.ToLower(rand.Text()[:10])
	dockerTest(t, "network", "create", network)
	t.Cleanup(func() {
		if e := exec.Command("docker", "network", "rm", network).Run(); e != nil {
			t.Error(e)
		}
	})
	ports := map[string]int{}
	for _, name := range []string{"a", "b", "c", "d"} {
		dir := t.TempDir()
		config := fmt.Sprintf(`server_name: %s
 server_tags: ["on-%s"]
 jetstream {store_dir: "/tmp/storage"}
 accounts {SYS {users: [{user: monitor, password: test}]}, APP {jetstream: enabled, users: [{user: app, password: test}]}}
 system_account: SYS
 cluster {
 name: peer_test
 listen: "0.0.0.0:6222"
 routes: ["nats://a:6222","nats://b:6222","nats://c:6222","nats://d:6222"]
 }
 `, name, name)
		if e := os.WriteFile(filepath.Join(dir, "nats.conf"), []byte(config), 0600); e != nil {
			t.Fatal(e)
		}
		ports[name] = testServer(t, []string{"--network", network, "--network-alias", name, "--name", network + "-" + name, "-v", dir + ":/test:ro"}, []string{"-c", "/test/nats.conf"})
	}
	return network, ports
}

func openLeader(t *testing.T, ctx context.Context, m *Manager, ports map[string]int) (string, membership) {
	t.Helper()
	var id string
	var found membership
	for ctx.Err() == nil && id == "" {
		for name, port := range ports {
			s, e := m.Open(ctx, Profile{Host: "127.0.0.1", Port: port, User: "monitor", Password: "test", Write: true})
			if e != nil {
				continue
			}
			meta, e := m.current.membership(ctx)
			if e == nil && meta.Size == 4 && meta.Leader == name {
				if !s.Write {
					t.Fatal("system account identity missing")
				}
				id = s.ID
				found = meta
				break
			}
		}
		if id == "" {
			time.Sleep(400 * time.Millisecond)
		}
	}
	if id == "" {
		t.Fatal("could not identify metadata leader")
	}
	return id, found
}

func TestRetireOfflinePeer(t *testing.T) {
	network, ports := peerCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	var m Manager
	defer m.Close("")
	id, meta := openLeader(t, ctx, &m, ports)
	peer := meta.Replicas[0]
	cmd := Command{Op: "removePeer", Name: peer.Name, Subject: peer.Peer}
	if _, e := m.Run(id, cmd); e != unsafePeer {
		t.Fatal("active node was allowed", e)
	}
	if _, ok := ports[peer.Name]; !ok {
		t.Fatal("unexpected test peer")
	}
	// A paused node may still be a member. Only a graceful departure
	// advertises an offline peer to the leader.
	name := network + "-" + peer.Name
	dockerTest(t, "stop", name)
	var r Result
	var e error
	for ctx.Err() == nil {
		r, e = m.Run(id, cmd)
		if e == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if e != nil || r.Challenge == "" {
		meta, _ := m.current.membership(context.Background())
		t.Fatal("no preview", e, meta)
	}
	if _, e = m.Run(id, Command{Op: "commit", Name: r.Challenge}); e != nil {
		t.Fatal("retire", e)
	}
}

// A single-replica stream dies with its server. While the server is away it
// must never be listed as a healthy empty stream. After removal NATS recreates
// it empty under the same name, unless its placement allows no other server.
// The preview warns about the first case. If a later version stops doing so,
// the warning needs a change.
func TestRetireWithSingleReplica(t *testing.T) {
	network, ports := peerCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var m, app Manager
	defer m.Close("")
	defer app.Close("")
	id, meta := openLeader(t, ctx, &m, ports)
	nc, e := nats.Connect(fmt.Sprintf("nats://127.0.0.1:%d", ports[meta.Leader]), nats.UserInfo("app", "test"), nats.NoReconnect())
	if e != nil {
		t.Fatal(e)
	}
	defer nc.Close()
	j, e := nc.JetStream(nats.MaxWait(5 * time.Second))
	if e != nil {
		t.Fatal(e)
	}
	add := func(name string, replicas int, on *nats.Placement) string {
		t.Helper()
		var info *nats.StreamInfo
		var e error
		for i := 0; i < 20; i++ {
			if info, e = j.AddStream(&nats.StreamConfig{Name: name, Subjects: []string{name}, Replicas: replicas, Placement: on}); e == nil {
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		if e != nil {
			t.Fatal(name, e)
		}
		for i := 0; i < 20; i++ {
			if _, e = j.Publish(name, []byte("keep")); e == nil {
				return info.Cluster.Leader
			}
			time.Sleep(300 * time.Millisecond)
		}
		t.Fatal("publish", name, e)
		return ""
	}
	add("SAFE", 3, nil)
	peer := meta.Replicas[0]
	lost, host := "SINGLE", peer.Name
	for _, name := range []string{lost, "PINNED"} {
		if at := add(name, 1, &nats.Placement{Tags: []string{"on-" + host}}); at != host {
			t.Fatal("placement", at, host)
		}
	}
	// Free the first one to move, as an ordinary stream would be.
	if free, e := j.UpdateStream(&nats.StreamConfig{Name: lost, Subjects: []string{lost}, Replicas: 1}); e != nil || free.Cluster.Leader != host || free.State.Msgs != 1 {
		t.Fatal("unpin", e, free)
	}
	dockerTest(t, "stop", network+"-"+host)
	cmd := Command{Op: "removePeer", Name: peer.Name, Subject: peer.Peer}
	var r Result
	for ctx.Err() == nil {
		if r, e = m.Run(id, cmd); e == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if e != nil || !strings.Contains(r.Text, "recreate such streams empty") {
		t.Fatal("preview without the warning", e)
	}
	viewer, e := app.Open(ctx, Profile{Host: "127.0.0.1", Port: ports[meta.Leader], User: "app", Password: "test"})
	if e != nil {
		t.Fatal(e)
	}
	inv, e := app.Run(viewer.ID, Command{Op: "streams"})
	if e == nil && inv.Inventory.Status == "ok" {
		t.Error("list without the offline stream shown as complete", inv.Inventory.Streams)
	}
	if one, e := app.Run(viewer.ID, Command{Op: "stream", Stream: lost}); e == nil {
		t.Error("offline stream answered", one.Text)
	}
	if _, e = m.Run(id, Command{Op: "commit", Name: r.Challenge}); e != nil {
		t.Fatal("retire", e)
	}
	info := func(name string) (leader string, messages uint64, e error) {
		r, e := app.Run(viewer.ID, Command{Op: "stream", Stream: name})
		if e != nil {
			return "", 0, e
		}
		var v struct {
			State   struct{ Messages uint64 }
			Cluster struct{ Leader string }
		}
		e = json.Unmarshal([]byte(r.Text), &v)
		return v.Cluster.Leader, v.State.Messages, e
	}
	leader, count := "", uint64(0)
	for ctx.Err() == nil && leader == "" {
		leader, count, e = info(lost)
		time.Sleep(300 * time.Millisecond)
	}
	if leader == "" || leader == host || count != 0 {
		t.Error("the server no longer recreates the stream empty, check the warning", leader, count, e)
	}
	// No other server has the tag, so this one stays lost and visible as such.
	if _, _, e = info("PINNED"); e == nil {
		t.Error("lost pinned stream answered")
	}
	if inv, e = app.Run(viewer.ID, Command{Op: "streams"}); e == nil && inv.Inventory.Status == "ok" {
		t.Error("list without the pinned stream shown as complete", inv.Inventory.Streams)
	}
	var safe Result
	for ctx.Err() == nil {
		if safe, e = app.Run(viewer.ID, Command{Op: "message", Stream: "SAFE", Sequence: "1"}); e == nil {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if e != nil || !strings.Contains(safe.Text, `"keep"`) {
		t.Fatal("replicated stream damaged", e)
	}
}

// A frozen follower must show up as behind, while counts come from the leader.
func TestLaggingReplica(t *testing.T) {
	network, ports := peerCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var sys, m Manager
	defer sys.Close("")
	defer m.Close("")
	_, meta := openLeader(t, ctx, &sys, ports)
	port := ports[meta.Leader]
	nc, e := nats.Connect(fmt.Sprintf("nats://127.0.0.1:%d", port), nats.UserInfo("app", "test"), nats.NoReconnect())
	if e != nil {
		t.Fatal(e)
	}
	defer nc.Close()
	j, e := nc.JetStream(nats.MaxWait(5 * time.Second))
	if e != nil {
		t.Fatal(e)
	}
	for ctx.Err() == nil {
		if _, e = j.AddStream(&nats.StreamConfig{Name: "LAG", Subjects: []string{"lag"}, Replicas: 3}); e == nil {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if e != nil {
		t.Fatal(e)
	}
	s, e := m.Open(ctx, Profile{Host: "127.0.0.1", Port: port, User: "app", Password: "test"})
	if e != nil {
		t.Fatal(e)
	}
	type replica struct {
		Name    string
		Current bool
		Offline bool
		Lag     uint64
	}
	view := func() (string, []replica) {
		r, e := m.Run(s.ID, Command{Op: "stream", Stream: "LAG"})
		var v struct {
			Cluster struct {
				Leader   string
				Replicas []replica
			}
		}
		if e != nil || json.Unmarshal([]byte(r.Text), &v) != nil {
			return "", nil
		}
		return v.Cluster.Leader, v.Cluster.Replicas
	}
	healthy := func() bool {
		leader, list := view()
		for _, p := range list {
			if !p.Current || p.Lag != 0 {
				return false
			}
		}
		return leader != "" && len(list) == 2
	}
	for !healthy() {
		if ctx.Err() != nil {
			t.Fatal("replicas never current")
		}
		time.Sleep(200 * time.Millisecond)
	}
	// Freeze a follower the clients are not connected to.
	_, list := view()
	slow := list[0].Name
	if slow == meta.Leader {
		slow = list[1].Name
	}
	dockerTest(t, "pause", network+"-"+slow)
	for i := 0; i < 500; i++ {
		if _, e = j.Publish("lag", []byte("x")); e != nil {
			t.Fatal("publish", i, e)
		}
	}
	behind := false
	for i := 0; i < 60 && !behind; i++ {
		_, list = view()
		for _, p := range list {
			behind = behind || p.Name == slow && (!p.Current || p.Offline || p.Lag > 0)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Log("while frozen", list)
	if !behind {
		t.Error("frozen replica shown as current")
	}
	count := func(when string) {
		t.Helper()
		r, e := m.Run(s.ID, Command{Op: "streams"})
		if e != nil || r.Inventory.Status != "ok" || len(r.Inventory.Streams) != 1 || r.Inventory.Streams[0].Messages != "500" {
			t.Fatal(when, e, r.Inventory)
		}
	}
	count("frozen")
	dockerTest(t, "unpause", network+"-"+slow)
	for !healthy() {
		if ctx.Err() != nil {
			t.Fatal("replica did not catch up")
		}
		time.Sleep(200 * time.Millisecond)
	}
	count("recovered")
}
