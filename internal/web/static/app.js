"use strict";
// vuldeploy web platform. Plain JS, no build step; the CSP allows only this
// file, and no inline style attributes (styles are set through the CSSOM).

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];
const state = { me: null, envs: null, tags: null, view: null, timers: [], refresh: null, drawerEnv: null };

// Icons (Lucide-style strokes) ---------------------------------------------------

const ICONS = {
  dashboard: '<rect x="3" y="3" width="7" height="9" rx="1.5"/><rect x="14" y="3" width="7" height="5" rx="1.5"/><rect x="14" y="12" width="7" height="9" rx="1.5"/><rect x="3" y="16" width="7" height="5" rx="1.5"/>',
  catalog: '<path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20"/><path d="M9 7h6"/>',
  practice: '<circle cx="12" cy="12" r="10"/><circle cx="12" cy="12" r="6"/><circle cx="12" cy="12" r="2"/>',
  progress: '<path d="M6 9H4.5a2.5 2.5 0 0 1 0-5H6"/><path d="M18 9h1.5a2.5 2.5 0 0 0 0-5H18"/><path d="M4 22h16"/><path d="M10 14.66V17c0 .55-.47.98-.97 1.21C7.85 18.75 7 20.24 7 22"/><path d="M14 14.66V17c0 .55.47.98.97 1.21C16.15 18.75 17 20.24 17 22"/><path d="M18 2H6v7a6 6 0 0 0 12 0V2Z"/>',
  jobs: '<path d="M22 12h-4l-3 9L9 3l-3 9H2"/>',
  account: '<path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/>',
  users: '<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>',
  ranges: '<rect x="16" y="16" width="6" height="6" rx="1"/><rect x="2" y="16" width="6" height="6" rx="1"/><rect x="9" y="2" width="6" height="6" rx="1"/><path d="M5 16v-3a1 1 0 0 1 1-1h12a1 1 0 0 1 1 1v3"/><path d="M12 12V8"/>',
  audit: '<path d="M8 6h13"/><path d="M8 12h13"/><path d="M8 18h13"/><path d="M3 6h.01"/><path d="M3 12h.01"/><path d="M3 18h.01"/>',
  system: '<path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/>',
  copy: '<rect width="14" height="14" x="8" y="8" rx="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>',
  check: '<path d="M20 6 9 17l-5-5"/>',
  play: '<polygon points="6 3 20 12 6 21 6 3"/>',
  stop: '<rect x="5" y="5" width="14" height="14" rx="2"/>',
  reset: '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>',
  trash: '<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/>',
  logs: '<path d="m4 17 6-6-6-6"/><path d="M12 19h8"/>',
  clock: '<circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/>',
  eye: '<path d="M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/>',
  search: '<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>',
  star: '<polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/>',
  rocket: '<path d="M4.5 16.5c-1.5 1.26-2 5-2 5s3.74-.5 5-2c.71-.84.7-2.13-.09-2.91a2.18 2.18 0 0 0-2.91-.09z"/><path d="m12 15-3-3a22 22 0 0 1 2-3.95A12.88 12.88 0 0 1 22 2c0 2.72-.78 7.5-6 11a22.35 22.35 0 0 1-4 2z"/><path d="M9 12H4s.55-3.03 2-4c1.62-1.08 5 0 5 0"/><path d="M12 15v5s3.03-.55 4-2c1.08-1.62 0-5 0-5"/>',
  x: '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
  menu: '<path d="M4 6h16M4 12h16M4 18h16"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"/>',
  moon: '<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>',
  refresh: '<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>',
  plus: '<path d="M5 12h14M12 5v14"/>',
  external: '<path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>',
  shield: '<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/>',
  shuffle: '<path d="m18 14 4 4-4 4"/><path d="m18 2 4 4-4 4"/><path d="M2 18h1.4c1.3 0 2.5-.6 3.3-1.7l6.1-8.6c.7-1.1 2-1.7 3.3-1.7H22"/><path d="M2 6h1.9c1.5 0 2.9.9 3.6 2.2"/><path d="M22 18h-5.9c-1.3 0-2.6-.7-3.3-1.8l-.5-.8"/>',
  note: '<path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/>',
  server: '<rect width="20" height="8" x="2" y="2" rx="2"/><rect width="20" height="8" x="2" y="14" rx="2"/><path d="M6 6h.01M6 18h.01"/>',
  download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/><path d="M12 15V3"/>',
  key: '<circle cx="7.5" cy="15.5" r="5.5"/><path d="m21 2-9.6 9.6"/><path d="m15.5 7.5 3 3L22 7l-3-3"/>',
  left: '<path d="m15 18-6-6 6-6"/>',
  right: '<path d="m9 18 6-6-6-6"/>',
  flag: '<path d="M4 15s1-1 4-1 5 2 8 2 4-1 4-1V3s-1 1-4 1-5-2-8-2-4 1-4 1z"/><path d="M4 22v-7"/>',
  lock: '<rect width="18" height="11" x="3" y="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
  globe: '<circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/>',
  info: '<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>',
  alert: '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>',
  cpu: '<rect width="16" height="16" x="4" y="4" rx="2"/><rect width="6" height="6" x="9" y="9" rx="1"/><path d="M15 2v2M15 20v2M2 15h2M2 9h2M20 15h2M20 9h2M9 2v2M9 20v2"/>',
  layers: '<path d="m12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83Z"/><path d="m22 17.65-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65"/><path d="m22 12.65-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65"/>',
  network: '<path d="M9 2h6v6H9z"/><path d="M2 16h6v6H2z"/><path d="M16 16h6v6h-6z"/><path d="M12 8v4M5 16v-2h14v2"/>',
  hourglass: '<path d="M5 22h14"/><path d="M5 2h14"/><path d="M17 22v-4.17a2 2 0 0 0-.59-1.42L12 12l-4.41 4.41A2 2 0 0 0 7 17.83V22"/><path d="M7 2v4.17a2 2 0 0 0 .59 1.42L12 12l4.41-4.41A2 2 0 0 0 17 6.17V2"/>',
  book: '<path d="M2 3h6a4 4 0 0 1 4 4v14a3 3 0 0 0-3-3H2z"/><path d="M22 3h-6a4 4 0 0 0-4 4v14a3 3 0 0 1 3-3h7z"/>',
  sparkles: '<path d="m12 3-1.9 5.8a2 2 0 0 1-1.3 1.3L3 12l5.8 1.9a2 2 0 0 1 1.3 1.3L12 21l1.9-5.8a2 2 0 0 1 1.3-1.3L21 12l-5.8-1.9a2 2 0 0 1-1.3-1.3Z"/>',
  logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><path d="m16 17 5-5-5-5"/><path d="M21 12H9"/>',
  hash: '<path d="M4 9h16M4 15h16M10 3 8 21M16 3l-2 18"/>',
  down: '<path d="m6 9 6 6 6-6"/>',
};
function icon(name, cls = "") {
  const s = h("span", { class: "i " + cls, "aria-hidden": "true" });
  s.innerHTML = `<svg viewBox="0 0 24 24">${ICONS[name] || ""}</svg>`;
  return s;
}

// Helpers ------------------------------------------------------------------------

function esc(s) {
  return String(s ?? "").replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}
function h(tag, attrs = {}, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith("on") && typeof v === "function") el.addEventListener(k.slice(2), v);
    else if (k === "class") el.className = v;
    else if (k === "html") el.innerHTML = v;
    else if (k === "style") el.style.cssText = v; // CSSOM: allowed by the CSP, unlike style attributes
    else if (k === "value") el.value = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const kid of kids.flat(Infinity)) {
    if (kid == null || kid === false) continue;
    el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return el;
}
// put replaces an element's children, skipping null and false (the DOM's
// replaceChildren would print them as text).
function put(el, ...kids) {
  el.replaceChildren(...kids.flat(Infinity).filter(k => k != null && k !== false));
  return el;
}
function btn(label, onclick, { cls = "", ic = null, title = null, type = "button", disabled = false } = {}) {
  return h("button", { type, class: "btn " + cls, onclick, title, disabled, "aria-label": !label ? title : null },
    ic ? icon(ic) : null, label || null);
}
async function api(path, opts = {}) {
  const init = { method: opts.method || "GET", headers: {}, credentials: "same-origin" };
  if (opts.body !== undefined) {
    init.headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(opts.body);
  }
  const res = await fetch(path, init);
  if (res.status === 401) { location.href = "/"; throw new Error("logged out"); }
  const data = res.headers.get("Content-Type")?.includes("json") ? await res.json() : null;
  if (!res.ok) throw new Error(data?.error || `${res.status} ${res.statusText}`);
  return data;
}
// action, when given, is { label, href }: a link in the toast, e.g. to a job's output.
function toast(msg, kind = "", detail = null, mono = false, action = null) {
  const life = kind === "bad" || action ? 9000 : 4500;
  const t = h("div", { class: "toast " + kind, role: kind === "bad" ? "alert" : "status" },
    icon(kind === "ok" ? "check" : kind === "bad" ? "alert" : "info", "ticon"),
    h("div", {}, h("div", { class: "tmsg" }, msg), detail ? h("div", { class: "tdetail" + (mono ? " mono" : "") }, detail) : null,
      action ? h("a", { class: "btn sm toast-action", href: action.href }, action.label) : null));
  t.style.setProperty("--life", life + "ms");
  const close = () => { t.classList.add("out"); setTimeout(() => { t.remove(); raiseToasts(); }, 250); };
  t.onclick = close;
  const box = $("#toasts");
  box.append(t);
  while (box.children.length > 5) box.firstChild.remove();
  raiseToasts();
  setTimeout(close, life);
}
// raiseToasts keeps the toast area above open dialogs: it is a manual
// popover, and showing it again moves it to the top of the top layer.
function raiseToasts() {
  const box = $("#toasts");
  if (!box.showPopover) return;
  try {
    if (box.matches(":popover-open")) box.hidePopover();
    if (box.children.length) box.showPopover();
  } catch { /* popovers unsupported */ }
}
async function attempt(fn) {
  try { return await fn(); } catch (e) { if (e.message !== "logged out") toast(e.message, "bad"); }
}
function ago(ts) {
  if (!ts) return "never";
  const s = Math.round(Date.now() / 1000 - ts);
  if (s < 0) return "in " + dur(-s);
  if (s < 45) return "just now";
  return dur(s) + " ago";
}
function dur(s) {
  if (s < 90) return Math.max(0, Math.round(s)) + "s";
  if (s < 5400) return Math.round(s / 60) + "m";
  if (s < 172800) { const hrs = Math.floor(s / 3600), m = Math.round((s % 3600) / 60); return m ? `${hrs}h ${m}m` : `${hrs}h`; }
  return Math.round(s / 86400) + "d";
}
function when(ts) { return ts ? new Date(ts * 1000).toLocaleString() : "-"; }
function bytes(n) {
  if (!n) return "-";
  const u = ["B", "KiB", "MiB", "GiB", "TiB"]; let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return n.toFixed(i ? 1 : 0) + " " + u[i];
}
function greeting() {
  const hr = new Date().getHours();
  return hr < 5 ? "Working late" : hr < 12 ? "Good morning" : hr < 18 ? "Good afternoon" : "Good evening";
}
function pill(text, cls = text) { return h("span", { class: "pill " + cls }, text); }
function tagChips(list, max = 99) {
  const l = list || [];
  return [...l.slice(0, max).map(t => h("span", { class: "tag", title: `Show ${t} environments`, onclick: ev => { ev.stopPropagation(); browseTag(t); } }, t)),
    l.length > max ? h("span", { class: "tag" }, `+${l.length - max}`) : null];
}
function cveChips(list, link = true) {
  return (list || []).map(c => link
    ? h("a", { class: "cve", href: `https://nvd.nist.gov/vuln/detail/${encodeURIComponent(c)}`, target: "_blank", rel: "noopener noreferrer", onclick: ev => ev.stopPropagation() }, c)
    : h("span", { class: "cve" }, c));
}
function browseTag(t) {
  closeAll();
  Object.assign(catalogState, { tag: t, text: "", filter: "", page: 0 });
  if (state.view === "catalog") route(); else location.hash = "#catalog";
}
function meter(frac) {
  const f = Math.max(0, Math.min(1, frac || 0));
  const bar = h("div");
  bar.style.width = "0%";
  requestAnimationFrame(() => requestAnimationFrame(() => { bar.style.width = (f * 100).toFixed(1) + "%"; }));
  return h("div", { class: "meter" + (f >= 1 ? " full" : f > 0.85 ? " high" : "") }, bar);
}
function stat(ic, label, value, sub, frac = null, tone = "") {
  return h("div", { class: "stat" },
    h("div", { class: "stat-top" }, h("span", { class: "stat-icon " + tone }, icon(ic)), label),
    h("div", { class: "stat-value" }, value), sub ? h("div", { class: "stat-sub" }, sub) : null,
    frac != null ? meter(frac) : null);
}
// A header is its content, or { th: content, cls } to class the column's header.
function table(headers, rows, emptyText = "Nothing here yet.", cls = "") {
  if (!rows.length) return empty("layers", emptyText);
  const th = x => x && x.th !== undefined ? h("th", { class: x.cls }, x.th) : h("th", {}, x);
  // On phones a table becomes one card per row; each cell is labelled with its column's name.
  const labels = headers.map(x => typeof x === "string" ? x : typeof x?.th === "string" ? x.th : "");
  for (const tr of rows) [...tr.children].forEach((td, i) => { if (labels[i]) td.dataset.label = labels[i]; });
  return h("div", { class: "table-wrap" }, h("table", { class: ("grid " + (cls || "stacked")).trim() },
    h("thead", {}, h("tr", {}, headers.map(th))), h("tbody", {}, rows)));
}
// The sidebar is a drawer on narrow screens.
function setNav(open) {
  document.body.classList.toggle("nav-open", open);
  $("#scrim").hidden = !open;
  $("#menu-btn").setAttribute("aria-expanded", open);
}
function empty(ic, title, text = null, ...actions) {
  return h("div", { class: "empty" }, h("div", { class: "empty-icon" }, icon(ic)), h("strong", {}, title),
    text ? h("div", {}, text) : null, actions.length ? h("div", { class: "row" }, actions) : null);
}
function section(title, body, ...tools) {
  return h("section", { class: "section" }, h("div", { class: "section-head" }, h("h2", {}, title), h("span", { class: "spacer" }), tools), body);
}
function avatar(name) { return h("span", { class: "avatar" }, (name || "?").slice(0, 1)); }
const isAdmin = () => state.me?.user?.role === "admin";
function every(ms, fn) { const t = setInterval(fn, ms); state.timers.push(t); return t; }
function setView(...nodes) {
  const v = $("#view");
  put(v, ...nodes);
  v.style.animation = "none"; void v.offsetWidth; v.style.animation = "";
  return v;
}
function setTitle(title, sub = "") {
  $("#page-title").textContent = title;
  put($("#page-sub"), sub);
  state.title = title;
  docTitle();
}
// The tab title counts running jobs, so progress shows from another tab.
function docTitle() {
  document.title = (state.activeJobs ? `(${state.activeJobs}) ` : "") + `${state.title || "vuldeploy"} · vuldeploy`;
}

// Warn once when one of your labs has 10 minutes left, wherever you are in the app.
const warnedExpiry = new Set();
async function checkExpiry() {
  const labs = await api("/api/labs").catch(() => null);
  if (!labs) return;
  const now = Date.now() / 1000;
  for (const l of labs) {
    const left = l.expires - now;
    if (!l.expires || left <= 0 || left > 600 || warnedExpiry.has(l.project)) continue;
    warnedExpiry.add(l.project);
    toast(`${l.alias} expires in ${Math.max(1, Math.round(left / 60))} min`, "bad", "Extend it from its card to keep it.", false,
      state.view === "dashboard" ? null : { label: "Go to my labs", href: "#dashboard" });
  }
}

// The catalog keeps its search and filters when the page reloads.
function saveCatalogState() {
  const { text, tag, filter, page } = catalogState;
  try { sessionStorage.setItem("vd-catalog", JSON.stringify({ text, tag, filter, page })); } catch { /* storage blocked */ }
}
function loadCatalogState() {
  try { Object.assign(catalogState, JSON.parse(sessionStorage.getItem("vd-catalog") || "{}")); } catch { /* ignore */ }
}
function selectionInside(el) {
  const s = getSelection();
  return s && !s.isCollapsed && el.contains(s.anchorNode);
}

// Copying ---------------------------------------------------------------------------
// navigator.clipboard only exists on HTTPS and localhost; the platform is
// usually served over plain HTTP on the LAN, so fall back to execCommand, and
// to a dialog with the text selected when that fails too.

function topLayer() { return dialogs.length ? dialogs[dialogs.length - 1] : document.body; }
async function copy(text, what = "Copied", el = null) {
  let ok = false;
  if (window.isSecureContext && navigator.clipboard) {
    try { await navigator.clipboard.writeText(text); ok = true; } catch { /* fall through */ }
  }
  if (!ok) {
    const ta = h("textarea", { readonly: true, "aria-hidden": "true", tabindex: "-1" });
    ta.value = text;
    ta.style.cssText = "position:fixed;top:0;left:0;width:2px;height:2px;opacity:0;padding:0;border:0;";
    const prev = document.activeElement;
    topLayer().append(ta);
    ta.focus(); ta.select(); ta.setSelectionRange(0, text.length);
    try { ok = document.execCommand("copy"); } catch { ok = false; }
    ta.remove();
    prev?.focus?.({ preventScroll: true });
  }
  if (ok) {
    toast(what, "ok", text.length > 160 ? text.slice(0, 160) + "…" : text, true);
    if (el) { el.classList.add("copied"); setTimeout(() => el.classList.remove("copied"), 1200); }
    return;
  }
  const input = h("textarea", { readonly: true, rows: Math.min(8, text.split("\n").length + 1) });
  input.value = text;
  ask({ title: "Copy this", text: "Your browser blocked copying. The text is selected: press Ctrl+C (⌘C on a Mac).",
    body: input, ok: "Done", cancel: null, ic: "copy" });
  setTimeout(() => { input.focus(); input.select(); }, 60);
}
function copyBtn(text, what, title = "Copy") {
  const b = btn(null, ev => { ev.stopPropagation(); copy(typeof text === "function" ? text() : text, what, b); },
    { cls: "ghost sm icon-only copy-btn", ic: "copy", title });
  return b;
}

// Dialogs ---------------------------------------------------------------------------

const dialogs = [];
function openDialog(d) {
  if (!d.open) { d.showModal(); dialogs.push(d); }
  return d;
}
function trackClose(d) {
  d.addEventListener("close", () => { const i = dialogs.indexOf(d); if (i >= 0) dialogs.splice(i, 1); });
  d.addEventListener("click", ev => { if (ev.target === d) d.close(); }); // backdrop click
}
function closeAll() { for (const d of [...dialogs].reverse()) d.close(); }

function modal(title, body, { tools = [], size = "" } = {}) {
  const d = $("#modal");
  d.className = "modal " + size;
  $("#modal-title").textContent = title;
  put($("#modal-tools"), ...tools);
  put($("#modal-body"), body);
  return openDialog(d);
}
function closeModal() { $("#modal").close(); }

// ask shows a confirmation dialog. With input it resolves to the input's
// value, otherwise to true; Cancel resolves to null.
function ask({ title, text = "", ok = "OK", cancel = "Cancel", danger = false, input = null, body = null, ic = null, quick = null }) {
  return new Promise(resolve => {
    const d = $("#ask");
    let result = null;
    const done = v => { result = v; d.close(); };
    const accept = () => done(input ? input.value : true);
    const okBtn = btn(ok, accept, { cls: danger ? "danger solid" : "primary" });
    const form = h("form", { onsubmit: ev => { ev.preventDefault(); accept(); } },
      h("div", { class: "ask-icon" + (danger ? " bad" : "") }, icon(ic || (danger ? "alert" : "info"), "lg")),
      h("h3", {}, title), text ? h("p", {}, text) : null, body, input,
      quick ? h("div", { class: "quick" }, quick.map(([label, v]) => btn(label, () => { input.value = v; input.focus(); }, { cls: "sm" }))) : null,
      h("div", { class: "buttons" }, cancel ? btn(cancel, () => done(null), { cls: "ghost" }) : null, okBtn));
    put(d, form);
    d.addEventListener("close", () => resolve(result), { once: true });
    openDialog(d);
    setTimeout(() => (input || okBtn).focus(), 30);
  });
}

// Jobs ------------------------------------------------------------------------------

async function runAction(action, body = {}, quiet = false) {
  const job = await attempt(() => api("/api/actions/" + action, { method: "POST", body }));
  if (!job) return null;
  if (!quiet) toast("Started", "", job.title);
  watchJob(job.id);
  refreshJobsBadge();
  return job;
}
const watching = new Set();
async function watchJob(id) {
  if (watching.has(id)) return;
  watching.add(id);
  for (;;) {
    await new Promise(r => setTimeout(r, 1500));
    const d = await api(`/api/jobs/${id}?since=1000000`).catch(() => null);
    if (!d) break;
    const j = d.job;
    if (["done", "failed", "cancelled"].includes(j.status)) {
      const word = { done: "Finished", failed: "Failed", cancelled: "Cancelled" }[j.status];
      const action = j.status === "failed" ? { label: "View output", href: `#jobs/${id}` }
        : j.status === "done" && /^(deploy|random|reset)\b/.test(j.title) && state.view !== "dashboard" ? { label: "Go to my labs", href: "#dashboard" } : null;
      toast(`${word}: ${j.title}`, j.status === "done" ? "ok" : "bad", j.error || null, false, action);
      break;
    }
  }
  watching.delete(id);
  refreshJobsBadge();
  afterChange();
}
// afterChange refreshes what is on screen after a job ends.
function afterChange() {
  if (state.refresh) state.refresh(); else if (["users", "system"].includes(state.view)) route();
  if ($("#drawer").open && state.drawerEnv) showEnv(state.drawerEnv, true);
}
async function refreshJobsBadge() {
  const list = await api("/api/jobs").catch(() => []);
  const active = list.filter(j => j.status === "queued" || j.status === "running");
  const b = $("#jobs-badge");
  b.textContent = active.length; b.hidden = !active.length;
  const live = $("#jobs-live");
  live.hidden = !active.length;
  $("#jobs-live-text").textContent = active.length === 1 ? active[0].title : `${active.length} jobs running`;
  state.activeJobs = active.length;
  docTitle();
  for (const j of active) watchJob(j.id);
}

// Markdown (small and safe: everything is escaped first) ------------------------------

function markdown(text, envID) {
  const lines = text.replace(/\r/g, "").split("\n");
  const out = [];
  let i = 0, list = null, para = [];
  const flush = () => {
    if (para.length) { out.push("<p>" + inline(para.join(" "), envID) + "</p>"); para = []; }
    if (list) { out.push(`</${list}>`); list = null; }
  };
  while (i < lines.length) {
    const line = lines[i];
    const fence = line.match(/^\s*(```|~~~)\s*([\w+-]*)/);
    if (fence) {
      flush();
      const code = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith(fence[1])) code.push(lines[i++]);
      i++;
      out.push(`<pre><code>${esc(code.join("\n"))}</code></pre>`);
      continue;
    }
    let m;
    if ((m = line.match(/^(#{1,6})\s+(.*)/))) { flush(); out.push(`<h${m[1].length}>${inline(m[2], envID)}</h${m[1].length}>`); }
    else if ((m = line.match(/^\s*[-*+]\s+(.*)/)) || (m = line.match(/^\s*\d+[.)]\s+(.*)/))) {
      const kind = /^\s*\d/.test(line) ? "ol" : "ul";
      if (para.length) { out.push("<p>" + inline(para.join(" "), envID) + "</p>"); para = []; }
      if (list !== kind) { if (list) out.push(`</${list}>`); out.push(`<${kind}>`); list = kind; }
      out.push("<li>" + inline(m[1], envID) + "</li>");
    } else if ((m = line.match(/^>\s?(.*)/))) { flush(); out.push("<blockquote>" + inline(m[1], envID) + "</blockquote>"); }
    else if (/^\s*$/.test(line)) flush();
    else if (/^\s*\|/.test(line)) {
      flush();
      const rows = [];
      while (i < lines.length && /^\s*\|/.test(lines[i])) rows.push(lines[i++]);
      const cells = r => r.trim().replace(/^\||\|$/g, "").split("|").map(c => inline(c.trim(), envID));
      const body = rows.filter(r => !/^\s*\|[\s:|-]+\|\s*$/.test(r));
      if (body.length) {
        out.push('<div class="table-wrap"><table class="grid"><thead><tr>' + cells(body[0]).map(c => `<th>${c}</th>`).join("") + "</tr></thead><tbody>" +
          body.slice(1).map(r => "<tr>" + cells(r).map(c => `<td>${c}</td>`).join("") + "</tr>").join("") + "</tbody></table></div>");
      }
      continue;
    } else para.push(line.trim());
    i++;
  }
  flush();
  return out.join("\n");
}
function inline(s, envID) {
  const codes = [];
  s = s.replace(/`([^`]+)`/g, (_, c) => { codes.push(c); return `\u0000${codes.length - 1}\u0000`; });
  s = esc(s);
  s = s.replace(/!\[([^\]]*)\]\(([^)\s]+)[^)]*\)/g, (_, alt, src) => {
    const name = src.replace(/^\.\//, "");
    if (/^[\w.-]+\.(png|jpe?g|gif|webp|svg)$/i.test(name))
      return `<img alt="${alt}" src="/api/envs/${envID}/files/${encodeURIComponent(name)}" loading="lazy">`;
    return `[image: ${alt}]`;
  });
  s = s.replace(/\[([^\]]+)\]\(([^)\s]+)[^)]*\)/g, (_, t, href) =>
    /^https?:/i.test(href) ? `<a href="${href}" target="_blank" rel="noopener noreferrer">${t}</a>` : t);
  s = s.replace(/&lt;(https?:\/\/[^\s&]+)&gt;/g, '<a href="$1" target="_blank" rel="noopener noreferrer">$1</a>');
  s = s.replace(/(^|[\s(])(https?:\/\/[^\s<)]+)/g, '$1<a href="$2" target="_blank" rel="noopener noreferrer">$2</a>');
  s = s.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>").replace(/(^|\W)\*([^*\s][^*]*)\*/g, "$1<em>$2</em>");
  return s.replace(/\u0000(\d+)\u0000/g, (_, n) => `<code>${esc(codes[n])}</code>`);
}
function addCodeCopy(root) {
  for (const pre of $$("pre", root)) {
    const code = $("code", pre);
    if (code) pre.prepend(copyBtn(() => code.textContent, "Copied the snippet", "Copy snippet"));
    pre.firstChild.classList.add("copy-code");
  }
}

// Router ----------------------------------------------------------------------------

const views = {
  dashboard: viewDashboard, catalog: viewCatalog, practice: viewPractice, progress: viewProgress,
  jobs: viewJobs, docs: viewDocs, account: viewAccount, users: viewUsers, ranges: viewRanges, audit: viewAudit, system: viewSystem,
};
const TITLES = {
  dashboard: "Dashboard", catalog: "Catalog", practice: "Practice", progress: "Progress", jobs: "Jobs", docs: "Docs", account: "Account",
  users: "Users", ranges: "All labs", audit: "Audit log", system: "System",
};
const ADMIN_VIEWS = ["users", "ranges", "audit", "system"];
async function route() {
  for (const t of state.timers) clearInterval(t);
  state.timers = [];
  state.refresh = null;
  let [name, arg] = location.hash.slice(1).split("/");
  if (name === "help") { name = "docs"; history.replaceState(null, "", "#docs"); }
  if (!views[name] || (ADMIN_VIEWS.includes(name) && !isAdmin())) name = "dashboard";
  const changed = state.view !== name;
  state.view = name;
  setNav(false);
  for (const a of $$("[data-view]")) a.classList.toggle("active", a.dataset.view === name);
  setTitle(TITLES[name]);
  if (changed) { setView(skeleton()); scrollTo(0, 0); }
  try { await views[name](arg ? decodeURIComponent(arg) : ""); }
  catch (e) { if (e.message !== "logged out") setView(empty("alert", "Something went wrong", e.message, btn("Try again", route, { ic: "refresh" }))); }
}
// stale is true when the user went to another page while this one loaded:
// it must not draw over the new page.
const stale = name => state.view !== name;
function skeleton() {
  return h("div", {}, h("div", { class: "sk-stats" }, [1, 2, 3, 4].map(() => h("div", { class: "skeleton" }))), h("div", { class: "skeleton sk-block" }));
}

// Labs ------------------------------------------------------------------------------

// endpointRow shows one port of a lab: IP:port first (click to copy), and the
// DNS name on the range under it.
function endpointRow(ep, running) {
  const has = !!ep.ip;
  const addr = has ? `${ep.ip}:${ep.port}` : `${ep.name}:${ep.port}`;
  const ip = h("span", { class: "ip", title: "Click to copy" }, has ? ep.ip : ep.name, h("span", { class: "port" }, ":" + ep.port),
    ep.proto === "udp" ? h("span", { class: "faint" }, "/udp") : null);
  ip.onclick = () => copy(addr, "Copied the address", row);
  const name = has ? h("span", { class: "name", title: "Click to copy the range name" }, `${ep.name}:${ep.port}`) : h("span", { class: "name" }, running ? "no IP yet" : "start the lab to get an IP");
  if (has) name.onclick = () => copy(`${ep.name}:${ep.port}`, "Copied the range name", row);
  const row = h("div", { class: "endpoint" + (has ? "" : " off") },
    h("span", { class: "svc", title: ep.service }, ep.service),
    h("div", { class: "addr" }, ip, name),
    copyBtn(addr, "Copied the address", "Copy address"));
  return row;
}
function expiryBadge(l) {
  if (l.expired) return h("span", { class: "expiry gone" }, icon("hourglass"), "expired");
  if (!l.expires) return h("span", { class: "expiry", title: "This lab does not expire" }, icon("clock"), "no expiry");
  const el = h("span", { class: "expiry", "data-expires": l.expires, title: "Expires " + when(l.expires) }, icon("clock"), h("span", { class: "left" }));
  tickExpiry(el);
  return el;
}
function tickExpiry(el) {
  const left = +el.dataset.expires - Date.now() / 1000;
  $(".left", el).textContent = left > 0 ? dur(left) + " left" : "expiring…";
  el.classList.toggle("soon", left > 0 && left < 1800);
  el.classList.toggle("gone", left <= 0);
}

// Small, single-container labs with a clear walkthrough.
const STARTERS = [
  ["flask/ssti", "Template injection in a tiny Flask app"],
  ["php/CVE-2012-1823", "PHP-CGI argument injection to code execution"],
  ["tomcat/CVE-2017-12615", "Upload a JSP web shell with HTTP PUT"],
  ["struts2/s2-045", "OGNL injection through a header"],
  ["thinkphp/5-rce", "ThinkPHP 5 remote code execution"],
];
// welcome replaces the empty dashboard: how it works, and labs to start with.
function welcome() {
  const list = h("div", { class: "starters" }, h("div", { class: "skeleton", style: "height:140px" }));
  loadCatalog().then(() => {
    const rows = STARTERS.map(([path, why]) => [state.envs.find(e => e.path === path), why]).filter(([e]) => e);
    put(list, rows.map(([e, why]) => h("div", { class: "starter" },
      h("div", { class: "grow" },
        h("a", { href: `#catalog/${e.id}`, onclick: ev => { ev.preventDefault(); showEnv(e.id); } }, e.path),
        h("div", { class: "muted small" }, why)),
      btn("Deploy", () => deploy([e.id]), { cls: "sm primary", ic: "rocket" }))));
  }).catch(() => put(list));
  const reach = "Its card on the Dashboard lists its addresses on the range.";
  return h("div", { class: "welcome" },
    h("h3", {}, "Welcome! Here is how it works"),
    h("ol", { class: "steps" },
      h("li", {}, h("strong", {}, "Deploy a lab. "), "Pick one below, or browse the catalog."),
      h("li", {}, h("strong", {}, "Attack it. "), reach),
      h("li", {}, h("strong", {}, "Learn. "), "Click the lab's name for its walkthrough, then mark it solved.")),
    h("h3", {}, "Good first labs"), list,
    h("div", { class: "row" },
      btn("Browse the catalog", () => { location.hash = "#catalog"; }, { ic: "catalog" }),
      btn("Mystery lab", () => { location.hash = "#practice"; }, { cls: "ghost", ic: "shuffle" }),
      btn("Docs", () => { location.hash = "#docs"; }, { cls: "ghost", ic: "book" })));
}
function labCard(l, { owner = false } = {}) {
  const st = { running: "running", partial: "partial", stopped: "stopped" }[l.state] || "stopped";
  const title = l.hidden
    ? h("div", { class: "lab-title" }, h("strong", {}, l.alias), h("div", { class: "sub" }, "Mystery lab: find out what it is"))
    : h("div", { class: "lab-title" },
      h("a", { href: `#catalog/${l.id}`, onclick: ev => { ev.preventDefault(); showEnv(l.id); } }, `${l.path}`),
      h("div", { class: "sub", title: l.name }, l.name || ""));
  const act = (action, label, ic, opts = {}) => btn(label, async () => {
    if (opts.confirm) {
      const ok = await ask({ title: opts.confirm[0], text: opts.confirm[1], ok: opts.ok || label, danger: !!opts.danger, ic });
      if (!ok) return;
    }
    runAction(action, { labs: [l.project] });
  }, { cls: "sm " + (opts.danger ? "danger ghost" : "ghost") + (label ? "" : " icon-only"), ic, title: opts.title });
  const eps = l.endpoints || [];
  const running = l.state !== "stopped";
  const endpoints = eps.length
    ? eps.map(ep => endpointRow(ep, running))
    : [h("div", { class: "endpoint off" }, h("span", { class: "svc" }, "ip"),
      h("div", { class: "addr" }, h("span", { class: "ip" }, l.ip || "—"), h("span", { class: "name" }, "no ports published")),
      l.ip ? copyBtn(l.ip, "Copied the IP") : null)];
  return h("article", { class: "lab " + st, "data-project": l.project },
    h("div", { class: "lab-head" }, h("span", { class: "dot " + st, title: l.state }), title, expiryBadge(l)),
    h("div", { class: "lab-meta" },
      owner ? h("span", { class: "owner" }, avatar(l.owner || "admin"), l.owner || "admin") : null,
      l.hidden ? pill("mystery", "mystery") : [l.id ? h("span", { class: "env-id" }, `#${l.id}`) : null, cveChips(l.cves)],
      l.state !== "running" ? pill(l.state, st) : null,
      l.solved ? pill("solved") : null,
      isAdmin() && l.egress ? pill("egress") : null),
    h("div", { class: "endpoints" }, endpoints),
    h("div", { class: "lab-foot" },
      l.state !== "running" ? act("start", "Start", "play") : act("stop", "Stop", "stop"),
      act("reset", "Reset", "reset", { confirm: [`Reset ${l.alias}?`, "It is removed with its data and deployed again from scratch."] }),
      btn("Logs", () => showLogs(l), { cls: "ghost sm", ic: "logs" }),
      l.expires && !l.expired ? btn("Extend", () => extend(l), { cls: "ghost sm", ic: "clock", title: "Push the expiry back" }) : null,
      l.hidden ? btn("Reveal", () => reveal(l), { cls: "ghost sm", ic: "eye" }) : null,
      !l.hidden && l.id ? btn("Guide", () => showEnv(l.id), { cls: "ghost sm", ic: "book", title: "Open the walkthrough" }) : null,
      h("span", { class: "spacer" }),
      act("down", "", "trash", { danger: true, title: "Remove", ok: "Remove", confirm: [`Remove ${l.alias}?`, "Its containers and data are deleted."] })));
}
function labsSig(labs) {
  return JSON.stringify(labs.map(l => [l.project, l.state, l.expires, l.expired, l.endpoints, l.solved, l.owner]));
}

async function extend(l) {
  const q = state.me.quota;
  const cap = q.ttl && !isAdmin() ? ` You can extend by at most ${q.ttl}.` : "";
  const input = h("input", { type: "number", min: "0.25", step: "0.25", value: "4" });
  const hrs = await ask({ title: `Extend ${l.alias}`, text: "The lab will expire this many hours from now." + cap, ok: "Extend",
    input, ic: "clock", quick: [["1h", 1], ["2h", 2], ["4h", 4], ["8h", 8]] });
  if (hrs == null) return;
  const n = parseFloat(hrs);
  if (!(n > 0)) return toast("Give a number of hours", "bad");
  const r = await attempt(() => api(`/api/labs/${encodeURIComponent(l.project)}/extend`, { method: "POST", body: { hours: n } }));
  if (r) { toast("Expiry extended", "ok", r.expires ? "until " + when(r.expires) : null); afterChange(); }
}

async function reveal(l) {
  if (!await ask({ title: `Reveal ${l.alias}?`, text: "You will see which environment it is. This is recorded in your history.", ok: "Reveal", ic: "eye" })) return;
  const d = await attempt(() => api(`/api/labs/${encodeURIComponent(l.project)}/reveal`));
  if (!d) return;
  const e = d.environment;
  modal(`${l.alias} is…`, h("div", { class: "stack" },
    e ? h("div", { class: "stack" },
      h("div", {}, h("h2", {}, e.path), h("div", { class: "muted" }, e.name)),
      h("div", { class: "chips" }, cveChips(e.cves), tagChips(e.tags)),
      h("div", { class: "row" }, btn("Open walkthrough", () => { closeModal(); showEnv(e.id); }, { cls: "primary", ic: "book" })))
      : h("p", {}, `${d.path} (no longer in the catalog)`)), { size: "small" });
}

async function showLogs(l) {
  const pre = h("pre", { class: "console" }, "Loading…");
  const svc = h("select", {}, h("option", { value: "" }, "all services"),
    ...(l.hidden ? [] : (l.containers || []).map(c => h("option", { value: c.service }, c.service))));
  const tail = h("select", {}, ...[100, 500, 2000].map(n => h("option", { value: n }, `last ${n} lines`)));
  const follow = h("input", { type: "checkbox" });
  let timer = null;
  const load = async () => {
    const q = new URLSearchParams({ tail: tail.value });
    if (svc.value) q.set("service", svc.value);
    const d = await api(`/api/labs/${encodeURIComponent(l.project)}/logs?${q}`).catch(e => ({ text: e.message }));
    const stick = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 30;
    pre.textContent = d.text || "(no output)";
    if (stick || !timer) pre.scrollTop = pre.scrollHeight;
  };
  svc.onchange = tail.onchange = load;
  follow.onchange = () => { clearInterval(timer); timer = follow.checked ? setInterval(() => $("#modal").open ? load() : clearInterval(timer), 3000) : null; };
  $("#modal").addEventListener("close", () => clearInterval(timer), { once: true });
  modal(`Logs · ${l.alias}`, pre, { tools: [l.hidden ? null : svc, tail, h("label", { class: "check small" }, follow, "follow"), btn(null, load, { cls: "ghost sm icon-only", ic: "refresh", title: "Refresh" })].filter(Boolean) });
  load();
}

// Dashboard ------------------------------------------------------------------------

async function viewDashboard() {
  const [o, labs] = await Promise.all([api("/api/overview"), api("/api/labs")]);
  if (stale("dashboard")) return;
  state.me.quota = o.quota;
  setTitle(`${greeting()}, ${o.user.username}`, rangeLine(o));
  const statsBox = h("div", { class: "stats" });
  const labsBox = h("div", {});
  const countEl = h("span", { class: "count" });
  const tools = h("div", { class: "row" });
  const resources = h("div", {}, h("div", { class: "muted small" }, "Loading…"));
  const drawStats = (o, labs) => {
    const q = o.quota;
    const memFrac = o.memory.total ? 1 - o.memory.available / o.memory.total : null;
    put(statsBox, 
      stat("layers", "Running labs", [String(o.running), q.max_labs ? h("small", {}, ` / ${q.max_labs}`) : null],
        `${o.labs} on your range`, q.max_labs ? o.running / q.max_labs : null),
      stat("flag", "Solved", [String(o.solved), h("small", {}, ` / ${o.environments}`)],
        h("a", { href: "#progress" }, "See progress →"), o.solved / Math.max(1, o.environments), "ok"),
      stat("catalog", "Catalog", String(o.environments),
        o.new ? h("a", { href: "#catalog/?new" }, `${o.new} new since the last update →`) : `Vulhub ${String(o.vulhub_rev || "").slice(0, 8)}`, null, "info"),
      memFrac != null ? stat("cpu", "Host memory", `${Math.round(memFrac * 100)}%`, `${bytes(o.memory.available)} free of ${bytes(o.memory.total)}`, memFrac, "warn") : null);
    countEl.textContent = labs.length ? String(labs.length) : "";
    put(tools, 
      labs.length ? btn("Copy hosts", copyHosts, { cls: "ghost sm", ic: "copy", title: "Copy /etc/hosts lines for your labs" }) : null,
      labs.some(l => l.state === "running") ? btn("Stop all", () => runAction("stop", { all: true }), { cls: "ghost sm", ic: "stop" }) : null,
      labs.length ? btn("Remove all", async () => {
        if (await ask({ title: `Remove all ${labs.length} lab(s)?`, text: "Every lab on your range is deleted with its data.", ok: "Remove all", danger: true, ic: "trash" })) runAction("destroy");
      }, { cls: "danger ghost sm", ic: "trash" }) : null,
      btn("Deploy", () => { location.hash = "#catalog"; }, { cls: "primary sm", ic: "plus" }));
  };
  const drawLabs = labs => {
    put(labsBox, labs.length
      ? h("div", { class: "lab-grid", id: "labs" }, labs.map(l => labCard(l)))
      : welcome());
  };
  const limits = [];
  const q = o.quota;
  if (q.memory) limits.push(`${q.memory} memory per container`);
  if (q.ttl) limits.push(`labs expire after ${q.ttl}`);
  if (!isAdmin()) limits.push("labs have no internet access");
  setView(statsBox,
    limits.length ? h("div", { class: "alert info", style: "margin-top:16px" }, icon("info"), h("div", {}, "Your limits: " + limits.join(" · ") + ".")) : null,
    h("section", { class: "section" }, h("div", { class: "section-head" }, h("h2", {}, "My labs"), countEl, h("span", { class: "spacer" }), tools), labsBox),
    section("Resource use", resources, btn(null, () => loadResources(resources, false), { cls: "ghost sm icon-only", ic: "refresh", title: "Refresh" })));
  drawStats(o, labs);
  drawLabs(labs);
  loadResources(resources, false);
  let sig = labsSig(labs);
  state.refresh = async () => {
    const r = await Promise.all([api("/api/overview"), api("/api/labs")]).catch(() => null);
    if (!r || state.view !== "dashboard") return;
    drawStats(r[0], r[1]);
    const s = labsSig(r[1]);
    if (s !== sig && !selectionInside(labsBox)) { sig = s; drawLabs(r[1]); }
  };
  every(8000, () => !document.hidden && state.refresh?.());
  every(30000, () => !document.hidden && loadResources(resources, false));
}
function rangeLine(o) {
  const n = o.network;
  return h("span", { class: "row" }, icon("network"), h("span", { class: "mono" }, o.range.network),
    n ? ` · ${n.subnets.join(", ")} · ${n.internal ? "isolated" : "internet access"}` : " · created on first deploy");
}
async function copyHosts() {
  const d = await attempt(() => api("/api/hosts"));
  if (d) d.text ? copy(d.text + "\n", "Copied hosts lines") : toast("No running lab has an IP yet", "bad");
}

async function loadResources(el, all) {
  const d = await api("/api/resources" + (all ? "?all=1" : "")).catch(e => ({ error: e.message }));
  if (d.error) { put(el, h("div", { class: "alert bad" }, icon("alert"), h("div", {}, d.error))); return; }
  const pct = s => parseFloat(String(s).replace("%", "")) || 0;
  const rows = d.containers.map(c => h("tr", {},
    all ? h("td", {}, h("span", { class: "owner" }, avatar(c.owner || "admin"), c.owner || "admin")) : null,
    h("td", {}, h("strong", {}, c.alias)), h("td", { class: "mono small hide-sm" }, c.service),
    h("td", { class: "tight" }, c.cpu), h("td", { class: "tight" }, c.memory),
    h("td", { class: "hide-sm", style: "min-width:140px" }, h("div", { class: "row" }, h("span", { class: "small", style: "width:52px" }, c.mem_perc), h("div", { style: "flex:1" }, meter(pct(c.mem_perc) / 100))))));
  put(el, table([...(all ? ["Owner"] : []), "Lab", { th: "Service", cls: "hide-sm" }, "CPU", "Memory", { th: "Mem %", cls: "hide-sm" }], rows, "No running containers."));
}

// Catalog ---------------------------------------------------------------------------

const catalogState = { text: "", tag: "", filter: "", page: 0, selected: new Set() };
const PAGE = 50;
const FILTERS = [["", "All"], ["deployed", "Deployed"], ["favorite", "Favorites"], ["unsolved", "Unsolved"], ["solved", "Solved"], ["new", "New"], ["has_notes", "Notes"]];

async function loadCatalog(force) {
  if (!state.envs || force) [state.envs, state.tags] = await Promise.all([api("/api/envs"), state.tags ? state.tags : api("/api/tags")]);
}

async function viewCatalog(arg) {
  if (arg === "?new") { catalogState.filter = "new"; history.replaceState(null, "", "#catalog"); }
  await loadCatalog(true);
  if (stale("catalog")) return;
  renderCatalog();
  if (arg && /^\d+$/.test(arg)) showEnv(+arg);
}

function filteredEnvs() {
  const words = catalogState.text.toLowerCase().split(/\s+/).filter(Boolean);
  return state.envs.filter(e => {
    if (catalogState.tag && !e.tags.includes(catalogState.tag)) return false;
    const f = catalogState.filter;
    if (f && !(f === "unsolved" ? !e.solved : e[f])) return false;
    if (!words.length) return true;
    const hay = `${e.id} ${e.path} ${e.name} ${e.app} ${(e.cves || []).join(" ")} ${e.tags.join(" ")}`.toLowerCase();
    return words.every(w => hay.includes(w));
  });
}

function renderCatalog() {
  const cs = catalogState;
  setTitle("Catalog", `${state.envs.length} vulnerable environments from Vulhub`);
  const search = h("input", { type: "search", placeholder: "Search name, app, CVE or ID", value: cs.text, id: "catalog-search", "aria-label": "Search the catalog" });
  const tagSel = h("select", { "aria-label": "Category" }, h("option", { value: "" }, "All categories"),
    ...state.tags.map(t => h("option", { value: t.tag, selected: t.tag === cs.tag }, `${t.tag} (${t.count})`)));
  const seg = h("div", { class: "seg", role: "tablist" });
  const drawSeg = () => put(seg, ...FILTERS.map(([v, t]) => h("button", { type: "button", class: v === cs.filter ? "active" : "",
    onclick: () => { cs.filter = v; cs.page = 0; drawSeg(); draw(); } }, t)));
  const count = h("span", { class: "muted small" });
  const list = h("div", {});
  const bar = h("div", { class: "selection-bar", hidden: true });
  const drawBar = () => {
    const n = cs.selected.size;
    bar.hidden = !n;
    if (!n) return;
    put(bar, h("strong", {}, `${n} selected`),
      btn("Clear", () => { cs.selected.clear(); drawBar(); draw(); }, { cls: "ghost sm" }),
      isAdmin() ? btn("Pull images", () => runAction("pull", { envs: [...cs.selected].map(String) }), { cls: "sm", ic: "download" }) : null,
      btn(`Deploy ${n}`, () => deploy([...cs.selected], () => { cs.selected.clear(); drawBar(); draw(); }), { cls: "primary sm", ic: "rocket" }));
  };
  const draw = () => {
    const envs = filteredEnvs();
    const pages = Math.max(1, Math.ceil(envs.length / PAGE));
    cs.page = Math.min(cs.page, pages - 1);
    const slice = envs.slice(cs.page * PAGE, cs.page * PAGE + PAGE);
    count.textContent = `${envs.length} of ${state.envs.length}`;
    const all = h("input", { type: "checkbox", title: "Select this page", "aria-label": "Select this page", checked: slice.length && slice.every(e => cs.selected.has(e.id)) });
    all.onchange = () => { for (const e of slice) all.checked ? cs.selected.add(e.id) : cs.selected.delete(e.id); draw(); drawBar(); };
    const rows = slice.map(e => {
      const cb = h("input", { type: "checkbox", checked: cs.selected.has(e.id), "aria-label": "Select " + e.path });
      cb.onclick = ev => ev.stopPropagation();
      cb.onchange = () => { cb.checked ? cs.selected.add(e.id) : cs.selected.delete(e.id); tr.classList.toggle("selected", cb.checked); drawBar(); };
      const star = btn(null, async ev => {
        ev.stopPropagation();
        const p = await attempt(() => api(`/api/envs/${e.id}/progress`, { method: "PUT", body: { favorite: !e.favorite } }));
        if (p) { e.favorite = !!p.favorite; star.classList.toggle("on", e.favorite); }
      }, { cls: "ghost sm icon-only star" + (e.favorite ? " on" : ""), ic: "star", title: "Favorite" });
          const tr = h("tr", { class: "clickable" + (cs.selected.has(e.id) ? " selected" : ""), onclick: () => showEnv(e.id) },
        h("td", { class: "tight" }, cb),
        h("td", { class: "tight" }, h("span", { class: "env-id" }, `#${e.id}`)),
        h("td", { class: "tight" }, star),
        h("td", {}, h("div", { class: "row" }, h("span", { class: "env-title" }, e.path), e.new ? pill("new") : null),
          h("div", { class: "env-name", title: e.name }, e.name)),
        h("td", { class: "hide-sm" }, h("div", { class: "chips" }, cveChips(e.cves).slice(0, 2), (e.cves || []).length > 2 ? h("span", { class: "tag" }, `+${e.cves.length - 2}`) : null)),
        h("td", { class: "hide-sm hide-md" }, h("div", { class: "chips nowrap" }, tagChips(e.tags, 2))),
        h("td", { class: "tight" }, h("div", { class: "row" }, e.deployed ? pill("deployed", "running") : null, e.solved ? pill("solved") : null,
          e.has_notes ? h("span", { title: "Has notes", class: "faint" }, icon("note")) : null)),
        h("td", { class: "actions tight" }, e.deployed
          ? btn("My labs", ev => { ev.stopPropagation(); location.hash = "#dashboard"; }, { cls: "sm", ic: "dashboard", title: "Show it on the dashboard" })
          : btn("Deploy", ev => { ev.stopPropagation(); deploy([e.id]); }, { cls: "sm", ic: "rocket" })));
      return tr;
    });
    put(list, 
      rows.length ? table([all, "ID", "", "Environment", { th: "CVE", cls: "hide-sm" }, { th: "Tags", cls: "hide-sm hide-md" }, "", ""], rows, undefined, "catalog-table")
        : empty("search", "No environment matches", "Try fewer words, another category or the All filter.",
          btn("Clear filters", () => { Object.assign(cs, { text: "", tag: "", filter: "", page: 0 }); renderCatalog(); }, { ic: "x" })),
      pages > 1 ? h("div", { class: "pager" },
        btn("Previous", () => { cs.page--; draw(); scrollTo({ top: 0, behavior: "smooth" }); }, { cls: "sm", ic: "left", disabled: cs.page === 0 }),
        h("span", {}, `Page ${cs.page + 1} of ${pages}`),
        btn("Next", () => { cs.page++; draw(); scrollTo({ top: 0, behavior: "smooth" }); }, { cls: "sm", ic: "right", disabled: cs.page >= pages - 1 })) : null);
  };
  let debounce;
  search.oninput = () => { clearTimeout(debounce); debounce = setTimeout(() => { cs.text = search.value; cs.page = 0; draw(); }, 120); };
  search.onkeydown = ev => { if (ev.key === "Enter") { const f = filteredEnvs(); if (f.length === 1) showEnv(f[0].id); } };
  tagSel.onchange = () => { cs.tag = tagSel.value; cs.page = 0; draw(); };
  setView(
    h("div", { class: "filters" }, h("label", { class: "search" }, icon("search"), search, h("kbd", {}, "/")), tagSel, seg, h("span", { class: "spacer" }), count),
    list, bar);
  drawSeg(); drawBar(); draw();
  state.refresh = async () => { await loadCatalog(true).catch(() => null); if (state.view === "catalog") draw(); };
}

async function deploy(ids, done) {
  if (!ids.length) return;
  const q = state.me.quota;
  const body = { envs: ids.map(String) };
  if (isAdmin()) {
    if (!await deployOptions(body, ids.length)) return;
  } else if (ids.length > 3 && !await ask({ title: `Deploy ${ids.length} environments?`, text: "Each one counts towards your lab limit.", ok: "Deploy", ic: "rocket" })) return;
  const job = await runAction("up", body);
  if (job && done) done();
  if (job && q.ttl && !isAdmin()) toast(`Labs expire after ${q.ttl}`, "", "Extend them from the dashboard.");
}

// Admins choose options before deploying; users get the defaults.
async function deployOptions(body, n) {
  const egress = h("input", { type: "checkbox" });
  const memory = h("input", { placeholder: "e.g. 2g (default: none)" });
  const opts = h("div", { class: "stack" },
    h("label", { class: "check" }, egress, "Let these labs reach the internet"),
    h("label", { class: "field" }, h("span", {}, "Memory per container"), memory));
  const ok = await ask({ title: `Deploy ${n} environment${n > 1 ? "s" : ""}`, text: "Options for the admin range.", body: opts, ok: "Deploy", ic: "rocket" });
  if (!ok) return false;
  if (egress.checked) body.egress = true;
  if (memory.value.trim()) body.memory = memory.value.trim();
  return true;
}

// Environment drawer ------------------------------------------------------------------

async function showEnv(id, reload = false) {
  const d = $("#drawer");
  const root = $("#drawer-body");
  state.drawerEnv = id;
  if (!reload) {
    put(root, h("div", { class: "drawer-scroll" }, h("div", { class: "skeleton", style: "height:90px" }), h("div", { class: "skeleton sk-block" })));
    openDialog(d);
    if (state.view === "catalog" && location.hash !== `#catalog/${id}`) history.replaceState(null, "", `#catalog/${id}`);
  }
  let data;
  try { data = await api(`/api/envs/${id}`); }
  catch (e) { put(root, h("div", { class: "drawer-scroll" }, empty("alert", "Could not load the environment", e.message))); return; }
  if (state.drawerEnv !== id || !d.open) return;
  if (reload && root.contains(document.activeElement) && document.activeElement.tagName === "TEXTAREA") return;
  const e = data.environment, p = data.progress || {}, deployed = data.lab;
  const live = state.envs?.find(x => x.id === id);
  const setProgress = async body => {
    const r = await attempt(() => api(`/api/envs/${id}/progress`, { method: "PUT", body }));
    if (r && live) Object.assign(live, { solved: !!r.solved, favorite: !!r.favorite, has_notes: !!r.notes });
    return r;
  };
  const fav = btn("Favorite", async () => { const r = await setProgress({ favorite: !fav.classList.contains("on") }); if (r) fav.classList.toggle("on", !!r.favorite); },
    { cls: "sm star" + (p.favorite ? " on" : ""), ic: "star" });
  const solved = btn(p.solved ? "Solved" : "Mark solved", async () => {
    const r = await setProgress({ solved: !solved.classList.contains("on") });
    if (r) { solved.classList.toggle("on", !!r.solved); solved.lastChild.textContent = r.solved ? "Solved" : "Mark solved"; toast(r.solved ? "Marked as solved. Nice work!" : "Marked as unsolved", "ok"); }
  }, { cls: "sm solved" + (p.solved ? " on" : ""), ic: "flag" });
  const deployBtn = deployed
    ? btn("Open dashboard", () => { closeAll(); location.hash = "#dashboard"; }, { cls: "sm", ic: "dashboard" })
    : btn("Deploy", () => deploy([id]), { cls: "primary sm", ic: "rocket", disabled: !data.allowed,
      title: data.allowed ? null : "Ask an admin: this environment needs elevated privileges" });
  const head = h("div", { class: "drawer-head" },
    h("div", { class: "top" },
      h("div", { style: "flex:1;min-width:0" },
        h("div", { class: "row small muted" }, h("span", { class: "env-id" }, `#${e.id}`), h("span", {}, "·"), h("span", {}, e.app), live?.new ? pill("new") : null),
        h("h2", {}, e.path), h("div", { class: "name" }, e.name)),
      btn(null, () => d.close(), { cls: "ghost icon-only", ic: "x", title: "Close" })),
    h("div", { class: "chips", style: "margin-top:10px" }, cveChips(e.cves), tagChips(e.tags)),
    h("div", { class: "row" }, deployBtn, solved, fav, h("span", { class: "spacer" }),
      p.deploys ? h("span", { class: "muted small" }, `deployed ${p.deploys}×`) : null));

  // Where to reach it.
  const where = deployed
    ? h("div", { class: "stack" },
      h("div", { class: "section-head" }, h("h3", {}, "Your lab"), pill(deployed.state, { running: "running", partial: "partial" }[deployed.state] || "stopped"),
        h("span", { class: "spacer" }), h("span", { class: "muted small" }, "Click an address to copy it")),
      h("div", { class: "endpoints", style: "padding:0" }, deployed.endpoints.length
        ? deployed.endpoints.map(ep => endpointRow(ep, deployed.state !== "stopped"))
        : h("div", { class: "muted small" }, "This environment publishes no ports.")))
    : h("div", { class: "alert info" }, icon("network"), h("div", {}, "Once deployed, it gets an IP on your range network ",
      h("span", { class: "mono" }, state.me.range.network), " and the name ", h("span", { class: "mono" }, e.alias), ". Addresses show up here and in the walkthrough."));
  const warn = data.warnings?.length
    ? h("div", { class: "alert warn" }, icon("shield"), h("div", {}, h("strong", {}, "Weakened isolation: "), data.warnings.join("; "),
      data.allowed ? "" : ". Only admins can deploy it.")) : null;

  // Tabs.
  const readme = h("div", { class: "markdown" });
  const raw = h("input", { type: "checkbox" });
  const addrNote = h("div", {});
  const loadReadme = async () => {
    put(readme, h("div", { class: "skeleton", style: "height:200px" }));
    const q = new URLSearchParams({ raw: raw.checked ? "1" : "0" });
    const r = await api(`/api/envs/${id}/readme?${q}`).catch(err => ({ text: "Could not load the README: " + err.message }));
    readme.innerHTML = markdown(r.text, id);
    addCodeCopy(readme);
    put(addrNote, raw.checked ? h("div", { class: "alert" }, icon("info"), h("div", {}, "Showing Vulhub's original addresses (your-ip)."))
      : r.ips ? h("div", { class: "alert ok" }, icon("check"), h("div", {}, "Addresses point to your deployed lab's IPs."))
        : h("div", { class: "alert info" }, icon("info"), h("div", {}, "Deploy the lab and vuldeploy starts it for you, so this guide leaves out Vulhub's setup steps. Addresses use range names until then.")));
  };
  raw.onchange = loadReadme;
  const notes = h("textarea", { placeholder: "Payloads, what worked, what did not… Saved automatically." }, p.notes || "");
  const saved = h("span", { class: "muted small" }, p.notes ? "Saved" : "");
  let t;
  notes.oninput = () => {
    saved.textContent = "Saving…"; clearTimeout(t);
    t = setTimeout(async () => { if (await setProgress({ notes: notes.value })) saved.textContent = "Saved"; }, 700);
  };
  const services = h("div", { class: "svc-list" }, data.services.map(s => h("div", { class: "svc-item" }, icon("server"),
    h("div", { style: "flex:1;min-width:0" }, h("strong", {}, s.name), h("div", { class: "mono faint ellipsis" }, s.image)),
    h("div", { class: "chips" }, s.ports.length ? s.ports.map(x => h("span", { class: "tag" }, x)) : h("span", { class: "faint small" }, "no ports")))));
  const panes = {
    guide: h("div", { class: "stack" }, h("div", { class: "row" }, addrNote, h("span", { class: "spacer" }),
      h("label", { class: "check small" }, raw, "original addresses")), readme),
    notes: h("div", { class: "stack" }, h("div", { class: "row" }, h("span", { class: "muted small" }, "Private to you."), h("span", { class: "spacer" }), saved), notes),
    services,
  };
  const tabs = h("div", { class: "tabs", role: "tablist" });
  const pane = h("div", {});
  const show = k => {
    state.drawerTab = k;
    for (const b of tabs.children) b.classList.toggle("active", b.dataset.k === k);
    put(pane, panes[k]);
    if (k === "notes" && !reload) notes.focus();
  };
  tabs.append(...[["guide", "Walkthrough"], ["notes", p.notes ? "Notes •" : "Notes"], ["services", `Services (${data.services.length})`]]
    .map(([k, label]) => h("button", { type: "button", "data-k": k, onclick: () => show(k) }, label)));
  put(root, head, h("div", { class: "drawer-scroll" }, h("div", { class: "stack" }, where, warn), tabs, pane));
  show(reload && panes[state.drawerTab] ? state.drawerTab : "guide");
  if (data.readme) loadReadme(); else put(readme, empty("book", "No walkthrough", "This environment has no README."));
}

// Practice --------------------------------------------------------------------------

async function viewPractice() {
  const [labs] = await Promise.all([api("/api/labs"), state.tags ? null : loadCatalog()]);
  if (stale("practice")) return;
  const hidden = labs.filter(l => l.hidden);
  const tagSel = h("select", { "aria-label": "Category" }, h("option", { value: "" }, "Any category"),
    ...(state.tags || []).map(t => h("option", { value: t.tag }, `${t.tag} (${t.count})`)));
  const count = h("select", { "aria-label": "How many" }, ...[1, 2, 3, 5].map(n => h("option", { value: n }, `${n} lab${n > 1 ? "s" : ""}`)));
  setTitle("Practice", "Train blind, or pick something you have not solved yet");
  const grid = h("div", {});
  const draw = hidden => put(grid, hidden.length ? h("div", { class: "lab-grid" }, hidden.map(l => labCard(l)))
    : empty("practice", "No mystery labs running", "Deploy one above: you get a codename, an IP and open ports. The rest is up to you."));
  setView(
    h("div", { class: "cards" },
      h("div", { class: "card hero" }, h("div", { class: "hero-icon" }, icon("shuffle")), h("h3", {}, "Mystery labs"),
        h("p", { class: "muted" }, "Random environments under a codename such as mystery-1a2b. You see only the address and the open ports: " +
          "find out what it is, break it, then reveal it."),
        h("div", { class: "actions" }, tagSel, count,
          btn("Deploy mystery lab", () => runAction("random", { count: +count.value, tag: tagSel.value }), { cls: "primary", ic: "rocket" }))),
      h("div", { class: "card hero" }, h("div", { class: "hero-icon" }, icon("sparkles")), h("h3", {}, "Surprise me"),
        h("p", { class: "muted" }, "Not feeling blind? Open a random environment you have not solved yet, with its walkthrough."),
        h("div", { class: "actions" }, btn("Pick one for me", async () => {
          await loadCatalog(true);
          const pool = state.envs.filter(e => !e.solved && (!tagSel.value || e.tags.includes(tagSel.value)));
          if (!pool.length) return toast("Nothing unsolved left there", "ok");
          showEnv(pool[Math.floor(Math.random() * pool.length)].id);
        }, { ic: "shuffle" })))),
    section("Your mystery labs", grid));
  draw(hidden);
  let sig = labsSig(hidden);
  state.refresh = async () => {
    const l = await api("/api/labs").catch(() => null);
    if (!l || state.view !== "practice") return;
    const hid = l.filter(x => x.hidden), s = labsSig(hid);
    if (s !== sig && !selectionInside(grid)) { sig = s; draw(hid); }
  };
  every(10000, () => !document.hidden && state.refresh?.());
}

// Docs ------------------------------------------------------------------------------

function viewDocs() {
  setTitle("Docs", "How vuldeploy works");
  const doc = $("#docs-doc").content.cloneNode(true);
  if (!isAdmin()) for (const el of $$("[data-admin]", doc)) el.remove();
  const card = h("article", { class: "card doc" });
  card.append(doc);
  setView(card);
}

// Progress --------------------------------------------------------------------------

function ring(frac, big, small) {
  const r = 52, c = 2 * Math.PI * r;
  const wrap = h("div", { class: "ring" });
  wrap.innerHTML = `<svg viewBox="0 0 132 132"><defs><linearGradient id="ring-grad" x1="0" y1="0" x2="1" y2="1">
    <stop offset="0%" stop-color="#2563eb"/><stop offset="100%" stop-color="#60a5fa"/></linearGradient></defs>
    <circle class="track" cx="66" cy="66" r="${r}"/><circle class="bar" cx="66" cy="66" r="${r}" stroke-dasharray="${c}" stroke-dashoffset="${c}"/></svg>`;
  wrap.append(h("div", { class: "label" }, h("div", {}, h("strong", {}, big), h("span", {}, small))));
  const bar = $(".bar", wrap);
  requestAnimationFrame(() => requestAnimationFrame(() => bar.setAttribute("stroke-dashoffset", String(c * (1 - Math.max(0, Math.min(1, frac)))))));
  return wrap;
}

async function viewProgress() {
  const [p, hist] = await Promise.all([api("/api/progress"), api("/api/history")]);
  if (stale("progress")) return;
  const envLink = e => h("a", { href: `#catalog/${e.id}`, onclick: ev => { ev.preventDefault(); showEnv(e.id); } }, e.path);
  const frac = p.solved.length / Math.max(1, p.total);
  setTitle("Progress", `${p.solved.length} of ${p.total} environments solved`);
  const best = [...p.tags].filter(t => t.solved).sort((a, b) => b.solved / b.total - a.solved / a.total)[0];
  setView(
    h("div", { class: "cards" },
      h("div", { class: "card" }, h("div", { class: "progress-hero" }, ring(frac, (frac * 100).toFixed(frac < .1 ? 1 : 0) + "%", "solved"),
        h("div", { class: "stack" },
          h("div", {}, h("div", { class: "stat-value" }, String(p.solved.length), h("small", {}, ` / ${p.total}`)), h("div", { class: "muted" }, "environments exploited")),
          h("div", { class: "row" }, pill(`${p.favorites.length} favorites`, "info"), pill(`${p.notes.length} with notes`, "user")),
          best ? h("div", { class: "muted small" }, "Strongest category: ", h("strong", {}, best.tag)) : null))),
      h("div", { class: "card" }, h("h3", {}, icon("flag"), "Recently solved"),
        p.solved.length ? h("ul", { class: "list-plain" }, p.solved.slice(0, 8).map(e => h("li", {}, h("span", { class: "ok" }, icon("check")), envLink(e), h("span", { class: "spacer" }), h("span", { class: "faint small" }, ago(e.solved)))))
          : h("div", { class: "muted" }, "Nothing solved yet. Open an environment and press “Mark solved” once you have exploited it."))),
    section("By category", h("div", { class: "card" }, p.tags.map(t => h("div", { class: "cat-row" },
      h("a", { href: "#catalog", onclick: ev => { ev.preventDefault(); browseTag(t.tag); } }, t.tag),
      meter(t.solved / Math.max(1, t.total)), h("span", { class: "muted small", style: "text-align:right" }, `${t.solved} / ${t.total}`))))),
    p.favorites.length ? section("Favorites", h("div", { class: "card" }, h("ul", { class: "list-plain" },
      p.favorites.map(e => h("li", {}, h("span", { class: "star fav-star" }, icon("star", "fill")), envLink(e)))))) : null,
    section("History", table(["When", "Action", "Target", "Detail"], hist.map(ev => h("tr", {},
      h("td", { title: when(ev.time), class: "tight" }, ago(ev.time)), h("td", { class: "tight" }, pill(ev.action, "")), h("td", {}, ev.target || "-"),
      h("td", { class: "muted" }, ev.detail || ""))), "No history yet.")));
}

// Jobs ------------------------------------------------------------------------------

const JOB_ICON = { done: "check", failed: "x", cancelled: "x", running: null, queued: "hourglass" };
function jobStateIcon(status) {
  return h("span", { class: "job-state " + status }, status === "running" ? h("span", { class: "spinner" }) : icon(JOB_ICON[status] || "info"));
}

async function viewJobs(arg) {
  // Admins see everyone's jobs here; the badge in the menu counts their own.
  const path = isAdmin() ? "/api/jobs?all=1" : "/api/jobs";
  const list = await api(path);
  if (stale("jobs")) return;
  const ul = h("div", { class: "job-list" });
  const detail = h("div", {});
  let current = arg ? +arg : list[0]?.id;
  const draw = jobs => {
    put(ul, ...jobs.map(j => h("div", { class: "job" + (j.id === current ? " active" : ""), onclick: () => {
      current = j.id; history.replaceState(null, "", `#jobs/${j.id}`); draw(jobs); open(j.id);
    } }, jobStateIcon(j.status),
      h("div", { style: "min-width:0;flex:1" }, h("div", { class: "t", title: j.title }, j.title),
        h("div", { class: "muted small" }, `#${j.id} · ${isAdmin() ? j.user + " · " : ""}${ago(Date.parse(j.created) / 1000)}`)))));
    if (!jobs.length) put(ul, h("div", { class: "muted small" }, "No jobs yet."));
  };
  let poll;
  const open = async id => {
    clearInterval(poll);
    const pre = h("pre", { class: "console" });
    const head = h("div", { class: "job-head" });
    put(detail, head, pre);
    let since = 0;
    const tick = async () => {
      const d = await api(`/api/jobs/${id}?since=${since}`).catch(() => null);
      if (!d || current !== id) return clearInterval(poll);
      const j = d.job;
      const stick = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 20;
      if (d.output.length) { pre.append(d.output.join("\n") + "\n"); since += d.output.length; }
      if (stick) pre.scrollTop = pre.scrollHeight;
      const active = j.status === "queued" || j.status === "running";
      put(head, jobStateIcon(j.status), h("h2", {}, j.title), pill(j.status, j.status === "running" ? "info" : j.status),
        h("span", { class: "spacer" }),
        h("span", { class: "muted small" }, j.started ? `started ${ago(Date.parse(j.started) / 1000)}` : "waiting for a worker"),
        copyBtn(() => pre.textContent, "Copied the output", "Copy output"),
        active ? btn("Cancel", () => attempt(() => api(`/api/jobs/${id}/cancel`, { method: "POST" })), { cls: "danger sm", ic: "x" }) : null);
      if (j.error) head.append(h("div", { class: "alert bad", style: "flex-basis:100%" }, icon("alert"), h("div", {}, j.error)));
      if (!pre.textContent && !active) pre.textContent = "(no output)";
      if (!active) clearInterval(poll);
    };
    await tick();
    poll = every(1200, tick);
  };
  setTitle("Jobs", "Deploys and other long actions run in the background");
  setView(h("div", { class: "jobs" }, ul, detail));
  draw(list);
  if (current) open(current);
  else put(detail, empty("jobs", "No jobs yet", "Deploys, resets and updates show their live output here."));
  every(4000, async () => draw(await api(path).catch(() => list)));
}

// Account ---------------------------------------------------------------------------

async function viewAccount() {
  const sessions = await api("/api/account/sessions");
  if (stale("account")) return;
  const me = state.me, q = me.quota;
  const cur = h("input", { type: "password", autocomplete: "current-password", required: true });
  const pw1 = h("input", { type: "password", autocomplete: "new-password", minlength: 12, maxlength: 72, required: true });
  const pw2 = h("input", { type: "password", autocomplete: "new-password", required: true });
  const change = async ev => {
    ev.preventDefault();
    if (pw1.value !== pw2.value) return toast("The new passwords do not match", "bad");
    const r = await attempt(() => api("/api/account/password", { method: "POST", body: { current: cur.value, new: pw1.value } }));
    if (r) { toast("Password changed", "ok", "Your other sessions were logged out."); cur.value = pw1.value = pw2.value = ""; route(); }
  };
  setTitle("Account");
  setView(
    h("div", { class: "cards" },
      h("div", { class: "card" },
        h("div", { class: "row", style: "margin-bottom:16px" }, avatar(me.user.username),
          h("div", {}, h("h3", {}, me.user.username), pill(me.user.role, me.user.role))),
        h("div", { class: "kv" },
          h("div", {}, "Range"), h("div", { class: "mono" }, me.range.network),
          h("div", {}, "Lab limit"), h("div", {}, q.max_labs ? `${q.max_labs} running` : "unlimited"),
          h("div", {}, "Memory"), h("div", {}, q.memory ? `${q.memory} per container` : "no limit"),
          h("div", {}, "Lab lifetime"), h("div", {}, q.ttl || "no expiry"),
          h("div", {}, "Internet"), h("div", {}, isAdmin() ? "admins choose per deploy" : "blocked for your labs"))),
      h("form", { class: "card", onsubmit: change }, h("h3", {}, icon("key"), "Change password"),
        h("div", { class: "stack" },
          h("label", { class: "field" }, h("span", {}, "Current password"), cur),
          h("label", { class: "field" }, h("span", {}, "New password ", h("span", { class: "hint" }, "(12+ characters)")), pw1),
          h("label", { class: "field" }, h("span", {}, "Repeat new password"), pw2)),
        h("div", { class: "actions" }, h("button", { class: "btn primary", type: "submit" }, "Change password")))),
    section("Sessions", table(["Started", "Last seen", "IP", "Browser", ""], sessions.map(s => h("tr", {},
      h("td", { class: "tight" }, when(s.created)), h("td", { class: "tight" }, ago(s.last_seen)), h("td", { class: "mono small tight" }, s.ip),
      h("td", { class: "small muted" }, s.agent), h("td", { class: "tight" }, s.current ? pill("this device", "running") : null)))),
    sessions.length > 1 ? btn("Log out other sessions", async () => {
      if (await attempt(() => api("/api/account/logout-others", { method: "POST" }))) { toast("Logged out everywhere else", "ok"); route(); }
    }, { cls: "sm", ic: "logout" }) : null));
}

// Admin: users ----------------------------------------------------------------------

function genPassword() {
  const a = new Uint8Array(18); crypto.getRandomValues(a);
  return btoa(String.fromCharCode(...a)).replace(/[+/=]/g, "").slice(0, 16);
}

async function viewUsers() {
  const users = await api("/api/admin/users");
  if (stale("users")) return;
  const name = h("input", { placeholder: "e.g. alice", autocomplete: "off", pattern: "[a-z0-9][a-z0-9-]{0,19}", required: true, spellcheck: "false" });
  const pass = h("input", { type: "password", placeholder: "12+ characters", autocomplete: "new-password", required: true, minlength: 12, maxlength: 72 });
  const role = h("select", {}, h("option", { value: "user" }, "User"), h("option", { value: "admin" }, "Admin"));
  const gen = btn("Generate", () => { pass.value = genPassword(); pass.type = "text"; }, { cls: "sm", ic: "sparkles" });
  const create = async ev => {
    ev.preventDefault();
    const u = await attempt(() => api("/api/admin/users", { method: "POST", body: { username: name.value.trim().toLowerCase(), password: pass.value, role: role.value } }));
    if (u) {
      toast(`Created ${u.username}`, "ok");
      if (pass.type === "text") copy(`${u.username} / ${pass.value}`, "Copied the login");
      route();
    }
  };
  const rows = users.map(u => {
    const patch = async (body, msg) => { if (await attempt(() => api(`/api/admin/users/${u.id}`, { method: "PATCH", body }))) { toast(msg, "ok"); route(); } };
    const self = u.id === state.me.user.id;
    return h("tr", {},
      h("td", {}, h("div", { class: "row" }, avatar(u.username), h("div", {}, h("strong", {}, u.username), self ? h("span", { class: "muted" }, " (you)") : null))),
      h("td", { class: "tight" }, h("div", { class: "row" }, pill(u.role, u.role), u.disabled ? pill("disabled") : null)),
      h("td", { class: "mono small" }, u.range),
      h("td", { class: "tight" }, `${u.labs}`, h("span", { class: "muted" }, ` · ${u.running} running`)),
      h("td", {}, `${u.quota.max_labs || "∞"} labs · ${u.quota.memory || "no limit"}`,
        h("div", { class: "sub" }, u.max_labs == null && u.memory == null ? "defaults" : "custom")),
      h("td", { title: when(u.last_login), class: "tight" }, ago(u.last_login)),
      h("td", { class: "actions" },
        u.role === "admin" ? null : btn("Quota", () => editQuota(u, patch), { cls: "ghost sm", ic: "layers" }),
        btn("Password", async () => {
          const input = h("input", { type: "text", value: genPassword(), minlength: 12, maxlength: 72 });
          const p = await ask({ title: `New password for ${u.username}`, text: "Their sessions end. A random password is suggested; change it if you like.", input, ok: "Set password", ic: "key" });
          if (p && await attempt(() => api(`/api/admin/users/${u.id}/password`, { method: "POST", body: { password: p } }))) { toast("Password set", "ok"); copy(`${u.username} / ${p}`, "Copied the login"); }
        }, { cls: "ghost sm", ic: "key" }),
        self ? null : btn(u.role === "admin" ? "Make user" : "Make admin", () => patch({ role: u.role === "admin" ? "user" : "admin" }, "Role changed"), { cls: "ghost sm" }),
        self ? null : btn(u.disabled ? "Enable" : "Disable", async () => {
          if (!u.disabled && !await ask({ title: `Disable ${u.username}?`, text: "They are signed out and their jobs are cancelled. Their labs keep running: use Contain to stop them too.", ok: "Disable", danger: true })) return;
          patch({ disabled: !u.disabled }, u.disabled ? "Enabled" : "Disabled");
        }, { cls: "ghost sm" }),
        btn("Sessions", () => userSessions(u), { cls: "ghost sm", ic: "logout" }),
        self ? null : btn("Contain", async () => {
          if (!await ask({ title: `Contain ${u.username}?`, text: "This disables the account, signs them out everywhere, cancels their jobs and stops their labs.", ok: "Contain", danger: true, ic: "alert" })) return;
          const r = await attempt(() => api(`/api/admin/users/${u.id}/contain`, { method: "POST" }));
          if (r) { toast(`Contained ${u.username}`, r.error ? "bad" : "ok", r.error || `${r.sessions} session(s) ended · ${r.jobs} job(s) cancelled · ${r.labs} lab(s) stopping`); if (r.job) watchJob(r.job); route(); }
        }, { cls: "danger ghost sm", ic: "alert" }),
        self ? null : btn(null, async () => {
          if (!await ask({ title: `Delete ${u.username}?`, text: u.labs && u.role !== "admin" ? `Their ${u.labs} lab(s) and range are removed too.` : "Their progress and notes are deleted.", ok: "Delete", danger: true, ic: "trash" })) return;
          const r = await attempt(() => api(`/api/admin/users/${u.id}`, { method: "DELETE" }));
          if (r) { toast(`Deleted ${u.username}`, r.error ? "bad" : "ok", r.error); refreshJobsBadge(); route(); }
        }, { cls: "danger ghost sm icon-only", ic: "trash", title: "Delete" })));
  });
  setTitle("Users", `${users.length} account${users.length === 1 ? "" : "s"}`);
  setView(
    h("form", { class: "card", onsubmit: create }, h("h3", {}, icon("plus"), "New user"),
      h("div", { class: "form-grid" },
        h("label", { class: "field" }, h("span", {}, "Username"), name),
        h("label", { class: "field" }, h("span", {}, "Password"), h("div", { class: "row", style: "flex-wrap:nowrap" }, pass, gen)),
        h("label", { class: "field" }, h("span", {}, "Role"), role)),
      h("div", { class: "actions" }, h("button", { class: "btn primary", type: "submit" }, icon("plus"), "Create user"),
        h("span", { class: "muted small" }, "Users get their own range, cannot give labs internet access, and their labs expire."))),
    section("Accounts", table(["User", "Role", "Range", "Labs", "Quota", "Last login", ""], rows)));
}

async function userSessions(u) {
  const draw = async () => {
    const list = await attempt(() => api(`/api/admin/users/${u.id}/sessions`));
    if (!list) return;
    modal(`Sessions · ${u.username}`, table(["Signed in", "Last seen", "IP", "Browser", ""], list.map(x => h("tr", {},
      h("td", { class: "tight" }, when(x.created)), h("td", { class: "tight", title: when(x.last_seen) }, ago(x.last_seen)),
      h("td", { class: "mono small tight" }, x.ip || "-"), h("td", { class: "muted small" }, x.agent || "-"),
      h("td", { class: "actions" }, btn("Revoke", async () => {
        if (await attempt(() => api(`/api/admin/users/${u.id}/sessions/${x.id}`, { method: "DELETE" }))) { toast("Session revoked", "ok"); draw(); }
      }, { cls: "danger ghost sm" })))), "No active sessions."));
  };
  draw();
}

function editQuota(u, patch) {
  const max = h("input", { type: "number", min: 0, value: u.max_labs ?? "", placeholder: `default (${u.quota.max_labs || "∞"})` });
  const mem = h("input", { value: u.memory ?? "", placeholder: "default" });
  modal(`Quota · ${u.username}`, h("form", { class: "stack", onsubmit: ev => {
    ev.preventDefault();
    const body = { default: [] };
    if (max.value === "") body.default.push("max_labs"); else body.max_labs = +max.value;
    if (mem.value.trim() === "") body.default.push("memory"); else body.memory = mem.value.trim();
    closeModal(); patch(body, "Quota updated");
  } }, h("div", { class: "form-grid" },
    h("label", { class: "field" }, h("span", {}, "Labs at a time"), max),
    h("label", { class: "field" }, h("span", {}, "Memory per container"), mem)),
  h("p", { class: "muted small" }, "Leave a field empty for the default. 0 labs means unlimited."),
  h("div", { class: "row" }, h("button", { class: "btn primary", type: "submit" }, "Save"))), { size: "small" });
}

// Admin: all labs -------------------------------------------------------------------

async function viewRanges() {
  const labs = await api("/api/labs?all=1");
  if (stale("ranges")) return;
  const owners = [...new Set(labs.map(l => l.owner || "admin"))].sort();
  const sel = h("select", { "aria-label": "Owner" }, h("option", { value: "" }, "Every owner"), ...owners.map(o => h("option", { value: o }, o)));
  const holder = h("div", {});
  const resources = h("div", {}, h("div", { class: "muted small" }, "Loading…"));
  let current = labs;
  const draw = () => {
    const list = current.filter(l => !sel.value || (l.owner || "admin") === sel.value);
    put(holder, list.length ? h("div", { class: "lab-grid" }, list.map(l => labCard(l, { owner: true }))) : empty("ranges", "No labs on any range"));
  };
  sel.onchange = draw;
  setTitle("All labs", `${labs.length} lab(s) · ${labs.filter(l => l.state === "running").length} running · ${owners.length} owner(s)`);
  setView(h("div", { class: "filters" }, sel, h("span", { class: "spacer" }), btn("Refresh", () => route(), { cls: "sm", ic: "refresh" })),
    holder, section("Resource use", resources));
  draw();
  loadResources(resources, true);
  let sig = labsSig(labs);
  state.refresh = async () => {
    const l = await api("/api/labs?all=1").catch(() => null);
    if (!l || state.view !== "ranges") return;
    const s = labsSig(l);
    if (s !== sig && !selectionInside(holder)) { sig = s; current = l; draw(); }
  };
  every(10000, () => !document.hidden && state.refresh?.());
}

// Admin: audit ----------------------------------------------------------------------

async function viewAudit() {
  const user = h("input", { placeholder: "User", "aria-label": "User" });
  const action = h("input", { placeholder: "Event (lab.deploy, auth.login, …)", "aria-label": "Event" });
  const ip = h("input", { placeholder: "IP", "aria-label": "IP" });
  const target = h("input", { placeholder: "Target contains", "aria-label": "Target" });
  const result = h("select", { "aria-label": "Result" }, h("option", { value: "" }, "Any result"),
    ...["success", "failure", "denied"].map(v => h("option", { value: v }, v)));
  const since = h("input", { type: "datetime-local", "aria-label": "Since", title: "Since" });
  const until = h("input", { type: "datetime-local", "aria-label": "Until", title: "Until" });
  const holder = h("div", {});
  let events = [];
  const filters = () => {
    const q = new URLSearchParams();
    for (const [k, el] of [["user", user], ["action", action], ["ip", ip], ["target", target], ["result", result]]) if (el.value.trim()) q.set(k, el.value.trim());
    for (const [k, el] of [["since", since], ["until", until]]) if (el.value) q.set(k, Math.floor(new Date(el.value).getTime() / 1000));
    return q;
  };
  const exportLog = () => {
    const q = filters(); q.set("format", "jsonl");
    const a = h("a", { href: "/api/admin/audit/export?" + q, download: "" });
    document.body.append(a); a.click(); a.remove();
  };
  const load = async more => {
    const q = filters();
    q.set("limit", "100");
    if (more && events.length) q.set("before", events[events.length - 1].id);
    const page = await attempt(() => api("/api/admin/audit?" + q));
    if (!page) return;
    events = more ? events.concat(page) : page;
    const tone = e => e.result === "failure" || e.result === "denied" || /fail|refus|lock/.test(e.action) ? "bad"
      : /deploy|create|login$/.test(e.action) ? "ok" : /remove|delete|destroy|expire|prune|contain|disable/.test(e.action) ? "warn" : "";
    put(holder, table(["Time", "User", "IP", "Event", "Target", "Detail"], events.map(e => h("tr", {},
      h("td", { title: ago(e.time), class: "tight" }, when(e.time)), h("td", { class: "tight" }, e.user), h("td", { class: "mono small tight" }, e.ip || "-"),
      h("td", { class: "tight" }, h("span", { class: "pill event " + tone(e) }, e.action)), h("td", {}, e.target || "-"),
      h("td", { class: "muted small" }, e.detail || ""))), "No events."),
      page.length >= 100 ? h("div", { class: "pager" }, btn("Older events", () => load(true), { cls: "sm", ic: "down" })) : null);
  };
  setTitle("Audit log", "Who did what, and when");
  setView(h("form", { class: "filters", onsubmit: ev => { ev.preventDefault(); load(false); } },
    user, action, ip, target, result, h("label", { class: "inline-field" }, h("span", {}, "From"), since), h("label", { class: "inline-field" }, h("span", {}, "To"), until), h("button", { class: "btn", type: "submit" }, icon("search"), "Filter"),
    btn("Export", exportLog, { ic: "download", title: "Download the matching events as JSON lines" })), holder);
  load(false);
}

// Admin: system ---------------------------------------------------------------------

async function viewSystem() {
  const [o, settings] = await Promise.all([api("/api/overview"), api("/api/admin/settings")]);
  if (stale("system")) return;
  const disk = h("div", { class: "muted small" }, h("span", { class: "row" }, h("span", { class: "spinner" }), "Measuring disk use…"));
  api("/api/resources?all=1").then(res => put(disk, h("div", { class: "kv" },
    ...(res.disk || []).flatMap(d => [h("div", {}, d.Type), h("div", {}, `${d.Size} `, h("span", { class: "faint" }, `(${d.Reclaimable} reclaimable)`))])))).catch(e => { disk.textContent = e.message; });
  setTitle("System", `vuldeploy ${o.version}`);
  setView(
    h("div", { class: "cards" },
      h("div", { class: "card" }, h("h3", {}, icon("globe"), "Vulhub"),
        h("div", { class: "kv" }, h("div", {}, "Revision"), h("div", {}, h("span", { class: "mono" }, String(o.vulhub_rev || "?").slice(0, 12))),
          h("div", {}, "Last commit"), h("div", {}, o.vulhub_last_commit || "-"),
          h("div", {}, "Environments"), h("div", {}, o.environments),
          h("div", {}, "Last update"), h("div", {}, o.last_update ? new Date(o.last_update).toLocaleString() : "never (from here)")),
        h("div", { class: "actions" },
          btn("Check for updates", () => runAction("update", { check: true }), { ic: "search" }),
          btn("Update Vulhub", () => runAction("update", {}), { cls: "primary", ic: "download" }))),
      h("div", { class: "card" }, h("h3", {}, icon("layers"), "Images and disk"),
        disk,
        h("div", { class: "actions" },
          btn("List unused images", () => runAction("prune", { dry_run: true }), { ic: "audit" }),
          btn("Remove unused images", async () => {
            if (await ask({ title: "Remove unused Vulhub images?", text: "Every Vulhub image that no container uses is deleted. They are pulled again on the next deploy.", ok: "Remove", danger: true, ic: "trash" })) runAction("prune", {});
          }, { cls: "danger", ic: "trash" }))),
      h("div", { class: "card" }, h("h3", {}, icon("cpu"), "Host"),
        h("div", { class: "kv" }, h("div", {}, "Version"), h("div", {}, o.version),
          h("div", {}, "Memory"), h("div", {}, `${bytes(o.memory.available)} free of ${bytes(o.memory.total)}`)),
        o.memory.total ? meter(1 - o.memory.available / o.memory.total) : null)),
    section("Settings", h("div", { class: "stack" },
      h("div", { class: "alert info" }, icon("info"), h("div", {}, "Edit ", h("code", {}, settings.config_file), " (or the environment) and restart the container to change these.")),
      table(["Setting", "Value", "From"], settings.settings.map(s => h("tr", {}, h("td", { class: "mono tight" }, s.key), h("td", { class: "mono" }, s.value || "-"), h("td", { class: "muted tight" }, s.origin)))))));
}

// Command palette ---------------------------------------------------------------------

async function openPalette() {
  const d = $("#palette");
  const q = $("#palette-q");
  const list = $("#palette-list");
  q.value = "";
  openDialog(d);
  q.focus();
  if (!state.envs) loadCatalog().then(() => d.open && render()).catch(() => null);
  let labs = [];
  api("/api/labs").then(l => { labs = l; if (d.open) render(); }).catch(() => null);
  let items = [], active = 0;
  const pages = Object.entries(TITLES).filter(([k]) => !ADMIN_VIEWS.includes(k) || isAdmin())
    .map(([k, t]) => ({ group: "Pages", ic: { ranges: "ranges", docs: "book" }[k] || k, title: t, what: "page", go: () => { location.hash = "#" + k; } }));
  const render = () => {
    const words = q.value.toLowerCase().split(/\s+/).filter(Boolean);
    const match = s => words.every(w => s.toLowerCase().includes(w));
    const labItems = labs.filter(l => match(`${l.alias} ${l.path || ""} ${(l.endpoints || []).map(e => e.ip).join(" ")}`)).slice(0, 5)
      .map(l => ({ group: "Your labs", ic: "server", title: l.hidden ? l.alias : l.path, what: l.ip || l.state,
        go: () => { location.hash = "#dashboard"; } }));
    const envItems = words.length && state.envs ? state.envs.filter(e => match(`${e.id} ${e.path} ${e.name} ${(e.cves || []).join(" ")} ${e.app}`)).slice(0, 12)
      .map(e => ({ group: "Environments", ic: e.deployed ? "rocket" : "catalog", title: `${e.path}`, sub: e.name, what: `#${e.id}`, go: () => showEnv(e.id) })) : [];
    items = [...pages.filter(p => match(p.title)), ...labItems, ...envItems];
    active = Math.min(active, Math.max(0, items.length - 1));
    let group = null;
    put(list, ...items.flatMap((it, i) => {
      const out = [];
      if (it.group !== group) { group = it.group; out.push(h("li", { class: "group", role: "presentation" }, group)); }
      out.push(h("li", { class: i === active ? "active" : "", role: "option", onclick: () => pick(i), onmousemove: () => { if (active !== i) { active = i; mark(); } } },
        icon(it.ic), h("span", { class: "t" }, it.title, it.sub ? h("span", { class: "faint small" }, "  " + it.sub) : null), h("span", { class: "what" }, it.what)));
      return out;
    }));
    if (!items.length) put(list, h("li", { class: "group" }, "No match"));
  };
  const mark = () => {
    const opts = $$("li[role=option]", list);
    opts.forEach((li, i) => li.classList.toggle("active", i === active));
    opts[active]?.scrollIntoView({ block: "nearest" });
  };
  const pick = i => { const it = items[i]; if (!it) return; d.close(); it.go(); };
  q.oninput = () => { active = 0; render(); };
  q.onkeydown = ev => {
    if (ev.key === "ArrowDown") { ev.preventDefault(); active = Math.min(items.length - 1, active + 1); mark(); }
    else if (ev.key === "ArrowUp") { ev.preventDefault(); active = Math.max(0, active - 1); mark(); }
    else if (ev.key === "Enter") { ev.preventDefault(); pick(active); }
  };
  render();
}

// Theme ------------------------------------------------------------------------------

function applyTheme(t) {
  document.documentElement.dataset.theme = t;
  const b = $("#theme-btn");
  if (b) { put(b, icon(t === "dark" ? "sun" : "moon")); b.title = t === "dark" ? "Light theme" : "Dark theme"; }
}
function initTheme() {
  let t = null;
  try { t = localStorage.getItem("vd-theme"); } catch { /* storage blocked */ }
  applyTheme(t || (matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark"));
}

// Boot ------------------------------------------------------------------------------

async function boot() {
  initTheme();
  const mode = document.body.className.replace("mode-", "");
  if (mode !== "app") {
    const q = new URLSearchParams(location.search);
    $("#login-failed").hidden = q.get("login") !== "failed";
    $("#login-locked").hidden = q.get("login") !== "locked";
    $("#setup-invalid").hidden = q.get("setup") !== "invalid";
    if (q.has("login") || q.has("setup")) history.replaceState(null, "", "/");
    return;
  }
  for (const d of $$("dialog")) trackClose(d);
  for (const a of $$("#nav a[data-icon]")) a.prepend(icon(a.dataset.icon, "lg"));
  put($("#modal-close"), icon("x"));
  $("#modal-close").onclick = closeModal;
  put($("#menu-btn"), icon("menu", "lg"));
  put($("#palette-icon"), icon("search"));
  put($("#palette-search-icon"), icon("search", "lg"));
  $("#logout-btn").prepend(icon("logout"));
  $("#drawer").addEventListener("close", () => {
    state.drawerEnv = null;
    if (location.hash.startsWith("#catalog/")) history.replaceState(null, "", "#catalog");
  });
  $("#theme-btn").onclick = () => {
    const t = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
    try { localStorage.setItem("vd-theme", t); } catch { /* ignore */ }
    applyTheme(t);
  };
  $("#menu-btn").onclick = () => setNav(!document.body.classList.contains("nav-open"));
  $("#scrim").onclick = () => setNav(false);
  $("#palette-btn").onclick = openPalette;
  addEventListener("scroll", () => $("#topbar").classList.toggle("scrolled", scrollY > 4), { passive: true });

  state.me = await api("/api/me");
  put($("#whoami"), avatar(state.me.user.username),
    h("div", { class: "who" }, h("strong", {}, state.me.user.username), h("span", {}, state.me.user.role === "admin" ? "Administrator" : "Range " + state.me.range.network)));
  $(".nav-admin").hidden = !isAdmin();

  addEventListener("hashchange", () => {
    if (location.hash.startsWith("#catalog/") && state.view === "catalog") {
      const id = location.hash.split("/")[1];
      if (/^\d+$/.test(id)) { if (state.drawerEnv !== +id) showEnv(+id); return; }
    }
    closeAll();
    route();
  });
  document.addEventListener("keydown", ev => {
    const typing = /INPUT|TEXTAREA|SELECT/.test(document.activeElement?.tagName);
    if (ev.key === "Escape" && document.body.classList.contains("nav-open")) { setNav(false); $("#menu-btn").focus(); return; }
    if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "k") { ev.preventDefault(); if (!$("#palette").open) openPalette(); return; }
    if (ev.key === "/" && !typing && !dialogs.length) {
      ev.preventDefault();
      if (state.view !== "catalog") location.hash = "#catalog";
      setTimeout(() => $("#catalog-search")?.focus(), 80);
    }
  });
  // Expiry countdowns tick every second without redrawing the page.
  setInterval(() => { for (const el of $$("[data-expires]")) tickExpiry(el); }, 1000);
  loadCatalogState();
  addEventListener("pagehide", saveCatalogState);
  route();
  refreshJobsBadge();
  setInterval(refreshJobsBadge, 15000);
  setTimeout(checkExpiry, 3000);
  setInterval(checkExpiry, 60000);
}
boot();
