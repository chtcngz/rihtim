package natsstudio

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func random(t *testing.T) *rand.Rand {
	seed := rand.Uint64()
	t.Logf("seed %d", seed)
	return rand.New(rand.NewPCG(seed, 1))
}

func noise(r *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.UintN(256))
	}
	return b
}

// Everything a plain client can see of a stream.
func everything(t *testing.T, j nats.JetStreamContext, name string) (list []nats.RawStreamMsg, state, config string, created time.Time) {
	t.Helper()
	info, e := j.StreamInfo(name, &nats.StreamInfoRequest{DeletedDetails: true})
	if e != nil {
		t.Fatal(e)
	}
	for i := info.State.FirstSeq; i <= info.State.LastSeq; i++ {
		m, e := j.GetMsg(name, i)
		if errors.Is(e, nats.ErrMsgNotFound) {
			continue
		}
		if e != nil {
			t.Fatal(i, e)
		}
		list = append(list, *m)
	}
	st := info.State
	c, _ := json.Marshal(info.Config)
	return list, fmt.Sprint(st.Msgs, st.Bytes, st.FirstSeq, st.LastSeq, st.Consumers, st.Deleted), string(c), info.Created
}

func confirm(t *testing.T, m *Manager, id string, c Command) Result {
	t.Helper()
	r, e := m.Run(id, c)
	if e != nil {
		t.Fatal(c.Op, "preview", e)
	}
	if r, e = m.Run(id, Command{Op: "commit", Name: r.Challenge}); e != nil {
		t.Fatal(c.Op, "commit", e)
	}
	return r
}

// Back up, delete, restore: the stream that comes back is the one that left.
func TestRestoreIsIdentical(t *testing.T) {
	port, _, j := local(t, "-js")
	rnd := random(t)
	if _, e := j.AddStream(&nats.StreamConfig{Name: "ALL", Subjects: []string{"all.>"}, Storage: nats.FileStorage, Description: "ş", MaxAge: 240 * time.Hour}); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 400; i++ {
		msg := nats.NewMsg(fmt.Sprintf("all.%d", rnd.IntN(9)))
		msg.Data = noise(rnd, rnd.IntN(16<<10))
		if i%3 == 0 {
			msg.Header.Add("K", strconv.Itoa(i))
			msg.Header.Add("K", "ş")
		}
		if _, e := j.PublishMsg(msg); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 60; i++ {
		j.DeleteMsg("ALL", rnd.Uint64N(400)+1)
	}
	for _, name := range []string{"half", "pending", "fresh"} {
		if _, e := j.AddConsumer("ALL", &nats.ConsumerConfig{Durable: name, AckPolicy: nats.AckExplicitPolicy, AckWait: time.Hour}); e != nil {
			t.Fatal(e)
		}
	}
	for name, ack := range map[string]bool{"half": true, "pending": false} {
		sub, e := j.PullSubscribe("", name, nats.Bind("ALL", name))
		if e != nil {
			t.Fatal(e)
		}
		got, e := sub.Fetch(50, nats.MaxWait(5*time.Second))
		if e != nil || len(got) != 50 {
			t.Fatal(name, len(got), e)
		}
		for _, x := range got {
			if ack {
				if e := x.AckSync(); e != nil {
					t.Fatal(e)
				}
			}
		}
	}
	where := func() string {
		out := ""
		for _, name := range []string{"half", "pending", "fresh"} {
			c, e := j.ConsumerInfo("ALL", name)
			if e != nil {
				t.Fatal(e)
			}
			conf, _ := json.Marshal(c.Config)
			out += fmt.Sprintln(name, c.AckFloor.Stream, c.AckFloor.Consumer, c.Delivered.Stream, c.Delivered.Consumer, c.NumPending, c.NumAckPending, string(conf))
		}
		return out
	}
	list, state, config, created := everything(t, j, "ALL")
	consumers := where()

	m, s := session1(t, Profile{Port: port, Write: true})
	path := filepath.Join(t.TempDir(), "all.rnats")
	if _, e := m.RunFile(s.ID, Command{Op: "snapshot", Stream: "ALL"}, path); e != nil {
		t.Fatal(e)
	}
	size, _ := os.Stat(path)
	t.Logf("%d records, %d byte archive", len(list), size.Size())
	confirm(t, m, s.ID, Command{Op: "deleteStream", Stream: "ALL"})
	if _, e := j.StreamInfo("ALL"); !errors.Is(e, nats.ErrStreamNotFound) {
		t.Fatal("not deleted", e)
	}
	r, e := m.RunFile(s.ID, Command{Op: "restore", Stream: "ALL"}, path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != nil {
		t.Fatal(e)
	}
	list2, state2, config2, created2 := everything(t, j, "ALL")
	// NATS 2.15 gives a restored stream a new creation time. Its own command
	// line tool shows the same. Earlier versions keep it.
	if strings.HasPrefix(s.Version, "2.15.") {
		if created2.Before(created) {
			t.Error("creation time went back", created, created2)
		}
	} else if !created.Equal(created2) {
		t.Error("creation time", created, created2)
	}
	if len(list) != len(list2) {
		t.Fatal("records", len(list), len(list2))
	}
	for i := range list {
		if !reflect.DeepEqual(list[i], list2[i]) {
			t.Fatalf("record %d differs", list[i].Sequence)
		}
	}
	if state != state2 || config != config2 {
		t.Errorf("stream differs\n%s\n%s\n%s\n%s", state, state2, config, config2)
	}
	if now := where(); now != consumers {
		t.Errorf("consumers differ\n%s\n%s", consumers, now)
	}
}

// One wrong byte anywhere, or a missing end, and nothing is restored.
func TestDamagedArchives(t *testing.T) {
	port, _, j := local(t, "-js")
	rnd := random(t)
	if _, e := j.AddStream(&nats.StreamConfig{Name: "D", Subjects: []string{"d"}, Storage: nats.FileStorage}); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 40; i++ {
		if _, e := j.Publish("d", noise(rnd, 500)); e != nil {
			t.Fatal(e)
		}
	}
	m, s := session1(t, Profile{Port: port, Write: true})
	dir := t.TempDir()
	good := filepath.Join(dir, "good.rnats")
	if _, e := m.RunFile(s.ID, Command{Op: "snapshot", Stream: "D"}, good); e != nil {
		t.Fatal(e)
	}
	confirm(t, m, s.ID, Command{Op: "deleteStream", Stream: "D"})
	data, e := os.ReadFile(good)
	if e != nil {
		t.Fatal(e)
	}
	try := func(what string, b []byte, name string) {
		t.Helper()
		path := filepath.Join(dir, "bad.rnats")
		if e := os.WriteFile(path, b, 0o600); e != nil {
			t.Fatal(e)
		}
		if r, e := m.RunFile(s.ID, Command{Op: "restore", Stream: name}, path); e == nil {
			t.Errorf("%s accepted: %q", what, r.Challenge)
		}
	}
	at := []int{0, 1, len(archiveMagic), len(archiveMagic) + 3, len(archiveMagic) + 4, len(data) - 33, len(data) - 32, len(data) - 1}
	for i := 0; i < 150; i++ {
		at = append(at, rnd.IntN(len(data)))
	}
	for _, i := range at {
		b := bytes.Clone(data)
		b[i] ^= 1 << rnd.UintN(8)
		try(fmt.Sprintf("flipped byte %d", i), b, "D")
	}
	for i := 0; i < 40; i++ {
		n := rnd.IntN(len(data))
		try(fmt.Sprintf("cut at %d", n), data[:n], "D")
	}
	try("extra byte", append(bytes.Clone(data), 0), "D")
	try("another name", data, "OTHER")
	// Changed between preview and confirmation.
	path := filepath.Join(dir, "late.rnats")
	os.WriteFile(path, data, 0o600)
	r, e := m.RunFile(s.ID, Command{Op: "restore", Stream: "D"}, path)
	if e != nil {
		t.Fatal(e)
	}
	b := bytes.Clone(data)
	b[len(b)/2] ^= 1
	os.WriteFile(path, b, 0o600)
	if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e == nil {
		t.Error("changed archive restored")
	}
	for name := range j.StreamNames() {
		t.Error("left behind", name)
	}
	r, e = m.RunFile(s.ID, Command{Op: "restore", Stream: "D"}, good)
	if e == nil {
		_, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge})
	}
	if e != nil {
		t.Fatal("the undamaged archive", e)
	}
}

// Random changes to a bucket against a model kept here and a plain client.
func TestRandomKeyChanges(t *testing.T) {
	port, _, j := local(t, "-js")
	rnd := random(t)
	kv, e := j.CreateKeyValue(&nats.KeyValueConfig{Bucket: "m", History: 64})
	if e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port, Write: true})
	type entry struct {
		rev  uint64
		op   string
		data []byte
	}
	model := map[string][]entry{}
	keys := []string{"a", "a.b", "A", "x-1", "x_1", "k=v/z"}
	refused := 0
	for i := 0; i < 120; i++ {
		key := keys[rnd.IntN(len(keys))]
		var last entry
		if h := model[key]; len(h) > 0 {
			last = h[len(h)-1]
		}
		op := []string{"putKey", "putKey", "putKey", "deleteKey", "purgeKey"}[rnd.IntN(5)]
		if last.rev == 0 {
			op = "putKey"
		}
		// Now and then somebody else is first, or the revision is a guess.
		rev, stale := last.rev, rnd.IntN(5) == 0
		if stale {
			rev += rnd.Uint64N(3) + 1
		}
		body := noise(rnd, rnd.IntN(200))
		c := Command{Op: op, Stream: "m", Name: key, Sequence: strconv.FormatUint(rev, 10)}
		if op == "putKey" {
			c.Body, c.Binary = base64.StdEncoding.EncodeToString(body), true
		}
		r, e := m.Run(s.ID, c)
		if stale {
			if e == nil {
				t.Fatalf("%s %s accepted revision %d of %d", op, key, rev, last.rev)
			}
			refused++
			continue
		}
		if e != nil {
			t.Fatal(op, key, e)
		}
		if rnd.IntN(6) == 0 {
			n, e := kv.Put(key, []byte("other"))
			if e != nil {
				t.Fatal(e)
			}
			model[key] = append(model[key], entry{n, "PUT", []byte("other")})
			if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e == nil {
				t.Fatal("overwrote another client's value")
			}
			refused++
			continue
		}
		if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != nil {
			t.Fatal(op, key, e)
		}
		n, e := j.StreamInfo("KV_m")
		if e != nil {
			t.Fatal(e)
		}
		switch op {
		case "putKey":
			model[key] = append(model[key], entry{n.State.LastSeq, "PUT", body})
		case "deleteKey":
			model[key] = append(model[key], entry{n.State.LastSeq, "DEL", nil})
		case "purgeKey":
			model[key] = []entry{{n.State.LastSeq, "PURGE", nil}}
		}
	}
	for key, want := range model {
		var got []Row
		for next := "1"; ; {
			r, e := m.Run(s.ID, Command{Op: "history", Stream: "m", Name: key, Sequence: next})
			if e != nil {
				break
			}
			got = append(got, r.Rows...)
			next = r.Next
		}
		plain, e := kv.History(key)
		if e != nil || len(got) != len(want) || len(plain) != len(want) {
			t.Fatalf("%s: panel %d, client %d, expected %d: %v", key, len(got), len(plain), len(want), e)
		}
		for i, w := range want {
			if got[i].Seq != strconv.FormatUint(w.rev, 10) || got[i].Operation != w.op || got[i].Size != strconv.Itoa(len(w.data)) ||
				plain[i].Revision() != w.rev || !bytes.Equal(plain[i].Value(), w.data) {
				t.Errorf("%s revision %d differs: %+v", key, w.rev, got[i])
			}
		}
	}
	t.Logf("%d stale changes refused", refused)
	if refused == 0 {
		t.Error("no conflict was tried")
	}
}

// Messages that arrive after the preview are not part of what was confirmed.
func TestPurgeWhileOthersWrite(t *testing.T) {
	port, nc, j := local(t, "-js")
	if _, e := j.AddStream(&nats.StreamConfig{Name: "P", Subjects: []string{"p"}, Storage: nats.MemoryStorage}); e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port, Write: true})
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(time.Duration(i%9) * 5 * time.Millisecond):
				nc.Publish("p", []byte("x"))
			}
		}
	}()
	defer func() { close(stop); wg.Wait() }()
	done, refused, unsure := 0, 0, 0
	// A slow machine needs more rounds until both outcomes occurred.
	for i := 0; i < 150 || (done == 0 || refused == 0) && i < 3000; i++ {
		info, e := j.StreamInfo("P")
		if e != nil {
			t.Fatal(e)
		}
		last := info.State.LastSeq
		if last == 0 {
			continue
		}
		r, e := m.Run(s.ID, Command{Op: "purge", Stream: "P", Sequence: strconv.FormatUint(last, 10)})
		if e != nil {
			refused++
			continue
		}
		_, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge})
		switch {
		case e == nil:
			done++
		case e == changed:
			refused++
		default:
			unsure++
		}
		// Whatever was reported, nothing newer than the preview is gone.
		now, e := j.StreamInfo("P")
		if e != nil {
			t.Fatal(e)
		}
		if now.State.FirstSeq > last+1 {
			t.Fatalf("confirmed up to %d, stream starts at %d", last, now.State.FirstSeq)
		}
		if now.State.LastSeq > last && now.State.Msgs < now.State.LastSeq-last {
			t.Fatal("newer messages lost")
		}
	}
	t.Logf("purged %d, refused %d, unsure %d", done, refused, unsure)
	// A newer message is no sign that the older ones are still there.
	if unsure > 0 {
		t.Error("a finished purge was called uncertain")
	}
	if done == 0 || refused == 0 {
		t.Error("both outcomes have to occur to prove anything")
	}
}
