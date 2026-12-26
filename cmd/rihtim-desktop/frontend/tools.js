// Tools: small helpers that need no workspace. The first is the certificate generator: a new
// certificate and RSA key signed by a root CA the user gives (its .crt and .key). The work is done in
// Go (internal/certgen), not by openssl, so it runs the same on every system.
"use strict";

const TL_TOOLS = [["cert", __("Certificate Generator")], ["images", __("Service UI Images")], ["lab", __("Workspace Tools")]];
const TL_DAYS = [30, 90, 365, 825, 3650];
const TL_STORE = "rihtim.tools.cert";
// The subject fields a root fills: the new certificate is usually the root's organization.
const TL_ROOT_FIELDS = ["o", "ou", "c", "st", "l"];

const TL = {
  tool: "cert",
  form: tlLoadForm(),
  ca: { cert: "", certPath: "", key: "", keyPath: "" },
  root: null,      // the root certificate's subject (RootSubject), once it is read
  rootError: "",
  rootTimer: 0,
  busy: false,
  error: "",
  result: null,
  saved: null,
  newRoot: null,   // the root made here {cert, key, cn, saved}
  fileName: "",    // the saved files' name (no extension); "" = from the CN
};
const TL_DIR_STORE = "rihtim.tools.certDir";

function tlDefaults() {
  return { cn: "", sanText: "", o: "", ou: "", c: "", st: "", l: "", days: 365, keyBits: 2048, chain: false };
}

// The subject and validity are kept between runs; the root key never is.
function tlLoadForm() {
  try {
    const raw = typeof localStorage === "object" ? localStorage.getItem(TL_STORE) : null;
    return Object.assign(tlDefaults(), raw ? JSON.parse(raw) : {});
  } catch (e) { return tlDefaults(); }
}

function tlSaveForm() {
  try { localStorage.setItem(TL_STORE, JSON.stringify(TL.form)); } catch (e) { /* private mode */ }
}

// What the Go side gets: the form as certgen.Request (+ the SANs as typed).
function tlRequest() {
  const f = TL.form;
  return {
    caCert: TL.ca.cert, caKey: TL.ca.key,
    cn: f.cn.trim(), sanText: f.sanText, o: f.o, ou: f.ou, c: f.c.trim().toUpperCase(), st: f.st, l: f.l,
    days: Number(f.days) || 0, keyBits: Number(f.keyBits) || 2048, chain: !!f.chain,
  };
}

// Problems the form has before it is sent: shown under the Generate button.
function tlProblems() {
  const f = TL.form, out = [];
  if (!TL.ca.cert.trim()) out.push(__("Give the root certificate (.crt)."));
  else if (!/-----BEGIN CERTIFICATE-----/.test(TL.ca.cert)) out.push(__("The root certificate has no -----BEGIN CERTIFICATE----- block."));
  if (!TL.ca.key.trim()) out.push(__("Give the root key (.key)."));
  else if (!/-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(TL.ca.key)) out.push(__("The root key has no -----BEGIN … PRIVATE KEY----- block."));
  if (!f.cn.trim() && !f.sanText.trim()) out.push(__("Give a CN or at least one SAN."));
  return out.concat(tlSubjectProblems(f));
}

// What a root's form and a certificate's are both checked for.
function tlSubjectProblems(f) {
  const out = [], c = f.c.trim(), d = Number(f.days);
  if (c && !/^[A-Za-z]{2}$/.test(c)) out.push(__("C (country) is a two-letter code, such as TR."));
  if (!Number.isInteger(d) || d < 1 || d > 36500) out.push(__("Validity is 1 to 36500 days."));
  return out;
}

function tlFileName() {
  const r = TL.result;
  return TL.fileName || tlBaseName(TL.form.cn || (r && r.sans || [])[0]);
}

function tlBaseName(s) {
  return String(s || "").trim().replace("*", "wildcard").replace(/[<>:"/\\|?*\s\x00-\x1f]/g, "_") || "certificate";
}

function renderTools(main) {
  main.innerHTML = `<div class="head"><div class="title-row"><h1>${__("Tools")}</h1><span class="full-name">${TL.tool === "lab" ? __("The open workspace: what its services use, their environments, APIs, chaos tests and snapshots") : __("Helpers that work on this computer, without a workspace")}</span></div></div>
    <div class="tabs">${TL_TOOLS.map(([k, l]) => `<button class="tab ${TL.tool === k ? "active" : ""}" data-tl-tool="${k}">${l}</button>`).join("")}</div>
    <div class="body" id="tl-body"></div>`;
  paintTools();
}

function paintTools() {
  const body = document.getElementById("tl-body");
  if (!body || state.view !== "tools") return;
  if (TL.tool === "lab") {
    // Others repaint this screen too: what is written in the workspace tools stays.
    if (!body.querySelector(".lab-panel")) renderLab(body);
    return;
  }
  const sc = body.querySelector(".scroll"), top = sc ? sc.scrollTop : 0;
  body.innerHTML = TL.tool === "images" && typeof xpImagesHTML === "function" ? xpImagesHTML() : tlCert();
  const s = body.querySelector(".scroll");
  if (s) s.scrollTop = top;
}

function tlField(id, label, hint, attrs = "") {
  return `<label class="field"><span title="${esc(hint)}">${label}</span><input type="text" data-tl-f="${id}" value="${esc(TL.form[id])}" placeholder="${esc(hint)}" autocomplete="off" spellcheck="false" ${attrs}></label>`;
}

function tlPemBox(kind, label, placeholder) {
  const path = TL.ca[kind + "Path"];
  return `<div class="tl-pem">
      <div class="tl-pem-head"><b>${label}</b>
        <span class="tl-path mono" title="${esc(path)}">${path ? esc(path) : __("paste it below or choose the file")}</span>
        <button class="btn small-btn" data-tl="pick-${kind}">${__("Choose file…")}</button>
        ${TL.ca[kind] ? `<button class="btn small-btn" data-tl="clear-${kind}" title="${__("Forget it")}">${__("Clear")}</button>` : ""}</div>
      <textarea class="code tl-pem-text" data-tl-ca="${kind}" rows="5" spellcheck="false" placeholder="${placeholder}">${esc(TL.ca[kind])}</textarea>
      ${kind === "cert" ? `<div id="tl-root-info">${tlRootInfo()}</div>` : ""}
    </div>`;
}

function tlCert() {
  const f = TL.form, r = TL.result;
  const problems = tlProblems();
  return `<div class="scroll"><div class="tl-grid">
    <div class="pf-cards">
      <div class="pf-card">
        <h2>${__("Root certificate")} <button class="btn card-btn" data-tl="new-root">${__("Create a root…")}</button></h2>
        <span class="muted small">${__("The CA that signs the new certificate. Choose yours, or create one. Its key stays in memory: Rıhtım writes it only where you save it.")}</span>
        ${tlNewRoot()}
        ${tlPemBox("cert", __("Certificate (.crt)"), "-----BEGIN CERTIFICATE-----")}
        ${tlPemBox("key", __("Private key (.key)"), "-----BEGIN RSA PRIVATE KEY-----")}
      </div>
      <div class="pf-card">
        <h2>${__("Subject")} <button class="btn card-btn" data-tl="fill-root" ${TL.root ? "" : "disabled"} title="${__("Copy O, OU, C, ST and L from the root certificate")}">${__("Fill from root")}</button></h2>
        ${tlField("cn", __("Common Name (CN)"), "api.local")}
        <label class="field tl-san"><span>SAN</span><textarea data-tl-f="sanText" rows="3" spellcheck="false" placeholder="${__("api.local, *.api.local, 127.0.0.1")}">${esc(f.sanText)}</textarea></label>
        <div class="tl-hint muted small">${__("DNS names, IP addresses or e-mails; separated by commas, spaces or lines. With none, the CN is used.")}</div>
        ${tlField("o", __("Organization (O)"), "Acme Ltd.")}
        ${tlField("ou", __("Unit (OU)"), "Platform")}
        ${tlField("c", __("Country (C)"), "TR", 'maxlength="2" class="tl-short"')}
        ${tlField("st", __("State (ST)"), "İstanbul")}
        ${tlField("l", __("Locality (L)"), "Kadıköy")}
      </div>
      <div class="pf-card">
        <h2>${__("Validity &amp; key")}</h2>
        <label class="field"><span>${__("Valid for")}</span><span class="tl-days"><input type="number" min="1" max="36500" data-tl-f="days" value="${esc(f.days)}"> ${__("days")}
          ${TL_DAYS.map((d) => `<button class="chip ${Number(f.days) === d ? "on" : ""}" data-tl-days="${d}">${d >= 365 && d % 365 === 0 ? d / 365 + "y" : d + "d"}</button>`).join("")}</span></label>
        <label class="field"><span>${__("RSA key size")}</span><select data-tl-f="keyBits">${[2048, 3072, 4096].map((b) => `<option value="${b}" ${Number(f.keyBits) === b ? "selected" : ""}>${__("{0} bits", b)}</option>`).join("")}</select></label>
        <label class="check"><input type="checkbox" data-tl-f="chain" ${f.chain ? "checked" : ""}> ${__("Append the root certificate to the .crt (full chain)")}</label>
        <div class="tl-go">
          <button class="btn primary" data-tl="generate" ${TL.busy || problems.length ? "disabled" : ""}>${TL.busy ? __("Generating…") : __("Generate certificate")}</button>
          <button class="btn" data-tl="reset" title="${__("Empty the subject fields")}">${__("Reset fields")}</button>
        </div>
        <div id="tl-problems">${tlProblemsHtml(problems)}</div>
        ${TL.error ? `<div class="note error">${esc(TL.error)}</div>` : ""}
      </div>
    </div>
    <div class="pf-cards tl-out">${r ? tlResult(r) : `<div class="pf-card"><h2>${__("Result")}</h2><span class="muted">${__("The certificate and key appear here.")}</span></div>`}</div>
  </div></div>`;
}

// A root made here exists only in memory until it is saved: said, with the way to save it, until it
// is, also after another root was chosen. Where it was saved is said while it is the one used.
function tlNewRoot() {
  const n = TL.newRoot;
  if (!n) return "";
  if (n.saved) return n.cert !== TL.ca.cert || n.key !== TL.ca.key ? "" : `<div class="note info small">${__("Root saved: <span class=\"mono selectable\">{0}</span>", esc(n.saved.cert))} · <span class="mono selectable">${esc(n.saved.key)}</span><br>${__("Add the .crt to the trust store of whoever is to trust it. Keep the .key to yourself.")}</div>`;
  return `<div class="note warn small">${__("The new root <b>{0}</b> is not saved yet: it is lost when Rıhtım closes.", esc(n.cn))} <button class="btn small-btn primary" data-tl="save-root">${__("Save root to folder…")}</button></div>`;
}

function openNewRoot() {
  const f = TL.form;
  dkForm({
    title: __("Create a root certificate"), ok: __("Create"),
    intro: __("A CA of your own: certificates signed with it are trusted wherever its .crt is. Rıhtım does not add it to this computer's trust store."),
    fields: [
      { key: "cn", label: __("Common Name (CN)"), placeholder: "Dev Root CA", value: "" },
      { key: "days", label: __("Validity (days)"), kind: "number", value: 3650 },
      { key: "keyBits", label: __("RSA key size"), kind: "select", value: "4096", options: [["4096", "RSA 4096"], ["3072", "RSA 3072"], ["2048", "RSA 2048"]] },
      { key: "o", label: __("Organization (O)"), value: f.o, more: true },
      { key: "ou", label: __("Unit (OU)"), value: f.ou, more: true },
      { key: "c", label: __("Country (C)"), value: f.c, placeholder: "TR", more: true },
      { key: "st", label: __("State (ST)"), value: f.st, more: true },
      { key: "l", label: __("Locality (L)"), value: f.l, more: true },
    ],
    submit: async (v) => {
      if (!v.cn) throw Error(__("Give the root a name (CN)."));
      const wrong = tlSubjectProblems(v);
      if (wrong.length) throw Error(wrong.join(" "));
      if (TL.newRoot && !TL.newRoot.saved && !(await askConfirm(__("Replace the root that is not saved?"), __("The root created before was not saved: it is lost."), { ok: __("Replace"), danger: true }))) throw Error(__("The root created before is kept: save it first."));
      const r = await api().IssueRootCertificate({ ...v, keyBits: Number(v.keyBits) });
      TL.newRoot = { cert: r.cert, key: r.key, cn: v.cn, saved: null };
      TL.ca = { cert: r.cert, certPath: "", key: r.key, keyPath: "" };
      TL.error = "";
      paintTools();
      await tlReadRoot();
      toast(__("Root certificate created"), v.cn);
    },
  });
}

// tlSavePair writes name.crt and name.key in a folder the user picks; null where they do not.
async function tlSavePair(name, cert, key) {
  let last = "";
  try { last = localStorage.getItem(TL_DIR_STORE) || ""; } catch (e) { /* private mode */ }
  const dir = await api().ChooseCertFolder(last);
  if (!dir) return null;
  const there = (await api().CertFilesExist(dir, name)) || [];
  if (there.length && !(await askConfirm(__("Replace the files?"), `${__("These are in the folder already:\n")}${there.join("\n")}`, { ok: __("Replace"), danger: true }))) return null;
  const s = await api().SaveCertificate(dir, name, cert, key);
  try { localStorage.setItem(TL_DIR_STORE, dir); } catch (e) { /* private mode */ }
  toast(__("Certificate saved"), `${s.cert}\n${s.key}`);
  return s;
}

function tlRootInfo() {
  if (TL.rootError) return `<div class="tl-root-info warn small">⚠ ${esc(TL.rootError)}</div>`;
  const r = TL.root;
  if (!r) return "";
  const until = String(r.notAfter || "").slice(0, 10);
  const expired = until && new Date(r.notAfter) < new Date();
  return `<div class="tl-root-info small muted">${__("Root: <b>{0}</b>{1} ·", esc(r.cn || __("(no CN)")), r.o ? " · " + esc(r.o) : "")} ${expired ? `<span class="warn">${__("expired {0}", esc(until))}</span>` : __("valid until {0}", esc(until))}${r.isCA ? "" : ' · <span class="warn">not a CA</span>'}</div>`;
}

// Puts the root's O, OU, C, ST, L in the form (where the root has them), and in the fields on screen
// without painting the page again, so a textarea being typed in keeps its caret.
function tlFillFromRoot() {
  const r = TL.root;
  if (!r) return 0;
  let n = 0;
  for (const k of TL_ROOT_FIELDS) {
    if (!r[k]) continue;
    TL.form[k] = r[k];
    n++;
    const el = document.querySelector(`[data-tl-f="${k}"]`);
    if (el) el.value = r[k];
  }
  tlSaveForm();
  tlRefreshGo();
  return n;
}

// Reads the root certificate's subject and fills the form with it (a new root only).
async function tlReadRoot() {
  const text = TL.ca.cert;
  const before = TL.root;
  if (!/-----BEGIN CERTIFICATE-----/.test(text)) {
    TL.root = null; TL.rootError = "";
  } else {
    try {
      TL.root = await api().RootSubject(text);
      TL.rootError = "";
    } catch (e) {
      TL.root = null;
      TL.rootError = __("Cannot read the root certificate: {0}", String(e && e.message || e));
    }
  }
  if (TL.ca.cert !== text) return; // changed again meanwhile
  const info = document.getElementById("tl-root-info");
  if (info) info.innerHTML = tlRootInfo();
  const btn = document.querySelector('[data-tl="fill-root"]');
  if (btn) btn.disabled = !TL.root;
  if (TL.root && JSON.stringify(TL.root) !== JSON.stringify(before)) tlFillFromRoot();
}

function tlProblemsHtml(problems) {
  return problems.length ? `<ul class="tl-problems muted small">${problems.map((p) => `<li>${esc(p)}</li>`).join("")}</ul>` : "";
}

function tlResult(r) {
  const row = (k, v) => `<div class="tl-kv"><span>${k}</span><span class="mono selectable">${esc(v)}</span></div>`;
  const day = (s) => String(s).replace("T", " ").replace(/(:\d\d)([+-Z].*)$/, "$1");
  return `<div class="pf-card">
      <h2>${__("Certificate ready")}</h2>
      <div class="tl-save">
        <label class="tl-save-name"><span class="muted small">${__("File name")}</span><input type="text" data-tl-name value="${esc(tlFileName())}" spellcheck="false" autocomplete="off"><span class="muted small mono">.crt / .key</span></label>
        <button class="btn primary" data-tl="save" title="${__("Choose a folder: the certificate and key are written there")}">${__("Save both to folder…")}</button>
      </div>
      ${TL.saved ? `<div class="note info small tl-saved">${__("Saved <span class=\"mono selectable\">{0}</span><br>and", esc(TL.saved.cert))} <span class="mono selectable">${esc(TL.saved.key)}</span> <button class="link small" data-tl="reveal">${__("Show in folder")}</button></div>` : ""}
      ${(r.warnings || []).map((w) => `<div class="note warn small">⚠ ${esc(w)}</div>`).join("")}
      ${row(__("Subject"), r.subject)}${row(__("Issuer"), r.issuer)}${row("SAN", (r.sans || []).join(", "))}
      ${row(__("Valid"), day(r.notBefore) + " → " + day(r.notAfter))}${row(__("Serial"), r.serial)}${row("SHA-256", r.fingerprint)}
    </div>
    <div class="pf-card">
      <h2>${__("Certificate (.crt)")} <button class="btn card-btn" data-tl="copy-cert">${__("Copy")}</button><button class="btn card-btn" data-tl="save-cert" title="${__("Save only the certificate, anywhere")}">${__("Save as…")}</button></h2>
      <textarea class="code tl-pem-text" readonly rows="10" spellcheck="false">${esc(r.cert)}</textarea>
    </div>
    <div class="pf-card">
      <h2>${__("Private key (.key)")} <button class="btn card-btn" data-tl="copy-key">${__("Copy")}</button><button class="btn card-btn" data-tl="save-key" title="${__("Save only the key, anywhere")}">${__("Save as…")}</button></h2>
      <textarea class="code tl-pem-text" readonly rows="10" spellcheck="false">${esc(r.key)}</textarea>
    </div>`;
}

// Typing changes the form without painting it again (focus and caret stay); only the problems and
// the Generate button follow.
function tlRefreshGo() {
  const p = tlProblems();
  const box = document.getElementById("tl-problems");
  if (box) box.innerHTML = tlProblemsHtml(p);
  const go = document.querySelector('[data-tl="generate"]');
  if (go) go.disabled = TL.busy || p.length > 0;
}

function tlInput(ev) {
  if (state.view !== "tools") return;
  const t = ev.target;
  if (!t || !t.dataset) return;
  if ("tlName" in t.dataset) { TL.fileName = t.value.trim(); return; }
  if (t.dataset.tlF) {
    const k = t.dataset.tlF;
    TL.form[k] = t.type === "checkbox" ? t.checked : t.value;
    tlSaveForm();
    if (k === "days") document.querySelectorAll("[data-tl-days]").forEach((b) => b.classList.toggle("on", Number(b.dataset.tlDays) === Number(t.value)));
    tlRefreshGo();
  } else if (t.dataset.tlCa) {
    TL.ca[t.dataset.tlCa] = t.value;
    TL.ca[t.dataset.tlCa + "Path"] = "";
    tlRefreshGo();
    if (t.dataset.tlCa === "cert") {
      clearTimeout(TL.rootTimer);
      TL.rootTimer = setTimeout(tlReadRoot, 300);
    }
  }
}

async function tlClick(ev) {
  if (state.view !== "tools") return;
  const b = ev.target.closest && ev.target.closest("[data-tl], [data-tl-tool], [data-tl-days]");
  if (!b || b.disabled) return;
  const d = { ...b.dataset };
  if (d.tlTool) {
    TL.tool = d.tlTool;
    renderTools(document.getElementById("main"));
    if (TL.tool === "images" && typeof xpLoadImages === "function") xpLoadImages();
    return;
  }
  if (d.tlDays) { TL.form.days = Number(d.tlDays); tlSaveForm(); return paintTools(); }
  const act = d.tl;
  try {
    if (act === "pick-cert" || act === "pick-key") {
      const kind = act.slice(5);
      const f = await api().ChoosePEMFile(kind === "cert" ? __("Root certificate (.crt / .pem)") : __("Root private key (.key / .pem)"));
      if (!f || !f.path) return;
      TL.ca[kind] = f.text;
      TL.ca[kind + "Path"] = f.path;
      paintTools();
      if (kind === "cert") await tlReadRoot();
      return;
    }
    if (act === "clear-cert" || act === "clear-key") {
      const kind = act.slice(6);
      TL.ca[kind] = ""; TL.ca[kind + "Path"] = "";
      if (kind === "cert") { TL.root = null; TL.rootError = ""; }
      return paintTools();
    }
    if (act === "fill-root") {
      const n = tlFillFromRoot();
      if (!n) toast(__("Nothing to fill"), __("The root certificate has no O, OU, C, ST or L."));
      return;
    }
    if (act === "reset") {
      const keep = { days: TL.form.days, keyBits: TL.form.keyBits, chain: TL.form.chain };
      TL.form = Object.assign(tlDefaults(), keep);
      tlSaveForm();
      return paintTools();
    }
    if (act === "generate") {
      if (tlProblems().length) return tlRefreshGo();
      TL.busy = true; TL.error = ""; TL.saved = null; TL.fileName = "";
      paintTools();
      try {
        TL.result = await api().IssueCertificate(tlRequest());
      } catch (e) {
        TL.result = null;
        TL.error = String(e && e.message || e);
      } finally {
        TL.busy = false;
      }
      return paintTools();
    }
    if (act === "new-root") return openNewRoot();
    if (act === "save-root" && TL.newRoot) {
      const n = TL.newRoot, s = await tlSavePair(tlBaseName(n.cn), n.cert, n.key);
      if (!s) return;
      n.saved = s;
      return paintTools();
    }
    const r = TL.result;
    if (!r) return;
    const name = tlBaseName(tlFileName());
    if (act === "copy-cert" || act === "copy-key") {
      await api().CopyText(act === "copy-cert" ? r.cert : r.key);
      return toast(act === "copy-cert" ? __("Certificate copied") : __("Private key copied"), "");
    }
    if (act === "save-cert" || act === "save-key") {
      const p = await api().SaveText(name + (act === "save-cert" ? ".crt" : ".key"), act === "save-cert" ? r.cert : r.key);
      if (p) toast(__("Saved"), p);
      return;
    }
    if (act === "save") {
      const s = await tlSavePair(name, r.cert, r.key);
      if (!s) return;
      TL.saved = s;
      return paintTools();
    }
    if (act === "reveal" && TL.saved) return api().RevealPath(TL.saved.cert);
  } catch (e) {
    toast(__("Certificate generator"), String(e && e.message || e), "error");
  }
}

document.addEventListener("input", tlInput);
document.addEventListener("change", tlInput);
document.addEventListener("click", tlClick);
