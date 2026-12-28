// Run with node --test cmd/rihtim-desktop/tests/untranslated.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync, readdirSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");

const dir = join(__dirname, "../frontend");

// Names, examples and units: the same in every language.
const SAME = new Set(["main", "IntelliJ", "Dockerfile", "Aa", "bridge", "my-backups", "KiB/s", "Traefik Studio", "Docker Desktop", "localhost",
  "auth@file audit@docker", "api-dev", "X-Debug", "rihtim/prod", "postgres:16", "docker.io"]);
const example = (s) => SAME.has(s) || /^(https?:\/\/\S+(, )?)+$/.test(s) || /^[\w.-]+\.[\w.-]+(:\d+)?(\/\S*)?$/.test(s);

// raw is the English a line of markup shows without asking for its translation.
function raw(line) {
  const s = line.replace(/__\((?:"(?:[^"\\]|\\.)*")/g, "__(");
  if (s.trim().startsWith("//")) return [];
  return [
    ...s.matchAll(/(?:title|placeholder|aria-label)="([A-Za-z][^"$<>{}]*[a-z][^"$<>{}]*)"/g),
    ...s.matchAll(/>\s*([A-Z][a-z]+[^<>${}`"]*)</g),
    // A plural's s put after a translated text: "3 konteyners".
    ...s.matchAll(/(\}\$\{[^{}]*=== 1 \? "" : "(?:s|es)"\})/g),
  ].map((m) => m[1].trim()).filter((t) => !example(t));
}

test("the scan sees raw English and lets translated text and examples through", () => {
  assert.deepEqual(raw('<button title="Delete">'), ["Delete"]);
  assert.deepEqual(raw("<dt>Server ID</dt>"), ["Server ID"]);
  assert.equal(raw('`${__("{0} link", n)}${n === 1 ? "" : "s"}`').length, 1);
  assert.deepEqual(raw('<button title="${__("Delete")}">${__("Delete")}</button>'), []);
  assert.deepEqual(raw('<input placeholder="https://hooks.slack.com/services/...">'), []);
});

test("no text of the window skips its translation", () => {
  const found = [];
  for (const f of readdirSync(dir)) {
    if (!f.endsWith(".js") || f.startsWith("i18n")) continue;
    readFileSync(join(dir, f), "utf8").split("\n").forEach((line, i) => {
      for (const t of raw(line)) found.push(`${f}:${i + 1} ${t}`);
    });
  }
  assert.deepEqual(found, []);
});

test("a service's head tells its container's state in the window's language", () => {
  assert.match(readFileSync(join(dir, "app.js"), "utf8"), /__\("Container"\)\} <b>\$\{esc\(statusText\(s\.container\.status\)\)\}/);
});

test("the editor finds the line in an error of either language", () => {
  const src = readFileSync(join(dir, "editor.js"), "utf8");
  const from = src.indexOf("function codeProblem(");
  const context = vm.createContext({ __: (s) => s, codeErrLine() {} });
  vm.runInContext(src.slice(from, src.indexOf("\n}\n", from) + 3) + "\nthis.codeProblem = codeProblem;", context);
  for (const text of ["rihtim.yaml: yaml: line 7: mapping values", "rihtim.yaml: yaml: satır 7: mapping values", "satır 7: services bir eşleme (mapping) olmalı"]) {
    const ed = { dataset: {}, classList: { toggle() {} }, querySelector: () => null };
    context.codeProblem(ed, {}, text);
    assert.equal(ed.dataset.errLine, "7", text);
  }
});
