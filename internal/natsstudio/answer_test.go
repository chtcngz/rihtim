package natsstudio

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nats-io/nats.go"
)

// Every answer that crosses the bridge costs the webview several times its
// size, so large ones stay here and only their beginning is sent.
func TestLargeAnswerStaysInGo(t *testing.T) {
	port, _, j := local(t, "-js")
	if _, e := j.AddStream(&nats.StreamConfig{Name: "BIG", Subjects: []string{"big"}}); e != nil {
		t.Fatal(e)
	}
	body := []byte(strings.Repeat("ğ€😀<", 80000))
	for _, b := range [][]byte{body, {0, 255}, nil} {
		if _, e := j.Publish("big", b); e != nil {
			t.Fatal(e)
		}
	}
	m, s := session1(t, Profile{Port: port})
	read := func(seq string) Result {
		t.Helper()
		r, e := m.Run(s.ID, Command{Op: "message", Stream: "BIG", Sequence: seq})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	r := read("1")
	if n := utf8.RuneCountInString(r.Text); n != maxShown || !utf8.ValidString(r.Text) || r.Total <= n || !r.Save {
		t.Fatal("cut", n, r.Total, r.Save)
	}
	full, e := m.Full(s.ID, r.Ref)
	if e != nil || utf8.RuneCountInString(full) != r.Total || !strings.HasPrefix(full, r.Text) {
		t.Fatal("full text", e)
	}
	var got stored
	if json.Unmarshal([]byte(full), &got) != nil || !bytes.Equal(got.Data, body) {
		t.Fatal("full text is not the message")
	}
	if b, e := m.Payload(s.ID, r.Ref); e != nil || !bytes.Equal(b, body) {
		t.Fatal("payload", e)
	}
	old := r.Ref
	r = read("2")
	if r.Total != 0 || !r.Save {
		t.Fatal("small message", r.Total, r.Save)
	}
	if b, e := m.Payload(s.ID, r.Ref); e != nil || !bytes.Equal(b, []byte{0, 255}) {
		t.Fatal("binary payload", b, e)
	}
	// What is on screen is what is saved, never a later or earlier answer.
	if _, e := m.Payload(s.ID, old); e != changed {
		t.Fatal("old answer", e)
	}
	if _, e := m.Full(s.ID, old); e != changed {
		t.Fatal("old answer", e)
	}
	r = read("3")
	if b, e := m.Payload(s.ID, r.Ref); e != nil || len(b) != 0 {
		t.Fatal("empty payload", e)
	}
	if r, e = m.Run(s.ID, Command{Op: "stream", Stream: "BIG"}); e != nil || r.Save {
		t.Fatal("nothing to save", e)
	}
	m.Close(s.ID)
	if _, e := m.Payload(s.ID, r.Ref); e != closed {
		t.Fatal("closed session", e)
	}
}

func TestIndexPages(t *testing.T) {
	port, nc, j := local(t, "-js")
	if _, e := j.CreateKeyValue(&nats.KeyValueConfig{Bucket: "kv", Storage: nats.MemoryStorage}); e != nil {
		t.Fatal(e)
	}
	store, e := j.CreateObjectStore(&nats.ObjectStoreConfig{Bucket: "obj", Storage: nats.MemoryStorage})
	if e != nil {
		t.Fatal(e)
	}
	const keys, objects = 2500, 1100
	for i := 0; i < keys; i++ {
		nc.Publish(fmt.Sprintf("$KV.kv.k%d", i), []byte("v"))
	}
	nc.Flush()
	for i := 0; i < objects; i++ {
		if _, e := store.PutString(fmt.Sprintf("file %d", i), ""); e != nil {
			t.Fatal(e)
		}
	}
	m, s := session1(t, Profile{Port: port})
	for _, tc := range []struct {
		op, bucket string
		want       int
	}{{"keys", "kv", keys}, {"objects", "obj", objects}} {
		seen, offset, pages := map[string]bool{}, "", 0
		for {
			r, e := m.Run(s.ID, Command{Op: tc.op, Stream: tc.bucket, Offset: offset})
			if e != nil {
				t.Fatal(e)
			}
			if len(r.Items) > maxItems {
				t.Fatal("page size", len(r.Items))
			}
			for _, k := range r.Items {
				if seen[k] {
					t.Fatal("twice", k)
				}
				seen[k] = true
			}
			pages++
			if r.Next == "" {
				break
			}
			offset = r.Next
		}
		if len(seen) != tc.want || pages != (tc.want+maxItems-1)/maxItems {
			t.Error(tc.op, len(seen), pages)
		}
	}
}
