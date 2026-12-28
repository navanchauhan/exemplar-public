import { Agents } from "./agents";
import { useEffect, useState } from "preact/hooks";
import { api, complain, copy, cx, download, go, kvClear, me, plural, request, say, use } from "./lib";
import { loadColls } from "./library";
import { Icon, IconButton } from "./ui";

type Conn = { id: string; name: string; url: string; tools?: { name: string }[] };
type Report = { documents: number; created: number; updated: number; unchanged: number; collections: number; assets: number; links_rewritten: number; warnings: string[] };
export const setTheme = (t: string) => { if (t) { localStorage.setItem("x:theme", t); document.documentElement.dataset.theme = t; } else { localStorage.removeItem("x:theme"); delete document.documentElement.dataset.theme; } dispatchEvent(new Event("theme")); };

function Connectors() {
  const [l, set] = useState<Conn[]>([]), [name, setName] = useState(""), [url, setUrl] = useState(""), [key, setKey] = useState(""), [busy, setBusy] = useState(false), [open, setOpen] = useState(false), [got, setGot] = useState<Conn | null>(null);
  const load = () => api.get<{ connectors: Conn[] }>("/connectors").then((r) => set(r.connectors), complain); useEffect(() => { load(); }, []);
  return <section><h2>Connectors</h2><p class="lead">MCP servers that your published pages can use, once you allow specific tools on a page.</p>
    {l.length > 0 && <ul class="links">{l.map((c) => <li key={c.id}><div><b>{c.name}</b><small>{c.url}</small></div><button type="button" class="btn plain bad" onClick={() => api.del("/connectors/" + c.id).then(load, complain)}>Remove</button></li>)}</ul>}
    {got?.tools && <p class="fresh">Connected to {got.name}. It offers {got.tools.length ? got.tools.map((t) => t.name).join(", ") : "no tools"}.</p>}
    {open ? <form class="make" onSubmit={async (e) => { e.preventDefault(); setBusy(true); try { setGot(await api.post<Conn>("/connectors", { name: name.trim(), url: url.trim(), headers: key ? { Authorization: /\s/.test(key.trim()) ? key.trim() : "Bearer " + key.trim() } : {} })); setName(""); setUrl(""); setKey(""); setOpen(false); load(); } catch (x) { complain(x); } setBusy(false); }}>
      <label>Name<input value={name} placeholder="weather" onInput={(e) => setName(e.currentTarget.value)} /></label><label class="grow">MCP address<input type="url" value={url} placeholder="https://…/mcp" onInput={(e) => setUrl(e.currentTarget.value)} /></label><label>Key<input type="password" autocomplete="off" value={key} placeholder="If it needs one" onInput={(e) => setKey(e.currentTarget.value)} /></label>
      <button class="btn main" disabled={busy || !name.trim() || !url.trim()}>{busy ? "Connecting…" : "Connect"}</button></form> : <button type="button" class="btn" onClick={() => setOpen(true)}>Add a connector</button>}
  </section>;
}
function Move() {
  const [busy, setBusy] = useState(""), [r, setR] = useState<Report | null>(null);
  const bring = () => { const i = Object.assign(document.createElement("input"), { type: "file", accept: ".zip,application/zip" }); i.onchange = async () => { const f = i.files?.[0]; if (!f) return; setBusy("in"); setR(null); try { setR(await request("POST", "/import", { raw: f, type: "application/zip" }).then((x) => x.json())); loadColls(); } catch (e) { complain(e); } setBusy(""); }; i.click(); };
  return <section><h2>Bring in and back up</h2><p class="lead">Import a Markdown export from Outline, or any zip of Markdown files. Importing the same export again updates what changed and doesn't make copies.</p>
    <div class="acts"><button type="button" class="btn" disabled={!!busy} onClick={bring}>{busy === "in" ? "Importing…" : "Import a zip"}</button><button type="button" class="btn" disabled={!!busy} onClick={async () => { setBusy("out"); try { await download("/archive"); } catch (e) { complain(e); } setBusy(""); }}>{busy === "out" ? "Packing…" : "Download a full archive"}</button></div>
    {r && <div class="fresh"><p><b>{plural(r.documents, "document")}</b>: {r.created} new, {r.updated} updated, {r.unchanged} unchanged. {plural(r.collections, "collection")}, {plural(r.assets, "file")}, {plural(r.links_rewritten, "link")} now point here.</p>{r.warnings.length > 0 && <details><summary>{plural(r.warnings.length, "thing")} to check</summary><ul>{r.warnings.map((w) => <li>{w}</li>)}</ul></details>}</div>}
    <p class="fine">The archive holds everything, including history, comments and suggestions, so keep it private. It never contains links or keys.</p></section>;
}
export function Settings() {
  const who = use(me), [t, setT] = useState(localStorage.getItem("x:theme") ?? "");
  useEffect(() => { document.title = "Settings"; }, []);
  return <main class="settings"><header><IconButton icon="back" label="Back" onClick={() => history.length > 1 ? history.back() : go("/")} /><h1>Settings</h1></header>
    <Agents /><Connectors /><Move />
    <section><h2>Appearance</h2><div class="seg" role="radiogroup" aria-label="Theme">{[["", "Match this device"], ["light", "Light"], ["dark", "Dark"]].map(([k, n]) => <button type="button" role="radio" aria-checked={t === k} onClick={() => { setT(k); setTheme(k); }}>{n}</button>)}</div></section>
    <section><h2>Account</h2><p class="lead">Signed in as {who?.name || "the owner"}.</p><button type="button" class="btn" onClick={async () => { try { await fetch("/auth/logout", { method: "POST", credentials: "same-origin" }); } finally { await kvClear(); localStorage.removeItem("x:me"); location.href = "/"; } }}>Sign out</button><p class="fine">Signing out also clears the documents this browser keeps for offline use.</p></section>
  </main>;
}
export { copy, cx, Icon };
