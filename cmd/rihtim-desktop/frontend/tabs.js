// The tab rows (.tabs, style.css "Tabs"): one line at every width. Where the tabs do not fit, first
// their icons go, then the last ones move into a menu at the end of the row. A tab never changes its
// place, and an open panel's tab (panels.js) stays in sight.
//
// The screens draw their rows as they like and know nothing of this: the menu's button is added as the
// row's last child and shown before the panels' tabs by its CSS order. A repaint (docker.js: morphHTML)
// takes it away with the classes below, and the row's observer puts them back before it is painted.

const TB = { rows: new WeakSet(), menu: null };

const tabsOwn = (row) => [...row.querySelectorAll(".tab:not(.pn-tab):not(.tab-more)")];
const tabText = (tab) => tab.textContent.trim().replace(/\s+/g, " ");

// tabsHidden: how many of n tabs go into the menu, the fewest with which the row fits. One stays.
function tabsHidden(n, fits) {
  let low = 1, high = n - 1;
  while (low < high) {
    const mid = (low + high) >> 1;
    if (fits(mid)) high = mid; else low = mid + 1;
  }
  return Math.max(0, high);
}

function fitTabs(row) {
  const tabs = tabsOwn(row), fits = () => row.scrollWidth <= row.clientWidth;
  let more = row.querySelector(".tab-more");
  const focused = more && more === document.activeElement;
  if (more) more.remove();
  row.classList.remove("no-icons");
  for (const t of tabs) t.classList.remove("tab-out");
  if (!row.clientWidth || fits()) return;
  row.classList.add("no-icons");
  if (tabs.length < 2 || fits()) return;
  more = document.createElement("button");
  more.className = "tab tab-more";
  more.dataset.tabMore = "";
  more.setAttribute("aria-haspopup", "menu");
  more.setAttribute("aria-expanded", String(!!TB.menu && TB.menu.row === row));
  row.appendChild(more);
  const cut = (n) => {
    const out = tabs.slice(tabs.length - n), open = out.find((t) => t.classList.contains("active"));
    tabs.forEach((t) => t.classList.toggle("tab-out", out.includes(t)));
    more.classList.toggle("active", !!open);
    // Every label it can have lies in it, one seen: its width, and so the row, is the same whichever is open.
    more.replaceChildren(...[null, ...out].map((t) => {
      const label = document.createElement("span");
      label.textContent = t ? tabText(t) : __("{0} more", n);
      label.className = t === (open || null) ? "" : "unseen";
      return label;
    }));
  };
  const n = tabsHidden(tabs.length, (k) => { cut(k); return fits(); });
  cut(n);
  if (focused) more.focus();
}

// watchTabs keeps a row fitted: as it is drawn, when its content changes and when its size does.
function watchTabs(root) {
  for (const row of root.querySelectorAll(".tabs")) {
    if (TB.rows.has(row)) continue;
    TB.rows.add(row);
    const seen = new MutationObserver(() => fit());
    const fit = () => {
      fitTabs(row);
      seen.takeRecords();
      if (TB.menu && TB.menu.row === row) tabMenuPlace();
    };
    seen.observe(row, { childList: true, subtree: true, characterData: true, attributes: true });
    new ResizeObserver(fit).observe(row);
    fit();
  }
}

// --- the menu ---------------------------------------------------------------------------------------------

function tabMenuPlace() {
  const m = TB.menu, more = m.row.querySelector(".tab-more");
  if (!m.row.isConnected || !more) return tabMenuClose();
  const at = more.getBoundingClientRect();
  m.box.style.left = `${Math.max(8, Math.min(at.left, innerWidth - m.box.offsetWidth - 8))}px`;
  m.box.style.top = `${at.bottom + 4}px`;
}

function tabMenuClose() {
  if (!TB.menu) return;
  const { row, box } = TB.menu;
  TB.menu = null;
  box.remove();
  const more = row.querySelector(".tab-more");
  if (more) more.setAttribute("aria-expanded", "false");
}

function tabMenuOpen(row) {
  const box = document.createElement("div");
  box.className = "pop-menu tab-menu";
  box.setAttribute("role", "menu");
  for (const tab of tabsOwn(row).filter((t) => t.classList.contains("tab-out"))) {
    const item = document.createElement("button");
    item.className = `tab-item ${tab.classList.contains("active") ? "on" : ""}`;
    item.setAttribute("role", "menuitem");
    item.disabled = tab.disabled;
    item.title = tab.title;
    item.textContent = tabText(tab);
    // The tab's own attributes choose its icon (style.css). They do not make the item a tab: a click
    // on it is stopped here, and the hidden tab gets one.
    for (const [k, v] of Object.entries(tab.dataset)) item.dataset[k] = v;
    item.addEventListener("click", (ev) => { ev.stopPropagation(); tabMenuClose(); tab.click(); });
    box.append(item);
  }
  document.body.append(box);
  TB.menu = { row, box };
  tabMenuPlace();
  (box.querySelector(".on") || box.querySelector("button:not(:disabled)"))?.focus();
  row.querySelector(".tab-more").setAttribute("aria-expanded", "true");
}

document.addEventListener("click", (ev) => {
  const more = ev.target.closest && ev.target.closest("[data-tab-more]");
  const open = TB.menu && TB.menu.row;
  tabMenuClose();
  if (more && more.parentElement !== open) tabMenuOpen(more.parentElement);
}, true);

document.addEventListener("keydown", (ev) => {
  if (!TB.menu) return;
  const items = [...TB.menu.box.querySelectorAll("button:not(:disabled)")], i = items.indexOf(document.activeElement);
  if (ev.key === "Escape") {
    const more = TB.menu.row.querySelector(".tab-more");
    tabMenuClose();
    if (more) more.focus();
  } else if (ev.key === "ArrowDown") items[(i + 1) % items.length]?.focus();
  else if (ev.key === "ArrowUp") items[(i - 1 + items.length) % items.length]?.focus();
  else return;
  ev.preventDefault();
  ev.stopPropagation();
}, true);

// Every screen draws itself as the children of #main. A panel's bar tells of itself (explorer.js).
{
  const main = document.getElementById("main");
  if (main) new MutationObserver(() => { watchTabs(main); if (TB.menu && !TB.menu.row.isConnected) tabMenuClose(); }).observe(main, { childList: true });
}
