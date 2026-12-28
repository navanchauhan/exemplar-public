import { useEffect, useRef, useState } from "preact/hooks";
import { EditorState } from "@codemirror/state";
import { EditorView, highlightActiveLine, keymap, lineNumbers, drawSelection } from "@codemirror/view";
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import { bracketMatching, indentOnInput } from "@codemirror/language";
import { closeBrackets, closeBracketsKeymap } from "@codemirror/autocomplete";
import { search, searchKeymap } from "@codemirror/search";
import { api, bytes, complain, cx, keys, offline, plural, Refused, request, say, use } from "./lib";
import type { Session } from "./session";
import { attach, codeLooks, languageFor, newFigure } from "./editor";
import { Icon, IconButton, Menu } from "./ui";

const TEXT = /\.(m?js|tsx?|jsx|json|css|html?|svg|csv|tsv|txt|md|glsl|vert|frag|wgsl|ya?ml|obj|mtl)$/i;
export const editable = (p: string) => TEXT.test(p);
export const enc = (p: string) => p.split("/").map(encodeURIComponent).join("/");
type Err = { text: string; file?: string; line?: number; column?: number };

export function FilesPanel({ s, path, onPath, onClose }: { s: Session; path: string | null; onPath: (p: string | null) => void; onClose: () => void }) {
  const info = use(s.info), pick = () => { const i = Object.assign(document.createElement("input"), { type: "file", multiple: true }); i.onchange = () => i.files && s.view && attach(s, s.view, i.files); i.click(); };
  if (path) return <Code key={path} s={s} path={path} onBack={() => onPath(null)} onClose={onClose} />;
  const used = (p: string) => s.text.includes(p) || s.text.includes(encodeURI(p));
  return <section class="panel" aria-label="Files"><header><h2>Files</h2><IconButton icon="close" label="Close" onClick={onClose} /></header>
    <div class="scroll">{info.files.length ? info.files.map((f) => <div class="filer" key={f.path}>
      <button type="button" onClick={() => editable(f.path) ? onPath(f.path) : open_(s, f.path)}><Icon n="file" /><span><b>{f.path}</b><small>{bytes(f.size)}{!used(f.path) && ", not mentioned in the text"}</small></span></button>
      <Menu label={"Options for " + f.path} tip="Options" items={() => [{ label: "Download", run: () => open_(s, f.path, true) }, ...(s.canEdit ? [{ label: "Remove", bad: true, run: async () => { try { await api.post(`/docs/${s.id}/files`, { files: [{ path: f.path, delete: true, base_sha: f.sha256 }] }); await s.reload(); say(`Removed ${f.path}. It stays in History.`); } catch (e) { complain(e); } } }] : [])]} />
    </div>) : <p class="empty">Images, data and interactive figures used in this document will be listed here. Drop a file onto the page, or type / while writing.</p>}</div>
    {s.canEdit && <footer><button type="button" class="btn" onClick={pick}>Add files</button><button type="button" class="btn" onClick={() => { const v = s.view!; const l = v.state.doc.lineAt(v.state.selection.main.head); const at = l.text.trim() ? l.to : l.from; if (l.text.trim()) v.dispatch({ changes: { from: at, insert: "\n\n" } }); newFigure(s, v, at + (l.text.trim() ? 2 : 0), at + (l.text.trim() ? 2 : 0)); }}>New figure</button></footer>}
  </section>;
}
async function open_(s: Session, path: string, save = false) {
  try { const r = await request("GET", `/docs/${s.id}/files/${enc(path)}`), a = document.createElement("a"); a.href = URL.createObjectURL(await r.blob()); a.download = path.split("/").pop()!; if (!save && /\.(png|jpe?g|gif|webp|avif|pdf|mp4|webm|mp3|wav)$/i.test(path)) { a.removeAttribute("download"); a.target = "_blank"; } a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 60000); } catch (e) { complain(e); }
}

function Code({ s, path, onBack, onClose }: { s: Session; path: string; onBack: () => void; onClose: () => void }) {
  const host = useRef<HTMLDivElement>(null), view = useRef<EditorView | null>(null), st = useRef({ sha: "", saved: "", busy: false, timer: 0 as any }), slot = `x:code:${s.id}:${path}`;
  const [state, setState] = useState("Opening…"), [errs, setErrs] = useState<Err[]>([]), [clash, setClash] = useState<string | null>(null), at = use(s.filesAt), files = use(s.info).files, sha = files.find((f) => f.path === path)?.sha256;
  const get = async () => { const r = await request("GET", `/docs/${s.id}/files/${enc(path)}`); return r.text(); };
  const check = () => api.get<{ figures: { path: string; errors: Err[] }[] }>(`/docs/${s.id}/build`).then((b) => setErrs(b.figures.flatMap((f) => f.errors.filter((e) => !e.file || e.file.endsWith(path) || f.path === path))), () => {});
  const save = async (over = false) => {
    const r = st.current, v = view.current; if (!v) return;
    clearTimeout(r.timer);
    const text = v.state.doc.toString(); if (r.busy || !over && text === r.saved) return;
    r.busy = true; setState("Saving…");
    try {
      const f = await request("PUT", `/docs/${s.id}/files/${enc(path)}${over ? "" : "?base_sha=" + r.sha}`, { raw: text, type: "application/octet-stream" }).then((x) => x.json());
      r.sha = f.sha256; r.saved = text; setClash(null); if (v.state.doc.toString() === text) sessionStorage.removeItem(slot); setState("Saved"); await s.reload(); check();
    } catch (e) {
      if (e instanceof Refused && e.status === 409) { setState("Not saved"); setClash(await get().catch(() => "")); }
      else setState(offline(e) ? "Offline, kept in this tab" : (e as Error).message);
    } finally { r.busy = false; if (view.current && view.current.state.doc.toString() !== r.saved && !clash) r.timer = setTimeout(save, 1200); }
  };
  useEffect(() => {
    let on = true;
    (async () => {
      const lang = await languageFor(path)?.load().catch(() => null), text = await get().catch((e) => { setState((e as Error).message); return null; });
      if (!on || text === null) return;
      const mine = sessionStorage.getItem(slot);
      st.current.sha = s.info.get().files.find((f) => f.path === path)?.sha256 ?? ""; st.current.saved = text;
      view.current = new EditorView({ parent: host.current!, state: EditorState.create({ doc: mine ?? text, extensions: [lineNumbers(), history(), drawSelection(), indentOnInput(), bracketMatching(), closeBrackets(), highlightActiveLine(), search({ top: true }), codeLooks, lang ?? [], EditorState.readOnly.of(!s.canEdit),
        keymap.of([{ key: "Mod-s", run: () => { save(); return true; }, preventDefault: true }, { key: "Escape", run: () => { onBack(); return true; } }, ...closeBracketsKeymap, ...searchKeymap, ...historyKeymap, ...defaultKeymap, indentWithTab]),
        EditorView.contentAttributes.of({ "aria-label": path }), EditorView.updateListener.of((u) => { if (u.docChanged) { sessionStorage.setItem(slot, u.state.doc.toString()); setState("Editing"); clearTimeout(st.current.timer); st.current.timer = setTimeout(() => save(), 900); } })] }) });
      setState(""); check(); view.current.focus(); if (mine && mine !== text) save();
    })();
    return () => { on = false; save(); view.current?.destroy(); view.current = null; };
  }, []);
  // Someone else saved this file. Take their version unless there is unsaved work here.
  useEffect(() => {
    const r = st.current, v = view.current; if (!v || !sha || sha === r.sha || r.busy) return;
    if (v.state.doc.toString() === r.saved) get().then((t) => { r.sha = sha; r.saved = t; v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: t } }); });
  }, [at]);
  return <section class="panel code" aria-label={path}><header><IconButton icon="back" label="All files" onClick={onBack} /><h2>{path}</h2><span class="hint" role="status">{state}</span><IconButton icon="close" label="Close" onClick={onClose} /></header>
    {clash !== null && <div class="warn"><p><b>Someone else changed this file while you were editing.</b> Nothing has been overwritten.</p><div class="acts"><button type="button" class="btn" onClick={() => { const v = view.current!; sessionStorage.removeItem(slot); st.current.sha = s.info.get().files.find((f) => f.path === path)?.sha256 ?? sha ?? ""; st.current.saved = clash; v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: clash } }); setClash(null); setState("Theirs"); }}>Use theirs</button><button type="button" class="btn" onClick={() => save(true)}>Keep mine</button></div></div>}
    <div class="codeh" ref={host} />
    {errs.length > 0 ? <div class="builderr" role="alert">{errs.slice(0, 4).map((e) => <button type="button" onClick={() => { const v = view.current; if (v && e.line && e.line <= v.state.doc.lines) { const p = v.state.doc.line(e.line).from + (e.column ?? 0); v.dispatch({ selection: { anchor: Math.min(p, v.state.doc.length) }, scrollIntoView: true }); v.focus(); } }}>{e.line && <b>Line {e.line}</b>} {e.text}</button>)}{errs.length > 4 && <p>{plural(errs.length - 4, "more problem")}</p>}</div> : <footer><span class="hint">Saves as you type. <kbd>{keys("Mod-S")}</kbd> saves now.</span></footer>}
  </section>;
}
export { cx };
