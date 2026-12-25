// Put by Rıhtım's proxy (panelkeys.go) into the page of a tool shown in a panel. The panel is an
// iframe of another origin, so a key pressed in it never reaches Rıhtım's window: this hands over
// those of Rıhtım's own shortcuts, and no other key.
//
// The tool goes first: a key it used (preventDefault) is its own. Rıhtım's window says which keys it
// wants (frontend/explorer.js, from the keymap), and is told only when one of those is pressed.
// The names of the keys are keymap.js's; tests/panelkeys.test.cjs holds the two together.
(function () {
  "use strict";
  if (window.parent === window) return;

  var MODS = { Shift: "Shift", Control: "Ctrl", Alt: "Alt", Meta: "Meta" };
  var US = {
    Slash: "/", Minus: "-", Equal: "=", Period: ".", Comma: ",", Semicolon: ";", Quote: "'", BracketLeft: "[",
    BracketRight: "]", Backslash: "\\", Backquote: "`", IntlBackslash: "<"
  };
  var DOUBLE_MS = 350;
  var wanted = [], tap = { key: "", at: 0 };

  function names(ev) {
    var k = ev.key, code = ev.code || "", name, alt = "";
    if (!k || MODS[k] || k === "AltGraph") return [];
    var pre = (ev.ctrlKey ? "Ctrl+" : "") + (ev.altKey ? "Alt+" : "") + (ev.shiftKey ? "Shift+" : "") + (ev.metaKey ? "Meta+" : "");
    if (code.indexOf("Numpad") === 0 && k.length === 1) name = "Num " + k;
    else if (k.length === 1) {
      if (/^[a-z]$/.test(k.toLowerCase())) name = k.toUpperCase();
      else if (code.indexOf("Key") === 0) name = code.slice(3);
      else if (/^[0-9]$/.test(k)) name = k;
      else if (code.indexOf("Digit") === 0 && (ev.ctrlKey || ev.metaKey || ev.altKey) && !ev.shiftKey) name = code.slice(5);
      else name = k === " " ? "Space" : k;
      if (US[code] && US[code] !== name) alt = US[code];
      if (code.indexOf("Digit") === 0 && code.slice(5) !== name) alt = code.slice(5);
    } else name = k;
    return alt ? [pre + name, pre + alt] : [pre + name];
  }

  // A modifier pressed twice, alone ("Shift Shift").
  function doubled(ev) {
    var name = MODS[ev.key], now = ev.timeStamp || Date.now();
    var held = (ev.ctrlKey ? 1 : 0) + (ev.altKey ? 1 : 0) + (ev.shiftKey ? 1 : 0) + (ev.metaKey ? 1 : 0);
    if (!name || ev.repeat || held > 1) { tap.key = ""; return ""; }
    var twice = tap.key === name && now - tap.at < DOUBLE_MS;
    tap = { key: twice ? "" : name, at: now };
    return twice ? name + " " + name : "";
  }

  function pressed(ev) {
    var twice = doubled(ev);
    if (ev.defaultPrevented || ev.isComposing) return;
    // With AltGr the same keys type a character (ß on a Turkish keyboard is AltGr+S).
    if (ev.getModifierState && ev.getModifierState("AltGraph")) return;
    var key = (twice ? [twice] : names(ev)).filter(function (n) { return wanted.indexOf(n) >= 0; })[0];
    if (!key) return;
    ev.preventDefault(); // not the browser's own either (a new window, a zoom)
    if (ev.repeat) return;
    window.parent.postMessage({
      type: "rihtim-key", name: key, key: ev.key, code: ev.code,
      ctrlKey: ev.ctrlKey, altKey: ev.altKey, shiftKey: ev.shiftKey, metaKey: ev.metaKey
    }, "*");
  }

  // Last of the page's listeners, those the tool adds later included: put again at the end as each
  // key comes in, before the tool sees it.
  window.addEventListener("keydown", function () {
    window.removeEventListener("keydown", pressed);
    window.addEventListener("keydown", pressed);
  }, true);
  window.addEventListener("mousedown", function () { tap.key = ""; }, true);

  // A page inside the tool's own (datacc's Kafka and NATS screens) has this script too. It asks here, and
  // its keys go on from here.
  function tell(page) { page.postMessage({ type: "rihtim-keys", keys: wanted }, location.origin); }
  function inside(page) {
    for (var i = 0; i < window.length; i++) if (window[i] === page) return true;
    return false;
  }
  window.addEventListener("message", function (ev) {
    var msg = ev.data;
    if (!msg) return;
    if (ev.source === window.parent) {
      if (msg.type !== "rihtim-keys" || !Array.isArray(msg.keys)) return;
      wanted = msg.keys;
      for (var i = 0; i < window.length; i++) tell(window[i]);
    } else if (ev.origin === location.origin && inside(ev.source)) {
      if (msg.type === "rihtim-keys-ask") tell(ev.source);
      if (msg.type === "rihtim-key" && wanted.indexOf(msg.name) >= 0) window.parent.postMessage(msg, "*");
    }
  });
  window.parent.postMessage({ type: "rihtim-keys-ask" }, "*");
})();
