import { render } from "preact";
import { useEffect, useState } from "preact/hooks";
import { api, Cell, go, keys, kvSet, link, me, offline, place, Refused, say, use, type Me } from "./lib";
import { Session, sweep, whenCreated } from "./session";
import { Desktop, prepare, shell, type Room } from "./doc";
import { Crumb, Library } from "./library";
import { Workspace, inWorkspace } from "./workspace";
import { Settings } from "./settings";
import { IconButton, narrow, Toasts } from "./ui";

const theme = localStorage.getItem("x:theme"); if (theme) document.documentElement.dataset.theme = theme;
const room = new Cell<Room | null>(null), failed = new Cell<{ title: string; text: string } | null>(null), signedOut = new Cell(false);
let docOf: string | null = null; // the document a share link opens
let opening = "";

async function openRoute(path: string) {
  const id = link ? docOf : path.match(/^\/d\/([\w-]+)/)?.[1] ?? null;
  if (path.startsWith("/settings") || inWorkspace(path)) {opening="";return;}
  if (link && !id) return;
  const now = room.get();
  if (now && (id ? now.s.id === id : !now.s.created && !now.s.text)) { failed.set(null); return; }
  if (id && opening === id) return;
  const p = prepare();
  if (!id) { opening = ""; swap(p.bind(Session.blank(p.ext))); return; }
  opening = id;
  try {
    // The previous document finishes saving on its own; opening the next one doesn't wait for it.
    const s = await Session.open(id, p.ext); if (opening !== id) { s.close(); return; }
    swap(p.bind(s));
  } catch (e) {
    if (opening !== id) return;
    if (e instanceof Refused && e.status === 401) { signedOut.set(true); return; }
    if (!(e instanceof Refused) && !offline(e)) console.error(e);
    leave(); failed.set(!(e instanceof Refused) && !offline(e) ? { title: "This document didn't open", text: "Something went wrong in this browser. Your words on the server are untouched. Try reloading." } : offline(e) ? { title: "You're offline", text: "This document hasn't been opened in this browser before, so there is no copy to show. New documents still work." } : { title: "There is no document here", text: "It may have been removed, or it may belong to someone else." });
  } finally { if (opening === id) opening = ""; }
}
function leave() { const old = room.get(); room.set(null); old?.s.close(); }
function swap(r: Room) { const old = room.get(); failed.set(null); room.set(r); old?.s.close(); }
whenCreated((id) => { if (!link && room.get()?.s.id === id) go("/d/" + id, true); });

function App() {
  const path = use(place), r = use(room), bad = use(failed), out = use(signedOut), who = use(me), [lib, setLib] = useState(false), slim = narrow.use();
  useEffect(() => { openRoute(path); }, [path]);
  const blank = () => { const now = room.get(); if (now && !now.s.created && !now.s.text) now.s.view?.focus(); else if (place.get() === "/") openRoute("/"); else go("/"); };
  shell.library = () => setLib((x) => !x);
  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      const m = e.metaKey || e.ctrlKey; if (document.querySelector("dialog[open]")||inWorkspace(place.get())||place.get().startsWith("/settings")) return;
      if (m && !e.shiftKey && !e.altKey && (e.key === "k" || e.key === "\\") && !link) { e.preventDefault(); setLib((x) => !x); }
      else if (m && e.key === "." && room.get()) { e.preventDefault(); shell.focus(); }
      else if (m && e.key === "Enter" && !e.defaultPrevented && room.get() && !(e.target as Element)?.closest?.("textarea,input")) { e.preventDefault(); shell.preview(); }
    };
    const od = (e: Event) => { if (!link) go("/d/" + (e as CustomEvent).detail); else say("That document isn't part of this link."); };
    addEventListener("keydown", k); addEventListener("open-doc", od); return () => { removeEventListener("keydown", k); removeEventListener("open-doc", od); };
  }, []);
  if (out) return <SignIn />;
  if (!link && inWorkspace(path)) return <><Workspace path={path} writing={r?.s.created?"/d/"+r.s.id:"/"}/><Toasts/></>;
  if (path.startsWith("/settings")) return <><Settings /><Toasts /></>;
  return <>
    {!link && who?.role !== "view" && <div class="top left"><IconButton icon="library" label="Library" hint={keys("Mod-K")} data-library on={lib} onClick={() => setLib(!lib)} />{r?.s.created !== false && <IconButton icon="write" label="New document" onClick={blank} />}{r && !bad && !slim && <Crumb s={r.s} />}</div>}
    {link && r && <LinkNote r={r} />}
    {bad ? <main class="lost"><h1>{bad.title}</h1><p>{bad.text}</p>{!link && <button type="button" class="btn main" onClick={() => { failed.set(null); go("/"); openRoute("/"); }}>Start a new document</button>}</main>
      : r ? <Desktop key={r.s.id} room={r} libraryOpen={lib} /> : null}
    {lib && !link && <Library current={r?.s.id ?? ""} onClose={() => { setLib(false); room.get()?.s.view?.focus(); }} onNew={blank} />}
    <Toasts />
  </>;
}
const LinkNote = ({ r }: { r: Room }) => { const i = use(r.s.info); return <div class="top left"><span class="linknote">{i.role === "edit" ? "Can edit" : i.role === "comment" ? "Can comment" : "Reading copy"}</span></div>; };
const SignIn = () => <main class="lost"><h1>Exemplar</h1><p>Sign in to open your writing.</p><a class="btn main" href={"/auth/login?next=" + encodeURIComponent(location.pathname+location.search)}>Sign in</a>{room.get()?.s.text && <p class="fine">What you just wrote is kept in this browser and will be saved once you're in.</p>}</main>;

async function boot() {
  const known = localStorage.getItem("x:me"); if (known && !link) try { me.set(JSON.parse(known)); } catch {}
  render(<App />, document.getElementById("app")!);
  try {
    const m = await api.get<Me>("/me");
    me.set(m); if (!link) localStorage.setItem("x:me", JSON.stringify(m));
    if (link) { docOf = m.doc_id; kvSet("link:" + link, docOf); await openRoute(place.get()); }
    else { const n = await sweep(room.get()?.s.id ?? ""); if (n) say(n === 1 ? "Words from an earlier session were saved." : `Unsent words in ${n} documents were saved.`); }
  } catch (e) {
    if (e instanceof Refused && e.status === 401 || link && e instanceof Refused) {
      if (link) failed.set({ title: "This link doesn't work", text: "It may have expired, or its author may have turned it off. Ask them for a new one." });
      else { localStorage.removeItem("x:me"); await room.get()?.s.close(); signedOut.set(true); }
    } else if (link) failed.set({ title: "Can't reach the server", text: "Check your connection and reload the page." });
  }
}
addEventListener("online", () => { if (!link && !signedOut.get()) sweep(room.get()?.s.id ?? "").catch(() => {}); });
boot();
if ("serviceWorker" in navigator && !link) navigator.serviceWorker.register("/sw.js").catch(() => {});
