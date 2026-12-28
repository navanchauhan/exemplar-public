import { useEffect, useReducer } from "preact/hooks";

// --- state ---
export class Cell<T> {
  private subs = new Set<() => void>();
  constructor(private v: T) {}
  get() { return this.v; }
  set(v: T) { if (v === this.v) return; this.v = v; for (const f of [...this.subs]) f(); }
  sub(f: () => void) { this.subs.add(f); return () => void this.subs.delete(f); }
}
export function use<T>(c: Cell<T>): T {
  const [, bump] = useReducer((n: number) => n + 1, 0);
  useEffect(() => { bump(0); return c.sub(() => bump(0)); }, [c]);
  return c.get();
}

// --- types ---
export type Actor = { agent_id?:string; handle?:string; session_id?:string; kind: "owner" | "user" | "guest" | "agent" | "system"; name: string; id?: string; via?: string };
export type Anchor = { status: "attached" | "edited" | "moved" | "ambiguous" | "detached"; quote: string; from: number | null; to: number | null; current?: string; candidates?: number };
export type Meta = { id: string; title: string; version: number; created_at: string; updated_at: string; collection_id: string | null; parent_id: string | null; deleted_at: string | null; snippet: string; open_feedback?: number; words: number };
export type File_ = { path: string; size: number; sha256: string; mime: string };
export type Role = "view" | "comment" | "edit" | "owner";
export type Doc = Meta & { text: string; role: Role; files: File_[]; collection_name: string | null };
export type Attachment = { id: string; name: string; type: string; size: number; sha256: string };
export type Note = { id: string; author: Actor; body: string; created_at: string; attachments?: Attachment[] };
export type Thread = { id: string; kind: "comment" | "question" | "document" | "proposal"; anchor: Anchor | null; base_version: number; resolved: boolean; resolved_by?: Actor; comments: Note[]; author: Actor; created_at: string; review_id: string | null };
export type PEdit = { before: string; after: string; insert?: string; anchor: Anchor };
export type Proposal = { id: string; status: "pending" | "accepted" | "rejected"; state: "clean" | "stale" | "conflict" | "decided"; base_version: number; summary: string; edits: PEdit[]; files: { path: string; op: "add" | "modify" | "delete"; stale: boolean; sha256?: string }[]; overlaps: string[]; author: Actor; created_at: string; review_id: string | null; applied_version: number | null; decided_by: Actor | null };
export type Review = { id: string; summary: string; author: Actor; base_version: number; ignored: boolean; created_at: string };
export type Feedback = { version: number; reviews: Review[]; threads: Thread[]; proposals: Proposal[]; decisions: { type: string; ref: string; actor: Actor; created_at: string }[] };
export type Update = { version: number; client_id: string; changes: any; files?: { path: string }[]; author: Actor; kind: string; created_at: string; note?: string };
export type Seg = { op: "equal" | "insert" | "delete"; text: string };
export type Me = { kind: Actor["kind"]; name: string; role: Role | ""; doc_id: string | null; url: string; sample?: boolean };

export const me = new Cell<Me | null>(null);

// --- the server ---
export class Refused extends Error {
  constructor(public status: number, public code: string, message: string, public details?: any) { super(message); }
}
export class Unreachable extends Error {}
export const link = location.pathname.match(/^\/s\/([^/]+)/)?.[1] ?? null; // opened through a share link
export const guestName = new Cell(link ? localStorage.getItem("x:name") ?? "" : "");
guestName.sub(() => localStorage.setItem("x:name", guestName.get()));

export function headers(more: Record<string, string> = {}) {
  const h: Record<string, string> = { "X-Exemplar-Kind": "human", ...more };
  if (link) { h.Authorization = "Bearer " + link; if (guestName.get()) h["X-Exemplar-Name"] = encodeURIComponent(guestName.get()); }
  return h;
}
type Opt = { body?: any; raw?: BodyInit; key?: string; keepalive?: boolean; signal?: AbortSignal; type?: string };
export async function request(method: string, path: string, o: Opt = {}): Promise<Response> {
  const h = headers();
  if (o.body !== undefined) h["Content-Type"] = "application/json";
  if (o.type) h["Content-Type"] = o.type;
  if (o.key) h["Idempotency-Key"] = o.key;
  const r = await fetch("/api/v1" + path, { method, headers: h, body: o.body !== undefined ? JSON.stringify(o.body) : o.raw, keepalive: o.keepalive, signal: o.signal, credentials: "same-origin" }).catch((e) => { throw new Unreachable(String(e)); });
  if (r.ok) return r;
  let e: any = {};
  try { e = (await r.json()).error; } catch {}
  throw new Refused(r.status, e?.code ?? "unavailable", e?.message ?? "The server did not answer properly.", e?.details);
}
export const api = {
  get: <T = any>(p: string, o?: Opt): Promise<T> => request("GET", p, o).then((r) => r.json()),
  post: <T = any>(p: string, body: any = {}, o: Opt = {}): Promise<T> => request("POST", p, { ...o, body }).then((r) => r.json()),
  put: <T = any>(p: string, body: any, o: Opt = {}): Promise<T> => request("PUT", p, { ...o, body }).then((r) => r.json()),
  patch: <T = any>(p: string, body: any): Promise<T> => request("PATCH", p, { body }).then((r) => r.json()),
  del: <T = any>(p: string): Promise<T> => request("DELETE", p).then((r) => r.json()),
};
export const offline = (e: unknown) => e instanceof Unreachable || e instanceof Refused && e.status >= 502 && e.code === "unavailable";

// Server-sent events over fetch, so that share links can send their key as a header.
export function listen(path: string, on: (kind: string, data: any) => void, state: (up: boolean) => void, extra?: Record<string, string>) {
  const stop = new AbortController();
  let wait = 500;
  (async () => {
    while (!stop.signal.aborted) {
      try {
        const r = await fetch("/api/v1" + path, { headers: headers(extra), signal: stop.signal, credentials: "same-origin" });
        if (!r.ok) {
          if (r.status === 401 || r.status === 403 || r.status === 404) { on("gone", { status: r.status }); return; }
          throw new Error(String(r.status));
        }
        state(true); wait = 500;
        const rd = r.body!.pipeThrough(new TextDecoderStream()).getReader();
        let buf = "";
        for (;;) {
          const { value, done } = await rd.read();
          if (done) break;
          buf += value;
          for (let i; (i = buf.indexOf("\n\n")) >= 0; buf = buf.slice(i + 2)) {
            let kind = "", data = "";
            for (const l of buf.slice(0, i).split("\n")) { if (l.startsWith("event: ")) kind = l.slice(7); else if (l.startsWith("data: ")) data += l.slice(6); }
            if (kind) on(kind, JSON.parse(data));
          }
        }
      } catch { if (stop.signal.aborted) return; }
      state(false);
      await new Promise<void>((ok) => { const t = setTimeout(ok, wait); addEventListener("online", () => { clearTimeout(t); ok(); }, { once: true }); });
      wait = Math.min(wait * 1.7, 15000);
    }
  })();
  return () => stop.abort();
}

// --- small things ---
const letters = "abcdefghjkmnpqrstuvwxyz023456789";
export const newId = (n = 16) => [...crypto.getRandomValues(new Uint8Array(n))].map((b) => letters[b % letters.length]).join("");
export const cx = (...c: (string | false | null | undefined)[]) => c.filter(Boolean).join(" ");
export const mac = /Mac|iPhone|iPad/.test(navigator.platform);
// Every symbol here has no emoji form. Phones draw U+21A9, the usual Return arrow, as a coloured tile.
export const keys = (s: string) => mac ? s.replace("Mod-", "⌘").replace("Alt-", "⌥").replace("Shift-", "⇧").replace("Down", "↓").replace("Up", "↑").replace("Enter", "⏎") : s.replace("Mod", "Ctrl").replace(/-/g, "+");
export const plural = (n: number, w: string, ws = w + "s") => `${n.toLocaleString()} ${n === 1 ? w : ws}`;
export function ago(iso: string, short = false) {
  const s = (Date.now() - +new Date(iso)) / 1000, d = new Date(iso);
  if (s < 50) return "just now";
  if (s < 3300) return Math.round(s / 60) + (short ? " min" : " min ago");
  if (s < 64800 && d.getDate() === new Date().getDate()) return Math.round(s / 3600) + (short ? " h" : " h ago");
  if (s < 6 * 86400) return d.toLocaleDateString(undefined, { weekday: "short" }) + " " + clock(iso);
  return d.toLocaleDateString(undefined, { day: "numeric", month: "short", year: d.getFullYear() === new Date().getFullYear() ? undefined : "numeric" });
}
export const clock = (iso: string) => new Date(iso).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
export const bytes = (n: number) => n < 1024 ? n + " B" : n < 1048576 ? Math.round(n / 1024) + " KB" : (n / 1048576).toFixed(1) + " MB";
export const sameActor = (a: Actor, b: Actor) => a.id === b.id && a.name === b.name;
// Each reviewer writes in their own ink. The author's is the page's accent.
export function ink(a: Actor) {
  if (a.kind === "owner") return "var(--accent)";
  let h = 7;
  for (const c of a.name.toLowerCase()) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return `var(--ink-${h % 6})`;
}
export async function copy(text: string) {
  try { await navigator.clipboard.writeText(text); } catch { const t = Object.assign(document.createElement("textarea"), { value: text }); document.body.append(t); t.select(); document.execCommand("copy"); t.remove(); }
}
export function save(blob: Blob, name: string) {
  const a = document.createElement("a"); a.href = URL.createObjectURL(blob); a.download = name; a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 10000);
}
export async function download(path: string) {
  const r = await request("GET", path);
  const name = r.headers.get("Content-Disposition")?.match(/filename="?([^";]+)/)?.[1] ?? "download";
  save(await r.blob(), name);
  const w = r.headers.get("X-Exemplar-Warnings");
  return w ? (JSON.parse(w) as string[]) : [];
}

// --- brief messages ---
export type Toast = { id: number; text: string; act?: { label: string; run: () => void }; bad?: boolean };
export const toasts = new Cell<Toast[]>([]);
export function say(text: string, act?: Toast["act"], bad = false) {
  const t = { id: Date.now() + Math.random(), text, act, bad };
  toasts.set([...toasts.get().filter((x) => x.act || x.bad).slice(-1), t]); // one message at a time, plus the last that still needs an answer
  setTimeout(() => toasts.set(toasts.get().filter((x) => x !== t)), act || bad ? 9000 : 4000);
}
export const complain = (e: unknown) => say(offline(e) ? "You're offline. Try again once you're connected." : (e as Error).message, undefined, true);

// --- navigation ---
export const place = new Cell(location.pathname + location.search);
export function go(to: string, replace = false) {
  if (to === place.get()) return;
  history[replace ? "replaceState" : "pushState"](null, "", to);
  place.set(to);
}
addEventListener("popstate", () => place.set(location.pathname + location.search));

// --- a small local database for opening documents without a connection ---
let idb: Promise<IDBDatabase> | null = null;
const open = () => idb ??= new Promise((ok, no) => { const r = indexedDB.open("exemplar", 1); r.onupgradeneeded = () => r.result.createObjectStore("kv"); r.onsuccess = () => ok(r.result); r.onerror = () => no(r.error); });
export async function kvGet<T>(k: string): Promise<T | undefined> { try { const d = await open(); return await new Promise((ok, no) => { const r = d.transaction("kv").objectStore("kv").get(k); r.onsuccess = () => ok(r.result); r.onerror = () => no(r.error); }); } catch { return undefined; } }
export async function kvSet(k: string, v: any) { try { const d = await open(); await new Promise<void>((ok, no) => { const t = d.transaction("kv", "readwrite"); v === undefined ? t.objectStore("kv").delete(k) : t.objectStore("kv").put(v, k); t.oncomplete = () => ok(); t.onerror = () => no(t.error); }); } catch {} }
export async function kvClear() { try { const d = await open(); d.transaction("kv", "readwrite").objectStore("kv").clear(); } catch {} }
