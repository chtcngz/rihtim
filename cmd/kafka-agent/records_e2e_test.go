//go:build e2e

package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

func startBroker(t *testing.T) (string, string) {
	t.Helper()
	docker := func(args ...string) string {
		t.Helper()
		b, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		return strings.TrimSpace(string(b))
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	ln.Close()
	name := fmt.Sprintf("rihtim-read-%d", time.Now().UnixNano())
	docker("network", "create", name)
	t.Cleanup(func() { docker("network", "rm", name) })
	id := docker("run", "-d", "--network", name, "-p", address+":9092",
		"-e", "KAFKA_NODE_ID=1", "-e", "KAFKA_PROCESS_ROLES=broker,controller",
		"-e", "KAFKA_LISTENERS=INTERNAL://0.0.0.0:29092,PLAINTEXT://0.0.0.0:9092,CONTROLLER://localhost:9093",
		"-e", "KAFKA_ADVERTISED_LISTENERS=INTERNAL://localhost:29092,PLAINTEXT://"+address,
		"-e", "KAFKA_INTER_BROKER_LISTENER_NAME=INTERNAL", "-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=INTERNAL:PLAINTEXT,PLAINTEXT:PLAINTEXT,CONTROLLER:PLAINTEXT",
		"-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER", "-e", "KAFKA_CONTROLLER_QUORUM_VOTERS=1@localhost:9093",
		"-e", "KAFKA_TRANSACTION_STATE_LOG_MIN_ISR=1", "-e", "KAFKA_TRANSACTION_STATE_LOG_REPLICATION_FACTOR=1", "-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1",
		"-e", "KAFKA_LOG_CLEANER_BACKOFF_MS=500", "-e", "KAFKA_LOG_CLEANER_MIN_CLEANABLE_RATIO=0.01", "apache/kafka:3.9.1")
	t.Cleanup(func() { docker("rm", "-fv", id) })
	return id, address
}

func TestKafkaReadCommittedAndCompression(t *testing.T) {
	_, address := startBroker(t)
	name := "transactions"
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()

	opts := []kgo.Opt{kgo.SeedBrokers(address)}
	cl, err := kgo.NewClient(append(opts, kgo.TransactionalID(name), kgo.ProducerBatchCompression(kgo.ZstdCompression()), kgo.ProducerBatchMaxBytes(8<<20))...)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	admin := kadm.NewClient(cl)
	compact, segment, maxBytes := "compact", "200", "8388608"
	for i := 0; i < 30; i++ {
		if cl.Ping(ctx) == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if _, e := admin.CreateTopic(ctx, 1, 1, map[string]*string{"cleanup.policy": &compact, "segment.ms": &segment, "max.message.bytes": &maxBytes}, "records"); e != nil {
		t.Fatal(e)
	}
	send := func(value []byte, commit kgo.TransactionEndTry) int64 {
		t.Helper()
		if e := cl.BeginTransaction(); e != nil {
			t.Fatal(e)
		}
		r, e := cl.ProduceSync(ctx, &kgo.Record{Topic: "records", Key: []byte("same"), Value: value}).First()
		if e != nil {
			t.Fatal(e)
		}
		if e = cl.EndTransaction(ctx, commit); e != nil {
			t.Fatal(e)
		}
		return r.Offset
	}
	send([]byte("aborted"), kgo.TryAbort)
	send([]byte("visible"), kgo.TryCommit)
	read := func(start string) page {
		t.Helper()
		// The marker is written shortly after EndTransaction returns. Until
		// then the page must say that something is pending.
		for range 100 {
			p, e := readPage(ctx, admin, opts, "records", 0, start)
			if e == nil && p.Pending == "0" {
				return p
			}
			// Before its marker, a record lies past the readable end.
			if e != nil && !strings.Contains(e.Error(), "offset outside") {
				t.Fatal(e)
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the transaction stayed pending")
		return page{}
	}
	p := read("first")
	if len(p.Records) != 1 || string(p.Records[0].Value) != "visible" {
		t.Fatalf("transaction isolation: %+v", p)
	}
	time.Sleep(time.Second)
	large := bytes.Repeat([]byte("large"), 500000)
	n := send(large, kgo.TryCommit)
	p = read(fmt.Sprint(n))
	if len(p.Records) != 1 || !bytes.Equal(p.Records[0].Value, large) {
		t.Fatal("large compressed record mismatch")
	}
	n = send(make([]byte, 5<<20), kgo.TryCommit)
	for i := 0; ; i++ {
		p, e := readPage(ctx, admin, opts, "records", 0, fmt.Sprint(n))
		if e != nil && strings.Contains(e.Error(), "display limit") {
			break
		}
		// Only a transaction still waiting for its marker may be read again.
		waiting := e == nil && p.Pending != "0" && len(p.Records) == 0 || e != nil && strings.Contains(e.Error(), "offset outside")
		if !waiting || i == 100 {
			t.Fatalf("oversize error %v %+v", e, p)
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(time.Second)
	send([]byte("latest"), kgo.TryCommit)
	time.Sleep(time.Second)
	n = send([]byte("current"), kgo.TryCommit)
	for i := 0; i < 25; i++ {
		p, e := readPage(ctx, admin, opts, "records", 0, "first")
		if e == nil && len(p.Records) > 0 && (p.Records[0].Offset == fmt.Sprint(n-2) || p.Records[0].Offset == fmt.Sprint(n)) {
			for _, r := range p.Records {
				if string(r.Value) == "aborted" || string(r.Value) == "visible" {
					t.Fatal("stale record after compaction")
				}
			}
			t.Log("compaction gap verified at", p.Records[0].Offset)
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatal("compaction not observed")
}

// Bytes as Java's BytesDeserializer prints them, for the comparison below.
func javaBytes(b []byte) string {
	if b == nil {
		return "null"
	}
	var s strings.Builder
	for _, c := range b {
		if c >= ' ' && c <= '~' && c != '\\' {
			s.WriteByte(c)
		} else {
			fmt.Fprintf(&s, `\x%02X`, c)
		}
	}
	return s.String()
}

// Every page must equal what Kafka's own read_committed consumer returns, an
// open transaction must be announced, and a removed range must be refused.
func TestKafkaAgainstJavaConsumer(t *testing.T) {
	id, address := startBroker(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	opts := []kgo.Opt{kgo.SeedBrokers(address)}
	tx, err := kgo.NewClient(append(opts, kgo.TransactionalID("writer"), kgo.TransactionTimeout(10*time.Minute))...)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	plain, err := kgo.NewClient(opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	admin := kadm.NewClient(plain)
	for i := 0; i < 40 && plain.Ping(ctx) != nil; i++ {
		time.Sleep(time.Second)
	}
	if _, err := admin.CreateTopic(ctx, 1, 1, nil, "mixed"); err != nil {
		t.Fatal(err)
	}
	record := func(i int) *kgo.Record {
		r := &kgo.Record{Topic: "mixed", Key: []byte{byte(i), 0, 255, '\\'}, Value: []byte(fmt.Sprintf("değer-%d\n", i)), Headers: []kgo.RecordHeader{{Key: "h", Value: []byte{byte(i), 200}}, {Key: "h", Value: []byte("again")}}}
		switch i % 7 {
		case 0:
			r.Value = nil
		case 1:
			r.Key = nil
		case 2:
			r.Value, r.Headers = []byte{}, nil
		}
		return r
	}
	for i := 0; i < 180; {
		if err := tx.BeginTransaction(); err != nil {
			t.Fatal(err)
		}
		commit := i%4 != 0
		for n := i + 9; i < n; i++ {
			if err := tx.ProduceSync(ctx, record(i)).FirstErr(); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.EndTransaction(ctx, kgo.TransactionEndTry(commit)); err != nil {
			t.Fatal(err)
		}
	}
	readAll := func() ([]string, page) {
		var got []string
		p := page{Next: "first"}
		for p.Next != p.End {
			next, err := readPage(ctx, admin, opts, "mixed", 0, p.Next)
			if err != nil {
				t.Fatal(err)
			}
			p = next
			for _, r := range p.Records {
				headers := []string{}
				for _, h := range r.Headers {
					headers = append(headers, h.Key+":"+javaBytes(h.Value))
				}
				if len(headers) == 0 {
					headers = []string{"NO_HEADERS"}
				}
				got = append(got, strings.Join([]string{"Offset:" + r.Offset, strings.Join(headers, ","), javaBytes(r.Key), javaBytes(r.Value)}, "|"))
			}
		}
		return got, p
	}
	// The commit marker is written shortly after EndTransaction returns.
	settled := func() ([]string, page) {
		for range 50 {
			if _, p := readAll(); p.Pending == "0" {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		return readAll()
	}
	got, p := settled()
	if p.Pending != "0" {
		t.Error("nothing is pending yet:", p.Pending)
	}
	bytesType := "org.apache.kafka.common.serialization.BytesDeserializer"
	out, err := exec.Command("docker", "exec", id, "/opt/kafka/bin/kafka-console-consumer.sh", "--bootstrap-server", "localhost:29092", "--topic", "mixed", "--partition", "0", "--offset", "earliest",
		"--isolation-level", "read_committed", "--timeout-ms", "6000", "--property", "print.offset=true", "--property", "print.key=true", "--property", "print.headers=true", "--property", "key.separator=|",
		"--property", "key.deserializer="+bytesType, "--property", "value.deserializer="+bytesType, "--property", "headers.deserializer="+bytesType).Output()
	if err != nil {
		t.Log("consumer:", err)
	}
	want := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(want) != len(got) || len(got) == 0 || len(got) == 180 {
		t.Fatalf("agent %d records, Java consumer %d", len(got), len(want))
	}
	for i := range want {
		if strings.TrimSuffix(want[i], "\r") != got[i] {
			t.Fatalf("record %d\n java  %s\n agent %s", i, want[i], got[i])
		}
	}
	t.Log(len(got), "records, keys, values and headers equal to the Java consumer")

	// An open transaction hides itself and everything committed after it.
	if err := tx.BeginTransaction(); err != nil {
		t.Fatal(err)
	}
	if err := tx.ProduceSync(ctx, record(500)).FirstErr(); err != nil {
		t.Fatal(err)
	}
	if err := plain.ProduceSync(ctx, record(501), record(502)).FirstErr(); err != nil {
		t.Fatal(err)
	}
	during, p := readAll()
	if len(during) != len(got) || p.Pending != "3" {
		t.Errorf("open transaction: %d records, pending %q", len(during), p.Pending)
	}
	if err := tx.EndTransaction(ctx, kgo.TryCommit); err != nil {
		t.Fatal(err)
	}
	if after, p := settled(); len(after) != len(got)+3 || p.Pending != "0" {
		t.Errorf("after commit: %d records, pending %q", len(after), p.Pending)
	}

	// Retention removes the range a page was about to read.
	var cut kadm.Offsets
	cut.AddOffset("mixed", 0, 100, -1)
	if _, err := admin.DeleteRecords(ctx, cut); err != nil {
		t.Fatal(err)
	}
	if p, err := readPage(ctx, admin, opts, "mixed", 0, "50"); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Errorf("removed range: %+v %v", p, err)
	}
	if p, err := readPage(ctx, admin, opts, "mixed", 0, "first"); err != nil || p.Start != "100" {
		t.Errorf("after retention: %s %v", p.Start, err)
	}
}
