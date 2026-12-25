// Keep UI metadata separate from the allowlist and write checks in Go.
// [operation, label, fields, writes, example, heading]
function nsCatalog() {
  return [
    [__("Streams"), [
      ["streams", __("All streams")],
      ["stream", __("Stream details"), "stream"],
      ["subjects", __("Subjects"), "stream filter offset"],
      ["consumers", __("Consumers"), "stream offset"], ["consumer", __("Consumer details"), "stream consumer"],
      ["browse", __("Browse messages"), "stream sequence filter", false, "", __("Messages")],
      ["message", __("Message by sequence"), "stream sequence"],
      ["account", __("Account limits"), "", false, "", __("Account")],
    ]],
    [__("Server"), [
      ["VARZ", __("General")], ["HEALTHZ", __("Health")], ["JSZ", "JetStream"],
      ["CONNZ", __("Connections"), "offset"], ["SUBSZ", __("Subscriptions"), "offset"],
      ["ACCOUNTZ", __("Accounts")], ["identity", __("Account identity")],
      ["ROUTEZ", __("Cluster routes"), "", false, "", __("Topology")], ["GATEWAYZ", __("Gateways")], ["LEAFZ", __("Leaf nodes")],
    ]],
    [__("Messaging"), [
      ["live", __("Live sample"), "subject"],
      ["advisories", __("JetStream events")],
      ["publish", __("Publish (Core)"), "subject payload", true, "", __("Send")],
      ["request", __("Request and reply"), "subject payload", true],
      ["send", __("Publish to a stream"), "stream subject msgid last payload", true],
      ["replay", __("Republish one payload"), "stream sequence dest subject msgid destLast", true],
    ]],
    ["KV", [
      ["keys", __("Keys"), "bucket offset"],
      ["key", __("Latest revision"), "bucket key"],
      ["history", __("History"), "bucket key sequence"],
      ["putKey", __("Set a value"), "bucket key revision payload", true, "", __("Change")],
      ["createKV", __("Create bucket"), "bucket history", true],
      ["deleteKey", __("Delete key"), "bucket key revision", true],
      ["purgeKey", __("Delete key and history"), "bucket key revision", true],
    ]],
    [__("Objects"), [
      ["objects", __("Object index"), "bucket offset"],
      ["object", __("Read and verify"), "bucket object"],
      ["putObject", __("Put or replace"), "bucket object payload", true, "", __("Change")],
      ["createBucket", __("Create bucket"), "bucket", true],
      ["deleteObject", __("Delete object"), "bucket object", true],
    ]],
    [__("Manage"), [
      ["snapshot", __("Take a snapshot"), "stream", false, "", __("Backup")],
      ["restore", __("Restore a snapshot"), "stream", true],
      ["createStream", __("Create stream"), "stream json", true, '{"subjects":["orders.>"],"storage":"file"}', __("Stream")],
      ["updateStream", __("Change description"), "stream json", true, '{"description":""}'],
      ["streamLeader", __("Move stream leader"), "stream", true],
      ["limits", __("Retention limits"), "stream json", true, '{"max_msgs":10000}'],
      ["deleteMessage", __("Delete one message"), "stream sequence", true],
      ["purge", __("Delete all messages"), "stream last", true],
      ["deleteStream", __("Delete stream"), "stream", true],
      ["createConsumer", __("Create pull consumer"), "stream consumer json", true, '{"max_ack_pending":100}', __("Consumer")],
      ["updateConsumer", __("Update consumer"), "stream consumer json", true, '{"max_ack_pending":100}'],
      ["pauseConsumer", __("Pause consumer"), "stream consumer until", true],
      ["resumeConsumer", __("Resume consumer"), "stream consumer", true],
      ["consumerLeader", __("Move consumer leader"), "stream consumer", true],
      ["resetConsumer", __("Reset position"), "stream consumer sequence", true],
      ["deleteConsumer", __("Delete consumer"), "stream consumer", true],
      ["removePeer", __("Retire offline peer"), "server peerID", true, "", __("Cluster")],
    ]],
  ];
}

const nsDanger = new Set(["limits", "deleteMessage", "purge", "deleteStream", "resetConsumer", "deleteConsumer", "removePeer", "deleteKey", "purgeKey", "deleteObject"]);

// Explicit whitelist. A saved profile is an endpoint, never a login or write grant.
function nsProfile(p) {
  return { host: p.host, port: p.port, domain: p.domain, tls: p.tls, first: p.first };
}

function nsFactName(key) {
  const names = {
    "config.subjects": __("Subjects"), "state.messages": __("Messages"), "state.bytes": __("Size"),
    "state.first_seq": __("First sequence"), "state.last_seq": __("Last sequence"), "state.consumer_count": __("Consumers"),
    "config.storage": __("Storage"), "config.retention": __("Retention"), "config.num_replicas": __("Replicas"), "cluster.leader": __("Leader"),
    "config.max_msgs": __("Message limit"), "config.max_bytes": __("Byte limit"), "config.max_age": __("Age limit"), "config.description": __("Description"),
    "num_pending": __("Not yet delivered"), "num_ack_pending": __("Waiting for ack"), "num_redelivered": __("Redelivered"), "num_waiting": __("Waiting pulls"),
    "delivered.stream_seq": __("Delivered, stream sequence"), "delivered.consumer_seq": __("Delivered, consumer sequence"),
    "ack_floor.stream_seq": __("Acked up to, stream sequence"), "ack_floor.consumer_seq": __("Acked up to, consumer sequence"),
    "paused": __("Paused"), "config.filter_subject": __("Subject filter"), "config.ack_policy": __("Ack policy"),
    "config.max_ack_pending": __("Ack limit"), "config.ack_wait": __("Ack wait"),
    "stop": __("Stopped by"), "client_dropped": __("Dropped here"), "slow_consumer": __("Too slow for the traffic"),
    "seq": __("Sequence"), "duplicate": __("Already stored before"),
  };
  return names[key] || key;
}

// What one looks at first, read like a gauge. The rest is configuration.
const nsGauges = ["state.messages", "state.bytes", "state.first_seq", "state.last_seq", "state.consumer_count", "num_pending", "num_ack_pending", "num_redelivered", "num_waiting"];

function nsFacts(facts) {
  const show = ({ key, value }) => {
    if (key === "state.bytes") return `<span title="${esc(value)} B">${esc(nsBytes(value))}</span>`;
    if (/^config\.max_(msgs|bytes)$/.test(key) && value === "-1" || key === "config.max_age" && value === "0") return __("No limit");
    if (key === "config.max_age" || key === "config.ack_wait") return `<span title="${esc(value)} ns">${esc(nsDuration(value))}</span>`;
    if (value === "true") return __("Yes");
    if (value === "false") return __("No");
    return nsNum(value);
  };
  const value = f => show(f) + (f.cut ? `… <span class="ns-dim">${__("Cut here, see the raw answer.")}</span>` : "");
  const gauges = facts.filter(f => nsGauges.includes(f.key)), rest = facts.filter(f => !nsGauges.includes(f.key));
  return `${gauges.length ? `<dl class="ns-gauges">${gauges.map(f => `<div><dt>${esc(nsFactName(f.key))}</dt><dd>${value(f)}</dd></div>`).join("")}</dl>` : ""}<dl class="kv ns-facts">${rest.map(f => `<dt>${esc(nsFactName(f.key))}</dt><dd>${value(f)}</dd>`).join("")}</dl>`;
}

// One record is a line that opens. Bodies are text only and say when they are
// not the whole content.
function nsRows(rows, single) {
  // One width for every number keeps the columns in line.
  const digits = Math.max(0, ...rows.map(r => (r.seq || "").length));
  return `<div class="ns-msgs ${digits ? "" : "ns-noseq"} ${single ? "ns-single" : ""}" style="--seq:${digits + 1}ch">${rows.map((r, i) => {
    const gone = /^(DEL|PURGE|MARKER)\b/.test(r.operation || "");
    const body = r.binary ? `<p class="ns-dim">${__("Binary content. Save it to a file or see the raw answer.")}</p>`
      : r.size === "0" ? `<p class="ns-dim">${gone ? __("Deleted. No content.") : __("Empty content.")}</p>`
      : `<pre>${esc(r.body)}</pre>${r.cut ? `<p class="ns-dim">${__("Only the beginning is shown.")}</p>` : ""}`;
    return `<details class="ns-msg" ${single ? "open" : ""}><summary>
      ${r.seq ? `<span class="ns-seq">${esc(r.seq)}</span>` : ""}
      <span class="ns-subject">${esc(r.subject)}${r.operation ? ` <span class="pill ${gone ? "down" : ""}">${esc(r.operation)}</span>` : ""}</span>
      ${single ? "" : `<span class="ns-peek">${r.binary ? __("Binary") : esc(r.body.slice(0, 160))}</span>`}
      <span class="ns-when">${nsTime(r.time)}</span><span class="ns-size" title="${esc(r.size)} B">${esc(nsBytes(r.size))}</span></summary>
      <div class="ns-body-view">${r.headers ? `<pre class="ns-headers">${esc(r.headers)}</pre>` : ""}${r.headerNote ? `<p class="ns-dim">${r.headerNote === "cut" ? __("Only the beginning of the headers is shown. See the raw answer.") : __("The headers are not text. See the raw answer.")}</p>` : ""}${body}
      ${!single && r.seq ? `<button type="button" class="btn small-btn" data-ns-message="${i}">${__("Open message")}</button>` : ""}</div></details>`;
  }).join("")}</div>`;
}

function natsWorkspace(root, go = false) {
  // target: the container the server runs in, where it is known (panels.js shows the studio on its page).
  // found: its login was found, so it can be connected to again without asking.
  const model = nsActive = { conn: null, busy: false, target: go.id || "", found: false };
  const again = () => renderNATS(root.closest(".ns-pane") || $("#main"), true);
  const current = () => nsActive === model && root.isConnected;
  const ask = (name, label, value = "", type = "text", extra = "") =>
    `<label data-ns-field="${name}">${label}<input name="${name}" type="${type}" value="${esc(value)}" autocomplete="off" spellcheck="false" ${extra}></label>`;
  const check = (name, label) => `<label class="ns-check" data-ns-field="${name}"><input type="checkbox" name="${name}">${label}</label>`;
  const profileKey = "rihtim.nats.endpoints.v1";
  let profiles = [];
  try {
    const saved = JSON.parse(localStorage.getItem(profileKey) || "[]");
    if (Array.isArray(saved)) profiles = saved.slice(0, 32).filter(x => x && typeof x.host === "string").map(nsProfile);
  } catch {}
  root.innerHTML = `<form class="ns-connect" autocomplete="off">
    <div class="ns-ends"></div>
    <div class="ns-row">${ask("host",__("Host"),"127.0.0.1","text","required")}${ask("port",__("Port"),"4222","number",'required min="1" max="65535"')}
      ${ask("domain",__("JetStream domain (optional)"))}</div>
    <div class="ns-row"><label data-ns-field="login">${__("Sign in with")}<select name="login">
        <option value="">${__("Nothing (anonymous)")}</option><option value="user">${__("User and password")}</option>
        <option value="token">${__("Token")}</option><option value="creds">${__("Credentials file")}</option>
        <option value="found" hidden disabled>${__("Found in the workspace")}</option></select></label>
      ${ask("user",__("User"))}${ask("password",__("Password"),"","password")}
      ${ask("token",__("Token"),"","password")}${ask("creds",__("Path of the .creds file"))}<button type="button" class="btn" data-ns-pick>${__("Choose file…")}</button></div>
    <div class="ns-ends ns-files" hidden></div>
    <div class="ns-row">${check("tls",__("Use TLS"))}${check("first",__("TLS handshake first"))}</div>
    <div class="ns-row" data-ns-tls>${ask("ca",__("CA certificate path (optional)"))}${ask("cert",__("Client certificate path (optional)"))}${ask("key",__("Client key path (optional)"))}</div>
    <p class="ns-hint ns-remote" hidden>${__("Remote hosts require TLS.")}</p>
    <div class="ns-row ns-go">${check("write",__("Allow changes in this session"))}<span class="ns-gap"></span>
      <button type="button" class="btn" data-ns-save>${__("Save endpoint")}</button>
      <button class="btn primary" type="submit">${__("Connect")}</button></div>
    <p class="ns-hint">${__("Reading is the default. Saved endpoints never include sign-in details or permission to change.")}</p></form>
    <div class="ns-content" aria-live="polite"></div>`;
  const form = root.querySelector("form"), fields = form.elements, content = root.querySelector(".ns-content"), ends = root.querySelector(".ns-ends"), files = root.querySelector(".ns-files");
  const field = k => fields.namedItem(k);
  const wrap = k => form.querySelector(`[data-ns-field="${k}"]`);
  const secrets = ["user","token","password","creds","cert","key","ca"];
  const loopback = h => /^(127\.|::1$|localhost$)/i.test(h.trim());
  function sync() {
    const login=field("login").value, tls=field("tls").checked;
    for (const [k,on] of [["user",login==="user"],["password",login==="user"],["token",login==="token"],["creds",login==="creds"],["first",tls]]) wrap(k).hidden=!on;
    form.querySelector("[data-ns-pick]").hidden=login!=="creds";
    files.hidden=login!=="creds"||!files.childElementCount;
    form.querySelector("[data-ns-tls]").hidden=!tls;
    form.querySelector(".ns-remote").hidden=tls||!field("host").value.trim()||loopback(field("host").value);
  }
  let inside = {};
  const profile = () => {
    const p = Object.fromEntries(new FormData(form));
    const login = p.login;
    delete p.login;
    for (const k of ["tls","first","write"]) p[k] = field(k).checked;
    // Only what is on screen is sent.
    if (login!=="user") p.user=p.password="";
    if (login!=="token") p.token="";
    if (login!=="creds") p.creds="";
    // A path in a container is no path of this computer once it was edited.
    p.credsIn = p.creds && p.creds===inside.path ? inside.container : "";
    if (!p.tls) { p.first=false; p.ca=p.cert=p.key=""; }
    p.host = p.host.trim();
    if (!p.tls && /^localhost$/i.test(p.host)) p.host="127.0.0.1";
    p.port = field("port").valueAsNumber;
    return p;
  };
  // Another endpoint must not receive this one's secrets.
  for (const key of ["host","port","domain","tls","first"]) {
    field(key).addEventListener("input", () => {
      for (const secret of secrets) field(secret).value="";
      field("write").checked=false;
      if (key==="host"||key==="port") pick(null);
      ends.querySelectorAll(".on").forEach(b=>b.classList.remove("on"));
      sync();
    });
  }
  field("login").onchange=()=>{for(const k of ["user","password","token","creds"])field(k).value="";sync();if(field("login").value==="creds")listFiles();};
  let candidates = [], container = null, touched = false;
  // The .creds files of the workspace's folder. One known to be the server's was tried already, so a click
  // is the developer's word that the file is this server's.
  async function listFiles() {
    const at=container;
    const list=await api().NATSCredsFiles(at?.id||"").catch(()=>[])||[];
    if (!current() || model.conn || container!==at) return [];
    files.innerHTML=list.length?`<div class="ns-end"><span class="ns-label">${__("Found in the workspace")}</span><div>`+list.map(f=>{
      const notes=[f.system&&__("system account"),f.expired&&__("expired")].filter(Boolean).join(", ");
      return `<button type="button" class="chip" data-ns-creds="${esc(f.path)}" data-ns-in="${esc(f.container||"")}" title="${esc(f.container?f.name:f.path)}${f.user?` · ${__("User")} ${esc(f.user)}`:""}">${esc(f.name)}${notes?` (${esc(notes)})`:""}</button>`;
    }).join("")+"</div></div>":"";
    sync();
    return list;
  }
  const useFile=(path,container="")=>{
    touched=true;
    field("creds").value=path;
    inside=container?{path,container}:{};
    files.querySelectorAll("[data-ns-creds]").forEach(b=>b.classList.toggle("on",b.dataset.nsCreds===path&&b.dataset.nsIn===container));
  };
  files.onclick=ev=>{
    const file=ev.target.closest("[data-ns-creds]");
    if (!file) return;
    useFile(file.dataset.nsCreds,file.dataset.nsIn);
    if (container) return connect();
    form.querySelector('[type="submit"]').focus();
  };
  form.querySelector("[data-ns-pick]").onclick=async()=>{
    const path=await api().NATSPickCreds().catch(()=>"");
    if (path && current()) useFile(path);
  };
  // The backend connects to a container (NATSOpenIn): at its own address, published here or not, with a
  // login it looks for in its workspace. Neither comes here.
  function pick(candidate) {
    container = candidate;
    // A port that is not published is no address of this computer to show or to save.
    for (const el of [wrap("host"),wrap("port"),root.querySelector("[data-ns-save]")]) el.hidden = !!candidate && !candidate.port;
    const found = field("login").querySelector('[value="found"]');
    found.hidden = found.disabled = !candidate;
    if (candidate) field("login").value = "found";
    else if (field("login").value === "found") field("login").value = "";
  }
  function choices(chosen) {
    const chip=(id,label,title)=>`<button type="button" class="chip ${id===chosen?"on":""}" data-ns-end="${id}" title="${esc(title)}">${esc(label)}</button>`;
    ends.innerHTML=(candidates.length?`<div class="ns-end"><span class="ns-label">${__("Found in Docker")}</span><div>`+candidates.map((p,i)=>chip("d"+i,p.port?`${p.name} :${p.port}`:p.name,p.port?"127.0.0.1:"+p.port:__("Its port is not published: Rıhtım reaches it over its Docker network."))).join("")+chip("other",__("Another address"),__("Enter a host and port"))+"</div></div>":"")+
      (profiles.length?`<div class="ns-end"><span class="ns-label">${__("Saved endpoints")}</span><div>`+profiles.map((p,i)=>{
        const name=`${p.host}:${p.port}${p.domain?" / "+p.domain:""}${p.tls?" TLS":""}`;
        return `<span class="ns-saved">${chip("p"+i,name,name)}<button type="button" class="icon-btn" data-ns-forget="${i}" title="${__("Forget")}" aria-label="${__("Forget")} ${esc(name)}">×</button></span>`;
      }).join("")+"</div></div>":"");
    ends.hidden=!candidates.length&&!profiles.length;
  }
  ends.onclick=ev=>{
    const forget=ev.target.closest("[data-ns-forget]"), end=ev.target.closest("[data-ns-end]");
    if(forget)return save(profiles.filter((_,i)=>i!==Number(forget.dataset.nsForget)));
    if(!end)return;
    touched=true;
    const key=end.dataset.nsEnd;
    if (key==="other") {
      form.reset();
      pick(null);
      sync();
      choices(key);
      return field("host").focus();
    }
    choose(key);
    // A server in Docker is connected to at once, to read. A saved endpoint may need a login.
    if (container) return connect();
    form.querySelector('[type="submit"]').focus();
  };
  function choose(key) {
    const i=Number(key.slice(1));
    const p=key[0]==="p"?profiles[i]:{host:"127.0.0.1",port:candidates[i].port||4222};
    form.reset();
    for (const k of ["host","port","domain"]) field(k).value = p[k] || "";
    for (const k of ["tls","first"]) field(k).checked = !!p[k];
    pick(key[0]==="d"&&candidates[i].id?candidates[i]:null);
    sync();
    choices(key);
  }
  choices();
  sync();
  form.addEventListener("input", () => { touched = true; });
  const say=text=>{content.innerHTML=`<p class="note">${esc(text)}</p>`;};
  const waiting=on=>{
    form.hidden=on;
    root.classList.toggle("ns-connected",on);
    if (on) content.innerHTML=loadingNote(__("Connecting…"));
  };
  if (go) { model.busy=true; waiting(true); }
  api().NATSCandidates().catch(() => []).then(list => {
    if (!current()) return;
    if (go) { model.busy=false; waiting(false); content.replaceChildren(); }
    candidates = list || [];
    // The one that is meant: asked for, else the workspace's only one, else the only one there is.
    // Between several nothing is guessed, and nothing is changed where the developer is typing already.
    const own = candidates.filter(c => c.workspace), few = own.length ? own : candidates;
    const meant = go.id ? candidates.find(c => c.id && (c.id.startsWith(go.id) || go.id.startsWith(c.id))) : few.length === 1 ? few[0] : null;
    if (meant && !touched && !model.busy) {
      choose("d" + candidates.indexOf(meant));
      field("write").checked = !!go.write;
      if (go) return connect();
    } else choices();
    if (go) say(go.id ? __("This server cannot be reached: it stopped, or its Docker is on another computer. Start it, or enter its address.")
      : few.length > 1 ? __("More than one NATS is running. Choose the one to open.")
      : __("No running NATS was found in Docker. Start it, or enter its address."));
  });
  function save(list,chosen) {
    try { localStorage.setItem(profileKey, JSON.stringify(list)); profiles = list; choices(chosen); }
    catch { problem(__("Could not save endpoint.")); }
  }
  const problem=text=>{content.innerHTML=`<p class="note error" role="alert">${esc(text)}</p>`;};
  root.querySelector("[data-ns-save]").onclick = () => {
    const p = nsProfile(profile());
    if (!/^[a-zA-Z0-9.:-]+$/.test(p.host) || !/^[a-zA-Z0-9_-]*$/.test(p.domain) || !(p.port >= 1 && p.port <= 65535)) return problem(__("Check the host, port and domain."));
    content.replaceChildren();
    save([p, ...profiles.filter(x => JSON.stringify(x)!==JSON.stringify(p))].slice(0,32),"p0");
  };
  form.onsubmit = ev => { ev.preventDefault(); return connect(); };
  async function connect() {
    if (model.busy) return;
    const p=profile(), within=container, found=!!within&&field("login").value==="found";
    if (!within && !p.tls && !loopback(p.host)) { sync(); field("tls").focus(); return; }
    model.busy=true;
    waiting(true);
    try {
      const conn=within?await api().NATSOpenIn(within.id,found,p):await api().NATSOpen(p);
      if (!current()) { await api().NATSClose(conn.id); return; }
      model.conn=conn;
      model.found=found;
      model.target=(within||loopback(p.host)&&candidates.find(c=>c.port===p.port))?.id||"";
      form.reset();
      connected(conn);
      if (typeof natsMoved === "function") natsMoved();
    } catch (e) {
      if (current()) {
        const refused=nsCode(e)==="auth";
        if (found && refused) field("login").value="creds";
        const list=found && refused ? await listFiles() : [];
        if (!current()) return;
        waiting(false);
        if (found && refused) {
          if (list.length) return problem(__("No login that is known to be this server's works. Choose its .creds file, or another way to sign in."));
          field("login").value="user";
          sync();
          problem(__("No login that works was found in the workspace. Enter it here."));
          field("user").focus();
        } else problem(p.creds && refused ? __("The server refused this .creds file. It may be another server's, or expired.") : natsProblem(e));
      }
    } finally { if (!model.conn) model.busy=false; }
  }

  function connected(conn) {
    const groups=nsCatalog();
    content.removeAttribute("aria-live");
    content.innerHTML=`<div class="ns-top ${conn.write?"ns-armed":""}"><div class="ns-bar">
      <strong>${esc(conn.address)}</strong>
      <span class="pill ${conn.write?"paused":""}">${conn.write ? __("Changes allowed") : __("Read only")}</span>
      <span class="ns-dim">${__("Account")} ${esc(conn.account || __("Unknown"))}</span>
      <details class="ns-about"><summary>${__("Connection details")}</summary><dl class="kv">
        <dt>${__("Server")}</dt><dd>${esc(conn.name)} v${esc(conn.version)}</dd><dt>${__("Server ID")}</dt><dd>${esc(conn.serverID)}</dd>
        <dt>${__("Cluster")}</dt><dd>${esc(conn.cluster || "—")}</dd><dt>${__("JetStream domain")}</dt><dd>${esc(conn.domain || __("Default"))}</dd></dl></details>
      <span class="ns-gap"></span>${model.found&&!conn.write?`<button class="btn" data-ns-write title="${__("Connects again, with changes allowed until you disconnect.")}">${__("Allow changes")}</button>`:""}<button class="btn" data-ns-close>${__("Disconnect")}</button></div>
      <div class="tabs ns-tabs" role="tablist">${groups.map(([title],i)=>`<button type="button" class="tab" role="tab" data-ns-tab="${i}">${title}</button>`).join("")}</div></div>
      <div class="ns-split"><nav class="ns-ops" aria-label="${__("Operations")}"></nav>
      <div class="ns-work"><div class="ns-op"></div><div class="ns-feedback" aria-live="polite"></div></div></div>
      <datalist id="ns-streams"></datalist><datalist id="ns-kv"></datalist><datalist id="ns-obj"></datalist>`;
    const nav=content.querySelector(".ns-ops"), op=content.querySelector(".ns-op"), out=content.querySelector(".ns-feedback");
    const tabs=[...content.querySelectorAll("[data-ns-tab]")];
    const about=content.querySelector(".ns-about");
    content.onclick=e=>{if(!about.contains(e.target))about.open=false;};
    content.querySelector("[data-ns-close]").onclick=again;
    const arm=content.querySelector("[data-ns-write]");
    if (arm) arm.onclick=()=>renderNATS(root.closest(".ns-pane")||$("#main"),true,{id:model.target,write:true});
    const labels={
      server:__("Server name"),peerID:__("Peer ID"),
      stream:__("Stream"),bucket:__("Bucket"),consumer:__("Consumer"),object:__("Object"),key:__("Key"),subject:__("Subject"),until:__("Until (UTC)"),
      msgid:__("Message ID"),sequence:__("Sequence"),filter:__("Subject filter (optional)"),offset:__("Skip"),
      last:__("Expected last sequence"), dest:__("Destination stream"),destLast:__("Destination last sequence"),
      history:__("Revisions to keep (1–64)"),revision:__("Current revision (0 if new)"),json:"JSON",payload:__("Content"),
    };
    const mapping={server:"name",peerID:"subject",bucket:"stream",consumer:"name",key:"name",object:"name",msgid:"name",revision:"sequence",history:"sequence",filter:"subject",last:"sequence",dest:"body",destLast:"offset",payload:"body",json:"body",until:"body"};
    const values={sequence:"1",offset:"0",history:"5"};
    const kept=["stream","bucket","consumer","key","object","subject"];
    // Everything else belongs to one reading. Carried on, a sequence or filter
    // would silently hide records from the next one.
    let once={}, seen={};
    // An input drops line breaks, and the name without them is another name.
    const shown=v=>String(v).replace(/\r\n|\r|\n/g,"⏎");
    const optional=["filter","payload"];
    const numeric=["sequence","offset","last","destLast","history","revision"];
    const newID=()=>crypto.randomUUID?.()||Date.now()+"-"+Math.random().toString(36).slice(2);
    const find=id=>{
      for(let i=0;i<groups.length;i++){const j=groups[i][1].findIndex(o=>o[0]===id);if(j>=0)return [i,j];}
    };
    const open=(id,set={})=>{once={};for(const k in set)(kept.includes(k)?values:once)[k]=set[k];const f=show(...find(id));if(f?.checkValidity())f.requestSubmit();};
    let timer=0;
    const clear=()=>{clearInterval(timer);out.classList.remove("ns-stale");out.replaceChildren();};

    function show(i,index=0) {
      if (model.busy) return;
      clear();
      const options=groups[i][1], [action,label,spec="",write,example]=options[index];
      tabs.forEach((b,j)=>{b.classList.toggle("active",i===j);b.setAttribute("aria-selected",String(i===j));});
      const guard=j=>nsDanger.has(options[j][0])&&j>0&&!options[j][5]&&!nsDanger.has(options[j-1][0]);
      nav.innerHTML=options.map(([id,name,,w,,heading],j)=>`${heading?`<span class="ns-label">${heading}</span>`:""}
        <button type="button" data-ns-op="${id}" class="${j===index?"on":""} ${nsDanger.has(id)?"ns-risk":""} ${guard(j)?"ns-guard":""}" ${j===index?'aria-current="true"':""}
          ${w&&!conn.write?`title="${__("Connect again with changes allowed to use this.")}"`:""}>${name}${w&&!conn.write?'<span class="ns-lock" aria-hidden="true">⊘</span>':""}</button>`).join("");
      nav.querySelectorAll("[data-ns-op]").forEach((b,j)=>b.onclick=()=>show(i,j));
      const names=spec.split(" ").filter(Boolean);
      let note="";
      if (action==="limits") note=__("Messages may expire immediately. Set max_msgs, max_bytes, max_age (ns) or max_msgs_per_subject.");
      if (action==="resetConsumer") note=__("NATS 2.15+ only. Stop readers. Reset can skip or redeliver messages.");
      if (action==="removePeer") note=__("System account on the metadata leader only. Verify the offline name and peer ID in JSZ. Removal affects the entire cluster. Streams kept as a single replica on this peer are lost. NATS can recreate them empty under the same name.");
      if (action==="snapshot") note=__("New file only · 64 MiB max. Includes messages and consumers. Store privately.");
      if (action==="restore") note=__("Trusted Studio archives only. The stream must not exist.");
      if (i===1) note=__("System account permissions may be required. Responses cover the connected node.");
      if (action==="live"||action==="advisories") note=__("4 seconds · 50 messages · 512 KiB. Gaps are possible. A subscription can affect no-responders behavior.");
      if (action==="replay") note=__("One payload only. Original headers and reply subject are excluded.");
      if (action==="publish") note=__("Core messages are not stored. Nobody receives them unless a subscriber is listening.");
      if (action==="objects") note=__("The index includes deletion markers. Select an object to verify its status.");
      if (action==="createConsumer") note=__("Use \"deliver_policy\":\"by_start_sequence\" and \"opt_start_seq\" to read from a sequence with a new consumer.");
      if (action==="deleteConsumer") note=__("Removing interest can also delete messages. Take a snapshot first.");
      if (action==="purge"||action==="deleteStream") note=__("This can erase all messages. Take a snapshot first.");
      if (action==="keys") note=__("Subjects can include deleted keys. Check the latest revision.");
      if (action==="deleteStream") note+=" "+__("For a moment before the deletion the stream takes no new messages. If one arrived since the preview, nothing is deleted.");
      if (["limits","resetConsumer","deleteConsumer","deleteStream","deleteMessage","purge"].includes(action)) note+=" "+__("File streams require a current snapshot from this session. Memory streams cannot be backed up.");
      const blocked=write&&!conn.write;
      if (blocked) note=conn.account?__("Connect again with changes allowed to use this."):__("Writes blocked. This session could not verify the account.");
      const lists={stream:"ns-streams",dest:"ns-streams",bucket:i===4?"ns-obj":"ns-kv"};
      const given=once;
      once={};
      if(seen.last&&seen.stream===values.stream)given.last??=seen.last;
      const start={msgid:newID(),until:new Date(Date.now()+3600e3).toISOString().slice(0,19)+"Z"};
      const input=k=>k==="json"||k==="payload"
        ? `<label class="ns-body">${labels[k]}<textarea name="${k}" rows="4" spellcheck="false" ${k==="json"?"required":""}>${esc(example||"")}</textarea></label>`
        : ask(k,labels[k],shown(write&&k==="sequence"?"":given[k]??values[k]??start[k]??""),"text",`${optional.includes(k)?"":"required"} ${lists[k]?`list="${lists[k]}"`:""} ${numeric.includes(k)?'inputmode="numeric" pattern="[0-9]+"':""}`);
      op.innerHTML=`<form class="${write?"":"ns-reads"}"><fieldset><h2>${label}</h2>
        ${note?`<p class="ns-hint ${blocked||nsDanger.has(action)?"ns-warn":""}">${note}</p>`:""}
        ${names.length?`<div class="ns-fields">${names.map(input).join("")}</div>`:""}
        <div class="ns-row ns-act">${names.includes("payload") ? check("binary",__("Content is Base64")) + `<label class="btn ns-file">${__("Load content from a file")}<input type="file"></label><span class="ns-dim" data-ns-file></span><span class="ns-gap"></span>` : ""}
        <button class="btn ${write||!names.length?"":"primary"}" type="submit" ${blocked?"disabled":""}>${write?__("Preview change"):names.length?__("Read"):__("Read again")}</button></div></fieldset></form>`;
      const f=op.querySelector("form");
      const exact={};
      for(const k of names)if(kept.includes(k)&&/[\r\n]/.test(values[k]||""))exact[k]=values[k];
      f.oninput=ev=>{
        delete exact[ev?.target?.name];
        // A plan for other data must go. An answer stays, visibly older.
        if(write||out.querySelector("[data-ns-plan]"))clear();
        else out.classList.toggle("ns-stale",!!out.firstChild);
      };
      const loaded=f.querySelector("[data-ns-file]");
      if(loaded)f.elements.payload.addEventListener("input",()=>loaded.textContent="");
      const file=f.querySelector('[type="file"]');
      if(file) file.onchange=async()=>{
        const source=file.files[0];
        if(!source) return;
        const submit=f.querySelector('[type="submit"]');
        submit.disabled=true;
        file.disabled=true;
        f.elements.payload.disabled=true;
        f.elements.binary.disabled=true;
        f.elements.payload.setCustomValidity("");
        try{
          if(source.size>1048576)throw Error();
          const bytes=new Uint8Array(await source.arrayBuffer());
          let raw="";
          for(let i=0;i<bytes.length;i+=8192)raw+=String.fromCharCode(...bytes.subarray(i,i+8192));
          f.elements.payload.value=btoa(raw);
          f.elements.binary.checked=true;
          loaded.textContent=`${source.name}, ${nsBytes(String(source.size))}`;
        }catch{
          loaded.textContent="";
          out.textContent=__("Could not load file. Maximum payload is 1 MiB.");
          f.elements.payload.setCustomValidity(out.textContent);
          f.elements.payload.oninput=()=>f.elements.payload.setCustomValidity("");
        } finally {
          file.value="";
          file.disabled=f.elements.payload.disabled=f.elements.binary.disabled=false;
          submit.disabled=!conn.write;
        }
      };
      f.onsubmit=ev=>{
        ev.preventDefault();
        if (model.busy||blocked||f.querySelector('[type="submit"]').disabled) return;
        const data=new FormData(f), cmd={op:action,binary:data.has("binary")};
        for(const k in exact)data.set(k,exact[k]);
        for (const k of names) {
          cmd[mapping[k]||k]=data.get(k);
          if (kept.includes(k)) values[k]=data.get(k);
        }
        const target=names.filter(k=>!["payload","json","offset","filter","history","msgid","until","last","destLast","revision"].includes(k)).map(k=>shown(data.get(k))).filter(Boolean).join(" / ");
        const bucket=data.get("bucket"), fields=names.map(k=>[labels[k],k==="payload"||k==="json"?String(data.get(k)):shown(data.get(k))]);
        if(cmd.binary)fields.push([__("Content is Base64"),__("Yes")]);
        const body=data.get("payload");
        if(names.includes("payload")&&!body)fields.push([labels.payload,__("Empty content.")]);
        if(body)fields.push([__("Size"),(cmd.binary?Math.floor(body.replace(/=+$/,"").length*3/4):new TextEncoder().encode(body).length)+" B"]);
        if(body&&!cmd.binary&&body.includes("\n"))fields.push([__("Line endings"),__("All line breaks are sent as LF. Load the content from a file to keep CRLF.")]);
        run(cmd,{label,target,note,action,fields,given:Object.fromEntries(names.map(k=>[k,data.get(k)])),stream:data.get("stream")||(bucket?(i===4?"OBJ_":"KV_")+bucket:"")});
      };
      return f;
    }

    // Where one usually goes from here, with the target carried over.
    function onward(cmd,r) {
      const fact=k=>r.facts?.find(f=>f.key===k)?.value;
      if(cmd.op==="stream"){
        const last=fact("state.last_seq");
        if(last)seen={stream:cmd.stream,last};
        const newest=last&&/^\d+$/.test(last)?String(BigInt(last)>20n?BigInt(last)-19n:1n):"1";
        return [[__("Newest messages"),"browse",{sequence:newest,filter:""}],[__("Oldest messages"),"browse",{sequence:"1",filter:""}],
          [__("Consumers"),"consumers"],[__("Subjects"),"subjects",{filter:""}],[__("Take a snapshot"),"snapshot"]];
      }
      if(cmd.op==="key")return [[__("History"),"history",{sequence:"1"}],[__("Keys"),"keys"]];
      if(cmd.op==="consumer")return [[__("Stream details"),"stream"],[__("Consumers"),"consumers"]];
      if(cmd.op==="message"&&!/^(KV|OBJ)_/.test(cmd.stream))return [[__("Continue from here"),"browse",{sequence:cmd.sequence,filter:""}]];
      return [];
    }

    async function run(cmd,about) {
      if (model.busy || !current()) return;
      model.busy=true;
      const fieldset=op.querySelector("fieldset");
      fieldset.disabled=true;
      tabs.forEach(b=>b.disabled=true);
      nav.inert=true;
      clear();
      out.innerHTML=loadingNote(["live","advisories"].includes(cmd.op)?__("Listening for 4 seconds…"):undefined);
      const add=html=>{const d=document.createElement("div");d.innerHTML=html;out.append(...d.children);return out.lastElementChild;};
      const button=(text,act,parent=out)=>{const b=document.createElement("button");b.type="button";b.className="btn";b.textContent=text;b.onclick=()=>act(b);parent.append(b);return b;};
      try {
        const r=await api().NATSRun(conn.id,cmd);
        if (!current()) return;
        out.innerHTML=`<div class="ns-read"><strong>${esc(about.target)}</strong>
          <span class="ns-dim" title="${__("Read at, this computer's clock")} · UTC ${esc(r.at)}">${__("Read at")} ${nsTime(r.at)}</span></div>`;
        if (r.challenge) plan(r,{...about,before:r.text});
        if (cmd.op==="commit") {
          add(`<p class="note ns-done ${about.action==="publish"?"ns-unproven":""}" role="status">${about.action==="publish"?__("Sent to the server. Delivery to a subscriber is not confirmed."):about.action==="request"?__("A subscriber replied."):/Leader$/.test(about.action)?__("The server started an election. Read again to see the leader."):r.facts?.some(f=>f.key==="duplicate"&&f.value==="true")?__("Nothing new was stored. The same message with this ID is already there."):__("Done. The server confirmed the change.")}</p>`);
          const id=op.querySelector('[name="msgid"]');
          if(id)id.value=newID();
        }
        if (r.inventory) {
          const names=(r.inventory.streams||[]).map(s=>s.name);
          const fill=(id,list)=>{content.querySelector(id).innerHTML=list.map(n=>`<option value="${esc(n)}">`).join("");};
          if(r.inventory.status==="ok"){
            fill("#ns-streams",names);
            fill("#ns-kv",names.filter(n=>n.startsWith("KV_")).map(n=>n.slice(3)));
            fill("#ns-obj",names.filter(n=>n.startsWith("OBJ_")).map(n=>n.slice(4)));
          }
          const table=document.createElement("div");
          table.className="nats-result";
          out.append(table);
          nsTable(table,r.inventory,0,conn,name=>{
            if(name.startsWith("KV_"))return open("keys",{bucket:name.slice(3),offset:"0"});
            if(name.startsWith("OBJ_"))return open("objects",{bucket:name.slice(4),offset:"0"});
            open("stream",{stream:name});
          });
          return;
        }
        const next=onward(cmd,r);
        if(next.length){
          const links=add('<div class="ns-links"></div>');
          for(const [text,id,set] of next)button(text,()=>open(id,set),links).classList.add("small-btn");
        }
        if (r.facts?.length) add(nsFacts(r.facts));
        if (r.items) {
          const jump={keys:["key","key"],objects:["object","object"],consumers:["consumer","consumer"]}[cmd.op];
          const links=add('<div class="ns-links ns-items"></div>');
          for(const name of r.items)button(shown(name),()=>open(jump[0],{[jump[1]]:name}),links).classList.add("small-btn");
        } else if (["keys","objects","consumers"].includes(cmd.op)) {
          add(`<p class="ns-dim">${/[1-9]/.test(cmd.offset||"")?__("Nothing more after the skipped records."):cmd.op==="consumers"?__("This stream has no consumers."):__("This bucket is empty.")}</p>`);
        }
        const single=["message","key","object"].includes(cmd.op);
        if (r.rows?.length) {
          add(nsRows(r.rows,single));
          out.querySelectorAll("[data-ns-message]").forEach(b=>b.onclick=()=>open("message",{
            stream:cmd.op==="history"?"KV_"+cmd.stream:cmd.stream,sequence:r.rows[Number(b.dataset.nsMessage)].seq}));
        } else if (["live","advisories"].includes(cmd.op)) add(`<p class="ns-dim">${__("No message arrived in 4 seconds. Check the subject, or listen again while messages are sent.")}</p>`);
        if(r.next){
          button(__("Continue from ")+r.next,()=>{
            const k=["browse","history"].includes(cmd.op)?"sequence":"offset";
            // From this answer on, whatever the fields say by now.
            open(about.action,{...about.given,[k]:r.next});
          });
        }
        if(r.save){
          button(__("Save payload to a new file"),async b=>{
            try {
              await api().NATSSave(conn.id,r.ref);
              b.textContent=__("Saved");
            } catch(e){
              if(nsCode(e)!=="cancelled")b.textContent=natsProblem(e);
            }
          }).dataset.nsSaveBody="";
        }
        const raw=add(`<details class="ns-raw" ${r.rows?.length||r.facts?.length||r.items?"":"open"}><summary>${__("Raw server answer")}</summary><pre></pre></details>`);
        const pre=raw.querySelector("pre");
        pre.textContent=r.text;
        if(r.total){
          // The rest stays in Go. A megabyte of text blocks the window for
          // about a second and is slow to leave its memory.
          const cut=document.createElement("div");
          cut.className="note ns-cut";
          cut.setAttribute("role","status");
          cut.textContent=__("Only the beginning is shown. Characters shown / total:")+` ${Array.from(r.text).length} / ${r.total} `;
          button(__("Show all"),async all=>{
            all.disabled=true;
            try{
              const text=await api().NATSText(conn.id,r.ref);
              if(!pre.isConnected)return;
              pre.textContent=text;
              cut.remove();
            }catch(e){all.textContent=natsProblem(e);}
          },cut);
          raw.insertBefore(cut,pre);
        }
      } catch(e) {
        if(!current()) return;
        const code=nsCode(e);
        out.innerHTML=`<p class="note ${code==="uncertain"?"warn":"error"}" role="alert">${esc(code==="unavailable"&&/^[A-Z]+Z$/.test(cmd.op)?__("The server did not answer. Its reports need the system account."):natsProblem(e))}</p>`;
        if(code==="backup-required"&&about.stream)button(__("Take a snapshot"),()=>open("snapshot",{stream:about.stream}));
        if(code==="held"&&about.before){
          const pre=document.createElement("pre");
          pre.dataset.nsBefore="";
          pre.textContent=about.before;
          out.append(pre);
        }
        if(code==="closed"||code==="held")button(__("Connect again"),again);
        if((code==="uncertain"||code==="kept")&&cmd.op==="commit"&&about.stream)button(__("Read the stream"),()=>open("stream",{stream:about.stream}));
      } finally {
        model.busy=false;
        fieldset.disabled=false;
        nav.inert=false;
        tabs.forEach(b=>b.disabled=false);
        out.querySelector("[data-ns-plan] input")?.focus();
      }
    }

    // The server side allows 90 seconds from the preview. The clock here only
    // tells how long is left.
    function plan(r,about) {
      const risk=nsDanger.has(about.action), confirm=document.createElement("form");
      confirm.dataset.nsPlan="";
      confirm.className=risk?"ns-danger":"";
      const rows=[[__("Server"),conn.address],[__("Account"),conn.account],...about.fields].filter(([,v])=>v);
      confirm.innerHTML=`<h2>${__("Nothing has changed yet. Check, then confirm.")}</h2>
        <dl class="kv">${rows.map(([k,v])=>`<dt>${esc(k)}</dt><dd>${esc(v.length>300?v.slice(0,300)+"…":v)}</dd>`).join("")}</dl>
        ${about.note?`<p class="ns-hint ${risk?"ns-warn":""}">${about.note}</p>`:""}
        <p class="ns-hint">${__("Other clients may change the target at the same time. The current state is in the raw answer below.")}</p>
        <label>${__("Type this code to confirm")} <code>${esc(r.challenge)}</code><input autocomplete="off" spellcheck="false" required></label>
        <div class="ns-row"><button type="submit" class="btn ${risk?"danger-solid":"primary"}" disabled>${esc(about.label)}</button>
        <button type="button" class="btn" data-ns-cancel>${__("Cancel")}</button><span class="ns-dim" data-ns-left></span></div>`;
      const input=confirm.querySelector("input"), button=confirm.querySelector("[type=submit]"), left=confirm.querySelector("[data-ns-left]");
      const end=Date.now()+90000;
      const tick=()=>{
        const n=Math.max(0,Math.ceil((end-Date.now())/1000));
        left.textContent=n?__("{0} s left",n):__("Expired. Preview the change again.");
        if(!n){input.disabled=button.disabled=true;clearInterval(timer);}
        if(!confirm.isConnected&&n<90)clearInterval(timer);
      };
      timer=setInterval(tick,1000);
      tick();
      input.oninput=()=>{button.disabled=input.value!==r.challenge;};
      confirm.querySelector("[data-ns-cancel]").onclick=clear;
      confirm.onsubmit=e=>{e.preventDefault();if(input.value===r.challenge&&!input.disabled)run({op:"commit",name:r.challenge},about);};
      out.append(confirm);
    }
    tabs.forEach((b,i)=>b.onclick=()=>show(i));
    model.busy=false;
    show(0).requestSubmit();
  }
}
