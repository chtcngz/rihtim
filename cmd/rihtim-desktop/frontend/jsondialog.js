// Where JSON is shown in the window: json-view.js (a copy of datacc's web/public/panels/json-view.js:
// change both) draws it, this file puts it in the window's places.
JsonView.settings.t = (s, n) => __(s, n);
JsonView.settings.copy = (text) => api().CopyText(text);

// jsonInto shows text in a <pre>, or, where it is JSON, as a tree in the pre's place. It says which.
function jsonInto(pre, text) {
  pre._json?.remove();
  pre.textContent = text;
  pre._json = JsonView.create(text);
  pre.hidden = !!pre._json;
  if (pre._json) pre.after(pre._json);
  return !!pre._json;
}

// A log line that is JSON, whole: it can be cut off, and is asked for each line of a log.
const jsonLogLine = (text) => /^\s*\{.*\}\s*$/.test(text);

// jsonLogParts colors a JSON log line. Its level and its message keep the look they have in every log.
function jsonLogParts(line) {
  if (line.colored) return line.colored;
  const out = [];
  const tokens = JsonView.parts(line.text);
  let t = 0, used = 0;
  for (const [cls, text] of line.parts) {
    let left = text.length;
    if (cls === "level" || cls === "msg") out.push([cls, text]);
    while (left > 0) {
      const [kind, token] = tokens[t], n = Math.min(left, token.length - used);
      if (cls !== "level" && cls !== "msg") out.push([kind ? "j" + kind : "dim", token.slice(used, used + n)]);
      left -= n;
      used += n;
      if (used === token.length) { t++; used = 0; }
    }
  }
  return (line.colored = out);
}

// openJson shows text over whatever is open: a log's dialog stays under it.
function openJson(title, text) {
  const dialog = document.createElement("dialog");
  dialog.className = "json-dialog";
  dialog.innerHTML = `<div class="row"><h2>${esc(title)}</h2><button class="btn" data-close>${__("Close")}</button></div><pre class="selectable"></pre>`;
  jsonInto(dialog.querySelector("pre"), text);
  dialog.querySelector("[data-close]").onclick = () => dialog.close();
  dialog.onclick = (ev) => { if (ev.target === dialog) dialog.close(); };
  // The window's own shortcuts wait, Escape too: it closes this one alone.
  dialog.onkeydown = (ev) => { ev.stopPropagation(); if (ev.key === "Escape") { ev.preventDefault(); dialog.close(); } };
  dialog.onclose = () => dialog.remove();
  document.body.append(dialog);
  dialog.showModal();
  dialog.querySelector(".jv-body")?.focus();
}

document.addEventListener("click", (ev) => {
  const row = ev.target.closest(".log .l-json")?.closest(".line");
  if (!row) return;
  const line = row.parentNode.lines?.[[...row.parentNode.children].indexOf(row)];
  if (line) openJson(line.src || __("Log line"), line.text.trim());
});
