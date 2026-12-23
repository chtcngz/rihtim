package explorer

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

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
		"config": {workspaceOf(map[string]string{
			"redis-id:/etc/redis.conf": "# requirepass no\nrequirepass \"c 1\"\nuser app on >c2 ~* +@all\nuser gone off >c3\ninclude /etc/more.conf\naclfile /etc/users.acl\n",
			"redis-id:/etc/more.conf":  "requirepass c4\ninclude /etc/more.conf",
			"redis-id:/etc/users.acl":  "user default on >c5 ~* +@all\nuser hashed on #abc ~* +@all",
		}, redis(nil, "redis-server", "/etc/redis.conf")), append(append(pw("c 1"), Credential{User: "app", Password: "c2"}), pw("c4")...)},
		"another's url": {workspaceOf(nil, redis(nil),
			service("app", "app", map[string]string{"CACHE_URL": "redis://:p%40ss@redis:6379/0", "OTHER": "redis://:no@elsewhere:6379"})), pw("p@ss")},
		"another's user": {workspaceOf(nil, redis(nil),
			service("app", "app", map[string]string{"U": "rediss://app:pw@shop-redis-1:6379"})), []Credential{{User: "app", Password: "pw"}}},
		"beside the host": {workspaceOf(nil, redis(nil),
			service("app", "app", map[string]string{"Cache__Host": "redis:6379", "Cache__Password": "k1", "DB_HOST": "pg", "DB_PASSWORD": "no"})), pw("k1")},
		"by the kind":                       {workspaceOf(nil, redis(nil), service("app", "app", map[string]string{"SERVER": "redis", "REDIS_PASSWORD": "k2"})), pw("k2")},
		"by the kind, connected to nothing": {workspaceOf(nil, redis(nil), service("app", "app", map[string]string{"CACHE_STORE": "redis", "REDIS_PASSWORD": "no"})), nil},
		"password in a file": {workspaceOf(map[string]string{"app-id:/run/s": "k5\n"}, redis(nil),
			service("app", "app", map[string]string{"REDIS_HOST": "redis", "REDIS_PASSWORD_FILE": "/run/s"})), pw("k5")},
		"no prefix":   {workspaceOf(nil, redis(nil), service("app", "app", map[string]string{"HOST": "redis:6379", "PASSWORD": "no"})), nil},
		"two of them": {workspaceOf(nil, redis(nil), service("app", "app", map[string]string{"HOST": "redis", "REDIS_LOCK_HOST": "redis2", "REDIS_PASSWORD": "no"})), nil},
		"another network": {workspaceOf(nil, redis(nil), Target{ID: "far", Env: map[string]string{"U": "redis://:no@redis:6379"},
			Networks: map[string]docker.NetworkEndpoint{"other": {}}}), nil},
		"another redis":     {workspaceOf(nil, redis(nil), service("app", "app", map[string]string{"REDIS_HOST": "redis2", "REDIS_PASSWORD": "no"})), nil},
		"connection string": {workspaceOf(nil, redis(nil), service("app", "app", map[string]string{"C": "redis:6379,password=k3,ssl=false"})), pw("k3")},
		"once":              {workspaceOf(nil, redis(nil), service("a", "app", map[string]string{"REDIS_URL": "redis://:x@redis"}), service("b", "app", map[string]string{"REDIS_HOST": "redis", "REDIS_PASSWORD": "x"})), pw("x")},
		"none":              {workspaceOf(nil, redis(nil)), nil},
	}
	for name, c := range cases {
		if got := c.w.RedisLogins(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, plainLogins(got), plainLogins(c.want))
		}
	}
}

func TestRedisOwnPassword(t *testing.T) {
	files := map[string]string{"redis-id:/run/secrets/pw": "s3\n"}
	cases := []struct {
		env  map[string]string
		cmd  []string
		want string
	}{
		{nil, []string{"redis-server", "--requirepass", "a b"}, "a b"},
		{map[string]string{"P": "x1"}, []string{"sh", "-c", `exec redis-server --requirepass "$P"`}, "x1"},
		{nil, []string{"sh", "-c", `redis-server --requirepass "$(cat /run/secrets/pw)"`}, "s3"},
		{nil, []string{"sh", "-c", `redis-server --requirepass "$(cat /run/secrets/other)"`}, ""},
		{map[string]string{"REDIS_PASSWORD_FILE": "/run/secrets/pw"}, nil, "s3"},
		{nil, nil, ""},
	}
	for _, c := range cases {
		if got := workspaceOf(files, service("redis", "redis:7", c.env, c.cmd...)).redisOwnPassword(); got != c.want {
			t.Errorf("%v %v: %q, want %q", c.env, c.cmd, got, c.want)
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
			[]Credential{user("app", "from file"), user("env", "e1"), user("a", "a1")}},
		"narrowed last, system never": {workspaceOf(map[string]string{"nats-id:/n.conf": `
system_account: SYS
authorization { users: [{user: narrow, password: n1, permissions: {publish: "a"}}, {user: app, password: p}] }
accounts { SYS { users: [{user: sys, password: s1}] } }`}, nats(nil, "sh", "-c", "exec nats-server -c /n.conf")), []Credential{user("app", "p"), user("narrow", "n1")}},
		"included": {workspaceOf(map[string]string{"nats-id:/nats-server.conf": "include auth.conf", "nats-id:/auth.conf": "authorization: { token: t1 }"},
			nats(nil, "--config", "nats-server.conf")), []Credential{{Token: "t1"}}},
		"another's url": {workspaceOf(nil, nats(nil),
			service("app", "app", map[string]string{"SERVERS": "nats://other:4222,nats://u:p@nats:4222", "T": "nats://tok@nats:4222"})),
			[]Credential{user("u", "p"), {Token: "tok"}}},
		"beside the url": {workspaceOf(nil, nats(nil),
			service("app", "app", map[string]string{"NATS_URL": "nats://nats:4222", "NATS_USER": "u", "NATS_PASSWORD": "p"})), []Credential{user("u", "p")}},
		"creds": {workspaceOf(map[string]string{"app-id:/etc/app.creds": "-----BEGIN NATS USER JWT-----"}, nats(nil),
			service("app", "app", map[string]string{"NATS_URL": "nats://nats:4222", "NATS_CREDS": "/etc/app.creds"})), []Credential{{Creds: "-----BEGIN NATS USER JWT-----"}}},
		"another server's creds": {workspaceOf(map[string]string{"app-id:/etc/app.creds": "-----BEGIN NATS USER JWT-----"}, nats(nil),
			service("app", "app", map[string]string{"NATS_URL": "nats://cloud:4222", "NATS_CREDS": "/etc/app.creds"})), nil},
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
	line := func(user, password string) string {
		return `org.apache.kafka.common.security.scram.ScramLoginModule required username="` + user + `" password="` + password + `";`
	}
	app := func(env map[string]string) Target { return service("app", "app", env) }
	cases := map[string]struct {
		w       Workspace
		offered []string
		want    []Credential
	}{
		"client's jaas": {workspaceOf(nil, kafka(nil), app(map[string]string{
			"KAFKA_CLUSTERS_0_BOOTSTRAPSERVERS": "kafka:9092", "KAFKA_CLUSTERS_0_PROPERTIES_SASL_MECHANISM": "SCRAM-SHA-512",
			"KAFKA_CLUSTERS_0_PROPERTIES_SASL_JAAS_CONFIG": line("app", "p1")})), nil, []Credential{{User: "app", Password: "p1", Mechanism: "SCRAM-SHA-512"}}},
		// A UI of two clusters: the other one's login is not for this broker.
		"a UI of two clusters": {workspaceOf(nil, kafka(nil), app(map[string]string{
			"KAFKA_CLUSTERS_0_BOOTSTRAPSERVERS": "prod.example.com:9092", "KAFKA_CLUSTERS_0_PROPERTIES_SASL_JAAS_CONFIG": line("prod", "secret"),
			"KAFKA_CLUSTERS_0_PROPERTIES_SASL_MECHANISM": "SCRAM-SHA-256",
			"KAFKA_CLUSTERS_1_BOOTSTRAPSERVERS":          "kafka:9092", "KAFKA_CLUSTERS_1_PROPERTIES_SASL_JAAS_CONFIG": line("dev", "p1")})),
			nil, []Credential{{User: "dev", Password: "p1", Mechanism: "SCRAM-SHA-512"}}},
		"a mirror": {workspaceOf(nil, kafka(nil), app(map[string]string{
			"SOURCE_BOOTSTRAP_SERVERS": "prod.example.com:9092", "SOURCE_SASL_USERNAME": "prod", "SOURCE_SASL_PASSWORD": "secret",
			"TARGET_BOOTSTRAP_SERVERS": "kafka:9092", "TARGET_SASL_USERNAME": "dev", "TARGET_SASL_PASSWORD": "p"})), nil, []Credential{{User: "dev", Password: "p"}}},
		"not told apart": {workspaceOf(nil, kafka(nil), app(map[string]string{
			"BROKERS": "kafka:9092", "PROD_BROKERS": "prod.example.com:9092", "SASL_USERNAME": "u", "SASL_PASSWORD": "p"})), nil, nil},
		"client's pair": {workspaceOf(nil, kafka(nil), app(map[string]string{
			"BROKERS": "other:9092,kafka:9092", "KAFKA_SASL_USERNAME": "u", "KAFKA_SASL_PASSWORD": "p", "KAFKA_SASL_MECHANISM": "PLAIN"})),
			nil, []Credential{{User: "u", Password: "p", Mechanism: "PLAIN"}}},
		"another broker's client": {workspaceOf(nil, kafka(nil), app(map[string]string{
			"BROKERS": "kafka2:9092", "KAFKA_SASL_USERNAME": "u", "KAFKA_SASL_PASSWORD": "p"})), nil, nil},
		"its registry's login": {workspaceOf(nil, kafka(nil), app(map[string]string{
			"KAFKA_BROKERS": "kafka:9092", "KAFKA_SCHEMA_REGISTRY_USER": "r", "KAFKA_SCHEMA_REGISTRY_PASSWORD": "no", "DB_USER": "d", "DB_PASSWORD": "no"})), nil, nil},
		"mechanism not offered": {workspaceOf(nil, kafka(nil), app(map[string]string{
			"KAFKA_BROKERS": "kafka:9092", "KAFKA_SASL_USERNAME": "u", "KAFKA_SASL_PASSWORD": "p", "KAFKA_SASL_MECHANISM": "PLAIN"})), []string{"SCRAM-SHA-256"}, nil},
		"which SCRAM is not said": {workspaceOf(nil, kafka(nil), app(map[string]string{
			"KAFKA_BROKERS": "kafka:9092", "J": line("u", "p")})), []string{"PLAIN", "SCRAM-SHA-256"}, []Credential{{User: "u", Password: "p", Mechanism: "SCRAM-SHA-256"}}},
		"broker's jaas file": {workspaceOf(map[string]string{"kafka-id:/etc/jaas.conf": "KafkaServer {\n org.apache.kafka.common.security.plain.PlainLoginModule required\n username=\"admin\"\n password=\"a1\"\n user_admin=\"a1\"\n user_bob=\"b1\";\n};"},
			kafka(map[string]string{"KAFKA_OPTS": "-Djava.security.auth.login.config=/etc/jaas.conf"})), nil,
			[]Credential{{User: "admin", Password: "a1", Mechanism: "PLAIN"}, {User: "bob", Password: "b1", Mechanism: "PLAIN"}}},
	}
	for name, c := range cases {
		if got := c.w.KafkaLogins(c.offered); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, plainLogins(got), plainLogins(c.want))
		}
	}
}

// Few logins are tried, fewer for one user: a service may lock an account that is refused too often.
func TestLoginsAreLimited(t *testing.T) {
	c := func(user, password string) Credential { return Credential{User: user, Password: password} }
	all := []Credential{c("a", "1"), c("a", "2"), c("a", "3"), {}, c("b", "1"), c("b", "2"), c("c", "1")}
	if got, want := limitLogins(all), []Credential{c("a", "1"), c("a", "2"), c("b", "1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q", plainLogins(got))
	}
	// The one its own settings hold counts, and is not tried again.
	if got, want := limitLogins(all, c("a", "1")), []Credential{c("a", "2"), c("b", "1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("after one: %q", plainLogins(got))
	}
}

func TestRefusedLoginsAreLeftAlone(t *testing.T) {
	var r Refusals
	a, b := Credential{User: "a", Password: "1"}, Credential{User: "b", Password: "2"}
	r.Add("k1", a)
	if got := r.Without("k1", []Credential{a, b}); !reflect.DeepEqual(got, []Credential{b}) {
		t.Errorf("refused: %q", plainLogins(got))
	}
	if got := r.Without("k2", []Credential{a}); len(got) != 1 {
		t.Error("another container's refusal counted")
	}
	r.at[refusalKey("k1", a)] = time.Now().Add(-refusalKept - time.Second)
	if got := r.Without("k1", []Credential{a}); len(got) != 1 {
		t.Error("kept for ever")
	}
	if r.Add("k1", b); len(r.at) != 1 {
		t.Errorf("%d kept, the old one should be gone", len(r.at))
	}
}

// The services stopped are looked at last: one moved to the IDE still says how it connects.
func TestWorkspaceOrder(t *testing.T) {
	a, ad := sibling("a", "a", "app", nil)
	b, bd := sibling("b", "b", "app", nil)
	a.State, ad.Running = "exited", false
	eng := &fakeEngine{listed: []docker.Container{a, b}, others: map[string]docker.ContainerDetails{"a": ad, "b": bd}}
	w := LoadWorkspace(t.Context(), eng, service("redis", "redis:7", nil))
	if len(w.Peers) != 2 || w.Peers[0].ID != "b" || eng.filters[0]["label"][0] != "com.docker.compose.project=shop" {
		t.Fatalf("%+v %v", w.Peers, eng.filters)
	}
}

func TestCredentialIsNotPrinted(t *testing.T) {
	c := Credential{User: "u", Password: "hunter2", Token: "hunter2"}
	if s := fmt.Sprintf("%v %+v %#v %s", c, c, c, []Credential{c}); strings.Contains(s, "hunter2") {
		t.Fatal(s)
	}
}
