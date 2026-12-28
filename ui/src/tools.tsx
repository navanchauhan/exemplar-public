import { useEffect, useLayoutEffect, useRef } from "preact/hooks";
import type { EditorView } from "@codemirror/view";
import { Cell, keys, use } from "./lib";
import { makeLink, wrap } from "./editor";
import type { Room } from "./doc";
import { IconButton } from "./ui";

// The small bar that appears by a selection.
const at = new Cell<{ from: number; to: number } | null>(null);
let timer: any, down = false;
addEventListener("pointerdown", () => { down = true; }, true);
addEventListener("pointerup", () => { down = false; }, true);
export function onSelection(r: Room, v: EditorView) {
  clearTimeout(timer);
  const s = v.state.selection.main, ok = !s.empty && v.hasFocus && (r.s.canComment || r.s.canEdit) && v.state.sliceDoc(s.from, Math.min(s.to, s.from + 200)).trim();
  if (!ok) { at.set(null); return; }
  const show = () => { if (down) { timer = setTimeout(show, 80); return; } const n = v.state.selection.main; if (r.s.view === v && !n.empty) at.set({ from: n.from, to: n.to }); };
  timer = setTimeout(show, at.get() ? 0 : 180);
}
export function Tools({ room }: { room: Room }) {
  const a = use(at), box = useRef<HTMLDivElement>(null), draft = use(room.desk.draft), s = room.s;
  useEffect(() => () => at.set(null), [room]);
  useLayoutEffect(() => {
    const el = box.current, v = s.view; if (!el || !v || !a) return;
    const lay = () => {
      const c = v.coordsAtPos(a.from, 1), d = v.coordsAtPos(a.to, -1), touch = matchMedia("(pointer: coarse)").matches; if (!c && !d) { el.style.visibility = "hidden"; return; }
      const w = el.offsetWidth, h = el.offsetHeight, top = c ? c.top - h - 8 : -1, below = d ? d.bottom + (touch ? 28 : 8) : innerHeight - h - 12, y = !touch && top > 56 ? top : Math.min(below, innerHeight - h - 12), x = c && d && Math.abs(c.top - d.top) < 4 ? (c.left + d.left) / 2 : (c ?? d!).left + 60;
      el.style.visibility = ""; el.style.transform = `translate(${Math.round(Math.max(8, Math.min(innerWidth - w - 8, x - w / 2)))}px, ${Math.round(Math.max(8, y))}px)`;
    };
    lay(); const sc = v.dom.closest(".writing")!; sc.addEventListener("scroll", lay, { passive: true }); addEventListener("resize", lay);
    return () => { sc.removeEventListener("scroll", lay); removeEventListener("resize", lay); };
  });
  if (!a || draft) return null;
  const run = (f: (v: EditorView) => any) => (e: Event) => { e.preventDefault(); f(s.view!); };
  const p = { onPointerDown: (e: Event) => e.preventDefault(), onMouseDown: (e: Event) => e.preventDefault() };
  return <div class="tools" ref={box} role="toolbar" aria-label="Selection" {...p}>
    {s.canEdit && <><IconButton icon="bold" label="Bold" hint={keys("Mod-B")} onClick={run(wrap("**"))} /><IconButton icon="italic" label="Italic" hint={keys("Mod-I")} onClick={run(wrap("*"))} /><IconButton icon="link" label="Link" hint={keys("Mod-Shift-K")} onClick={run(makeLink)} /><IconButton icon="mark" label="Highlight" hint={keys("Mod-Shift-H")} onClick={run(wrap("=="))} />{s.canComment && <i />}</>}
    {s.canComment && s.created && <><button type="button" onClick={() => { at.set(null); room.desk.compose("comment"); }}>Comment</button><button type="button" onClick={() => { at.set(null); room.desk.compose("suggest"); }}>Suggest</button></>}
  </div>;
}
