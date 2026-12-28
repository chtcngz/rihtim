// Run with node --test cmd/rihtim-desktop/tests/gemini-draw.test.cjs
// The gemini-design skill's drawing of a screen: what it takes from a page, and that it gets pasted.
const test = require("node:test");
const assert = require("node:assert/strict");
const { hasBrowser, runPage } = require("./browser-page.cjs");
const { collect, pack, script } = require("../../../.claude/skills/gemini-design/draw.cjs");

const page = `<!doctype html><meta charset="utf-8"><body style="margin:0;background:#11161d;color:#fff;font:14px sans-serif">
<header style="height:40px;background:color(srgb 0.2 0.4 0.6)">Orders</header>
<p style="width:90px;margin:0">one two three four five six seven</p>
<div style="width:60px;overflow:hidden;white-space:nowrap;text-overflow:ellipsis"><span>cut off on the right side</span></div>
<div style="display:none">not shown</div>
<input placeholder="Filter"><input type="password" value="hunter2">
<svg width="16" height="16"></svg>
<section style="width:100px;height:20px;box-shadow:inset 3px 0 0 #a3d65c">Chosen</section>
<meter min="0" max="10" value="5" style="display:block;width:80px;height:10px"></meter>
<div class="ql-editor" contenteditable="true"></div>
<script>
const say = x => fetch("/", { method: "POST", body: JSON.stringify(x) });
document.querySelector(".ql-editor").addEventListener("paste", e => {
  for (const f of e.clipboardData.files) document.body.append(Object.assign(document.createElement("uploader-file-preview"), { title: f.name + " " + f.type }));
});
(async () => {
  const seen = (${collect})({ maxText: 60 });
  const part = (${collect})({ maxText: 60, only: "section" });
  PASTE;
  const again = PASTE_AGAIN;
  say({ seen, part, again, file: document.querySelector("uploader-file-preview")?.title });
})().catch(e => say({ error: e.stack }));
</script>`;

test("a screen is read as drawn and pasted as one picture", { skip: !hasBrowser && "no browser" }, async (t) => {
  const sample = pack("orders", { width: 300, height: 200 }, {
    rects: [[0, 0, 300, 200, 0, "11161d", ""]], texts: [[8, 20, "a | b", "14,ffffff,00"]], icons: [[5, 5, 16, 16, "ffffff"]],
  });
  const got = JSON.parse(await runPage(t, page.replace("PASTE;", () => script([sample]) + ";").replace("PASTE_AGAIN", () => script([sample], { again: true }))));
  assert.equal(got.error, undefined);
  const texts = got.seen.texts.map((e) => e[2]);
  assert.ok(texts.includes("Orders") && texts.includes("Filter"), texts.join());
  assert.ok(got.seen.rects.some((e) => e[5] === "336699"), "a color(srgb …) ground keeps its color");
  assert.ok(texts.filter((x) => /^(one|three|five|seven)/.test(x)).length > 1, "wrapped text comes line by line: " + texts);
  assert.ok(texts.some((x) => /^cut.*…$/.test(x)) && !texts.some((x) => /side/.test(x)), "cut text is cut: " + texts);
  assert.ok(!/hunter2|not shown/.test(texts.join()), "neither passwords nor hidden text");
  assert.equal(got.seen.icons.length, 1);
  assert.ok(got.seen.rects.some((e) => e[2] === 3 && e[3] === 20 && e[5] === "a3d65c"), "the line of a chosen row");
  assert.ok(got.seen.rects.some((e) => e[2] === 40 && e[3] === 10), "a half full meter");
  assert.deepEqual(got.part.texts.map((e) => e[2]), ["Chosen"]);
  assert.equal(got.again, "2 of 1", "the second script pastes with the code of the first");
  assert.equal(got.file, "orders.png image/png");
});

test("things that look the same are written once", () => {
  const p = pack("x", { width: 10, height: 10 }, {
    rects: [[0, 0, 5, 5, 0, "111111", ""], [0, 5, 5, 5, 0, "111111", ""]],
    texts: [[1, 2, "a", "12,ffffff,00"], [9, 2, "b|c", "12,ffffff,00"]], icons: [],
  });
  assert.equal(p.r, "0,111111,:0,0,5,5;0,5,5,5");
  assert.deepEqual(p.t, { "12,ffffff,00": "2~1 a~9 b/c" });
});
