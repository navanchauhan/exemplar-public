import { answer, useOrdinaryFrame } from "./live";
import { useEffect, useRef, useState } from "preact/hooks";
import { api, ago, bytes, Cell, clock, complain, cx, offline, plural, request, say, use, type Actor, type Proposal, type Seg } from "./lib";
import type { Session } from "./session";
import { paint } from "./editor";
import { enc } from "./files";
import { dropFrame, FRAME_NAME, placeEmbeds } from "./embeds";
import { Dialog, Icon, IconButton, Who } from "./ui";

export type Look = { s: Session; version?: number; by?: string; proposal?: Proposal; path?: string; since?: number };
export const look = new Cell<Look | null>(null);

export const SANDBOX = "allow-scripts allow-forms allow-popups allow-modals allow-downloads allow-pointer-lock allow-popups-to-escape-sandbox";
export function Rendered({ s, body, title }: { s: Session; body: any; title: string }) {
  const [url, set] = useState(""), [err, setErr] = useState(""), f = useRef<HTMLIFrameElement>(null); useOrdinaryFrame();
  useEffect(() => { let on = true; set(""); setErr(""); api.post<{ url: string }>(`/docs/${s.id}/render`, body).then((r) => on && set(r.url), (e) => on && setErr(offline(e) ? "The preview needs a connection." : e.message)); return () => { on = false; }; }, [JSON.stringify(body)]);
  useEffect(() => { const m = (e: MessageEvent) => { if (!f.current || e.source !== f.current.contentWindow || e.data?.x !== 1) return; if (e.data.t === "embeds") placeEmbeds(f.current, e.data.list); else if (e.data.t === "key" && e.data.key === "Escape") look.set(null); }; addEventListener("message", m); return () => removeEventListener("message", m); }, []);
  return err ? <p class="empty">{err}</p> : url ? <div class="hold" key={url}><iframe ref={f} name={FRAME_NAME} title={title} src={url} sandbox={SANDBOX} allow="fullscreen" onLoad={() => f.current && paint(f.current.contentWindow!)} /></div> : <p class="empty">Opening…</p>;
}
// Long unchanged stretches are folded so the changes are what you see.
export function Changes({ segs }: { segs: Seg[] }) {
  if (segs.every((x) => x.op === "equal")) return <p class="empty">The text is the same.</p>;
  return <div class="diff page">{segs.map((x, i) => {
    if (x.op === "delete") return <del>{x.text}</del>;
    if (x.op === "insert") return <ins>{x.text}</ins>;
    if (x.text.length < 420) return x.text;
    const a = i ? x.text.slice(0, 180) : "", b = i < segs.length - 1 ? x.text.slice(-180) : "";
    return <>{a}{a && "…"}<span class="fold" />{b && "…"}{b}</>;
  })}</div>;
}
type Diff = { segments: Seg[]; files: { path: string; op?: string }[] };
const Compare = ({ s, from, to }: { s: Session; from: number; to: number }) => {
  const [d, set] = useState<Diff | null>(null);
  useEffect(() => { set(null); if (from !== to) api.get<Diff>(`/docs/${s.id}/diff?from=${from}&to=${to}`).then(set, complain); }, [from, to]);
  if (from === to) return <p class="empty">Nothing has changed.</p>;
  return d ? <div class="scroll"><Changes segs={d.segments} />{d.files.length > 0 && <ul class="filesch">{d.files.map((f) => <li><Icon n="file" size={14} />{f.path}{f.op && <span> {f.op}</span>}</li>)}</ul>}</div> : <p class="empty">Comparing…</p>;
};

// One file exactly as a suggestion would leave it. It is only ever words here, whatever it holds.
const MOST = 200_000;
function Proposed({ s, p, path }: { s: Session; p: Proposal; path: string }) {
  const f = p.files.find((x) => x.path === path)!, [tab, set] = useState(0), [got, setGot] = useState<{ blob: Blob; text: string | null; sha: string } | null>(null), [err, setErr] = useState("");
  useEffect(() => {
    let on = true; setGot(null); setErr("");
    request("GET", `/docs/${s.id}/files/${enc(path)}${tab ? "" : "?proposal=" + p.id}`).then(async (r) => {
      const blob = await r.blob(); let text: string | null = null;
      try { text = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(await blob.arrayBuffer()); if (text.includes("\0")) text = null; } catch { /* not text */ }
      if (on) setGot({ blob, text, sha: r.headers.get("X-Content-SHA256") ?? "" });
    }).catch((e) => on && setErr(offline(e) ? "Opening this file needs a connection." : e.message));
    return () => { on = false; };
  }, [tab]);
  const save = () => { const a = document.createElement("a"); a.href = URL.createObjectURL(got!.blob); a.download = path.split("/").pop()!; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 60000); };
  return <Dialog wide class="look" title={path} onClose={() => look.set(null)}>
    <div class="bar">{f.op === "modify" ? <div class="seg" role="tablist">{["With this change", "As it is now"].map((t, i) => <button type="button" role="tab" aria-selected={tab === i} onClick={() => set(i)}>{t}</button>)}</div> : <span class="note">Added by this suggestion</span>}<button type="button" class="btn" disabled={!got} onClick={save}>Download</button></div>
    {got && <p class="sum">{bytes(got.blob.size)}, SHA-256 <code>{got.sha}</code></p>}
    <div class="stage">{err ? <p class="empty">{err}</p> : !got ? <p class="empty">Opening…</p> : got.text == null ? <p class="empty">This file is not text. Download it to look inside.</p> : <div class="scroll code" tabIndex={0} aria-label={path}><pre>{got.text.slice(0, MOST)}</pre>{got.text.length > MOST && <p class="note">This is the start of a long file. Download it to read the rest.</p>}</div>}</div>
  </Dialog>;
}

type BuildR = { ok: boolean; figures: { path: string; ok: boolean; errors: { text: string; file?: string; line?: number }[] }[] };
export function LookDialog() {
  const l = use(look), [tab, set] = useState(0), [b, setB] = useState<BuildR | null>(null);
  useEffect(() => { set(l?.since ? 1 : 0); setB(null); if (l?.proposal?.files.length && !l.path) api.get<BuildR>(`/docs/${l.s.id}/build?proposal=${l.proposal.id}`).then(setB, () => {}); }, [l]);
  if (!l) return null;
  if (l.proposal && l.path) return <Proposed key={l.path} s={l.s} p={l.proposal} path={l.path} />;
  const { s, version, proposal } = l, close = () => look.set(null), now = s.version.get();
  const tabs = proposal ? ["With this change", "As it is now"] : l.since ? ["Rendered", "What changed"] : ["Version " + version, "Changes since"];
  const bad = b?.figures.filter((x) => !x.ok) ?? [];
  return <Dialog wide class="look" title={proposal ? "Try the suggestion" : l.by ? `What ${l.by} read` : l.since ? "Combined with your offline words" : `Version ${version}`} onClose={close}>
    <div class="bar"><div class="seg" role="tablist">{tabs.map((t, i) => <button type="button" role="tab" aria-selected={tab === i} onClick={() => set(i)}>{t}</button>)}</div>
      {!proposal && !l.since && version !== now && s.canEdit && <button type="button" class="btn" onClick={async () => { if (await restore(s, version!)) close(); }}>Restore this version</button>}</div>
    {tab === 0 && bad.map((x) => <p class="warn" key={x.path}><b>{x.path} doesn't build with this change.</b> {x.errors[0]?.text}{x.errors[0]?.line ? ` (line ${x.errors[0].line})` : ""}</p>)}
    <div class="stage">{proposal ? <Rendered s={s} title={tabs[tab]} body={tab ? {} : { proposal: proposal.id }} /> : tab ? <Compare s={s} from={l.since ?? version!} to={now} /> : <Rendered s={s} title={tabs[0]} body={l.since ? {} : { version }} />}</div>
  </Dialog>;
}
export async function restore(s: Session, version: number) {
  if (!await s.flush()) { say("Restore this once your latest words are saved.", undefined, true); return false; }
  const was = s.version.get();
  try { await api.post(`/docs/${s.id}/revert`, { version }); await s.pull(); s.reload(); say(`Restored version ${version}. Nothing newer was lost.`, { label: "Undo", run: () => restore(s, was) }); return true; } catch (e) { complain(e); return false; }
}

type Rev = { version: number; from_version: number; author: Actor; kind: string; note?: string; created_at: string };
const what = (r: Rev) => r.note || ({ edit: "", api: "Changed through the API", accept: "Accepted a suggestion", revert: "Restored an earlier version", import: "Imported", files: "Changed files", create: "Started" } as Record<string, string>)[r.kind] || "";
export function HistoryPanel({ s, onClose }: { s: Session; onClose: () => void }) {
  const [l, set] = useState<Rev[] | null>(null), v = use(s.version);
  useEffect(() => { const t = setTimeout(() => api.get<{ revisions: Rev[] }>(`/docs/${s.id}/history`).then((r) => set(r.revisions), complain), l ? 1200 : 0); return () => clearTimeout(t); }, [v]);
  const day = (r: Rev) => { const d = new Date(r.created_at), n = new Date(); return d.toDateString() === n.toDateString() ? "Today" : d.toLocaleDateString(undefined, { weekday: "long", day: "numeric", month: "long", year: d.getFullYear() === n.getFullYear() ? undefined : "numeric" }); };
  let last = "";
  return <section class="panel" aria-label="History"><header><h2>History</h2><IconButton icon="close" label="Close" onClick={onClose} /></header>
    <div class="scroll">{!l ? <p class="empty">Opening…</p> : l.map((r) => { const d = day(r), h = d !== last; last = d; return <>{h && <h3 class="day">{d}</h3>}<button type="button" class="rev" key={r.version} onClick={() => look.set({ s, version: r.version })}><span class="rt">{clock(r.created_at)}{r.version === v && <em>Now</em>}</span><Who a={r.author} />{what(r) && <span class="rn">{what(r)}</span>}<span class="rv">{r.from_version < r.version ? plural(r.version - r.from_version + (r.from_version ? 0 : 0), "change") : ""} </span></button></>; })}</div>
    <footer><span class="hint">Restoring adds a new version. It never removes one.</span></footer>
  </section>;
}

// The finished piece, kept in step with the draft. A new version loads behind the current one, then takes its place.
export function Preview({ s, onKey, alone }: { s: Session; onKey: (k: { key: string; meta: boolean; shift: boolean }) => void; alone: boolean }) {
  const box = useRef<HTMLDivElement>(null), st = useRef<{ live?: HTMLIFrameElement; next?: HTMLIFrameElement; y: number; v: string }>({ y: 0, v: "" });
  const v = use(s.version), status = use(s.status), [errs, setErrs] = useState<{ message: string; file?: string; line?: number }[]>([]), [state, setState] = useState("Opening…");
  useOrdinaryFrame();
  useEffect(() => {
    const m = (e: MessageEvent) => {
      const r = st.current, d = e.data; if (d?.x !== 1) return;
      const from = e.source === r.live?.contentWindow ? r.live : e.source === r.next?.contentWindow ? r.next : null; if (!from) return;
      if (d.t === "ready" && from === r.next) { paint(e.source as Window); from.contentWindow!.postMessage({ x: 1, t: "scroll", y: r.y }, "*"); setTimeout(() => { if (r.next !== from) return; dropFrame(r.live); r.live = from; r.next = undefined; from.classList.add("live"); setState(""); }, 60); }
      else if (d.t === "embeds") placeEmbeds(from, d.list);
      else if (d.t === "scrolled" && from === r.live) r.y = d.y;
      else if (d.t === "error") setErrs((l) => l.some((x) => x.message === d.message) ? l : [...l.slice(-3), d]);
      else if (d.t === "key") onKey(d);
      else if (d.t === "call") answer(from, d);
      else if (d.t === "open") window.dispatchEvent(new CustomEvent("open-doc", { detail: d.doc }));
    };
    addEventListener("message", m); return () => removeEventListener("message", m);
  }, [onKey]);
  useEffect(() => {
    if (!s.created) { setState("Write something and it will appear here."); return; }
    let on = true;
    const t = setTimeout(async () => {
      try {
        const { url } = await api.post<{ url: string }>(`/docs/${s.id}/render`), r = st.current; if (!on || r.v === url.split("/r/")[1]) return;
        dropFrame(r.next); setErrs([]);
        const f = document.createElement("iframe"); f.title = "Preview"; f.name = FRAME_NAME; f.setAttribute("sandbox", SANDBOX); f.allow = "fullscreen"; f.src = url; r.next = f; box.current!.append(f);
      } catch (e) { if (on) setState(offline(e) ? "The preview needs a connection. Your words are safe." : (e as Error).message); }
    }, st.current.live ? 650 : 0);
    return () => { on = false; clearTimeout(t); };
  }, [v, status === "offline", s]);
  return <section class={cx("preview", alone && "alone")} aria-label="Preview"><div class="frames" ref={box} />{state && <p class="empty">{state}</p>}
    {errs.length > 0 && <div class="errs" role="status">{errs.map((e) => <p>{e.file && !/^page\.js|^figure\.js/.test(e.file) && <b>{e.file}{e.line ? ":" + e.line : ""} </b>}{e.message}</p>)}<button type="button" aria-label="Dismiss" onClick={() => setErrs([])}><Icon n="close" size={14} /></button></div>}</section>;
}
