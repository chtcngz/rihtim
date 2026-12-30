// Add a server (server.go): another computer that workspaces run on. Its kind, address, user name and
// password are asked for; then Rıhtım goes through what it needs there, one by one. What is missing opens
// to how it is done. The password is in this window's memory only, until the dialog closes.
// Uses app.js's and contexts.js's helpers.
"use strict";

const SV_ORDER = ["system", "docker", "engine", "access", "images", "folder", "disk", "ports", "key"];

const SV = {
  open: false,
  form: { kind: "linux", host: "", port: "", user: "", password: "", name: "" },
  phase: "form",  // form, login, trust, checks, done
  trust: "",      // the fingerprint said yes to
  print: "",      // the one asked about
  changed: false, // another one was known at this address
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
  images: __("Reaching Docker Hub for images"),
  folder: __("Folder for the workspaces"),
  disk: __("Free disk space"),
  ports: __("Opening the server's ports on this computer"),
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
    case "docker/podman": return { ...install, text: __("The docker command on the server is Podman's. Rıhtım needs Docker itself. Remove the package podman-docker, then install Docker:"), code: ["sudo apt-get remove -y podman-docker", "curl -fsSL https://get.docker.com | sudo sh"] };
    case "docker/snap": return { text: __("Docker comes from a snap package here. It works, but it sees only the files in home folders and restarts by itself when the snap is updated. Docker's own package is the safer choice. Its containers and volumes do not move by themselves, so change it only if there is nothing to keep:"), code: ["sudo snap remove docker\ncurl -fsSL https://get.docker.com | sudo sh"] };
    case "engine/snap": return { text: __("Docker is installed from a snap package but does not answer. Start it:"), code: ["sudo snap start --enable docker"], after: __("If it still does not start, this shows why:"), code2: ["sudo snap logs docker -n=50"] };
    case "engine/old": return { text: __("Docker {0} is old: today's docker command speaks to version {1} and newer. You can go on, and it works if the docker command on this computer is old too. Where Docker came from Docker's own packages, this updates it (containers restart):", esc(k.found), esc(k.needs)), code: ["sudo apt-get update && sudo apt-get install -y --only-upgrade docker-ce docker-ce-cli containerd.io"] };
    case "engine/linger": return { text: __("Docker runs as this user only (rootless), and stops when the user's last login ends. This keeps it running:"), code: [`sudo loginctl enable-linger ${svShell(user)}`] };
    case "access/rootless": return { text: __("This user has a Docker of its own (rootless), but the docker command asks another one. Point it there:"), code: ["docker context use rootless"], after: __("If there is no such context, make it first:"), code2: [`docker context create rootless --docker "host=unix://$XDG_RUNTIME_DIR/docker.sock"`] };
    case "access/snapgroup": return { text: __("The user {0} may not use Docker yet. With the snap package the group has to be made first, and Docker started again:", `<b>${esc(user)}</b>`), code: [`sudo addgroup --system docker\nsudo usermod -aG docker ${svShell(user)}\nsudo snap disable docker && sudo snap enable docker`], after: __("It counts from the next login on; Rıhtım logs in anew when you check again. Members of this group can do everything on that computer, as an administrator can.") };
    case "images/closed": return { text: __("The server does not reach Docker Hub. You can go on: images that are on the server, or in a registry it reaches, work. Others cannot be downloaded there. This shows what is in the way:"), code: ["curl -v https://registry-1.docker.io/v2/"], after: __("Behind a proxy, Docker needs it in its own settings:"), link: ["https://docs.docker.com/engine/daemon/proxy/", __("Docker's own instructions")] };
    case "images/untried": return { text: __("Whether the server reaches Docker Hub could not be tried: it has neither curl nor wget. You can go on. If images do not download, look at its internet connection.") };
    case "disk/full": return { text: __("Less than 1 GB is free: images cannot be unpacked and databases stop. Make room first. This shows what Docker takes, and does not delete anything:"), code: ["docker system df", "df -h"] };
    case "folder/readonly": return { text: __("The user cannot write into its home folder {0}, where the workspaces go. Give the folder to the user:", `<span class="mono">${esc(k.found)}</span>`), code: [`sudo chown ${svShell(user)} "$HOME"`] };
    case "folder/tar": return { text: __("The tar command is missing. The workspaces' files are copied with it:"), code: ["sudo apt-get update && sudo apt-get install -y tar"] };
    case "disk/": return { text: __("Less than 10 GB is free. You can go on, but images and databases fill that quickly. This shows what Docker takes, and does not delete anything:"), code: ["docker system df"] };
    case "ports/tcp": case "ports/socket": return {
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
  if (k.id === "images") return k.state === "ok" ? "" : __("optional");
  return k.found || "";
}

function svProblemHTML() {
  const p = SV.problem;
  if (!p) return "";
  const said = {
    unreachable: __("Nothing answers at this address. Check the address, that the server is on, and that this computer is in the same network or VPN. A firewall that drops connections looks the same, and so does a server that blocks this computer for a while after wrong passwords."),
    noname: __("No computer is known by this name. Check the spelling, or enter the IP address."),
    closed: __("The computer is there, but SSH does not answer on this port. Check the address and the port. If SSH is not installed on it, run this on the server itself:") + svCodeHTML("sudo apt-get update && sudo apt-get install -y openssh-server\nsudo systemctl enable --now ssh") + __("If its firewall (ufw) is on, this lets SSH through:") + svCodeHTML("sudo ufw allow OpenSSH"),
    notssh: __("Something answers at this address, but it is not an SSH server. Check the port."),
    refused: __("The server refused the login. Check the user name and the password. Ubuntu does not let root in with a password: use your own user there."),
    nopassword: __("This server takes no passwords, only SSH keys. Log in to it the way you do now and run this there; it lets this computer's key in. Then connect again, without a password:") + (p.key ? svCodeHTML(`mkdir -p ~/.ssh && chmod 700 ~/.ssh\necho '${p.key}' >> ~/.ssh/authorized_keys\nchmod 600 ~/.ssh/authorized_keys`) : ""),
    expired: __("The password of this user has to be changed before it can be used. Log in to the server once with ssh, choose a new one, and connect again with it."),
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
  const again = SV.changed;
  return `${again ? `<div class="note warn">${__("Another server answers at {0} than before. That is so when the machine was set up anew. If nobody did that, do not go on: somebody may be in between.", `<b class="mono">${esc(SV.form.host.trim())}</b>`)}</div>` : `<p>${__("This computer meets {0} for the first time. The password is sent only after you say that it is your server.", `<b class="mono">${esc(SV.form.host.trim())}</b>`)}</p>`}
    <div class="sv-print"><span class="small dim">${__("The server's fingerprint")}</span><span class="mono selectable">${esc(SV.print)}</span></div>
    <p class="small dim">${__("To be sure, compare it with this command on the server, one of its lines has to show the same:")}</p>${svCodeHTML("for k in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf $k; done")}
    ${svFootHTML(`<button class="btn primary" data-sv-trust>${again ? __("It was set up anew, go on") : __("It is my server, go on")}</button>`, true)}`;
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

function svOpen(added = null) {
  SV.added = added; // told of the server once it is saved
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
  if (a.why === "newhost" || a.why === "changedhost") Object.assign(SV, { phase: "trust", print: a.fingerprint, changed: a.why === "changedhost" });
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
    const added = SV.added;
    if (mine === SV.turn) svClose();
    if (typeof added === "function") added(saved.id);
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

// --- a new workspace's place: this computer or a server -----------------------------------------------

let SV_LIST = [];

async function loadServers() {
  try { SV_LIST = (await api().WorkspaceServers()) || []; } catch (e) { SV_LIST = []; }
}

/** The choice of where the new workspace runs. */
function runsOnHTML(imp) {
  const at = imp.opts.engine || "";
  const row = (id, text) => `<label class="radio"><input type="radio" name="imp-engine" value="${esc(id)}" ${at === id ? "checked" : ""}> <span>${text}</span></label>`;
  return `<div class="field" style="align-items:start"><span>${__("Runs on")}</span><div>
      ${row("", __("<b>This computer</b>: the Docker here"))}
      ${SV_LIST.map((s) => row(s.id, `<b>${esc(s.name)}</b> <span class="mono dim">${esc(s.host)}</span>`)).join("")}
      ${at ? `<div class="small dim" style="margin:4px 0 6px 22px">${__("The files stay here, where you edit them; Rıhtım copies what the containers need to the server and keeps it up to date. The containers and their data are on the server, and their ports open on this computer's localhost while the workspace is open.")}</div>` : ""}
      <button class="link" data-imp-server>${__("＋ Add a server…")}</button>
    </div></div>`;
}

/** Adds a server from the new workspace's screen and picks it there. */
function addServerForWorkspace(imp) {
  svOpen((id) => {
    if (!imp || imp !== state.imp) return;
    imp.opts.engine = id;
    loadServers().then(render);
  });
}
