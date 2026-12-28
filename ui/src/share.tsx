import { useEffect, useState } from "preact/hooks";
import { api, ago, bytes, complain, copy, cx, download, plural, say, use, me, type Role } from "./lib";
import type { Session } from "./session";
import { CopyField, Dialog, Icon } from "./ui";

type Link = { id: string; role: Role; label: string; url: string; mcp_url: string; expires_at: string | null; revoked_at: string | null; created_at: string; last_used_at: string | null };
type Page = { slug: string | null; url: string; audience: "anyone" | "signed-in" | "owner"; version: number | null; capabilities: Record<string, any>; views: number; visitors: number };
const can: Record<string, string> = { view: "read", comment: "read, comment and suggest", edit: "read, comment and edit" };
const gone = (l: Link) => !!l.revoked_at || !!l.expires_at && +new Date(l.expires_at) < Date.now();

export function Share({ s, onClose }: { s: Session; onClose: () => void }) {
  const [tab, set] = useState<"invite" | "page">("invite");
  return <Dialog title="Share" onClose={onClose} class="share">
    <div class="seg" role="tablist"><button type="button" role="tab" aria-selected={tab === "invite"} onClick={() => set("invite")}>Work on it together</button><button type="button" role="tab" aria-selected={tab === "page"} onClick={() => set("page")}>Show the finished page</button></div>
    {tab === "invite" ? <Invite s={s} /> : <Publish s={s} />}
  </Dialog>;
}

function Invite({ s }: { s: Session }) {
  const [links, set] = useState<Link[] | null>(null), [role, setRole] = useState<Role>("comment"), [days, setDays] = useState("7"), [label, setLabel] = useState(""), [fresh, setFresh] = useState<Link | null>(null), [busy, setBusy] = useState(false);
  const load = () => api.get<{ links: Link[] }>(`/docs/${s.id}/links`).then((r) => set(r.links), complain);
  useEffect(() => { s.flush().then(load); }, []);
  const make = async () => { setBusy(true); try { const l = await api.post<Link>(`/docs/${s.id}/links`, { role, label: label.trim(), expires_in: days ? +days * 86400 : undefined }); setFresh(l); setLabel(""); await copy(l.url); say("Link copied."); load(); } catch (e) { complain(e); } setBusy(false); };
  const revoke = async (l: Link) => { try { await api.del(`/docs/${s.id}/links/${l.id}`); if (fresh?.id === l.id) setFresh(null); load(); say("Link turned off. Anyone using it has been disconnected."); } catch (e) { complain(e); } };
  const live = links?.filter((l) => !gone(l)) ?? [], past = links?.filter(gone) ?? [];
  return <div class="pane">
    <p class="lead">One link works for a person in a browser and for an agent. It reaches this document and nothing else.</p>
    <form class="make" onSubmit={(e) => { e.preventDefault(); make(); }}>
      <label>They can<select value={role} onChange={(e) => setRole(e.currentTarget.value as Role)}><option value="view">Read</option><option value="comment">Comment and suggest</option><option value="edit">Edit</option></select></label>
      <label>Works for<select value={days} onChange={(e) => setDays(e.currentTarget.value)}><option value="1">A day</option><option value="7">A week</option><option value="30">A month</option><option value="">Until I turn it off</option></select></label>
      <label class="grow">Who it's for<input value={label} placeholder="Optional" maxLength={80} onInput={(e) => setLabel(e.currentTarget.value)} /></label>
      <button class="btn main" disabled={busy || !links}>Create link</button>
    </form>
    {fresh && <div class="fresh"><CopyField value={fresh.url} label="Share link" /><p class="note">Send it to a person, or paste it to an agent with a request such as “review this draft”. An agent that opens it gets instructions and the current text. For a tool that takes an MCP address: <button type="button" class="ln" onClick={() => copy(fresh.mcp_url).then(() => say("MCP address copied."))}>copy MCP address</button></p></div>}
    {live.length > 0 && <ul class="links">{live.map((l) => <li key={l.id}><div><b>{l.label || (l.role === "edit" ? "Edit link" : l.role === "comment" ? "Review link" : "Reading link")}</b><small>Can {can[l.role]}. {l.expires_at ? "Until " + new Date(l.expires_at).toLocaleDateString(undefined, { day: "numeric", month: "short" }) : "No end date"}. {l.last_used_at ? "Used " + ago(l.last_used_at) : "Not used yet"}.</small></div><button type="button" class="btn plain" onClick={() => copy(l.url).then(() => say("Link copied."))}>Copy</button><button type="button" class="btn plain bad" onClick={() => revoke(l)}>Turn off</button></li>)}</ul>}
    {past.length > 0 && <details><summary>{plural(past.length, "link")} no longer working</summary><ul class="links">{past.map((l) => <li key={l.id}><div><b>{l.label || "Link"}</b><small>{l.revoked_at ? "Turned off " + ago(l.revoked_at) : "Ended " + ago(l.expires_at!)}</small></div></li>)}</ul></details>}
    <p class="fine">Turning a link off stops reading and writing at once, including for anyone connected now. It can't take back what was already copied or downloaded, or what an agent has already read.</p>
  </div>;
}

const CAPS: [string, string, string][] = [
  ["comments", "Reader comments", "Readers can select a passage and leave a comment. It arrives in this document's feedback."],
  ["db", "Shared data", "Figures can save rows that all visitors see, for votes, scores or notes."],
  ["room", "Live room", "Figures can show who is here and pass messages between visitors."],
  ["user", "Visitor names", "Figures can read the name a visitor gave."],
  ["assets", "Uploads", "Visitors can upload files through a figure."],
  ["downloads", "Downloads", "Figures can save a file to the visitor's device."],
  ["sample", "Ask Claude", "Figures can send prompts to a model using this server's key."],
];
function Publish({ s }: { s: Session }) {
  const [p, set] = useState<Page | null>(null), [cons, setCons] = useState<{ name: string }[]>([]), [tools, setTools] = useState<Record<string, string>>({}), [slug, setSlug] = useState(""), [busy, setBusy] = useState(""), v = use(s.version), who = use(me);
  const take = (x: Page) => { set(x); setSlug(x.slug ?? ""); setTools(Object.fromEntries((x.capabilities?.connectors ?? []).map((c: any) => [c.connector, c.tools.join(", ")]))); };
  useEffect(() => { s.flush().then(() => api.get<Page>(`/docs/${s.id}/page`)).then(take, complain); api.get<{ connectors: { name: string }[] }>("/connectors").then((r) => setCons(r.connectors), () => {}); }, []);
  const put = async (b: any, msg?: string) => { setBusy("save"); try { await s.flush(); take(await api.put<Page>(`/docs/${s.id}/page`, b)); if (msg) say(msg); } catch (e) { complain(e); if (p) take(p); } setBusy(""); };
  const get = async (f: string) => { setBusy(f); try { await s.flush(); const w = await download(`/docs/${s.id}/export?format=${f}`); if (w.length) say(w.length === 1 ? w[0] : `${w[0]} And ${plural(w.length - 1, "more note")}, listed in the download.`); } catch (e) { complain(e); } setBusy(""); };
  const downloads = <section><h3>Take it with you</h3><p class="note">The website works from any static host or folder, without this server. Neither download includes comments, suggestions or links.</p><div class="acts"><button type="button" class="btn" disabled={!!busy} onClick={() => get("site")}>{busy === "site" ? "Packing…" : "Download website"}</button><button type="button" class="btn" disabled={!!busy} onClick={() => get("markdown")}>{busy === "markdown" ? "Packing…" : "Download Markdown"}</button></div></section>;
  if (!p) return <div class="pane"><p class="empty">Opening…</p></div>;
  if (!p.slug) return <div class="pane"><p class="lead">Give the finished piece an address. Readers see only the page and its figures: no drafts, comments or history.</p>
    <div class="acts"><button type="button" class="btn main" disabled={!!busy} onClick={() => put({ audience: "anyone" }, "The page is up.")}>Publish for anyone with the address</button><button type="button" class="btn" disabled={!!busy} onClick={() => put({ audience: "owner" })}>Set up privately first</button></div>
    <p class="fine">“Anyone” means anyone who can reach this server. On a Tailscale address, that is people on your tailnet.</p>{downloads}</div>;
  const caps = p.capabilities ?? {}, cap = (k: string, on: any) => { const c = { ...caps }; if (on) c[k] = on; else delete c[k]; put({ capabilities: c }); };
  const saveTools = (name: string, t: string) => { const l = [...(caps.connectors ?? []).filter((c: any) => c.connector !== name)], names = t.split(/[\s,]+/).filter(Boolean); if (names.length) l.push({ connector: name, tools: names }); cap("connectors", l.length ? l : null); };
  return <div class="pane">
    <div class="addr"><CopyField value={p.url} label="Page address" /><a class="btn" href={p.url} target="_blank" rel="noopener">Open</a></div>
    <p class="note">{plural(p.views, "view")} from {plural(p.visitors, "person", "people")}.</p>
    <section class="opts">
      <label>Who can open it<select value={p.audience} disabled={!!busy} onChange={(e) => put({ audience: e.currentTarget.value })}><option value="anyone">Anyone with the address</option><option value="signed-in">People who sign in</option><option value="owner">Only me</option></select></label>
      <label>What they see<select value={p.version === null ? "live" : "fixed"} disabled={!!busy} onChange={(e) => put({ version: e.currentTarget.value === "live" ? null : v })}><option value="fixed">The version I publish</option><option value="live">Always the latest draft</option></select></label>
      <form onSubmit={(e) => { e.preventDefault(); if (slug !== p.slug) put({ slug }, "Address changed. The old one no longer works."); }}><label>Address ending<span class="inl"><input value={slug} spellcheck={false} onInput={(e) => setSlug(e.currentTarget.value)} />{slug !== p.slug && <button class="btn" disabled={!!busy}>Change</button>}</span></label></form>
    </section>
    {p.version !== null && p.version !== v && <div class="upd"><span>The draft has changed since you published.</span><button type="button" class="btn main" disabled={!!busy} onClick={() => put({ version: v }, "Readers now see the current version.")}>Publish the changes</button></div>}
    <section><h3>What the page may do</h3><p class="note">Figures reach these through <code>window.exemplar.use(name)</code>. Anything left off is unavailable to them.</p>
      {CAPS.filter((c) => c[0] !== "sample" || who?.sample).map(([k, n, d]) => <label class="cap" key={k}><input type="checkbox" checked={!!caps[k]} disabled={!!busy} onChange={(e) => cap(k, e.currentTarget.checked)} /><span><b>{n}</b><small>{d}{k === "sample" && " Every visitor who uses it spends from your account, up to 20 requests a minute."}</small></span></label>)}
      {cons.map((c) => <div class="cap con" key={c.name}><Icon n="link" /><span><b>{c.name}</b><small>Tools this page may call as you, separated by commas. Visitors see the results.</small><input value={tools[c.name] ?? ""} placeholder="None" aria-label={"Tools allowed on " + c.name} spellcheck={false} onInput={(e) => setTools({ ...tools, [c.name]: e.currentTarget.value })} onBlur={(e) => { const was = (caps.connectors ?? []).find((x: any) => x.connector === c.name)?.tools.join(", ") ?? ""; if (e.currentTarget.value !== was) saveTools(c.name, e.currentTarget.value); }} /></span></div>)}
      {!cons.length && <p class="note">To let a page use a connector, add one in <a href="/settings">Settings</a>.</p>}
    </section>
    {downloads}
    <section><button type="button" class="btn plain bad" disabled={!!busy} onClick={async () => { try { await api.del(`/docs/${s.id}/page`); take({ slug: null } as any); say("The page has been taken down."); } catch (e) { complain(e); } }}>Take the page down</button><p class="fine">Taking it down stops the address at once. Copies people already saved stay with them.</p></section>
  </div>;
}
export { bytes, cx };
