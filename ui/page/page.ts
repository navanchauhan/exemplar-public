// Runs inside every rendered page: the sandboxed preview, a shared page, and an exported site.
type Msg = { x: 1; t: string; [k: string]: any };
const w = window as any, doc = document;

// A sandboxed frame has no storage. Give scripts that expect it an in-memory one instead of an exception.
for (const k of ["localStorage", "sessionStorage"]) {
  try { void w[k].length; } catch {
    const m = new Map<string, string>();
    Object.defineProperty(w, k, { value: { get length() { return m.size; }, key: (i: number) => [...m.keys()][i] ?? null, getItem: (a: string) => m.get(String(a)) ?? null, setItem: (a: string, v: string) => void m.set(String(a), String(v)), removeItem: (a: string) => void m.delete(String(a)), clear: () => m.clear() } });
  }
}

// Posts written for a site root ask for "/assets/…". Point those at this page's own files.
const own = new Set<string>(JSON.parse(doc.currentScript?.getAttribute("data-files") || "[]"));
if (own.size) {
  const fix = (u: any) => typeof u === "string" && u[0] === "/" && own.has(decodeURI(u.slice(1).split(/[?#]/)[0])) ? new URL("." + u, doc.baseURI).href : u;
  const f = w.fetch, o = XMLHttpRequest.prototype.open;
  w.fetch = (u: any, i: any) => f(fix(u), i);
  XMLHttpRequest.prototype.open = function (this: any, m: string, u: any, ...r: any[]) { return (o as any).call(this, m, fix(u), ...r); } as any;
}

const framed = w.parent !== w, base = new URL(".", doc.currentScript ? (doc.currentScript as HTMLScriptElement).src : doc.baseURI).href;
const send = (m: Omit<Msg, "x">, transfer: Transferable[] = []) => framed && w.parent.postMessage({ x: 1, ...m }, "*", transfer);
const calls = new Map<number, { ok: (v: any) => void; no: (e: any) => void }>(), topics = new Map<string, Set<(d: any) => void>>();
let n = 0, session: Promise<any> | null = null;
const call = (method: string, args: any = {}) => new Promise<any>((ok, no) => { const id = ++n; calls.set(id, { ok, no }); send({ t: "call", id, method, args }); });
const listen = (topic: string, fn: (d: any) => void) => { let s = topics.get(topic); if (!s) topics.set(topic, (s = new Set())); s.add(fn); return () => void s!.delete(fn); };

w.addEventListener("message", (e: MessageEvent) => {
  const m = e.data as Msg;
  if (e.source !== w.parent || !m || m.x !== 1) return;
  if (m.t === "reply") { const c = calls.get(m.id); calls.delete(m.id); m.error ? c?.no(Object.assign(new Error(m.error.message), { code: m.error.code })) : c?.ok(m.value); }
  else if (m.t === "event") topics.get(m.topic)?.forEach((f) => f(m.data));
  else if (m.t === "theme") { doc.documentElement.dataset.theme = m.theme; w.dispatchEvent(new CustomEvent("exemplar:theme", { detail: m.theme })); }
  else if (m.t === "scroll") w.scrollTo(0, m.y);
  else if (m.t === "fit") fit(String(m.title));
});

// --- capabilities ---
const snap = (path: string, r: any) => ({ id: path.split("/").pop(), path, exists: !!r, data: () => r?.data, updatedAt: r?.updated_at });
function dbApi() {
  const doc_ = (path: string): any => ({
    path, id: path.split("/").pop(), collection: (p: string) => col(path + "/" + p),
    get: async () => snap(path, await call("db.get", { path })), set: (data: any, o?: any) => call("db.set", { path, data, merge: !!o?.merge }),
    update: (data: any) => call("db.set", { path, data, merge: true }), delete: () => call("db.delete", { path }),
    onSnapshot: (fn: (s: any) => void, err?: (e: any) => void) => { const go = () => call("db.get", { path }).then((r) => fn(snap(path, r)), err); go(); return listen("db", (d) => (d.path === path || d.path === "*") && go()); },
  });
  const col = (path: string, q: any = {}): any => {
    const get = async () => { const rows = await call("db.list", { path, ...q }); const docs = rows.map((r: any) => snap(r.path, r)); return { docs, size: docs.length, empty: !docs.length, forEach: (f: any) => docs.forEach(f) }; };
    return {
      path, doc: (id?: string) => doc_(path + "/" + (id || crypto.randomUUID().slice(0, 13))), get,
      add: async (data: any) => { const d = doc_(path + "/" + crypto.randomUUID().slice(0, 13)); await d.set(data); return d; },
      where: (f: string, op: string, v: any) => col(path, { ...q, where: [...(q.where || []), [f, op, v]] }), orderBy: (f: string, dir = "asc") => col(path, { ...q, order: [f, dir] }), limit: (k: number) => col(path, { ...q, limit: k }),
      onSnapshot: (fn: any, err?: any) => { const go = () => get().then(fn, err); go(); return listen("db", (d) => (d.path === "*" || d.path.startsWith(path + "/")) && go()); },
    };
  };
  return { doc: doc_, collection: col };
}
const callTool = (server: string, tool: string, input: any = {}) => call("connectors.call", { connector: server, tool, input });
const make: Record<string, (s: any) => any> = {
  db: dbApi,
  room: (s) => ({ me: s.visitor, presence: (p: any) => call("room.presence", { patch: p }), onPeers: (f: any) => { call("room.peers").then(f); return listen("peers", f); }, emit: (topic: string, data: any) => call("room.emit", { topic, data }), on: (topic: string, f: any) => listen("room", (m) => m.topic === topic && f(m.data, m.from)) }),
  user: (s) => ({ id: async () => s.visitor.id, name: async () => s.visitor.name, get: async () => s.visitor }),
  assets: () => ({ upload: async (b: Blob, name = (b as File).name || "file") => call("assets.upload", { name, type: b.type, data: await b.arrayBuffer() }), list: () => call("assets.list"), url: async (id: string) => URL.createObjectURL(new Blob([(await call("assets.get", { id })).data])) }),
  downloads: () => ({ save: async (data: Blob | string, name = "download") => { const a = doc.createElement("a"); a.href = URL.createObjectURL(data instanceof Blob ? data : new Blob([data])); a.download = name; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 1e4); } }),
  connectors: (s) => ({
    servers: s.capabilities.connectors, listTools: async () => s.capabilities.connectors, callTool,
    server: async (name: string) => new Proxy({}, { get: (_, t: string) => t === "then" ? undefined : async (i: any) => (await callTool(name, t, i)).payload }),
    watchTool: (server: string, tool: string, input: any, fn: (e: any) => void, o: any = {}) => { let live = true, id: any; const go = () => callTool(server, tool, input).then((result) => live && fn({ type: "data", result }), (error) => live && fn({ type: "error", error })); go(); if (o.refetchInterval) id = setInterval(go, Math.max(5000, o.refetchInterval)); return () => { live = false; clearInterval(id); }; },
  }),
  sample: () => async (p: any) => (await call("sample", typeof p === "string" ? { prompt: p } : p)).text,
  // Work of the collection this page is in. Only the author's editor ever answers.
  work: () => ({
    get: () => call("work.get"), watch: (fn: (w: any) => void) => { const stop = listen("work", fn); call("work.watch").then(fn, () => {}); return stop; },
    open: (what: any) => call("work.open", what), discuss: (body: string) => call("work.discuss", { body }), reply: (thread: string, body: string) => call("work.reply", { thread, body }),
    resolve: (thread: string) => call("work.resolve", { thread }), reopen: (thread: string) => call("work.reopen", { thread }),
  }),
  comments: () => ({ add: (body: string, quote?: string) => call("comments.add", { body, quote }) }),
};
const cache = new Map<string, Promise<any>>();
function use(name: string): Promise<any> {
  if (name === "mcp") name = "connectors";
  if (!cache.has(name)) cache.set(name, (async () => {
    if (!framed || !make[name]) return null;
    session ??= Promise.race([call("session"), new Promise((r) => setTimeout(r, 15000, null))]).catch(() => null);
    const s = await session;
    if (name === "work" && !s?.capabilities?.work) send({ t: "want", name });
    return s?.capabilities?.[name] ? Object.freeze(make[name](s)) : null;
  })());
  return cache.get(name)!;
}
const api = Object.freeze({ use });
w.exemplar = api;
w.claude ??= api; // pages written for Claude Artifacts find the call they expect

// --- page furniture ---
w.addEventListener("error", (e: ErrorEvent) => e.message && send({ t: "error", message: e.message, line: e.lineno, file: (e.filename || "").split("/").pop() }));
w.addEventListener("unhandledrejection", (e: PromiseRejectionEvent) => send({ t: "error", message: String(e.reason?.message || e.reason) }));
// Embeds from other sites cannot start inside a sandbox. Leave a gap of the right size and let the window outside draw them.
if (framed && w.origin === "null" && w.name === "exemplar") {
  const held = new Map<HTMLIFrameElement, { id: number; src: string }>(), here = new URL(doc.baseURI).origin;
  let ids = 0, due = 0;
  const tell = () => { cancelAnimationFrame(due); due = requestAnimationFrame(() => send({ t: "embeds", list: [...held].map(([f, h]) => { const r = f.getBoundingClientRect(); return { ...h, title: f.title, x: r.x, y: r.y, w: r.width, h: r.height }; }) })); };
  const sizes = new ResizeObserver(tell);
  const scan = () => {
    for (const f of doc.querySelectorAll<HTMLIFrameElement>("iframe[src]")) {
      let u: URL; try { u = new URL(f.getAttribute("src")!, doc.baseURI); } catch { continue; }
      if (u.protocol !== "https:" || u.origin === here) continue;
      f.removeAttribute("src"); held.set(f, { id: ++ids, src: u.href }); sizes.observe(f);
    }
    for (const f of held.keys()) if (!f.isConnected) { held.delete(f); sizes.unobserve(f); }
    if (ids) tell();
  };
  new MutationObserver(scan).observe(doc, { childList: true, subtree: true, attributes: true, attributeFilter: ["src"] });
  addEventListener("scroll", () => held.size && tell(), { passive: true }); addEventListener("resize", () => held.size && tell());
  doc.addEventListener("DOMContentLoaded", () => { scan(); sizes.observe(doc.body); });
}
// Drawn inside another page: no margins of its own, no title that repeats that page's, and it says how tall it is.
function fit(title: string) {
  const main = doc.querySelector<HTMLElement>("main"), first = main?.firstElementChild as HTMLElement | null; if (!main || doc.body.classList.contains("fit")) return;
  doc.body.classList.add("fit"); if (first?.tagName === "H1" && first.textContent!.trim() === title.trim()) first.hidden = true;
  const empty = () => !main.innerText.trim() && ![...main.children].some((e) => e !== first && (e.matches(SHOWN) || e.querySelector(SHOWN)));
  // A browser may not draw, or watch the size of, a frame nobody can see. So it is also measured outright.
  const tell = () => send({ t: "size", h: Math.ceil(main.getBoundingClientRect().height) + 8, empty: empty() });
  tell(); new ResizeObserver(tell).observe(main); w.addEventListener("load", tell); doc.fonts?.ready.then(tell);
}
const SHOWN = "figure,img,svg,canvas,video,audio,iframe,table,hr,input,math,model-viewer,.figure-root";
let tick = 0;
w.addEventListener("scroll", () => { cancelAnimationFrame(tick); tick = requestAnimationFrame(() => send({ t: "scrolled", y: w.scrollY })); }, { passive: true });
doc.addEventListener("keydown", (e) => { if ((e.metaKey || e.ctrlKey) && /^([k.\\]|Enter)$/i.test(e.key) || e.key === "Escape") send({ t: "key", key: e.key, meta: e.metaKey || e.ctrlKey, shift: e.shiftKey }); });
doc.addEventListener("click", (e) => {
  const a = (e.target as Element).closest?.("a[data-doc]") as HTMLElement | null;
  if (a && framed) { e.preventDefault(); send({ t: "open", doc: a.dataset.doc }); }
});
doc.addEventListener("selectionchange", () => { const s = String(doc.getSelection() || "").trim(); send({ t: "selection", text: s.slice(0, 2000) }); });
const dark = () => doc.documentElement.dataset.theme ? doc.documentElement.dataset.theme === "dark" : matchMedia("(prefers-color-scheme: dark)").matches;
doc.addEventListener("DOMContentLoaded", async () => {
  send({ t: "ready" });
  if (doc.body.classList.contains("solo")) new ResizeObserver(() => send({ t: "size", h: Math.ceil(doc.querySelector("main")!.getBoundingClientRect().height) })).observe(doc.querySelector("main")!);
  const m = [...doc.querySelectorAll<HTMLElement>("pre.mermaid")];
  if (m.length) {
    try {
      const { default: mermaid } = await import(base + "lib/mermaid.js");
      mermaid.initialize({ startOnLoad: false, theme: dark() ? "dark" : "neutral", fontFamily: "inherit" });
      for (const el of m) try { await mermaid.run({ nodes: [el] }); } catch (e: any) { el.classList.add("failed"); el.textContent = el.textContent || e.message; }
    } catch (e: any) { send({ t: "error", message: "Diagram library: " + e.message }); }
  }
  if (doc.querySelector("model-viewer") && !customElements.get("model-viewer") && !doc.querySelector('script[src*="model-viewer"]')) import(base + "lib/model-viewer.js");
});
