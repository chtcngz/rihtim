package explorer

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/chtcngz/rihtim/internal/docker"
)

func service(name, image string, env map[string]string, cmd ...string) Target {
	return Target{
		ID: name + "-id", Name: "shop-" + name + "-1", Image: image, Running: true, Env: env, Cmd: cmd,
		Labels:   map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": name},
		Networks: map[string]docker.NetworkEndpoint{"shop_default": {IP: "172.20.0.9", Aliases: []string{name}}},
	}
}

func workspaceOf(files map[string]string, t Target, peers ...Target) Workspace {
	return Workspace{Target: t, Peers: peers, Read: func(id, file string) string { return files[id+":"+file] }}
}

func TestRedisLogins(t *testing.T) {
	redis := func(env map[string]string, cmd ...string) Target { return service("redis", "redis:7", env, cmd...) }
	pw := func(list ...string) (out []Credential) {
		for _, p := range list {
			out = append(out, Credential{Password: p})
		}
		return out
	}
	cases := map[string]struct {
		w    Workspace
		want []Credential
	}{
		"flag":          {workspaceOf(nil, redis(nil, "redis-server", "--requirepass", "a b")), pw("a b")},
		"flag in shell": {workspaceOf(nil, redis(map[string]string{"P": "x1"}, "sh", "-c", `exec redis-server --requirepass "$P"`)), pw("x1")},
		"secret in shell": {workspaceOf(map[string]string{"redis-id:/run/secrets/pw": "s3\n"},
			redis(nil, "sh", "-c", `redis-server --requirepass "$(cat /run/secrets/pw)"`)), pw("s3")},
		"unreadable secret": {workspaceOf(nil, redis(nil, "sh", "-c", `redis-server --requirepass "$(cat /run/secrets/pw)"`)), nil},
		"password file":     {workspaceOf(map[string]string{"redis-id:/run/pw": "s4\n"}, redis(map[string]string{"REDIS_PASSWORD_FILE": "/run/pw"})), pw("s4")},
		"config": {workspaceOf(map[string]string{
			"redis-id:/etc/redis.conf": "# requirepass no\nrequirepass \"c 1\"\nuser app on >c2 ~* +@all\nuser gone off >c3\ninclude /etc/more.conf\naclfile /etc/users.acl\n",
			"redis-id:/etc/more.conf":  "requirepass c4\ninclude /etc/more.conf",
			"redis-id:/etc/users.acl":  "user default on >c5 ~* +@all\nuser hashed on #abc ~* +@all",
		}, redis(nil, "redis-server", "/etc/redis.conf")), append(append(pw("c 1"), Credential{User: "app", Password: "c2"}), pw("c4", "c5")...)},
		"another's url": {workspaceOf(nil, redis(nil),
			service("app", "app", map[string]string{"CACHE_URL": "redis://:p%40ss@redis:6379/0", "OTHER": "redis://:no@elsewhere:6379"})), pw("p@ss")},
		"another's user": {workspaceOf(nil, redis(nil),
			service("app", "app", map[string]string{"U": "rediss://app:pw@shop-redis-1:6379"})), []Credential{{User: "app", Password: "pw"}}},
		"beside the host": {workspaceOf(nil, redis(nil),
			service("app", "app", map[string]string{"Cache__Host": "redis:6379", "Cache__Password": "k1", "DB_HOST": "pg", "DB_PASSWORD": "no"})), pw("k1")},
		"by the kind":       {workspaceOf(nil, redis(nil), service("app", "app", map[string]string{"REDIS_PASSWORD": "k2"})), pw("k2")},
		"another redis":     {workspaceOf(nil, redis(nil), service("app", "app", map[string]string{"REDIS_HOST": "redis2", "REDIS_PASSWORD": "no"})), nil},
		"connection string": {workspaceOf(nil, redis(nil), service("app", "app", map[string]string{"C": "redis:6379,password=k3,ssl=false"})), pw("k3")},
		"once":              {workspaceOf(nil, redis(nil, "redis-server", "--requirepass", "x"), service("app", "app", map[string]string{"REDIS_PASSWORD": "x"})), pw("x")},
		"none":              {workspaceOf(nil, redis(nil)), nil},
	}
	for name, c := range cases {
		if got := c.w.RedisLogins(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, plainLogins(got), plainLogins(c.want))
		}
	}
}

func plainLogins(list []Credential) []string {
	var out []string
	for _, c := range list {
		out = append(out, strings.Join([]string{c.User, c.Password, c.Token, c.Creds, c.Mechanism}, "|"))
	}
	return out
}

func TestNATSLogins(t *testing.T) {
	nats := func(env map[string]string, cmd ...string) Target { return service("nats", "nats:2", env, cmd...) }
	user := func(u, p string) Credential { return Credential{User: u, Password: p} }
	conf := `
port: 4222 # the usual
http: 0.0.0.0:8222
PASS = "from file"
jetstream { store_dir: /data, max_mem: 1G }
authorization {
  timeout: 2
  users = [
    { user: narrow, password: n1, permissions: { publish: ["a.>", 'b'], subscribe: { deny: ">" } } }
    {user: app, password: $PASS}, { user: "env", password: $FROM_ENV }
    { user: hashed, password: "$2a$11$abcdefghijklmnopqrstuv" }
    { nkey: UABC }
  ]
}
system_account: SYS
accounts: {
  SYS: { users: [ { user: sys, password: s1 } ] }
  A { users: [{user: a, password: a1}] }
}
include "more/token.conf"
`
	cases := map[string]struct {
		w    Workspace
		want []Credential
	}{
		"flags":       {workspaceOf(nil, nats(nil, "nats-server", "-js", "--user", "u", "--pass=p")), []Credential{user("u", "p")}},
		"token flag":  {workspaceOf(nil, nats(nil, "-auth", "tok")), []Credential{{Token: "tok"}}},
		"image's env": {workspaceOf(nil, nats(map[string]string{"NATS_USERNAME": "u", "NATS_PASSWORD": "p"})), []Credential{user("u", "p")}},
		"config": {workspaceOf(map[string]string{"nats-id:/etc/nats/n.conf": conf, "nats-id:/etc/nats/more/token.conf": "extra: 1"},
			nats(map[string]string{"FROM_ENV": "e1"}, "-c", "/etc/nats/n.conf")),
			[]Credential{user("app", "from file"), user("env", "e1"), user("a", "a1"), user("narrow", "n1"), user("sys", "s1")}},
		"included": {workspaceOf(map[string]string{"nats-id:/nats-server.conf": "include auth.conf", "nats-id:/auth.conf": "authorization: { token: t1 }"},
			nats(nil, "--config", "nats-server.conf")), []Credential{{Token: "t1"}}},
		"another's url": {workspaceOf(nil, nats(nil),
			service("app", "app", map[string]string{"SERVERS": "nats://other:4222,nats://u:p@nats:4222", "T": "nats://tok@nats:4222"})),
			[]Credential{user("u", "p"), {Token: "tok"}}},
		"beside the url": {workspaceOf(nil, nats(nil),
			service("app", "app", map[string]string{"NATS_URL": "nats://nats:4222", "NATS_USER": "u", "NATS_PASSWORD": "p"})), []Credential{user("u", "p")}},
		"creds": {workspaceOf(map[string]string{"app-id:/etc/app.creds": "-----BEGIN NATS USER JWT-----"}, nats(nil),
			service("app", "app", map[string]string{"NATS_CREDS": "/etc/app.creds"})), []Credential{{Creds: "-----BEGIN NATS USER JWT-----"}}},
		"none": {workspaceOf(nil, nats(nil, "-js")), nil},
	}
	for name, c := range cases {
		if got := c.w.NATSLogins(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, plainLogins(got), plainLogins(c.want))
		}
	}
}

// Broken configurations end, whatever they hold.
func TestNATSConfigIsBounded(t *testing.T) {
	for _, s := range []string{"{", "a: [", "a: [}", "]]]", "a = 'x", "}}}", ":::", "include", "include x", strings.Repeat("a{", 5000), strings.Repeat("a:[", 5000), `a: "\`, ", ; ,"} {
		natsConfigLogins("/x", nil, func(string) string { return s })
	}
}

func TestKafkaLogins(t *testing.T) {
	kafka := func(env map[string]string) Target { return service("kafka", "apache/kafka:3.9.0", env) }
	line := `org.apache.kafka.common.security.scram.ScramLoginModule required username="app" password="p1";`
	cases := map[string]struct {
		w    Workspace
		want []Credential
	}{
		"client's jaas": {workspaceOf(nil, kafka(nil), service("ui", "provectuslabs/kafka-ui", map[string]string{
			"KAFKA_CLUSTERS_0_BOOTSTRAPSERVERS": "kafka:9092", "KAFKA_CLUSTERS_0_PROPERTIES_SASL_MECHANISM": "SCRAM-SHA-512",
			"KAFKA_CLUSTERS_0_PROPERTIES_SASL_JAAS_CONFIG": line})), []Credential{{User: "app", Password: "p1", Mechanism: "SCRAM-SHA-512"}}},
		"client's pair": {workspaceOf(nil, kafka(nil), service("app", "app", map[string]string{
			"BROKERS": "other:9092,kafka:9092", "KAFKA_SASL_USERNAME": "u", "KAFKA_SASL_PASSWORD": "p", "KAFKA_SASL_MECHANISM": "PLAIN"})),
			[]Credential{{User: "u", Password: "p", Mechanism: "PLAIN"}}},
		"another broker's client": {workspaceOf(nil, kafka(nil), service("app", "app", map[string]string{
			"BROKERS": "kafka2:9092", "KAFKA_SASL_USERNAME": "u", "KAFKA_SASL_PASSWORD": "p"})), nil},
		"broker's jaas file": {workspaceOf(map[string]string{"kafka-id:/etc/jaas.conf": "KafkaServer {\n org.apache.kafka.common.security.plain.PlainLoginModule required\n username=\"admin\"\n password=\"a1\"\n user_admin=\"a1\"\n user_bob=\"b1\";\n};"},
			kafka(map[string]string{"KAFKA_OPTS": "-Djava.security.auth.login.config=/etc/jaas.conf"})),
			[]Credential{{User: "admin", Password: "a1", Mechanism: "PLAIN"}, {User: "bob", Password: "b1", Mechanism: "PLAIN"}}},
	}
	for name, c := range cases {
		if got := c.w.KafkaLogins(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, plainLogins(got), plainLogins(c.want))
		}
	}
}

func TestCredentialIsNotPrinted(t *testing.T) {
	c := Credential{User: "u", Password: "hunter2", Token: "hunter2"}
	if s := fmt.Sprintf("%v %+v %#v %s", c, c, c, []Credential{c}); strings.Contains(s, "hunter2") {
		t.Fatal(s)
	}
}
