// Tools: small helpers that need no workspace. The first is the certificate generator: a new
// certificate and RSA key signed by a root CA the user gives (its .crt and .key). The work is done in
// Go (internal/certgen), not by openssl, so it runs the same on every system.
"use strict";

const TL_TOOLS = [["cert", "Certificate Generator"]];
const TL_DAYS = [30, 90, 365, 825, 3650];
const TL_STORE = "rihtim.tools.cert";

const TL = {
  tool: "cert",
  form: tlLoadForm(),
  ca: { cert: "", certPath: "", key: "", keyPath: "" },
  busy: false,
  error: "",
  result: null,
  saved: null,
};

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
  if (!TL.ca.cert.trim()) out.push("Give the root certificate (.crt).");
  else if (!/-----BEGIN CERTIFICATE-----/.test(TL.ca.cert)) out.push("The root certificate has no -----BEGIN CERTIFICATE----- block.");
  if (!TL.ca.key.trim()) out.push("Give the root key (.key).");
  else if (!/-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(TL.ca.key)) out.push("The root key has no -----BEGIN … PRIVATE KEY----- block.");
  if (!f.cn.trim() && !f.sanText.trim()) out.push("Give a CN or at least one SAN.");
  const c = f.c.trim();
  if (c && !/^[A-Za-z]{2}$/.test(c)) out.push("C (country) is a two-letter code, such as TR.");
  const d = Number(f.days);
  if (!Number.isInteger(d) || d < 1 || d > 36500) out.push("Validity is 1 to 36500 days.");
  return out;
}

function tlBaseName(s) {
  return String(s || "").trim().replace("*", "wildcard").replace(/[<>:"/\\|?*\s\x00-\x1f]/g, "_") || "certificate";
}

function renderTools(main) {
  main.innerHTML = `<div class="head"><div class="title-row"><h1>Tools</h1><span class="full-name">Helpers that work on this computer, without a workspace</span></div></div>
    <div class="tabs">${TL_TOOLS.map(([k, l]) => `<button class="tab ${TL.tool === k ? "active" : ""}" data-tl-tool="${k}">${l}</button>`).join("")}</div>
    <div class="body" id="tl-body"></div>`;
  paintTools();
}

function paintTools() {
  const body = document.getElementById("tl-body");
  if (!body || state.view !== "tools") return;
  const sc = body.querySelector(".scroll"), top = sc ? sc.scrollTop : 0;
  body.innerHTML = tlCert();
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
        <span class="tl-path mono" title="${esc(path)}">${path ? esc(path) : "paste it below or choose the file"}</span>
        <button class="btn small-btn" data-tl="pick-${kind}">Choose file…</button>
        ${TL.ca[kind] ? `<button class="btn small-btn" data-tl="clear-${kind}" title="Forget it">Clear</button>` : ""}</div>
      <textarea class="code tl-pem-text" data-tl-ca="${kind}" rows="5" spellcheck="false" placeholder="${placeholder}">${esc(TL.ca[kind])}</textarea>
    </div>`;
}

function tlCert() {
  const f = TL.form, r = TL.result;
  const problems = tlProblems();
  return `<div class="scroll"><div class="tl-grid">
    <div class="pf-cards">
      <div class="pf-card">
        <h2>Root certificate</h2>
        <span class="muted small">The CA that signs the new certificate. The key stays in memory and is never saved by Rıhtım.</span>
        ${tlPemBox("cert", "Certificate (.crt)", "-----BEGIN CERTIFICATE-----")}
        ${tlPemBox("key", "Private key (.key)", "-----BEGIN RSA PRIVATE KEY-----")}
      </div>
      <div class="pf-card">
        <h2>Subject</h2>
        ${tlField("cn", "Common Name (CN)", "api.local")}
        <label class="field tl-san"><span>SAN</span><textarea data-tl-f="sanText" rows="3" spellcheck="false" placeholder="api.local, *.api.local, 127.0.0.1">${esc(f.sanText)}</textarea></label>
        <div class="tl-hint muted small">DNS names, IP addresses or e-mails; separated by commas, spaces or lines. With none, the CN is used.</div>
        ${tlField("o", "Organization (O)", "Acme Ltd.")}
        ${tlField("ou", "Unit (OU)", "Platform")}
        ${tlField("c", "Country (C)", "TR", 'maxlength="2" class="tl-short"')}
        ${tlField("st", "State (ST)", "İstanbul")}
        ${tlField("l", "Locality (L)", "Kadıköy")}
      </div>
      <div class="pf-card">
        <h2>Validity &amp; key</h2>
        <label class="field"><span>Valid for</span><span class="tl-days"><input type="number" min="1" max="36500" data-tl-f="days" value="${esc(f.days)}"> days
          ${TL_DAYS.map((d) => `<button class="chip ${Number(f.days) === d ? "on" : ""}" data-tl-days="${d}">${d >= 365 && d % 365 === 0 ? d / 365 + "y" : d + "d"}</button>`).join("")}</span></label>
        <label class="field"><span>RSA key size</span><select data-tl-f="keyBits">${[2048, 3072, 4096].map((b) => `<option value="${b}" ${Number(f.keyBits) === b ? "selected" : ""}>${b} bits</option>`).join("")}</select></label>
        <label class="check"><input type="checkbox" data-tl-f="chain" ${f.chain ? "checked" : ""}> Append the root certificate to the .crt (full chain)</label>
        <div class="tl-go">
          <button class="btn primary" data-tl="generate" ${TL.busy || problems.length ? "disabled" : ""}>${TL.busy ? "Generating…" : "Generate certificate"}</button>
          <button class="btn" data-tl="reset" title="Empty the subject fields">Reset fields</button>
        </div>
        <div id="tl-problems">${tlProblemsHtml(problems)}</div>
        ${TL.error ? `<div class="note error">${esc(TL.error)}</div>` : ""}
      </div>
    </div>
    <div class="pf-cards tl-out">${r ? tlResult(r) : `<div class="pf-card"><h2>Result</h2><span class="muted">The certificate and key appear here.</span></div>`}</div>
  </div></div>`;
}

function tlProblemsHtml(problems) {
  return problems.length ? `<ul class="tl-problems muted small">${problems.map((p) => `<li>${esc(p)}</li>`).join("")}</ul>` : "";
}

function tlResult(r) {
  const row = (k, v) => `<div class="tl-kv"><span>${k}</span><span class="mono selectable">${esc(v)}</span></div>`;
  const day = (s) => String(s).replace("T", " ").replace(/(:\d\d)([+-Z].*)$/, "$1");
  return `<div class="pf-card">
      <h2>Certificate ready <button class="btn primary card-btn" data-tl="save">Save .crt + .key…</button></h2>
      ${(r.warnings || []).map((w) => `<div class="note warn small">⚠ ${esc(w)}</div>`).join("")}
      ${TL.saved ? `<div class="note info small">Saved <span class="mono">${esc(TL.saved.cert)}</span> and <span class="mono">${esc(TL.saved.key)}</span></div>` : ""}
      ${row("Subject", r.subject)}${row("Issuer", r.issuer)}${row("SAN", (r.sans || []).join(", "))}
      ${row("Valid", day(r.notBefore) + " → " + day(r.notAfter))}${row("Serial", r.serial)}${row("SHA-256", r.fingerprint)}
    </div>
    <div class="pf-card">
      <h2>Certificate (.crt) <button class="btn card-btn" data-tl="copy-cert">Copy</button><button class="btn card-btn" data-tl="save-cert">Save…</button></h2>
      <textarea class="code tl-pem-text" readonly rows="10" spellcheck="false">${esc(r.cert)}</textarea>
    </div>
    <div class="pf-card">
      <h2>Private key (.key) <button class="btn card-btn" data-tl="copy-key">Copy</button><button class="btn card-btn" data-tl="save-key">Save…</button></h2>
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
  }
}

async function tlClick(ev) {
  if (state.view !== "tools") return;
  const b = ev.target.closest && ev.target.closest("[data-tl], [data-tl-tool], [data-tl-days]");
  if (!b || b.disabled) return;
  const d = b.dataset;
  if (d.tlTool) { TL.tool = d.tlTool; return renderTools(document.getElementById("main")); }
  if (d.tlDays) { TL.form.days = Number(d.tlDays); tlSaveForm(); return paintTools(); }
  const act = d.tl;
  try {
    if (act === "pick-cert" || act === "pick-key") {
      const kind = act.slice(5);
      const f = await api().ChoosePEMFile(kind === "cert" ? "Root certificate (.crt / .pem)" : "Root private key (.key / .pem)");
      if (!f || !f.path) return;
      TL.ca[kind] = f.text;
      TL.ca[kind + "Path"] = f.path;
      return paintTools();
    }
    if (act === "clear-cert" || act === "clear-key") {
      const kind = act.slice(6);
      TL.ca[kind] = ""; TL.ca[kind + "Path"] = "";
      return paintTools();
    }
    if (act === "reset") {
      const keep = { days: TL.form.days, keyBits: TL.form.keyBits, chain: TL.form.chain };
      TL.form = Object.assign(tlDefaults(), keep);
      tlSaveForm();
      return paintTools();
    }
    if (act === "generate") {
      if (tlProblems().length) return tlRefreshGo();
      TL.busy = true; TL.error = ""; TL.saved = null;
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
    const r = TL.result;
    if (!r) return;
    const name = tlBaseName(TL.form.cn || (r.sans || [])[0]);
    if (act === "copy-cert" || act === "copy-key") {
      await api().CopyText(act === "copy-cert" ? r.cert : r.key);
      return toast(act === "copy-cert" ? "Certificate copied" : "Private key copied", "");
    }
    if (act === "save-cert" || act === "save-key") {
      const p = await api().SaveText(name + (act === "save-cert" ? ".crt" : ".key"), act === "save-cert" ? r.cert : r.key);
      if (p) toast("Saved", p);
      return;
    }
    if (act === "save") {
      const s = await api().SaveCertificate(name, r.cert, r.key);
      if (!s || !s.cert) return;
      TL.saved = s;
      toast("Certificate saved", `${s.cert}\n${s.key}`);
      return paintTools();
    }
  } catch (e) {
    toast("Certificate generator", String(e && e.message || e), "error");
  }
}

document.addEventListener("input", tlInput);
document.addEventListener("change", tlInput);
document.addEventListener("click", tlClick);
