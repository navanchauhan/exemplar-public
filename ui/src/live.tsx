// Live views: a figure the author allowed reads the work of the collection its document is in. The figure runs in a frame
// with no way out. Everything it gets or asks for passes through here, and nothing changes without the author's word.
import { api, Cell, complain, go, link, newId, offline, Refused, say, use, type Thread } from "./lib";
import { colls, loadColls } from "./library";
import { useLayoutEffect } from "preact/hooks";
import { Dialog } from "./ui";
import type { Session } from "./session";
import type { Work } from "./collections";

type Live = { state: "off" | "on" | "changed"; collection_id: string | null; files_pin: string };
// show() replaces the figure's frame, from the ordinary address or a live one, and ties the new one.
type Tie = { s: Session; f: HTMLIFrameElement; bar?: HTMLElement; show: () => void; live: boolean; paused?: boolean; given?: Work; at: number; sent: string; timer?: any };
const ties = new Map<HTMLIFrameElement, Tie>();
export const allowed = new Cell<string>(""); // the open document whose figures may read live work

// While live work shows, no frame on the page can reach the network, so there is none a figure could pass it to. The
// whole document changes over at once, and a preview takes live work away before it opens.
let on: { s: Session; url: string; check: string; files: number; col?: string | null } | null = null, others = 0, turning: Promise<void> | null = null;
export function liveUrl(s: Session) {
  if (on?.s === s && (on.files !== s.filesAt.get() || on.col !== s.info.get().collection)) off(); // the permission was for those
  return on?.s === s ? on.url : "";
}
const post = (f: HTMLIFrameElement, m: any) => f.contentWindow?.postMessage({ x: 1, ...m }, "*");
const refuse = (code: string, message: string) => Object.assign(new Error(message), { code });
// Any frame may ask. One that was given nothing hears so at once instead of waiting.
export function answer(f: HTMLIFrameElement, m: any) {
  const t = ties.get(f), done = (value: any) => post(f, { t: "reply", id: m.id, value }), no = (e: any) => post(f, { t: "reply", id: m.id, error: { code: e?.code ?? (offline(e) ? "offline" : "failed"), message: String(e?.message ?? e) } });
  if (m.method === "session") return done({ visitor: null, capabilities: t?.live ? { work: true } : {} });
  if (!t?.live || !Object.hasOwn(methods, m.method)) return no(refuse("not_granted", "This figure was not given that."));
  methods[m.method](t, m.args ?? {}).then(done, no);
}

// --- frames ---
export function tie(s: Session, f: HTMLIFrameElement, show: () => void) { if (on && on.s !== s) off(); ties.set(f, { s, f, show, live: !!liveUrl(s), at: 0, sent: "" }); }
export function untie(f: HTMLIFrameElement) { const t = ties.get(f); clearInterval(t?.timer); t?.bar?.remove(); ties.delete(f); }
const redraw = (s: Session) => { for (const t of [...ties.values()]) if (t.s === s) t.show(); };
function off() { const s = on?.s; on = null; if (s) redraw(s); }
// A key pressed in a live figure counts only after a click there. Otherwise it could work the editor by itself.
export const mayPress = (f: HTMLIFrameElement) => !ties.get(f)?.live || document.activeElement === f && !!navigator.userActivation?.isActive;
// Called by whatever shows an ordinary page, before it does.
export function useOrdinaryFrame() {
  useLayoutEffect(() => { others++; off(); return () => { if (!--others) for (const t of [...ties.values()]) if (t.paused) t.show(); }; }, []);
}

// The browser has to show that it keeps a figure in. One answer lasts as long as this page.
const checks = new Map<string, string>();
async function check(s: Session) {
  if (window.top !== window || window.opener) throw refuse("not_isolated", "Live work is off in this browser. Another page has hold of this one.");
  const had = checks.get(s.id); if (had) return had;
  let passed = false;
  const { id, url } = await api.post<{ id: string; url: string }>(`/docs/${s.id}/live/check`, {}), f = document.createElement("iframe");
  f.setAttribute("sandbox", "allow-scripts"); f.title = "Checking this browser"; f.className = "live-check"; f.setAttribute("aria-hidden", "true"); f.tabIndex = -1; f.src = url;
  await new Promise<void>((done) => {
    const end = () => { removeEventListener("message", heard); clearTimeout(t); f.remove(); done(); }, heard = (e: MessageEvent) => { if (e.source === f.contentWindow && e.data?.t === "checked") { passed = e.data.passed === true; end(); } };
    const t = setTimeout(end, 12000); addEventListener("message", heard); document.body.append(f);
  });
  if (!passed) throw refuse("not_isolated", "Live work is off in this browser. A test figure was not kept from sending something elsewhere.");
  checks.set(s.id, id); return id; // the server goes by its own record, not by this
}

// A figure asked for work it was not given.
export async function want(f: HTMLIFrameElement) {
  const t = ties.get(f), s = t?.s;
  if (!t || !s || t.live || link || !s.created || s.role !== "owner" || !s.info.get().collection) return;
  const pause = () => { t.paused = true; note(t, "Live work does not show while a preview is open."); };
  if (others) return pause();
  while (turning) await turning.catch(() => {});
  if (ties.get(f) !== t) return;
  const turn = async () => {
    const v = await api.get<Live>(`/docs/${s.id}/live`); if (!v.collection_id) return;
    if (v.state === "on") allowed.set(s.id); else if (allowed.get() === s.id) allowed.set("");
    const files = s.filesAt.get(), col = s.info.get().collection;
    const id = await check(s);
    if (v.state !== "on") { if (ties.get(f) === t) await offer(t, v); return; }
    const { url } = await api.post<{ url: string }>(`/docs/${s.id}/render`, { live: true, check: id });
    if (others) { if (ties.get(f) === t) pause(); return; }
    if (ties.get(f) !== t || [...ties.values()].some((x) => x.s !== s && x.f.isConnected)) return;
    on = { s, url, check: id, files, col }; redraw(s);
  };
  turning = turn().catch((e) => { if (e?.code === "not_isolated") { checks.delete(s.id); if (ties.get(f) === t) note(t, e.message); } else if (!offline(e) && !(e instanceof Refused)) console.error(e); }).finally(() => { turning = null; });
}
function note(t: Tie, text: string, ...more: HTMLElement[]) {
  const bar = document.createElement("div"), p = document.createElement("p"); bar.className = "live-offer"; p.textContent = text; bar.append(p, ...more);
  t.bar?.remove(); t.bar = bar; t.f.after(bar); t.f.dispatchEvent(new CustomEvent("sized", { bubbles: true }));
}
async function offer(t: Tie, v: Live) {
  const cs = colls.get().some((c) => c.id === v.collection_id) ? colls.get() : await loadColls(); if (ties.get(t.f) !== t) return;
  const name = cs.find((c) => c.id === v.collection_id)?.name ?? "this collection", b = document.createElement("button");
  b.type = "button"; b.className = "btn"; b.textContent = v.state === "changed" ? "Allow again" : "Allow live work";
  b.onclick = async () => {
    b.disabled = true;
    try { await api.put(`/docs/${t.s.id}/live`, { files_pin: v.files_pin, collection_id: v.collection_id }); } catch (e) { complain(e); }
    redraw(t.s);
  };
  note(t, v.state === "changed" ? `The files or collection changed since you allowed live work from ${name}.` : `Figures in this document can show live work from ${name}: its brief, documents, orders, reports and discussions.`, b);
}
export async function endLive(s: Session) { try { await api.del(`/docs/${s.id}/live`); allowed.set(""); if (on?.s === s) off(); else redraw(s); say("Live work is off for this document."); } catch (e) { complain(e); } }

// --- what an allowed figure can do ---
async function look(t: Tie): Promise<Work> {
  if (t.given && Date.now() - t.at < 1000) return t.given;
  try { const w = await api.get<Work>(`/docs/${t.s.id}/live/work?check=${on?.check ?? ""}`); t.given = w; t.at = Date.now(); return w; }
  catch (e) { if (e instanceof Refused) { checks.delete(t.s.id); setTimeout(off); } throw e; }
}
const fresh = (t: Tie) => { t.at = 0; return look(t).then((w) => { const j = JSON.stringify(w); if (j !== t.sent) { t.sent = j; post(t.f, { t: "event", topic: "work", data: w }); } }); };
const clicked = (t: Tie) => { if (document.activeElement !== t.f || !navigator.userActivation?.isActive) throw refuse("needs_click", "This needs a click in the figure."); };
const words = (v: unknown) => { const b = typeof v === "string" ? v.trim() : ""; if (!b || b.length > 10000) throw refuse("bad_request", "Say something, in at most 10,000 characters."); return b; };
const topic = (t: Tie, id: unknown) => { const x = t.given?.threads.find((x) => x.id === id); if (!x) throw refuse("not_found", "That is not in this work."); return x; };
const talk = (t: Tie) => { if (!t.given?.project) throw refuse("not_found", "This collection has no brief, so it has no discussions."); return "/projects/" + t.given.project.id + "/threads"; };

type Question = { title: string; where: string; about?: string; body?: string; action: string; reply: (yes: boolean) => void };
const asking = new Cell<Question | null>(null);
function ask(q: Omit<Question, "reply">) {
  if (asking.get()) throw refuse("busy", "The author is being asked something already.");
  return new Promise<void>((ok, no) => asking.set({ ...q, reply: (yes) => { asking.set(null); yes ? ok() : no(refuse("declined", "The author said no.")); } }));
}
async function settle(t: Tie, id: unknown, done: boolean) {
  clicked(t); await look(t); const x = topic(t, id), at = talk(t);
  await ask({ title: done ? "Resolve this discussion?" : "Reopen this discussion?", where: t.given!.collection.name, about: x.comments[0]?.body, action: done ? "Resolve" : "Reopen" });
  await api.post(`${at}/${x.id}/${done ? "resolve" : "reopen"}`, {}); await fresh(t); return true;
}
const methods: Record<string, (t: Tie, a: any) => Promise<any>> = {
  "work.get": look,
  "work.watch": async (t) => {
    const w = await look(t); t.sent = JSON.stringify(w);
    t.timer ??= setInterval(() => { if (!t.f.isConnected) untie(t.f); else if (!document.hidden) fresh(t).catch(() => {}); }, 10000);
    return w;
  },
  "work.open": async (t, a) => {
    clicked(t); const w = await look(t), at = "/collections/" + w.collection.id;
    const to = w.documents.some((x) => x.id === a.document) ? "/d/" + a.document : w.orders.some((x) => x.id === a.order) ? "/orders/" + a.order : w.reports.some((x) => x.id === a.report) ? at + "?report=" + a.report : w.threads.some((x) => x.id === a.thread) ? at + "?thread=" + a.thread : "";
    if (!to) throw refuse("not_found", "That is not in this work.");
    go(to); return true;
  },
  "work.discuss": async (t, a) => {
    clicked(t); const body = words(a.body); await look(t); const at = talk(t);
    await ask({ title: "Start a discussion?", where: t.given!.collection.name, body, action: "Post" });
    await api.post(at, { body }, { key: newId() }); await fresh(t); return true;
  },
  // The reply answers what the figure had when the author agreed to it. Anything newer stops it.
  "work.reply": async (t, a) => {
    clicked(t); const body = words(a.body); if (!t.given) await look(t); const x: Thread = topic(t, a.thread), at = talk(t), after = x.comments[x.comments.length - 1]?.id;
    await ask({ title: "Post this reply?", where: t.given!.collection.name, about: x.comments[x.comments.length - 1]?.body, body, action: "Post" });
    await api.post(`${at}/${x.id}/replies`, { body, after }, { key: newId() }); await fresh(t); return true;
  },
  "work.resolve": (t, a) => settle(t, a.thread, true),
  "work.reopen": (t, a) => settle(t, a.thread, false),
};

// The words come from the figure, so they are shown as plain text and named as its own.
export function Asking() {
  const q = use(asking); if (!q) return null;
  return <Dialog title={q.title} class="small" onClose={() => q.reply(false)}><div class="pane live-ask">
    <p class="fine">A figure in this document asks to do this as you, in {q.where}.</p>
    {q.about && <blockquote class="quote">{q.about.length > 300 ? q.about.slice(0, 300) + "…" : q.about}</blockquote>}
    {q.body && <p class="said">{q.body}</p>}
    <div class="acts end"><button type="button" class="btn plain" autofocus onClick={() => q.reply(false)}>Cancel</button><button type="button" class="btn main" onClick={() => q.reply(true)}>{q.action}</button></div>
  </div></Dialog>;
}
