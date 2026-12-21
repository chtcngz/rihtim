package main

import (
	"encoding/json"
	"os/exec"
	"testing"
)

// connOf (frontend/plugins.js) turns a form's draft into the connection that is saved. It is run
// in node, with the page's globals stubbed; without node the test is skipped.
func TestConnOf(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script := `
const vm = require("vm"), fs = require("fs");
const noop = () => {};
const ctx = { document: { addEventListener: noop }, window: { addEventListener: noop }, state: {} };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync("frontend/i18n.js", "utf8"), ctx);
vm.runInContext(fs.readFileSync("frontend/plugins.js", "utf8"), ctx);
const redis = { needs: ["redis"] }, kafka = { needs: ["kafka"] };
const out = {
  redis: ctx.connOf({ bootstrap: " redis:6379 ", protocol: "PLAINTEXT", username: "app", password: "pw", db: "2", tls: true }, redis),
  kafkaPlain: ctx.connOf({ bootstrap: "kafka:9092", username: "u", password: "p", tls: true, db: 3 }, kafka),
  kafkaSasl: ctx.connOf({ bootstrap: "kafka:9092", protocol: "SASL_SSL", username: "u", password: "p" }, kafka),
};
process.stdout.write(JSON.stringify(out));`
	cmd := exec.Command(node, "-e", script)
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	type conn struct {
		Bootstrap, Protocol, Mechanism, Username, Password string
		TLS                                                bool
		DB                                                 int
	}
	var got map[string]conn
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	if r := got["redis"]; r.Bootstrap != "redis:6379" || r.Username != "app" || r.Password != "pw" || r.DB != 2 || !r.TLS || r.Protocol != "" {
		t.Errorf("redis: the user and password are kept: %+v", r)
	}
	if k := got["kafkaPlain"]; k.Username != "" || k.Password != "" || k.TLS || k.DB != 0 || k.Protocol != "PLAINTEXT" {
		t.Errorf("kafka without SASL: %+v", k)
	}
	if k := got["kafkaSasl"]; k.Username != "u" || k.Password != "p" || k.Mechanism != "PLAIN" {
		t.Errorf("kafka with SASL: %+v", k)
	}
}
