// "Ask the AI": the panel beside a service's tab that explains an error with the Claude CLI of this
// computer (cmd/rihtim-desktop/ai.go). What is sent is put together in errors.js, and shown word for word
// under "See what was sent". Without the CLI there is no button of it.

const AI = {
  ready: false, looked: 0,
  chats: new Map(), // service → {question, turns: [{asked, text, looks, error, retry, id, over}], model, sent, hidden, count, draft}
  open: "",         // the service whose panel is open
  asked: 0,
  model: "",        // the one chosen here, "" for the one the CLI is set up with; kept on this computer only
  models: null,     // {server, names, default, error}, once they were asked for
  lang: "",         // the language of the answers, "" for the app's own (App Settings › AI)
  first: false,     // show what goes out before it does (App Settings › AI)
  goes: null,       // where the questions go: {to, name, by} (askai.Goes)
  menu: null,       // the open menu of them: {query, busy, typing, bad}
};
const AI_NAME = /^[A-Za-z0-9][A-Za-z0-9._:/@+[\]-]{0,199}$/; // as askai.ValidModel
const AI_MODEL = "rihtim.aiModel";
try { AI.model = localStorage.getItem(AI_MODEL) || ""; } catch { /* the CLI's own */ }
const AI_LANG = "rihtim.aiLang";
try { AI.lang = localStorage.getItem(AI_LANG) || ""; } catch { /* the app's */ }
const AI_FIRST = "rihtim.aiShowFirst";
try { AI.first = localStorage.getItem(AI_FIRST) === "1"; } catch { /* off */ }
const AI_TURNS = 6; // questions and answers sent along with the next question

const AI_ICONS = Object.fromEntries(Object.entries({
  spark: '<path d="M7 2.5 8.4 6.6 12.5 8 8.4 9.4 7 13.5 5.6 9.4 1.5 8 5.6 6.6zM12.8 1.8v3M11.3 3.3h3"/>',
  x: '<path d="M4 4l8 8M12 4l-8 8"/>', send: '<path d="M8 13V3M4 7l4-4 4 4"/>', check: '<path d="M3 8.5l3.2 3L13 4.5"/>',
  again: '<path d="M13 8a5 5 0 1 1-1.5-3.6M13 2v3h-3"/>', pen: '<path d="M3 13l.7-2.8L10.8 3a1.4 1.4 0 0 1 2 2L5.8 12.3z"/>',
  stop: '<rect x="4.5" y="4.5" width="7" height="7" rx="1.2" fill="currentColor"/>',
  lock: '<rect x="3.5" y="7" width="9" height="6.5" rx="1.5"/><path d="M5.5 7V5a2.5 2.5 0 0 1 5 0v2"/>',
}).map(([k, p]) => [k, `<svg class="ic" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">${p}</svg>`]));

// aiButton is the button that asks, where there is something to ask.
const aiButton = (attrs) => (AI.ready ? `<button class="btn small-btn ai-ask" title="${aiGoesText()}" ${attrs}>${AI_ICONS.spark}${__("Ask the AI")}</button>` : "");

// aiLook finds out whether the CLI is here: at the start and, installed meanwhile, as a service is opened.
async function aiLook() {
  if (Date.now() - AI.looked < 20000) return;
  AI.looked = Date.now();
  let ready = false;
  try { ready = await api().AIReady(); } catch { /* none */ }
  const before = aiGoesText();
  if (ready) await aiLookWhere();
  if (ready === AI.ready && before === aiGoesText()) return;
  AI.ready = ready;
  if (state.view === "service") { paintLogNote(svc(state.selected)); etPaint(); }
}

async function aiLookWhere() {
  try { AI.goes = await api().AIGoes(); } catch { AI.goes = null; }
}

// aiGoesText says where a question and its log lines go, "" when it is not known.
function aiGoesText(g = AI.goes) {
  if (!g || !g.to) return "";
  if (g.to === "server") return __("The question and its log lines go to {0}, the server in the Claude CLI's settings.", esc(g.name));
  if (g.to === "provider") return __("The question and its log lines go to {0}, as the Claude CLI is set up.", esc(g.name));
  return g.by === "account" ? __("The question and its log lines go to Anthropic, with the Claude account signed in on this computer.")
    : g.by === "key" ? __("The question and its log lines go to Anthropic, with the key in the Claude CLI's settings.") : __("The question and its log lines go to Anthropic.");
}

// aiAsk opens the panel with a new question; the talk before it is over.
function aiAsk(question) {
  const old = AI.chats.get(question.service);
  if (old) aiStop(old);
  const chat = { question, turns: [], model: old ? old.model : "", sent: "", hidden: 0, count: question.sent, draft: "" };
  AI.chats.set(question.service, chat);
  AI.open = question.service;
  return aiSend(chat, "");
}

function aiStop(chat) {
  const t = chat.turns.at(-1);
  if (!t || t.over) return;
  api().StopLogs(t.id);
  Object.assign(t, { over: true, stopped: true });
}

async function aiSend(chat, asked) {
  const talk = chat.turns.filter((t) => t.text && t.over && !t.error).slice(-AI_TURNS).map((t) => ({ asked: t.asked, answered: t.text }));
  const turn = { model: AI.model, id: `ai-${Date.now().toString(36)}-${++AI.asked}`, asked, text: "", looks: [], error: "", retry: 0, over: false };
  // One that failed or was stopped with nothing said gives its place to the next try.
  chat.turns = chat.turns.filter((t) => t.text && !t.error).concat(turn);
  aiPaint(true);
  aiLookWhere().then(() => aiPaint()); // the settings may be others by now
  const { sent: _, ...q } = chat.question;
  const full = { ...q, talk, now: asked, lang: AI.lang };
  try {
    if (AI.first) {
      const seen = await api().AIPreview(turn.id, full);
      if (turn.over) return;
      if (!await aiAgree(seen) || turn.over) {
        Object.assign(turn, { over: true, stopped: true, unsent: true });
        return aiPaint();
      }
    }
    const sent = await api().AskAI(turn.id, turn.model, full);
    Object.assign(chat, { sent: sent.text, hidden: sent.hidden });
    if (turn.stopped) api().StopLogs(turn.id); // stopped before it had begun
  } catch (e) {
    Object.assign(turn, { over: true, error: String(e) });
  }
  aiPaint();
}

const aiTurn = (id) => {
  for (const chat of AI.chats.values()) {
    const turn = chat.turns.find((t) => t.id === id);
    if (turn) return { chat, turn };
  }
  return null;
};

function aiEvent({ id, text, tool, about, retry }) {
  const at = aiTurn(id);
  if (!at || at.turn.over) return;
  const { turn } = at;
  if (text) Object.assign(turn, { text: turn.text + text, retry: 0 });
  if (tool) {
    const look = aiLooked(tool, about);
    if (!turn.looks.includes(look)) turn.looks.push(look);
    // What it said before it looked is not its answer.
    turn.text = "";
  }
  if (retry) turn.retry = retry;
  aiPaintSoon();
}

function aiEnd({ id, text, model, error }) {
  const at = aiTurn(id);
  if (!at || at.turn.stopped) return;
  Object.assign(at.turn, { over: true, error: error || "", text: text || at.turn.text });
  if (model) at.chat.model = at.turn.by = model;
  aiPaint();
}

// aiLooked says what the AI read by itself, with one of Rıhtım's tools.
function aiLooked(tool, about) {
  const name = (svc(about) || {}).label || about || "";
  if (/service_log/.test(tool)) return __("Read more of the log of {0}", name);
  if (/service_settings/.test(tool)) return __("Looked at the settings of {0}", name);
  if (/why_not_working/.test(tool)) return __("Looked at why {0} does not work", name);
  return __("Looked at the state of the services");
}

// --- the panel

let aiTimer = 0;
const aiPaintSoon = () => { aiTimer ||= setTimeout(() => { aiTimer = 0; aiPaint(); }, 80); };

// The panel stands beside the tab of the service it is about; another one's waits for that.
function aiPaint(toEnd) {
  const side = $("#ai-side");
  if (!side) return;
  const chat = AI.open === state.selected ? AI.chats.get(AI.open) : null;
  side.classList.toggle("hidden", !chat);
  if (!chat) return void side.replaceChildren();
  if (!side.firstElementChild) {
    side.innerHTML = `<div class="ai-h"></div><div class="ai-goes"></div><div class="ai-b" id="ai-talk" aria-live="polite"></div>
      <div class="ai-f"><form class="ai-in" id="ai-form"><textarea id="ai-now" rows="1" placeholder="${__("Ask something more…")}" aria-label="${__("Ask something more…")}"></textarea><span id="ai-go"></span></form><div class="ai-sent"></div></div>`;
    $("#ai-now").value = chat.draft;
  }
  const talk = $("#ai-talk"), last = chat.turns.at(-1);
  // It goes along with the answer, unless somebody reads further up.
  const end = toEnd || talk.scrollHeight - talk.scrollTop - talk.clientHeight < 40;
  morphHTML($("#ai-side .ai-h"), `${AI_ICONS.spark}<b>${__("AI")}</b><span class="spacer"></span><button class="ai-model ${AI.menu ? "on" : ""}" data-ai="models" aria-haspopup="dialog" aria-expanded="${!!AI.menu}" title="${__("Choose the model")}"><span>${esc(aiModelName(chat))}</span> ▾</button><button class="icon-btn" data-ai="close" title="${__("Close")}" aria-label="${__("Close")}">${AI_ICONS.x}</button>`);
  morphHTML($("#ai-side .ai-goes"), aiGoesText());
  const sel = getSelection();
  if (!(sel && !sel.isCollapsed && talk.contains(sel.anchorNode)) || toEnd) {
    morphHTML(talk, aiRefHTML(chat.question) + chat.turns.map((t) => aiTurnHTML(t, t === last)).join(""));
  }
  morphHTML($("#ai-go"), last && !last.over ? `<button type="button" class="btn" data-ai="stop" title="${__("Stop")}" aria-label="${__("Stop")}">${AI_ICONS.stop}</button>`
    : `<button class="btn primary" title="${__("Send")}" aria-label="${__("Send")}">${AI_ICONS.send}</button>`);
  morphHTML($("#ai-side .ai-sent"), chat.sent ? `${AI_ICONS.lock}<span>${aiSentText(chat)}</span><button class="link small" data-ai="sent">${__("See what was sent")}</button>` : "");
  if (end) talk.scrollTop = talk.scrollHeight;
  aiPaintMenu();
}

// --- the model

const aiModelName = (chat) => AI.model || (AI.models && AI.models.default) || chat.model || __("Default model");

async function aiLoadModels() {
  const menu = AI.menu;
  if (!menu || menu.busy) return;
  menu.busy = true;
  aiPaintMenu();
  let got;
  try { got = await api().AIModels(); } catch (e) { got = { names: [], error: String(e) }; }
  menu.busy = false;
  // What was read before stays when the server does not answer now.
  AI.models = got.error && AI.models && (AI.models.names || []).length ? { ...AI.models, error: got.error } : got;
  aiPaint();
}

function aiChoose(name) {
  AI.model = name;
  try { if (name) localStorage.setItem(AI_MODEL, name); else localStorage.removeItem(AI_MODEL); } catch { /* for this run only */ }
  AI.menu = null;
  aiPaint();
}

function aiMenuClose() {
  if (!AI.menu) return;
  AI.menu = null;
  aiPaint();
}

// aiMenuHTML lists the server's models, those that hold what was typed; the CLI's own choice is on top.
function aiMenuHTML(menu, m) {
  const own = (m && m.default) || "", names = (m && m.names) || [], q = menu.query.trim().toLowerCase();
  const row = (name, text, note, on) => `<button class="ai-o ${on ? "on" : ""}" data-ai-model="${esc(name)}" aria-pressed="${on}">${on ? AI_ICONS.check : "<span></span>"}<code>${esc(text)}</code><small>${note}</small></button>`;
  const list = names.filter((n) => n !== own);
  if (AI.model && AI.model !== own && !list.includes(AI.model)) list.unshift(AI.model);
  const shown = list.filter((n) => n.toLowerCase().includes(q));
  const head = menu.busy ? `<span class="spinner"></span>${__("Asking the server for its models…")}` : m && m.server ? __("{0} models on {1}", names.length, esc(m.server)) : __("Names the Claude CLI knows, no server is set");
  return `<div class="top"><span>${head}</span><button class="icon-btn" data-ai="reload" ${menu.busy ? "disabled" : ""} title="${__("Read the list again")}" aria-label="${__("Read the list again")}">${AI_ICONS.again}</button></div>
    ${names.length > 6 ? `<input type="search" id="ai-model-find" placeholder="${__("Find a model")}" aria-label="${__("Find a model")}">` : ""}
    ${m && m.error && !menu.busy ? `<div class="note error">${esc(m.error)}</div>` : ""}
    <div class="ai-list">${!q || own.toLowerCase().includes(q) ? row("", own || __("Default model"), __("the CLI's default"), !AI.model || AI.model === own) : ""}${shown.map((n) => row(n, n, "", n === AI.model)).join("")}
    ${q && !shown.length && !own.toLowerCase().includes(q) ? `<div class="small dim">${__("No model by that name.")}</div>` : ""}</div>
    <hr>${menu.typing ? `<form id="ai-model-form"><input type="text" id="ai-model-name" spellcheck="false" autocomplete="off" placeholder="${__("Name of the model")}" aria-label="${__("Name of the model")}"><button class="btn small-btn primary">${__("Use it")}</button></form>${menu.bad ? `<div class="small err">${__("A model's name has no spaces or quotes.")}</div>` : ""}`
      : `<button class="ai-o" data-ai="type">${AI_ICONS.pen}<span>${__("Write the model's name…")}</span></button>`}`;
}

function aiPaintMenu() {
  const side = $("#ai-side");
  let el = $("#ai-menu");
  if (!side || !AI.menu || !side.firstElementChild) return void (el && el.remove());
  if (!el) {
    el = document.createElement("div");
    el.id = "ai-menu";
    el.className = "ai-menu";
    el.setAttribute("role", "dialog");
    el.setAttribute("aria-label", __("Choose the model"));
    side.append(el);
  }
  morphHTML(el, aiMenuHTML(AI.menu, AI.models));
}

function aiSentText(chat) {
  const lines = chat.count === 1 ? __("1 line was sent") : __("{0} lines were sent", chat.count.toLocaleString());
  return chat.hidden ? `${lines}, ${chat.hidden === 1 ? __("1 secret hidden") : __("{0} secrets hidden", chat.hidden)}` : lines;
}

// What is asked about, over the answers.
function aiRefHTML(q) {
  const n = (list) => (list || []).filter((t) => !/^\[… |^--- /.test(t)).length;
  const what = q.kind === "why" ? __("Why {0} does not work", esc((svc(q.service) || {}).label || q.service))
    : q.kind === "lines" ? __("The lines you picked") : esc(q.title.slice(0, 300));
  const around = [[n(q.before), "{0} before"], [n(q.lines), "{0} of the error"], [n(q.after), "{0} after"]];
  const parts = q.kind === "lines" || q.kind === "why" ? __("{0} log lines", n(q.lines))
    : `${__("Log lines:")} ${around.filter(([k]) => k).map(([k, t]) => __(t, k)).join(", ")}`;
  return `<div class="ai-ref ${q.kind === "warning" ? "warns" : ""}"><code>${what}</code>${parts}</div>`;
}

function aiTurnHTML(t, last) {
  const looks = t.looks.map((l, i) => `<div class="ai-src">${t.text || t.over || i < t.looks.length - 1 ? AI_ICONS.check : '<span class="spinner"></span>'}${esc(l)}</div>`).join("");
  const wait = !t.over && !t.text ? `<div class="ai-src">${t.looks.length ? "" : `<span class="spinner"></span>${t.retry ? __("The AI server did not answer, trying again ({0})", t.retry) : __("The AI is thinking…")}`}</div>` : "";
  const fail = t.error ? `<div class="note error">${esc(t.error)}</div><div class="ai-row"><button class="btn small-btn" data-ai="again">${__("Try again")}</button></div>`
    : t.stopped ? `<div class="ai-src">${t.unsent ? __("Nothing was sent.") : __("Stopped.")}</div>${t.text ? "" : `<div class="ai-row"><button class="btn small-btn" data-ai="again">${__("Try again")}</button></div>`}` : "";
  const copy = t.over && t.text && !t.error ? `<div class="ai-row"><button class="btn small-btn ghost" data-ai-copy="${esc(t.id)}">${__("Copy the answer")}</button></div>` : "";
  // Another model was chosen since.
  const other = last && copy && AI.model && AI.model !== t.model && AI.model !== t.by ? `<div class="ai-row"><button class="btn small-btn" data-ai="again">${__("Ask {0} the same", esc(AI.model))}</button></div>` : "";
  return `${t.asked ? `<div class="ai-q">${esc(t.asked)}</div>` : ""}${looks}${wait}${t.text ? `<div class="ai-a">${aiHTML(t.text)}</div>` : ""}${last || !t.error ? fail : ""}${copy}${other}`;
}

// aiHTML shows an answer: headings, lists, code and bold of Markdown, everything else as it was written.
// Links are not made: the text is of a model that read a log.
function aiHTML(text) {
  const inline = (s) => esc(s).split(/(`[^`]+`)/).map((x) => (/^`[^`]+`$/.test(x) ? `<code>${x.slice(1, -1)}</code>` : x.replace(/\*\*([^*]+)\*\*/g, "<b>$1</b>"))).join("");
  const out = [];
  let para = [], list = null, code = null;
  const flush = () => {
    if (para.length) out.push(`<p>${para.map(inline).join("<br>")}</p>`);
    if (list) out.push(`<${list.tag}${list.tag === "ol" && list.from !== 1 ? ` start="${list.from}"` : ""}>${list.items.map((x) => `<li>${x.map(inline).join("<br>")}</li>`).join("")}</${list.tag}>`);
    para = [];
    list = null;
  };
  const codeHTML = () => `<div class="ai-code">${code.map((l) => (/^\+(?!\+)/.test(l) ? `<span class="a">${esc(l)}</span>` : /^-(?!-)(?! ?-)/.test(l) && code.some((x) => /^\+/.test(x)) ? `<span class="d">${esc(l)}</span>` : esc(l))).join("\n")}</div>`;
  for (const line of text.replace(/\r/g, "").split("\n")) {
    if (/^\s*```/.test(line)) {
      if (code) { out.push(codeHTML()); code = null; } else { flush(); code = []; }
      continue;
    }
    if (code) { code.push(line); continue; }
    const head = line.match(/^#{1,6}\s+(.*?)\s*#*$/), item = line.match(/^\s*(?:[-*•]|(\d+)[.)])\s+(.*)$/);
    if (head) { flush(); out.push(`<h4>${inline(head[1].replace(/\*\*/g, ""))}</h4>`); }
    else if (item) {
      const tag = item[1] ? "ol" : "ul";
      if (para.length || (list && list.tag !== tag)) flush();
      list ||= { tag, from: Number(item[1] || 1), items: [] };
      list.items.push([item[2]]);
    } else if (!line.trim()) { if (para.length) flush(); if (list) list.gap = true; }
    else if (list && (!list.gap || /^\s/.test(line))) list.items.at(-1).push(line.trim());
    else { if (list) flush(); para.push(line.trim()); }
  }
  if (code) out.push(codeHTML()); // it is still being written
  flush();
  return out.join("");
}

// --- what was sent, word for word

function aiShowSent(chat) {
  aiCloseSent();
  const el = document.createElement("div");
  el.id = "ai-sent-box";
  el.className = "modal-back";
  el.innerHTML = `<div class="modal ai-sent-modal" role="dialog" aria-modal="true" aria-label="${__("What was sent")}"><h2>${__("What was sent")}</h2>
    <p class="small dim">${__("This went to the server the Claude CLI on this computer is set up with. Passwords and keys Rıhtım knows are written as [secret].")}</p>
    <pre tabindex="0">${esc(chat.sent)}</pre>
    <div class="row" style="justify-content:flex-end;margin-top:14px"><button class="btn" data-ai="copy-sent">${__("Copy")}</button><button class="btn primary" data-ai="close-sent">${__("Close")}</button></div></div>`;
  document.body.append(el);
  el.querySelector("[data-ai=close-sent]").focus();
}

// aiAgree shows a question before it goes out; true once it may.
function aiAgree(seen) {
  aiCloseSent();
  return new Promise((done) => {
    const el = document.createElement("div");
    el.id = "ai-sent-box";
    el.className = "modal-back";
    el.innerHTML = aiAgreeHTML(seen);
    el.agreed = done;
    document.body.append(el);
    el.querySelector("[data-ai=agree]").focus();
  });
}

const aiAgreeHTML = (seen) => `<div class="modal ai-sent-modal" role="dialog" aria-modal="true" aria-label="${__("Send this to the AI?")}"><h2>${__("Send this to the AI?")}</h2>
    <p class="small dim">${aiGoesText() || __("It goes to the server the Claude CLI on this computer is set up with.")} ${__("Passwords and keys Rıhtım knows are written as [secret].")}${seen.hidden ? ` ${seen.hidden === 1 ? __("1 secret hidden") : __("{0} secrets hidden", seen.hidden)}.` : ""}</p>
    <pre tabindex="0">${esc(seen.text)}</pre>
    <div class="row" style="justify-content:flex-end;margin-top:14px"><button class="btn" data-ai="close-sent">${__("Don't send")}</button><button class="btn primary" data-ai="agree">${__("Send")}</button></div></div>`;

function aiSetLang(lang) {
  AI.lang = lang;
  try { if (lang) localStorage.setItem(AI_LANG, lang); else localStorage.removeItem(AI_LANG); } catch { /* for this run only */ }
}

function aiSetFirst(on) {
  AI.first = on;
  try { if (on) localStorage.setItem(AI_FIRST, "1"); else localStorage.removeItem(AI_FIRST); } catch { /* for this run only */ }
}

const aiCloseSent = (agreed = false) => {
  const el = $("#ai-sent-box");
  if (!el) return false;
  el.remove();
  if (el.agreed) el.agreed(agreed);
  return true;
};

// --- lines picked in the log

// aiPicked gives the lines of the service's log the selection goes over.
function aiPicked() {
  const sel = getSelection(), rows = $("#log-rows");
  if (!rows || !sel || sel.isCollapsed || !sel.rangeCount || !String(sel).trim()) return [];
  const range = sel.getRangeAt(0);
  if (!rows.contains(range.commonAncestorContainer) && range.commonAncestorContainer !== rows) return [];
  return [...rows.children].map((el, i) => (range.intersectsNode(el) ? [el, rows.lines[i]] : null)).filter((x) => x && x[1] && !x[1].note);
}

function aiPop() {
  const picked = AI.ready && state.view === "service" && state.tab === "logs" ? aiPicked() : [], host = $("#main .log-host");
  let el = $("#ai-pop");
  if (!picked.length || !host) return void (el && el.remove());
  if (!el) {
    el = document.createElement("div");
    el.id = "ai-pop";
    el.className = "ai-pop";
    host.append(el);
  }
  el.lines = picked.map(([, line]) => line);
  el.innerHTML = `<span>${picked.length === 1 ? __("1 line picked") : __("{0} lines picked", picked.length)}</span><button class="btn small-btn" data-ai="copy-lines">${__("Copy")}</button>${aiButton('data-ai="ask-lines"')}`;
  const box = host.getBoundingClientRect(), last = picked.at(-1)[0].getBoundingClientRect(), first = picked[0][0].getBoundingClientRect(), h = el.offsetHeight;
  const under = last.bottom - box.top + 6, over = first.top - box.top - h - 6;
  el.style.top = `${under + h < box.height - 6 ? under : Math.max(6, over)}px`;
}

function aiAskLines(lines) {
  const sent = erShorten(lines, ER_SEND);
  return aiAsk({ service: state.selected, kind: "lines", title: "", lines: sent, sent: sent.filter((t) => !/^\[… |^--- /.test(t)).length });
}

document.addEventListener("mousedown", (ev) => { if (!ev.target.closest || !ev.target.closest("#ai-pop")) $("#ai-pop")?.remove(); });
document.addEventListener("mouseup", (ev) => { if (ev.target.closest && ev.target.closest("#log")) setTimeout(aiPop); });

document.addEventListener("click", async (ev) => {
  if (ev.target.id === "ai-sent-box") return aiCloseSent();
  const btn = ev.target.closest && ev.target.closest("[data-ai], [data-ai-copy], [data-ai-model]");
  if (AI.menu && !btn && !(ev.target.closest && ev.target.closest("#ai-menu"))) return aiMenuClose();
  if (!btn) return;
  const chat = AI.chats.get(AI.open), what = btn.dataset.ai;
  if (btn.dataset.aiModel !== undefined) return aiChoose(btn.dataset.aiModel);
  if (what === "models") {
    if (AI.menu) return aiMenuClose();
    AI.menu = { query: "", busy: false, typing: false };
    aiPaint();
    if (!AI.models || AI.models.error) await aiLoadModels();
    return $("#ai-model-find")?.focus();
  }
  if (what === "reload") return aiLoadModels();
  if (what === "type") {
    AI.menu.typing = true;
    aiPaintMenu();
    return $("#ai-model-name").focus();
  }
  if (btn.dataset.aiCopy) {
    const at = aiTurn(btn.dataset.aiCopy);
    if (!at) return;
    await api().CopyText(at.turn.text);
    return toast(__("Copied"));
  }
  if (what === "ask-lines" || what === "copy-lines") {
    const lines = $("#ai-pop").lines;
    $("#ai-pop").remove();
    if (what === "ask-lines") { getSelection()?.removeAllRanges(); return aiAskLines(lines); }
    await api().CopyText(lines.map((l) => l.text).join("\n") + "\n");
    return toast(__("Copied"));
  }
  if (what === "close-sent" || what === "agree") return aiCloseSent(what === "agree");
  if (!chat) return;
  if (what === "copy-sent") {
    await api().CopyText(chat.sent);
    return toast(__("Copied"));
  }
  if (what === "sent") return aiShowSent(chat);
  if (what === "close") { aiStop(chat); AI.open = ""; AI.menu = null; }
  if (what === "stop") aiStop(chat);
  if (what === "again") return aiSend(chat, chat.turns.pop().asked);
  aiPaint();
});

document.addEventListener("input", (ev) => {
  const chat = AI.chats.get(AI.open);
  if (ev.target.id === "ai-now" && chat) chat.draft = ev.target.value;
  if (ev.target.id === "ai-model-find" && AI.menu) { AI.menu.query = ev.target.value; aiPaintMenu(); }
});

function aiSubmit() {
  const chat = AI.chats.get(AI.open), box = $("#ai-now"), last = chat && chat.turns.at(-1);
  if (!box || !box.value.trim() || !last || !last.over) return;
  const asked = box.value.trim();
  box.value = chat.draft = "";
  aiSend(chat, asked);
}

document.addEventListener("submit", (ev) => {
  if (ev.target.id === "ai-form") { ev.preventDefault(); aiSubmit(); }
  if (ev.target.id !== "ai-model-form") return;
  ev.preventDefault();
  const name = $("#ai-model-name").value.trim();
  if (AI_NAME.test(name)) return aiChoose(name);
  AI.menu.bad = true;
  aiPaintMenu();
});
document.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape" && aiCloseSent()) { ev.stopPropagation(); return; }
  if (ev.key === "Escape" && AI.menu) { ev.stopPropagation(); return aiMenuClose(); }
  if (ev.target.id === "ai-now" && ev.key === "Enter" && !ev.shiftKey && !ev.isComposing) { ev.preventDefault(); aiSubmit(); }
}, true);

// Another workspace: its services may have the same names.
function aiReset() {
  for (const chat of AI.chats.values()) aiStop(chat);
  AI.chats.clear();
  aiCloseSent();
  AI.open = "";
  ET.why.clear();
}
