// Turns a screen open in Playwright into a short script that draws it again on a canvas inside
// Gemini's page and pastes it there as a picture. Gemini's page fetches nothing from outside, and a
// real screenshot as base64 costs about ten times the tokens. Icons become small squares.
// The same file is in the rihtim and datacc repositories (its test is in rihtim): change both.
//
//   const { grab, script } = require("<repository>/.claude/skills/gemini-design/draw.cjs");
//   fs.writeFileSync("/tmp/draw.js", script([await grab(page, "table"), await grab(page, "redis")]));
//
// grab(page, name, { only: ".content" }) draws one part of the window, and script(screens, { again: true })
// leaves out the drawing code when the same tab of Gemini has run a script before: both save tokens.
// Not drawn: gradients, outer shadows, ::before and ::after.
//
// Or, for pages that need no clicks: node draw.cjs /tmp/draw.js name=http://127.0.0.1:9100/ ...

// Runs in the page (and in each of its frames): what is visible, with its place and color.
function collect({ maxText, only }) {
  const out = { rects: [], texts: [], icons: [] };
  const color = (c) => {
    const m = (c.match(/[\d.]+/g) || []).map(Number);
    if (m.length < 3 || (m[3] ?? 1) < 0.05) return "";
    if (c.startsWith("color(")) for (const i of [0, 1, 2]) m[i] *= 255; // color(srgb 0.1 0.2 0.3 / 0.6)
    const hex = (v) => Math.round(v).toString(16).padStart(2, "0");
    return m.slice(0, 3).map(hex).join("") + (m[3] < 0.95 ? hex(m[3] * 255) : "");
  };
  // The part of a box that its scrolling or clipping parents and the window leave visible.
  const clip = (el, b) => {
    let [x, y, r, o] = [Math.max(0, b.left), Math.max(0, b.top), Math.min(innerWidth, b.right), Math.min(innerHeight, b.bottom)];
    for (let p = el; p && p !== document.body; p = p.parentElement) {
      if (getComputedStyle(p).overflow === "visible") continue;
      const q = p.getBoundingClientRect();
      [x, y, r, o] = [Math.max(x, q.left), Math.max(y, q.top), Math.min(r, q.right), Math.min(o, q.bottom)];
    }
    return r - x > 2 && o - y > 2 ? [x, y, r - x, o - y].map(Math.round) : null;
  };
  const ground = (el) => color(getComputedStyle(el).backgroundColor);
  const behind = (el) => {
    for (let p = el.parentElement; p; p = p.parentElement) {
      const c = ground(p);
      if (c) return c;
    }
    return "";
  };
  if (window === top) out.rects.push([0, 0, innerWidth, innerHeight, 0, ground(document.body) || ground(document.documentElement) || "ffffff", ""]);
  const parts = only ? [...document.querySelectorAll(only)] : null;
  for (const el of document.querySelectorAll("body *")) {
    if (parts && !parts.some((p) => p.contains(el))) continue;
    if (el.parentElement?.closest("svg") || !el.checkVisibility({ opacityProperty: true, visibilityProperty: true })) continue;
    const s = getComputedStyle(el), whole = el.getBoundingClientRect(), box = clip(el.parentElement || el, whole);
    if (!box) continue;
    if (el.tagName.toLowerCase() === "svg" || el.tagName === "IMG" || (s.maskImage || "none") !== "none") {
      out.icons.push([box[0], box[1], box[2], box[3], color(s.color)]);
      continue;
    }
    if (el.tagName === "METER" || el.tagName === "PROGRESS") {
      const low = el.min || 0, part = Math.min(1, Math.max(0, (el.value - low) / (el.max - low)));
      out.rects.push([...box, 3, "", "888888"], [box[0], box[1], Math.round(box[2] * part), box[3], 3, "888888", ""]);
      continue;
    }
    const back = ground(el), width = (side) => parseFloat(s[`border${side}Width`]) > 0;
    const border = width("Top") && width("Left") ? color(s.borderTopColor) : "";
    const fill = back !== behind(el) ? back : "";
    if (fill || border) out.rects.push([...box, Math.min(14, parseInt(s.borderRadius) || 0), fill, border]);
    if (!border && width("Bottom") && box[2] > 40) out.rects.push([box[0], box[1] + box[3] - 1, box[2], 1, 0, color(s.borderBottomColor), ""]);
    // A line drawn as a shadow inside the box (an open tab, a chosen row): "rgb(…) 3px 0px 0px 0px inset".
    const [, ink, dx, dy] = s.boxShadow.match(/^((?:rgba?|color)\([^)]*\)) (-?[\d.]+)px (-?[\d.]+)px 0px 0px inset$/) || [];
    if (ink && color(ink) && !(+dx && +dy) && (+dx || +dy)) {
      const [x, y, w, h] = box, wide = Math.abs(dx), high = Math.abs(dy);
      out.rects.push(+dx ? [dx > 0 ? x : x + w - wide, y, wide, h, 0, color(ink), ""] : [x, dy > 0 ? y : y + h - high, w, high, 0, color(ink), ""]);
    }
    // What a clipping parent cuts off ends in "…", as on the screen.
    const shown = (text, part = 1) => {
      text = text.replace(/\s+/g, " ").trim();
      if (s.textTransform === "uppercase") text = text.toUpperCase();
      const room = part < 0.97 ? Math.max(1, Math.floor(text.length * part) - 1) : maxText;
      return text.length > room ? text.slice(0, room) + "…" : text;
    };
    const add = (text, x, y, own, part) => out.texts.push([Math.round(x), Math.round(y), shown(text, part),
      `${Math.round(parseFloat(s.fontSize))},${own || color(s.color)},${s.fontWeight > 550 ? 1 : 0}${/mono/i.test(s.fontFamily) ? 1 : 0}`]);
    if (/^(INPUT|SELECT|TEXTAREA)$/.test(el.tagName) && !/checkbox|radio|range|password/.test(el.type)) {
      const text = el.tagName === "SELECT" ? el.selectedOptions[0]?.text : el.value || el.placeholder;
      const hint = el.value ? "" : color(getComputedStyle(el, "::placeholder").color);
      if (text) add(text, whole.x + parseFloat(s.paddingLeft), whole.y + Math.min(whole.height, 32) / 2, hint);
    }
    if (el.tagName === "TEXTAREA") continue;
    for (const node of el.childNodes) {
      if (node.nodeType !== 3 || !node.textContent.trim()) continue;
      const range = document.createRange(), lines = [];
      range.selectNodeContents(node);
      if (range.getClientRects().length > 1) {
        for (const word of node.textContent.matchAll(/\S+/g)) {
          range.setStart(node, word.index);
          range.setEnd(node, word.index + word[0].length);
          const at = range.getBoundingClientRect(), line = lines.at(-1);
          if (line && Math.abs(line[0].y - at.y) < 3) {
            line[0] = new DOMRect(line[0].x, at.y, at.right - line[0].x, at.height);
            line[1] += " " + word[0];
          }
          else lines.push([at, word[0]]);
        }
      } else lines.push([range.getBoundingClientRect(), node.textContent]);
      for (const [at, text] of lines) {
        const seen = clip(el, at);
        if (seen) add(text, at.x, at.y + at.height / 2, "", seen[2] / at.width);
      }
    }
  }
  return out;
}

async function grab(page, name, { maxText = 120, only = "" } = {}) {
  const size = page.viewportSize(), all = { rects: [], texts: [], icons: [] };
  for (const frame of page.frames()) {
    let dx = 0, dy = 0, part = only;
    if (frame !== page.mainFrame()) {
      const holder = await frame.frameElement().catch(() => null);
      const box = holder && (await holder.isVisible()) && (await holder.boundingBox());
      if (!box) continue;
      // A frame is drawn whole when it is in the chosen part.
      if (only && !(await holder.evaluate((el, sel) => !!el.closest(sel), only).catch(() => false))) continue;
      [dx, dy, part] = [Math.round(box.x), Math.round(box.y), ""];
    }
    const got = await frame.evaluate(collect, { maxText, only: part }).catch(() => null);
    for (const kind of got ? Object.keys(all) : []) for (const e of got[kind]) all[kind].push([e[0] + dx, e[1] + dy, ...e.slice(2)]);
  }
  return pack(name, size, all);
}

// Things that look the same are written once with their places, and texts of one line share its y.
function pack(name, size, { rects, texts, icons }) {
  const r = [], t = {}, i = {};
  for (const [x, y, w, h, round, fill, border] of rects) {
    const look = `${round},${fill},${border}`, last = r[r.length - 1];
    if (last?.[0] === look) last[1] += `;${x},${y},${w},${h}`;
    else r.push([look, `${x},${y},${w},${h}`]);
  }
  for (const [x, y, text, look] of texts) (((t[look] ??= {})[y] ??= [])).push(`${x} ${text.replace(/[|~]/g, "/")}`);
  for (const [x, y, w, h, color] of icons) (i[`${w},${h},${color}`] ??= []).push(`${x},${y}`);
  return {
    n: name, s: [size.width, size.height], r: r.map((e) => e.join(":")).join("|"),
    t: Object.fromEntries(Object.entries(t).map(([k, ys]) => [k, Object.entries(ys).map(([y, a]) => `${y}~${a.join("~")}`).join("|")])),
    i: Object.fromEntries(Object.entries(i).map(([k, a]) => [k, a.join(";")])),
  };
}

// Runs in Gemini's page.
async function paste(screens) {
  const files = new DataTransfer();
  for (const { n, s, r, t, i } of screens) {
    const c = document.createElement("canvas"), g = c.getContext("2d");
    c.width = s[0] * 1.5; c.height = s[1] * 1.5;
    g.scale(1.5, 1.5); g.textBaseline = "middle";
    const box = (x, y, w, h, q, f, b) => {
      g.beginPath(); g.roundRect(x, y, w, h, q);
      if (f) { g.fillStyle = "#" + f; g.fill(); }
      if (b) { g.strokeStyle = "#" + b; g.stroke(); }
    };
    for (const e of r.split("|")) {
      const [look, at] = e.split(":"), [q, f, b] = look.split(",");
      for (const p of at.split(";")) box(...p.split(",").map(Number), +q, f, b);
    }
    for (const k in i) for (const p of i[k].split(";")) {
      const [w, h, f] = k.split(","), [x, y] = p.split(",");
      box(+x + 2, +y + 2, Math.max(2, w - 4), Math.max(2, h - 4), 2, "", f || "888888");
    }
    for (const k in t) {
      const [size, color, kind] = k.split(",");
      g.font = `${kind[0] > 0 ? "600 " : ""}${size}px ${kind[1] > 0 ? "Consolas,monospace" : "Segoe UI,sans-serif"}`;
      g.fillStyle = "#" + color;
      for (const line of t[k].split("|")) {
        const [y, ...parts] = line.split("~");
        for (const p of parts) g.fillText(p.slice(p.indexOf(" ") + 1), parseInt(p), +y);
      }
    }
    files.items.add(new File([await new Promise((ok) => c.toBlob(ok, "image/png"))], n + ".png", { type: "image/png" }));
  }
  const box = document.querySelector(".ql-editor[contenteditable=true]");
  box.focus();
  box.dispatchEvent(new ClipboardEvent("paste", { clipboardData: files, bubbles: true, cancelable: true }));
  await new Promise((ok) => setTimeout(ok, 5000));
  return document.querySelectorAll("uploader-file-preview").length + " of " + screens.length;
}

const script = (screens, { again = false } = {}) =>
  `${again ? "" : `window.drawScreens = ${paste.toString().replace(/\n\s*/g, "\n")};\n`}await window.drawScreens(${JSON.stringify(screens)})`;

module.exports = { collect, grab, pack, script };

if (require.main === module) {
  (async () => {
    const [out, ...pages] = process.argv.slice(2);
    if (!pages.length) throw new Error("node draw.cjs out.js name=url ...");
    const browser = await require("playwright").chromium.launch(), screens = [];
    for (const p of pages) {
      const page = await browser.newPage({ viewport: { width: 1200, height: 700 } });
      await page.goto(p.slice(p.indexOf("=") + 1), { waitUntil: "networkidle" });
      screens.push(await grab(page, p.slice(0, p.indexOf("="))));
    }
    await browser.close();
    require("node:fs").writeFileSync(out, script(screens));
    for (const s of screens) console.log(`${s.n}: ${JSON.stringify(s).length} characters`);
  })().catch((e) => { console.error(e.message); process.exit(1); });
}
