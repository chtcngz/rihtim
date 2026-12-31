// Run with node --test cmd/rihtim-desktop/tests/terminal-input.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const read = (f) => readFileSync(require.resolve("../frontend/" + f), "utf8");
const js = read("terminal.js"), at = js.indexOf("async function typeInto");
const context = vm.createContext({});
vm.runInContext(js.slice(at, js.indexOf("\n}\n", at) + 3) + "\nthis.typeInto = typeInto;", context);

const wait = (ms) => new Promise((r) => setTimeout(r, ms));

// Both terminals' onData handlers, as they are in the files, on a backend whose earlier calls take longer.
for (const [file, call] of [["terminal.js", "TerminalInput"], ["hostterm.js", "HostTerminalInput"]])
  test(`${call}: fast typing arrives in the order it was typed`, async () => {
    const src = read(file), from = src.indexOf("s.term.onData("), s = { id: "a", status: "open", term: {} };
    let type, got = "", left = 20;
    s.term.onData = (f) => { type = f; };
    const api = () => ({ [call]: async (id, text) => { await wait((left -= 1)); got += text; } });
    vm.runInNewContext(src.slice(from, src.indexOf("\n  });", from) + 6), { s, api, typeInto: context.typeInto });
    const typed = "echo $((6*7))-tamam\r";
    for (const c of typed) type(c);
    await wait(150);
    assert.equal(got, typed);
  });

test("a call that fails does not hold back what is typed next; another session does not get the text of the one before", async () => {
  const s = { id: "a" }, got = [];
  let first = true;
  const write = async (id, text) => { await wait(2); if (first) { first = false; throw new Error("no"); } got.push([id, text]); };
  context.typeInto(s, "x", write);
  context.typeInto(s, "y", write);
  await wait(30);
  assert.deepEqual(got, [["a", "y"]]);
  context.typeInto(s, "1", write);
  context.typeInto(s, "2", write);
  s.id = "b";
  context.typeInto(s, "3", write);
  await wait(30);
  assert.deepEqual(got.slice(1), [["a", "1"], ["b", "3"]]);
  s.id = null;
  context.typeInto(s, "z", write);
  await wait(10);
  assert.equal(got.length, 3);
});
