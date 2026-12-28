import { ChangeSet, EditorState, Text, type Extension, type StateEffect, type TransactionSpec } from "@codemirror/state";
import type { EditorView } from "@codemirror/view";
import { collab, getSyncedVersion, receiveUpdates, sendableUpdates } from "@codemirror/collab";
import { api, Cell, headers, kvGet, kvSet, listen, newId, offline, Refused, say, type Actor, type Doc, type Feedback, type File_, type Role, type Update } from "./lib";

// Words typed here are written to this browser before they are sent anywhere, and leave it only once the server has them.
type Slot = { v: number; c: any[]; fresh?: boolean; t: number };
const slotKey = (doc: string, client: string) => `x:p:${doc}:${client}`;
const slots = () => Object.keys(localStorage).filter((k) => k.startsWith("x:p:")).map((k) => { const [, , doc, client] = k.split(":"); return { k, doc, client }; });
const readSlot = (k: string): Slot | null => { try { return JSON.parse(localStorage.getItem(k)!); } catch { return null; } };

const releases = new Map<string, () => void>();
async function claim(client: string): Promise<boolean> {
  if (!navigator.locks) { const s = slots().find((x) => x.client === client), v = s && readSlot(s.k); return !v || Date.now() - v.t > 10000; }
  return new Promise((ok) => {
    navigator.locks.request("x:" + client, { ifAvailable: true }, (l) => { if (!l) { ok(false); return; } ok(true); return new Promise<void>((done) => releases.set(client, done)); });
  });
}
const release = (client: string) => { releases.get(client)?.(); releases.delete(client); };

export type Peer = { id: string; name: string; kind: Actor["kind"]; anchor: number | null; head: number | null };
export type Status = "new" | "saved" | "saving" | "offline" | "blocked" | "failed";
export type Info = { role: Role; files: File_[]; collection: string | null; shelf: string | null; parent: string | null; deleted: boolean; created: string };
export type Merge = { from: number; names: string[] };

type Ext = Extension[] | ((s: Session) => Extension);
const LINE = "\n";
export function titleOf(d: Text): string {
  let fence = "", first = "", i = 1;
  if (d.lines > 1 && d.line(1).text === "---") {
    for (let n = 2; n <= Math.min(d.lines, 60); n++) {
      const t = d.line(n).text;
      const m = t.match(/^title:\s*(.+?)\s*$/); if (m) return m[1].replace(/^["']|["']$/g, "");
      if (t.trim() === "---") { i = n + 1; break; }
    }
  }
  for (let n = i, seen = 0; n <= d.lines && seen < 4096; n++) {
    const l = d.line(n).text, t = l.trim(); seen += l.length + 1;
    if (/^(```|~~~)/.test(t)) { fence = fence ? "" : t.slice(0, 3); continue; }
    if (fence) continue;
    const h = l.match(/^#{1,6}[ \t]+(.*?)[ \t]*#*$/); if (h && h[1]) return clean(h[1]);
    if (!first && t) first = t;
  }
  return clean(first);
}
const clean = (s: string) => s.replace(/!?\[([^\]]*)\]\([^)]*\)(?:\{[^}]*\})?/g, "$1").replace(/<[^>]+>/g, "").replace(/[*_`~]{1,3}([^*_`~]+)[*_`~]{1,3}/g, "$1").replace(/^[-*>#+ ]+/, "").trim().slice(0, 200);

export class Session {
  view: EditorView | null = null;
  state: EditorState;
  created = true;
  readonly status = new Cell<Status>("new");
  readonly title = new Cell("");
  readonly words = new Cell(0);
  readonly info = new Cell<Info>({ role: "owner", files: [], collection: null, shelf: null, parent: null, deleted: false, created: new Date().toISOString() });
  readonly feedback = new Cell<Feedback | null>(null);
  readonly peers = new Cell<Peer[]>([]);
  readonly version = new Cell(1);
  readonly merged = new Cell<Merge | null>(null);
  readonly filesAt = new Cell(0); // bumps when attached files change
  private log: { version: number; changes: ChangeSet }[] = [];
  private closers: (() => void)[] = [];
  private busy = false; private again = false; private timer: any; private retry = 800; private fbTimer: any; private snapTimer: any; private wTimer: any; private saveTimer: any;
  private base: { doc: Text; version: number }; private snapped = 0;
  private up = false; private closed = false;

  private constructor(readonly id: string, readonly client: string, doc: string, version: number, ext: Ext) {
    this.state = EditorState.create({ doc, extensions: [collab({ startVersion: version, clientID: client }), EditorState.lineSeparator.of(LINE), typeof ext === "function" ? ext(this) : ext] });
    this.version.set(version);
    this.base = { doc: this.state.doc, version };
    this.refresh();
  }

  // A blank page. Nothing is stored until something is written.
  static blank(ext: Ext) {
    const s = new Session(newId(), newId(10), "", 1, ext);
    s.created = false;
    claim(s.client);
    s.live(false);
    return s;
  }

  static async open(id: string, ext: Ext, headless = false): Promise<Session> {
    let mine: { k: string; client: string; slot: Slot } | null = null;
    for (const x of slots()) if (x.doc === id && !mine) { const slot = readSlot(x.k); if (slot && await claim(x.client)) mine = { k: x.k, client: x.client, slot }; }
    const client = mine?.client ?? newId(10);
    if (!mine) claim(client);
    let d: Doc | null = null, text = "", v = 1;
    const cached = await kvGet<Doc>("doc:" + id);
    try {
      if (mine?.slot.fresh) await api.post("/docs", { id, text: "" }).catch((e) => { if (!offline(e)) throw e; });
      d = await api.get<Doc>("/docs/" + id);
      text = d.text; v = d.version;
      if (mine && mine.slot.v !== v) {
        try { text = (await api.get<Doc>(`/docs/${id}?version=${mine.slot.v}`)).text; v = mine.slot.v; }
        catch (e) {
          if (offline(e)) throw e;
          // The server no longer knows the version these words were written on, for example after a restore. Keep them aside.
          localStorage.setItem("x:kept:" + id + ":" + Date.now(), JSON.stringify(mine.slot)); localStorage.removeItem(mine.k); mine = null;
          say("Some unsent words no longer fit this document. They are kept in this browser.", undefined, true);
        }
      }
    } catch (e) {
      if (!offline(e)) { release(client); throw e; }
      if (mine?.slot.fresh && mine.slot.v === 1) { text = ""; v = 1; }
      else if (cached && (!mine || mine.slot.v === cached.version)) { text = cached.text; v = cached.version; }
      else { release(client); throw e; }
      d = cached ?? null;
    }
    const s = new Session(id, client, text, v, ext);
    s.created = !(mine?.slot.fresh && !d);
    if (d) { s.take(d); s.snapshot(); }
    if (mine) {
      for (const c of mine.slot.c) { try { s.apply({ changes: ChangeSet.fromJSON(c) }); } catch (e) { console.error("could not re-apply a saved change", e); break; } }
      if (d && d.version > v) await s.pull(true).catch(() => {});
    }
    if (!headless) s.live(true); else s.up = !!d;
    s.schedule(0);
    return s;
  }

  private take(d: Doc) {
    this.info.set({ role: d.role, files: d.files ?? [], collection: d.collection_id, shelf: d.collection_name ?? null, parent: d.parent_id, deleted: !!d.deleted_at, created: d.created_at });
    if (this.state.doc.length || d.version > 0) this.status.set("saved");
  }
  private live(now: boolean) {
    const start = () => {
      this.closers.push(listen(`/docs/${this.id}/events?client=${this.client}`, (k, d) => this.event(k, d), (up) => {
        this.up = up;
        if (up) { this.retry = 800; this.pull().catch(() => {}); this.schedule(0); this.reload(); } else if (this.status.get() !== "blocked") this.status.set("offline");
      }));
    };
    if (now) start(); else this.startLive = start;
    const leave = () => this.leaving();
    addEventListener("pagehide", leave); addEventListener("visibilitychange", leave);
    this.closers.push(() => { removeEventListener("pagehide", leave); removeEventListener("visibilitychange", leave); });
    this.reloadFeedback(0);
  }
  private startLive: (() => void) | null = null;

  get role() { return this.info.get().role; }
  get canEdit() { return (this.role === "edit" || this.role === "owner") && this.status.get() !== "blocked" && !this.info.get().deleted; }
  get canComment() { return this.role !== "view" && this.status.get() !== "blocked"; }
  get text() { return this.state.doc.toString(); }
  get pending() { return sendableUpdates(this.state).length; }

  apply(spec: TransactionSpec) { if (this.view) this.view.dispatch(spec); else { const tr = this.state.update(spec); this.state = tr.state; if (tr.docChanged) this.changed(true); } }
  // Called by the editor after every transaction.
  moved(state: EditorState, docChanged: boolean) { this.state = state; if (docChanged) this.changed(false); }

  private changed(quiet: boolean) {
    this.refresh();
    this.store();
    if (!this.pending) return;
    this.snapshot(0);
    if (this.status.get() !== "blocked") this.status.set(this.up || !this.created ? "saving" : "offline");
    if (!quiet) this.schedule(this.created ? 220 : 0);
  }
  private refresh() {
    this.title.set(titleOf(this.state.doc));
    clearTimeout(this.wTimer);
    const count = () => this.words.set((this.text.match(/\S+/g) ?? []).length);
    if (this.state.doc.length < 4000) count(); else this.wTimer = setTimeout(count, 400);
  }
  private store() {
    const put = () => {
      const c = sendableUpdates(this.state).map((u) => u.changes.toJSON()), k = slotKey(this.id, this.client);
      if (!c.length) { localStorage.removeItem(k); return; }
      try { localStorage.setItem(k, JSON.stringify({ v: getSyncedVersion(this.state), c, fresh: !this.created || undefined, t: Date.now() } satisfies Slot)); }
      catch { say("This browser is out of space, so unsent words are only in this tab. Keep it open.", undefined, true); }
    };
    clearTimeout(this.saveTimer);
    if (this.pending < 400) put(); else this.saveTimer = setTimeout(put, 400);
  }
  // The last text the server confirmed, kept so the document opens without a connection.
  private snapshot(ms = 600) {
    clearTimeout(this.snapTimer);
    const put = () => {
      if (!this.created || this.snapped === this.base.version) return;
      const i = this.info.get(); this.snapped = this.base.version;
      kvSet("doc:" + this.id, { id: this.id, title: this.title.get(), text: this.base.doc.toString(), version: this.base.version, role: i.role, files: i.files, collection_id: i.collection, collection_name: i.shelf, parent_id: i.parent, created_at: i.created, updated_at: new Date().toISOString(), deleted_at: null });
    };
    if (ms) this.snapTimer = setTimeout(put, ms); else put();
  }

  schedule(ms: number) { clearTimeout(this.timer); this.timer = setTimeout(() => this.push(), ms); }
  async push(): Promise<void> {
    if (this.busy) { this.again = true; return; }
    if (this.status.get() === "blocked") return;
    this.busy = true;
    try {
      while (this.pending) {
        if (!this.created) {
          await api.post("/docs", { id: this.id, text: "" });
          this.created = true; this.store();
          this.startLive?.(); this.startLive = null;
          onCreate(this.id);
        }
        const at = getSyncedVersion(this.state), send = sendableUpdates(this.state).slice(0, 300);
        try {
          const r = await api.post<{ version: number }>(`/docs/${this.id}/updates`, { version: at, client_id: this.client, updates: send.map((u) => u.changes.toJSON()) });
          if (getSyncedVersion(this.state) === at) this.receive(send.map((u, i) => ({ version: at + i + 1, client_id: this.client, changes: u.changes.toJSON() })));
          void r;
        } catch (e) {
          if (e instanceof Refused && e.code === "version_conflict") { await this.pull(); continue; }
          throw e;
        }
      }
      this.retry = 800;
      if (this.created && this.status.get() !== "blocked") this.status.set("saved");
    } catch (e) {
      if (offline(e) || (e as Refused).status === 429 || (e as Refused).status >= 500) {
        this.status.set("offline");
        this.schedule(this.retry); this.retry = Math.min(this.retry * 2, 20000);
      } else if ([401, 403, 404].includes((e as Refused).status)) this.block();
      else { this.status.set("failed"); say((e as Error).message, undefined, true); }
    } finally {
      this.busy = false;
      if (this.again) { this.again = false; this.schedule(0); }
    }
  }
  async flush() { clearTimeout(this.timer); for (let i = 0; i < 50 && (this.pending || this.busy); i++) { await this.push(); if (this.pending || this.busy) await new Promise((r) => setTimeout(r, 60)); if (this.status.get() === "offline" || this.status.get() === "blocked") break; } return !this.pending; }

  async pull(recovering = false) {
    if (!this.created) return;
    const since = getSyncedVersion(this.state);
    if (recovering) this.apart = true;
    const r = await api.get<{ version: number; updates: Update[] }>(`/docs/${this.id}/updates?since=${since}`);
    this.receive(r.updates);
  }
  private apart = false;
  private accepted: { version: number; back: ChangeSet } | null = null;
  // Take back a suggestion that was just accepted, keeping anything written since.
  unaccept(version: number) {
    const a = this.accepted;
    if (!a || a.version !== version) return false;
    let back = a.back;
    for (const l of this.log) if (l.version > version) back = back.map(l.changes, true);
    for (const u of sendableUpdates(this.state)) back = back.map(u.changes, true);
    this.accepted = null;
    this.apply({ changes: back, userEvent: "undo" });
    return true;
  }
  private receive(list: (Pick<Update, "version" | "client_id" | "changes" | "files"> & { kind?: string; author?: Actor })[]) {
    const at = getSyncedVersion(this.state);
    list = list.filter((u) => u.version > at);
    if (!list.length) return;
    if (list[0].version !== at + 1) { this.pull().catch(() => {}); return; }
    // Words written while disconnected are about to be combined with someone else's. Say so, and show where.
    const theirs = list.filter((u) => u.client_id !== this.client && textChanged(u));
    if (theirs.length && this.pending && (this.apart || this.status.get() === "offline")) this.merged.set({ from: this.merged.get()?.from ?? at, names: [...new Set([...(this.merged.get()?.names ?? []), ...theirs.map((u) => u.author?.name ?? "someone")])] });
    this.apart = false;
    const ups = list.map((u) => ({ changes: ChangeSet.fromJSON(u.changes), clientID: u.client_id || "server" }));
    ups.forEach((u, i) => this.log.push({ version: list[i].version, changes: u.changes }));
    if (this.log.length > 3000) this.log.splice(0, 1000);
    if (ups.length === 1 && list[0].kind === "accept" && !this.pending) this.accepted = { version: list[0].version, back: ups[0].changes.invert(this.state.doc) };
    this.base = { doc: ups.reduce((d, u) => u.changes.apply(d), this.base.doc), version: at + ups.length };
    const tr = receiveUpdates(this.state, ups);
    if (this.view) this.view.dispatch(tr); else { this.state = tr.state; if (tr.docChanged) this.refresh(); }
    this.version.set(getSyncedVersion(this.state));
    this.store(); this.snapshot(document.visibilityState === "hidden" ? 0 : 600);
    if (list.some((u) => u.files)) this.reload();
  }
  private event(kind: string, d: any) {
    if (kind === "hello") { if (d.version > getSyncedVersion(this.state)) this.pull().catch(() => {}); this.peers.set(d.peers.filter((p: Peer) => p.id !== this.client)); }
    else if (kind === "update") this.receive(d.updates);
    else if (kind === "feedback") this.reloadFeedback(d.version ? 500 : 60);
    else if (kind === "presence") this.peers.set(d.peers.filter((p: Peer) => p.id !== this.client));
    else if (kind === "revoked" || kind === "gone") this.block();
  }
  private block() { if (this.closed) return; this.status.set("blocked"); this.peers.set([]); }
  async reload() {
    if (!this.created) return;
    try {
      const d = await api.get<Doc>("/docs/" + this.id);
      const was = this.info.get();
      this.info.set({ role: d.role, files: d.files, collection: d.collection_id, shelf: d.collection_name ?? null, parent: d.parent_id, deleted: !!d.deleted_at, created: d.created_at });
      if (JSON.stringify(was.files) !== JSON.stringify(d.files)) this.filesAt.set(this.filesAt.get() + 1);
    } catch {}
  }

  reloadFeedback(ms = 0) {
    clearTimeout(this.fbTimer);
    this.fbTimer = setTimeout(async () => {
      if (!this.created || !this.canComment) return;
      try {
        const f = await api.get<Feedback>(`/docs/${this.id}/feedback`);
        if (f.version > getSyncedVersion(this.state)) await this.pull();
        this.feedback.set(f);
      } catch {}
    }, ms);
  }
  // Positions from the server describe one version. Carry them to what is on screen now.
  place(pos: number, version: number, side: -1 | 1): number | null {
    const at = getSyncedVersion(this.state);
    if (version > at) return null;
    if (version < at && (!this.log.length || this.log[0].version > version + 1)) return null;
    for (const l of this.log) if (l.version > version) pos = l.changes.mapPos(pos, side);
    for (const u of sendableUpdates(this.state)) pos = u.changes.mapPos(pos, side);
    return pos;
  }

  private lastSent = "";
  presence(anchor: number, head: number) {
    if (!this.created || !this.up || this.closed) return;
    const s = anchor + ":" + head;
    if (s === this.lastSent) return;
    this.lastSent = s;
    api.post(`/docs/${this.id}/presence`, { client_id: this.client, anchor, head }).catch(() => {});
  }
  private leaving() {
    if (document.visibilityState !== "hidden" && !this.closed) return;
    this.snapshot(0);
    const send = sendableUpdates(this.state);
    if (!send.length || !this.created || this.busy || this.status.get() === "blocked") return;
    const body = JSON.stringify({ version: getSyncedVersion(this.state), client_id: this.client, updates: send.map((u) => u.changes.toJSON()) });
    if (body.length < 60000) fetch(`/api/v1/docs/${this.id}/updates`, { method: "POST", headers: headers({ "Content-Type": "application/json" }), body, keepalive: true, credentials: "same-origin" }).catch(() => {});
  }
  async close() {
    if (this.closed) return;
    this.closed = true;
    this.view = null;
    this.closers.forEach((f) => f());
    clearTimeout(this.fbTimer);
    if (this.created || this.pending) await this.flush().catch(() => {});
    this.snapshot(0);
    release(this.client);
  }
}
const textChanged = (u: { changes: any }) => u.changes.length !== 1 || typeof u.changes[0] !== "number";

let onCreate: (id: string) => void = () => {};
export const whenCreated = (f: (id: string) => void) => { onCreate = f; };

// Send anything an earlier, closed tab could not.
export async function sweep(except: string) {
  const todo = [...new Set(slots().map((s) => s.doc))].filter((d) => d !== except);
  let sent = 0;
  for (const id of todo) {
    try { const s = await Session.open(id, [], true); if (s.pending && await s.flush()) sent++; await s.close(); } catch (e) { if (offline(e)) return sent; }
  }
  return sent;
}
export const unsentElsewhere = (doc: string) => slots().some((s) => s.doc === doc);
export type { StateEffect };
