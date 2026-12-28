// The frame around a shared page. The page itself runs in a sandbox and reaches the outside only through here,
// and only for what its author allowed.
import { FRAME_NAME, placeEmbeds } from "./embeds";
const slug = document.body.dataset.slug!, base = "/api/v1/pages/" + encodeURIComponent(slug), client = crypto.randomUUID().slice(0, 13);
const store = { get: (k: string) => { try { return localStorage.getItem(k); } catch { return null; } }, set: (k: string, v: string) => { try { localStorage.setItem(k, v); } catch {} } };
let visitor = store.get("x:v"); if (!visitor) { visitor = [...crypto.getRandomValues(new Uint8Array(18))].map((b) => b.toString(16).padStart(2, "0")).join(""); store.set("x:v", visitor); }
let name = store.get("x:name") ?? "";
const heads = (h: Record<string, string> = {}) => ({ "X-Exemplar-Visitor": visitor!, ...(name ? { "X-Exemplar-Name": encodeURIComponent(name) } : {}), ...h });
class Fail extends Error { constructor(public code: string, m: string, public status = 0) { super(m); } }
async function call(method: string, path: string, body?: any, raw?: BodyInit) {
  let r: Response;
  try { r = await fetch(base + path, { method, headers: heads(raw ? { "Content-Type": "application/octet-stream" } : body !== undefined ? { "Content-Type": "application/json" } : {}), body: raw ?? (body !== undefined ? JSON.stringify(body) : undefined), credentials: "same-origin" }); }
  catch { throw new Fail("offline", "You're offline."); }
  if (r.ok) return r;
  const e = await r.json().then((j) => j.error, () => null); throw new Fail(e?.code ?? "unavailable", e?.message ?? "Something went wrong.", r.status);
}
const json = (method: string, path: string, body?: any) => call(method, path, body).then((r) => r.json());
const enc = (p: string) => p.split("/").map(encodeURIComponent).join("/");

type Session = { render_url: string; title: string; visitor: { id: string; name: string; kind: string }; capabilities: Record<string, any>; version: number; sign_in: boolean };
let s: Session, frame: HTMLIFrameElement, peers: any[] = [], state: any = null, quote = "";
const post = (m: any, t: Transferable[] = []) => frame.contentWindow?.postMessage({ x: 1, ...m }, "*", t);
const tell = (topic: string, data: any) => post({ t: "event", topic, data });

let askName: Promise<void> | null = null;
const named = () => (s.visitor.kind !== "guest" || name ? Promise.resolve() : (askName ??= new Promise((ok) => {
  const d = panel(`<form class="pane"><label class="fieldl">Your name<input maxlength="60" autofocus></label><p class="fine">Shown to others on this page.</p><div class="acts end"><button type="button" class="btn plain">Stay a guest</button><button class="btn main">Continue</button></div></form>`, "Join in"), i = d.querySelector("input")!;
  const end = () => { d.close(); d.remove(); s.visitor.name = name || "Guest"; ok(); };
  d.querySelector("form")!.onsubmit = (e) => { e.preventDefault(); name = i.value.trim(); if (name) store.set("x:name", name); end(); };
  d.querySelector<HTMLButtonElement>(".plain")!.onclick = end; d.oncancel = end;
})));
function panel(html: string, title: string) { const d = document.createElement("dialog"); d.className = "dialog small"; d.setAttribute("aria-label", title); d.innerHTML = `<div class="dialog-in"><header><h2></h2></header>${html}</div>`; d.querySelector("h2")!.textContent = title; document.body.append(d); d.showModal(); return d; }
function toast(text: string) { const t = document.createElement("div"); t.className = "toasts"; t.setAttribute("role", "status"); t.innerHTML = `<div class="toast"><span></span></div>`; t.querySelector("span")!.textContent = text; document.body.append(t); setTimeout(() => t.remove(), 4000); }

let sent = 0, waiting: any = null;
const methods: Record<string, (a: any) => Promise<any>> = {
  session: async () => ({ visitor: s.visitor, capabilities: s.capabilities }),
  "db.get": ({ path }) => json("GET", "/db/" + enc(path)).catch((e) => { if (e.status === 404) return null; throw e; }),
  "db.set": ({ path, data, merge }) => json("PUT", `/db/${enc(path)}${merge ? "?merge=1" : ""}`, data),
  "db.delete": ({ path }) => json("DELETE", "/db/" + enc(path)),
  "db.list": ({ path, where, order, limit }) => { const p = new URLSearchParams(); if (where) p.set("where", JSON.stringify(where)); if (order) p.set("order", JSON.stringify(order)); if (limit) p.set("limit", String(limit)); return json("GET", `/db/${enc(path)}?${p}`).then((r) => r.docs); },
  // Presence is sent at most ten times a second, always ending with the latest.
  "room.presence": async ({ patch }) => { await named(); state = patch === null ? {} : { ...state, ...patch }; if (waiting) return true; const wait = Math.max(0, 100 - (Date.now() - sent)); waiting = setTimeout(() => { waiting = null; sent = Date.now(); json("POST", "/room", { client_id: client, state }).catch(() => {}); }, wait); return true; },
  "room.peers": async () => peers,
  "room.emit": async ({ topic, data }) => { await json("POST", "/room", { client_id: client, emit: { topic, data } }); return true; },
  "assets.upload": async ({ name: n, data }) => (await call("POST", "/assets?name=" + encodeURIComponent(n), undefined, data)).json(),
  "assets.list": () => json("GET", "/assets").then((r) => r.assets),
  "assets.get": async ({ id }) => { const r = await call("GET", "/assets/" + encodeURIComponent(id)); return { data: await r.arrayBuffer(), type: r.headers.get("X-Asset-Type") }; },
  "connectors.call": ({ connector, tool, input }) => json("POST", "/connectors/call", { connector, tool, input }),
  sample: ({ prompt, system, max_tokens }) => json("POST", "/sample", { prompt, system, max_tokens }),
  "comments.add": async ({ body, quote }) => { await named(); await json("POST", "/comments", { body, quote }); return true; },
};
const theme = () => (matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light");
addEventListener("message", async (e) => {
  const m = e.data; if (!frame || e.source !== frame.contentWindow || m?.x !== 1) return;
  if (m.t === "ready") { post({ t: "theme", theme: theme() }); if (Object.keys(s.capabilities).some((k) => k === "db" || k === "room")) events(); }
  else if (m.t === "embeds") placeEmbeds(frame, m.list);
  else if (m.t === "selection") { quote = m.text; tab(); }
  else if (m.t === "open") toast("That document isn't part of this page.");
  else if (m.t === "call") {
    const f = Object.hasOwn(methods, m.method) ? methods[m.method] : null, area = String(m.method).split(".")[0];
    try {
      if (!f || area !== "session" && !s.capabilities[area]) throw new Fail("not_granted", "This page was not given that.");
      const v = await f(m.args ?? {}); post({ t: "reply", id: m.id, value: v }, v?.data instanceof ArrayBuffer ? [v.data] : []);
    } catch (x: any) { post({ t: "reply", id: m.id, error: { code: x.code ?? "failed", message: x.message } }); }
  }
});

let on = false;
async function events() {
  if (on) return; on = true;
  for (let wait = 800; ; wait = Math.min(wait * 1.7, 15000)) {
    try {
      const r = await fetch(`${base}/events?client=${client}`, { headers: heads() }); if (r.status === 404 || r.status === 403) { closed(); return; } if (!r.ok) throw 0;
      const rd = r.body!.pipeThrough(new TextDecoderStream()).getReader(); let buf = "", first = true;
      for (;;) {
        const { value, done } = await rd.read(); if (done) break; buf += value;
        for (let i; (i = buf.indexOf("\n\n")) >= 0; buf = buf.slice(i + 2)) {
          let k = "", d = ""; for (const l of buf.slice(0, i).split("\n")) if (l.startsWith("event: ")) k = l.slice(7); else if (l.startsWith("data: ")) d += l.slice(6);
          if (!k) continue; const v = JSON.parse(d);
          if (k === "hello") { wait = 800; if (state) json("POST", "/room", { client_id: client, state }).catch(() => {}); if (!first || wait) tell("db", { path: "*" }); first = false; }
          else if (k === "peers") tell("peers", peers = v.map((p: any) => ({ ...p, self: p.client === client })));
          else if (k === "closed") { closed(); return; } else tell(k, v);
        }
      }
    } catch {}
    await new Promise((f) => setTimeout(f, wait));
  }
}
function closed() { document.body.replaceChildren(Object.assign(document.createElement("main"), { className: "lost", innerHTML: "<h1>This page has been taken down</h1><p>Its author closed it or changed who can see it.</p>" })); }

// Readers can leave a comment when the author allows it.
let btn: HTMLButtonElement | null = null;
function tab() {
  if (!s.capabilities.comments) return;
  if (!btn) { btn = document.createElement("button"); btn.type = "button"; btn.className = "btn leave"; btn.onclick = comment; document.body.append(btn); }
  btn.textContent = quote ? "Comment on the selection" : "Leave a comment";
}
function comment() {
  const q = quote, d = panel(`<form class="pane">${q ? '<blockquote class="quote"></blockquote>' : ""}<textarea rows="4" aria-label="Your comment" placeholder="What do you think?" autofocus></textarea>${s.visitor.kind === "guest" ? '<input class="nm" maxlength="60" placeholder="Your name" aria-label="Your name">' : ""}<p class="fine">Only the author sees this.</p><div class="acts end"><button type="button" class="btn plain">Cancel</button><button class="btn main">Send</button></div></form>`, "Comment"), t = d.querySelector("textarea")!, n = d.querySelector<HTMLInputElement>(".nm"), send = d.querySelector<HTMLButtonElement>(".main")!;
  if (q) d.querySelector("blockquote")!.textContent = q.length > 300 ? q.slice(0, 300) + "…" : q; if (n) n.value = name;
  const end = () => { d.close(); d.remove(); }; d.querySelector<HTMLButtonElement>(".plain")!.onclick = end; d.oncancel = end;
  d.querySelector("form")!.onsubmit = async (e) => { e.preventDefault(); if (!t.value.trim()) return; if (n?.value.trim()) { name = n.value.trim(); store.set("x:name", name); } send.disabled = true; try { await json("POST", "/comments", { body: t.value.trim(), quote: q || undefined }); end(); toast("Sent to the author."); } catch (x: any) { send.disabled = false; toast(x.message); } };
}

(async () => {
  try { s = await json("POST", "/session", {}); } catch (e: any) { if (e.status) closed(); else document.body.innerHTML = '<main class="lost"><h1>Can\'t reach this page</h1><p>Check your connection and reload.</p></main>'; return; }
  frame = document.createElement("iframe"); frame.className = "sharedframe"; frame.name = FRAME_NAME; frame.title = s.title;
  frame.setAttribute("sandbox", "allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads allow-pointer-lock");
  frame.allow = "fullscreen; autoplay"; frame.src = s.render_url + location.hash; document.body.prepend(frame); tab();
  matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => post({ t: "theme", theme: theme() }));
})();
export {};
