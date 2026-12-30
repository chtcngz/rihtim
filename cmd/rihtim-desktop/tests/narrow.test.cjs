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

const tabsJS = `<script>window.__ = (s, ...a) => s.replace(/\\{(\\d)\\}/g, (_, i) => a[i]);</script><script>${read("tabs.js")}</script>`;
const covering = `(tabs) => { const out = []; for (const a of tabs) for (const b of tabs) if (a !== b) { const x = box(a), y = box(b); if (x.left < y.right - 1 && y.left < x.right - 1 && x.top < y.bottom - 1 && y.top < x.bottom - 1) out.push(a.innerText); } return out; }`;

test("beside an open panel the tabs stay on one line: the last ones go into the menu, the panel's stays", { skip: !hasBrowser && "no browser" }, async (t) => {
  const names = ["Logs", "Terminal", "Environment", "Switch", "Image", "Files", "YAML"];
  const tabs = names.map((x) => `<button class="tab" data-tab="${x}">${x}</button>`).join("");
  const result = await runPage(t, page(`<div class="xp-bar"><h1>kafka</h1><span class="pill docker"><span class="dot docker"></span>Docker</span>
    <div class="tabs">${tabs}<button class="tab pn-tab active"><span>datacc</span><span class="pn-x">×</span></button></div>
    <span class="spacer"></span><button class="btn">Connection settings</button><button class="icon-btn">↻</button></div>${tabsJS}`, `
    watchTabs(document);
    const row = document.querySelector(".tabs"), bar = box(document.querySelector(".xp-bar")), seen = () => all(".tab").filter((e) => e.offsetWidth), of = (l) => l.map((e) => e.dataset.tab).filter(Boolean);
    const shown = seen(), more = document.querySelector(".tab-more"), at = of(shown).map((k) => box(row.querySelector('[data-tab="' + k + '"]')).left), panelAt = box(row.querySelector(".pn-tab")).left;
    const got = { covered: (${covering})(shown), tops: new Set(shown.map((e) => box(e).top)).size, inside: shown.every((e) => box(e).right <= bar.right + 1), panel: shown.at(-1).innerText.includes("datacc") || shown.some((e) => e.matches(".pn-tab")),
      reached: shown.every((e) => { const r = box(e), hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); return hit && e.contains(hit); }) };
    more.click();
    got.all = [...of(shown), ...all(".tab-menu button").map((e) => e.textContent)];
    let picked = "";
    row.addEventListener("click", (ev) => { picked = ev.target.dataset.tab; });
    all(".tab-menu button").at(-1).click();
    got.picked = picked; got.closed = !document.querySelector(".tab-menu");
    document.querySelector(".tab-more").focus(); fitTabs(row);
    got.focus = document.activeElement === document.querySelector(".tab-more");
    // The tab picked is open: the menu's button says so, and nothing on the row moved.
    row.querySelector(".pn-tab").classList.remove("active"); row.querySelector('[data-tab="YAML"]').classList.add("active"); fitTabs(row);
    const now = document.querySelector(".tab-more");
    got.open = now.matches(".active") && now.querySelector("span:not(.unseen)").textContent;
    got.still = JSON.stringify([at, panelAt]) === JSON.stringify([of(seen()).map((k) => box(row.querySelector('[data-tab="' + k + '"]')).left), box(row.querySelector(".pn-tab")).left]);
    return got;`));
  assert.deepEqual(JSON.parse(result), { covered: [], tops: 1, inside: true, panel: true, reached: true, all: names, picked: "YAML", closed: true, focus: true, open: "YAML", still: true });
});

test("a row with room keeps its icons and has no menu; every tab of the app has an icon", { skip: !hasBrowser && "no browser" }, async (t) => {
  const keys = { "data-tab": ["logs", "errors", "spring", "frontend", "perf", "terminal", "env", "switch", "build", "files", "yaml", "traefik", "routes", "captures", "client", "traces", "history", "health"],
    "data-en-tab": ["logs", "terminal", "overview", "env", "mounts", "ports", "labels", "containers"], "data-dk-dtab": ["overview", "logs", "env", "mounts", "ports", "labels"],
    "data-dk-tab": ["overview", "computer", "containers", "images", "volumes", "networks", "search", "builds", "terminal", "settings"],
    "data-act-tab": ["tasks", "audit", "app"], "data-config-tab": ["rihtim", "env", "example", "file:a.env"], "data-pf-tab": ["general", "appearance", "keymap", "ai"], "data-tl-tool": ["cert", "images", "lab"], "data-pm-tab": ["services", "connections", "queries"] };
  const rows = Object.entries(keys).map(([a, l]) => l.map((k) => `<div class="tabs"><button class="tab" ${a}="${k}">${k}</button></div>`).join("")).join("");
  const result = await runPage(t, page(rows + tabsJS, `
    watchTabs(document);
    return { bare: all(".tab").filter((e) => !getComputedStyle(e).getPropertyValue("--ti").includes("svg")).map((e) => e.outerHTML), menus: all(".tab-more, .no-icons").length };`));
  assert.deepEqual(JSON.parse(result), { bare: [], menus: 0 });
});

test("picking a tab moves neither the others nor the content", { skip: !hasBrowser && "no browser" }, async (t) => {
  const result = await runPage(t, page(`<div class="tabs"><button class="tab" data-tab="logs">Logs</button><button class="tab" data-tab="env">Environment</button><button class="tab" data-tab="yaml">YAML</button></div><div class="body">x</div>${tabsJS}`, `
    watchTabs(document);
    const at = () => JSON.stringify([...all(".tab"), document.querySelector(".body")].map((e) => [box(e).left, box(e).top])), seen = new Set();
    for (const on of all(".tab")) { all(".tab").forEach((e) => e.classList.toggle("active", e === on)); seen.add(at()); }
    const body = document.querySelector(".body"), tab = document.querySelector(".tab.active");
    return { places: seen.size, same: getComputedStyle(body).backgroundColor === getComputedStyle(tab).backgroundColor };`));
  assert.deepEqual(JSON.parse(result), { places: 1, same: true });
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

test("the settings: a long workspaces folder breaks instead of running under its buttons", { skip: !hasBrowser && "no browser" }, async (t) => {
  const dir = "C:\\\\Users\\\\somebody\\\\OneDrive\\\\Documents\\\\Projects\\\\ALongCompanyFolder\\\\DevelopmentEnvironments\\\\RihtimWorkspaces";
  const got = JSON.parse(await runPage(t, page(`<div class="pf-card"><div class="pf-row"><div class="pf-row-info"><b>Default location</b><span class="mono">${dir}</span></div>
    <div class="row"><button class="btn">Folder</button><button class="btn">Change…</button><button class="btn">Default</button></div></div></div>`, `
    const text = document.createRange(); text.selectNodeContents(document.querySelector(".mono"));
    return { text: Math.max(...[...text.getClientRects()].map((r) => r.right)), buttons: box(document.querySelector(".row")).left, below: box(document.querySelector(".row")).top >= box(document.querySelector(".mono")).bottom };`)));
  assert.ok(got.below || got.text <= got.buttons, JSON.stringify(got));
});
