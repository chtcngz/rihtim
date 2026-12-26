// The .zip bundle: what is taken out of it is shown before it is written, and asked for when it is
// opened on another machine (internal/bundle/strip.go, fill.go). No value is ever shown here, only
// the names they are written under.

function leftOutWhy(why) {
  switch (why) {
    case "env": return __("your own values; .env.example goes in its place");
    case "key": return __("a private key or a store of keys");
    case "login": return __("somebody's own logins");
    case "secret": return __("a secret of several lines");
    case "whole": return __("a password in it cannot be taken out of the text");
    case "name": return __("written under a password's name");
    case "random": return __("looks random, like a key");
    case "code": return __("written out in code");
    case "certificate": return __("a certificate without its private key");
    case "opaque": return __("not a text, Rıhtım cannot look into it");
    case "large": return __("too large to look through");
  }
  return why;
}

// The list of the dialog. choices: what the person said of the questions so far, by id.
function zipReportHTML(r, choices) {
  const taken = r.taken || [], left = r.leftOut || [], ask = r.questions || [];
  const names = (list) => `<span class="dim">${esc(list.join(", "))}</span>`;
  return `
    ${!taken.length && !left.length && !ask.length ? `<div class="note info">${__("Nothing that looks like a password or a key was found.")}</div>` : ""}
    ${ask.length ? `<h3>${__("Not certain, you decide")}</h3><p class="small dim">${__("What is ticked is taken out. What is not ticked goes into the file as it is.")}</p>
      <ul class="zx-list">${ask.map((q) => `<li><label class="zx-ask"><input type="checkbox" data-zx-ask="${esc(q.id)}" ${(q.id in choices ? choices[q.id] : q.out) ? "checked" : ""}>
        <span><span class="mono">${esc(q.file)}</span>${(q.names || []).length ? ` ${names(q.names)}` : ""}<span class="small dim zx-why">${leftOutWhy(q.why)}</span></span></label></li>`).join("")}</ul>` : ""}
    ${taken.length ? `<h3>${__("Passwords and keys taken out")}</h3><p class="small dim">${__("A word such as FILL_IN_DB_PASSWORD is put in their place. Whoever opens the file is asked for them.")}</p>
      <ul class="zx-list">${taken.map((t) => `<li><span class="mono">${esc(t.file)}</span> ${names(t.names)}</li>`).join("")}</ul>` : ""}
    ${left.length ? `<h3>${__("Files left out")}</h3>
      <ul class="zx-list">${left.map((l) => `<li><span class="mono">${esc(l.file)}</span> <span class="small dim">${leftOutWhy(l.why)}</span></li>`).join("")}</ul>` : ""}`;
}

// askZipReport shows the list; resolves to the choices, or null when it is cancelled.
function askZipReport(r) {
  const choices = {};
  return new Promise((resolve) => {
    const back = document.createElement("div");
    back.className = "modal-back zx-back";
    back.innerHTML = `<div class="modal zx-modal" role="dialog" aria-modal="true" aria-labelledby="zx-title">
      <h2 id="zx-title">${__("Export .zip bundle")}</h2>
      <p class="small dim">${__("{0} files go into it. Look at what stays out before you save:", r.files)}</p>
      <div class="zx-body selectable" tabindex="0">${zipReportHTML(r, choices)}</div>
      <div class="row zx-actions"><button class="btn" data-zx="no">${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
        <button class="btn primary" data-zx="yes">${__("Save as…")}</button></div>
    </div>`;
    const before = document.activeElement;
    const done = (v) => {
      window.removeEventListener("keydown", onKey, true);
      back.remove();
      if (before && before.isConnected && typeof before.focus === "function") before.focus();
      resolve(v);
    };
    const onKey = (ev) => {
      // No shortcut of the page under it sees a key while it is open.
      ev.stopImmediatePropagation();
      if (ev.key === "Escape") { ev.preventDefault(); return done(null); }
      if (ev.key !== "Tab") return;
      ev.preventDefault();
      const stops = [...back.querySelectorAll("input, button, .zx-body")];
      const i = stops.indexOf(document.activeElement);
      stops[(i + (ev.shiftKey ? stops.length - 1 : 1) + stops.length) % stops.length].focus();
    };
    back.addEventListener("change", (ev) => {
      ev.stopPropagation();
      const id = ev.target.dataset && ev.target.dataset.zxAsk;
      if (id !== undefined) choices[id] = ev.target.checked;
    });
    back.addEventListener("click", (ev) => {
      ev.stopPropagation();
      const b = ev.target.closest("[data-zx]");
      if (b) done(b.dataset.zx === "yes" ? choices : null);
    });
    window.addEventListener("keydown", onKey, true);
    document.body.appendChild(back);
    back.querySelector('[data-zx="yes"]').focus();
  });
}

async function exportZip() {
  try {
    // A large project takes a few seconds.
    const slow = setTimeout(() => toast(__("Looking through the files…"), __("Passwords and keys are searched for; nothing is written yet."), ""), 700);
    let report;
    try { report = await api().PreviewZip(); } finally { clearTimeout(slow); }
    const choices = await askZipReport(report);
    if (!choices) return;
    const path = await api().ExportZip(report.id, choices);
    if (path) toast(__("Bundle written"), path + __(" — import it on another machine."));
  } catch (e) { toast(__("Export failed"), String(e), "error"); }
}

// --- opening one ------------------------------------------------------------------------------------

function needFiles(n) { return [...new Set((n.places || []).map((p) => (p.file === ".env.example" ? ".env" : p.file)))].join(", "); }

// bundleNeedsHTML: the values the bundle was made without, asked for before it is unpacked.
function bundleNeedsHTML(src, values) {
  const needs = src.needs || [], missing = src.missing || [];
  if (!needs.length && !missing.length) return "";
  const field = (n) => {
    const at = `data-imp-need="${esc(n.name)}" aria-label="${esc(n.name)}" spellcheck="false" autocomplete="off"`;
    const v = esc(values[n.name] || "");
    return n.lines ? `<textarea rows="3" class="mono" ${at}>${v}</textarea>` : `<input type="password" ${at} value="${v}">`;
  };
  return `${needs.length ? `<h2>${__("Passwords and keys to fill in")}</h2>
      <p class="small dim">${__("They were taken out when the bundle was made. One you leave empty stays as the word FILL_IN_…: that will do for a password only this workspace uses, such as its own database's. Fill in the ones that belong to a service elsewhere, now or later in its file.")}</p>
      <div class="zx-needs">${needs.map((n) => `<div class="field"><span class="zx-need"><span class="mono">${esc(n.name.replace(/^FILL_IN_/, ""))}</span><span class="small dim">${esc(needFiles(n))}</span></span>${field(n)}</div>`).join("")}</div>` : ""}
    ${missing.length ? `<div class="note warn">${__("These files are not in the bundle. If a service needs one, put it in its place before the first start:")} <span class="mono">${esc(missing.join(", "))}</span></div>` : ""}`;
}

// unfilledNote: what a workspace that came in a bundle still waits for.
function unfilledNote(needs) {
  if (!(needs || []).length) return "";
  return `<div class="note warn">${__("Taken out when this workspace was exported, and not filled in yet:")}
    <ul class="zx-list">${needs.map((n) => `<li><span class="mono">${esc(n.name)}</span> <span class="small dim">${esc(needFiles(n))}</span></li>`).join("")}</ul></div>`;
}
