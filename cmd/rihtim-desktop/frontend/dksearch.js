// The Docker screen's Search tab: images in Docker Hub and in other registries (Nexus, Harbor, a
// registry:2…), signed in to or not, their tags, and signing in and out. Each registry is asked apart
// and answers when it does. The account button in the screen's head, on every tab, shows the same
// logins. Uses docker.js's dk and dkmake.js's forms; its buttons carry data-sr-*.
"use strict";

const SR = {
  regs: null,     // [{host, user, hub, signedIn}]: Docker Hub, those signed in to, those added
  term: "", asked: null,
  off: {},        // host -> true: not asked
  results: {},    // host -> {loading, error, found}
  tags: {},       // ref -> {open, loading, error, list, more, pick}
  all: {},        // host -> true: all of its images are shown, not the first SR_FIRST
  seq: 0,
  at: 0,          // when regs was read
};

// A registry's images shown at first: Docker Hub's hundred would bury the others'.
const SR_FIRST = 8;

const SR_KEY = "rihtim.registries";
// The registries added by hand, not signed in to: remembered by the page.
function srAdded() {
  try { const l = JSON.parse(localStorage.getItem(SR_KEY) || "[]"); return Array.isArray(l) ? l.filter((x) => typeof x === "string") : []; } catch (e) { return []; }
}
function srRemember(list) { try { localStorage.setItem(SR_KEY, JSON.stringify([...new Set(list)])); } catch (e) { /* a nicety */ } }
// An address as it is typed, as docker names it. http:// is kept: it is how a plain one is asked for.
const srClean = (s) => s.trim().toLowerCase().replace(/^https:\/\//, "").replace(/\/+$/, "");
const srHost = (s) => s.replace(/^http:\/\//, "");

function srMerge(signed, added) {
  const hub = signed.find((r) => r.hub);
  const list = [{ host: "docker.io", user: hub ? hub.user : "", hub: true, signedIn: !!hub }];
  for (const r of signed) if (!r.hub) list.push({ host: r.host, user: r.user, hub: false, signedIn: true, address: added.find((a) => srHost(a) === r.host) || r.host });
  for (const a of added) if (!list.some((r) => r.host === srHost(a))) list.push({ host: srHost(a), user: "", hub: false, signedIn: false, address: a });
  return list;
}

async function srLoad() {
  let signed = [];
  try { signed = (await api().DockerRegistries()) || []; } catch (e) { toast(__("Could not read the registries"), String(e), "error"); }
  SR.regs = srMerge(signed, srAdded());
  SR.at = Date.now();
  paintAccount();
  paintSearch();
}

const srName = (r) => (r.hub ? "Docker Hub" : r.host);

// --- the account in the screen's head ------------------------------------------------------------------

// Read again when it is this old: docker login in a terminal changes it too, and reading asks the
// credential store, a program of its own.
const ACCOUNT_AGE = 30000;

function accountLoad() {
  paintAccount();
  if (!SR.regs || Date.now() - SR.at > ACCOUNT_AGE) return srLoad();
}

function paintAccount() {
  const slot = $("#dk-account");
  if (slot) slot.innerHTML = accountHTML();
}

// The Docker Hub user, else another registry's; the others as a count.
function accountHTML() {
  const signed = (SR.regs || []).filter((r) => r.signedIn), first = signed[0];
  const text = !SR.regs ? "…" : !first ? __("Sign in") : esc(first.user || srName(first));
  const title = first ? signed.map((r) => `${srName(r)}: ${r.user || __("signed in")}`).join("\n") : __("Sign in to Docker Hub or another registry");
  return `<button class="btn dk-account" data-sr-account aria-haspopup="menu" title="${esc(title)}" ${SR.regs ? "" : "disabled"}>${IC.user}<span class="dk-account-name">${text}</span>${signed.length > 1 ? `<span class="dim small">+${signed.length - 1}</span>` : ""}</button>`;
}

function accountMenuHTML() {
  return `${SR.regs.map((r) => {
    const host = esc(r.host);
    return `<div class="dk-account-reg"><b>${esc(srName(r))}</b><span class="small dim selectable">${r.signedIn ? esc(r.user || __("signed in")) : __("not signed in")}</span></div>
      ${dkItem(`data-sr-login="${host}"`, IC.user, r.signedIn ? __("Change account…") : __("Sign in…"))}
      ${r.signedIn ? dkItem(`data-sr-logout="${host}"`, IC.signout, __("Sign out"), { danger: true }) : ""}<div class="pop-sep"></div>`;
  }).join("")}${dkItem("data-sr-add", IC.plus, __("Add a registry…"))}`;
}

// The tab: its bar once, so that what is typed stays; the registries and the results by themselves.
function paintSearch() {
  const inner = $("#dk-inner");
  if (!inner || dk.tab !== "search") return;
  if (!$("#sr-results")) {
    inner.innerHTML = `<form class="row sr-bar" id="sr-form"><input type="search" id="sr-term" value="${esc(SR.term)}" placeholder="${__("An image's name, or a part of it…")}" spellcheck="false" autocomplete="off">
      <button class="btn primary" type="submit">${__("Search")}</button></form>
      <div class="sr-regs" id="sr-regs"></div><div id="sr-results"></div>`;
    inner._painted = null;
    const t = $("#sr-term");
    if (t) t.focus();
  }
  $("#sr-regs").innerHTML = srRegsHTML();
  $("#sr-results").innerHTML = srResultsHTML();
}

function srRegsHTML() {
  if (!SR.regs) return loadingNote(__("Reading the registries…"));
  return `${SR.regs.map((r) => `<span class="sr-reg ${SR.off[r.host] ? "off" : ""}">
      <label class="check"><input type="checkbox" data-sr-on="${esc(r.host)}" ${SR.off[r.host] ? "" : "checked"}> <b>${esc(srName(r))}</b></label>
      ${r.signedIn ? `<span class="small dim">${r.user ? esc(r.user) : __("signed in")}</span>` : ""}
      ${r.signedIn ? `<button class="link small" data-sr-logout="${esc(r.host)}">${__("Sign out")}</button>` : `<button class="link small" data-sr-login="${esc(r.host)}">${__("Sign in")}</button>`}
      ${!r.hub && !r.signedIn ? `<button class="icon-btn" data-sr-forget="${esc(r.host)}" title="${__("Take it off the list")}">×</button>` : ""}</span>`).join("")}
    <button class="btn small-btn" data-sr-add>${IC.plus}${__("Add a registry…")}</button>`;
}

function srResultsHTML() {
  if (SR.asked === null) {
    return `<div class="note">${__("Docker Hub and the registries above are searched together. A registry such as Nexus or Harbor can be added by its address, signed in to or not; an empty search lists its images.")}</div>`;
  }
  const regs = (SR.regs || []).filter((r) => SR.results[r.host]);
  if (!regs.length) return `<div class="note">${__("No registry is picked.")}</div>`;
  return regs.map((r) => {
    const res = SR.results[r.host], f = res.found;
    let body;
    if (res.loading) body = loadingNote(__("Searching…"));
    else if (res.error) body = `<div class="note error">${esc(res.error)}</div>`;
    else {
      const notes = [
        f.noList ? (f.signedIn ? __("This registry does not list its images: type an image's whole name (team/app) to find it.") : __("This registry does not list its images to a visitor: sign in, or type an image's whole name (team/app).")) : "",
        f.more ? __("There are more: type more of the name.") : "",
        (f.elsewhere || []).length ? __("This is Nexus's own address: images that match are in {0}, but docker cannot pull them from here. Add the address and port of the repository's Docker connector instead.", `<b>${esc(f.elsewhere.join(", "))}</b>`) : "",
      ].filter(Boolean).map((n) => `<div class="small dim sr-note">${n}</div>`).join("");
      body = `${notes}${f.images.length ? `<table class="grid dk-table">${(SR.all[r.host] ? f.images : f.images.slice(0, SR_FIRST)).map(srImageHTML).join("")}</table>${!SR.all[r.host] && f.images.length > SR_FIRST ? `<button class="link small" data-sr-all="${esc(r.host)}">${__("Show all {0}", f.images.length)}</button>` : ""}` : f.noList || (f.elsewhere || []).length ? "" : `<div class="dim small">${__("No image matches.")}</div>`}`;
    }
    return `<div class="card sr-card dk-flush"><h2>${esc(srName(r))}${f && !res.loading ? ` <span class="hint">${__("{0} found", f.images.length)}</span>` : ""}</h2>${body}</div>`;
  }).join("");
}

function srImageHTML(im) {
  const t = SR.tags[im.ref] || {};
  const pick = t.pick ? `:${t.pick}` : "";
  return `<tr class="${t.open ? "sr-of" : ""}"><td class="sr-name"><div class="cname mono selectable">${esc(im.name)}${pick ? `<span class="dim">${esc(pick)}</span>` : ""}${im.official ? ` <span class="tag on">${__("official")}</span>` : ""}</div>
      ${im.description ? `<div class="sub">${esc(im.description)}</div>` : ""}</td>
    <td class="small dim" style="width:70px;white-space:nowrap">${im.stars ? `★ ${im.stars}` : ""}</td>
    <td class="acts"><span class="ct-acts">
      <button class="btn small-btn" data-sr-tags="${esc(im.ref)}" aria-expanded="${!!t.open}">${__("Tags")}</button>
      <button class="btn small-btn" data-sr-pull="${esc(im.ref)}">${IC.download}${__("Pull")}</button>
      <button class="btn small-btn" data-sr-run="${esc(im.ref)}">${IC.play}${__("Run…")}</button></span></td></tr>${t.open ? `<tr class="sr-open"><td colspan="3">${srTagsHTML(im.ref, t)}</td></tr>` : ""}`;
}

function srTagsHTML(ref, t) {
  if (t.loading) return loadingNote(__("Reading the tags…"));
  if (t.error) return `<div class="note error">${esc(t.error)}</div>`;
  if (!t.list.length) return `<div class="dim small">${__("It has no tag.")}</div>`;
  return `<div class="sr-tags">${t.list.map((x) => `<button class="chip mono ${t.pick === x.name ? "on" : ""}" data-sr-tag="${esc(x.name)}" data-ref="${esc(ref)}" title="${esc([x.size ? bytes(x.size) : "", x.updated ? ago(x.updated) : ""].filter(Boolean).join(" · "))}">${esc(x.name)}</button>`).join("")}
    ${t.more ? `<span class="small dim">${__("and older ones")}</span>` : ""}</div>`;
}

async function srSearch(term) {
  SR.term = SR.asked = term.trim();
  SR.results = {};
  SR.tags = {};
  SR.all = {};
  const seq = ++SR.seq;
  const regs = (SR.regs || []).filter((r) => !SR.off[r.host] && !(r.hub && !SR.term));
  for (const r of regs) SR.results[r.host] = { loading: true };
  paintSearch();
  await Promise.all(regs.map(async (r) => {
    const res = {};
    try {
      res.found = await api().DockerSearch(r.address || r.host, SR.term);
      // Docker Hub's official image first, then as the registry orders them.
      res.found.images = (res.found.images || []).slice().sort((a, b) => !!b.official - !!a.official);
    } catch (e) { res.error = String(e); }
    if (seq !== SR.seq) return; // another search was begun meanwhile
    SR.results[r.host] = res;
    paintSearch();
  }));
}

async function srLoadTags(ref) {
  const t = SR.tags[ref] = Object.assign(SR.tags[ref] || {}, { loading: true, error: "" });
  paintSearch();
  try {
    const res = await api().DockerTags(ref);
    t.list = res.tags || [];
    t.more = res.more;
  } catch (e) { t.error = String(e); }
  t.loading = false;
  paintSearch();
  return t;
}

// The reference to pull: the tag picked, else latest where there is one, else the newest. (Images in a
// company's registry often have no latest.)
async function srRef(ref) {
  let t = SR.tags[ref] || {};
  if (t.pick) return `${ref}:${t.pick}`;
  if (!t.list) t = await srLoadTags(ref);
  if (t.error || !t.list || !t.list.length) return `${ref}:latest`;
  return `${ref}:${(t.list.find((x) => x.name === "latest") || t.list[0]).name}`;
}

function openLogin(host) {
  const hub = host === "docker.io";
  dkForm({
    title: host ? __("Sign in to {0}", hub ? "Docker Hub" : host) : __("Add a registry"), ok: host ? __("Sign in") : __("Add"),
    intro: host ? __("Docker keeps the login in its own credential store: every docker command has it from then on.")
      : __("With a user name and a password it is signed in to; without, it is asked as a visitor. Nexus: the address and port of the Docker repository's connector."),
    fields: [
      ...(host ? [] : [{ key: "server", label: __("Address"), placeholder: "nexus.example.com:8082" }]),
      { key: "user", label: __("User name") },
      { key: "password", label: hub ? __("Access token") : __("Password or token"), kind: "password",
        hint: hub ? `${__("An account opened with Google or GitHub, or one with two-step verification, needs a token.")} <button type="button" class="link small" data-open="https://app.docker.com/settings/personal-access-tokens">${__("Make a token")} ${IC.external}</button>` : "" },
    ],
    submit: async (v) => {
      const server = host || srClean(v.server);
      if (!srHost(server)) throw __("Type the registry's address.");
      const added = srAdded();
      if (v.user || v.password || host) await api().DockerLogin(srHost(server), v.user, v.password);
      if (!host) srRemember([...added.filter((a) => srHost(a) !== srHost(server)), server]);
      await srLoad();
      delete SR.off[srHost(server)];
      if (v.user) toast(__("Signed in"), srHost(server));
      if (SR.asked !== null) srSearch(SR.term);
    },
  });
}

document.addEventListener("submit", (ev) => {
  if (ev.target.id !== "sr-form") return;
  ev.preventDefault();
  srSearch($("#sr-term").value);
});

document.addEventListener("input", (ev) => { if (ev.target.id === "sr-term") SR.term = ev.target.value; });

document.addEventListener("change", (ev) => {
  const host = ev.target.dataset && ev.target.dataset.srOn;
  if (!host) return;
  if (ev.target.checked) delete SR.off[host]; else SR.off[host] = true;
  $("#sr-regs").innerHTML = srRegsHTML();
});

document.addEventListener("click", async (ev) => {
  const el = ev.target.closest("[data-sr-account],[data-sr-add],[data-sr-login],[data-sr-logout],[data-sr-forget],[data-sr-tags],[data-sr-tag],[data-sr-pull],[data-sr-run],[data-sr-all]");
  if (!el || el.disabled) return;
  const d = { ...el.dataset };
  if (d.srAccount !== undefined) return dkMenu(el, accountMenuHTML());
  if (d.srAdd !== undefined) return openLogin("");
  if (d.srAll) { SR.all[d.srAll] = true; return paintSearch(); }
  if (d.srLogin) return openLogin(d.srLogin);
  if (d.srLogout) {
    const name = d.srLogout === "docker.io" ? "Docker Hub" : d.srLogout;
    if (!(await askConfirm(__("Sign out of {0}?", name), __("Docker forgets the login, for every program on this computer."), { ok: __("Sign out"), danger: true }))) return;
    // It stays on the list, as one not signed in to.
    if (d.srLogout !== "docker.io" && !srAdded().some((a) => srHost(a) === d.srLogout)) srRemember([...srAdded(), d.srLogout]);
    if (await dkAction("DockerLogout", d.srLogout)) toast(__("Signed out"), name);
    return srLoad();
  }
  if (d.srForget) { srRemember(srAdded().filter((a) => srHost(a) !== d.srForget)); delete SR.results[d.srForget]; return srLoad(); }
  if (d.srTags) {
    const t = SR.tags[d.srTags] = SR.tags[d.srTags] || {};
    t.open = !t.open;
    if (t.open && !t.list && !t.loading) return srLoadTags(d.srTags);
    return paintSearch();
  }
  if (d.srTag) { const t = SR.tags[d.ref]; t.pick = t.pick === d.srTag ? "" : d.srTag; return paintSearch(); }
  if (d.srPull) {
    const ref = await srRef(d.srPull);
    try { await api().DockerPull(ref); toast(__("Pulling {0}", ref), __("Activity shows its progress.")); } catch (e) { toast(__("Pull failed"), String(e), "error"); }
    return;
  }
  if (d.srRun) return openRun(await srRef(d.srRun));
});
