"use strict";
// Views, and the partition drawn as a scale: its ends, and where the page on
// screen lies between them. Offsets are 64 bits, so positions are BigInt.
const viewIDs = {messages:"messagesView", groups:"groupsView", monitor:"clusterView"};
let view = "messages", range = null;
function setView(name) {
  // What was said about one view does not describe the next; a fault stays.
  if (name !== view && $("status").className !== "error") $("status").textContent = "";
  $("meta").hidden = name !== "messages";
  view = name;
  for (const [button, panel] of Object.entries(viewIDs)) {
    $(panel).hidden = button !== name;
    $(button).classList.toggle("on", button === name);
    $(button).setAttribute("aria-pressed", String(button === name));
  }
}
// Permille of the way from start to end.
function permille(offset, start, end) {
  const a = BigInt(start), size = BigInt(end) - a;
  if (size <= 0n) return 0;
  const at = Number((BigInt(offset) - a) * 1000000n / size) / 1000;
  return Math.min(1000, Math.max(0, at));
}
function offsetAt(position, start, end) {
  const a = BigInt(start), size = BigInt(end) - a;
  const at = a + size * BigInt(Math.round(position)) / 1000n;
  return String(at >= BigInt(end) && size > 0n ? BigInt(end) - 1n : at);
}
// data is one page; first is the oldest offset on screen (none on an empty page).
function drawScale(data, first) {
  range = data && {start:data.Start, end:data.End};
  $("scale").hidden = !range;
  if (!range) return;
  $("scaleStart").textContent = range.start;
  $("scaleEnd").textContent = range.end;
  const from = permille(first ?? data.Next, range.start, range.end), to = permille(data.Next, range.start, range.end);
  $("window").style.left = Math.min(from / 10, 99.4) + "%";
  $("window").style.width = Math.max(0, to - from) / 10 + "%";
  $("seekbar").disabled = range.start === range.end;
  $("seekbar").value = Math.round(from);
  $("seekbar").setAttribute("aria-valuetext", String(first ?? data.Next));
}
function aim(position) {
  $("aim").hidden = position === null;
  if (position === null || !range) return;
  $("aim").textContent = offsetAt(position, range.start, range.end);
  $("aim").style.left = position / 10 + "%";
}
if (typeof window !== "undefined") {
  const bar = $("seekbar");
  bar.onpointermove = e => {
    if (range && !bar.disabled) aim(Math.min(1000, Math.max(0, 1000 * (e.clientX - bar.getBoundingClientRect().left) / bar.clientWidth)));
  };
  bar.onpointerleave = bar.onblur = () => aim(null);
  bar.oninput = () => aim(Number(bar.value));
  bar.onchange = () => {
    if (!range) return;
    const at = Number(bar.value);
    read(at >= 1000 ? "last" : at <= 0 ? "first" : offsetAt(at, range.start, range.end));
  };
}
