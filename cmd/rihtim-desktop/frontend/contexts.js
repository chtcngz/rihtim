// Context Switcher & Environment Manager: switch between local engine, SSH tunnels, and TLS/TCP
// remote Docker daemons without leaving Rıhtım. Uses app.js helpers ($, esc, api, toast).
"use strict";

const CTX = {
  list: [],
  active: null,
  open: false,
  modal: null, // null | { form: {...}, isNew: bool, testing: false, testResult: null, saving: false, error: "" }
};

async function ctxLoad() {
  try {
    const [list, active] = await Promise.all([
      api().DockerContexts(),
      api().ActiveDockerContext(),
    ]);
    CTX.list = list || [];
    CTX.active = active || CTX.list[0] || null;
  } catch (e) {
    /* ignore until backend ready */
  }
  paintContextSwitcher();
}

function envBadgeClass(env) {
  if (env === "production") return "prod";
  if (env === "staging") return "staging";
  return "local";
}

function envBadgeLabel(env) {
  if (env === "production") return "PROD";
  if (env === "staging") return "STAGING";
  return __("LOCAL");
}

function contextSwitcherHTML() {
  const act = CTX.active || { id: "local", name: __("Local Engine"), type: "local", environment: "local", host: "" };
  const env = act.environment || "local";
  const ver = dk.info && dk.info.version ? `${__("Engine {0}", dk.info.version)}` : (act.host || act.type);
  const osPart = dk.info && dk.info.os ? `${dk.info.os} · ` : "";
  return `<div class="ctx-wrap" id="ctx-wrap">
    <button class="ctx-btn ${CTX.open ? "open" : ""}" data-ctx-toggle title="${__("Switch Docker environment ({0})", esc(act.host || act.type))}">
      <span class="ctx-badge ${envBadgeClass(env)}">${envBadgeLabel(env)}</span>
      <span class="ctx-name">${esc(act.id === "local" ? __(act.name) : act.name)}</span>
      <span class="ctx-meta">${esc(osPart)}${esc(ver)}</span>
      <span class="ctx-chev">▾</span>
    </button>
    ${CTX.open ? `<div class="menu ctx-menu">
      <div class="ctx-menu-head">${__("Docker Environments")}</div>
      ${(CTX.list || []).map((c) => {
        const isAct = c.id === act.id;
        const cEnv = c.environment || "local";
        return `<div class="ctx-item ${isAct ? "active" : ""}">
          <button class="ctx-pick" data-ctx-switch="${esc(c.id)}">
            <span class="dot ${isAct ? "docker" : "missing"}"></span>
            <span class="ctx-pick-body">
              <span class="ctx-pick-top"><b>${esc(c.id === "local" ? __(c.name) : c.name)}</b><span class="ctx-badge ${envBadgeClass(cEnv)}">${envBadgeLabel(cEnv)}</span></span>
              <span class="ctx-pick-host mono">${esc(c.host || c.type)}</span>
            </span>
          </button>
          ${c.builtin ? "" : `<span class="ctx-item-acts">
            <button class="icon-btn" data-ctx-edit="${esc(c.id)}" title="${__("Edit environment")}">${IC.edit}</button>
            <button class="icon-btn danger" data-ctx-del="${esc(c.id)}" data-name="${esc(c.name)}" title="${__("Delete environment")}">${IC.trash}</button>
          </span>`}
        </div>`;
      }).join("")}
      <div class="ctx-menu-foot">
        <button class="btn small-btn primary" data-sv-open>${__("＋ Add a server…")}</button>
        <button class="btn small-btn" data-ctx-add>${__("Other connection…")}</button>
      </div>
    </div>` : ""}
  </div>`;
}

function paintContextSwitcher() {
  const host = $("#dk-sub");
  if (!host) return;
  host.innerHTML = contextSwitcherHTML();
}

function openContextModal(existing) {
  const base = existing ? { ...existing } : {
    id: "",
    name: "",
    type: "ssh",
    environment: "production",
    host: "ssh://ubuntu@",
    description: "",
    sshUser: "",
    sshKeyPath: "",
    remoteSocket: "/var/run/docker.sock",
    sshInsecureIgnoreHostKey: false,
    tlsCAPath: "",
    tlsCertPath: "",
    tlsKeyPath: "",
    tlsVerify: true,
  };
  CTX.open = false;
  CTX.modal = { form: base, isNew: !existing, testing: false, testResult: null, saving: false, error: "" };
  paintContextSwitcher();
  paintContextModal();
  const first = $("#ctx-name");
  if (first) first.focus();
}

function hostPlaceholder(type) {
  switch (type) {
    case "ssh": return "ssh://user@prod.example.com:22";
    case "tcp+tls": return "tcp+tls://prod.example.com:2376";
    case "tcp": return "tcp://192.168.1.50:2375";
    case "unix": return "unix:///var/run/docker.sock";
    case "npipe": return "npipe:////./pipe/docker_engine";
    default: return "";
  }
}

function paintContextModal() {
  let host = $("#ctx-modal");
  const m = CTX.modal;
  if (!m) { if (host) host.remove(); return; }
  if (!host) {
    host = document.createElement("div");
    host.id = "ctx-modal";
    host.className = "modal-back";
    document.body.appendChild(host);
  }
  const f = m.form;
  const tr = m.testResult;
  host.innerHTML = `<div class="modal ctx-modal">
    <h2>${m.isNew ? __("Add Docker environment") : `${__("Edit environment · {0}", esc(f.name))}`}</h2>
    <div class="ctx-form">
      <label class="field"><span>${__("Name")}</span><input type="text" id="ctx-name" value="${esc(f.name)}" placeholder="${__("Production VM")}" spellcheck="false"></label>
      <label class="field"><span>${__("Environment")}</span>
        <select id="ctx-env">
          <option value="local" ${f.environment === "local" ? "selected" : ""}>${__("Local / Dev")}</option>
          <option value="staging" ${f.environment === "staging" ? "selected" : ""}>${__("Staging")}</option>
          <option value="production" ${f.environment === "production" ? "selected" : ""}>${__("Production")}</option>
        </select>
      </label>
      <label class="field"><span>${__("Connection")}</span>
        <select id="ctx-type">
          <option value="ssh" ${f.type === "ssh" ? "selected" : ""}>${__("SSH Tunnel (ssh://)")}</option>
          <option value="tcp+tls" ${f.type === "tcp+tls" ? "selected" : ""}>${__("TLS Socket (tcp+tls://)")}</option>
          <option value="unix" ${f.type === "unix" ? "selected" : ""}>${__("Unix Socket (unix://)")}</option>
          <option value="npipe" ${f.type === "npipe" ? "selected" : ""}>${__("Windows Named Pipe (npipe://)")}</option>
          <option value="tcp" ${f.type === "tcp" ? "selected" : ""}>${__("Plain TCP (tcp://)")}</option>
        </select>
      </label>
      <label class="field"><span>${__("Endpoint")}</span><input type="text" id="ctx-host" class="mono" value="${esc(f.host)}" placeholder="${esc(hostPlaceholder(f.type))}" spellcheck="false"></label>
      ${f.type === "ssh" ? `
        <label class="field"><span>${__("SSH User")}</span><input type="text" id="ctx-ssh-user" value="${esc(f.sshUser || "")}" placeholder="${__("ubuntu (or in URL)")}" spellcheck="false"></label>
        <label class="field"><span>${__("SSH Key Path")}</span><input type="text" id="ctx-ssh-key" class="mono" value="${esc(f.sshKeyPath || "")}" placeholder="~/.ssh/id_ed25519 (optional if SSH agent)" spellcheck="false"></label>
        <label class="field"><span>${__("Remote Socket")}</span><input type="text" id="ctx-remote-sock" class="mono" value="${esc(f.remoteSocket || "/var/run/docker.sock")}" spellcheck="false"></label>
        <label class="check" style="margin-left:130px"><input type="checkbox" id="ctx-ssh-insecure" ${f.sshInsecureIgnoreHostKey ? "checked" : ""}> ${__("Skip known_hosts host-key check")}</label>
      ` : ""}
      ${f.type === "tcp+tls" ? `
        <label class="field"><span>${__("CA Cert")}</span><input type="text" id="ctx-tls-ca" class="mono" value="${esc(f.tlsCAPath || "")}" placeholder="~/.docker/ca.pem" spellcheck="false"></label>
        <label class="field"><span>${__("Client Cert")}</span><input type="text" id="ctx-tls-cert" class="mono" value="${esc(f.tlsCertPath || "")}" placeholder="~/.docker/cert.pem" spellcheck="false"></label>
        <label class="field"><span>${__("Client Key")}</span><input type="text" id="ctx-tls-key" class="mono" value="${esc(f.tlsKeyPath || "")}" placeholder="~/.docker/key.pem" spellcheck="false"></label>
        <label class="check" style="margin-left:130px"><input type="checkbox" id="ctx-tls-verify" ${f.tlsVerify ? "checked" : ""}> ${__("Verify TLS server certificate")}</label>
      ` : ""}
      <label class="field"><span>${__("Notes")}</span><input type="text" id="ctx-desc" value="${esc(f.description || "")}" placeholder="${__("Optional description")}"></label>
    </div>
    ${m.error ? `<div class="note error" style="margin:10px 0 0">${esc(m.error)}</div>` : ""}
    ${tr ? `<div class="note ${tr.ok ? "info" : "error"}" style="margin:10px 0 0">${tr.ok
      ? `${__("Connected in <b>{0} ms</b> · {1} · Engine <b>{2}</b> ({3})", tr.latencyMs, esc(tr.name || "Docker"), esc(tr.version || "?"), esc(tr.os || ""))}`
      : `${__("Connection failed: {0}", esc(tr.error))}`}</div>` : ""}
    <div class="row sw-actions" style="margin-top:14px">
      <button class="btn" data-ctx-test ${m.testing ? "disabled" : ""}>${m.testing ? __("Testing…") : __("Test connection")}</button>
      <span class="spacer" style="flex:1"></span>
      <button class="btn" data-ctx-cancel>${__("Cancel")}</button>
      <button class="btn primary" data-ctx-save ${m.saving ? "disabled" : ""}>${m.saving ? __("Saving…") : __("Save")}</button>
    </div>
  </div>`;
}

function readContextForm() {
  if (!CTX.modal) return null;
  const f = CTX.modal.form;
  const val = (id) => { const el = document.getElementById(id); return el ? el.value.trim() : ""; };
  const chk = (id) => { const el = document.getElementById(id); return !!(el && el.checked); };
  f.name = val("ctx-name");
  f.environment = val("ctx-env") || "production";
  f.type = val("ctx-type") || "ssh";
  f.host = val("ctx-host");
  f.description = val("ctx-desc");
  if (f.type === "ssh") {
    f.sshUser = val("ctx-ssh-user");
    f.sshKeyPath = val("ctx-ssh-key");
    f.remoteSocket = val("ctx-remote-sock") || "/var/run/docker.sock";
    f.sshInsecureIgnoreHostKey = chk("ctx-ssh-insecure");
  } else if (f.type === "tcp+tls") {
    f.tlsCAPath = val("ctx-tls-ca");
    f.tlsCertPath = val("ctx-tls-cert");
    f.tlsKeyPath = val("ctx-tls-key");
    f.tlsVerify = chk("ctx-tls-verify");
  }
  return f;
}

async function switchContext(id) {
  CTX.open = false;
  paintContextSwitcher();
  try {
    const active = await api().SwitchDockerContext(id);
    CTX.active = active;
    // A log in the dialog is the other engine's.
    if (dk.modal) closeModalDk();
    dk.info = null;
    dk.infoError = "";
    dk.containers = null;
    dk.stats = {};
    dk.df = null;
    dk.engine++;
    dk.objects = null;
    dk.objectsLoading = false;
    dk.objectsError = "";
    dk.networks = null;
    dk.quickLinks = null;
    dk.health = null;
    dk.topDisk = [];
    dk.security = [];
    dk.logRotation = null;
    dk.history = { cpu: [], mem: [] };
    bdForget();
    // Its settings too, and what was typed into the other engine's daemon.json.
    ds.data = null;
    ds.error = "";
    ds.edit.daemon = null;
    paintContextSwitcher();
    paintDocker();
    toast(__("Switched environment"), `${active.name} (${active.host || active.type})`);
    api().DockerSnapshot().then((snap) => { if (snap && typeof applyDockerSnapshot === "function") applyDockerSnapshot(snap); }).catch(() => {});
    if (typeof dkLoadQuickLinks === "function") dkLoadQuickLinks();
    if (dk.tab === "images" || dk.tab === "volumes") dkLoadObjects();
    if (dk.tab === "networks") dkLoadNetworks();
    if (dk.tab === "settings" && typeof dsLoad === "function") dsLoad();
    if (typeof loadHealth === "function") loadHealth();
  } catch (e) {
    toast(__("Could not switch environment"), String(e), "error");
  }
}

document.addEventListener("mousedown", (ev) => {
  if (CTX.open && !ev.target.closest("#ctx-wrap")) {
    CTX.open = false;
    paintContextSwitcher();
  }
});

document.addEventListener("change", (ev) => {
  if (!CTX.modal) return;
  if (ev.target.id === "ctx-type") {
    readContextForm();
    const t = ev.target.value;
    if (!CTX.modal.form.host || /^(ssh|tcp\+tls|tcp|unix|npipe):\/\//.test(CTX.modal.form.host)) {
      if (CTX.modal.isNew) CTX.modal.form.host = hostPlaceholder(t);
    }
    paintContextModal();
  }
});

document.addEventListener("click", async (ev) => {
  if (ev.target.id === "ctx-modal") { CTX.modal = null; return paintContextModal(); }
  const el = ev.target.closest("[data-ctx-toggle],[data-ctx-switch],[data-ctx-add],[data-ctx-edit],[data-ctx-del],[data-ctx-test],[data-ctx-save],[data-ctx-cancel]");
  if (!el) return;
  const d = { ...el.dataset };
  if (d.ctxToggle !== undefined) {
    CTX.open = !CTX.open;
    return paintContextSwitcher();
  }
  if (d.ctxSwitch) return switchContext(d.ctxSwitch);
  if (d.ctxAdd !== undefined) return openContextModal(null);
  if (d.ctxEdit) {
    const item = CTX.list.find((x) => x.id === d.ctxEdit);
    if (item) return openContextModal(item);
  }
  if (d.ctxDel) {
    if (!(await askConfirm(__("Delete environment?"), `${__("Remove \"{0}\" from saved Docker environments?", d.name)}`))) return;
    try {
      await api().DeleteDockerContext(d.ctxDel);
      await ctxLoad();
      toast(__("Environment removed"), d.name);
    } catch (e) {
      toast(__("Could not remove"), String(e), "error");
    }
    return;
  }
  if (d.ctxCancel !== undefined) {
    CTX.modal = null;
    return paintContextModal();
  }
  if (d.ctxTest !== undefined && CTX.modal) {
    const form = readContextForm();
    CTX.modal.testing = true;
    CTX.modal.testResult = null;
    CTX.modal.error = "";
    paintContextModal();
    try {
      CTX.modal.testResult = await api().TestDockerContext(form);
    } catch (e) {
      CTX.modal.testResult = { ok: false, error: String(e) };
    }
    if (CTX.modal) {
      CTX.modal.testing = false;
      paintContextModal();
    }
    return;
  }
  if (d.ctxSave !== undefined && CTX.modal) {
    const form = readContextForm();
    CTX.modal.saving = true;
    CTX.modal.error = "";
    paintContextModal();
    try {
      const saved = await api().SaveDockerContext(form);
      CTX.modal = null;
      paintContextModal();
      await ctxLoad();
      toast(__("Environment saved"), saved.name);
      if (CTX.active && CTX.active.id === saved.id) {
        await switchContext(saved.id);
      }
    } catch (e) {
      if (CTX.modal) {
        CTX.modal.saving = false;
        CTX.modal.error = String(e);
        paintContextModal();
      }
    }
  }
});

document.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape") {
    if (CTX.modal) { CTX.modal = null; paintContextModal(); }
    else if (CTX.open) { CTX.open = false; paintContextSwitcher(); }
  }
});

window.addEventListener("DOMContentLoaded", () => {
  ctxLoad();
});

// Rıhtım itself went to another engine: Docker Desktop was removed, or its own engine.
if (window.runtime) window.runtime.EventsOn("docker:context", async () => {
  await ctxLoad();
  await oeLoad();
  if (state.view === "docker" && dk.tab === "settings") dsLoad();
});
