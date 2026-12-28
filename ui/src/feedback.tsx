import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { api, ago, Cell, complain, copy, cx, go as navigate, guestName, ink, keys, link, newId, plural, Refused, say, use, type Feedback, type Note, type Proposal, type Review, type Thread } from "./lib";
import { agents, type Agent } from "./agents";
import { Attach, Attached, Chosen, Holding, post, Tally, useFiles, type Pending } from "./attachments";
import type { Session } from "./session";
import { difference, isOpen, marksFor, marksField, setActive, setMarks, type Mark } from "./editor";
import { EditorView } from "@codemirror/view";
import { Dialog, Grow, Icon, IconButton, Menu, Who, roomy, type Item } from "./ui";
import { look } from "./history";
import { plain, Rich } from "./words";

export type Draft = { kind: "comment" | "suggest" | "document"; quote: string };
export type Entry = { id: string; pos: number | null; open: boolean; t?: Thread; p?: Proposal; review?: Review };

// What the reader is looking at in the feedback, shared by the page, the cards and the keyboard.
export class Desk {
  readonly active = new Cell<string | null>(null);
  readonly draft = new Cell<Draft | null>(null);
  readonly hidden = new Cell(localStorage.getItem("x:quiet") === "1");
  readonly tick = new Cell(0);
  readonly replying = new Cell<string | null>(null);
  view: EditorView | null = null;
  constructor(readonly s: Session) { this.hidden.sub(() => { localStorage.setItem("x:quiet", this.hidden.get() ? "1" : "0"); this.paint(); }); }

  entries(f = this.s.feedback.get()): Entry[] {
    if (!f) return [];
    const at = (n: number | null | undefined) => (n == null ? null : this.s.place(n, f.version, 1)), text = this.s.text, rv = (id: string | null) => f.reviews.find((r) => r.id === id);
    const l: Entry[] = [
      ...f.threads.filter((t) => t.kind !== "proposal").map((t) => ({ id: t.id, t, pos: at(t.anchor?.from), open: isOpen(f, t), review: rv(t.review_id) })),
      ...f.proposals.map((p) => {
        let pos = at(p.edits.find((e) => e.anchor?.from != null)?.anchor.from);
        if (pos == null && p.files.length) { const i = text.indexOf("](" + p.files[0].path); if (i >= 0) pos = i; }
        return { id: p.id, p, pos, open: isOpen(f, p), review: rv(p.review_id) };
      }),
    ];
    return l.sort((a, b) => (a.pos ?? -1) - (b.pos ?? -1) || +new Date((a.t ?? a.p)!.created_at) - +new Date((b.t ?? b.p)!.created_at));
  }
  paint() {
    const f = this.s.feedback.get(), v = this.view; if (!v) return;
    const list: Mark[] = f && !this.hidden.get() ? marksFor(this.s, f, this.active.get()) : [], d = v.state.field(marksField).list.find((m) => m.id === "draft");
    if (d && this.draft.get()) list.push(d);
    v.dispatch({ effects: setMarks.of(list) }); this.tick.set(this.tick.get() + 1);
  }
  pick(id: string | null, o: { scroll?: boolean; focus?: boolean } = {}) {
    if (id && this.hidden.get()) this.hidden.set(false);
    this.active.set(id);
    if (id !== this.replying.get()) this.replying.set(null);
    const e = id ? this.entries().find((x) => x.id === id) : null, v = this.view;
    this.paint();
    v?.dispatch({ effects: [setActive.of(id), ...(o.scroll && e?.pos != null ? [EditorView.scrollIntoView(e.pos, { y: "center" })] : [])] });
    this.tick.set(this.tick.get() + 1);
    if (o.focus) v?.contentDOM.blur(); // keys belong to the feedback from here on
    if (o.focus && id) requestAnimationFrame(() => document.getElementById("fb-" + id)?.focus({ preventScroll: e?.pos != null }));
  }
  step(by: 1 | -1) {
    const l = this.entries().filter((e) => e.open);
    if (!l.length) { say("No open feedback."); return true; }
    let i = l.findIndex((e) => e.id === this.active.get());
    if (i < 0) { const c = this.view?.state.selection.main.head ?? 0; i = by > 0 ? l.findIndex((e) => (e.pos ?? -1) >= c) - 1 : l.filter((e) => (e.pos ?? -1) < c).length; if (i < -1) i = l.length - 1; }
    this.pick(l[(i + by + l.length) % l.length].id, { scroll: true, focus: true });
    return true;
  }
  compose(kind: Draft["kind"]) {
    const v = this.view; if (!v || !this.s.canComment) return false;
    const r = v.state.selection.main;
    if (kind !== "document" && r.empty) { if (kind === "suggest") return false; kind = "document"; }
    this.pick(null);
    if (this.hidden.get()) this.hidden.set(false);
    this.draft.set({ kind, quote: kind === "document" ? "" : v.state.sliceDoc(r.from, r.to) });
    const list = v.state.field(marksField).list.filter((m) => m.id !== "draft");
    v.dispatch({ effects: setMarks.of(kind === "document" ? list : [...list, { id: "draft", from: r.from, to: r.to, color: "var(--accent)", kind: "note" }]) });
    this.tick.set(this.tick.get() + 1);
    return true;
  }
  drop() { this.draft.set(null); this.paint(); this.view?.focus(); }

  // --- acting on feedback ---
  async send(d: Draft, body: string, wording: string, key: string, files: Pending[], progress: (part: number) => void) {
    const s = this.s;
    if (!await s.flush()) { say("This will be possible once your words are saved.", undefined, true); return false; }
    const m = this.view!.state.field(marksField).list.find((x) => x.id === "draft"), at = m ? { from: m.from, to: m.to, quote: this.view!.state.sliceDoc(m.from, m.to) } : null, base_version = s.version.get();
    if (d.kind !== "document" && (!at || at.from === at.to)) { say("That passage is no longer there. Select it again.", undefined, true); return false; }
    try {
      if (d.kind === "suggest") await api.post(`/docs/${s.id}/reviews`, { base_version, summary: "", proposals: [{ summary: body, edits: [{ ...at, replace: wording }] }] }, { key });
      else await post(`/docs/${s.id}/threads`, { body, base_version, kind: d.kind === "document" ? "document" : undefined, ...(at ?? {}) }, files, key, progress);
      this.draft.set(null); s.reloadFeedback();
      return true;
    } catch (e) { complain(e); return false; }
  }
  private async act(f: () => Promise<any>, next?: string) {
    try { const r = await f(); const l = this.entries().filter((e) => e.open), i = l.findIndex((e) => e.id === next); this.s.reloadFeedback(); if (next && this.active.get() === next) { const n = l[i + 1] ?? l[i - 1]; if (document.activeElement?.closest(".card") && n) this.pick(n.id, { scroll: true, focus: true }); else this.pick(null); } return r; }
    catch (e) { complain(e); this.s.reloadFeedback(); return null; }
  }
  reply(id: string, body: string, key: string, after: string, files: Pending[], progress: (part: number) => void) { return this.act(() => post(`/docs/${this.s.id}/threads/${id}/replies`, { body, after }, files, key, progress)); }
  resolve(t: Thread) { return this.act(() => api.post(`/docs/${this.s.id}/threads/${t.id}/${t.resolved ? "reopen" : "resolve"}`), t.resolved ? undefined : t.id); }
  ignore(r: Review) {
    return this.act(() => api.post(`/docs/${this.s.id}/reviews/${r.id}/${r.ignored ? "unignore" : "ignore"}`)).then((ok) => { if (ok && !r.ignored) { this.pick(null); say(`Ignored ${r.author.name}'s review. Your text is unchanged.`, { label: "Undo", run: () => this.ignore({ ...r, ignored: true }) }); } });
  }
  async decide(p: Proposal, decision: "accept" | "reject" | "reopen", resolution?: string[]) {
    const s = this.s;
    if (decision === "accept" && !await s.flush()) { say("Accept this once your own words are saved.", undefined, true); return; }
    const expected_version = resolution ? s.version.get() : undefined;
    const r = await this.act(() => api.post(`/docs/${s.id}/proposals/${p.id}/decision`, { decision, resolution, expected_version }).catch((e) => {
      if (e instanceof Refused && e.code === "version_conflict") throw new Error("The draft changed while you were deciding. Check the wording and try again.");
      throw e;
    }), decision === "reopen" ? undefined : p.id);
    if (!r) return;
    if (decision === "accept") {
      await s.pull().catch(() => {});
      say(`Accepted ${p.author.name}'s change.`, p.files.length ? undefined : { label: "Undo", run: () => { if (!s.unaccept(r.version)) say("Too much has changed to take this back automatically. Use History to restore the earlier version."); } });
    } else if (decision === "reject") say("Rejected. The text is unchanged.", { label: "Undo", run: () => this.decide(p, "reopen") });
  }
  key(e: KeyboardEvent): boolean {
    const id = this.active.get(); if (!id || e.metaKey || e.ctrlKey || e.altKey) return false;
    const x = this.entries().find((y) => y.id === id); if (!x) return false;
    switch (e.key.toLowerCase()) {
      case "j": case "arrowdown": return this.step(1);
      case "k": case "arrowup": return this.step(-1);
      case "a": if (x.p && x.p.status === "pending" && this.s.canEdit) { if (x.p.state === "clean") this.decide(x.p, "accept"); else document.querySelector<HTMLElement>(`#fb-${CSS.escape(id)} textarea`)?.focus(); } return !!x.p;
      case "x": if (x.p && x.p.status === "pending" && this.s.canEdit) this.decide(x.p, "reject"); return !!x.p;
      case "e": if (x.t) this.resolve(x.t); return !!x.t;
      case "r": this.replying.set(id); return true;
      case "i": if (x.review && this.s.canEdit) this.ignore(x.review); return true;
      case "escape": this.pick(null); this.view?.focus(); return true;
    }
    return false;
  }
}

// --- words ---
export const Diff = ({ a, b }: { a: string; b: string }) => <div class="diff">{difference(a, b).map((x) => x.op === "-" ? <del>{x.text}</del> : x.op === "+" ? <ins>{x.text}</ins> : x.text)}</div>;
const clip = (s: string, n = 160) => (s.length > n ? s.slice(0, n).trimEnd() + "…" : s);

const Name = () => { const n = use(guestName), [was] = useState(!n); return link && was ? <input class="guest" value={n} placeholder="Your name" aria-label="Your name" maxLength={60} onInput={(e) => guestName.set(e.currentTarget.value)} /> : null; };

export function Mention({insert}:{insert:(v:string)=>void}){
  const [items,set]=useState<Agent[]|null>(null);
  if(!items)return <button type="button" class="ln mention" onClick={()=>agents().then(xs=>set(xs.filter(a=>!a.disabled)),complain)}>Mention an agent</button>;
  if(!items.length)return <p class="note">Create an agent profile in Settings to use mentions.</p>
  return <select class="mention" aria-label="Mention a profile or session" name="mention" onChange={e=>{if(e.currentTarget.value){insert(e.currentTarget.value);set(null)}}}>
    <option value="">Mention a profile or session</option>
    {items.map(a=><optgroup key={a.id} label={a.name}><option value={"@"+a.handle}>@{a.handle}</option>{a.sessions.filter(r=>r.active).map(r=><option key={r.id} value={"@"+a.handle+"/"+r.id}>{r.name} · {r.id.slice(-6)}</option>)}</optgroup>)}
  </select>
}
function Compose({ desk }: { desk: Desk }) {
  const d = use(desk.draft)!, [body, set] = useState(""), [words, setWords] = useState(d.quote), [busy, setBusy] = useState(false), [key, setKey] = useState(newId()), files = useFiles("x:c:" + desk.s.id), [part, setPart] = useState(0), suggest = d.kind === "suggest";
  useEffect(() => setKey(newId()), [files.list]);
  const can = suggest ? words !== d.quote : !!body.trim() || files.list.length > 0;
  const go = async () => { if (!can || busy) return; setPart(0); setBusy(true); if (await desk.send(d, body.trim(), words, key, suggest ? [] : files.list, setPart)) files.clear(); setBusy(false); };
  useEffect(() => files.clear, []);
  const box = <div class="card on draft" id="fb-draft" data-id="draft" style={{ "--ink": "var(--accent)" } as any}>
    <h3>{d.kind === "suggest" ? "Suggest a change" : d.kind === "document" ? "Comment on the whole document" : "Comment"}</h3>
    {d.kind === "suggest" && <><Grow label="Suggested wording" value={words} onInput={setWords} onSend={go} onEscape={() => desk.drop()} focus />{words !== d.quote && <Diff a={d.quote} b={words} />}</>}
    <Grow label={d.kind === "suggest" ? "Why" : "Your comment"} placeholder={d.kind === "suggest" ? "Why? (optional)" : "What do you think?"} value={body} onInput={set} onSend={go} onEscape={() => desk.drop()} focus={!suggest} />
    {!suggest && <Chosen files={files} busy={busy} part={part} />}
    <Name />{desk.s.role==="owner"&&<Mention insert={x=>set((body?body+" ":"")+x+" ")}/>}
    <div class="acts"><button type="button" class="btn main" disabled={!can || busy} onClick={go}>{d.kind === "suggest" ? "Suggest" : "Comment"}</button>{!suggest && <Attach files={files} busy={busy} />}<button type="button" class="btn plain" disabled={busy} onClick={() => desk.drop()}>Cancel</button><kbd>{keys("Mod-Enter")}</kbd></div>
  </div>;
  return suggest ? box : <Holding files={files} busy={busy}>{box}</Holding>;
}

function Reply({ desk, id }: { desk: Desk; id: string }) {
  const open = use(desk.replying) === id, slot = "x:r:" + id, [v, setV] = useState(sessionStorage.getItem(slot) ?? ""), [key, setKey] = useState(newId()), [busy, setBusy] = useState(false), files = useFiles(slot), [part, setPart] = useState(0), begun = !!v || files.list.length > 0, ready = !!v.trim() || files.list.length > 0;
  useEffect(() => setKey(newId()), [files.list]);
  const set = (x: string) => { setV(x); x ? sessionStorage.setItem(slot, x) : sessionStorage.removeItem(slot); };
  const latest=use(desk.s.feedback)?.threads.find(t=>t.id===id)?.comments.at(-1)?.id||id;
  const [base,setBase]=useState(sessionStorage.getItem(slot+":after")||latest);
  useEffect(()=>{if(!begun){setBase(latest);sessionStorage.removeItem(slot+":after")}else sessionStorage.setItem(slot+":after",base)},[latest,base,begun]);
  const changed=begun&&base!==latest;
  if (!open && !begun) return null;
  const go = async () => { if (!ready || busy || changed) return; setPart(0); setBusy(true); if (await desk.reply(id, v.trim(), key, base, files.list, setPart)) { set(""); files.clear(); setKey(newId()); desk.replying.set(null); } setBusy(false); };
  return <Holding class="reply" files={files} busy={busy}><Grow label="Reply" placeholder="Reply" value={v} onInput={set} onSend={go} onEscape={() => { desk.replying.set(null); document.getElementById("fb-" + id)?.focus(); }} focus={open} />
    <Chosen files={files} busy={busy} part={part} /><Name />
    {desk.s.role==="owner"&&<Mention insert={x=>set((v?v+" ":"")+x+" ")}/>}
    {changed&&<p class="note" role="status">A newer reply arrived. Your draft is still here. <button type="button" class="ln" onClick={()=>{setBase(latest);setKey(newId())}}>I’ve read the update</button></p>}
    <div class="acts"><button type="button" class="btn main" disabled={!ready || busy || changed} onClick={go}>Reply</button><Attach files={files} busy={busy} /><button type="button" class="btn plain" disabled={busy} onClick={() => { set(""); files.clear(); desk.replying.set(null); }}>Cancel</button><kbd>{keys("Mod-Enter")}</kbd></div></Holding>;
}

function Reconcile({ desk, p }: { desk: Desk; p: Proposal }) {
  const f = use(desk.s.feedback)!; use(desk.s.version);
  const now = p.edits.map((e) => { const a = e.anchor.from == null ? null : desk.s.place(e.anchor.from, f.version, 1), b = e.anchor.to == null ? null : desk.s.place(e.anchor.to, f.version, -1); return a == null || b == null ? "" : desk.s.state.sliceDoc(a, b); });
  const [final, set] = useState(p.edits.map((e) => e.after));
  return <div class="recon">
    <p class="note">You changed this passage after {p.author.name} read it. Choose the final wording.</p>
    {p.edits.map((e, i) => <div key={i}><dl>{e.before !== now[i] && <><dt>They read</dt><dd>{clip(e.before, 400)}</dd></>}<dt>It says now</dt><dd>{now[i] || "(nothing)"}</dd><dt>They suggest</dt><dd>{e.after || "(delete it)"}</dd></dl>
      <Grow label="Final wording" value={final[i]} onInput={(v) => set(final.map((x, j) => (j === i ? v : x)))} /></div>)}
    <div class="acts"><button type="button" class="btn main" onClick={() => desk.decide(p, "accept", final)}>Use this wording</button><button type="button" class="btn plain" onClick={() => desk.decide(p, "reject")}>Keep mine</button></div>
  </div>;
}

const Said = ({ desk, c, full, n }: { desk: Desk; c: Note; full: boolean; n: number }) => <>{c.body && <Rich text={c.body} most={full ? undefined : n} />}{full ? <Attached at={"/docs/" + desk.s.id} list={c.attachments} /> : <Tally list={c.attachments} />}</>;

const doing = { add: "Adds ", modify: "Changes ", delete: "Removes " };
function Body({ desk, e, full }: { desk: Desk; e: Entry; full: boolean }) {
  const s = desk.s, f = use(s.feedback)!;
  if (e.p) {
    const p = e.p, talk = f.threads.find((t) => t.id === p.id && t.kind === "proposal"), other = p.overlaps.map((o) => f.proposals.find((x) => x.id === o)).filter((x) => x?.status === "pending"), broken = p.state === "conflict" && p.status === "pending", files = p.files.length > 0;
    return <>
      {p.summary && <Rich text={p.summary} most={full ? undefined : 160} />}
      {p.edits.map((x, i) => (full || i < 2) && <div key={i}>{x.insert || !x.before ? <div class="diff"><ins>{full ? x.after : clip(x.after)}</ins></div> : full ? <Diff a={x.before} b={x.after} /> : <Diff a={clip(x.before, 220)} b={clip(x.after, 220)} />}</div>)}
      {!full && p.edits.length > 2 && <p class="note">and {plural(p.edits.length - 2, "more change")}</p>}
      {p.files.map((x) => <p class="filec" key={x.path}><Icon n="file" size={14} />{full && x.op !== "delete" ? <button type="button" class="ln" onClick={() => look.set({ s, proposal: p, path: x.path })}>{doing[x.op]}<b>{x.path}</b></button> : <span>{doing[x.op]}<b>{x.path}</b></span>}{x.stale && " (changed since)"}</p>)}
      {full && files && <button type="button" class="btn" onClick={() => look.set({ s, proposal: p })}>Try it before deciding</button>}
      {full && p.status === "pending" && other.length > 0 && <p class="note">{other.map((o) => o!.author.name).join(" and ")} also suggested a change here. <button type="button" class="ln" onClick={() => desk.pick(other[0]!.id, { scroll: true, focus: true })}>See it</button></p>}
      {full && p.state === "stale" && p.status === "pending" && s.canEdit && <Reconcile desk={desk} p={p} />}
      {!full && p.state === "stale" && p.status === "pending" && <p class="note">The passage changed since.</p>}
      {broken && <p class="note">{p.files.some((x) => x.stale) ? "This file changed after the suggestion was made, so accepting it would undo that work." : p.edits.some((x) => x.anchor.status === "ambiguous") ? "The passage now appears in more than one place, so this can't be applied safely." : "The passage this changes is no longer in the draft."}{full && p.edits.length > 0 && <> <button type="button" class="ln" onClick={() => copy(p.edits.map((x) => x.after).join("\n\n")).then(() => say("Copied the suggested words."))}>Copy the suggested words</button></>}</p>}
      {p.status !== "pending" && <p class="note">{p.status === "accepted" ? "Accepted" : "Rejected"}{p.decided_by && " by " + p.decided_by.name}{p.applied_version != null && `, version ${p.applied_version}`}</p>}
      {talk && (full ? talk.comments : talk.comments.slice(-1)).map((c) => <div class="turn" key={c.id}><p class="by"><Who a={c.author} /><time title={new Date(c.created_at).toLocaleString()}>{ago(c.created_at, true)}</time></p><Said desk={desk} c={c} full={full} n={160} /></div>)}
    </>;
  }
  const t = e.t!, a = t.anchor;
  const status = a && { edited: "The passage was edited since.", moved: "This passage moved. The comment moved with it.", ambiguous: `The same words now appear in ${a.candidates ?? "several"} places, so this isn't attached to any of them.`, detached: "This passage is no longer in the draft.", attached: "" }[a.status];
  return <>
    {a && (status || !full && e.pos == null) && (a.status !== "attached") && (full || e.pos == null) && <><blockquote class="quote">{clip(a.quote, full ? 600 : 120)}</blockquote>{status && <p class="note">{status}</p>}</>}
    {(full ? t.comments : t.comments.slice(0, 1)).map((c, i) => <div class={i ? "turn" : ""} key={c.id}>{i > 0 && <p class="by"><Who a={c.author} /><time title={new Date(c.created_at).toLocaleString()}>{ago(c.created_at, true)}</time></p>}<Said desk={desk} c={c} full={full} n={220} /></div>)}
    {!full && t.comments.length > 1 && <p class="note">{plural(t.comments.length - 1, "reply", "replies")}</p>}
    {t.resolved && <p class="note">Resolved{t.resolved_by && " by " + t.resolved_by.name}</p>}
  </>;
}

export function Card({ desk, e, full, flow }: { desk: Desk; e: Entry; full: boolean; flow?: boolean }) {
  const s = desk.s, x = (e.p ?? e.t)!, id = e.id, rep = use(desk.replying) === id;
  use(s.status);
  const kind = e.p ? "suggests" : e.t!.kind === "question" ? "asks" : "", more: Item[] = [];
  if (e.review && e.review.base_version && x.base_version !== s.version.get()) more.push({ label: "See the version they read", run: () => look.set({ s, version: x.base_version, by: x.author.name }) });
  if (e.review && s.canEdit) more.push({ label: e.review.ignored ? "Stop ignoring this review" : "Ignore the whole review", hint: "I", run: () => desk.ignore(e.review!) });
  if (!e.p && e.t!.anchor && e.pos == null) more.push({ label: "Copy the original passage", run: () => copy(e.t!.anchor!.quote) });
  return <article class={cx("card", full && "on", !e.open && "done")} id={(flow ? "ls-" : "fb-") + id} data-id={id} tabIndex={full ? -1 : 0} style={{ "--ink": ink(x.author) } as any} aria-label={`${x.author.name} ${kind || "comments"}`}
    onClick={() => !full && desk.pick(id, { scroll: flow })} onKeyDown={(ev) => { if (ev.target === ev.currentTarget && !full && (ev.key === "Enter" || ev.key === " ")) { ev.preventDefault(); desk.pick(id, { focus: true, scroll: true }); } }}>
    <p class="by"><Who a={x.author} />{kind && <span class="kind">{kind}</span>}<time title={new Date(x.created_at).toLocaleString()}>{ago(x.created_at, true)}</time>{full && s.role === "owner" && <IconButton icon="assign" label="Assign work" onClick={async () => {
      if (await s.flush()) navigate("/orders/new?doc=" + s.id + "&thread=" + id);
      else say("Save this draft before assigning work.");
    }} />}{full && more.length > 0 && <Menu label="More" items={() => more} />}</p>
    <Body desk={desk} e={e} full={full} />
    {full && <>
      <Reply desk={desk} id={id} />
      {!rep && s.canComment && <div class="acts">
        {e.p?.status === "pending" && s.canEdit && e.p.state !== "stale" && <>{e.p.state === "clean" && <button type="button" class="btn main" onClick={() => desk.decide(e.p!, "accept")} data-tip="A">Accept</button>}<button type="button" class="btn" onClick={() => desk.decide(e.p!, "reject")} data-tip="X">Reject</button></>}
        {e.p?.status === "rejected" && s.canEdit && <button type="button" class="btn" onClick={() => desk.decide(e.p!, "reopen")}>Reopen</button>}
        <button type="button" class="btn plain" onClick={() => desk.replying.set(id)} data-tip="R">Reply</button>
        {e.t && <button type="button" class="btn plain" onClick={() => desk.resolve(e.t!)} data-tip="E">{e.t.resolved ? "Reopen" : "Resolve"}</button>}
      </div>}
    </>}
  </article>;
}

function ReviewHead({ desk, r, n }: { desk: Desk; r: Review; n: number }) {
  const s = desk.s, [all, set] = useState(false), long = useMemo(() => plain(r.summary).length > 280, [r.summary]);
  return <div id={"review-"+r.id} class={cx("review", r.ignored && "ignored")} style={{ "--ink": ink(r.author) } as any}>
    <p class="by"><Who a={r.author} /><time title={new Date(r.created_at).toLocaleString()}>{ago(r.created_at, true)}</time></p>
    {r.summary && <Rich text={r.summary} most={all || !long ? undefined : 260} />}{long && <button type="button" class="ln" onClick={() => set(!all)}>{all ? "Show less" : "Show all"}</button>}
    <p class="meta">{r.ignored ? "Ignored" : n ? plural(n, "open item") : "Nothing left open"}
      {r.base_version !== s.version.get() && <button type="button" class="ln" onClick={() => look.set({ s, version: r.base_version, by: r.author.name })}>What they read</button>}
      {s.canEdit && <button type="button" class="ln" onClick={() => desk.ignore(r)}>{r.ignored ? "Stop ignoring" : "Ignore review"}</button>}</p>
  </div>;
}

// Cards beside the text, each level with the words it is about.
export function Margin({ desk }: { desk: Desk }) {
  const f = use(desk.s.feedback), active = use(desk.active), draft = use(desk.draft), hidden = use(desk.hidden), box = useRef<HTMLDivElement>(null); use(desk.s.title);
  const l = f && !hidden ? desk.entries(f).filter((e) => e.open || e.id === active) : [], heads = f && !hidden ? f.reviews.filter((r) => !r.ignored && r.summary && l.some((e) => e.review?.id === r.id)) : [];
  const loose = l.filter((e) => e.pos == null), at = l.filter((e) => e.pos != null);
  useLayoutEffect(() => {
    const el = box.current; if (!el) return;
    let raf = 0, watched: Element | null = null;
    const soon = () => { cancelAnimationFrame(raf); raf = requestAnimationFrame(lay); }, ro = new ResizeObserver(soon);
    const lay = () => {
      const v = desk.view; if (!v || !el.isConnected) return; // coming back to a document, the cards are here before the editor
      if (watched !== v.dom) ro.observe(watched = v.dom);
      const top0 = el.getBoundingClientRect().top, dm = v.state.field(marksField).list.find((m) => m.id === "draft"), pos = new Map(desk.entries().map((e) => [e.id, e.pos]));
      const y = (p: number) => { const c = p >= v.viewport.from && p <= v.viewport.to ? v.coordsAtPos(Math.min(p, v.state.doc.length)) : null; return c ? c.top - top0 : v.lineBlockAt(Math.min(p, v.state.doc.length)).top + v.documentTop - top0; };
      const cards = [...el.querySelectorAll<HTMLElement>(":scope > .at")].map((c) => { const id = c.dataset.for!, p = id === "draft" ? dm?.from ?? v.state.selection.main.head : pos.get(id) ?? 0; return { c, id, y: y(p) - 3, h: c.offsetHeight }; }).sort((a, b) => a.y - b.y);
      const loose = el.querySelector<HTMLElement>(":scope > .loose"), lh = loose ? loose.offsetHeight : 0, on = cards.findIndex((c) => c.id === (desk.draft.get() ? "draft" : desk.active.get()));
      const gap = 10;
      // The chosen card sits level with its words and its neighbours make room, but nothing goes above the page, where nobody could scroll to it.
      if (on >= 0) for (let i = on - 1, floor = cards[on].y; i >= 0; i--) { cards[i].y = Math.min(cards[i].y, floor - cards[i].h - gap); floor = cards[i].y; }
      const after = on >= 0 && lh > 0 && cards[0].y < lh + gap;
      let end = after || !lh ? 0 : lh + gap;
      for (const c of cards) { c.y = Math.max(c.y, end); end = c.y + c.h + gap; }
      if (loose) { loose.style.transform = `translateY(${after ? Math.round(end) : 0}px)`; if (after) end += lh; }
      for (const c of cards) c.c.style.transform = `translateY(${Math.round(c.y)}px)`;
      el.style.minHeight = end + "px";
      el.classList.add("laid");
    };
    lay();
    el.querySelectorAll(":scope > *").forEach((c) => ro.observe(c));
    const off = desk.tick.sub(soon);
    return () => { ro.disconnect(); off(); cancelAnimationFrame(raf); };
  });
  return <aside class="margin" ref={box} aria-label="Feedback">
    {(heads.length > 0 || loose.length > 0) && <div class="loose">{heads.map((r) => <ReviewHead key={r.id} desk={desk} r={r} n={l.filter((e) => e.open && e.review?.id === r.id).length} />)}{loose.map((e) => <Card key={e.id} desk={desk} e={e} full={e.id === active} />)}</div>}
    {at.map((e) => <div class="at" key={e.id} data-for={e.id}><Card desk={desk} e={e} full={e.id === active} /></div>)}
    {draft && <div class="at" key="draft" data-for="draft"><Compose desk={desk} /></div>}
  </aside>;
}

// Without room for a margin, one item at a time sits at the bottom of the screen.
export function Focused({ desk }: { desk: Desk }) {
  const f = use(desk.s.feedback), id = use(desk.active), draft = use(desk.draft);
  if (draft) return <div class="focused"><Compose desk={desk} /></div>;
  const l = desk.entries(f), e = l.find((x) => x.id === id); if (!e) return null;
  const open = l.filter((x) => x.open), i = open.findIndex((x) => x.id === id);
  return <div class="focused" role="dialog" aria-label="Feedback"><div class="nav"><span>{i >= 0 ? `${i + 1} of ${open.length}` : ""}</span><IconButton icon="up" label="Previous" onClick={() => desk.step(-1)} /><IconButton icon="down" label="Next" onClick={() => desk.step(1)} /><IconButton icon="close" label="Close" onClick={() => desk.pick(null)} /></div><Card desk={desk} e={e} full /></div>;
}

// Everything, including what was resolved, decided or ignored.
export function FeedbackPanel({ desk, onClose }: { desk: Desk; onClose: () => void }) {
  const f = use(desk.s.feedback), active = use(desk.active), hidden = use(desk.hidden), draft = use(desk.draft), wide = roomy.use(), [past, setPast] = useState(false); use(desk.s.version);
  const reviewId=new URLSearchParams(location.search).get("feedback");
  useEffect(()=>{if(f&&reviewId&&f.reviews.some(r=>r.id===reviewId)){
    setPast(!!f.reviews.find(r=>r.id===reviewId)?.ignored);
    requestAnimationFrame(()=>document.getElementById("review-"+reviewId)?.scrollIntoView({block:"center"}));
  }},[reviewId,!!f]);
  const l = desk.entries(f), open = l.filter((e) => e.open), shown = past ? l.filter((e) => !e.open) : open;
  const groups = f ? [...f.reviews].reverse().map((r) => ({ r, l: shown.filter((e) => e.review?.id === r.id) })).filter((g) => past ? g.l.length || g.r.ignored : !g.r.ignored && (g.l.length || g.r.summary || g.r.id===reviewId)) : [], rest = shown.filter((e) => !e.review);
  return <section class="panel" aria-label="Feedback"><header><h2>Feedback</h2><IconButton icon="close" label="Close" onClick={onClose} /></header>
    <div class="bar"><div class="seg" role="tablist"><button type="button" role="tab" aria-selected={!past} onClick={() => setPast(false)}>Open {open.length > 0 && open.length}</button><button type="button" role="tab" aria-selected={past} onClick={() => setPast(true)}>Settled</button></div>
      <label class="tick"><input type="checkbox" checked={!hidden} onChange={(e) => desk.hidden.set(!e.currentTarget.checked)} />Show in text</label></div>
    <div class="scroll">
      {wide && draft && <Compose desk={desk} />}
      {groups.map((g) => <div class="group" key={g.r.id}><ReviewHead desk={desk} r={g.r} n={open.filter((e) => e.review?.id === g.r.id).length} />{!(g.r.ignored && past && !g.l.length) && g.l.map((e) => <Card key={e.id} flow desk={desk} e={e} full={wide && e.id === active} />)}</div>)}
      {rest.map((e) => <Card key={e.id} flow desk={desk} e={e} full={wide && e.id === active} />)}
      {!shown.length && !groups.length && <p class="empty">{past ? "Resolved comments and decided suggestions will be listed here." : desk.s.role === "view" ? "This link lets you read, not comment." : "No open feedback. Select a passage to comment, or share a link with a person or an agent."}</p>}
    </div>
    {desk.s.canComment && !draft && <footer><button type="button" class="btn" onClick={() => desk.compose("document")}>Comment on the whole document</button>{open.length > 0 && <span class="hint">Next <kbd>{keys("Mod-Alt-Down")}</kbd></span>}</footer>}
  </section>;
}
export { Dialog };
export type { Feedback };
