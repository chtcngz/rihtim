// Making things in the Docker screens: a container run from an image, a volume, a network, a new name
// for an image and its push, and the menus those are picked from. The forms are one small dialog
// (dkForm). Uses docker.js's dk and app.js's helpers; its own buttons carry data-mk-*.
"use strict";

// --- a form in a dialog -------------------------------------------------------------------------------

// dkForm asks for fields and gives their values to submit, which does the work; what it throws is
// shown in the dialog, which stays open with what was typed. A field is
//   {key, label, kind, value, placeholder, hint, options, rows, more}
// kind: text (default), password, number, area (its lines, blank ones left out), check, select, html.
// more: folded under "More options".
function dkForm({ title, intro, fields, ok, submit, wide }) {
  const old = $("#mk-modal");
  if (old) old.remove();
  const back = document.createElement("div");
  back.id = "mk-modal";
  back.className = "modal-back";
  const more = fields.filter((f) => f.more);
  back.innerHTML = `<form class="modal mk-modal ${wide ? "wide" : ""}" role="dialog" aria-modal="true" autocomplete="off">
    <h2>${esc(title)}</h2>
    ${intro ? `<p class="dim small mk-intro">${intro}</p>` : ""}
    <div class="mk-fields">${fields.filter((f) => !f.more).map(dkFieldHTML).join("")}
    ${more.length ? `<details class="mk-more"><summary>${__("More options")}</summary>${more.map(dkFieldHTML).join("")}</details>` : ""}</div>
    <div class="note error hidden" id="mk-error"></div>
    <div class="row mk-actions"><button type="button" class="btn" data-mk-cancel>${__("Cancel")}</button><span class="spacer" style="flex:1"></span>
      <button type="submit" class="btn primary" id="mk-ok">${esc(ok)}</button></div>
  </form>`;
  document.body.appendChild(back);
  const form = back.querySelector("form"), button = back.querySelector("#mk-ok"), note = back.querySelector("#mk-error");
  let busy = false;
  const close = () => { back.remove(); document.removeEventListener("keydown", onKey, true); };
  const onKey = (ev) => {
    if (ev.key !== "Escape" || !back.isConnected || (typeof confirmOpen !== "undefined" && confirmOpen)) return;
    ev.preventDefault(); ev.stopPropagation();
    if (!busy) close();
  };
  document.addEventListener("keydown", onKey, true);
  back.addEventListener("click", (ev) => { if (!busy && ev.target.closest("[data-mk-cancel]")) close(); });
  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    if (busy) return;
    busy = true;
    button.disabled = true;
    button.innerHTML = `<span class="spinner"></span>${esc(ok)}`;
    note.classList.add("hidden");
    try {
      await submit(dkFormValues(form, fields));
      close();
    } catch (e) {
      note.textContent = String((e && e.message) || e);
      note.classList.remove("hidden");
      note.scrollIntoView({ block: "nearest" });
    }
    busy = false;
    button.disabled = false;
    button.textContent = ok;
  });
  const first = form.querySelector("input:not([type=checkbox]), select, textarea");
  if (first) first.focus();
  return { el: back, close };
}

function dkFieldHTML(f) {
  const id = `mk-f-${f.key}`, v = f.value === undefined || f.value === null ? "" : f.value;
  const attrs = `id="${id}" name="${f.key}" placeholder="${esc(f.placeholder || "")}" spellcheck="false"`;
  if (f.kind === "html") return f.html;
  if (f.kind === "check") return `<div class="field"><span></span><div><label class="check"><input type="checkbox" id="${id}" name="${f.key}" ${v ? "checked" : ""}> ${esc(f.label)}</label>${f.hint ? `<div class="small dim">${f.hint}</div>` : ""}</div></div>`;
  let input;
  if (f.kind === "area") input = `<textarea class="mono" ${attrs} rows="${f.rows || 2}">${esc(Array.isArray(v) ? v.join("\n") : v)}</textarea>`;
  else if (f.kind === "select") input = `<select id="${id}" name="${f.key}">${f.options.map(([k, t]) => `<option value="${esc(k)}" ${k === v ? "selected" : ""}>${esc(t)}</option>`).join("")}</select>`;
  else input = `<input type="${f.kind === "password" ? "password" : f.kind === "number" ? "number" : "text"}" ${f.kind === "number" ? `min="0" step="${f.step || 1}"` : ""} ${attrs} value="${esc(v)}">`;
  return `<div class="field"><label for="${id}">${esc(f.label)}</label><div>${input}${f.hint ? `<div class="small dim">${f.hint}</div>` : ""}</div></div>`;
}

const dkLines = (text) => String(text || "").split(/\r?\n/).map((l) => l.trim()).filter(Boolean);

function dkFormValues(form, fields) {
  const out = {};
  for (const f of fields) {
    if (f.kind === "html") continue;
    const el = form.elements[f.key];
    out[f.key] = f.kind === "check" ? el.checked : f.kind === "area" ? dkLines(el.value)
      : f.kind === "number" ? Number(el.value) || 0 : f.kind === "password" ? el.value : el.value.trim();
  }
  return out;
}

// --- a menu at a button ----------------------------------------------------------------------------------

// dkMenu opens html (pop-items) under a button; any click, Escape or scroll closes it. The items' own
// handlers run by their data- attributes, as any button's.
// at: {x, y} of a right click, else under the button.
function dkMenu(button, html, at) {
  const old = $("#mk-menu");
  if (old) {
    const same = old._owner === button;
    old._close();
    if (same) return;
  }
  const el = document.createElement("div");
  el.id = "mk-menu";
  el.className = "pop-menu fixed-pop";
  el.setAttribute("role", "menu");
  el.innerHTML = html;
  document.body.appendChild(el);
  const r = at ? { left: at.x, right: at.x, top: at.y, bottom: at.y } : button.getBoundingClientRect(), p = el.getBoundingClientRect();
  el.style.left = `${Math.max(8, Math.min(at ? at.x : r.right - p.width, window.innerWidth - p.width - 8))}px`;
  el.style.top = `${r.bottom + 4 + p.height > window.innerHeight - 8 ? Math.max(8, r.top - p.height - 4) : r.bottom + 4}px`;
  const onKey = (ev) => { if (ev.key === "Escape") { ev.stopPropagation(); close(); button.focus(); } };
  // Only what the button itself scrolls away with closes it: a filter that loses the caret scrolls back as well.
  const around = new Set();
  for (let n = button; n; n = n.parentNode) around.add(n);
  const onScroll = (ev) => { if (around.has(ev.target)) close(); };
  const onClick = (ev) => {
    if (button.contains(ev.target)) return; // its own handler closes the menu
    // After the item's own handler, which looks for it in the page.
    setTimeout(close, 0);
  };
  function close() {
    el.remove();
    document.removeEventListener("keydown", onKey, true);
    document.removeEventListener("scroll", onScroll, true);
    document.removeEventListener("click", onClick, true);
  }
  el._owner = button;
  el._close = close;
  document.addEventListener("keydown", onKey, true);
  document.addEventListener("scroll", onScroll, true);
  document.addEventListener("click", onClick, true);
}

const dkItem = (attrs, icon, text, opts = {}) =>
  `<button class="pop-item compact ${opts.danger ? "danger" : ""}" role="menuitem" ${attrs} ${opts.off ? `disabled title="${esc(opts.off)}"` : ""}><span class="pt">${icon}${text}</span>${opts.sub ? `<span class="ps">${opts.sub}</span>` : ""}</button>`;

// What can be done with a container, beyond its row's own buttons.
function containerMenuHTML(c) {
  const on = c.state === "running", paused = c.state === "paused";
  const id = `data-id="${esc(c.id)}" data-name="${esc(c.name)}"`;
  const off = on ? "" : __("It does not run");
  return [
    dkItem(`data-dk-act="restart" ${id}`, IC.restart, __("Restart")),
    paused ? dkItem(`data-dk-act="unpause" ${id}`, IC.play, __("Resume")) : dkItem(`data-dk-act="pause" ${id}`, IC.pause, __("Pause"), { off }),
    dkItem(`data-dk-act="kill" ${id}`, IC.power, __("Kill"), { off: on || paused ? "" : __("It does not run") }),
    `<div class="pop-sep"></div>`,
    dkItem(`data-dk-files="${esc(c.id)}" data-name="${esc(c.service || c.name)}"`, IC.folder, __("Files")),
    dkItem(`data-in-top="${esc(c.id)}" data-name="${esc(c.name)}"`, IC.cpu, __("Processes"), { off }),
    dkItem(`data-in-changes="${esc(c.id)}" data-name="${esc(c.name)}"`, IC.diff, __("Changed files")),
    dkItem(`data-in-debug="${esc(c.id)}" data-name="${esc(c.service || c.name)}"`, IC.terminal, __("Debug shell"), { off }),
    dkItem(`data-mk-connect-from="${esc(c.id)}" data-name="${esc(c.name)}"`, IC.link, __("Connect to a network…")),
    dkItem(`data-dk-inspect="container" ${id}`, IC.json, __("Inspect")),
    `<div class="pop-sep"></div>`,
    dkItem(`data-dk-act="remove" ${id}`, IC.trash, __("Remove…"), { danger: true }),
  ].join("");
}

function imageMenuHTML(ref, dangling, id, name) {
  const r = esc(ref);
  return [
    dkItem(`data-mk-run="${r}"`, IC.play, __("Run…")),
    dkItem(`data-mk-debug="${r}"`, IC.terminal, __("Open a terminal in it (debug)"), { sub: __("Its program is not started: the container only waits") }),
    dkItem(`data-in-layers="${r}"`, IC.layers, __("Layers")),
    dkItem(`data-mk-tag="${r}"`, IC.tag, __("Give it another name…")),
    dkItem(`data-mk-push="${r}"`, IC.upload, __("Push…"), { off: dangling ? __("It has no name: give it one first") : "" }),
    dkItem(`data-mk-save="${r}"`, IC.download, __("Save to a file…")),
    dkItem(`data-dk-inspect="image" data-id="${esc(id)}" data-name="${esc(name)}"`, IC.json, __("Inspect")),
  ].join("");
}

function volumeMenuHTML(name) {
  const n = esc(name);
  return dkItem(`data-bk-restore="${n}"`, IC.restore, __("Restore from a backup…"))
    + dkItem(`data-dk-inspect="volume" data-id="${n}" data-name="${n}"`, IC.json, __("Inspect"));
}

// What a tab's toolbar keeps behind its ⋯: what is seldom done, and what removes many at once, each
// with what it does. Always the last button, so the one that makes something stays where it is.
function toolsMenuHTML(tab) {
  const prune = (kind, text, sub, danger = true) => dkItem(`data-dk-prune="${kind}"`, IC.trash, text, { danger, sub });
  const sep = `<div class="pop-sep"></div>`;
  return {
    containers: () => prune("containers", __("Remove stopped"), __("Remove every stopped container")),
    images: () => dkItem("data-mk-load", IC.upload, __("Load…"), { sub: __("Load the images of an archive (docker save)") }) + sep
      + prune("images", __("Remove dangling"), __("Untagged layers left behind by builds and pulls"), false)
      + prune("images-all", __("Remove unused…"), __("Pick among the images no container uses")),
    volumes: () => dkItem("data-bk-open", IC.clock, __("Backup schedules…"), { sub: __("Configure automated local or S3 volume backups") }) + sep
      + prune("volumes", __("Remove unused"), __("Every volume no container uses: its data is lost")),
    networks: () => prune("networks", __("Remove unused"), __("Every network no container uses")),
    builds: () => prune("build-cache", __("Clear the build cache"), __("The next builds start from scratch and take longer.")),
  }[tab]();
}

// --- the forms ---------------------------------------------------------------------------------------------

// The port a container's own is offered on: the same, unless a container has it already (Docker picks
// one then).
function offeredPort(inside) {
  const [port, proto] = String(inside).split("/");
  const tail = proto && proto !== "tcp" ? `/${proto}` : "";
  const taken = (dk.containers || []).some((c) => c.state === "running" && (c.ports || []).some((p) => String(p.public) === port));
  return taken ? port + tail : `${port}:${port}${tail}`;
}

// Containers run to look into an image (RunSpec.debug): what waits for its pull, by task.
const dkDebugRuns = new Map();

// runDebug starts a container of the image that only waits, and opens a terminal in it.
async function runDebug(spec) {
  const base = spec.image.replace(/@.*$/, "").replace(/:[^:/]*$/, "").split("/").pop().replace(/[^A-Za-z0-9_.-]/g, "") || "image";
  const name = spec.name || `debug-${base}-${Math.random().toString(16).slice(2, 8)}`;
  const res = await api().DockerRun({ ...spec, name, debug: true });
  if (res.task) {
    dkDebugRuns.set(res.task, { name, image: spec.image });
    toast(__("Pulling {0}", spec.image), __("Its terminal opens once it is here. Activity shows its progress."));
    return;
  }
  await openDebugRun(res.id, name, spec.image);
}

async function openDebugRun(container, name, image) {
  if (dk.modal) closeModalDk();
  await dkPoll();
  // After a pull only its name is known; the terminal shows the id.
  const made = (dk.containers || []).find((c) => c.name === container);
  if (made) container = made.id;
  let own = "";
  try {
    const d = await api().DockerImageDefaults(image);
    own = [...d.entrypoint, ...d.command].join(" ");
  } catch (e) { /* the terminal without it */ }
  // Shown, never sent to the shell; control characters of an image are not the terminal's.
  own = own.replace(/[\x00-\x1f\x7f-\x9f]+/g, " ").slice(0, 500);
  return openTerminal(container, name, `\x1b[2m${__("The image's program was not started.")}${own ? " " + __("It is: {0}", own) : ""}\r\n${__("Remove this container from the list when you are done.")}\x1b[0m\r\n`);
}

async function openRun(image) {
  let d = null;
  // Not here yet: it is pulled when it is run, and only then known.
  if (image) { try { d = await api().DockerImageDefaults(image); } catch (e) { /* the form without them */ } }
  if (!dk.networks) await dkLoadNetworks();
  const nets = (dk.networks || []).filter((n) => !["host", "none", "bridge"].includes(n.name)).map((n) => [n.name, n.name]);
  dkForm({
    title: __("Run a container"), ok: __("Run"), wide: true,
    intro: image && !d ? __("The image is not here: it is pulled first, and Activity shows its progress.") : "",
    fields: [
      { key: "image", label: __("Image"), value: image || "", placeholder: "nginx:1.27" },
      { key: "name", label: __("Name"), placeholder: __("empty: Docker makes one up") },
      { key: "ports", label: __("Ports"), kind: "area", value: d ? d.ports.map(offeredPort) : "", placeholder: "8080:80\n127.0.0.1:5432:5432", hint: __("One a line: this computer's port : the container's. The container's alone: Docker picks the other.") },
      { key: "env", label: __("Variables"), kind: "area", rows: 3, placeholder: "POSTGRES_PASSWORD=secret", hint: __("One a line, NAME=value.") },
      { key: "mounts", label: __("Mounts"), kind: "area", placeholder: "data:/var/lib/data\nC:\\site:/usr/share/nginx/html:ro",
        hint: d && d.volumes.length ? __("A volume's name or a folder : the path in the container. The image keeps its data in {0}.", `<span class="mono">${esc(d.volumes.join(", "))}</span>`) : __("A volume's name or a folder : the path in the container.") },
      { key: "network", label: __("Network"), kind: "select", value: "", options: [["", __("Docker's default")], ...nets, ["host", "host"], ["none", __("none")]] },
      { key: "restart", label: __("Restart"), kind: "select", value: "no", options: [["no", __("never by itself")], ["unless-stopped", __("unless it is stopped")], ["always", __("always")], ["on-failure", __("when it fails")]] },
      { key: "command", label: __("Command"), more: true, placeholder: d ? d.command.join(" ") : "", hint: __("Empty: the image's own.") },
      { key: "entrypoint", label: __("Entrypoint"), more: true, placeholder: d ? d.entrypoint.join(" ") : "" },
      { key: "user", label: __("User"), more: true, placeholder: d ? d.user : "" },
      { key: "workDir", label: __("Working dir"), more: true, placeholder: d ? d.workDir : "" },
      { key: "memoryMB", label: __("Memory limit (MB)"), more: true, kind: "number", placeholder: __("no limit") },
      { key: "cpus", label: __("CPU limit"), more: true, kind: "number", step: "any", placeholder: __("no limit") },
      { key: "tty", label: __("Keep a terminal open (-it)"), more: true, kind: "check", hint: __("For an image whose command is a shell: it would end at once otherwise.") },
      { key: "debug", label: __("Only wait, and open a terminal (debug)"), kind: "check", hint: __("The image's program is not started. Works for images with no shell or sleep too.") },
      { key: "autoRemove", label: __("Remove it when it stops"), more: true, kind: "check" },
      { key: "privileged", label: __("Privileged"), more: true, kind: "check", hint: __("Full access to the engine's computer: only for an image you trust.") },
    ],
    submit: async (v) => {
      if (v.debug) return runDebug(v);
      const res = await api().DockerRun(v);
      if (res.task) return toast(__("Pulling {0}", v.image), __("The container runs once it is here. Activity shows its progress."));
      toast(__("{0} runs", v.name || v.image), (res.warnings || []).join("\n"));
      if (dk.modal) closeModalDk();
      dk.tab = "containers"; dk.filters.containers = ""; dk.show.containers = "all";
      state.view = "docker";
      render();
    },
  });
}

function openNewVolume() {
  dkForm({
    title: __("New volume"), ok: __("Create"),
    intro: __("An empty volume. Containers mount it by its name."),
    fields: [{ key: "name", label: __("Name"), placeholder: "app-data" }],
    submit: async (v) => { await api().DockerCreateVolume(v.name); toast(__("Volume created"), v.name); dk.df = null; dkLoadObjects(); },
  });
}

function openNewNetwork() {
  dkForm({
    title: __("New network"), ok: __("Create"),
    intro: __("Containers on it reach each other by their names."),
    fields: [
      { key: "name", label: __("Name"), placeholder: "shared" },
      { key: "driver", label: __("Driver"), kind: "select", value: "bridge", options: [["bridge", "bridge"], ["overlay", "overlay"], ["macvlan", "macvlan"], ["ipvlan", "ipvlan"]], more: true },
      { key: "subnet", label: __("Subnet"), placeholder: "172.30.0.0/16", hint: __("Empty: Docker picks one."), more: true },
      { key: "gateway", label: __("Gateway"), placeholder: "172.30.0.1", more: true },
      { key: "internal", label: __("No way out to the internet"), kind: "check", more: true },
      { key: "attachable", label: __("Attachable (overlay)"), kind: "check", more: true },
      { key: "ipv6", label: __("IPv6 too"), kind: "check", more: true },
    ],
    submit: async (v) => { await api().DockerCreateNetwork(v); toast(__("Network created"), v.name); return dkLoadNetworks(); },
  });
}

// Connecting, from the network's side ({network}) or the container's ({container, name}).
async function openConnect({ network, container, name }) {
  if (!dk.networks) await dkLoadNetworks();
  const byName = (a, b) => a[1].localeCompare(b[1]);
  let field;
  if (network) {
    const list = (dk.containers || []).filter((c) => !(c.networks || []).includes(network)).map((c) => [c.id, c.name]).sort(byName);
    if (!list.length) return toast(__("Nothing to connect"), __("Every container is on {0} already.", network));
    field = { key: "container", label: __("Container"), kind: "select", options: list, value: list[0][0] };
  } else {
    const c = (dk.containers || []).find((x) => x.id === container);
    const list = (dk.networks || []).filter((n) => !["host", "none"].includes(n.name) && !((c && c.networks) || []).includes(n.name)).map((n) => [n.name, n.name]).sort(byName);
    if (!list.length) return toast(__("Nothing to connect"), __("{0} is on every network already.", name));
    field = { key: "network", label: __("Network"), kind: "select", options: list, value: list[0][0] };
  }
  dkForm({
    title: network ? __("Connect a container to {0}", network) : __("Connect {0} to a network", name), ok: __("Connect"),
    fields: [field, { key: "aliases", label: __("Names there"), placeholder: "db, database", hint: __("Other names it answers to on the network, with commas between them. Its own name always works.") }],
    submit: async (v) => {
      await api().DockerConnectNetwork(network || v.network, container || v.container, v.aliases.split(",").map((a) => a.trim()).filter(Boolean));
      toast(__("Connected"), network || v.network);
      return dkAfterNetwork();
    },
  });
}

async function dkAfterNetwork() {
  await dkPoll();
  // The details dialog repaints when what it shows changes; its networks did.
  const host = $("#dk-modal");
  if (host) delete host.dataset.sig;
  if (dk.detail || (typeof EN === "object" && EN.detail)) loadDetail();
}

async function disconnectNetwork(network, container, name) {
  if (!(await askConfirm(__("Disconnect {0} from {1}?", name, network), __("The other containers there no longer reach it. A compose service is connected again when it is recreated."), { ok: __("Disconnect"), danger: true }))) return;
  if (await dkAction("DockerDisconnectNetwork", network, container)) { toast(__("Disconnected"), network); return dkAfterNetwork(); }
}

// The containers on a network, to be taken off it.
function networkMenuHTML(n) {
  const name = n.name, inspect = dkItem(`data-dk-inspect="network" data-id="${esc(n.id)}" data-name="${esc(name)}"`, IC.json, __("Inspect"));
  if (name === "host" || name === "none") return inspect; // no container joins or leaves these
  const users = (dk.containers || []).filter((c) => (c.networks || []).includes(name));
  return dkItem(`data-mk-connect-to="${esc(name)}"`, IC.link, __("Connect a container…"))
    + inspect
    + (users.length ? `<div class="pop-sep"></div>` : "")
    + users.map((c) => dkItem(`data-mk-disconnect="${esc(name)}" data-id="${esc(c.id)}" data-name="${esc(c.name)}"`, IC.unlink, __("Disconnect {0}", esc(c.name)))).join("");
}

function openTag(ref) {
  dkForm({
    title: __("Another name for {0}", ref.startsWith("sha256:") ? shortId(ref) : ref), ok: __("Add the name"),
    intro: __("The image itself is one: the new name points to it too. To push it to a registry, begin the name with the registry's address."),
    fields: [{ key: "ref", label: __("New name"), value: ref.startsWith("sha256:") ? "" : ref, placeholder: "nexus.example.com:8082/team/app:1.0" }],
    submit: async (v) => { await api().DockerTagImage(ref, v.ref); toast(__("Name added"), v.ref); dkLoadObjects(); },
  });
}

// The image's name at another registry: its own path, the registry before it.
function refAt(host, ref) {
  const i = ref.indexOf("/"), first = i < 0 ? "" : ref.slice(0, i);
  const path = first && (/[.:]/.test(first) || first === "localhost") ? ref.slice(i + 1) : ref;
  return host === "docker.io" ? path : `${host}/${path}`;
}

async function openPush(ref) {
  let regs = [];
  try { regs = (await api().DockerRegistries()) || []; } catch (e) { /* the name can be typed */ }
  dkForm({
    title: __("Push {0}", ref), ok: __("Push"),
    fields: [
      { key: "ref", label: __("Push as"), value: ref, hint: __("The part before the first / is the registry; without one it goes to Docker Hub, where the name begins with your user name.") },
      { kind: "html", key: "regs", html: `<div class="field"><span>${__("Signed in to")}</span><div class="mk-chips">${regs.length ? regs.map((r) => `<button type="button" class="chip" data-mk-at="${esc(refAt(r.hub && r.user ? "docker.io" : r.host, r.hub && r.user && !ref.replace(/^[^/]*[.:][^/]*\//, "").includes("/") ? `${r.user}/${ref.replace(/^[^/]*[.:][^/]*\//, "")}` : ref))}">${esc(r.hub ? "Docker Hub" : r.host)}</button>`).join("") : `<span class="small dim">${__("no registry: sign in in the Search tab")}</span>`}</div></div>` },
    ],
    submit: async (v) => {
      if (v.ref !== ref) await api().DockerTagImage(ref, v.ref);
      await api().DockerPush(v.ref);
      toast(__("Pushing {0}", v.ref), __("Activity shows its progress."));
    },
  });
}

document.addEventListener("click", async (ev) => {
  const el = ev.target.closest("[data-dk-more],[data-mk-run],[data-mk-debug],[data-mk-image-menu],[data-mk-network-menu],[data-mk-volume-menu],[data-mk-tools],[data-mk-volume],[data-mk-network],[data-mk-connect-to],[data-mk-connect-from],[data-mk-disconnect],[data-mk-tag],[data-mk-push],[data-mk-at],[data-mk-save],[data-mk-load]");
  if (!el || el.disabled) return;
  const d = { ...el.dataset };
  if (d.dkMore) {
    const c = (dk.containers || []).find((x) => x.id === d.dkMore);
    return c && dkMenu(el, containerMenuHTML(c));
  }
  if (d.mkImageMenu) return dkMenu(el, imageMenuHTML(d.mkImageMenu, d.dangling === "1", d.id, d.name));
  if (d.mkNetworkMenu) {
    const n = (dk.networks || []).find((x) => x.id === d.mkNetworkMenu);
    return n && dkMenu(el, networkMenuHTML(n));
  }
  if (d.mkVolumeMenu) return dkMenu(el, volumeMenuHTML(d.mkVolumeMenu));
  if (d.mkTools) return dkMenu(el, toolsMenuHTML(d.mkTools));
  if (d.mkRun !== undefined) return openRun(d.mkRun);
  if (d.mkDebug) {
    try { await runDebug({ image: d.mkDebug }); }
    catch (e) { toast(__("The terminal could not be opened"), String(e), "error"); }
    return;
  }
  if (d.mkVolume !== undefined) return openNewVolume();
  if (d.mkNetwork !== undefined) return openNewNetwork();
  if (d.mkConnectTo) return openConnect({ network: d.mkConnectTo });
  if (d.mkConnectFrom) return openConnect({ container: d.mkConnectFrom, name: d.name });
  if (d.mkDisconnect) return disconnectNetwork(d.mkDisconnect, d.id, d.name);
  if (d.mkTag) return openTag(d.mkTag);
  if (d.mkPush) return openPush(d.mkPush);
  if (d.mkAt) { const i = $("#mk-f-ref"); i.value = d.mkAt; i.focus(); return; }
  if (d.mkSave || d.mkLoad !== undefined) {
    try {
      const id = d.mkSave ? await api().DockerSaveImage(d.mkSave) : await api().DockerLoadImages();
      if (id) toast(d.mkSave ? __("Saving {0}", d.mkSave) : __("Loading the images"), __("Activity shows its progress."));
    } catch (e) { toast(d.mkSave ? __("Not saved") : __("Not loaded"), String(e), "error"); }
  }
});

// What a task changed is read again: images loaded, a container run after its pull.
window.addEventListener("DOMContentLoaded", () => {
  window.runtime.EventsOn("task:done", (t) => {
    if (!t || !/^(Load|Run) /.test(t.title)) return;
    const debug = dkDebugRuns.get(t.id);
    dkDebugRuns.delete(t.id);
    if (debug && !t.error) openDebugRun(debug.name, debug.name, debug.image);
    if (dk.objects) dkLoadObjects();
    dkPoll();
  });
});
