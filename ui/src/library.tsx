import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { api, ago, Cell, complain, cx, go, kvGet, kvSet, link, me, offline, plural, say, use, type Meta } from "./lib";
import { LibraryLinks } from "./workspace";
import { Route } from "./workspace-ui";
import type { Session } from "./session";
import { Remove } from "./collections";
import { Dialog, Icon, IconButton, Menu, type Item } from "./ui";

export type Coll = { id: string; name: string; count?: number; home_doc_id?: string | null; project?: { revision: number; pin: string } | null };
export const colls = new Cell<Coll[]>([]);
export const loadColls = () => api.get<{ collections: Coll[] }>("/collections").then((r) => { colls.set(r.collections); return r.collections; }).catch(() => colls.get());

// Where the open document is filed. Only its author may know, and only its own collection is named.
export function Crumb({ s }: { s: Session }) {
  const i = use(s.info), who = use(me), cs = use(colls);
  // The name comes with the document. Ask again on return, and after a change in the library.
  useEffect(() => { if (!link) s.reload(); }, [s, cs]);
  return !link && who?.role === "owner" && i.role === "owner" && !i.deleted && i.collection && i.shelf ? <Route cls="crumb" title={i.shelf} to={"/collections/" + i.collection}>{i.shelf}</Route> : null;
}

// One question, one answer.
export function Ask({ title, label, value = "", action, onDone, onClose }: { title: string; label: string; value?: string; action: string; onDone: (v: string) => void; onClose: () => void }) {
  const [v, set] = useState(value);
  return <Dialog title={title} onClose={onClose} class="small"><form class="pane" onSubmit={(e) => { e.preventDefault(); if (v.trim()) { onClose(); onDone(v.trim()); } }}><input value={v} aria-label={label} placeholder={label} autofocus onFocus={(e) => e.currentTarget.select()} onInput={(e) => set(e.currentTarget.value)} /><div class="acts end"><button type="button" class="btn plain" onClick={onClose}>Cancel</button><button class="btn main" disabled={!v.trim()}>{action}</button></div></form></Dialog>;
}
export function Move({ doc, title, at, onClose, onDone }: { doc: string; title: string; at: string | null; onClose: () => void; onDone: () => void }) {
  const l = use(colls), [name, set] = useState(""), [all, setAll] = useState<Meta[]>([]), [q, setQ] = useState("");
  useEffect(() => { loadColls(); api.get<{ docs: Meta[] }>("/docs").then((r) => setAll(r.docs.filter((d) => d.id !== doc)), () => {}); }, []);
  const put = async (b: { collection_id?: string | null; parent_id?: string | null }, where: string) => { try { await api.patch(`/docs/${doc}`, b); say(`Moved to ${where}.`); onDone(); onClose(); } catch (e) { complain(e); } };
  const under = q ? all.filter((d) => d.title.toLowerCase().includes(q.toLowerCase())).slice(0, 6) : [];
  return <Dialog title={`Move “${title}”`} onClose={onClose} class="small"><div class="pane"><ul class="pick">
    {[{ id: null as string | null, name: "No collection" }, ...l].map((c) => <li><button type="button" aria-current={c.id === at} onClick={() => put({ collection_id: c.id, parent_id: null }, c.id ? c.name : "your documents")}><Icon n={c.id ? "folder" : "library"} />{c.name}{c.id === at && <Icon n="check" size={15} />}</button></li>)}</ul>
    <form class="inl" onSubmit={async (e) => { e.preventDefault(); if (!name.trim()) return; try { const c = await api.post<Coll>("/collections", { name: name.trim() }); await loadColls(); await put({ collection_id: c.id, parent_id: null }, c.name); } catch (x) { complain(x); } }}><input value={name} placeholder="New collection" aria-label="New collection name" onInput={(e) => set(e.currentTarget.value)} /><button class="btn" disabled={!name.trim()}>Create and move</button></form>
    <label class="fieldl">Or place it under another document<input value={q} placeholder="Find a document" onInput={(e) => setQ(e.currentTarget.value)} /></label>
    {under.length > 0 && <ul class="pick">{under.map((d) => <li><button type="button" onClick={() => put({ collection_id: d.collection_id, parent_id: d.id }, d.title)}><Icon n="file" />{d.title}</button></li>)}</ul>}
  </div></Dialog>;
}

type Where = "all" | "trash" | string;
export function Library({ current, onClose, onNew }: { current: string; onClose: () => void; onNew: () => void }) {
  const [q, setQ] = useState(""), [where, setWhere] = useState<Where>((sessionStorage.getItem("x:where") as Where) || "all"), [docs, set] = useState<Meta[] | null>(null), [sel, setSel] = useState(0), [stale, setStale] = useState(false), [dlg, setDlg] = useState<any>(null), box = useRef<HTMLElement>(null), input = useRef<HTMLInputElement>(null), cs = use(colls), last = useRef(0);
  const load = async () => {
    const n = ++last.current, p = new URLSearchParams(); if (q.trim()) p.set("q", q.trim()); if (where === "trash") p.set("trash", "1"); else if (where !== "all" && !q.trim()) p.set("collection", where);
    try { const r = await api.get<{ docs: Meta[] }>("/docs?" + p); if (n !== last.current) return; set(r.docs); setStale(false); if (!q && where === "all") kvSet("docs", r.docs); }
    catch (e) { if (n !== last.current) return; if (!offline(e)) { complain(e); return; } const c = (await kvGet<Meta[]>("docs")) ?? [], w = q.trim().toLowerCase(); setStale(true); set(where === "trash" ? [] : c.filter((d) => (where === "all" || d.collection_id === where) && (!w || (d.title + d.snippet).toLowerCase().includes(w)))); }
  };
  useEffect(() => { const t = setTimeout(load, q ? 90 : 0); setSel(0); sessionStorage.setItem("x:where", where); return () => clearTimeout(t); }, [q, where]);
  useLayoutEffect(() => input.current?.focus(), []);
  useEffect(() => { loadColls(); const out = (e: Event) => { const t = e.target as Element; if (box.current && !box.current.contains(t) && !t.closest("dialog,.toasts,[data-library]")) onClose(); }; addEventListener("pointerdown", out); return () => removeEventListener("pointerdown", out); }, []);
  const rows = useMemo(() => {
    if (!docs) return [];
    if (q.trim() || where === "all" || where === "trash") return docs.map((d) => ({ d, n: 0 }));
    const ids = new Set(docs.map((d) => d.id)), out: { d: Meta; n: number }[] = [], add = (p: string | null, n: number) => { for (const d of docs) if ((d.parent_id && ids.has(d.parent_id) ? d.parent_id : null) === p && !out.some((o) => o.d.id === d.id)) { out.push({ d, n }); add(d.id, n + 1); } };
    const home = cs.find((c) => c.id === where)?.home_doc_id, front = docs.find((d) => d.id === home); if (front) { out.push({ d: front, n: 0 }); add(front.id, 1); }
    add(null, 0); return out;
  }, [docs, where, q, cs]);
  const open = (d: Meta) => { if (where === "trash") { go("/d/" + d.id); onClose(); return; } go("/d/" + d.id); onClose(); };
  const name = where === "all" ? "All documents" : where === "trash" ? "Trash" : cs.find((c) => c.id === where)?.name ?? "Collection";
  const at = cs.find((c) => c.id === where), page = (query = "") => { go("/collections/" + where + query); onClose(); };
  const places = (): Item[] => [{ label: "All documents", checked: where === "all", run: () => setWhere("all") }, ...cs.map((c) => ({ label: c.name, checked: where === c.id, run: () => setWhere(c.id) })), { label: "Trash", checked: where === "trash", run: () => setWhere("trash") }, null, { label: "New collection…", run: () => setDlg({ k: "new" }) },
    ...(at ? [{ label: "Open collection", run: () => page() }, { label: "Rename collection…", run: () => at.project ? page("?edit=1") : setDlg({ k: "ren" }) }, ...(at.project ? [] : [{ label: "Remove collection", bad: true, run: () => setDlg({ k: "del" }) }])] : [])];
  const trash = async (d: Meta) => { try { await api.del("/docs/" + d.id); load(); say(`Moved “${d.title}” to the trash.`, { label: "Undo", run: () => api.post(`/docs/${d.id}/recover`).then(load, complain) }); if (d.id === current) onNew(); } catch (e) { complain(e); } };
  return <nav class="library" ref={box} aria-label="Library" onKeyDown={(e) => {
    if (e.key === "Escape") { e.stopPropagation(); onClose(); }
    if ((e.target as Element).tagName === "INPUT" && !(e.target as Element).closest("dialog")) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); setSel((i) => { const n = Math.max(0, Math.min(rows.length - 1, i + (e.key === "ArrowDown" ? 1 : -1))); box.current?.querySelectorAll(".row")[n]?.scrollIntoView({ block: "nearest" }); return n; }); }
      else if (e.key === "Enter" && rows[sel]) { e.preventDefault(); open(rows[sel].d); }
    }
  }}>
    <header><label class="find"><Icon n="search" /><input ref={input} type="search" value={q} placeholder="Find a document" aria-label="Find a document" autocomplete="off" onInput={(e) => setQ(e.currentTarget.value)} /></label><IconButton icon="write" label="New document" onClick={() => { onNew(); onClose(); }} /></header>
    <LibraryLinks close={onClose}/>
    <div class="where"><Menu label="Choose a collection" items={places} align="left">{q.trim() && where !== "trash" ? "All documents" : name}<Icon n="down" size={13} /></Menu>{stale && <span class="hint">Offline copy</span>}</div>
    <ul class="scroll" aria-label="Documents">{rows.map(({ d, n }, i) => <li class={cx("row", i === sel && "sel", d.id === current && "cur")} style={{ "--in": n } as any} onPointerMove={() => i !== sel && setSel(i)}>
      <a href={"/d/" + d.id} aria-current={d.id === current ? "page" : undefined} onClick={(e) => { if (e.metaKey || e.ctrlKey || e.shiftKey) return; e.preventDefault(); open(d); }}><b>{d.title}</b>{d.snippet && <span>{d.snippet}</span>}<small>{cs.some((c) => c.home_doc_id === d.id) && "Homepage, "}{ago(where === "trash" ? d.deleted_at ?? d.updated_at : d.updated_at)}{where === "all" && d.collection_id && cs.find((c) => c.id === d.collection_id) && `, ${cs.find((c) => c.id === d.collection_id)!.name}`}{!!d.open_feedback && <em>{plural(d.open_feedback, "open item")}</em>}</small></a>
      {where === "trash" ? <button type="button" class="btn" onClick={async () => { try { await api.post(`/docs/${d.id}/recover`); load(); say(`Recovered “${d.title}”.`, { label: "Open", run: () => { go("/d/" + d.id); onClose(); } }); } catch (e) { complain(e); } }}>Recover</button>
        : <Menu label={`Options for ${d.title}`} tip="Options" items={() => [{ label: "Rename…", run: () => setDlg({ k: "title", d }) }, { label: "Move…", run: () => setDlg({ k: "move", d }) }, null, { label: "Move to trash", bad: true, run: () => trash(d) }]} />}
    </li>)}
      {docs && !rows.length && <li class="empty">{q ? `Nothing matches “${q}”.` : where === "trash" ? "The trash is empty." : where === "all" ? "Your documents will be listed here." : "Nothing in this collection yet."}</li>}</ul>
    <footer><a href="/settings" onClick={(e) => { e.preventDefault(); go("/settings"); onClose(); }}><Icon n="cog" />Settings</a></footer>
    {dlg?.k === "new" && <Ask title="New collection" label="Name" action="Create" onClose={() => setDlg(null)} onDone={(v) => api.post<Coll>("/collections", { name: v }).then((c) => loadColls().then(() => setWhere(c.id)), complain)} />}
    {dlg?.k === "ren" && <Ask title="Rename collection" label="Name" value={name} action="Rename" onClose={() => setDlg(null)} onDone={(v) => api.patch(`/collections/${where}`, { name: v }).then(loadColls, complain)} />}
    {dlg?.k === "title" && <Ask title="Rename" label="Title" value={dlg.d.title} action="Rename" onClose={() => setDlg(null)} onDone={(v) => api.patch(`/docs/${dlg.d.id}`, { title: v }).then(load, complain)} />}
    {dlg?.k === "move" && <Move doc={dlg.d.id} title={dlg.d.title} at={dlg.d.collection_id} onClose={() => setDlg(null)} onDone={load} />}
    {dlg?.k === "del" && at && <Remove c={at} onClose={() => setDlg(null)} onDone={() => setWhere("all")} />}
  </nav>;
}
