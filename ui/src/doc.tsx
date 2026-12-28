import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { Compartment, EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { api, Cell, complain, copy, cx, download, go, guestName, ink, keys, link, me, place, say, use, type Meta } from "./lib";
import { Session, type Merge } from "./session";
import { attach, heading, makeLink, openSearchPanel, redraw, setPeers, theme, wrap, writing } from "./editor";
import { Desk, FeedbackPanel, Focused, Margin } from "./feedback";
import { FilesPanel } from "./files";
import { HistoryPanel, look, LookDialog, Preview } from "./history";
import { Share } from "./share";
import { Crumb, Move } from "./library";
import { allowed, Asking, endLive } from "./live";
import { Dialog, Icon, IconButton, Menu, narrow, roomy, type Item } from "./ui";
import { onSelection, Tools } from "./tools";

export type Panel = "feedback" | "history" | "files" | null;
export type Room = { s: Session; desk: Desk; ro: Compartment; at: () => void };
export const typing = new Cell(false);
const coarse = matchMedia("(pointer: coarse)").matches;

let quiet: any;
const bar = { feedback: (_: Room) => {}, preview: () => {}, library: () => {}, focus: () => {}, panel: (_: Panel) => {}, file: (_: string) => {} };
export const shell = bar;

// Everything that belongs to one open document.
export function prepare(): { ext: any; bind: (s: Session) => Room } {
  let room: Room | null = null; const ro = new Compartment();
  const ext = (s: Session) => [ro.of([]), writing(s, {
    selection: (v) => { if (!room) return; const r = v.state.selection.main; clearTimeout(quiet); quiet = setTimeout(() => room && room.s.view === v && v.hasFocus && room.s.presence(r.anchor, r.head), 160); onSelection(room, v); },
    change: () => room?.desk.tick.set(room.desk.tick.get() + 1),
    open: (h) => { const m = h.match(/^(?:https?:\/\/[^/]+)?\/d\/([\w-]+)$/); if (m && (h[0] === "/" || h.startsWith(location.origin))) go("/d/" + m[1]); else if (/^(https?:|mailto:)/.test(h)) window.open(h, "_blank", "noopener"); else if (h[0] === "#") { const v = room!.s.view!, want = h.slice(1); for (let i = 1; i <= v.state.doc.lines; i++) { const l = v.state.doc.line(i); if (/^#/.test(l.text) && l.text.replace(/^#+\s*/, "").toLowerCase().replace(/[^\w\s-]/g, "").replace(/\s+/g, "-") === want) { v.dispatch({ effects: EditorView.scrollIntoView(l.from, { y: "start", yMargin: 80 }) }); break; } } } else bar.file(h.replace(/^\.?\//, "")); },
    mark: (id) => { if (id !== "draft") room?.desk.pick(id); },
    keys: [
      { key: "Mod-Alt-m", run: () => room!.desk.compose("comment") }, { key: "Mod-Alt-s", run: () => room!.desk.compose("suggest") },
      { key: "Mod-Alt-ArrowDown", run: () => room!.desk.step(1) }, { key: "Mod-Alt-ArrowUp", run: () => room!.desk.step(-1) }, { key: "F8", run: () => room!.desk.step(1), shift: () => room!.desk.step(-1) },
      { key: "Mod-Enter", run: () => { bar.preview(); return true; } }, { key: "Mod-s", run: () => { room!.s.flush().then((ok) => say(ok ? "Saved. It always is, as you type." : "Kept in this browser until you're connected.")); return true; }, preventDefault: true },
    ],
  })];
  return { ext, bind: (s) => { const desk = new Desk(s); room = { s, desk, ro, at: () => {} }; return room; } };
}

const Status = ({ s }: { s: Session }) => { const st = use(s.status); const [t, title] = { new: ["", ""], saved: ["Saved", "Every change is kept"], saving: ["Saving…", ""], offline: ["Offline, kept here", "Your words are stored in this browser and will be sent when you're back"], blocked: ["Not connected", ""], failed: ["Not saved yet", "Still kept in this browser"] }[st]; return t ? <span class={cx("status", st)} role="status" title={title}>{t}</span> : null; };
function Peers({ s }: { s: Session }) { const l = use(s.peers).filter((p, i, a) => a.findIndex((q) => q.name === p.name && q.kind === p.kind) === i); return l.length ? <div class="peers" aria-label={"Here now: " + l.map((p) => p.name).join(", ")}>{l.slice(0, 4).map((p) => <button type="button" key={p.id} style={{ "--ink": ink({ kind: p.kind, name: p.name, id: p.id }) } as any} data-tip={p.name} aria-label={`Go to ${p.name}`} onClick={() => p.head != null && s.view?.dispatch({ effects: EditorView.scrollIntoView(Math.min(p.head, s.state.doc.length), { y: "center" }) })}>{p.name[0]?.toUpperCase()}</button>)}{l.length > 4 && <span>+{l.length - 4}</span>}</div> : null; }

function Notices({ s }: { s: Session }) {
  const st = use(s.status), info = use(s.info), m = use(s.merged) as Merge | null;
  return <>
    {st === "blocked" && <div class="notice bad" role="alert"><p><b>{link ? "This link no longer works." : "You no longer have access to this document."}</b> {link ? "The author turned it off or it expired." : "Sign in again to continue."}{s.pending > 0 && " Your last words could not be sent."}</p>{s.text && <button type="button" class="btn" onClick={() => copy(s.text).then(() => say("Copied the text."))}>Copy the text</button>}{!link && <a class="btn main" href={"/auth/login?next=" + encodeURIComponent(location.pathname)}>Sign in</a>}</div>}
    {info.deleted && <div class="notice"><p>This document is in the trash.</p><button type="button" class="btn" onClick={() => api.post(`/docs/${s.id}/recover`).then(() => { s.reload(); say("Recovered."); }, complain)}>Recover it</button></div>}
    {m && <div class="notice" role="status"><p><b>Your offline words were combined with {m.names.join(" and ")}'s.</b> Both are kept. Read it through where you worked on the same passage.</p><button type="button" class="btn" onClick={() => look.set({ s, version: m.from, since: m.from })}>See what changed</button><button type="button" class="btn plain" onClick={() => s.merged.set(null)}>Dismiss</button></div>}
  </>;
}
const SHORT: [string, string][] = [["Mod-K", "Find a document"], ["Mod-Enter", "Preview"], ["Mod-.", "Focus on one paragraph"], ["Mod-F", "Find in this document"], ["/", "Insert something, at the start of a line"], ["[[", "Link to another document"], ["Mod-B", "Bold"], ["Mod-I", "Italic"], ["Mod-Shift-K", "Link"], ["Mod-Alt-1", "Heading (1 to 3)"], ["Mod-Alt-M", "Comment on the selection"], ["Mod-Alt-S", "Suggest a change to the selection"], ["Mod-Alt-Down", "Next open feedback (also F8)"], ["Mod-Alt-Up", "Previous open feedback"], ["A", "Accept the suggestion you're on"], ["X", "Reject it"], ["R", "Reply"], ["E", "Resolve or reopen a comment"], ["I", "Ignore the whole review"], ["Escape", "Back to writing"]];

export function Desktop({ room, libraryOpen }: { room: Room; libraryOpen: boolean }) {
  const { s, desk } = room, host = useRef<HTMLDivElement>(null), wrapEl = useRef<HTMLDivElement>(null), info = use(s.info), status = use(s.status), title = use(s.title), f = use(s.feedback), hidden = use(desk.hidden), draft = use(desk.draft), active = use(desk.active), isTyping = use(typing), wide = roomy.use(), slim = narrow.use();
  const [panel, setPanel] = useState<Panel>(null), [file, setFile] = useState<string | null>(null), [view, setView] = useState<"write" | "both" | "read">(link && s.role === "view" ? "read" : "write"), [share, setShare] = useState(false), [focus, setFocus] = useState(false), [move, setMove] = useState(false), [help, setHelp] = useState(false);
  use(s.version);
  const route=use(place),jumped=useRef("");
  useEffect(()=>{
    if(!f||link||jumped.current===route||!route.startsWith("/d/"+s.id+"?"))return;
    const target=new URL(route,location.origin).searchParams.get("feedback");
    if(!target)return;
    jumped.current=route;
    if(desk.entries(f).some(x=>x.id===target)){
      setPanel(null);setFocus(false);setView("write");desk.pick(target,{scroll:true,focus:true});
    }else if(f.reviews.some(x=>x.id===target)){
      setPanel("feedback");
    }else{say("This feedback is no longer available.");}
  },[route,f]);
  const open = useMemo(() => desk.entries(f).filter((e) => e.open).length, [f, s.version.get()]);
  bar.preview = () => setView((v) => v === "write" ? "read" : "write"); bar.focus = () => setFocus((x) => !x); bar.panel = (p) => setPanel(p); bar.file = (p) => { if (s.info.get().files.some((x) => x.path === p)) { setFile(p); setPanel("files"); } };

  useEffect(() => {
    const v = new EditorView({ state: s.state, parent: host.current! });
    s.view = v; desk.view = v; (window as any).__view = v;
    const at = localStorage.getItem("x:at:" + s.id), put = Math.min(+(at ?? (s.state.doc.length < 3000 ? s.state.doc.length : 0)), s.state.doc.length);
    if (s.state.doc.length) v.dispatch({ selection: { anchor: put }, effects: at ? EditorView.scrollIntoView(put, { y: "center" }) : [] });
    if (!coarse || !s.created) v.focus();
    const of = (e: Event) => bar.file((e as CustomEvent).detail); v.dom.addEventListener("open-file", of);
    const th = () => { for (const i of v.dom.querySelectorAll("iframe")) i.contentWindow?.postMessage({ x: 1, t: "theme", theme: theme() }, "*"); };
    addEventListener("theme", th); const mq = matchMedia("(prefers-color-scheme: dark)"); mq.addEventListener("change", th);
    const keep = setInterval(() => { if (s.created) localStorage.setItem("x:at:" + s.id, String(v.state.selection.main.head)); }, 3000);
    desk.paint();
    return () => { clearInterval(keep); if (s.created) localStorage.setItem("x:at:" + s.id, String(v.state.selection.main.head)); removeEventListener("theme", th); mq.removeEventListener("change", th); s.state = v.state; s.view = null; desk.view = null; v.destroy(); };
  }, [s]);
  useEffect(() => { const ok = s.canEdit; s.view?.dispatch({ effects: room.ro.reconfigure(ok ? [] : [EditorState.readOnly.of(true), EditorView.editable.of(false), EditorView.contentAttributes.of({ tabindex: "0", "aria-readonly": "true" })]) }); }, [info.role, info.deleted, status === "blocked", s]);
  useEffect(() => { desk.paint(); if (active && f && !desk.entries(f).some((e) => e.id === active)) desk.pick(null); }, [f]);
  useEffect(() => s.peers.sub(() => s.view?.dispatch({ effects: setPeers.of(s.peers.get()) })), [s]);
  useEffect(() => s.filesAt.sub(() => s.view?.dispatch({ effects: redraw.of(null) })), [s]);
  useEffect(() => { document.title = title || "Exemplar"; }, [title]);
  useEffect(() => {
    // The page furniture steps back while words are going in, and returns when the pointer moves.
    let px = 0, py = 0;
    const kd = (e: KeyboardEvent) => { if (s.view?.hasFocus && !e.metaKey && !e.ctrlKey && (e.key.length === 1 || e.key === "Enter")) typing.set(true); else if (e.key === "Escape" || e.key === "Tab") typing.set(false); };
    const mv = (e: PointerEvent) => { if (Math.abs(e.clientX - px) + Math.abs(e.clientY - py) > 6) typing.set(false); px = e.clientX; py = e.clientY; };
    const dk = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement, inField = /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) || t.isContentEditable;
      if (document.querySelector("dialog[open]")) return;
      if ((e.metaKey || e.ctrlKey) && e.altKey && (e.key === "ArrowDown" || e.key === "ArrowUp") && !e.defaultPrevented) { e.preventDefault(); desk.step(e.key === "ArrowDown" ? 1 : -1); return; }
      if (e.key === "F8" && !e.defaultPrevented) { e.preventDefault(); desk.step(e.shiftKey ? -1 : 1); return; }
      if (!inField && desk.key(e)) { e.preventDefault(); return; }
      if (e.key === "Escape" && !e.defaultPrevented) { if (desk.active.get()) desk.pick(null); setFocus(false); if (!inField) { setPanel(null); setView((x) => x === "read" && s.role !== "view" ? "write" : x); s.view?.focus(); } }
    };
    addEventListener("keydown", kd, true); addEventListener("pointermove", mv); addEventListener("keydown", dk);
    return () => { removeEventListener("keydown", kd, true); removeEventListener("pointermove", mv); removeEventListener("keydown", dk); typing.set(false); };
  }, [s]);

  const showMargin = wide && view === "write" && !panel && !focus && !hidden && s.canComment && (open > 0 || !!draft || !!active), onlyRead = view === "read";
  const toggle = (p: Panel) => { setPanel(panel === p ? null : p); setFile(null); };
  const more = (): Item[] => [
    ...(s.canEdit ? [{ label: "Focus on one paragraph", hint: keys("Mod-."), checked: focus || undefined, run: () => { setFocus(!focus); setView("write"); s.view?.focus(); } }] : []),
    { label: "Find in this document", hint: keys("Mod-F"), run: () => { setView("write"); setTimeout(() => { s.view!.focus(); openSearchPanel(s.view!); }); } }, null,
    { label: "History", run: () => toggle("history"), off: !s.created }, { label: "Files and figures", run: () => toggle("files") },
    ...(s.canComment ? [{ label: hidden ? "Show feedback in the text" : "Hide feedback in the text", run: () => desk.hidden.set(!hidden) }] : []), null,
    ...(s.role==="owner"&&s.created&&!info.deleted?[{label:"New work order",run:async()=>{if(await s.flush())go("/orders/new?doc="+s.id);else say("Save this draft before assigning work.")}}]:[]),
    ...(s.role === "owner" ? [{ label: "Move…", run: () => setMove(true), off: !s.created }] : []),
    ...(s.role === "owner" && info.collection ? [{ label: "Open collection", run: () => go("/collections/" + info.collection) }] : []),
    ...(allowed.get() === s.id ? [{ label: "Turn off live work", run: () => endLive(s) }] : []),
    { label: "Copy as Markdown", run: () => copy(s.text).then(() => say("Copied.")) }, { label: "Download", run: () => download(`/docs/${s.id}/export?format=markdown`).catch(complain), off: !s.created },
    ...(s.role === "owner" && s.created && !info.deleted ? [{ label: "Move to trash", bad: true, run: async () => { try { await s.flush(); await api.del("/docs/" + s.id); const id = s.id; go("/"); say(`Moved “${title || "Untitled"}” to the trash.`, { label: "Undo", run: () => api.post(`/docs/${id}/recover`).then(() => go("/d/" + id), complain) }); } catch (e) { complain(e); } } }] : []), null,
    { label: "Keyboard shortcuts", run: () => setHelp(true) },
  ];
  return <div class={cx("desk", isTyping && !panel && !libraryOpen && "typing", focus && "focus", view, panel && "paneled", showMargin && "margined")}>
    <div class="top right">
      <Status s={s} /><Peers s={s} />
      {s.canComment && (open > 0 || (f?.reviews.length ?? 0) > 0 || !!f?.threads.length || panel === "feedback") && <IconButton icon="talk" class="count" label="Feedback" on={panel === "feedback"} onClick={() => toggle("feedback")}>{open > 0 && <b>{open}</b>}</IconButton>}
      {!(link && s.role === "view") && <IconButton icon="read" label={onlyRead ? "Back to writing" : "Preview"} hint={keys("Mod-Enter")} on={onlyRead} onClick={() => setView(onlyRead ? "write" : "read")} />}
      {wide && !panel && <IconButton icon="split" label="Preview beside the text" on={view === "both"} onClick={() => setView(view === "both" ? "write" : "both")} />}
      {s.role === "owner" && <button type="button" class="btn sharebtn" onClick={() => setShare(true)}>Share</button>}
      <Menu label="More" items={more} />
    </div>
    <div class="writing" ref={wrapEl} hidden={onlyRead}>
      <Notices s={s} />
      <div class="sheet">{slim && <Crumb s={s} />}<div class="col" ref={host} onMouseDown={(e) => { if (e.target === e.currentTarget) { e.preventDefault(); s.view?.focus(); } }} />{showMargin && <Margin desk={desk} />}</div>
      <div class="below" onMouseDown={(e) => { const v = s.view; if (!v || !s.canEdit) return; e.preventDefault(); v.focus(); v.dispatch({ selection: { anchor: v.state.doc.length }, scrollIntoView: true }); }} />
    </div>
    {view !== "write" && <Preview s={s} alone={onlyRead} onKey={useKey} />}
    {!onlyRead && <Tools room={room} />}
    {!showMargin && view !== "read" && (panel !== "feedback" || !wide) && <Focused desk={desk} />}
    {panel === "feedback" && <FeedbackPanel desk={desk} onClose={() => setPanel(null)} />}
    {panel === "history" && <HistoryPanel s={s} onClose={() => setPanel(null)} />}
    {panel === "files" && <FilesPanel s={s} path={file} onPath={setFile} onClose={() => { setPanel(null); setFile(null); }} />}
    {share && <Share s={s} onClose={() => setShare(false)} />}
    <Asking />
    {move && <Move doc={s.id} title={title || "Untitled"} at={info.collection} onClose={() => setMove(false)} onDone={() => s.reload()} />}
    {help && <Dialog title="Keyboard shortcuts" class="small" onClose={() => setHelp(false)}><dl class="keys">{SHORT.map(([k, d]) => <><dt><kbd>{keys(k)}</kbd></dt><dd>{d}</dd></>)}</dl></Dialog>}
    <LookDialog />
  </div>;
}
// Keys pressed inside the preview frame arrive as messages.
const useKey = (k: { key: string; meta: boolean; shift: boolean }) => dispatchEvent(new KeyboardEvent("keydown", { key: k.key, metaKey: k.meta, ctrlKey: k.meta, shiftKey: k.shift, cancelable: true }));
export { attach, heading, makeLink, wrap, Icon, guestName, me };
export type { Meta };
