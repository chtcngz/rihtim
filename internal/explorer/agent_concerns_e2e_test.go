//go:build e2e

package explorer_test

// The acceptance tests of docs/kafka-concerns.md, against real brokers.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
)

// apart hides a test's tools from other running copies of Rıhtım. Versions
// without owner labels remove every internal container when they start.
type apart struct{ *docker.Client }

func (e apart) RunHelper(ctx context.Context, spec docker.HelperSpec) (string, error) {
	labels := map[string]string{docker.InternalLabel: "test"}
	for k, v := range spec.Labels {
		labels[k] = v
	}
	spec.Labels = labels
	return e.Client.RunHelper(ctx, spec)
}

func concernManager(t *testing.T) *explorer.Manager {
	t.Helper()
	cl := docker.DefaultManager().ActiveClient()
	if cl == nil {
		t.Fatal("Docker required")
	}
	m, err := explorer.NewManager(func() (explorer.Engine, error) { return apart{cl}, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	return m
}

// settle waits until the session is ready or has failed.
func settle(t *testing.T, m *explorer.Manager, s explorer.SessionInfo) explorer.SessionInfo {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		for _, now := range m.Sessions() {
			if now.ID == s.ID && (now.Phase == explorer.PhaseReady || now.Phase == explorer.PhaseError || now.Phase == explorer.PhaseLogin) {
				return now
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("agent timeout")
	return s
}

func openAgent(t *testing.T, m *explorer.Manager, id string, login *explorer.Login) explorer.SessionInfo {
	t.Helper()
	t.Cleanup(m.CloseAll) // before the network it is on goes
	s, err := m.OpenKafka(context.Background(), id, login)
	if err != nil {
		t.Fatal(err)
	}
	return settle(t, m, s)
}

func call(t *testing.T, s explorer.SessionInfo, path string, body any) (int, string) {
	t.Helper()
	root, err := url.Parse(s.URL)
	if err != nil || s.URL == "" {
		t.Fatalf("session not ready: %+v", s)
	}
	u, _ := root.Parse(path)
	method, data := "GET", []byte(nil)
	if body != nil {
		method = "POST"
		data, _ = json.Marshal(body)
	}
	req, _ := http.NewRequest(method, u.String(), bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Rihtim-Change", "confirm")
	res, err := (&http.Client{Timeout: 25 * time.Second}).Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return 0, err.Error()
	}
	return res.StatusCode, string(b)
}

func ok(t *testing.T, s explorer.SessionInfo, path string, body any) string {
	t.Helper()
	code, b := call(t, s, path, body)
	if code != 200 {
		t.Fatalf("%s: %d %.600s", path, code, b)
	}
	return b
}

type clusterView struct {
	Cluster string
	Topics  []struct {
		Name, ID   string
		Partitions []struct{ Partition, Leader int }
	}
}

func (c clusterView) path(name, offset string) string {
	for _, topic := range c.Topics {
		if topic.Name == name {
			return "records?partition=0&topic=" + name + "&id=" + url.QueryEscape(topic.ID) + "&cluster=" + url.QueryEscape(c.Cluster) + "&offset=" + offset
		}
	}
	return "missing-" + name
}
func (c clusterView) id(name string) string {
	for _, topic := range c.Topics {
		if topic.Name == name {
			return topic.ID
		}
	}
	return ""
}

func view(t *testing.T, s explorer.SessionInfo) (c clusterView) {
	t.Helper()
	if err := json.Unmarshal([]byte(ok(t, s, "cluster", nil)), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func kafkaImage() string {
	if image := os.Getenv("RIHTIM_KAFKA_IMAGE"); image != "" {
		return image
	}
	return "apache/kafka:3.9.1"
}

// concernBrokers starts n brokers that the agent reaches on the network and
// the test, as an independent client, on loopback ports.
func concernBrokers(t *testing.T, n int, extra ...string) (string, []string, *kgo.Client) {
	t.Helper()
	name := fmt.Sprintf("rihtim-concern-%d-%d-%s", n, os.Getpid(), strings.ToLower(filepath.Base(t.TempDir()))+fmt.Sprint(time.Now().UnixNano()))
	sh(t, "network", "create", name)
	t.Cleanup(func() { sh(t, "network", "rm", name) })
	var voters, ids, seeds []string
	for i := 1; i <= n; i++ {
		voters = append(voters, fmt.Sprintf("%d@%s-%d:9093", i, name, i))
	}
	for i := 1; i <= n; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := ln.Addr().String()
		ln.Close()
		host := fmt.Sprintf("%s-%d", name, i)
		args := []string{"run", "-d", "--network", name, "--name", host, "-p", address + ":9092",
			"-e", fmt.Sprintf("KAFKA_NODE_ID=%d", i), "-e", "KAFKA_PROCESS_ROLES=broker,controller",
			"-e", "KAFKA_HEAP_OPTS=-Xms128m -Xmx384m", "-e", "CLUSTER_ID=MkU3OEVBNTcwNTJENDM2Qk",
			"-e", "KAFKA_LISTENERS=INTERNAL://0.0.0.0:29092,EXTERNAL://0.0.0.0:9092,CONTROLLER://0.0.0.0:9093",
			"-e", "KAFKA_ADVERTISED_LISTENERS=INTERNAL://" + host + ":29092,EXTERNAL://" + address,
			"-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=INTERNAL:PLAINTEXT,EXTERNAL:PLAINTEXT,CONTROLLER:PLAINTEXT",
			"-e", "KAFKA_INTER_BROKER_LISTENER_NAME=INTERNAL", "-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER",
			"-e", "KAFKA_CONTROLLER_QUORUM_VOTERS=" + strings.Join(voters, ","), "-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1"}
		id := sh(t, append(append(args, extra...), kafkaImage())...)
		t.Cleanup(func() { sh(t, "rm", "-fv", id) })
		ids, seeds = append(ids, id), append(seeds, address)
	}
	cl, err := kgo.NewClient(kgo.SeedBrokers(seeds...), kgo.UnknownTopicRetries(-1), kgo.RecordPartitioner(kgo.ManualPartitioner()), kgo.ProducerBatchMaxBytes(80<<20), kgo.BrokerMaxWriteBytes(100<<20), kgo.ProducerBatchCompression(kgo.ZstdCompression()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cl.Close)
	deadline := time.Now().Add(time.Minute)
	for {
		m, err := kadm.NewClient(cl).BrokerMetadata(kadm.WithAuthorizedOps(t.Context()))
		if err == nil && len(m.Brokers) == n {
			return name, ids, cl
		}
		if time.Now().After(deadline) {
			for _, id := range ids {
				t.Log(sh(t, "inspect", "--format", "{{.State.Status}} {{.State.ExitCode}} oom={{.State.OOMKilled}}", id), sh(t, "logs", "--tail", "4", id))
			}
			t.Fatal("brokers not ready", len(m.Brokers), err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func produce(t *testing.T, cl *kgo.Client, records ...*kgo.Record) {
	t.Helper()
	if err := cl.ProduceSync(t.Context(), records...).FirstErr(); err != nil {
		t.Fatal(err)
	}
}

// Authentication: a user limited by ACLs sees and changes nothing else.
func TestE2EConcernACL(t *testing.T) {
	m := concernManager(t)
	name := fmt.Sprintf("rihtim-acl-%d", time.Now().UnixNano())
	sh(t, "network", "create", name)
	t.Cleanup(func() { sh(t, "network", "rm", name) })
	id := sh(t, "run", "-d", "--network", name, "--name", name,
		"-e", "KAFKA_NODE_ID=1", "-e", "KAFKA_PROCESS_ROLES=broker,controller",
		"-e", "KAFKA_LISTENERS=SASL://0.0.0.0:29092,CONTROLLER://localhost:9093", "-e", "KAFKA_ADVERTISED_LISTENERS=SASL://"+name+":29092",
		"-e", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=SASL:SASL_PLAINTEXT,CONTROLLER:PLAINTEXT",
		"-e", "KAFKA_INTER_BROKER_LISTENER_NAME=SASL", "-e", "KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER",
		"-e", "KAFKA_SASL_ENABLED_MECHANISMS=PLAIN", "-e", "KAFKA_SASL_MECHANISM_INTER_BROKER_PROTOCOL=PLAIN",
		"-e", `KAFKA_LISTENER_NAME_SASL_PLAIN_SASL_JAAS_CONFIG=org.apache.kafka.common.security.plain.PlainLoginModule required username="admin" password="a-pw" user_admin="a-pw" user_reader="r-pw";`,
		"-e", "KAFKA_AUTHORIZER_CLASS_NAME=org.apache.kafka.metadata.authorizer.StandardAuthorizer", "-e", "KAFKA_SUPER_USERS=User:admin;User:ANONYMOUS",
		"-e", "KAFKA_CONTROLLER_QUORUM_VOTERS=1@localhost:9093", "-e", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1", "apache/kafka:3.9.1")
	t.Cleanup(func() { sh(t, "rm", "-fv", id) })
	sh(t, "exec", id, "sh", "-ec", `cd /opt/kafka/bin
 printf '%s\n' 'security.protocol=SASL_PLAINTEXT' 'sasl.mechanism=PLAIN' 'sasl.jaas.config=org.apache.kafka.common.security.plain.PlainLoginModule required username="admin" password="a-pw";' > /tmp/a.properties
 for t in sample secret; do ./kafka-topics.sh --bootstrap-server localhost:29092 --command-config /tmp/a.properties --create --topic $t --partitions 1 --replication-factor 1; done
 echo ok | ./kafka-console-producer.sh --bootstrap-server localhost:29092 --producer.config /tmp/a.properties --topic sample
 ./kafka-acls.sh --bootstrap-server localhost:29092 --command-config /tmp/a.properties --add --allow-principal User:reader --operation Read --operation Describe --topic sample`)
	admin := view(t, openAgent(t, m, id, &explorer.Login{Username: "admin", Password: "a-pw", Mechanism: "PLAIN"}))
	if admin.id("secret") == "" {
		t.Fatal("admin must see both topics")
	}
	s := openAgent(t, m, id, &explorer.Login{Username: "reader", Password: "r-pw", Mechanism: "PLAIN", Manage: true})
	c := view(t, s)
	if c.id("sample") == "" || c.id("secret") != "" {
		t.Fatalf("reader sees %+v", c.Topics)
	}
	if b := ok(t, s, c.path("sample", "first"), nil); !strings.Contains(b, `"Value":"b2s="`) {
		t.Fatal(b)
	}
	if code, b := call(t, s, admin.path("secret", "first"), nil); code == 200 {
		t.Fatal("read a denied topic", b)
	}
	base := func(action, target string) map[string]any {
		return map[string]any{"Action": action, "Cluster": c.Cluster, "Topic": "sample", "ID": c.id("sample"), "Confirm": action + " " + target}
	}
	changes := []map[string]any{base("delete", "sample"), base("expand", "sample"), base("configure", "sample"), base("produce", "sample"), base("acl-add", "sample"), base("create", "other")}
	changes[1]["Partitions"] = 4
	changes[2]["Config"], changes[2]["Setting"] = "retention.ms", "1000"
	changes[3]["Value"] = []byte("x")
	for k, v := range map[string]string{"Principal": "User:reader", "Host": "*", "Permission": "ALLOW", "Operation": "WRITE"} {
		changes[4][k] = v
	}
	changes[5]["Topic"], changes[5]["Partitions"], changes[5]["Replicas"] = "other", 1, 1
	for _, change := range changes {
		code, b := call(t, s, "manage", change)
		if code == 200 || !strings.Contains(strings.ToUpper(b), "AUTHORIZATION") {
			t.Errorf("%v: %d %s", change["Action"], code, b)
		}
	}
	for _, path := range []string{"groups", "health"} {
		code, b := call(t, s, path, nil)
		t.Log("reader", path, code, strings.TrimSpace(b))
	}
	after := view(t, openAgent(t, m, id, &explorer.Login{Username: "admin", Password: "a-pw", Mechanism: "PLAIN"}))
	if after.id("sample") != admin.id("sample") || after.id("other") != "" {
		t.Fatal("a refused change was applied")
	}
}

// Authentication: a certificate for another address, or of another CA (as
// after a renewal), must stop the connection with a readable reason.
func TestE2EConcernCertificates(t *testing.T) {
	m := concernManager(t)
	ip, ca := startTLSBroker(t, "IP:10.255.255.1")
	s := openAgent(t, m, "", &explorer.Login{Bootstrap: ip + ":19094", CA: ca})
	if s.Phase != explorer.PhaseError || !strings.Contains(s.Error, "certificate") {
		t.Fatalf("wrong SAN: %+v", s)
	}
	t.Log(s.Error)
	good, _ := startTLSBroker(t, "IP:$ip")
	s = openAgent(t, m, "", &explorer.Login{Bootstrap: good + ":19094", CA: ca})
	if s.Phase != explorer.PhaseError || !strings.Contains(s.Error, "certificate") {
		t.Fatalf("other CA: %+v", s)
	}
	t.Log(s.Error)
}

// Schema Registry: references, keys and a password with the real registry.
func TestE2EConcernRegistry(t *testing.T) {
	m := concernManager(t)
	name, ids, cl := concernBrokers(t, 1)
	registry := sh(t, "run", "-d", "--network", name, "--name", name+"-registry", "-e", "SCHEMA_REGISTRY_HOST_NAME="+name+"-registry",
		"-e", "SCHEMA_REGISTRY_KAFKASTORE_BOOTSTRAP_SERVERS="+name+"-1:29092", "-e", "SCHEMA_REGISTRY_KAFKASTORE_TOPIC_REPLICATION_FACTOR=1",
		"-e", "SCHEMA_REGISTRY_LISTENERS=http://0.0.0.0:8081", "-e", "SCHEMA_REGISTRY_AUTHENTICATION_METHOD=BASIC", "-e", "SCHEMA_REGISTRY_AUTHENTICATION_ROLES=user",
		"-e", "SCHEMA_REGISTRY_AUTHENTICATION_REALM=Registry", "-e", "SCHEMA_REGISTRY_OPTS=-Djava.security.auth.login.config=/tmp/jaas.conf",
		"--entrypoint", "bash", "confluentinc/cp-schema-registry:7.9.0", "-ec", `printf 'Registry {\n org.eclipse.jetty.jaas.spi.PropertyFileLoginModule required file="/tmp/users" debug="false";\n};\n' > /tmp/jaas.conf
 echo 'reader: r-pw,user' > /tmp/users
 exec /etc/confluent/docker/run`)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(sh(t, "logs", "--tail", "12", registry))
		}
		sh(t, "rm", "-fv", registry)
	})
	sh(t, "exec", registry, "bash", "-ec", `for i in {1..60}; do curl -sf -u reader:r-pw http://localhost:8081/subjects >/dev/null && exit 0; sleep 1; done; exit 1`)
	register := func(subject string, body map[string]any) uint32 {
		t.Helper()
		b, _ := json.Marshal(body)
		out := sh(t, "exec", registry, "curl", "-s", "-u", "reader:r-pw", "-H", "Content-Type: application/vnd.schemaregistry.v1+json", "--data", string(b), "http://localhost:8081/subjects/"+subject+"/versions")
		var got struct{ ID uint32 }
		if err := json.Unmarshal([]byte(out), &got); err != nil || got.ID == 0 {
			t.Fatal(subject, out)
		}
		return got.ID
	}
	ref := func(n, subject string) []map[string]any {
		return []map[string]any{{"name": n, "subject": subject, "version": 1}}
	}
	key := register("k", map[string]any{"schema": `"string"`})
	register("inner", map[string]any{"schema": `{"type":"record","name":"Inner","namespace":"lab","fields":[{"name":"id","type":"int"}]}`})
	avro := register("outer", map[string]any{"schema": `{"type":"record","name":"Outer","namespace":"lab","fields":[{"name":"obj","type":"lab.Inner"},{"name":"again","type":"lab.Inner"}]}`, "references": ref("lab.Inner", "inner")})
	register("inner-proto", map[string]any{"schemaType": "PROTOBUF", "schema": `syntax="proto3"; package lab; message In{int32 id=1;}`})
	proto := register("outer-proto", map[string]any{"schemaType": "PROTOBUF", "schema": `syntax="proto3"; package lab; import "in.proto"; message Out{In obj=1;}`, "references": ref("in.proto", "inner-proto")})
	framed := func(id uint32, body ...byte) []byte {
		return append(binary.BigEndian.AppendUint32([]byte{0}, id), body...)
	}
	if _, err := kadm.NewClient(cl).CreateTopic(t.Context(), 1, 1, nil, "schemas"); err != nil {
		t.Fatal(err)
	}
	produce(t, cl, &kgo.Record{Topic: "schemas", Key: framed(key, 4, 'o', 'k'), Value: framed(avro, 84, 86)},
		&kgo.Record{Topic: "schemas", Key: []byte("plain"), Value: framed(proto, 0, 10, 2, 8, 42)},
		&kgo.Record{Topic: "schemas", Value: framed(9999, 1)})
	type rec struct{ Key, Value, Decoded, DecodeError, KeyDecoded, KeyError string }
	read := func(password string) []rec {
		s := openAgent(t, m, ids[0], &explorer.Login{Registry: "http://" + name + "-registry:8081", RegistryUser: "reader", RegistryPassword: password})
		var page struct{ Records []rec }
		if err := json.Unmarshal([]byte(ok(t, s, view(t, s).path("schemas", "first")+"&schema=1", nil)), &page); err != nil || len(page.Records) != 3 {
			t.Fatal(page, err)
		}
		return page.Records
	}
	rows := read("r-pw")
	if !strings.Contains(rows[0].Decoded, "42") || !strings.Contains(rows[0].Decoded, "43") || !strings.Contains(rows[0].KeyDecoded, "ok") || !strings.Contains(rows[1].Decoded, "42") || rows[1].KeyError != "" {
		t.Errorf("decode: %+v", rows)
	}
	if rows[2].DecodeError == "" || rows[2].Value != base64.StdEncoding.EncodeToString(framed(9999, 1)) {
		t.Errorf("unknown schema: %+v", rows[2])
	}
	for i, r := range read("wrong")[:2] {
		if !strings.Contains(r.DecodeError, "401") || r.Decoded != "" || r.Value != rows[i].Value {
			t.Errorf("wrong password: %+v", r)
		}
	}
}

// Schema Registry over https with a certificate of a company's own CA: read with that CA given,
// and said to be the certificate's fault without it.
func TestE2EConcernRegistryOwnCA(t *testing.T) {
	m := concernManager(t)
	name, ids, cl := concernBrokers(t, 1)
	host := name + "-registry"
	registry := sh(t, "run", "-d", "--network", name, "--name", host, "-e", "SCHEMA_REGISTRY_HOST_NAME="+host,
		"-e", "SCHEMA_REGISTRY_KAFKASTORE_BOOTSTRAP_SERVERS="+name+"-1:29092", "-e", "SCHEMA_REGISTRY_KAFKASTORE_TOPIC_REPLICATION_FACTOR=1",
		"-e", "SCHEMA_REGISTRY_LISTENERS=https://0.0.0.0:8443", "-e", "SCHEMA_REGISTRY_INTER_INSTANCE_PROTOCOL=https",
		"-e", "SCHEMA_REGISTRY_SSL_KEYSTORE_LOCATION=/tmp/r.p12", "-e", "SCHEMA_REGISTRY_SSL_KEYSTORE_TYPE=PKCS12",
		"-e", "SCHEMA_REGISTRY_SSL_KEYSTORE_PASSWORD=changeit", "-e", "SCHEMA_REGISTRY_SSL_KEY_PASSWORD=changeit",
		"--entrypoint", "bash", "confluentinc/cp-schema-registry:7.9.0", "-ec", `keytool -genkeypair -alias r -keyalg RSA -storetype PKCS12 -keystore /tmp/r.p12 -storepass changeit -dname CN=registry -ext SAN=DNS:`+host+`
 keytool -exportcert -rfc -alias r -keystore /tmp/r.p12 -storepass changeit -file /tmp/ca.pem
 exec /etc/confluent/docker/run`)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(sh(t, "logs", "--tail", "12", registry))
		}
		sh(t, "rm", "-fv", registry)
	})
	sh(t, "exec", registry, "bash", "-ec", `for i in {1..60}; do curl -skf https://localhost:8443/subjects >/dev/null && exit 0; sleep 1; done; exit 1`)
	out := sh(t, "exec", registry, "curl", "-sk", "-H", "Content-Type: application/vnd.schemaregistry.v1+json", "--data", `{"schema":"\"string\""}`, "https://localhost:8443/subjects/v/versions")
	var schema struct{ ID uint32 }
	if err := json.Unmarshal([]byte(out), &schema); err != nil || schema.ID == 0 {
		t.Fatal(out)
	}
	if _, err := kadm.NewClient(cl).CreateTopic(t.Context(), 1, 1, nil, "schemas"); err != nil {
		t.Fatal(err)
	}
	produce(t, cl, &kgo.Record{Topic: "schemas", Value: append(binary.BigEndian.AppendUint32([]byte{0}, schema.ID), 4, 'o', 'k')})
	read := func(ca string) string {
		s := openAgent(t, m, ids[0], &explorer.Login{Registry: "https://" + host + ":8443", RegistryCA: ca})
		return ok(t, s, view(t, s).path("schemas", "first")+"&schema=1", nil)
	}
	if b := read(sh(t, "exec", registry, "cat", "/tmp/ca.pem")); !strings.Contains(b, `\"ok\"`) {
		t.Errorf("with the CA: %s", b)
	}
	if b := read(""); !strings.Contains(b, "certificate") || strings.Contains(b, `\"ok\"`) {
		t.Errorf("without the CA: %s", b)
	}
}

// Changing data: the leader stops while the topic is deleted and created
// again. An old cursor must never show a record of the new topic.
func TestE2EConcernRecreatedTopic(t *testing.T) {
	m := concernManager(t)
	_, ids, cl := concernBrokers(t, 3)
	admin := kadm.NewClient(cl)
	if _, err := admin.CreateTopic(t.Context(), 1, 3, nil, "race"); err != nil {
		t.Fatal(err)
	}
	fill := func(prefix string) {
		for i := 0; i < 60; i++ {
			produce(t, cl, &kgo.Record{Topic: "race", Value: []byte(prefix + fmt.Sprint(i))})
		}
	}
	fill("old-")
	c := view(t, openAgent(t, m, ids[0], nil))
	leader := 0
	for _, topic := range c.Topics {
		if topic.Name == "race" {
			leader = topic.Partitions[0].Leader
		}
	}
	// Opened on the broker that stops: the session must go on with the others.
	s := openAgent(t, m, ids[leader-1], nil)
	path := c.path("race", "10")
	old := base64.StdEncoding.EncodeToString([]byte("old-10"))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	good, refused, last := 0, 0, ""
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				code, b := call(t, s, path, nil)
				mu.Lock()
				if code == 200 {
					good++
					if !strings.Contains(b, old) || strings.Contains(b, base64.StdEncoding.EncodeToString([]byte("new-10"))) {
						t.Errorf("wrong topic's data: %.300s", b)
					}
				} else {
					refused++
					last = b
				}
				mu.Unlock()
				time.Sleep(20 * time.Millisecond)
			}
		}()
	}
	time.Sleep(time.Second)
	go exec.Command("docker", "kill", ids[leader-1]).Run()
	// The stopped broker may have been the controller: ask again until it is gone.
	for range 60 {
		_, _ = admin.DeleteTopic(t.Context(), "race")
		if d, err := admin.ListTopics(kadm.WithAuthorizedOps(t.Context()), "race"); err == nil && !d.Has("race") {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	for i := 0; i < 60; i++ {
		if _, err := admin.CreateTopic(t.Context(), 1, 2, nil, "race"); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	time.Sleep(2 * time.Second)
	cl.PurgeTopicsFromClient("race")
	fill("new-")
	time.Sleep(3 * time.Second)
	close(stop)
	wg.Wait()
	t.Logf("%d correct old pages, %d refusals, last: %.160s", good, refused, last)
	if good == 0 || refused == 0 || !strings.Contains(last, "changed") {
		t.Error("the recreated topic was not refused")
	}
	fresh := view(t, s)
	if b := ok(t, s, fresh.path("race", "10"), nil); !strings.Contains(b, base64.StdEncoding.EncodeToString([]byte("new-10"))) {
		t.Error("the new topic must be readable after a refresh")
	}
	sh(t, "start", ids[leader-1])
	for deadline := time.Now().Add(40 * time.Second); ; time.Sleep(time.Second) {
		b := ok(t, s, "health", nil)
		if strings.Count(b, `"Status":"OK"`) == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the broker that came back is not shown:", b)
		}
	}
}

// Life cycle: a session closed at any moment of its start leaves nothing.
func TestE2EConcernCloseWhileStarting(t *testing.T) {
	m := concernManager(t)
	_, ids, _ := concernBrokers(t, 1)
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(i%6) * 300 * time.Millisecond)
			s, err := m.OpenKafka(context.Background(), ids[0], nil)
			if err != nil {
				t.Error(err)
				return
			}
			time.Sleep(time.Duration(i) * 35 * time.Millisecond)
			m.Close(s.ID)
		}()
	}
	wg.Wait()
	left := ""
	for range 10 {
		time.Sleep(time.Second)
		if left = sh(t, "ps", "-a", "--filter", "label=com.rihtim.explorer.target="+ids[0], "--format", "{{.Names}} {{.Status}}"); left == "" {
			return
		}
	}
	for _, line := range strings.Split(left, "\n") {
		sh(t, "rm", "-f", strings.Fields(line)[0])
	}
	t.Fatal("containers left behind:\n", left)
}

// Large data: strongly compressed batches, a broker with many topics, and
// what the user sees once the agent has stopped.
func TestE2EConcernLarge(t *testing.T) {
	m := concernManager(t)
	_, ids, cl := concernBrokers(t, 1)
	admin := kadm.NewClient(cl)
	names := make([]string, 1000)
	for i := range names {
		names[i] = fmt.Sprintf("many-%04d", i)
	}
	if _, err := admin.CreateTopics(t.Context(), 3, 1, nil, names...); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.CreateTopic(t.Context(), 1, 1, nil, "sample"); err != nil {
		t.Fatal(err)
	}
	for range 60 {
		if d, err := admin.ListTopics(t.Context(), "sample", names[999]); err == nil && d.Error() == nil && len(d["sample"].Partitions) == 1 {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	// 40 MiB of JSON in one batch below the broker's 1 MB limit.
	line := []byte(`{"pad":"` + strings.Repeat("a", 80<<10) + `"}`)
	for range 3 {
		batch := make([]*kgo.Record, 500)
		for i := range batch {
			batch[i] = &kgo.Record{Topic: "sample", Value: line}
		}
		produce(t, cl, batch...)
	}
	s := openAgent(t, m, ids[0], nil)
	agent := "rihtim-explorer-kafka-" + s.ID
	stop := make(chan struct{})
	samples := make(chan []string, 1)
	go func() {
		var all []string
		for {
			select {
			case <-stop:
				samples <- all
				return
			default:
				b, _ := exec.Command("docker", "stats", "--no-stream", "--format", "{{.MemUsage}}", agent).Output()
				all = append(all, strings.TrimSpace(strings.Split(string(b), "/")[0]))
			}
		}
	}()
	start := time.Now()
	c := view(t, s)
	t.Log(len(c.Topics), "topics listed in", time.Since(start))
	if len(c.Topics) < 1001 {
		t.Fatal(len(c.Topics))
	}
	var wg sync.WaitGroup
	for _, offset := range []string{"0", "700"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 12 {
				start := time.Now()
				code, b := call(t, s, c.path("sample", offset), nil)
				var page struct{ Records []struct{ Offset string } }
				_ = json.Unmarshal([]byte(b), &page)
				if code != 200 || len(page.Records) == 0 || page.Records[0].Offset != offset {
					t.Errorf("offset %s: %d %.200s after %v", offset, code, b, time.Since(start))
					return
				}
			}
		}()
	}
	wg.Wait()
	close(stop)
	t.Log("memory while reading 40 MiB batches:", <-samples)
	if edge := os.Getenv("RIHTIM_TEST_BROWSER"); edge != "" {
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		if b, err := exec.CommandContext(ctx, "node", "../../scripts/perf/kafka-browser.mjs", edge, t.TempDir(), s.URL, "stopped", agent).CombinedOutput(); err != nil {
			t.Fatalf("stopped agent: %v %s", err, b)
		}
	}
}

// Interface: a long live view of a busy topic keeps up, shows no gap and
// does not grow. RIHTIM_KAFKA_FOLLOW sets its length (one minute if unset).
func TestE2EConcernFollow(t *testing.T) {
	edge := os.Getenv("RIHTIM_TEST_BROWSER")
	if edge == "" {
		t.Skip("RIHTIM_TEST_BROWSER is not set")
	}
	length := time.Minute
	if raw := os.Getenv("RIHTIM_KAFKA_FOLLOW"); raw != "" {
		var err error
		if length, err = time.ParseDuration(raw); err != nil {
			t.Fatal(err)
		}
	}
	m := concernManager(t)
	_, ids, cl := concernBrokers(t, 1)
	if _, err := kadm.NewClient(cl).CreateTopic(t.Context(), 1, 1, nil, "sample"); err != nil {
		t.Fatal(err)
	}
	value := []byte(`{"pad":"` + strings.Repeat("x", 2000) + `"}`)
	produce(t, cl, &kgo.Record{Topic: "sample", Value: value})
	ctx, cancel := context.WithTimeout(t.Context(), length+time.Minute)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			cl.Produce(ctx, &kgo.Record{Topic: "sample", Value: value}, nil)
			time.Sleep(20 * time.Millisecond)
		}
	}()
	s := openAgent(t, m, ids[0], nil)
	agent := "rihtim-explorer-kafka-" + s.ID
	t.Log("agent before", sh(t, "stats", "--no-stream", "--format", "{{.MemUsage}}", agent))
	b, err := exec.CommandContext(ctx, "node", "../../scripts/perf/kafka-browser.mjs", edge, t.TempDir(), s.URL, "follow", fmt.Sprint(int(length.Seconds()))).CombinedOutput()
	t.Logf("%s", b)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("agent after", sh(t, "stats", "--no-stream", "--format", "{{.MemUsage}}", agent))
}
