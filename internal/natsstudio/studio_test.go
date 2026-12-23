package natsstudio

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

const prefix = `{"type":"io.nats.jetstream.api.v1.stream_list_response","offset":0,"total":1,`
const record = `"streams":[{"config":{"name":"orders"},"state":{"messages":2,"bytes":120,"first_seq":9007199254740993,"last_seq":18446744073709551615,"consumer_count":0}}]}`

func TestInventory(t *testing.T) {
	rows, status := inventory(func(int) ([]byte, error) { return []byte(prefix + record), nil }, nil)
	if status != "ok" || len(rows) != 1 || rows[0].First != "9007199254740993" || rows[0].Last != "18446744073709551615" || rows[0].Messages != "2" {
		t.Fatal(status, rows)
	}
	for input, want := range map[string]string{
		"{}":                                    "invalid",
		prefix + `"streams":[]}`:                "incomplete",
		prefix + `"missing":["lost"],` + record: "incomplete",
		strings.Replace(prefix+record, "consumer_count", "unknown", 1): "invalid",
		strings.Replace(prefix+record, "total\":1", "total\":1025", 1): "limit",
		`{"error":{"err_code":10039}}`:                                 "disabled",
		`{"error":{"code":403}}`:                                       "denied",
	} {
		rows, got := inventory(func(int) ([]byte, error) { return []byte(input), nil }, nil)
		if got != want || rows != nil {
			t.Fatal(input, got, rows)
		}
	}
}

func TestPages(t *testing.T) {
	first := strings.Replace(prefix, `"total":1`, `"total":2`, 1)
	next := strings.Replace(first, `"offset":0`, `"offset":1`, 1)
	for _, tc := range []struct{ second, status string }{
		{next + strings.Replace(record, "orders", "other", 1), "ok"},
		{next + record, "incomplete"}, {first + record, "incomplete"},
		{strings.Replace(next+record, `"total":2`, `"total":3`, 1), "incomplete"},
		{"", "timeout"},
	} {
		rows, status := inventory(func(offset int) ([]byte, error) {
			if offset == 0 {
				return []byte(first + record), nil
			}
			if tc.second == "" {
				return nil, context.DeadlineExceeded
			}
			return []byte(tc.second), nil
		}, func() ([]byte, error) {
			return []byte(`{"type":"io.nats.jetstream.api.v1.stream_names_response","total":2,"offset":0,"streams":["orders","other"]}`), nil
		})
		if status != tc.status || (status == "ok" && len(rows) != 2) || (status != "ok" && rows != nil) {
			t.Fatal(status, rows)
		}
	}
}

func TestInvalidPort(t *testing.T) {
	for _, p := range []int{0, -1, 65536} {
		if _, err := Read(context.Background(), p); err == nil {
			t.Fatal(p)
		}
	}
}

// Use a disposable local server only. No credentials or existing data involved.
func TestDockerInventory(t *testing.T) {
	port := testServer(t, nil, []string{"-js"})
	var err error
	ctx := context.Background()
	var r Report
	for i := 0; i < 30; i++ {
		r, err = Read(ctx, port)
		if err == nil && r.Status == "ok" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil || r.Status != "ok" || len(r.Streams) != 0 {
		t.Fatal(err, r)
	}
	nc, err := nats.Connect(fmt.Sprintf("nats://127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = js.AddStream(&nats.StreamConfig{Name: "orders", Subjects: []string{"orders"}, Retention: nats.WorkQueuePolicy}); err != nil {
		t.Fatal(err)
	}
	if _, err = js.Publish("orders", []byte("test")); err != nil {
		t.Fatal(err)
	}
	r, err = Read(ctx, port)
	if err != nil || r.Status != "ok" || len(r.Streams) != 1 || r.Streams[0].Messages != "1" || r.Streams[0].Consumers != "0" || r.ServerID != nc.ConnectedServerId() {
		t.Fatal(err, r)
	}
	info, err := js.StreamInfo("orders")
	if err != nil || info.State.Msgs != 1 || info.State.Consumers != 0 {
		t.Fatal(err, info)
	}
	// Cross the server's page boundary with empty streams as well.
	for i := 0; i < 260; i++ {
		name := fmt.Sprintf("test_%03d", i)
		if _, err := js.AddStream(&nats.StreamConfig{Name: name, Subjects: []string{name}, Storage: nats.MemoryStorage}); err != nil {
			t.Fatal(err)
		}
	}
	reads := 1
	if os.Getenv("RIHTIM_NATS_LOAD") == "1" {
		reads = 100
	}
	begin := time.Now()
	for i := 0; i < reads; i++ {
		r, err = Read(ctx, port)
		if err != nil || r.Status != "ok" || len(r.Streams) != 261 {
			t.Fatal(err, r.Status, len(r.Streams))
		}
		for _, s := range r.Streams {
			want := "0"
			if s.Name == "orders" {
				want = "1"
			}
			if s.Messages != want || s.Consumers != "0" {
				t.Fatal(s)
			}
		}
	}
	t.Logf("%d inventories of 261 streams averaged %v per read", reads, time.Since(begin)/time.Duration(reads))
	if reads > 1 {
		measureStudio(t, port)
	}
	t.Run("studio", func(t *testing.T) { exerciseStudio(t, port, nc) })
}
