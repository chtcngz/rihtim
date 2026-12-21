// ui-stub.js: stands in for the desktop app's Go side (window.go.main.App, window.runtime) when
// ui-cdp.mjs --bench serves the real frontend to a Chromium browser. It replays data captured from the
// real engine by the harness (capture scenario): the collector's snapshot, images and volumes,
// networks, and a heavy container's real log lines, at the rates the back end sends them.
(() => {
  const get = (p) => { const x = new XMLHttpRequest(); x.open("GET", p, false); x.send(); return x.responseText; };
  const snap0 = JSON.parse(get("/__data/capture-snapshot.json"));
  const objects = JSON.parse(get("/__data/capture-objects.json"));
  const networks = JSON.parse(get("/__data/capture-networks.json"));
  const logBodies = get("/__data/capture-logger.txt").split("\n").filter(Boolean).map((l) => l.slice(l.indexOf(" ") + 1));
  const cfg = window.__benchCfg = { pushMs: 2500, rate: 300 };

  const listeners = {};
  const emit = (name, data) => (listeners[name] || []).slice().forEach((f) => { try { f(data); } catch (e) { console.error(e); } });
  window.runtime = {
    EventsOn(n, f) { (listeners[n] ||= []).push(f); return () => { listeners[n] = listeners[n].filter((x) => x !== f); }; },
    EventsOnMultiple(n, f) { return this.EventsOn(n, f); },
    EventsOff(n) { delete listeners[n]; },
    EventsEmit: emit,
    ClipboardGetText: async () => "", ClipboardSetText: async () => true, WindowSetBackgroundColour() {}, BrowserOpenURL() {},
  };
  window.__emit = emit;

  // The snapshot pushed as the collector would: stats and status strings move a little each time.
  let pushes = 0;
  const nextSnap = () => {
    pushes++;
    const s = structuredClone(snap0);
    s.timestamp = new Date().toISOString();
    for (const st of s.stats) { st.cpu = Math.random() * 5; st.memory = Math.round(st.memory * (0.95 + Math.random() * 0.1)); }
    for (const c of s.containers) if (c.state === "running") c.status = `Up ${pushes + 3} minutes`;
    return s;
  };
  setInterval(() => { if (cfg.pushMs) emit("docker:snapshot", nextSnap()); }, 2500);

  // Logs: real lines with new stamps, every 100 ms, as FollowLogs batches them.
  const follows = new Map();
  let li = 0;
  const stamp = () => { const d = new Date(); return d.toISOString().replace("Z", String(Math.floor(Math.random() * 1e6)).padStart(6, "0") + "Z"); };
  const lineOf = () => stamp() + " " + logBodies[li++ % logBodies.length];
  function follow(lid, id, project, tail) {
    const noisy = snap0.containers.filter((c) => c.project === "rihtim-perf-noisy");
    const sources = project
      ? noisy.map((c) => ({ id: c.id, name: c.service, running: c.state === "running", heavy: c.service.startsWith("logger") }))
      : [{ id, name: (snap0.containers.find((c) => c.id === id) || {}).name || id, running: true, heavy: true }];
    const first = [];
    for (const s of sources) for (let i = 0; i < Math.min(tail, s.heavy ? tail : 20); i++) first.push({ src: s.name, line: lineOf() });
    setTimeout(() => emit("dklogs:batch", { id: lid, lines: first.slice(-tail), sources: sources.map(({ heavy, ...x }) => x) }), 30);
    const per = Math.round(cfg.rate / 10);
    const t = setInterval(() => {
      const lines = [];
      for (const s of sources) {
        if (s.heavy) for (let i = 0; i < per; i++) lines.push({ src: s.name, line: lineOf() });
        else if (Math.random() < 0.05) lines.push({ src: s.name, line: stamp() + " boom" });
      }
      emit("dklogs:batch", { id: lid, lines });
    }, 100);
    follows.set(lid, t);
  }

  const host = {
    cpu: 12, memUsed: 9e9, memTotal: 32e9, swapUsed: 0, swapTotal: 0, netRx: 1000, netTx: 1000, diskRead: 0, diskWrite: 0,
    info: { cpuModel: "bench", cores: 16, threads: 32, uptime: 3600, name: "bench", platform: "windows" }, processes: [], disks: [],
  };
  const answers = {
    Workspace: { error: "no workspace (bench)", root: "" }, Workspaces: [], Status: [], Tasks: [], Stats: {},
    DockerSnapshot: () => nextSnap(), DockerContainers: () => snap0.containers, DockerObjects: objects, DockerNetworks: networks,
    DockerInfo: snap0.info, DockerDiskUsage: snap0.diskUsage || [], DockerImageMeta: {}, DockerQuickLinks: [], HostSnapshot: host,
    DockerContexts: [], ActiveDockerContext: { id: "local", name: "Local Engine", type: "local" }, Extensions: [], DomainsState: {},
    DockerFollowLogs: (lid, id, project, tail) => follow(lid, id, project, tail),
    StopLogs: (lid) => { clearInterval(follows.get(lid)); follows.delete(lid); },
  };
  window.go = { main: { App: new Proxy({}, {
    get: (_, name) => async (...args) => {
      const a = answers[name];
      return typeof a === "function" ? a(...args) : a === undefined ? null : structuredClone(a);
    },
  }) } };
})();
