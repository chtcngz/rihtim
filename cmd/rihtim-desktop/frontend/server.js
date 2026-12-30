// Add a server (server.go): another computer that workspaces run on. Its kind, address, user name and
// password are asked for; then Rıhtım goes through what it needs there, one by one. What is missing opens
// to how it is done. The password is in this window's memory only, until the dialog closes.
// Uses app.js's and contexts.js's helpers.
"use strict";

const SV_ORDER = ["system", "docker", "engine", "access", "compose", "folder", "disk", "ports", "switch", "key"];

const SV = {
  open: false,
  form: { kind: "linux", host: "", port: "", user: "", password: "", name: "" },
  phase: "form",  // form, login, trust, checks, done
  trust: "",      // the fingerprint said yes to
  print: "",      // the one asked about
  problem: null,  // { why, detail } of a login that did not come about
  checks: {},     // by name
  report: null,
  shown: "",      // the row that is open
  busy: "",       // key, save
  turn: 0,
};

const svTitle = (id) => ({
  system: __("Linux"),
  docker: __("Docker is installed"),
  engine: __("Docker is running"),
  access: __("Permission to use Docker without sudo"),
  compose: __("Docker Compose"),
  folder: __("Folder for the workspaces"),
  disk: __("Free disk space"),
  ports: __("Opening the server's ports on this computer"),
  switch: __("Switch: bringing requests to the IDE on this computer"),
  key: __("Login without the password"),
}[id]);

/** What to do about a check: { text, code: [commands], after, link, fix }. */
function svHowTo(k) {
  const user = SV.form.user.trim();
  const install = { code: ["curl -fsSL https://get.docker.com | sudo sh"], link: ["https://docs.docker.com/engine/install/", __("Docker's own instructions")] };
  switch (`${k.id}/${k.why || ""}`) {
    case "system/notlinux": return { text: __("This server is not a Linux computer. Only Linux servers can be added for now.") };
    case "system/arch": return { text: __("The server has a processor Rıhtım has no images for. It has to be a 64-bit Intel, AMD or ARM one.") };
    case "docker/": return { ...install, text: __("Docker is not on the server. Docker's script installs the engine and Compose together:"), after: __("If Docker is there and only this user does not find it, its folder is missing from the user's PATH.") };
    case "engine/": return { text: __("Docker is installed but does not answer. Start it, and have it start with the computer:"), code: ["sudo systemctl enable --now docker"], after: __("If it still does not start, this shows why:"), code2: ["sudo journalctl -u docker -n 50 --no-pager"] };
    case "access/group": return { text: __("The user {0} may not use Docker yet. Add it to the docker group:", `<b>${esc(user)}</b>`), code: [`sudo usermod -aG docker ${svShell(user)}`], after: __("It counts from the next login on; Rıhtım logs in anew when you check again. Members of this group can do everything on that computer, as an administrator can.") };
    case "access/elsewhere": return { text: __("This user's Docker is on yet another computer ({0}). Rıhtım needs the server's own: remove DOCKER_HOST from the user's settings, or go back to Docker's default context:", `<span class="mono">${esc(k.detail || "")}</span>`), code: ["docker context use default"] };
    case "compose/missing": return { text: __("Docker is there without Compose. Where Docker came from Docker's own packages:"), code: ["sudo apt-get update && sudo apt-get install -y docker-compose-plugin"], after: __("Where it came from Ubuntu's packages (docker.io):"), code2: ["sudo apt-get update && sudo apt-get install -y docker-compose-v2"] };
    case "compose/old": return { text: __("Compose {0} is on the server; Rıhtım needs {1} or newer. Where Docker came from Docker's own packages:", esc(k.found), esc(k.needs)), code: ["sudo apt-get update && sudo apt-get install -y --only-upgrade docker-compose-plugin"], after: __("Where it came from Ubuntu's packages (docker.io):"), code2: ["sudo apt-get update && sudo apt-get install -y --only-upgrade docker-compose-v2"] };
    case "folder/readonly": return { text: __("The user cannot write into its home folder {0}, where the workspaces go. Give the folder to the user:", `<span class="mono">${esc(k.found)}</span>`), code: [`sudo chown ${svShell(user)} "$HOME"`] };
    case "folder/tar": return { text: __("The tar command is missing. The workspaces' files are copied with it:"), code: ["sudo apt-get update && sudo apt-get install -y tar"] };
    case "disk/": return { text: __("Less than 10 GB is free. You can go on, but images and databases fill that quickly. This shows what Docker takes, and does not delete anything:"), code: ["docker system df"] };
    case "ports/tcp": case "ports/socket": case "switch/": return {
      text: __("The server's SSH settings forbid tunnels. In the file /etc/ssh/sshd_config, and in those under /etc/ssh/sshd_config.d/, these lines have to be so:"),
      code: ["AllowTcpForwarding yes\nAllowStreamLocalForwarding yes\nDisableForwarding no"], after: __("Then load the settings again; open logins stay:"), code2: ["sudo systemctl reload ssh"] };
    case "key/": return { text: __("Rıhtım does not keep your password. Instead the server lets in this computer's SSH key. Rıhtım can set that up now: it adds one line to the file ~/.ssh/authorized_keys on the server, and makes a key here if there is none."), fix: true };
  }
  return { text: "" };
}

/** A user name in a command that is copied. */
const svShell = (s) => (/^[\w.-]+$/.test(s) ? s : `'${s.replace(/'/g, "'\\''")}'`);

function svFound(k) {
  if (k.state === "wait") return __("after the ones above");
  if (k.id === "disk" && k.found) return bytes(Number(k.found) * 1024);
  if (k.id === "compose" && k.state === "fail") return k.found ? __("{0}, needs {1}", k.found, k.needs) : __("needs {0} or newer", k.needs || "2.27");
  return k.found || "";
}

function svProblemHTML() {
  const p = SV.problem;
  if (!p) return "";
  const said = {
    unreachable: __("Nothing answers at this address. Check the address and the port, that the server is on, and that this computer is in the same network or VPN."),
    notssh: __("Something answers at this address, but it is not an SSH server. Check the port."),
    refused: __("The server refused the login. Check the user name and the password. Some servers take no passwords, only an SSH key."),
    changedhost: __("This is not the server this computer knows at this address. If it was set up anew, remove its old line from the file ~/.ssh/known_hosts on this computer and try again. If not, do not go on: somebody may be in between."),
    passphrase: __("This computer's SSH key has a passphrase, so Rıhtım cannot use it by itself. Add the key to the SSH agent and check again."),
  }[p.why];
  return `<div class="note error sv-problem selectable" role="alert">${said || esc(p.detail)}${said && p.detail ? `<details><summary>${__("Details")}</summary><span class="mono small">${esc(p.detail)}</span></details>` : ""}</div>`;
}

function svFormHTML() {
  const f = SV.form, off = SV.phase === "login" ? "disabled" : "";
  const kind = (id, name, hint, no) => `<button type="button" class="sv-kind ${f.kind === id ? "on" : ""}" data-sv-kind="${id}" aria-pressed="${f.kind === id}" ${no || off ? "disabled" : ""}><b>${name}</b><span class="small dim">${hint}</span></button>`;
  return `<form id="sv-form" autocomplete="off">
    <div class="sv-kinds">${kind("linux", "Linux", __("Ubuntu and others, over SSH"))}${kind("windows", "Windows", __("comes later"), true)}</div>
    <div class="ctx-form">
      <label class="field"><span>${__("IP address or name")}</span><span class="sv-addr"><input type="text" class="mono" data-sv-in="host" value="${esc(f.host)}" placeholder="192.168.1.50" spellcheck="false" ${off}>
        <input type="text" class="mono" inputmode="numeric" data-sv-in="port" value="${esc(f.port)}" placeholder="22" aria-label="${__("Port")}" title="${__("Port")}" ${off}></span></label>
      <label class="field"><span>${__("User name")}</span><input type="text" class="mono" data-sv-in="user" value="${esc(f.user)}" placeholder="${"ubuntu"}" spellcheck="false" autocapitalize="off" ${off}></label>
      <label class="field"><span>${__("Password")}</span><input type="password" data-sv-in="password" value="${esc(f.password)}" placeholder="${__("empty, if the server has your SSH key")}" autocomplete="off" ${off}></label>
      <label class="field"><span>${__("Name in Rıhtım")}</span><input type="text" data-sv-in="name" value="${esc(f.name)}" placeholder="${__("optional")}" ${off}></label>
    </div>
    <p class="small dim sv-say">${__("The password is not kept. Nothing is installed or changed on the server while it is checked.")}</p>
    ${svProblemHTML()}
    ${svFootHTML(`<button class="btn primary" type="submit" ${off}>${SV.phase === "login" ? `<span class="spinner"></span> ${__("Connecting…")}` : __("Connect and check")}</button>`)}</form>`;
}

function svTrustHTML() {
  return `<p>${__("This computer meets {0} for the first time. The password is sent only after you say that it is your server.", `<b class="mono">${esc(SV.form.host.trim())}</b>`)}</p>
    <div class="sv-print"><span class="small dim">${__("The server's fingerprint")}</span><span class="mono selectable">${esc(SV.print)}</span></div>
    <p class="small dim">${__("To be sure, compare it with what this command shows on the server:")}</p>${svCodeHTML("ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub")}
    ${svFootHTML(`<button class="btn primary" data-sv-trust>${__("It is my server, go on")}</button>`, true)}`;
}

function svCodeHTML(code) {
  return `<div class="sv-code"><pre class="mono selectable">${esc(code)}</pre><button type="button" class="icon-btn" data-sv-copy="${esc(code)}" title="${__("Copy")}" aria-label="${__("Copy")}">${IC.copy}</button></div>`;
}

function svFootHTML(go, back) {
  return `<div class="row sv-foot"><button type="button" class="btn" data-sv-close>${__("Cancel")}</button>${back ? `<button type="button" class="btn" data-sv-back>${__("Change the login")}</button>` : ""}<span class="spacer" style="flex:1"></span>${go}</div>`;
}

const SV_ICON = {
  ok: `<svg class="ic" viewBox="0 0 16 16"><path d="M3.5 8.5l3 3 6-7" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  fail: `<svg class="ic" viewBox="0 0 16 16"><path d="M4.5 4.5l7 7M11.5 4.5l-7 7" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/></svg>`,
  warn: `<svg class="ic" viewBox="0 0 16 16"><path d="M8 3.5v5.5M8 12v.1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/></svg>`,
};

function svRowHTML(id) {
  const now = !SV.checks[id] && SV_ORDER.find((x) => !SV.checks[x]) === id && SV.phase === "checks";
  const k = SV.checks[id] || { id, state: now ? "now" : "later" };
  const more = k.state === "fail" || k.state === "warn", open = more && SV.shown === id;
  const say = { ok: __("ok"), fail: __("missing"), warn: __("attention"), wait: __("waits"), now: __("checking"), later: __("waits") }[k.state];
  const line = `<span class="sv-mark" role="img" aria-label="${say}">${now ? `<span class="spinner"></span>` : SV_ICON[k.state] || ""}</span>
    <span class="sv-name">${svTitle(id)}</span><span class="sv-found small ${id === "folder" ? "mono" : ""}">${esc(svFound(k))}</span>`;
  if (!more) return `<li class="sv-row ${k.state}" data-sv-check="${id}"><div class="sv-line">${line}</div></li>`;
  const h = open ? svHowTo(k) : null;
  return `<li class="sv-row ${k.state} ${open ? "open" : ""}" data-sv-check="${id}"><button type="button" class="sv-line" data-sv-row="${id}" aria-expanded="${open}">${line}<span class="sv-how small">${open ? __("Close") : __("What to do")}</span></button>
    ${open ? `<div class="sv-help"><p>${h.text}</p>${(h.code || []).map(svCodeHTML).join("")}${h.after ? `<p>${h.after}</p>` : ""}${(h.code2 || []).map(svCodeHTML).join("")}
      ${h.fix ? `<button type="button" class="btn primary" data-sv-key ${SV.busy ? "disabled" : ""}>${SV.busy === "key" ? `<span class="spinner"></span> ${__("Setting it up…")}` : __("Set it up for me")}</button>` : ""}
      ${h.link ? `<p><button type="button" class="link small" data-sv-link="${h.link[0]}">${h.link[1]}</button></p>` : ""}
      ${k.detail && k.why !== "elsewhere" ? `<details class="small"><summary>${__("What the server said")}</summary><span class="mono selectable">${esc(k.detail)}</span></details>` : ""}</div>` : ""}</li>`;
}

function svChecksHTML() {
  const f = SV.form, r = SV.report, bad = SV_ORDER.filter((id) => ["fail", "wait"].includes((SV.checks[id] || {}).state)).length;
  const good = SV_ORDER.filter((id) => ["ok", "warn"].includes((SV.checks[id] || {}).state)).length;
  const head = SV.phase === "checks" ? __("Checking what Rıhtım needs…") : r && r.ready ? __("The server has everything it needs.") : __("{0} of {1} are ready. Open the red ones to see what to do.", good, SV_ORDER.length);
  const commands = bad && SV_ORDER.some((id) => (SV.checks[id] || {}).state === "fail" && id !== "key" && id !== "system");
  return `<div class="sv-who"><span class="mono">${esc(f.user.trim())}@${esc(f.host.trim())}</span>${r && r.os ? `<span class="small dim">${esc(r.os)}</span>` : ""}</div>
    <p class="sv-head ${r && r.ready ? "good" : ""}" role="status">${head}</p>
    <ul class="sv-list">${SV_ORDER.map(svRowHTML).join("")}</ul>
    ${SV.phase === "done" && commands ? `<p class="small dim sv-say">${__("The commands are for the server itself. Log in there first:")} <span class="mono selectable">ssh ${f.port.trim() ? `-p ${esc(f.port.trim())} ` : ""}${esc(f.user.trim())}@${esc(f.host.trim())}</span></p>` : ""}
    ${svProblemHTML()}
    ${svFootHTML(SV.phase === "checks" ? "" : `<button type="button" class="btn ${r && r.ready ? "" : "primary"}" data-sv-again ${SV.busy ? "disabled" : ""}>${__("Check again")}</button>
      ${r && r.ready ? `<button type="button" class="btn primary" data-sv-save ${SV.busy ? "disabled" : ""}>${SV.busy === "save" ? `<span class="spinner"></span> ${__("Adding…")}` : __("Add the server")}</button>` : ""}`, SV.phase === "done")}`;
}

function svHTML() {
  const body = SV.phase === "trust" ? svTrustHTML() : SV.phase === "checks" || SV.phase === "done" ? svChecksHTML() : svFormHTML();
  return `<div class="modal sv-modal" role="dialog" aria-modal="true" aria-labelledby="sv-title"><h2 id="sv-title">${__("Add a server")}</h2>${body}</div>`;
}

function svPaint() {
  let back = document.getElementById("sv-back");
  if (!SV.open) { if (back) back.remove(); return; }
  if (!back) {
    back = document.createElement("div");
    back.id = "sv-back";
    back.className = "modal-back";
    document.body.appendChild(back);
  }
  const at = document.activeElement?.dataset || {}, top = back.querySelector(".sv-list")?.scrollTop || 0;
  back.innerHTML = svHTML();
  const list = back.querySelector(".sv-list");
  if (list) list.scrollTop = top;
  const same = at.svRow ? back.querySelector(`[data-sv-row="${at.svRow}"]`) : at.svIn ? back.querySelector(`[data-sv-in="${at.svIn}"]`) : null;
  (same || back.querySelector(SV.phase === "form" ? `[data-sv-in="${(SV.problem || {}).why === "refused" ? "password" : "host"}"]` : "[data-sv-close]"))?.focus();
}

function svOpen() {
  Object.assign(SV, { open: true, phase: "form", problem: null, checks: {}, report: null, shown: "", busy: "", trust: "", turn: SV.turn + 1 });
  svPaint();
}

function svClose() {
  SV.form.password = "";
  Object.assign(SV, { open: false, trust: "", turn: SV.turn + 1 });
  svPaint();
}

const svLogin = () => ({ name: SV.form.name.trim(), host: SV.form.host.trim(), port: Number(SV.form.port.trim()) || 0, user: SV.form.user.trim(), password: SV.form.password, trust: SV.trust });

/** Log in and check. The rows fill in as server:check events come. */
async function svCheck() {
  const f = SV.form, port = f.port.trim();
  if (!f.host.trim() || !f.user.trim() || (port && !(/^\d+$/.test(port) && +port > 0 && +port < 65536))) {
    SV.problem = { why: "", detail: !f.host.trim() || !f.user.trim() ? __("Enter the address and the user name.") : __("The port is a number from 1 to 65535.") };
    return svPaint();
  }
  const mine = ++SV.turn;
  Object.assign(SV, { problem: null, checks: {}, report: null, shown: "", phase: SV.phase === "done" ? "checks" : "login" });
  svPaint();
  let a;
  try { a = await api().CheckServer(svLogin()); } catch (e) { a = { why: "error", detail: String(e) }; }
  if (mine !== SV.turn) return;
  if (a.why === "newhost") Object.assign(SV, { phase: "trust", print: a.fingerprint });
  else if (a.why) Object.assign(SV, { phase: "form", problem: a });
  else Object.assign(SV, { phase: "done", report: a.report, checks: Object.fromEntries(a.report.checks.map((k) => [k.id, k])) });
  svPaint();
}

async function svKey() {
  const mine = SV.turn;
  Object.assign(SV, { busy: "key", problem: null });
  svPaint();
  let a;
  try { a = await api().AllowServerKey(svLogin()); } catch (e) { a = { why: "error", detail: String(e) }; }
  SV.busy = "";
  if (mine !== SV.turn) return;
  if (a && a.why) { SV.problem = a; return svPaint(); }
  return svCheck();
}

async function svSave() {
  const mine = SV.turn;
  Object.assign(SV, { busy: "save", problem: null });
  svPaint();
  try {
    const saved = await api().SaveServer(svLogin());
    SV.busy = "";
    if (mine === SV.turn) svClose();
    await ctxLoad();
    toast(__("Server added"), __("{0} is among the Docker environments now.", saved.name));
  } catch (e) {
    SV.busy = "";
    if (mine !== SV.turn) return;
    SV.problem = { why: "error", detail: String(e) };
    svPaint();
  }
}

document.addEventListener("input", (ev) => {
  const k = ev.target.dataset && ev.target.dataset.svIn;
  if (k) SV.form[k] = ev.target.value;
});

document.addEventListener("submit", (ev) => {
  if (ev.target.id !== "sv-form") return;
  ev.preventDefault();
  svCheck();
});

document.addEventListener("click", (ev) => {
  const el = ev.target.closest("[data-sv-open],[data-sv-close],[data-sv-back],[data-sv-trust],[data-sv-again],[data-sv-save],[data-sv-key],[data-sv-row],[data-sv-copy],[data-sv-link]");
  if (!el || el.disabled) return;
  const d = { ...el.dataset };
  if (d.svOpen !== undefined) { CTX.open = false; paintContextSwitcher(); return svOpen(); }
  if (d.svClose !== undefined) return svClose();
  if (d.svBack !== undefined) { Object.assign(SV, { phase: "form", problem: null, turn: SV.turn + 1 }); return svPaint(); }
  if (d.svTrust !== undefined) { SV.trust = SV.print; SV.phase = "form"; return svCheck(); }
  if (d.svAgain !== undefined) return svCheck();
  if (d.svSave !== undefined) return svSave();
  if (d.svKey !== undefined) return svKey();
  if (d.svRow) { SV.shown = SV.shown === d.svRow ? "" : d.svRow; return svPaint(); }
  if (d.svCopy) return navigator.clipboard.writeText(d.svCopy).then(() => toast(__("Copied")), () => {});
  if (d.svLink) return window.runtime.BrowserOpenURL(d.svLink);
});

document.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape" && SV.open) svClose();
});

if (window.runtime) {
  window.runtime.EventsOn("server:login", () => {
    if (!SV.open || SV.phase !== "login") return;
    SV.phase = "checks";
    svPaint();
  });
  window.runtime.EventsOn("server:check", (k) => {
    if (!SV.open || SV.phase !== "checks") return;
    SV.checks[k.id] = k;
    svPaint();
  });
}
