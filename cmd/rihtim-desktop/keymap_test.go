package main

import (
	"os/exec"
	"strings"
	"testing"
)

// The keymap (frontend/keymap.js): a key press's names on other layouts, the defaults without a
// conflict, a changed key kept and matched, and a modifier pressed twice. Run in node, with the
// page's globals stubbed; without node the test is skipped.
func TestKeymap(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script := `
const vm = require("vm"), fs = require("fs"), assert = require("assert");
const same = (a, b, m) => assert.strictEqual(JSON.stringify(a), JSON.stringify(b), m);
for (const platform of ["Win32", "MacIntel"]) {
  let kept = { "nav.file": 7, "gone.action": ["Ctrl+Q"] }; // no list, and an action no longer there: both ignored
  const ctx = {
    navigator: { platform }, Event: class { constructor(t) { this.type = t; } }, document: { dispatchEvent() {} },
    window: { go: { main: { App: { SetKeymap: async (keys) => { kept = JSON.parse(JSON.stringify(keys)); } } } }, addEventListener() {} },
    RIHTIM_SAVED: { keymap: kept },
  };
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync("frontend/i18n.js", "utf8"), ctx);
  vm.runInContext(fs.readFileSync("frontend/keymap.js", "utf8") + ";this.KM = KM;", ctx);
  const ev = (o) => Object.assign({ ctrlKey: false, altKey: false, shiftKey: false, metaKey: false, code: "", timeStamp: 0 }, o);
  // no two actions of one scope share a default key
  for (const a of ctx.KM.actions) for (const k of ctx.kmKeys(a.id)) {
    same(ctx.kmConflicts(k, a.id).filter((c) => c.same), [], platform + ": " + a.id + " " + k);
  }
  if (platform !== "Win32") continue;
  same(ctx.kmNames(ev({ key: "f", code: "KeyF", ctrlKey: true, shiftKey: true })), ["Ctrl+Shift+F"]);
  // the Turkish keyboard's "-" key (where a US keyboard has "/"): Ctrl+- folds, Ctrl+. comments as Ctrl+/
  assert.strictEqual(ctx.kmFind(ev({ key: "-", code: "Slash", ctrlKey: true }), "editor."), "editor.fold");
  assert.strictEqual(ctx.kmFind(ev({ key: ".", code: "Slash", ctrlKey: true }), "editor."), "editor.lineComment");
  assert.strictEqual(ctx.kmFind(ev({ key: "ı", code: "KeyI", ctrlKey: true, shiftKey: true }), "editor."), "");
  assert.ok(ctx.kmIs(ev({ key: "+", code: "NumpadAdd", ctrlKey: true }), "editor.unfold"));
  assert.ok(ctx.kmIs(ev({ key: "y", code: "KeyY", ctrlKey: true }), "editor.deleteLine"));
  // a changed key: kept, matched, the old one no longer
  ctx.kmSet("nav.services", ["Ctrl+Shift+K"]);
  same(kept, { "nav.services": ["Ctrl+Shift+K"] });
  assert.ok(ctx.kmIs(ev({ key: "K", code: "KeyK", ctrlKey: true, shiftKey: true }), "nav.services"));
  assert.ok(!ctx.kmIs(ev({ key: "k", code: "KeyK", ctrlKey: true }), "nav.services"));
  ctx.kmSet("nav.services", ["Ctrl+K"]); // the default again: nothing kept
  same(kept, {});
  // Shift twice, within the time
  const shift = (t) => { const e = ev({ key: "Shift", code: "ShiftLeft", shiftKey: true, timeStamp: t }); ctx.kmTapKey(e); return e; };
  assert.ok(!ctx.kmIs(shift(1000), "nav.searchEverywhere"));
  assert.ok(ctx.kmIs(shift(1200), "nav.searchEverywhere"));
  shift(3000);
  assert.ok(!ctx.kmIs(shift(3900), "nav.searchEverywhere"));
  assert.strictEqual(ctx.kmLabel("Ctrl+Num +"), "Ctrl+Num +");
  assert.strictEqual(ctx.kmLabel("Alt+Shift+ArrowUp"), "Alt+Shift+↑");
}
process.stdout.write("ok");`
	cmd := exec.Command(node, "-e", script)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("node: %v\n%s", err, out)
	}
}
