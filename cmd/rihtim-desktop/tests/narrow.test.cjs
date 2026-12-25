// The narrowest window (main.go's MinWidth) in a real browser: nothing covers or squeezes away its neighbour.
// Run with node --test cmd/rihtim-desktop/tests/narrow.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { hasBrowser, runPage } = require("./browser-page.cjs");

const read = (name) => readFileSync(require.resolve("../frontend/" + name), "utf8");
const css = read("style.css") + read("engine.css");
// The room beside the sidebar at 980 px.
const page = (body, script) => `<!doctype html><meta charset="utf-8"><style>${css}</style><body style="display:block;overflow:auto"><div id="col" style="width:764px">${body}</div>
<script>const box=(e)=>e.getBoundingClientRect(),all=(s)=>[...document.querySelectorAll(s)];
fetch("/",{method:"POST",body:JSON.stringify((()=>{${script}})())})</script>`;

test("an open panel's tab covers none of the service's tabs", { skip: !hasBrowser && "no browser" }, async (t) => {
  const tabs = ["Logs", "Terminal", "Environment", "Switch", "Image", "Files", "YAML"].map((x) => `<button class="tab">${x}</button>`).join("");
  const result = await runPage(t, page(`<div class="xp-bar"><h1>kafka</h1><span class="pill docker"><span class="dot docker"></span>Docker</span>
    <div class="tabs">${tabs}<button class="tab pn-tab active"><span>Rıhtım Kafka</span><span class="pn-x">×</span></button></div>
    <span class="spacer"></span><button class="btn">Connection settings</button><button class="icon-btn">↻</button></div>`, `
    const tabs = all(".tab"), bar = box(document.querySelector(".xp-bar")), covered = [];
    for (const a of tabs) for (const b of tabs) if (a !== b) { const x = box(a), y = box(b); if (x.left < y.right - 1 && y.left < x.right - 1 && x.top < y.bottom - 1 && y.top < x.bottom - 1) covered.push(a.innerText); }
    const reached = tabs.filter((e) => { const r = box(e); const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); return hit && e.contains(hit); });
    return { covered, reached: reached.length, inside: tabs.every((e) => box(e).right <= bar.right && box(e).bottom <= bar.bottom) };`));
  assert.deepEqual(JSON.parse(result), { covered: [], reached: 8, inside: true });
});

test("the containers' Image column keeps room for the name beside ports", { skip: !hasBrowser && "no browser" }, async (t) => {
  const acts = (n) => `<td class="acts"><span class="ct-acts">${'<button class="icon-btn">x</button>'.repeat(n)}<span class="act-sep"></span><button class="icon-btn">…</button></span></td>`;
  const group = `<tr class="grp"><td colspan="7"><button class="link grp-toggle">▾ <b>my-long-workspace-name</b></button><span class="st-badge run">1/17 çalışıyor</span></td>${acts(5)}</tr>`;
  const row = (name, image, ports, badge) => `<tr class="st-run ct-row"><td><span class="dot docker"></span></td>
    <td><div class="cname">${name}</div><div class="sub mono">my-long-workspace-name-${name}-1</div></td>
    <td class="mono small ct-image"><button class="link mono small clip img-link">${image}</button></td>
    <td><div class="dom"><button class="link small mono dom-link">${name}.my-long-workspace-name.localhost↗</button></div>${ports.map((p) => `<button class="link mono small">${p}↗</button>`).join(" ")}</td>
    <td class="mono small">12.34%</td><td class="mono small">347.2 MB</td><td class="small">${badge}<div class="sub dim">Up 11 seconds (healthy)</div></td>
    ${acts(4)}</tr>`;
  const result = await runPage(t, page(`<div class="scroll"><table class="grid dk-table"><tr><th style="width:14px"></th><th>Name</th><th class="ct-image">Image</th><th>Ports</th><th>CPU</th><th>Memory</th><th>Status</th><th></th></tr>
    ${group}${row("order-service-database", "postgres:16-alpine", [5432], '<span class="st-badge run">Running</span>')}${row("kafka", "confluentinc/cp-kafka:7.7.1", [9092, 9093, 29092, 9101], '<span class="st-badge warn">Yeniden başlıyor</span><span class="tag warnt restarts">↻ 12</span>')}</table></div>`, `
    const col = box(document.getElementById("col"));
    return { image: Math.round(Math.min(...all("td.ct-image").map((e) => box(e).width))), whole: all(".img-link").map((e) => e.scrollWidth <= e.clientWidth), over: Math.round(box(document.querySelector("table")).right - col.right) };`));
  const got = JSON.parse(result);
  assert.ok(got.image >= 140, "the column is " + got.image + " px wide");
  assert.equal(got.whole[0], true, "postgres:16-alpine is cut");
  assert.ok(got.over <= 0, "the table is " + got.over + " px wider than the window");
});

test("the containers' buttons stay in the window", { skip: !hasBrowser && "no browser" }, async (t) => {
  const seg = ["Tümü", "Çalışıyor", "Duraklatıldı", "Durdu"].map((x) => `<button>${x}</button>`).join("");
  const result = await runPage(t, page(`<div id="dk-toolbar" class="toolbar"><input id="dk-filter" type="search"><div class="seg">${seg}</div>
    <select id="dk-net"><option>a-network-with-a-rather-long-name_default</option></select><span class="spacer"></span><span id="dk-summary">4 running</span>
    <button class="btn icon">↻</button><button class="btn">+ Konteyner</button><button class="btn icon">…</button></div>`, `
    const col = box(document.getElementById("col"));
    return all("#dk-toolbar > *").filter((e) => box(e).right > col.right).map((e) => e.id || e.innerText);`));
  assert.deepEqual(JSON.parse(result), []);
});
