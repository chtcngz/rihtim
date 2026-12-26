"use strict";
// Every place that shows JSON shows it through this file: colored, opened and closed by depth, and
// copied whole or a part at a time. It is plain JavaScript without dependencies, so datacc's own page,
// its Kafka and NATS panels and Rıhtım's window share it. Rıhtım has a copy of this file and of
// json-view.css in cmd/rihtim-desktop/frontend: change both.
const JsonView = (() => {
  // Longer texts stay plain text: a tree of them would fill the window's memory.
  const MAX_TEXT = 4_000_000;
  const MAX_DEPTH = 200;
  // Rows one click may add. What does not fit stays closed and can be opened by itself.
  const MAX_ROWS = 4000;
  // Members of one object or list shown at a time.
  const CHUNK = 200;
  // How many rows a tree opens with, at most, before anything is clicked.
  const FIRST_ROWS = 300;
  const LONG = 5000;
  const TOKEN = /"(?:[^"\\]|\\.)*"|[{}[\],:]|[^\s{}[\],:"]+/g;

  // Set by the page around it: t translates ("{0}" is the number), copy writes to the clipboard.
  const settings = { t: (s) => s, copy: null };
  const say = (s, n) => settings.t(s, n).replace("{0}", n);

  // looksLike is the cheap question, for tables with thousands of values.
  function looksLike(text) {
    if (typeof text !== "string" || text.length > MAX_TEXT) return false;
    const t = text.trim();
    return (t[0] === "{" && t.endsWith("}")) || (t[0] === "[" && t.endsWith("]"));
  }
  function is(text) {
    if (!looksLike(text)) return false;
    try { JSON.parse(text); return true; } catch { return false; }
  }

  // The text as a tree that keeps what was written: JSON.parse would round large numbers and lose a
  // name written twice. Null for what is no object or list, or is too much for a tree.
  function parse(text) {
    if (!is(text)) return null;
    let root = null, at = null, key = null;
    const tokens = text.match(TOKEN);
    for (let i = 0; i < tokens.length; i++) {
      const token = tokens[i];
      if (token === "," || token === ":") continue;
      if (token === "}" || token === "]") { at = at.parent; continue; }
      if (at && at.raw === "{" && key === null) { key = token; continue; }
      const node = { key, raw: token, kids: token === "{" || token === "[" ? [] : null, parent: at, depth: at ? at.depth + 1 : 0, open: false, shown: CHUNK };
      if (node.depth > MAX_DEPTH) return null;
      key = null;
      if (at) at.kids.push(node); else root = node;
      if (node.kids) at = node;
    }
    return root;
  }

  // A value as formatted text, with its values as they were written.
  function format(node, indent = "") {
    if (!node.kids) return node.raw;
    const end = node.raw === "{" ? "}" : "]";
    if (!node.kids.length) return node.raw + end;
    const inner = indent + "  ";
    return node.raw + "\n" + node.kids.map((k) => inner + (k.key === null ? "" : k.key + ": ") + format(k, inner)).join(",\n") + "\n" + indent + end;
  }
  function pretty(text) {
    const root = parse(text);
    return root && format(root);
  }

  const kindOf = (raw) => (raw[0] === '"' ? "str" : raw === "true" || raw === "false" || raw === "null" ? "word" : "num");

  // Text in parts to color, [kind, text]: also for one that is cut off, or has something around it.
  function parts(text) {
    const out = [];
    let at = 0;
    for (const m of text.matchAll(/("(?:[^"\\]|\\.)*(?:"|\\?$))(?=(\s*:)?)|-?\b\d[\d.eE+-]*|\b(?:true|false|null)\b/g)) {
      if (m.index > at) out.push(["", text.slice(at, m.index)]);
      out.push([m[1] ? (m[2] ? "key" : "str") : kindOf(m[0]), m[0]]);
      at = m.index + m[0].length;
    }
    if (at < text.length) out.push(["", text.slice(at)]);
    return out;
  }

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }
  function button(cls, text, title) {
    const b = el("button", cls, text);
    b.type = "button";
    if (title) { b.title = title; b.setAttribute("aria-label", title); }
    return b;
  }

  // One line of colored JSON, at most max characters of it.
  function inline(text, max = 400) {
    const box = el("span", "jv-inline");
    for (const [kind, s] of parts(text.slice(0, max))) box.append(kind ? el("span", "jv-" + kind, s) : s);
    if (text.length > max) box.append("…");
    return box;
  }

  async function toClipboard(text) {
    if (settings.copy) return settings.copy(text);
    try { await navigator.clipboard.writeText(text); return; } catch { /* a frame may not be allowed to */ }
    const area = el("textarea");
    area.value = text;
    area.style.cssText = "position:fixed;opacity:0";
    document.body.append(area);
    const had = document.activeElement;
    area.select();
    const done = document.execCommand("copy");
    area.remove();
    had?.focus?.();
    if (!done) throw Error("copy");
  }
  function copyFrom(b, text) {
    clearTimeout(b.timer);
    const show = (cls) => {
      b.classList.add(cls);
      b.timer = setTimeout(() => b.classList.remove("done", "failed"), 1300);
    };
    b.classList.remove("done", "failed");
    toClipboard(text).then(() => show("done"), () => show("failed"));
  }

  // Containers less deep than level are open. Counts the rows that makes, up to a limit.
  function countRows(root, level, limit) {
    let n = 0;
    const walk = (node) => {
      if (++n > limit || !node.kids || !node.kids.length || node.depth >= level) return;
      for (const kid of node.kids.slice(0, CHUNK)) { walk(kid); if (n > limit) return; }
      n++;
    };
    walk(root);
    return n;
  }
  function depthOf(root) {
    let deepest = 0;
    const walk = (node) => {
      if (!node.kids || !node.kids.length) return;
      deepest = Math.max(deepest, node.depth + 1);
      node.kids.forEach(walk);
    };
    walk(root);
    return deepest;
  }

  // The element that shows text, or null when it is not JSON (then it stays as it was shown before).
  // bar: false leaves out the line with the depths and the copy button.
  function create(text, { bar = true } = {}) {
    const root = parse(text);
    if (!root) return null;
    const box = el("div", "jv"), body = el("div", "jv-body");
    body.tabIndex = 0;
    const deepest = depthOf(root), levels = [];
    const note = el("span", "jv-note");
    note.setAttribute("role", "status");

    // The rows of a node, itself first. left: rows that may still be added.
    function draw(node, out, left) {
      const row = el("div", "jv-row"), last = node.parent && node.parent.kids.at(-1) !== node;
      row.node = node;
      row.style.setProperty("--d", node.depth);
      // Real spaces: text that is selected and copied keeps its indentation.
      row.append("  ".repeat(node.depth));
      if (node.key !== null) row.append(el("span", "jv-key", node.key), ": ");
      left.rows--;
      out.push(row);
      const comma = last ? "," : "";
      if (!node.kids || !node.kids.length) {
        if (node.kids) row.append(node.raw + (node.raw === "{" ? "}" : "]"));
        else {
          const value = el("span", "jv-" + kindOf(node.raw), node.raw.slice(0, LONG));
          row.append(value);
          if (node.raw.length > LONG) {
            const rest = button("jv-more", say("… {0} more characters", node.raw.length - LONG));
            rest.onclick = () => { value.textContent = node.raw; rest.remove(); };
            row.append(rest);
          }
        }
        row.append(comma);
        return;
      }
      const end = node.raw === "{" ? "}" : "]";
      if (node.open && left.rows <= 0) { node.open = false; left.cut = true; }
      row.classList.add("jv-branch");
      const toggle = button("jv-toggle", "", say(node.open ? "Collapse" : "Expand"));
      toggle.setAttribute("aria-expanded", String(node.open));
      row.prepend(toggle);
      if (!node.open) {
        row.append(node.raw, el("span", "jv-dots", "…"), end + comma, el("span", "jv-count", say(node.raw === "{" ? "{0} keys" : "{0} items", node.kids.length)));
        return;
      }
      row.append(node.raw);
      let i = 0;
      for (; i < node.kids.length && i < node.shown && left.rows > 0; i++) draw(node.kids[i], out, left);
      if (i < node.kids.length) {
        node.shown = i;
        const more = el("div", "jv-row");
        more.style.setProperty("--d", node.depth + 1);
        const b = button("jv-more", say("… {0} more", node.kids.length - i));
        b.onclick = () => { node.shown += CHUNK; redraw(row); };
        more.append("  ".repeat(node.depth + 1), b);
        out.push(more);
      }
      const close = el("div", "jv-row", "  ".repeat(node.depth) + end + comma);
      close.style.setProperty("--d", node.depth);
      out.push(close);
      row.end = close;
    }
    function rowsOf(node) {
      const out = [], left = { rows: MAX_ROWS, cut: false }, all = document.createDocumentFragment();
      draw(node, out, left);
      note.textContent = left.cut ? say("Not all of it is open: it is too long.") : "";
      all.append(...out);
      return [all, out[0]];
    }
    function redraw(row) {
      const [rows, first] = rowsOf(row.node), focused = row.contains(document.activeElement);
      if (row.end) while (row.nextSibling !== row.end) row.nextSibling.remove();
      row.end?.remove();
      row.replaceWith(rows);
      if (focused) first.querySelector(".jv-toggle")?.focus({ preventScroll: true });
    }
    function openTo(node, level) {
      node.shown = CHUNK;
      node.open = node.depth < level;
      node.kids?.forEach((kid) => openTo(kid, level));
    }
    function showLevel(level) {
      openTo(root, level);
      body.replaceChildren(rowsOf(root)[0]);
      body.scrollTop = 0;
      for (const b of levels) b.setAttribute("aria-pressed", String(b.level === level));
    }

    const part = button("jv-copy", "", say("Copy this value"));
    part.onclick = (e) => {
      e.stopPropagation();
      const node = part.parentNode.node;
      copyFrom(part, node.raw[0] === '"' ? JSON.parse(node.raw) : format(node));
    };
    // One button that goes to the row pointed at: thousands of them would double the page.
    const point = (e) => {
      const row = e.target.closest?.(".jv-row");
      if (row?.node && part.parentNode !== row) { part.classList.remove("done", "failed"); row.append(part); }
    };
    body.addEventListener("mouseover", point);
    body.addEventListener("focusin", (e) => { if (e.target !== part) point(e); });
    body.addEventListener("click", (e) => {
      const row = e.target.closest(".jv-branch");
      if (!row || e.target.closest(".jv-copy")) return;
      // The end of a selection is no click.
      if (!e.target.closest(".jv-toggle") && String(getSelection())) return;
      const node = row.node;
      // With Alt, all that is in it too.
      if (e.altKey) openTo(node, node.open ? 0 : Infinity);
      else node.open = !node.open;
      for (const b of levels) b.setAttribute("aria-pressed", "false");
      redraw(row);
    });

    if (bar) {
      const head = el("div", "jv-bar");
      if (deepest > 1) {
        const group = el("div", "jv-levels");
        group.setAttribute("role", "group");
        group.setAttribute("aria-label", say("Depth"));
        group.append(el("span", "jv-label", say("Depth")));
        const add = (label, title, level) => {
          const b = button("jv-level", label, title);
          b.level = level;
          b.onclick = () => showLevel(level);
          levels.push(b);
          group.append(b);
        };
        for (let i = 1; i < deepest && i <= 5; i++) add(String(i), say("Open {0} deep", i), i);
        add(say("All"), say("Open everything"), Infinity);
        head.append(group);
      }
      const copy = button("jv-copy-all", say("Copy"), say("Copy the whole JSON"));
      copy.onclick = () => copyFrom(copy, format(root));
      head.append(note, copy);
      box.append(head);
    }
    let level = Infinity;
    if (countRows(root, Infinity, FIRST_ROWS) > FIRST_ROWS) {
      level = 1;
      while (level < deepest && countRows(root, level + 1, FIRST_ROWS) <= FIRST_ROWS) level++;
    }
    box.append(body);
    showLevel(level);
    return box;
  }

  // Puts the JSON in place of a <pre>'s text where it is JSON; says whether it did.
  function upgrade(pre) {
    const view = create(pre.textContent);
    if (view) pre.replaceWith(view);
    return !!view;
  }

  return { settings, looksLike, is, parse, format, pretty, parts, inline, create, upgrade };
})();
globalThis.JsonView = JsonView;
