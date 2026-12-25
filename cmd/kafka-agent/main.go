// Kafka agent runs only inside the selected workspace network.
package main

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/fault"
	"github.com/chtcngz/rihtim/internal/forward"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

//go:embed index.html *.js ui.css
var assets embed.FS

func options() ([]kgo.Opt, error) {
	broker := os.Getenv("KAFKA_BROKERS")
	if broker == "" {
		return nil, errors.New("missing broker")
	}
	opts := []kgo.Opt{kgo.SeedBrokers(strings.Split(broker, ",")...), kgo.ClientID("rihtim-inspect"), kgo.RequestRetries(2)}
	var conf *tls.Config
	if ca := os.Getenv("RIHTIM_CA"); ca != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(ca)) {
			return nil, errors.New("invalid broker CA PEM")
		}
		conf = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
		if os.Getenv("RIHTIM_CERT") != "" || os.Getenv("RIHTIM_KEY") != "" {
			cert, err := tls.X509KeyPair([]byte(os.Getenv("RIHTIM_CERT")), []byte(os.Getenv("RIHTIM_KEY")))
			if err != nil {
				return nil, errors.New("invalid client certificate or key")
			}
			conf.Certificates = []tls.Certificate{cert}
		}
	}
	opts = append(opts, kgo.Dialer(brokerDialer(os.Getenv("RIHTIM_OWN_BROKER"), conf, (&net.Dialer{}).DialContext)))
	if os.Getenv("KAFKA_SASL_ENABLED") == "true" {
		a := scram.Auth{User: os.Getenv("KAFKA_SASL_USERNAME"), Pass: os.Getenv("KAFKA_SASL_PASSWORD")}
		switch os.Getenv("KAFKA_SASL_MECHANISM") {
		case "PLAIN":
			opts = append(opts, kgo.SASL(plain.Auth{User: a.User, Pass: a.Pass}.AsMechanism()))
		case "SCRAM-SHA-256":
			opts = append(opts, kgo.SASL(a.AsSha256Mechanism()))
		case "SCRAM-SHA-512":
			opts = append(opts, kgo.SASL(a.AsSha512Mechanism()))
		default:
			return nil, errors.New("unsupported SASL mechanism")
		}
	}
	return opts, nil
}

// withSeeds adds the brokers the cluster names now, so that a new connection
// still works when the broker the session was opened on is down.
func withSeeds(opts []kgo.Opt, known kadm.BrokerDetails) []kgo.Opt {
	seeds := strings.Split(os.Getenv("KAFKA_BROKERS"), ",")
	for _, b := range known {
		if at := net.JoinHostPort(b.Host, strconv.Itoa(int(b.Port))); !slices.Contains(seeds, at) {
			seeds = append(seeds, at)
		}
	}
	return append(opts[:len(opts):len(opts)], kgo.SeedBrokers(seeds...))
}

func main() {
	// The same image carries the chaos tests' relay (internal/lab): it is on every engine it is needed on.
	if len(os.Args) == 3 && os.Args[1] == "relay" {
		if err := fault.Run(context.Background(), os.Stdin, os.Stdout, os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	// And the way to a NATS whose port is not published (internal/explorer, Forward).
	if len(os.Args) == 3 && os.Args[1] == "forward" {
		ln, err := net.Listen("tcp", ":8080")
		if err != nil {
			log.Fatal(err)
		}
		log.Fatal(forward.Serve(ln, os.Getenv("RIHTIM_TOKEN"), os.Args[2]))
	}
	opts, err := options()
	if err != nil {
		log.Fatal(err)
	}
	if _, err := registryClient(os.Getenv("RIHTIM_REGISTRY_CA")); err != nil {
		log.Fatal(err)
	}
	client, err := kgo.NewClient(opts...)
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()
	s := &http.Server{Addr: ":8080", Handler: handler(os.Getenv("RIHTIM_TOKEN"), kadm.NewClient(client), opts), ReadHeaderTimeout: 4 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second}
	log.Fatal(s.ListenAndServe())
}

func handler(token string, admin *kadm.Client, opts []kgo.Opt) http.Handler {
	slots := make(chan struct{}, 2)
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'")
		if token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Rihtim-Agent")), []byte(token)) != 1 {
			http.Error(w, "Forbidden", 403)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/manage" {
			manage(w, r, admin, opts)
			return
		}
		if r.Method != "GET" {
			http.Error(w, "Read only", 405)
			return
		}
		switch r.URL.Path {
		case "/", "/ui.js", "/ui.css", "/extras.js", "/actions.js", "/matcher.js", "/admin.js", "/scale.js":
			files.ServeHTTP(w, r)
			return
		case "/cluster", "/groups", "/records", "/lag", "/stats", "/members", "/health":
		default:
			http.NotFound(w, r)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "Busy. Retry shortly.", 429)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		data, err := query(ctx, admin, opts, r.URL.Path, r.URL.Query())
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(data)
	})
}

type partition struct {
	kadm.PartitionDetail
	Problem string
}
type topic struct {
	ID         string
	Name       string
	Problem    string
	Partitions []partition
}

// A partition without a leader or a denied topic is reported in place. It
// must not hide the rest of the cluster when a broker is down.
func listTopics(details kadm.TopicDetails) []topic {
	problem := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	topics := []topic{}
	for _, t := range details.Sorted() {
		row := topic{t.ID.String(), t.Topic, problem(t.Err), []partition{}}
		for _, p := range t.Partitions.Sorted() {
			row.Partitions = append(row.Partitions, partition{p, problem(p.Err)})
		}
		topics = append(topics, row)
	}
	return topics
}

func query(ctx context.Context, a *kadm.Client, opts []kgo.Opt, path string, q url.Values) (any, error) {
	switch path {
	case "/cluster":
		m, err := a.Metadata(kadm.WithAuthorizedOps(ctx))
		if err != nil {
			return nil, err
		}
		return map[string]any{"topics": listTopics(m.Topics), "brokers": m.Brokers, "cluster": m.Cluster, "manage": os.Getenv("RIHTIM_MANAGE") == "1", "registry": os.Getenv("RIHTIM_REGISTRY") != ""}, nil
	case "/health":
		return brokers(ctx, a, opts)
	case "/members":
		return describeGroup(ctx, a, q.Get("group"))
	case "/lag":
		return groupLag(ctx, a, q.Get("group"))
	case "/groups":
		groups, err := a.ListGroups(ctx)
		if err != nil {
			return nil, err
		}
		return groups.Sorted(), nil
	}
	t := q.Get("topic")
	if path == "/stats" {
		q.Set("partition", "0")
	}
	p, err := strconv.ParseInt(q.Get("partition"), 10, 32)
	if t == "" || err != nil || p < 0 {
		return nil, errors.New("select a topic and partition")
	}
	id := q.Get("id")
	var known kadm.BrokerDetails
	var current kadm.TopicDetail
	verify := func() error {
		// kadm otherwise uses cached topic metadata, including a deleted ID. Brokers
		// that give topics no id (Redpanda, Kafka before 2.8) all have the zero one:
		// there only the name and the offsets tell a topic made again.
		m, err := a.Metadata(kadm.WithAuthorizedOps(ctx), t)
		if err != nil {
			return err
		}
		var ok bool
		current, ok = m.Topics[t]
		if !ok || current.Err != nil || m.Cluster == "" || id == "" || current.ID.String() != id || q.Get("cluster") != m.Cluster {
			return errors.New("topic or cluster changed, refresh before reading")
		}
		known = m.Brokers
		return nil
	}
	if err := verify(); err != nil {
		return nil, err
	}
	if path == "/stats" {
		return topicStats(ctx, a, t, q)
	}
	result, err := readPage(ctx, a, withSeeds(opts, known), t, int32(p), q.Get("offset"))
	if err != nil {
		return nil, err
	}
	if err := verify(); err != nil {
		return nil, err
	}
	at := current.Partitions[int32(p)]
	result.Leader, result.Replicas, result.ISR = at.Leader, at.Replicas, at.ISR
	if q.Get("schema") == "1" {
		decodePage(ctx, &result)
	}
	return result, nil
}

type record struct {
	Offset               string
	Time                 string
	Key, Value           []byte
	Headers              []kgo.RecordHeader
	Decoded, DecodeError string
	KeyDecoded, KeyError string
}
type page struct {
	Start, End, Next string
	// Pending counts the offsets past End that an open transaction holds back.
	Pending string
	Records []record
	// Who holds the partition now, not when the topics were listed.
	Leader        int32
	Replicas, ISR []int32
}

// offset is one partition's position. listErr may only concern the leader of
// another partition, so it counts only when this one has no answer.
func offset(list kadm.ListedOffsets, listErr error, t string, p int32) (int64, error) {
	v, ok := list.Lookup(t, p)
	if (!ok || v.Offset < 0 && v.Err == nil) && listErr != nil {
		return 0, listErr
	}
	if !ok {
		return 0, errors.New("partition unavailable")
	}
	if v.Err != nil {
		return 0, v.Err
	}
	if v.Offset < 0 {
		return 0, errors.New("unknown offset")
	}
	return v.Offset, nil
}

func position(raw string, start, end int64) (int64, error) {
	switch raw {
	case "first":
		return start, nil
	case "last":
		return max(start, end-50), nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < start || n > end {
		return 0, fmt.Errorf("offset outside [%d, %d], refresh the partition", start, end)
	}
	return n, nil
}

func readPage(ctx context.Context, a *kadm.Client, opts []kgo.Opt, t string, p int32, raw string) (page, error) {
	var out page
	starts, err := a.ListStartOffsets(ctx, t)
	start, err := offset(starts, err, t, p)
	if err != nil {
		return out, err
	}
	ends, err := a.ListCommittedOffsets(ctx, t)
	end, err := offset(ends, err, t, p)
	if err != nil {
		return out, err
	}
	highs, err := a.ListEndOffsets(ctx, t)
	high, err := offset(highs, err, t, p)
	if err != nil {
		return out, err
	}
	if start > end || end > high {
		return out, errors.New("partition changed, refresh")
	}
	n, err := position(raw, start, end)
	if err != nil {
		return out, err
	}
	out = page{Start: fmt.Sprint(start), End: fmt.Sprint(end), Next: fmt.Sprint(n), Pending: fmt.Sprint(high - end), Records: []record{}}
	if n == end {
		return out, nil
	}
	// Direct assignment. No group, commits, auto-creation or reset after retention.
	c, err := kgo.NewClient(append(opts[:len(opts):len(opts)], kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{t: {p: kgo.NoResetOffset().At(n)}}),
		kgo.KeepControlRecords(), kgo.ConsumeResetOffset(kgo.NoResetOffset()), kgo.FetchIsolationLevel(kgo.ReadCommitted()), kgo.FetchMaxBytes(2<<20), kgo.FetchMaxPartitionBytes(2<<20), kgo.MaxConcurrentFetches(1), kgo.BrokerMaxReadBytes(16<<20))...)
	if err != nil {
		return out, err
	}
	defer c.Close()
	fetch := c.PollRecords(ctx, 50)
	if err := fetch.Err(); err != nil {
		return out, fmt.Errorf("read incomplete (offsets may be compacted or transactional): %w", err)
	}
	size := 0
	for _, r := range fetch.Records() {
		if r.Offset >= end {
			break
		}
		if r.Attrs.IsControl() {
			out.Next = fmt.Sprint(r.Offset + 1)
			continue
		}
		cost := len(r.Key) + len(r.Value)
		for _, h := range r.Headers {
			cost += len(h.Key) + len(h.Value) + 32
		}
		if cost > 4<<20 && size > 0 {
			break
		}
		if cost > 4<<20 {
			return out, fmt.Errorf("record %d exceeds 4 MiB display limit", r.Offset)
		}
		if size+cost > 4<<20 {
			break
		}
		size += cost
		// -1 is Kafka's "no timestamp", not a moment in 1969.
		at := ""
		if r.Timestamp.UnixMilli() != -1 {
			at = r.Timestamp.UTC().Format(time.RFC3339Nano)
		}
		out.Records = append(out.Records, record{Offset: fmt.Sprint(r.Offset), Time: at, Key: r.Key, Value: r.Value, Headers: r.Headers})
		out.Next = fmt.Sprint(r.Offset + 1)
	}
	if len(out.Records) == 0 && out.Next == fmt.Sprint(n) {
		return out, errors.New("no visible record in this range; refresh offsets")
	}
	return out, nil
}
