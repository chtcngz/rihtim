// Run with node --test cmd/rihtim-desktop/tests/theme.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readdirSync, readFileSync } = require("node:fs");
const { join } = require("node:path");

const app = readFileSync(require.resolve("../frontend/style.css"), "utf8");
const main = ["main.go", "saved.go"].map((f) => readFileSync(require.resolve(`../${f}`), "utf8")).join("");

// The color tokens in the block a selector opens.
function tokens(css, selector) {
  const at = css.indexOf(selector);
  assert.notEqual(at, -1, selector);
  const block = css.slice(at, css.indexOf("}", at));
  return Object.fromEntries([...block.matchAll(/--([\w-]+):\s*(#[0-9a-f]{3,6})\b/g)].map((m) => [m[1], full(m[2])]));
}
const full = (hex) => (hex.length === 4 ? "#" + [...hex.slice(1)].map((c) => c + c).join("") : hex);
const rgb = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
function contrast(a, b) {
  const [low, high] = [a, b].map((hex) => {
    const [r, g, b] = rgb(hex).map((v) => (v /= 255) <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  }).sort((x, y) => x - y);
  return (high + 0.05) / (low + 0.05);
}

const themes = {
  dark: { app: tokens(app, ":root {\n  color-scheme: dark"), window: /^\s+"": +\{R: (\d+), G: (\d+), B: (\d+)/m },
  light: { app: tokens(app, ':root[data-theme="light"] {\n  color-scheme: light'), window: /windows\.Light, &options\.RGBA\{R: (\d+), G: (\d+), B: (\d+)/ },
};

for (const [name, theme] of Object.entries(themes)) {
  test(`text is readable in the ${name} theme`, () => {
    const t = theme.app;
    for (const back of ["bg", "panel", "panel-2", "raised"]) {
      assert.ok(contrast(t.text, t[back]) >= 7, `text on ${back}`);
      assert.ok(contrast(t.muted, t[back]) >= 4.5, `muted on ${back}`);
    }
    for (const back of ["bg", "panel", "panel-2"]) assert.ok(contrast(t.faint, t[back]) >= 4.5, `faint on ${back}`);
    for (const back of ["bg", "panel", "panel-2"]) assert.ok(contrast(t.delete, t[back]) >= 4.5, `delete on ${back}`);
    for (const button of ["accent", "accent-hi"]) assert.ok(contrast(t["on-accent"], t[button]) >= 4, `on-accent on ${button}`);
  });

  test(`the window starts in the ${name} theme's own colors`, () => {
    // Before the page is drawn, the window shows main.go's color (saved.go's for the dark themes): another one would flash.
    assert.deepEqual(main.match(theme.window).slice(1).map(Number), rgb(theme.app.bg));
  });
}

test("tinted accents follow the accent of the theme", () => {
  for (const [name, selector] of [["dark", ":root {\n  color-scheme: dark"], ["light", ':root[data-theme="light"] {\n  color-scheme: light']]) {
    const block = app.slice(app.indexOf(selector));
    assert.equal(block.match(/--accent-rgb: ([\d, ]+);/)[1], rgb(themes[name].app.accent).join(", "));
  }
});

test("the tabs line up with the page head in a narrow window too", () => {
  const narrow = app.match(/\.head \{ padding: 14px (\d+)px 0; \}/)[1];
  assert.match(app, new RegExp(`\\.tabs \\{[^}]*padding-inline: ${narrow}px; \\}`));
});

test("the terminals' cursor and selection have the accent of the dark theme", () => {
  const { accent } = themes.dark.app;
  for (const file of ["terminal.js", "hostterm.js"]) {
    const source = readFileSync(require.resolve(`../frontend/${file}`), "utf8");
    assert.match(source, new RegExp(`cursor: "${accent}"`), file);
    assert.ok(source.includes(`selectionBackground: "rgba(${rgb(accent).join(", ")}, `), file);
  }
});

test("the frontend draws its marks itself: Windows paints color emoji in its own colors", () => {
  // Characters with a color form by default, such as the anchor the logo once was.
  const emoji = /(?!\p{Regional_Indicator})\p{Emoji_Presentation}/u;
  const dir = join(__dirname, "../frontend");
  for (const file of readdirSync(dir).filter((f) => /\.(js|html|css)$/.test(f))) {
    const shown = readFileSync(join(dir, file), "utf8").split("\n").filter((l) => !/^\s*\/\//.test(l));
    assert.deepEqual(shown.filter((l) => emoji.test(l)).map((l) => l.trim().slice(0, 100)), [], file);
  }
});

test("the app names Windows 11's font as the browser knows it", () => {
  // "Segoe UI Variable" names no family there, and the older Segoe UI was shown instead.
  const names = (css) => css.match(/--sans:\s*([^;}]+)/)[1].split(",").map((n) => n.trim().replaceAll('"', "")).slice(0, 3);
  assert.deepEqual(names(app), ["Inter", "Segoe UI Variable Text", "Segoe UI"]);
});

test("Inter is bundled, for Turkish letters too, so the text is the same on every computer", () => {
  const faces = [...app.matchAll(/@font-face \{ font-family: "Inter";[^}]*url\("([^"]+)"\)[^}]*unicode-range: ([^;]+);/g)];
  assert.equal(faces.length, 2);
  for (const [, file] of faces) assert.equal(readFileSync(join(__dirname, "../frontend", file)).subarray(0, 4).toString(), "wOF2", file);
  const has = (ch) => faces.some(([, , range]) => range.split(",").some((r) => { const [a, b = a] = r.replace("U+", "").split("-").map((x) => parseInt(x, 16)); return ch.codePointAt(0) >= a && ch.codePointAt(0) <= b; }));
  for (const ch of "ığüşöçİĞÜŞÖÇ") assert.ok(has(ch), ch);
});

test("Stop has a red square on a plain button, and All running is calm but readable", () => {
  const js = readFileSync(require.resolve("../frontend/app.js"), "utf8");
  assert.match(js, /\n  stop: `<svg class="ic ic-stop"/);
  assert.match(app, /\.btn:not\(\.on\) > \.ic-stop \{ color: var\(--red-soft-text\); \}/);
  const [, share, weight] = app.match(/\.stack-actions \.btn\.primary:disabled \{[^}]*color-mix\(in srgb, var\(--green\) (\d+)%, var\(--muted\)\)[^}]*font-weight: (\d+)/);
  assert.equal(weight, "400");
  for (const [name, { app: t }] of Object.entries(themes)) {
    const mixed = "#" + rgb(t.green).map((v, i) => Math.round((v * share + rgb(t.muted)[i] * (100 - share)) / 100).toString(16).padStart(2, "0")).join("");
    assert.ok(contrast(mixed, t.bg) >= 4.5, name);
  }
});

test("the dark surfaces are apart without their borders, and none is near-black", () => {
  const t = themes.dark.app, light = (name) => contrast(t[name], "#000000");
  const order = ["bg", "panel", "code-bg", "panel-2", "raised", "on-face-hi"];
  for (let i = 1; i < order.length; i++) assert.ok(light(order[i]) > light(order[i - 1]), `${order[i]} is lighter than ${order[i - 1]}`);
  assert.ok(light("bg") >= 1.14, "a near-black background tires the eyes");
  assert.ok(contrast(t.text, t["code-bg"]) <= 14, "text on the editor does not glare");
});

test("the open tab, the log, the editor and the terminal are one surface", () => {
  const t = themes.dark.app;
  assert.equal(t["tab-face"], t["code-bg"]);
  assert.equal(t["term-bg"], t["code-bg"]);
  assert.match(app, /\n\.log \{[^}]*background: var\(--code-bg\)/);
  for (const text of ["pre-text", "code-text"]) assert.ok(contrast(t[text], t["code-bg"]) >= 7, text);
  for (const file of ["terminal.js", "hostterm.js"]) {
    const js = readFileSync(require.resolve(`../frontend/${file}`), "utf8");
    assert.ok(js.includes(`background: "${t["term-bg"]}", foreground: "#c8ccd4"`), `${file} has another background`);
  }
});

const palettes = readFileSync(require.resolve("../frontend/palettes.css"), "utf8");
const names = [...palettes.matchAll(/\[data-palette="([\w-]+)"\]/g)].map((m) => m[1]);
for (const name of names) {
  test(`the colors of ${name} are readable and complete`, () => {
    const t = tokens(palettes, `[data-palette="${name}"] {`);
    assert.deepEqual(Object.keys(t), Object.keys(tokens(palettes, `[data-palette="${names[0]}"] {`)));
    for (const token of Object.keys(t)) assert.ok(token in themes.dark.app || token.startsWith("jv-"), `style.css has no --${token}`);
    for (const back of ["bg", "panel", "panel-2", "raised", "code-bg"]) {
      assert.ok(contrast(t.text, t[back]) >= 7, `text on ${back}`);
      assert.ok(contrast(t.muted, t[back]) >= 4.5, `muted on ${back}`);
      assert.ok(contrast(themes.dark.app.delete, t[back]) >= 4.5, `delete on ${back}`);
    }
    for (const back of ["bg", "panel", "panel-2"]) assert.ok(contrast(t.faint, t[back]) >= 4.5, `faint on ${back}`);
    for (const token of ["pre-text", "code-text"]) assert.ok(contrast(t[token], t["code-bg"]) >= 7, token);
    for (const token of ["t-key", "t-comment", "t-str", "t-num"]) assert.ok(contrast(t[token], t["code-bg"]) >= 4.5, token);
    for (const token of ["log-pid", "log-logger", "log-warn", "log-err"]) assert.ok(contrast(themes.dark.app[token], t["code-bg"]) >= 4.5, token);
    for (const button of ["accent", "accent-hi"]) assert.ok(contrast(t["on-accent"], t[button]) >= 4.5, button);
    assert.equal(t["tab-face"], t["code-bg"]);
  });
}

test("the buttons of the dark colors show each theme's own", () => {
  const js = readFileSync(require.resolve("../frontend/appearance.js"), "utf8");
  const list = [...js.matchAll(/^  \["([\w-]*)", "[^"]+", "(#\w+)", "(#\w+)", "(#\w+)"\]/gm)].map((m) => m.slice(1));
  assert.deepEqual(list.map(([id]) => id), ["", ...names]);
  for (const [id, back, accent, text] of list) {
    const t = id ? tokens(palettes, `[data-palette="${id}"] {`) : themes.dark.app;
    assert.deepEqual([back, accent, text], [t["code-bg"], t.accent, t["pre-text"]], id);
  }
});
