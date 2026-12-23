package natsstudio

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func local(t *testing.T, flags ...string) (int, *nats.Conn, nats.JetStreamContext) {
	t.Helper()
	port := testServer(t, nil, flags)
	nc, e := nats.Connect(fmt.Sprintf("nats://127.0.0.1:%d", port), nats.NoReconnect())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(nc.Close)
	j, e := nc.JetStream()
	if e != nil {
		t.Fatal(e)
	}
	return port, nc, j
}

func session1(t *testing.T, p Profile) (*Manager, Connection) {
	t.Helper()
	p.Host = "127.0.0.1"
	m := &Manager{}
	t.Cleanup(func() { m.Close("") })
	s, e := m.Open(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	return m, s
}

// A swap that keeps the total can shift a page boundary past a stream.
func TestPageSwap(t *testing.T) {
	first := strings.Replace(prefix, `"total":1`, `"total":2`, 1)
	next := strings.Replace(first, `"offset":0`, `"offset":1`, 1)
	read := func(offset int) ([]byte, error) {
		if offset == 0 {
			return []byte(first + record), nil
		}
		return []byte(next + strings.Replace(record, "orders", "zeta", 1)), nil
	}
	names := func(list string) func() ([]byte, error) {
		return func() ([]byte, error) {
			return []byte(`{"type":"io.nats.jetstream.api.v1.stream_names_response","total":2,"offset":0,"streams":` + list + `}`), nil
		}
	}
	if rows, status := inventory(read, names(`["orders","zeta"]`)); status != "ok" || len(rows) != 2 {
		t.Fatal(status)
	}
	for _, list := range []string{`["skipped","zeta"]`, `["orders"]`, `[]`, `null`} {
		if rows, status := inventory(read, names(list)); status != "incomplete" || rows != nil {
			t.Error("skipped stream not noticed", list, status)
		}
	}
}

func TestInventoryDuringChanges(t *testing.T) {
	port, _, j := local(t, "-js")
	const stable = 600
	add := func(name string) error {
		_, e := j.AddStream(&nats.StreamConfig{Name: name, Subjects: []string{name}, Storage: nats.MemoryStorage})
		return e
	}
	for i := 0; i < stable; i++ {
		if e := add(fmt.Sprintf("k%04d", i)); e != nil {
			t.Fatal(e)
		}
	}
	m, s := session1(t, Profile{Port: port})
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		// One stream before and one after the others, never both: the total
		// mostly stays the same while every page moves by one.
		add("a")
		for {
			select {
			case <-stop:
				return
			default:
			}
			add("z")
			j.DeleteStream("a")
			add("a")
			j.DeleteStream("z")
		}
	}()
	seen := map[string]int{}
	for i := 0; i < 150; i++ {
		r, e := m.Run(s.ID, Command{Op: "streams"})
		if e != nil {
			t.Fatal(e)
		}
		seen[r.Inventory.Status]++
		if r.Inventory.Status != "ok" {
			if r.Inventory.Streams != nil {
				t.Fatal("partial rows returned")
			}
			continue
		}
		n := 0
		for _, x := range r.Inventory.Streams {
			if strings.HasPrefix(x.Name, "k") {
				n++
			}
		}
		if n != stable {
			t.Errorf("complete list with %d of %d streams", n, stable)
		}
	}
	close(stop)
	<-done
	t.Log(seen)
	if r, e := m.Run(s.ID, Command{Op: "streams"}); e != nil || r.Inventory.Status != "ok" {
		t.Fatal("quiet server", e)
	}
}

func TestChallengeNamesTarget(t *testing.T) {
	port, _, _ := local(t, "-js")
	m, s := session1(t, Profile{Port: port, Write: true})
	apply := func(c Command, want string) {
		t.Helper()
		r, e := m.Run(s.ID, c)
		if e != nil {
			t.Fatal(c.Op, e)
		}
		if !strings.Contains(r.Challenge, want) {
			t.Errorf("%s: %q does not name %s", c.Op, r.Challenge, want)
		}
		if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != nil {
			t.Fatal(c.Op, e)
		}
	}
	apply(Command{Op: "createStream", Stream: "S", Body: `{"subjects":["s"],"storage":"memory"}`}, "S")
	apply(Command{Op: "send", Stream: "S", Subject: "s", Name: "i", Sequence: "0"}, "S")
	apply(Command{Op: "send", Stream: "S", Subject: "s", Name: "j", Sequence: "1"}, "S")
	apply(Command{Op: "deleteMessage", Stream: "S", Sequence: "1"}, "S 1 ")
	apply(Command{Op: "purge", Stream: "S", Sequence: "2"}, "S 2 ")
	apply(Command{Op: "createKV", Stream: "kv", Sequence: "3"}, "kv")
	apply(Command{Op: "putKey", Stream: "kv", Name: "a.b", Sequence: "0", Body: "v"}, "kv a.b ")
	apply(Command{Op: "deleteKey", Stream: "kv", Name: "a.b", Sequence: "1"}, "kv a.b ")
	apply(Command{Op: "purgeKey", Stream: "kv", Name: "a.b", Sequence: "2"}, "kv a.b ")
	apply(Command{Op: "createBucket", Stream: "obj"}, "obj")
	apply(Command{Op: "putObject", Stream: "obj", Name: "x y.txt", Body: "v"}, `obj "x y.txt" `)
	apply(Command{Op: "putObject", Stream: "obj", Name: "x\ny", Body: "v"}, `obj "x\ny" `)
	apply(Command{Op: "deleteObject", Stream: "obj", Name: "x y.txt"}, `obj "x y.txt" `)
}

// Two clients hold the same revision. The later one must not win silently.
func TestKeyRace(t *testing.T) {
	port, _, j := local(t, "-js")
	kv, e := j.CreateKeyValue(&nats.KeyValueConfig{Bucket: "kv", History: 5})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = kv.PutString("k", "one"); e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port, Write: true})
	for _, op := range []string{"putKey", "deleteKey", "purgeKey"} {
		now, e := kv.Get("k")
		if e != nil {
			t.Fatal(e)
		}
		r, e := m.Run(s.ID, Command{Op: op, Stream: "kv", Name: "k", Sequence: fmt.Sprint(now.Revision()), Body: "mine"})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = kv.PutString("k", "theirs "+op); e != nil {
			t.Fatal(e)
		}
		if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != changed {
			t.Error(op, e)
		}
		if v, e := kv.Get("k"); e != nil || string(v.Value()) != "theirs "+op {
			t.Error("other client's value lost", op, e)
		}
	}
	// Past the second read, the server's own condition still refuses.
	if _, e = m.current.apply(context.Background(), Command{Op: "putKey", Stream: "kv", Name: "k", Sequence: "1", Body: "late"}); e == nil {
		t.Error("server accepted an old revision")
	}
}

func TestDeletionMarkersAndHistory(t *testing.T) {
	port, _, j := local(t, "-js")
	kv, e := j.CreateKeyValue(&nats.KeyValueConfig{Bucket: "kv", History: 5})
	if e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port})
	op := func(c Command) string {
		t.Helper()
		r, e := m.Run(s.ID, c)
		if e != nil {
			t.Fatal(e)
		}
		return r.Text
	}
	key := Command{Op: "key", Stream: "kv", Name: "k"}
	kv.PutString("k", "")
	if v := op(key); !strings.Contains(v, `"operation": "PUT"`) {
		t.Error("empty value", v)
	}
	kv.Delete("k")
	if v := op(key); !strings.Contains(v, `"operation": "DEL"`) {
		t.Error("deleted", v)
	}
	if v := op(Command{Op: "history", Stream: "kv", Name: "k", Sequence: "1"}); strings.Count(v, `"operation"`) != 2 {
		t.Error("history", v)
	}
	kv.Purge("k")
	if v := op(key); !strings.Contains(v, `"operation": "PURGE"`) {
		t.Error("purged", v)
	}
}

func TestDamagedObject(t *testing.T) {
	port, _, j := local(t, "-js")
	store, e := j.CreateObjectStore(&nats.ObjectStoreConfig{Bucket: "obj"})
	if e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port})
	info, e := store.PutString("a", strings.Repeat("a", 300<<10))
	if e != nil {
		t.Fatal(e)
	}
	c := Command{Op: "object", Stream: "obj", Name: "a"}
	if _, e = m.Run(s.ID, c); e != nil {
		t.Fatal(e)
	}
	if e = j.DeleteMsg("OBJ_obj", 1); e != nil {
		t.Fatal(e)
	}
	if r, e := m.Run(s.ID, c); e == nil {
		t.Error("object without a chunk read as complete", info.Chunks, len(r.Text))
	}
	// Same size and chunk count, other bytes.
	b, e := store.PutString("b", "hello")
	if e != nil {
		t.Fatal(e)
	}
	last, e := j.GetLastMsg("OBJ_obj", "$O.obj.C."+b.NUID)
	if e != nil {
		t.Fatal(e)
	}
	j.DeleteMsg("OBJ_obj", last.Sequence)
	if _, e = j.Publish("$O.obj.C."+b.NUID, []byte("jello")); e != nil {
		t.Fatal(e)
	}
	c.Name = "b"
	if _, e = m.Run(s.ID, c); e != changed {
		t.Error("wrong digest accepted", e)
	}
}

// The text is what the server holds, not a web-escaped version of it.
func TestTextIsVerbatim(t *testing.T) {
	port, _, j := local(t, "-js")
	if _, e := j.AddStream(&nats.StreamConfig{Name: "RAW", Subjects: []string{"raw.>"}}); e != nil {
		t.Fatal(e)
	}
	body := `<b>&"é" 18446744073709551615 9007199254740993 1e400`
	if _, e := j.Publish("raw.a", []byte(body)); e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port})
	r, e := m.Run(s.ID, Command{Op: "stream", Stream: "RAW"})
	if e != nil || !strings.Contains(r.Text, `"raw.>"`) {
		t.Error("subject escaped", e)
	}
	r, e = m.Run(s.ID, Command{Op: "message", Stream: "RAW", Sequence: "1"})
	var got stored
	if e != nil || json.Unmarshal([]byte(r.Text), &got) != nil || string(got.Data) != body || got.Text == nil || *got.Text != body || !strings.Contains(r.Text, "<b>&") {
		t.Error("payload changed", e, r.Text)
	}
	big, e := result(json.RawMessage(`{"n":18446744073709551615,"ns":9223372036854775807,"e":1.50}`))
	if e != nil || !strings.Contains(big.Text, "18446744073709551615") || !strings.Contains(big.Text, "9223372036854775807") || !strings.Contains(big.Text, "1.50") {
		t.Error("numbers changed", big.Text)
	}
}

func TestReadableKeepsMeaning(t *testing.T) {
	for in, want := range map[string]string{
		`"orders.\u003e"`:        `"orders.>"`,
		`"\u003C\u0026"`:         `"<&"`,
		`"\\u003e"`:              `"\\u003e"`,
		`"\\\u003e"`:             `"\\>"`,
		`"\"\u003e\u0022\u00e9"`: `"\">\u0022\u00e9"`,
	} {
		got := readable([]byte(in))
		var a, b string
		if got != want || json.Unmarshal([]byte(in), &a) != nil || json.Unmarshal([]byte(got), &b) != nil || a != b {
			t.Errorf("%s became %s", in, got)
		}
	}
}

func TestUnknownConfigKept(t *testing.T) {
	old := json.RawMessage(`{"name":"S","max_age":9223372036854775807,"future":{"n":18446744073709551615},"description":"a"}`)
	for _, c := range []Command{{Op: "updateStream", Body: `{"description":"b"}`}, {Op: "limits", Body: `{"max_msgs":5}`}} {
		conf, e := configPatch(c, old)
		if e != nil || string(conf["future"]) != `{"n":18446744073709551615}` || string(conf["max_age"]) != "9223372036854775807" || string(conf["name"]) != `"S"` {
			t.Error(c.Op, e, conf)
		}
	}
}

func TestDisabledJetStream(t *testing.T) {
	port, _, _ := local(t, "--port", "4222")
	m, s := session1(t, Profile{Port: port})
	r, e := m.Run(s.ID, Command{Op: "streams"})
	if e != nil || r.Inventory.Status == "ok" || r.Inventory.Streams != nil {
		t.Error("streams", e, r.Inventory)
	}
	if _, e = m.Run(s.ID, Command{Op: "account"}); e == nil || (e.Error() != "disabled" && e.Error() != "unavailable") {
		t.Error("account", e)
	}
	dir := t.TempDir()
	conf := "jetstream {store_dir:\"/tmp/store\"}\naccounts {WITH {jetstream:enabled, users:[{user:with,password:x}]}, WITHOUT {users:[{user:without,password:x}]}}\n"
	if e := os.WriteFile(filepath.Join(dir, "nats.conf"), []byte(conf), 0600); e != nil {
		t.Fatal(e)
	}
	port = testServer(t, []string{"-v", dir + ":/test:ro"}, []string{"-c", "/test/nats.conf"})
	m, s = session1(t, Profile{Port: port, User: "without", Password: "x"})
	for _, c := range []Command{{Op: "account"}, {Op: "stream", Stream: "S"}} {
		if _, e = m.Run(s.ID, c); e == nil || (e.Error() != "disabled" && e.Error() != "unavailable") {
			t.Error(c.Op, "reported as", e)
		}
	}
}

func TestGapsAfterExpiryAndPurge(t *testing.T) {
	port, _, j := local(t, "-js")
	if _, e := j.AddStream(&nats.StreamConfig{Name: "GAP", Subjects: []string{"g.*"}, MaxAge: 1500 * time.Millisecond, Duplicates: time.Second}); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 5; i++ {
		j.Publish("g.old", nil)
	}
	time.Sleep(2500 * time.Millisecond)
	for _, sub := range []string{"g.a", "g.b", "g.a", "g.a"} {
		if _, e := j.Publish(sub, nil); e != nil {
			t.Fatal(e)
		}
	}
	if e := j.PurgeStream("GAP", &nats.StreamPurgeRequest{Subject: "g.b"}); e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port})
	r, e := m.Run(s.ID, Command{Op: "browse", Stream: "GAP", Sequence: "1"})
	var got struct{ Messages []stored }
	if e != nil || json.Unmarshal([]byte(r.Text), &got) != nil {
		t.Fatal(e)
	}
	var seqs []uint64
	for _, x := range got.Messages {
		seqs = append(seqs, x.Seq)
	}
	if fmt.Sprint(seqs) != "[6 8 9]" {
		t.Error("sequences", seqs)
	}
	r, e = m.Run(s.ID, Command{Op: "streams"})
	if e != nil || r.Inventory.Streams[0].Messages != "3" || r.Inventory.Streams[0].Last != "9" {
		t.Error("count taken from the sequence range", e, r.Inventory)
	}
}

// A sample that lost messages says how many it knows of.
func TestDroppedSample(t *testing.T) {
	port, nc, _ := local(t, "-js")
	m, _ := session1(t, Profile{Port: port})
	s := m.current
	before := s.slow.Load()
	sub, e := s.nc.SubscribeSync("flood")
	if e != nil {
		t.Fatal(e)
	}
	defer sub.Unsubscribe()
	if e = sub.SetPendingLimits(128, 1<<20); e != nil {
		t.Fatal(e)
	}
	s.nc.Flush()
	for i := 0; i < 500; i++ {
		nc.Publish("flood", []byte("x"))
	}
	nc.Flush()
	for i := 0; i < 100; i++ {
		if n, _ := sub.Dropped(); n == 372 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	r, e := s.collect(context.Background(), sub, before)
	if e != nil || !strings.Contains(r.Text, `"client_dropped": 372`) || !strings.Contains(r.Text, `"slow_consumer": true`) || !strings.Contains(r.Text, `"complete_history": false`) {
		t.Fatal(e, r.Text)
	}
}

// The same stream name in two domains behind one connection address.
func TestSameNameInTwoDomains(t *testing.T) {
	network := "rihtim-nats-" + strings.ToLower(rand.Text()[:10])
	needDocker(t)
	dockerTest(t, "network", "create", network)
	t.Cleanup(func() { dockerTest(t, "network", "rm", network) })
	dir := t.TempDir()
	account := "accounts {APP {jetstream:enabled, users:[{user:app,password:x}]}, SYS {users:[{user:sys,password:x}]}}\nsystem_account: SYS\n"
	for name, conf := range map[string]string{
		"hub":  "server_name: hub\njetstream {store_dir:\"/tmp/store\",domain:HUB}\nleafnodes {port: 7422}\n" + account,
		"leaf": "server_name: leaf\njetstream {store_dir:\"/tmp/store\",domain:LEAF}\nleafnodes {remotes: [{url:\"nats://app:x@hub:7422\", account: APP}]}\n" + account,
	} {
		if e := os.WriteFile(filepath.Join(dir, name+".conf"), []byte(conf), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var port int
	for _, name := range []string{"hub", "leaf"} {
		port = testServer(t, []string{"--network", network, "--network-alias", name, "-v", dir + ":/test:ro"}, []string{"-c", "/test/" + name + ".conf"})
	}
	for i, domain := range []string{"HUB", "LEAF"} {
		m, s := session1(t, Profile{Port: port, User: "app", Password: "x", Domain: domain, Write: true})
		create := Command{Op: "createStream", Stream: "SAME", Body: fmt.Sprintf(`{"subjects":["only.%s"],"storage":"memory"}`, domain)}
		var r Result
		var e error
		for n := 0; n < 50; n++ {
			if r, e = m.Run(s.ID, create); e == nil {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if e != nil {
			t.Fatal(domain, e)
		}
		if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != nil {
			t.Fatal(domain, e)
		}
		for n := 0; n <= i; n++ {
			r, e = m.Run(s.ID, Command{Op: "send", Stream: "SAME", Subject: "only." + domain, Name: fmt.Sprint(n), Sequence: fmt.Sprint(n), Body: domain})
			if e != nil {
				t.Fatal(domain, e)
			}
			if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != nil {
				t.Fatal(domain, e)
			}
		}
	}
	for i, domain := range []string{"HUB", "LEAF"} {
		m, s := session1(t, Profile{Port: port, User: "app", Password: "x", Domain: domain})
		r, e := m.Run(s.ID, Command{Op: "streams"})
		if e != nil || r.Inventory.Status != "ok" || len(r.Inventory.Streams) != 1 || r.Inventory.Streams[0].Messages != strconv.Itoa(i+1) {
			t.Error(domain, e, r.Inventory)
		}
		r, e = m.Run(s.ID, Command{Op: "message", Stream: "SAME", Sequence: "1"})
		if e != nil || !strings.Contains(r.Text, `"utf8": "`+domain+`"`) || s.Domain != domain || s.ServerID == "" {
			t.Error(domain, e, r.Text)
		}
	}
}

// Secrets stay out of every answer and error. Closed panels leave nothing on
// the server, however often they were opened.
func TestSecretsAndLeftovers(t *testing.T) {
	dir := t.TempDir()
	conf := "jetstream {store_dir:\"/tmp/store\"}\naccounts {APP {jetstream:enabled, users:[{user:app,password:s3cr3t-app}]}, SYS {users:[{user:sys,password:s3cr3t-sys}]}}\nsystem_account: SYS\n"
	if e := os.WriteFile(filepath.Join(dir, "nats.conf"), []byte(conf), 0600); e != nil {
		t.Fatal(e)
	}
	port := testServer(t, []string{"-v", dir + ":/test:ro"}, []string{"-c", "/test/nats.conf"})
	sys, s := session1(t, Profile{Port: port, User: "sys", Password: "s3cr3t-sys"})
	clean := func(what string, v ...any) {
		t.Helper()
		if text := fmt.Sprintf("%+v", v); strings.Contains(text, "s3cr3t") {
			t.Error("secret in", what)
		}
	}
	clean("connection", s)
	server := func() (conns, subs int, mem uint64, cpu float64) {
		t.Helper()
		r, e := sys.Run(s.ID, Command{Op: "VARZ"})
		var v struct {
			Data struct {
				Connections   int
				Subscriptions int
				Mem           uint64
				CPU           float64
			}
		}
		if e != nil || json.Unmarshal([]byte(r.Text), &v) != nil {
			t.Fatal(e)
		}
		return v.Data.Connections, v.Data.Subscriptions, v.Data.Mem, v.Data.CPU
	}
	for op := range monitors {
		r, e := sys.Run(s.ID, Command{Op: op})
		clean(op, r, e)
		if r.Total > 0 {
			full, e := sys.Full(s.ID, r.Ref)
			clean(op, full, e)
		}
	}
	c0, s0, m0, u0 := server()
	for i := 0; i < 100; i++ {
		var m Manager
		x, e := m.Open(context.Background(), Profile{Host: "127.0.0.1", Port: port, User: "app", Password: "s3cr3t-app"})
		if e != nil {
			t.Fatal(i, e)
		}
		r, e := m.Run(x.ID, Command{Op: "streams"})
		clean("session", x, r, e)
		m.Close(x.ID)
	}
	var m Manager
	_, e := m.Open(context.Background(), Profile{Host: "127.0.0.1", Port: port, User: "app", Password: "s3cr3t-wrong"})
	clean("error", e)
	if e == nil {
		t.Error("wrong password")
	}
	var c1, s1 int
	var m1 uint64
	var u1 float64
	for i := 0; i < 50; i++ {
		if c1, s1, m1, u1 = server(); c1 == c0 && s1 == s0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("server after 100 sessions: connections %d -> %d, subscriptions %d -> %d, memory %d -> %d, cpu %.1f%% -> %.1f%%", c0, c1, s0, s1, m0, m1, u0, u1)
	if c1 != c0 || s1 != s0 {
		t.Error("sockets or subscriptions left on the server")
	}
}
