// The window in the member's language. The page's own texts are English; this
// swaps each one as it's written, from the tables in internal/lang (sent as
// GLOW_LANG by /lang.js). What has no translation stays English.
(() => {
  const L = window.GLOW_LANG || {};
  const table = L.table;
  if (!table) return;
  document.documentElement.lang = L.code;
  if (/^(ar|he)$/.test(L.code)) document.documentElement.dir = "rtl";

  const HOLE = /\{[nst]\}/g;
  const patterns = Object.keys(table)
    .filter((k) => k.search(HOLE) >= 0)
    .sort((a, b) => b.replace(HOLE, "").length - a.replace(HOLE, "").length || (a < b ? -1 : 1))
    .map((k) => [new RegExp("^" + k.replace(/[.*+?^$()|[\]\\]/g, "\\$&").replace(/\{n\}/g, "(\\d+)").replace(/\{t\}/g, "([\\d:.]+)").replace(/\{s\}/g, "(.+?)") + "$"), table[k]]);
  const own = (s) => (Object.prototype.hasOwnProperty.call(table, s) ? table[s] : null);
  const one = (s) => {
    const v = own(s);
    if (v !== null) return v;
    for (const [re, out] of patterns) {
      const m = re.exec(s);
      if (m) { let i = 0; return out.replace(HOLE, () => m[++i]); }
    }
    return null;
  };
  // Whole, else part by part ("Recording · with sound"), else sentence by
  // sentence ("This can't be undone. Favorites stay.").
  const seen = new Map();
  const T = (s) => {
    if (seen.has(s)) return seen.get(s);
    let v = one(s);
    if (v === null && s.includes("·")) v = s.split(/(\s+·\s+|^·\s+|\s+·$)/).map((p) => (p.includes("·") ? p : one(p) ?? p)).join("");
    else if (v === null) {
      const p = s.split(/(?<=[.?!])\s+/);
      if (p.length > 1) v = p.map((x) => one(x) ?? x).join(" ");
    }
    v = v ?? s;
    if (seen.size > 3000) seen.clear();
    seen.set(s, v);
    return v;
  };

  // Names people and games gave: only the app's own stand-ins ("Clip").
  const NAMES = ".ct, .ptitle, #cm-title, #lastclip-title, #cf-game option, #news-list, #uname, .grow .name, #clips-key, #shot-key, #clips-dir";
  // What this wrote last: a translation can be another English text ("Post").
  const wrote = new WeakMap();
  const text = (n) => {
    const raw = n.nodeValue;
    if (!raw || wrote.get(n) === raw || !/[A-Za-z]/.test(raw)) return;
    const s = raw.replace(/\s+/g, " ").trim();
    const el = n.parentElement;
    if (!s || !el || el.tagName === "SCRIPT" || el.tagName === "STYLE") return;
    const v = el.closest(NAMES) ? own(s) ?? s : T(s);
    if (v === s) return;
    const out = (/^[.,،。]/.test(v) ? "" : raw.match(/^\s*/)[0]) + v + raw.match(/\s*$/)[0];
    wrote.set(n, out);
    n.nodeValue = out;
  };
  const ATTRS = ["title", "placeholder", "aria-label"];
  const attrs = (el) => {
    let mine = wrote.get(el);
    for (const a of ATTRS) {
      const s = el.getAttribute(a);
      if (!s || mine?.[a] === s) continue;
      // The title box shows the clip's own name.
      const v = el.classList.contains("potitle") ? own(s) ?? s : T(s);
      if (v === s) continue;
      if (!mine) wrote.set(el, (mine = {}));
      mine[a] = v;
      el.setAttribute(a, v);
    }
  };
  const all = (n) => {
    if (n.nodeType === 3) return text(n);
    if (n.nodeType !== 1) return;
    attrs(n);
    const w = document.createTreeWalker(n, NodeFilter.SHOW_TEXT | NodeFilter.SHOW_ELEMENT);
    for (let c; (c = w.nextNode()); ) c.nodeType === 3 ? text(c) : attrs(c);
  };
  // Runs before the window draws, so the English never shows.
  new MutationObserver((list) => {
    for (const m of list) {
      if (m.type === "characterData") text(m.target);
      else if (m.type === "attributes") attrs(m.target);
      else m.addedNodes.forEach(all);
    }
  }).observe(document.documentElement, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ATTRS });

  // Dates and hours too.
  for (const f of ["toLocaleDateString", "toLocaleTimeString", "toLocaleString"]) {
    const was = Date.prototype[f];
    Date.prototype[f] = function (l, o) { return was.call(this, l && l.length ? l : L.code, o); };
  }
})();
