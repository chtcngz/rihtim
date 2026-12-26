// node --test release-try/driver/impact.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { glob, impact, map } from "./impact.mjs";

test("globs", () => {
  for (const [g, f, want] of [["a/**", "a/b/c.go", true], ["**/*_test.go", "x_test.go", true], ["**/*_test.go", "a/b/x_test.go", true], ["a/*.go", "a/b/c.go", false], ["a/{b,c*}.js", "a/cde.js", true], ["a/{b,c*}.js", "a/d.js", false], ["a.b", "axb", false]])
    assert.equal(glob(g).test(f), want, `${g} ~ ${f}`);
});
test("a grid change runs the grid's and the layout's tests, and the core", () =>
  assert.deepEqual(impact("datacc", ["web/src/components/ResultsGrid.tsx"]).categories, ["core", "postgres", "layout"]));
test("a test or a document alone runs the core only", () =>
  assert.deepEqual(impact("rihtim", ["README.md", "internal/stack/stack_test.go"]).categories, ["core"]));
test("shared code, dependencies and unknown files run everything", () => {
  const all = Object.keys(map.categories);
  for (const [r, f] of [["rihtim", "go.mod"], ["rihtim", "cmd/rihtim-desktop/frontend/app.js"], ["rihtim", "cmd/rihtim-desktop/frontend/style.css"], ["rihtim", "cmd/rihtim-desktop/main.go"], ["rihtim", "new/thing.go"], ["datacc", "web/src/App.tsx"], ["datacc", "web/src/theme.css"], ["datacc", "web/package-lock.json"]])
    assert.deepEqual(impact(r, [f]).categories, all, f);
});
test("every category a rule names exists", () => {
  for (const rules of Object.values(map.repos)) for (const [g, cs] of rules) for (const c of cs) assert.ok(c === "none" || map.categories[c], `${g}: ${c}`);
});
test("Windows paths are understood", () => assert.ok(impact("rihtim", ["internal\\snapshot\\a.go"]).why.workspace));
test("the performance screen's own files run its tests, and it is skipped only by a menu entry that can exist", () => {
  assert.deepEqual(impact("rihtim", ["internal/perf/read.go"]).categories, ["core", "performance"]);
  for (const [c, q] of Object.entries(map.needs)) { assert.ok(map.categories[c], c); assert.match(q, /^aside \[data-view="[a-z]+"\]$/); }
});
