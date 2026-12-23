package natsstudio

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/nats-io/nats.go"
)

// Random records, read page by page through the panel and one by one through
// a plain client. Nothing may be missing, repeated or different.
func TestEveryRecordAsStored(t *testing.T) {
	port, _, j := local(t, "-js")
	seed := rand.Uint64()
	t.Logf("seed %d", seed)
	rnd := rand.New(rand.NewPCG(seed, 1))
	if _, e := j.AddStream(&nats.StreamConfig{Name: "R", Subjects: []string{"r.>"}}); e != nil {
		t.Fatal(e)
	}
	texts := []string{"", "a\r\nb", "\n", "\x00", "ş😀\u202e", `{"n":18446744073709551615}`, "\\u003c<", "\xff\xfe", " x "}
	for i := 0; i < 160; i++ {
		msg := nats.NewMsg(fmt.Sprintf("r.%d.%d", rnd.IntN(4), rnd.IntN(3)))
		msg.Data = []byte(texts[rnd.IntN(len(texts))])
		if rnd.IntN(3) == 0 {
			msg.Data = make([]byte, rnd.IntN(3000))
			for k := range msg.Data {
				msg.Data[k] = byte(rnd.UintN(256))
			}
		}
		if rnd.IntN(2) == 0 {
			msg.Header.Add("H", strconv.Itoa(i))
			msg.Header.Add("H", "ş")
		}
		if _, e := j.PublishMsg(msg); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 30; i++ {
		j.DeleteMsg("R", rnd.Uint64N(160)+1)
	}
	m, s := session1(t, Profile{Port: port})
	for _, filter := range []string{"", "r.1.>", "r.*.2"} {
		var want []*nats.RawStreamMsg
		for i := uint64(1); i <= 160; i++ {
			raw, e := j.GetMsg("R", i)
			if e == nats.ErrMsgNotFound {
				continue
			}
			if e != nil {
				t.Fatal(e)
			}
			if filter == "" || filter == "r.1.>" && raw.Subject[2] == '1' || filter == "r.*.2" && raw.Subject[4] == '2' {
				want = append(want, raw)
			}
		}
		n := 0
		for next := "1"; ; {
			r, e := m.Run(s.ID, Command{Op: "browse", Stream: "R", Sequence: next, Subject: filter})
			if e != nil {
				if n != len(want) {
					t.Fatalf("filter %q ended after %d of %d: %v", filter, n, len(want), e)
				}
				break
			}
			var page struct {
				Messages []struct {
					Seq           uint64
					Subject, Data string
					Hdrs          []byte
				}
			}
			full, e := m.Full(s.ID, r.Ref)
			if e != nil {
				full = r.Text
			}
			if e := json.Unmarshal([]byte(full), &page); e != nil || len(page.Messages) != len(r.Rows) {
				t.Fatal("page", e, len(page.Messages), len(r.Rows))
			}
			for i, got := range page.Messages {
				if n >= len(want) {
					t.Fatal("more records than stored")
				}
				raw, row := want[n], r.Rows[i]
				data, e := base64.StdEncoding.DecodeString(got.Data)
				if e != nil || got.Seq != raw.Sequence || got.Subject != raw.Subject || !bytes.Equal(data, raw.Data) {
					t.Fatalf("filter %q record %d differs", filter, raw.Sequence)
				}
				if row.Seq != strconv.FormatUint(raw.Sequence, 10) || row.Subject != raw.Subject || row.Size != strconv.Itoa(len(raw.Data)) ||
					!row.Binary && !row.Cut && row.Body != string(raw.Data) || row.Cut && !bytes.HasPrefix(raw.Data, []byte(row.Body)) {
					t.Fatalf("line %d differs: %+v", raw.Sequence, row)
				}
				if v := raw.Header.Values("H"); len(v) == 2 && row.Headers != "H: "+v[0]+"\r\nH: "+v[1] || len(v) == 0 && row.Headers != "" {
					t.Fatalf("headers of %d differ: %q", raw.Sequence, row.Headers)
				}
				n++
			}
			next = r.Next
		}
	}
}

// What is written arrives byte for byte, under exactly the given name.
func TestOddNamesAndBytes(t *testing.T) {
	port, _, j := local(t, "-js")
	store, e := j.CreateObjectStore(&nats.ObjectStoreConfig{Bucket: "o"})
	if e != nil {
		t.Fatal(e)
	}
	m, s := session1(t, Profile{Port: port, Write: true})
	names := []string{"ab", "a\nb", "a\r\nb", " ab", "ab ", "a\tb", "ş/😀", `q"<&'`}
	for i, name := range names {
		body := []byte(fmt.Sprintf("%d\r\n\x00\xff", i))
		r, e := m.Run(s.ID, Command{Op: "putObject", Stream: "o", Name: name, Body: base64.StdEncoding.EncodeToString(body), Binary: true})
		if e != nil {
			t.Fatalf("%q: %v", name, e)
		}
		if _, e = m.Run(s.ID, Command{Op: "commit", Name: r.Challenge}); e != nil {
			t.Fatalf("%q: %v", name, e)
		}
	}
	r, e := m.Run(s.ID, Command{Op: "objects", Stream: "o"})
	if e != nil || len(r.Items) != len(names) {
		t.Fatal("index", e, r.Items)
	}
	for i, name := range names {
		got, e := store.GetBytes(name)
		if e != nil || string(got) != fmt.Sprintf("%d\r\n\x00\xff", i) {
			t.Errorf("%q holds %q: %v", name, got, e)
		}
	}
}
