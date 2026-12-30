// Rıhtım's own Docker engine (ownengine.go): where Docker does not answer, a computer without any is
// offered to have one set up, with every step shown; and one that is set up tells why it does not run,
// in one sentence with a way out. A computer with Docker Desktop sees none of this.
// Uses app.js's, docker.js's and settings.js's helpers.
"use strict";

const OE = {
  data: null,   // OwnEngine()
  setup: null,  // the setup's steps, as they come
  at: 0,        // when it was asked for last
  timer: 0,
  open: false,  // "what it said" is unfolded
  host: "",     // the address to check the network with
  checking: false,
};
const OE_EVERY = 3000;

const OE_STEPS = {
  computer: [__("Look at this computer"), __("Whether Windows, your company's rules, a security program or the network is in the way")],
  wsl: [__("Windows' Linux part (WSL)"), __("Windows asks for administrator permission only if it is missing or old")],
  download: [__("Download Docker"), __("Docker's own files, each checked to be the right one")],
  distro: [__("Make its place"), __("A small Linux of its own, apart from your other ones")],
  command: [__("The docker command"), __("With Compose and Buildx, for your terminals and IDEs")],
  engine: [__("Start it"), __("From now on it starts with Windows")],
  try: [__("Try it"), __("A container, a folder of Windows and a port")],
};

// Takes the place of the download where a file is given.
const OE_PACKAGE = [__("Read the file"), __("Each part is checked to be the right one; nothing is downloaded")];

// The steps of an update, or of the way back to the version before.
const OE_CHANGE = {
  computer: [__("Look at this computer"), __("Whether the engine runs, and free disk space")],
  download: [__("Download Docker"), __("Docker's own files, each checked to be the right one")],
  place: [__("Put the new version beside the old one"), __("Docker still runs. The new version is asked whether it accepts your daemon.json")],
  keep: [__("Copy Docker's data"), __("Docker is stopped from here on. Images, containers and volumes are copied, to go back to if anything fails")],
  switch: [__("Change over"), __("Docker is stopped and started with the other version")],
  try: [__("Try it"), __("A container, a folder of Windows and a port")],
  again: [__("Start your containers"), __("Those that ran before")],
  back: [__("Go back to the version before"), __("Docker runs as it did, with its containers")],
};

// Work on the whole of it that has it stopped (Go: Job), by its kind: what is said of it, and its steps.
const OE_JOBS = {
  backup: {
    busy: __("Docker is being backed up"), failed: __("The backup was not made."), kept: __("Docker runs as before."),
    cut: __("The backup was cut short"), finish: __("Docker has to be started again, with the containers that ran. Then make the backup once more."),
    closing: __("Closing Rıhtım cuts this short: Docker is started again when Rıhtım is opened next, and the backup has to be made anew."),
    steps: {
      computer: [__("Look at this computer"), __("How much there is in Docker, and whether the file can be written")],
      copy: [__("Copy everything to the file"), __("Docker is stopped meanwhile, so that the data of a database fits together")],
      again: [__("Start your containers"), __("Those that ran before")],
    },
  },
  restore: {
    busy: __("Docker is being restored from a backup"), failed: __("The backup was not restored."), kept: __("What was in Docker before is still there."),
    cut: __("Restoring the backup was cut short"), finish: __("Rıhtım finishes it, or brings back what was there before."),
    steps: {
      computer: [__("Look at this computer"), __("Whether this Docker can read the backup, and free disk space")],
      verify: [__("Check the backup"), __("The whole file is read once, to see that it is not damaged")],
      unpack: [__("Unpack the backup"), __("Beside what is there now. Docker still runs")],
      switch: [__("Change over to the backup"), __("Docker is stopped and started with the backup's data")],
      try: [__("Try it"), __("A container, a folder of Windows and a port")],
      again: [__("Start the containers"), __("Those that ran when the backup was made")],
      undo: [__("Bring back what was there"), __("Docker runs with the data it had before")],
    },
  },
};

// Why it does not run, and the way out: [what happened, what to do, the button].
const OE_WHY = {
  virtualization: [__("Virtualization is turned off on this computer."), __("It is turned on in the computer's BIOS/UEFI settings, where it is called Intel VT-x, AMD-V or SVM. On a company computer, ask your IT department."), "again"],
  nested: [__("This Windows is itself a virtual machine and cannot run another one in it."), __("Whoever manages the virtual machine has to turn on nested virtualization for it."), "again"],
  "wsl-policy": [__("Your company does not allow WSL on this computer."), __("Docker runs in WSL, Windows' Linux part. Ask your IT department to allow it: the policy is called AllowWSL."), "again"],
  "no-admin": [__("WSL is missing or old, and Windows does not let this user install it."), __("Ask your IT department to install it with this command, as administrator: wsl --install --no-distribution"), "again"],
  "asks-admin": [__("Windows will ask for an administrator's password."), __("WSL is missing or old, and your Windows user is not an administrator. Have somebody with that password at hand."), "again"],
  blocked: [__("A security program or a company rule does not let Rıhtım's engine run."), __("Ask your IT department to allow the programs in the folder %LOCALAPPDATA%\\Rihtim\\engine."), "again"],
  wsl: [__("Windows' Linux part (WSL) is missing or damaged."), __("Setting up again repairs it. Your images and containers stay."), "setup"],
  restart: [__("Windows has to be restarted to finish installing WSL."), __("Restart the computer and open Rıhtım again: it goes on from here."), "again"],
  "wsl-stopped": [__("WSL was shut down by another program or by Windows."), __("Nothing was lost. The containers that start by themselves come back with it."), "start"],
  distro: [__("The Linux Docker ran in is no longer on this computer."), __("It was removed outside Rıhtım, with the images, containers and volumes in it. Set it up again to go on with an empty one."), "setup"],
  disk: [__("The disk is full."), __("Make room on the disk, then start it again."), "start"],
  "wsl-held": [__("Docker's disk got full, and WSL has to be closed once to give it back."), __("Other Linux distributions run in WSL; they are named below. Save your work in them and close them, then start Docker again: Rıhtım does the rest."), "start"],
  config: [__("Docker does not accept its daemon.json."), __("Correct it in Settings; the file as it was before the last change is in the backups."), "settings"],
  memory: [__("There was not enough memory."), __("Close some programs, or give WSL more memory in Settings."), "start"],
  network: [__("The internet could not be reached."), __("Check the connection. Behind a company's proxy or VPN, the addresses below have to be allowed."), "again"],
  package: [__("This file cannot be used."), __("Copy it to this computer again, and choose the file named below."), "file"],
  "package-version": [__("This file belongs to another version of Rıhtım."), __("Take the one that was released with this version."), "file"],
  windows: [__("This Windows is too old."), __("Docker needs Windows 10 21H2 or Windows 11. Update Windows and try again."), "again"],
  arch: [__("This computer has an ARM processor."), __("Rıhtım's own engine does not run on it yet. Docker Desktop does, and Rıhtım works with it."), ""],
  declined: [__("Windows was not given permission."), __("WSL can only be installed with administrator permission. Try again and answer Yes, or ask whoever manages the computer."), "again"],
  port: [__("Docker runs, but a container's port does not open on Windows."), __("A firewall or security program may be holding it back."), "again"],
  folder: [__("Docker runs, but a container does not see this computer's folders."), __("A security program may be holding it back."), "again"],
  backup: [__("This file is not a whole backup of Rıhtım's Docker engine."), __("Choose another one, or copy it from the other computer again."), ""],
  "backup-newer": [__("This backup is of a newer Docker or a newer Rıhtım."), __("Update Rıhtım and this engine, then try again."), ""],
  "backup-room": [__("There is not enough room where the backup is written to."), __("Choose another drive, or make room on this one."), ""],
  "backup-large": [__("That drive does not take a file this large."), __("USB sticks are often formatted as FAT32, which ends at 4 GB. Choose another drive, or format it as exFAT or NTFS."), ""],
  crash: [__("Docker stopped unexpectedly."), __("What it said last is below."), "start"],
};
const OE_EVENTS = {
  started: __("Started"), stopped: __("Stopped by you"), crashed: __("Docker ended and was started again"),
  lost: __("The connection to it was lost"), failed: __("It did not start"),
  backup: __("Backed up"), restored: __("Restored from a backup"), "backup-cut": __("A backup was cut short"), "restore-cut": __("Restoring a backup was cut short"),
  asleep: __("Closed, as nobody used it"), updated: __("Another version of Docker"), full: __("The disk was almost full"), back: __("The new version did not work, and the one before is back"),
};

// How the engine reaches the network, and why so.
const OE_WAYS = { auto: __("Automatic"), windows: __("Always through Windows"), direct: __("Never through Windows") };
const OE_BY = {
  vpn: __("A VPN is on, so Docker's connections go through Windows, as those of every other program here."),
  proxy: __("This network has a proxy, so Docker's connections go through Windows, which knows it."),
  blocked: __("Docker did not get out by itself but Windows does, so its connections go through Windows."),
};
// What the check comes to: [what is wrong, what to do].
const OE_NET = {
  "": [__("Docker reaches this address."), ""],
  offline: [__("This computer does not reach the address either."), __("The fault is not Docker's. Check the internet connection and the VPN, and whether the address is right.")],
  "proxy-login": [__("The network's proxy asks for a user name and password."), __("Rıhtım cannot sign in to it by itself. Ask your IT department to let Docker through, or set HTTPS_PROXY for your Windows user with the name and password in it and restart the computer.")],
  certificate: [__("Docker does not trust the certificate this address shows."), __("Your company's certificate has to be installed in Windows, for this user or for the computer. Rıhtım takes it from there; then restart Docker.")],
  names: [__("Docker cannot find this name."), __("Windows finds it. Choose \"Always through Windows\" and check again.")],
  engine: [__("Windows reaches this address and Docker does not."), __("Choose \"Always through Windows\" and check again.")],
};

// After how many minutes without use it is closed; 0: never.
const OE_NAPS = { 15: __("After 15 minutes without use"), 60: __("After an hour without use"), 0: __("Never") };
/** An answer of the engine that was closed because nobody used it: no fault. */
const oeAsleep = (e) => /engine is asleep|motoru uykuda/.test(e || "");

const oeWhy = (p) => OE_WHY[p && p.code] || OE_WHY.crash;
const oeChanges = () => !!(OE.setup && OE.setup.kind);
/** What is under way, or came last, where it is a job; a change of the version is none. */
const oeJob = () => OE.setup && OE_JOBS[OE.setup.kind];
const oeVersions = () => oeChanges() && !oeJob();
const oeBusy = () => !!(OE.data && OE.data.busy) || !!OE.asked;

/** Whether the Docker screen tells of Docker's absence itself. */
/** Docker Desktop is here and Rıhtım uses that one: whether the own engine runs is nothing to tell. */
const oeAside = () => !!(OE.data && OE.data.desktop && !OE.data.used);
const oeTells = () => !!OE.data && !oeAside() && (OE.data.offer || OE.data.installed || OE.data.mac || oeBusy()) && !dsIsRemote();

/** What the banner says of a Docker that does not answer: a sentence and the way to that screen, which says the rest. */
function oeBannerHTML() {
  if (!OE.data) { oeWant(); return null; }
  if (!oeTells()) return null;
  if (state.view === "docker") return "";
  const text = oeBusy() ? (oeJob() ? oeJob().busy : oeChanges() ? __("Docker is being updated") : __("Docker is being set up")) : OE.data.installed ? __("Docker does not run") : OE.data.mac ? __("No Docker runs on this Mac") : __("There is no Docker on this computer");
  return `${text} <button class="link" data-view="docker">${__("Docker screen")}</button>`;
}

async function oeLoad() {
  OE.at = Date.now();
  const before = JSON.stringify(OE.data);
  try {
    OE.data = await api().OwnEngine();
    if (OE.data.setup) OE.setup = OE.data.setup;
    else if (!OE.data.busy) OE.setup = null;
  } catch (e) { return; }
  const banner = $("#banner");
  if (oeTells() && banner?.dataset.kind === "docker") setBanner(banner.innerText, "docker");
  oePaint(JSON.stringify(OE.data) !== before);
  // A VPN that comes or goes changes the way while it is looked at.
  if (OE.data.network && state.view === "docker" && dk.tab === "settings") oeWant();
}

// changed false: nothing is new, and what is being filled in on the settings is left alone.
function oePaint(changed = true) {
  paintDocker();
  const inner = $("#dk-inner");
  if (changed && state.view === "docker" && dk.tab === "settings" && inner && !inner.contains(document.activeElement)) paintSettings();
}

// Asked again for as long as something shows it.
function oeWant() {
  if (OE.timer) return;
  OE.timer = setTimeout(() => { OE.timer = 0; oeLoad(); }, Math.max(0, OE.at + OE_EVERY - Date.now()));
}

/** What takes the place of "Docker does not answer: …"; "" where Rıhtım's own engine has no part in it. */
function oeHTML(error) {
  if (dsIsRemote()) return "";
  // An update shows itself in the settings while Docker still runs.
  if (!error && (!oeBusy() || oeChanges())) return "";
  oeWant();
  const d = OE.data;
  if (!d || oeAside()) return "";
  if (oeBusy() || (OE.setup && OE.setup.problem && !oeChanges())) return oeSetupHTML(d);
  const cut = d.versions && OE_JOBS[d.versions.job];
  if (cut) return `<div class="card oe" data-oe="unfinished"><h2>${cut.cut}</h2><p>${cut.finish}</p>${oeJob() && OE.setup.problem ? `<pre class="selectable">${esc(OE.setup.problem.text)}</pre>` : ""}<div class="row"><button class="btn primary" data-oe-update>${__("Finish it")}</button></div></div>`;
  if (d.versions && d.versions.unfinished) return `<div class="card oe" data-oe="unfinished"><h2>${__("Docker's update was cut short")}</h2><p>${__("Rıhtım finishes it, or goes back to the version before.")}</p>${oeChanges() && OE.setup.problem ? `<pre class="selectable">${esc(OE.setup.problem.text)}</pre>` : ""}<div class="row"><button class="btn primary" data-oe-update>${__("Finish it")}</button></div></div>`;
  if (d.installed) return oeDownHTML(d);
  if (d.mac) return oeMacHTML(d, error);
  return d.offer ? oeOfferHTML(d) : "";
}

// A Mac brings its own Docker: which there are, and where to get one. Rıhtım installs nothing there.
const OE_MAC = [
  ["Docker Desktop", "https://docs.docker.com/desktop/setup/install/mac-install/", __("Docker's own app, the usual choice")],
  ["OrbStack", "https://orbstack.dev/download", __("A lighter app with the same docker command")],
  ["Colima", "https://github.com/abiosoft/colima", __("Free software, set up and started in the terminal")],
];

function oeMacHTML(d, error) {
  const there = d.mac === "stopped";
  return `<div class="card oe" data-oe="mac"><h2>${there ? __("Docker Desktop is not running") : __("No Docker runs on this Mac")}</h2>
    <p>${there ? __("Start it, and Rıhtım goes on by itself.") : __("Rıhtım needs one to run containers. Install one of these and open it once; Rıhtım finds it by itself:")}</p>
    ${there ? `<div class="row"><button class="btn primary" data-oe-start ${ds.task ? "disabled" : ""}>${IC.play}${ds.task ? esc(__(ds.task)) + "…" : __("Start")}</button></div>`
    : `<ul class="oe-facts">${OE_MAC.map(([name, url, what]) => `<li><button class="link" data-open="${url}">${name}</button> · ${what}</li>`).join("")}</ul>
    <p class="small dim">${__("If you have one already, start it.")}</p>`}
    <details class="oe-said" ${OE.open ? "open" : ""}><summary>${__("What it said")}</summary><pre class="selectable">${esc(error)}</pre></details></div>`;
}

// What Rıhtım may be wrong about can be tried all the same; not an old Windows or a full disk.
const OE_ANYWAY = ["virtualization", "nested", "wsl-policy", "no-admin", "blocked"];
const oeAnywayHTML = () => `<button class="btn" data-oe-setup="anyway">${__("Try anyway")}</button><button class="btn" data-oe-file="anyway">${__("Try from a file anyway…")}</button>`;

// What was found on this computer before anything is installed.
function oeFoundHTML(list) {
  return list.length ? `<ul class="oe-found">${list.map((f) => {
    const [what, how] = oeWhy(f);
    return `<li class="${f.stops ? "stops" : ""}" data-oe-found="${esc(f.code)}" title="${esc(f.text)}"><b>${what}</b> ${how}</li>`;
  }).join("")}</ul>` : "";
}

function oeOfferHTML(d) {
  const found = d.found || [], stops = found.filter((f) => f.stops);
  if (stops.length) return `<div class="card oe" data-oe="offer"><h2>${__("Docker cannot be set up on this computer yet")}</h2>
    <p>${__("Rıhtım looked at this computer first. Nothing was installed.")}</p>${oeFoundHTML(found)}
    <p class="small dim">${__("Once this is put right, the setup is offered here by itself.")}</p>
    ${stops.every((f) => f.anyway) ? `<div class="row">${oeAnywayHTML()}</div>` : ""}</div>`;
  return `<div class="card oe" data-oe="offer"><h2>${d.begun ? __("Docker's setup was not finished") : __("There is no Docker on this computer")}</h2>
    <p>${d.begun ? __("Rıhtım goes on from where it was.") : __("Rıhtım can set it up for you: Docker's own engine, in a small Linux that Rıhtım starts, watches and keeps running. Docker Desktop is not needed.")}</p>
    <ul class="oe-facts"><li>${__("About 250 MB is downloaded; it takes a few minutes.")}</li>
      <li>${__("Windows may ask for administrator permission once, and may need a restart.")}</li>
      <li>${__("If WSL has to be updated, your other Linux distributions close for a moment.")}</li></ul>${oeFoundHTML(found)}
    <div class="row"><button class="btn primary" data-oe-setup>${d.begun ? __("Go on with the setup") : __("Set up Docker")}</button>${oeFileButton()}</div>
    ${oeFileHTML()}
    <p class="small dim">${__("If you use Docker Desktop, or a Docker Engine of your own in WSL, start that instead: Rıhtım finds it by itself.")} ${__("A backup of Rıhtım's engine from another computer is restored after the setup, in the Docker screen's Settings.")}</p></div>`;
}

const oeFileButton = (primary) => `<button class="btn ${primary ? "primary" : ""}" data-oe-file>${__("Set up from a file…")}</button>`;

/** Which file that is, and where it is had. */
function oeFileHTML() {
  const f = OE.data.package;
  return f ? `<p class="small dim" data-oe-package>${__("No internet on this computer? Download this file on another one, bring it here and choose \"Set up from a file\":")} <b class="selectable">${esc(f.name)}</b> · <button class="link small" data-open="${esc(f.url)}">${esc(f.url.replace("https://", ""))}</button></p>` : "";
}

function oeStepHTML(s) {
  const [name, what] = s.id === "package" ? OE_PACKAGE : (oeJob() ? oeJob().steps : oeChanges() ? OE_CHANGE : OE_STEPS)[s.id] || [s.id, ""];
  const mark = { done: "✓", failed: "✕", doing: `<span class="spinner"></span>`, todo: "" }[s.state] || "";
  const size = ["download", "keep", "copy", "verify", "unpack", "package"].includes(s.id) && s.state === "doing" && s.total
    ? `<div class="oe-load">${meter(s.done || 0, s.total)}<span class="small dim">${bytes(s.done || 0)} / ${bytes(s.total)}</span></div>` : s.id === "compact" && s.state === "doing" && s.total ? `<div class="oe-load">${meter(s.done || 0, s.total)}</div>` : "";
  return `<li class="oe-step ${esc(s.state)}" data-oe-step="${esc(s.id)}"><span class="oe-mark" aria-hidden="true">${mark}</span>
    <div><b>${name}</b><div class="small dim">${what}</div>${size}</div></li>`;
}

function oeSetupHTML(d) {
  const setup = OE.setup || { steps: Object.keys(OE_STEPS).map((id) => ({ id, state: "todo" })) };
  const p = !oeBusy() && setup.problem, k = setup.kind;
  const title = oeJob() ? (p ? oeJob().failed : oeJob().busy) : !k ? (p ? __("Docker's setup stopped") : __("Docker is being set up")) : p ? __("Docker's version was not changed") : k === "back" ? __("Docker goes back to {0}", esc(setup.to)) : __("Docker is being updated to {0}", esc(setup.to));
  return `<div class="card oe" data-oe="setup"><h2>${title}</h2>
    <ol class="oe-steps">${(setup.steps || []).map(oeStepHTML).join("")}</ol>
    ${p ? oeProblemHTML(p, true) : `<p class="small dim">${oeJob()?.closing ? oeJob().closing : k ? __("Closing Rıhtım cuts this short; it is finished when Rıhtım is opened next.") : __("You can go on working in Rıhtım meanwhile. Closing it cuts the setup short; it goes on from there next time.")} <button class="link small" data-view="activity">${__("Activity")}</button></p>`}</div>`;
}

// A problem's sentence, its way out and, folded, what was said word for word.
function oeProblemHTML(p, setup) {
  const [what, how, act] = oeWhy(p);
  // From here on it can go without internet.
  const file = act === "file", offline = setup && !oeChanges() && (file || p.code === "network");
  const button = file ? oeFileButton(true) + `<button class="btn" data-oe-setup>${__("Download it instead")}</button>` : !act ? "" : act === "settings" ? `<button class="btn primary" data-dk-tab="settings">${__("Settings")}</button><button class="btn" data-oe-start>${__("Start it again")}</button>`
    : setup || act === "setup" ? `<button class="btn primary" data-oe-setup>${setup ? __("Try again") : __("Set up again")}</button>${setup && !oeChanges() && OE_ANYWAY.includes(p.code) ? oeAnywayHTML() : ""}`
      : `<button class="btn primary" data-oe-start>${__("Start it again")}</button>`;
  const said = [p.text, ...(p.rows || [])].filter(Boolean).join("\n");
  return `<div class="oe-why" data-oe-why="${esc(p.code)}"><b>${what}</b> ${how}</div>
    ${button ? `<div class="row">${button}${offline && !file ? oeFileButton() : ""}</div>` : ""}
    ${offline ? oeFileHTML() : ""}
    ${said ? `<details class="oe-said" ${OE.open ? "open" : ""}><summary>${__("What it said")}</summary><pre class="selectable">${esc(said)}</pre></details>` : ""}`;
}

function oeDownHTML(d) {
  const s = d.status || {};
  if (ds.task) return `<div class="card oe" data-oe="busy"><h2>${esc(__(ds.task))}…</h2><p>${loadingNote(__("Rıhtım's Docker engine is being asked."))}</p></div>`;
  if (s.state === "running" || s.state === "starting") {
    return `<div class="card oe" data-oe="starting"><h2>${__("Docker is starting")}</h2>${s.problem ? `<p>${__("It went away and is being brought back.")} ${oeWhy(s.problem)[0]}</p>` : `<p>${__("This takes a few seconds.")}</p>`}</div>`;
  }
  if (s.state === "asleep") return `<div class="card oe" data-oe="asleep"><h2>${__("Docker is asleep")}</h2>
    <p>${__("Nobody used it for a while, so it was closed and its memory given back to Windows. It opens by itself with the next docker command, or when you start something in Rıhtım.")}</p>
    <div class="row"><button class="btn primary" data-oe-start>${IC.play}${__("Open it now")}</button></div></div>`;
  if (s.state === "failed" && s.problem) return `<div class="card oe" data-oe="failed"><h2>${__("Docker does not run")}</h2>${oeProblemHTML(s.problem)}${oeEventsHTML(d)}</div>${s.problem.code === "disk" ? edHTML() : ""}`;
  return `<div class="card oe" data-oe="stopped"><h2>${__("Docker is stopped")}</h2>
    <p>${__("Your containers, images and volumes are kept.")}</p>
    <div class="row"><button class="btn primary" data-oe-start>${IC.play}${__("Start")}</button></div>${oeEventsHTML(d)}</div>`;
}

function oeEventsHTML(d) {
  const list = (d.events || []).slice(0, 8);
  if (!list.length) return "";
  return `<div class="oe-events"><h3>${__("What happened")}</h3><table class="grid">${list.map((e) => `<tr><td class="dim nowrap">${esc(new Date(e.at).toLocaleString())}</td>
    <td>${OE_EVENTS[e.kind] || esc(e.kind)}${e.code ? ` · <span title="${esc(e.text || "")}">${oeWhy(e)[0]}</span>` : ""}</td></tr>`).join("")}</table></div>`;
}

const oeNotes = (v) => `<button class="link small" data-open="https://docs.docker.com/engine/release-notes/${esc(v.split(".")[0])}/">${__("What is new in it")}</button>`;

// Its version: a newer one, how the last change went, and the way back. It is changed only from here.
function oeVersionHTML() {
  const v = OE.data.versions, off = ds.task || oeBusy() ? "disabled" : "";
  if (!v) return "";
  if (oeBusy() && oeVersions()) return oeSetupHTML(OE.data);
  // One that did not work and was gone back from, or one that was not even begun.
  const gone = v.refused && v.refused.problem, bad = gone || (oeVersions() && OE.setup.problem);
  const back = v.back ? `<button class="btn" data-oe-back ${off}>${__("Go back to {0}…", esc(v.back))}</button>` : "";
  if (!v.to) return (bad && oeVersions() ? `<p class="oe-why" data-oe-version="stayed"><b>${__("Docker's version was not changed")}.</b> ${esc(OE.setup.problem.text)}</p>` : "") + (back ? `<div class="row" data-oe-version="new">${back}<span class="small dim">${__("If something does not work since the update.")}</span></div>` : "");
  const what = bad && !gone ? `<b>${__("The update to Docker {0} was not begun, nothing was changed.", esc(v.to))}</b> ${oeWhy(bad)[0]}` : bad ? `<b>${__("Docker {0} did not work here, so {1} is back.", esc(v.to), esc(v.now))}</b> ${__("Your containers, images and volumes are as they were.")}` : `<b>${__("Docker {0} is ready for this engine.", esc(v.to))}</b> ${__("Docker stops for a minute, and the containers that run are started again. If the new version does not work here, the one you have now comes back by itself.")}`;
  return `<div data-oe-version="${bad ? "refused" : "offer"}"><p class="${bad ? "oe-why" : ""}">${what} ${oeNotes(v.to)}</p>
    ${bad ? `<details class="oe-said" ${OE.open ? "open" : ""}><summary>${__("What it said")}</summary><pre class="selectable">${esc([bad.text, ...(bad.rows || [])].filter(Boolean).join("\n"))}</pre></details>` : ""}
    <div class="row"><button class="btn ${bad ? "" : "primary"}" data-oe-update ${off}>${bad ? __("Try {0} again…", esc(v.to)) : __("Update to {0}…", esc(v.to))}</button><button class="btn" data-oe-update-file ${off}>${__("Update from a file…")}</button>${back}</div>
    <p class="small dim" data-oe-package>${OE.data.package ? `${__("Without internet: bring this file from another computer.")} <b class="selectable">${esc(OE.data.package.name)}</b> · <button class="link small" data-open="${esc(OE.data.package.url)}">${esc(OE.data.package.url.replace("https://", ""))}</button>` : ""}</p></div>`;
}

/** Docker released one this Rıhtım does not have yet. */
function oeOutHTML() {
  const out = OE.data.versions && OE.data.versions.out;
  return out && !oeBusy() ? `<p class="small" data-oe-out>${__("Docker {0} is out. It comes to this engine with a newer version of Rıhtım, once it has been tried.", esc(out))} ${oeNotes(out)} · <button class="link small" data-open="https://github.com/chtcngz/rihtim/releases">${__("Rıhtım's versions")}</button></p>` : "";
}

/** On the Docker screen: a disk without room, and a newer version nobody tried yet. */
function oeNewHTML() {
  if (!OE.data) { oeWant(); return ""; }
  if (oeAside()) return "";
  const v = OE.data.versions, st = OE.data.status;
  const full = st && st.full && !dsIsRemote() ? `<div class="note warn small" data-oe-full style="margin-bottom:10px"><b>${__("The disk is almost full.")}</b> ${__("Docker writes nothing more until there is room again: what a container writes fails with \"no space left on device\". Make room on the disk Docker is on, or clean up here.")}</div>` : "";
  return full + oeReadyHTML(v);
}

function oeReadyHTML(v) {
  return v && v.to && !v.refused && !oeBusy() && !dsIsRemote() && dk.tab !== "settings" ? `<div class="note info small" data-oe-new style="margin-bottom:10px">${__("Docker {0} is ready for Rıhtım's engine.", esc(v.to))} <button class="link small" data-dk-tab="settings">${__("Settings")}</button></div>` : "";
}

async function oeUpdate(back, file) {
  const v = (OE.data && OE.data.versions) || {};
  if (oeBusy()) return;
  // One that was cut short only has to be finished.
  if (!v.unfinished && !(await askConfirm(back ? __("Go back to Docker {0}?", v.back) : __("Update Docker to {0}?", v.to),
    `${__("Docker stops, and with it every container. Those that run now are started again afterwards. Images, containers and volumes stay.")}${!back && v.major ? "\n\n" + __("This is a new main version, so Docker's data is copied first: it takes a few minutes more, and as much free space as the data takes.") : ""}`,
    { ok: back ? __("Go back") : __("Update") }))) return;
  if (file) return oeFrom(() => api().UpdateOwnEngineFrom());
  OE.asked = true;
  OE.setup = { kind: back ? "back" : "update", to: back ? v.back : v.to, steps: [] };
  document.activeElement?.blur?.(); // the question gave the focus back to the button, and a card with it is not drawn again
  oePaint();
  try { await (back ? api().OwnEngineBack() : api().UpdateOwnEngine()); } catch (e) { toast(__("Could not start"), String(e), "error"); }
  OE.asked = false;
  return oeLoad();
}

// Everything in it in one file, and back. How the last one went stays until the next one, or until it was read.
function oeBackupHTML() {
  const job = oeJob() && !oeJob().disk && oeJob(), off = ds.task || oeBusy() || (OE.data.status || {}).state !== "running" ? "disabled" : "";
  if (oeBusy() && job) return oeSetupHTML(OE.data);
  const p = job && OE.setup.problem, notes = (job && OE.setup.notes) || [];
  const why = p && p.code !== "crash" && OE_WHY[p.code] ? OE_WHY[p.code].slice(0, 2).join(" ") : "";
  return `<div class="card oe" data-oe="backup"><h2>${__("Backup of everything in Docker")}</h2>
    <p>${__("All images, containers and volumes and the daemon.json, in one file. Restore it on another computer, or here if something goes wrong.")}</p>
    ${p ? `<div class="oe-why" data-oe-why="${esc(p.code)}"><b>${job.failed}</b> ${why} ${OE.data.versions?.unfinished ? "" : job.kept}</div>
      <details class="oe-said" ${OE.open ? "open" : ""}><summary>${__("What it said")}</summary><pre class="selectable">${esc([p.text, ...(p.rows || [])].join("\n"))}</pre></details>` : ""}
    ${!p && notes.length ? `<div class="oe-why" data-oe-notes><b>${__("It is done, but these containers did not start:")}</b><pre class="selectable">${esc(notes.join("\n"))}</pre>
      ${__("Containers that use a folder of the other computer need that folder here too.")} <button class="btn small" data-oe-read>${__("Got it")}</button></div>` : ""}
    <div class="row"><button class="btn" data-oe-save ${off}>${__("Back up to a file…")}</button><button class="btn" data-oe-load ${off}>${__("Restore from a file…")}</button></div>
    <p class="small dim">${__("Docker is stopped while a backup is made. Folders of Windows that containers use are not in it.")}</p></div>`;
}

/** Whether to, then where: api() opens the window that asks for the file. */
async function oeBackUp() {
  if (oeBusy()) return;
  if (!(await askConfirm(__("Back up everything in Docker?"), __("Docker stops, and every container with it, until all of its data is copied: a few minutes, longer with much data. The containers that run now are started again afterwards.\n\nThe file also holds the passwords and the data in your containers and volumes. Keep it where only you can read it."), { ok: __("Choose where…") }))) return;
  return oeJobRun("backup", () => api().BackUpOwnEngine());
}

async function oeRestore() {
  if (oeBusy()) return;
  let b;
  try { b = await api().ChooseOwnEngineBackup(); } catch (e) { toast(__("This backup cannot be restored"), String(e), "error"); return; }
  if (!b || !b.path) return;
  if (!(await askConfirm(__("Replace everything in Docker with this backup?"),
    `${__("Made on {0} with Docker {1}: {2} containers, {3} images, {4} volumes, {5} unpacked.", new Date(b.made).toLocaleString(), b.docker, b.containers, b.images, b.volumes, bytes(b.data))}\n\n${__("Every image, container and volume that is in Docker now is deleted. If you still need them, make a backup first.\n\nIf Docker does not start with the backup, what is there now comes back by itself.")}`,
    { ok: __("Replace everything"), danger: true }))) return;
  return oeJobRun("restore", () => api().RestoreOwnEngine(b.path));
}

async function oeJobRun(kind, start) {
  const before = OE.setup;
  let id = "";
  document.activeElement?.blur?.();
  try { id = await start(); } catch (e) { toast(__("Could not start"), String(e), "error"); }
  if (id && !(OE.setup && OE.setup.kind === kind && OE.setup !== before)) OE.setup = { kind, steps: [] };
  return oeLoad();
}

function oeNetworkHTML() {
  const n = OE.data.network;
  if (!n) return "";
  const by = n.byWindows ? OE_BY[n.why] || __("Docker's connections go through Windows.") : __("Docker uses its own way out, which is the quickest.");
  const what = n.why === "vpn" ? (n.vpn || []).join(", ") : n.why === "proxy" ? n.proxy : "";
  return `<div class="card oe" data-oe="network"><h2>${__("Network, VPN and proxy")}</h2>
    <p data-oe-way="${n.byWindows ? "windows" : "direct"}">${by}${what ? ` <span class="dim">(${esc(what)})</span>` : ""}</p>
    ${n.error ? `<p class="oe-why">${esc(n.error)}</p>` : ""}
    ${(n.roots || []).length ? `<details class="small"><summary>${__("Certificates taken from Windows: {0}", n.roots.length)}</summary><pre class="selectable oe-roots">${esc(n.roots.join("\n"))}</pre></details>` : ""}
    ${n.newRoots ? `<p class="oe-why" data-oe-roots>${__("Windows trusts certificates Docker does not know yet. It reads them when it starts.")} <button class="btn small" data-oe-restart ${ds.task ? "disabled" : ""}>${__("Restart Docker")}</button></p>` : ""}
    <div class="row"><label class="oe-net">${__("Docker's connections")} <select id="oe-ways">${Object.keys(OE_WAYS).map((w) => `<option value="${w}" ${w === n.way ? "selected" : ""}>${OE_WAYS[w]}</option>`).join("")}</select></label></div>
    <div class="row"><input type="text" id="oe-host" class="oe-host" spellcheck="false" placeholder="registry-1.docker.io" aria-label="${__("Address to check")}" value="${esc(OE.host)}">
      <button class="btn" data-oe-check ${OE.checking ? "disabled" : ""}>${OE.checking ? __("Checking…") : __("Check the network")}</button></div>
    ${n.check && !OE.checking ? oeCheckHTML(n.check) : ""}</div>`;
}

function oeCheckHTML(k) {
  const [what, how] = OE_NET[k.code] || OE_NET.engine, e = k.engine || {};
  const row = (name, s) => `<tr><td>${s && s.ok ? "✓" : "✗"} ${name}</td><td class="dim nowrap">${s && s.ms ? `${s.ms} ms` : ""}</td><td class="selectable">${esc(s && !s.ok ? s.error || "" : s && s.issuer ? __("certificate by {0}", s.issuer) : "")}</td></tr>`;
  return `<div class="oe-events" data-oe-check-code="${esc(k.code)}"><div class="oe-why"><b>${what}</b> ${how}</div>
    <h3>${esc(k.host)} · ${esc(new Date(k.at).toLocaleString())}</h3>
    <table class="grid">${row(__("Windows finds the name"), k.names)}${row(__("Windows opens the page"), k.web)}${row(__("Docker finds the name"), e.names)}${row(__("Docker opens the page"), e.web)}${row(__("Docker by its own way, without Windows"), e.direct)}</table>
    ${(k.overlaps || []).length ? `<p>${__("The VPN and a Docker network use the same addresses, so containers may not reach some addresses of the VPN: {0}. Other ones for Docker can be set with \"default-address-pools\" in daemon.json.", esc(k.overlaps.join(", ")))}</p>` : ""}</div>`;
}

async function oeCheck() {
  if (OE.checking) return;
  OE.checking = true;
  document.activeElement?.blur?.(); // the card is not drawn again while somebody is in it
  oePaint();
  try {
    const k = await api().CheckOwnEngineNetwork(OE.host);
    if (OE.data?.network) OE.data.network.check = k;
  } catch (e) { toast(__("The network was not checked"), String(e), "error"); }
  OE.checking = false;
  document.activeElement?.blur?.();
  oePaint();
}

function oeNapHTML() {
  const { pid, napAfter: after } = OE.data.status || {};
  if (!pid) return ""; // no helper answers
  const known = OE_NAPS[after] ? OE_NAPS : { [after]: __("After {0} minutes without use", after), ...OE_NAPS };
  return `<div class="row"><label class="oe-net">${__("Close it to free memory")} <select id="oe-nap">${Object.keys(known).map(Number).sort((a, b) => (a || Infinity) - (b || Infinity)).map((n) => `<option value="${n}" ${n === after ? "selected" : ""}>${known[n]}</option>`).join("")}</select></label></div>
    <p class="small dim">${__("Only while no container runs. The next docker command opens it again, which takes a few seconds.")}</p>`;
}

// Its card in the settings, where it is the engine Rıhtım uses.
function oeSettingsHTML() {
  if (!OE.data) { oeWant(); return ""; }
  if (Date.now() - OE.at > 2 * OE_EVERY) oeWant(); // what happened since it was read
  return `<div class="card oe" data-oe="settings"><h2>${__("Rıhtım's Docker engine <span class=\"hint\">Docker {0}, in a small Linux of its own</span>", esc(OE.data.version))}</h2>
    <p class="small dim">${__("It starts with Windows and goes on when Rıhtım is closed. Every program that uses Docker finds it; if Docker Desktop is installed later, it takes over.")}</p>
    ${oeVersionHTML()}${oeOutHTML()}${oeNapHTML()}${oeEventsHTML(OE.data)}
    <div class="row"><button class="btn danger" data-oe-remove ${ds.task ? "disabled" : ""}>${__("Remove from this computer…")}</button></div></div>${edHTML()}${oeBackupHTML()}${oeNetworkHTML()}`;
}

async function oeSetUp(anyway) {
  if (oeBusy()) return;
  OE.asked = true;
  OE.setup = null;
  oePaint();
  try { await (OE.data?.desktop ? api().SetUpOwnEngineBeside(!!anyway) : api().SetUpOwnEngine(!!anyway)); } catch (e) { toast(__("Could not start"), String(e), "error"); }
  OE.asked = false;
  return oeLoad();
}

/** The file is asked for first; without one nothing begins. */
async function oeFrom(call) {
  if (oeBusy() || OE.choosing) return;
  OE.choosing = true;
  document.activeElement?.blur?.();
  try { if (await call()) OE.setup = null; } catch (e) { toast(__("Could not start"), String(e), "error"); }
  OE.choosing = false;
  return oeLoad();
}

document.addEventListener("click", async (ev) => {
  const el = ev.target.closest("[data-oe-setup],[data-oe-start],[data-oe-remove],[data-oe-check],[data-oe-restart],[data-oe-update],[data-oe-back],[data-oe-file],[data-oe-update-file],[data-oe-save],[data-oe-load],[data-oe-read]");
  if (!el || el.disabled) return;
  if (el.dataset.oeSetup !== undefined) return oeSetUp(el.dataset.oeSetup === "anyway");
  if (el.dataset.oeFile !== undefined) return oeFrom(() => api().SetUpOwnEngineFrom(el.dataset.oeFile === "anyway"));
  if (el.dataset.oeUpdateFile !== undefined) return oeUpdate(false, true);
  if (el.dataset.oeStart !== undefined) return dsRun("Start Docker", () => api().DockerEngine("start", false)).then(oePaint);
  if (el.dataset.oeCheck !== undefined) return oeCheck();
  if (el.dataset.oeUpdate !== undefined) return oeUpdate(false);
  if (el.dataset.oeBack !== undefined) return oeUpdate(true);
  if (el.dataset.oeSave !== undefined) return oeBackUp();
  if (el.dataset.oeLoad !== undefined) return oeRestore();
  if (el.dataset.oeRead !== undefined) { OE.setup = null; el.blur?.(); await api().OwnEngineNotesRead(); return oeLoad(); }
  if (el.dataset.oeRestart !== undefined) return dsRun("Restart Docker", () => api().DockerEngine("restart", false)).then(oePaint);
  if (!(await askConfirm(__("Remove Rıhtım's Docker engine?"), __("Every image, container and volume in it is deleted, with the data in them. This cannot be undone.\n\nWSL and your other Linux distributions stay."), { ok: __("Remove"), danger: true }))) return;
  try { await api().RemoveOwnEngine(); } catch (e) { toast(__("Could not start"), String(e), "error"); }
});

document.addEventListener("input", (ev) => { if (ev.target.id === "oe-host") OE.host = ev.target.value; });
document.addEventListener("keydown", (ev) => { if (ev.target.id === "oe-host" && ev.key === "Enter") oeCheck(); });
document.addEventListener("change", async (ev) => {
  if (ev.target.id !== "oe-ways" && ev.target.id !== "oe-nap") return;
  try { await (ev.target.id === "oe-nap" ? api().OwnEngineNap(Number(ev.target.value)) : api().OwnEngineWay(ev.target.value)); } catch (e) { toast(__("The setting was not changed"), String(e), "error"); }
  ev.target.blur();
  return oeLoad();
});
document.addEventListener("toggle", (ev) => { if (ev.target.classList?.contains("oe-said")) OE.open = ev.target.open; }, true);

if (window.runtime) {
  window.runtime.EventsOn("engine:setup", (s) => {
    OE.setup = s;
    if (OE.data) OE.data.busy = !s.problem;
    oePaint();
  });
  window.runtime.EventsOn("task:done", (t) => {
    if (!["Set up Docker", "Copy to Rıhtım's Docker engine", "Set up the docker command", "Remove Rıhtım's Docker engine", "Update Rıhtım's Docker engine", "Go back to the Docker before", "Back up Rıhtım's Docker engine", "Restore Rıhtım's Docker engine from a backup", "Finish what was cut short in Rıhtım's Docker engine", "Give Docker's unused room back to Windows", "Move Docker's disk to another drive", "Start Docker", "Stop Docker", "Restart Docker"].includes(t.title)) return;
    oeLoad().then(() => { if (typeof dsLoad === "function" && dk.tab === "settings") dsLoad(); dkLoadInfo().then(oePaint); });
  });
}
