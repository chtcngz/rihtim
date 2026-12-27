// Column selection and several carets (edcarets.js) in the real editor, in a real browser.
// Run with node --test cmd/rihtim-desktop/tests/edcarets.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { hasBrowser, runPage } = require("./browser-page.cjs");

const read = (name) => readFileSync(require.resolve("../frontend/" + name), "utf8");
const scripts = ["i18n.js", "keymap.js", "edcarets.js", "editor.js", "edkeys.js"].map((f) => `<script>${read(f)}</script>`).join("");
const skip = { skip: !hasBrowser && "no browser" };

// Each run opens an editor on text, does what script says and gives what it returns. In the script:
// see() is the text with its selections in [ ] and its carets as |; key, type, drag and paste are the user's.
const run = async (t, text, script, lang = "yaml") => {
  const result = await runPage(t, `<!doctype html><meta charset="utf-8"><style>${read("style.css")}</style><body style="display:block"><div style="width:700px;height:400px;display:flex">
<div id="host" style="display:flex;flex:1"></div></div>${scripts}<script>
document.querySelector("#host").innerHTML = codeEditor({ id: "ed", text: ${JSON.stringify(text)}, lang: ${JSON.stringify(lang)} });
const ta = document.querySelector("#ed"), ed = ta.closest(".code-editor");
const at = (a, b = a) => { ta.focus(); ta.setSelectionRange(a, b); };
const see = () => {
  const v = shown(ta), marks = [];
  for (const s of mcSels(ta)) { if (s.a === s.h) marks.push([s.h, "|"]); else marks.push([mcFrom(s), "["], [mcTo(s), "]"]); }
  return marks.sort((x, y) => y[0] - x[0] || (x[1] === "]" ? 1 : -1)).reduce((o, [i, m]) => o.slice(0, i) + m + o.slice(i), v);
};
const key = (name, up = false) => {
  const parts = name.split("+"), k = parts.pop();
  const ev = new KeyboardEvent(up ? "keyup" : "keydown", { key: k, code: /^[a-z]$/i.test(k) ? "Key" + k.toUpperCase() : k, bubbles: true, cancelable: true,
    ctrlKey: parts.includes("Ctrl"), altKey: parts.includes("Alt"), shiftKey: parts.includes("Shift") });
  ta.dispatchEvent(ev);
  return ev.defaultPrevented;
};
const input = (inputType, data = null) => ta.dispatchEvent(new InputEvent("beforeinput", { inputType, data, bubbles: true, cancelable: true }));
const type = (s) => { for (const c of s) input("insertText", c); };
const clip = (what, text = "") => { const d = new DataTransfer(); if (text) d.setData("text/plain", text); ta.dispatchEvent(new ClipboardEvent(what, { clipboardData: d, bubbles: true, cancelable: true })); return d.getData("text/plain"); };
const mouse = (what, line, col, mods = "", button = 0) => {
  const r = ta.getBoundingClientRect();
  (what === "mousedown" ? ta : document).dispatchEvent(new MouseEvent(what, { bubbles: true, cancelable: true, button, buttons: what === "mouseup" ? 0 : 1, detail: 1,
    clientX: r.left + 12 + col * edCharWidth(ed), clientY: r.top + ED_PAD + (line + .5) * edLine(), altKey: mods.includes("A"), shiftKey: mods.includes("S"), ctrlKey: mods.includes("C") }));
};
const drag = (l0, c0, l1, c1, mods = "A", button = 0) => { mouse("mousedown", l0, c0, mods, button); mouse("mousemove", l1, c1, mods, button); mouse("mouseup", l1, c1, mods, button); };
(async () => { let out; try { out = await (async () => { ${script} })(); } catch (e) { out = "error: " + e.stack; } fetch("/", { method: "POST", body: JSON.stringify(out) }); })();
</script>`);
  return JSON.parse(result);
};

test("Alt+drag selects a column; typing, deleting and undo work on all of it", skip, async (t) => {
  assert.deepEqual(await run(t, "a: one\nb: two\nc\nd: six\n", `
    const out = [];
    drag(0, 3, 3, 6); out.push(see(), ed.querySelectorAll(".carets .caret").length, ed.querySelectorAll(".carets .sel").length);
    type("xy"); out.push(see());
    input("deleteContentBackward"); out.push(see());
    key("Ctrl+z"); key("Ctrl+z"); out.push(see());
    key("Ctrl+Shift+z"); out.push(see());
    key("Escape"); out.push(see(), ed.classList.contains("multi"));
    drag(3, 1, 0, 1, "", 1); out.push(see());
    return out;`), [
    "a: [one]\nb: [two]\nc\nd: [six]\n", 3, 3, // the short line is left out
    "a: xy|\nb: xy|\nc\nd: xy|\n",
    "a: x|\nb: x|\nc\nd: x|\n",
    "a: [one]\nb: [two]\nc\nd: [six]\n",
    "a: xy|\nb: xy|\nc\nd: xy|\n",
    "a: xy\nb: xy\nc\nd: xy|\n", false,
    "a|: xy\nb|: xy\nc|\nd|: xy\n", // nothing selected: every line has its caret
  ]);
});

test("a copied column goes back one piece to each caret, and as a column in column mode", skip, async (t) => {
  assert.deepEqual(await run(t, "aa 1\nbb 2\ncc 3", `
    const out = [];
    drag(0, 0, 2, 2); out.push(clip("copy"));
    key("End"); clip("paste", "aa\\nbb\\ncc"); out.push(see());
    clip("paste", "Z"); out.push(see());
    drag(0, 0, 2, 3); out.push(clip("cut"), see());
    key("Escape"); at(3); mcColumn(ta); clip("paste", "1\\n2\\n3\\n4"); out.push(see());
    return out;`), [
    "aa\nbb\ncc",
    "aa 1aa|\nbb 2bb|\ncc 3cc|",
    "aa 1aaZ|\nbb 2bbZ|\ncc 3ccZ|",
    "aa \nbb \ncc ", "|1aaZ\n|2bbZ\n|3ccZ",
    "1aa1Z\n2bb2Z\n3cc3Z\n   4|",
  ]);
});

test("Alt+J takes the same words one by one, Alt+Shift+J leaves one out, Ctrl+Alt+Shift+J takes all", skip, async (t) => {
  assert.deepEqual(await run(t, "db: x\ndb2: x\nuse: db\nmy: db", `
    const out = []; at(1);
    key("Alt+j"); out.push(see()); key("Alt+j"); out.push(see()); key("Alt+j"); out.push(see());
    key("Alt+Shift+J"); out.push(see());
    key("Ctrl+Alt+Shift+J"); type("pg"); out.push(see());
    key("Escape"); at(0, 1); key("Ctrl+Alt+Shift+J"); out.push(see());
    return out;`), [
    "[db]: x\ndb2: x\nuse: db\nmy: db", "[db]: x\ndb2: x\nuse: [db]\nmy: db", "[db]: x\ndb2: x\nuse: [db]\nmy: [db]",
    "[db]: x\ndb2: x\nuse: [db]\nmy: db",
    "pg|: x\ndb2: x\nuse: pg|\nmy: pg|",
    "[p]g: x\ndb2: x\nuse: [p]g\nmy: [p]g", // selected by hand: a part of a word too
  ]);
});

test("carets are added by Alt+Shift+click, Ctrl twice with an arrow, and at the ends of the lines", skip, async (t) => {
  assert.deepEqual(await run(t, "one\ntwo\nthree\nfour", `
    const out = []; at(1);
    drag(2, 2, 2, 2, "AS"); out.push(see()); drag(2, 2, 2, 2, "AS"); out.push(see());
    key("Control"); key("Control", true); key("Ctrl+Control"); key("Ctrl+ArrowDown"); key("Ctrl+ArrowDown"); out.push(see());
    key("Ctrl+ArrowUp"); out.push(see()); key("Control", true);
    key("Escape"); at(0, 9); key("Alt+Shift+G"); out.push(see());
    key("Shift+Home"); out.push(see());
    drag(3, 0, 3, 2, "CAS"); out.push(see());
    return out;`), [
    "o|ne\ntwo\nth|ree\nfour", "o|ne\ntwo\nthree\nfour",
    "o|ne\nt|wo\nt|hree\nfour", "o|ne\nt|wo\nthree\nfour",
    "one|\ntwo|\nthree|\nfour", "[one]\n[two]\n[three]\nfour", "[one]\n[two]\n[three]\n[fo]ur",
  ]);
});

test("column selection mode: Shift+arrows select a column, past a short line too", skip, async (t) => {
  assert.deepEqual(await run(t, "abcd\nx\nefgh", `
    const out = []; at(1); key("Alt+Shift+Insert"); out.push(!!ed.querySelector(".code-column"));
    for (const k of ["Right", "Right", "Down", "Down"]) key("Shift+Arrow" + k); out.push(see());
    key("Shift+ArrowLeft"); out.push(see());
    drag(0, 0, 2, 1, ""); out.push(see());
    key("Alt+Shift+Insert"); out.push(!!ed.querySelector(".code-column"), key("Shift+ArrowRight") && !mcGet(ta));
    return out;`), [true, "a[bc]d\nx\ne[fg]h", "a[b]cd\nx\ne[f]gh", "[a]bcd\n[x]\n[e]fgh", false, false]);
});

test("the editing keys work at every caret, each as one step of the undo", skip, async (t) => {
  const text = "a:\n  b: 1\n  c: 2\nd: 3";
  assert.deepEqual(await run(t, text, `
    const out = {};
    for (const k of ["Ctrl+d", "Ctrl+y", "Ctrl+Shift+U", "Ctrl+/", "Alt+Shift+ArrowUp", "Alt+Shift+ArrowDown", "Tab", "Shift+Tab", "Shift+Enter", "Ctrl+Alt+Enter", "Enter", "Home", "End", "Ctrl+ArrowRight", "Ctrl+w"]) {
      drag(1, 2, 2, 2); key(k); out[k] = see();
      if (ta.value !== ${JSON.stringify(text)}) { key("Ctrl+z"); if (see() !== "a:\\n  |b: 1\\n  |c: 2\\nd: 3") out[k] += " UNDO " + see(); }
    }
    drag(1, 2, 2, 2); key("Ctrl+w"); key("Ctrl+w"); key("Ctrl+Shift+W"); key("Ctrl+Shift+W"); out.shrink = see();
    drag(0, 0, 3, 0); key("Alt+Shift+ArrowUp"); out.top = see();
    return out;`), {
    "Ctrl+d": "a:\n  b: 1\n  |b: 1\n  c: 2\n  |c: 2\nd: 3", "Ctrl+y": "a:\nd:| 3", "Ctrl+Shift+U": "a:\n  |B: 1\n  |C: 2\nd: 3",
    "Ctrl+/": "a:\n#  |b: 1\n#  |c: 2\nd: 3", "Alt+Shift+ArrowUp": "  |b: 1\n  |c: 2\na:\nd: 3", "Alt+Shift+ArrowDown": "a:\nd: 3\n  |b: 1\n  |c: 2",
    Tab: "a:\n    |b: 1\n    |c: 2\nd: 3", "Shift+Tab": "a:\n|b: 1\n|c: 2\nd: 3",
    "Shift+Enter": "a:\n  b: 1\n  |\n  c: 2\n  |\nd: 3", "Ctrl+Alt+Enter": "a:\n  |\n  b: 1\n  |\n  c: 2\nd: 3", Enter: "a:\n  \n  |b: 1\n  \n  |c: 2\nd: 3",
    Home: "a:\n|  b: 1\n|  c: 2\nd: 3", End: "a:\n  b: 1|\n  c: 2|\nd: 3", "Ctrl+ArrowRight": "a:\n  b|: 1\n  c|: 2\nd: 3", "Ctrl+w": "a:\n  [b]: 1\n  [c]: 2\nd: 3",
    shrink: "a:\n  |b: 1\n  |c: 2\nd: 3", top: "|a:\n|  b: 1\n|  c: 2\n|d: 3",
  });
});

test("what is folded is not lost by an edit at several carets, and comes back folded on undo", skip, async (t) => {
  assert.deepEqual(await run(t, "a:\n  x: 1\nb:\n  y: 2\nc: 3", `
    foldAll(ta); const folded = shown(ta);
    drag(0, 0, 2, 0); type("k"); const typed = ta.value; key("Ctrl+z");
    return [folded, typed, ta.value, shown(ta) === folded, see()];`),
  ["a:\nb:\nc: 3", "ka:\n  x: 1\nkb:\n  y: 2\nkc: 3", "a:\n  x: 1\nb:\n  y: 2\nc: 3", true, "|a:\n|b:\n|c: 3"]);
});

test("a click or a text put in leaves one caret; Ctrl+Shift+M goes to the matching bracket", skip, async (t) => {
  assert.deepEqual(await run(t, `{"a": ["}", 1],\n "b": 2}`, `
    const out = []; at(0); key("Ctrl+Shift+M"); out.push(ta.selectionStart); key("Ctrl+Shift+M"); out.push(ta.selectionStart);
    at(9); key("Ctrl+Shift+M"); out.push(ta.selectionStart);
    drag(0, 0, 1, 0); out.push(mcSels(ta).length); mouse("mousedown", 0, 3); out.push(mcSels(ta).length);
    drag(0, 0, 1, 0); ta.value = "new"; codeSync(ta); out.push(mcSels(ta).length, ed.classList.contains("multi"));
    return out;`, "json"), [23, 0, 13, 2, 1, 1, false]);
});
