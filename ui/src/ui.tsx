import type { ComponentChildren, JSX } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { copy, cx, use, toasts, toasts as T, ink, type Actor } from "./lib";

const paths: Record<string, string> = {
  assign: "M2 16v-1a4 4 0 0 1 4-4h3a4 4 0 0 1 4 4v1M7.5 8.5a3 3 0 1 1 0-6 3 3 0 1 1 0 6ZM13 7h5M15.5 4.5v5",
  library: "M3 5h14M3 10h14M3 15h9", write: "M4 16l.8-3.4L13.6 3.8a1.6 1.6 0 0 1 2.3 0l.3.3a1.6 1.6 0 0 1 0 2.3l-8.8 8.8L4 16z",
  search: "M9 15A6 6 0 1 0 9 3a6 6 0 0 0 0 12zM13.5 13.5 17 17", close: "M5 5l10 10M15 5L5 15", more: "M4.5 10h.01M10 10h.01M15.5 10h.01",
  talk: "M4 4h12a1 1 0 0 1 1 1v8a1 1 0 0 1-1 1H9l-4 3v-3H4a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1z", read: "M10 5.5C8.5 4.2 6 3.8 3 4v11c3-.2 5.5.2 7 1.5 1.5-1.3 4-1.7 7-1.5V4c-3-.2-5.5.2-7 1.5zM10 5.5V16.5",
  split: "M3 4h14v12H3zM10 4v12", check: "M4 10.5l4 4 8-9", back: "M12 4l-6 6 6 6", forward: "M8 4l6 6-6 6", up: "M4 12l6-6 6 6", down: "M4 8l6 6 6-6", plus: "M10 4v12M4 10h12",
  folder: "M3 5h5l1.5 2H17v9H3z", file: "M5 3h7l3 3v11H5zM12 3v3h3", trash: "M4 6h12M8 6V4h4v2M6 6l.7 10h6.6L14 6", clock: "M10 17a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM10 6v4l2.7 2", cog: "M4 6h6M14 6h2M4 14h2M10 14h6M12 4v4M8 12v4",
  bold: "M6 4h5a3 3 0 0 1 0 6H6zM6 10h6a3 3 0 0 1 0 6H6z", italic: "M12 4H9M11 16H8M11 4L9 16", link: "M8.5 11.5l3-3M7.5 9L5.7 10.8a2.5 2.5 0 0 0 3.5 3.5L11 12.5M12.5 11l1.8-1.8a2.5 2.5 0 0 0-3.5-3.5L9 7.5", mark: "M4 16h12M6 12l6-8 3 2-6 8H6z",
  clip: "M14.5 8.5l-5.6 5.6a2.4 2.4 0 0 1-3.4-3.4l6.4-6.4a3.6 3.6 0 0 1 5.1 5.1l-6.6 6.6a4.8 4.8 0 0 1-6.8-6.8L9 3.8", sound: "M4 8.5v3M7 6v8M10 3.5v13M13 6v8M16 8.5v3", play: "M6 4l10 6-10 6z",
  away: "M7 4H4v12h12v-3M10 10l6-6M11 4h5v5", copy: "M7 7h9v9H7zM4 13V4h9", download: "M10 3v9M6 9l4 4 4-4M4 16h12", eye: "M2.5 10S5 5 10 5s7.5 5 7.5 5-2.5 5-7.5 5-7.5-5-7.5-5zM10 12a2 2 0 1 0 0-4 2 2 0 0 0 0 4z",
};
export const Icon = ({ n, size = 18 }: { n: string; size?: number }) => <svg class="icon" width={size} height={size} viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width={n === "more" ? 2.4 : 1.5} stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d={paths[n]} /></svg>;

type B = { icon?: string; label: string; hint?: string; on?: boolean; quiet?: boolean; children?: ComponentChildren } & Omit<JSX.IntrinsicElements["button"], "label" | "icon">;
export function IconButton({ icon, label, hint, on, children, class: c, ...r }: B) {
  return <button type="button" class={cx("ib", on && "on", c as string)} aria-label={label} aria-pressed={on} data-tip={hint ? `${label}  ${hint}` : label} {...r}>{icon && <Icon n={icon} />}{children}</button>;
}

const focusable = 'button:not([disabled]),[href],input:not([disabled]),textarea,select,[tabindex="0"]';
export function Dialog({ title, onClose, children, wide, class: c }: { title: string; onClose: () => void; children: ComponentChildren; wide?: boolean; class?: string }) {
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const d = ref.current!, was = document.activeElement as HTMLElement | null;
    d.showModal();
    return () => { d.close(); if (was?.isConnected) was.focus({ preventScroll: true }); };
  }, []);
  return <dialog ref={ref} class={cx("dialog", wide && "wide", c)} aria-label={title} onCancel={(e) => { e.preventDefault(); onClose(); }} onPointerDown={(e) => { if (e.target === ref.current) onClose(); }}>
    <div class="dialog-in"><header><h2>{title}</h2><IconButton icon="close" label="Close" onClick={onClose} /></header>{children}</div>
  </dialog>;
}

export type Item = { label: string; hint?: string; run: () => void; bad?: boolean; off?: boolean; checked?: boolean } | null;
export function Menu({ items, icon = "more", label, tip = label, children, align = "right", class: c }: { items: () => Item[]; icon?: string; label: string; tip?: string; children?: ComponentChildren; align?: "left" | "right"; class?: string }) {
  const [open, setOpen] = useState(false), box = useRef<HTMLDivElement>(null), btn = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    const q = () => [...box.current?.querySelectorAll<HTMLElement>("[role^=menuitem]:not([aria-disabled=true])") ?? []];
    q()[0]?.focus();
    const down = (e: Event) => { if (!box.current?.contains(e.target as Node) && !btn.current?.contains(e.target as Node)) setOpen(false); };
    const key = (e: KeyboardEvent) => {
      const l = q(), i = l.indexOf(document.activeElement as HTMLElement);
      if (e.key === "Escape") { e.stopPropagation(); setOpen(false); btn.current?.focus(); }
      else if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); l[(i + (e.key === "ArrowDown" ? 1 : -1) + l.length) % l.length]?.focus(); }
      else if (e.key === "Tab") setOpen(false);
    };
    addEventListener("pointerdown", down); addEventListener("keydown", key, true); addEventListener("blur", down);
    return () => { removeEventListener("pointerdown", down); removeEventListener("keydown", key, true); removeEventListener("blur", down); };
  }, [open]);
  return <div class={cx("menu-w", c)}>
    <button ref={btn} type="button" class={children ? "menu-b" : "ib"} aria-label={label} aria-haspopup="menu" aria-expanded={open} data-tip={children || open ? undefined : tip} onClick={() => setOpen(!open)}>{children ?? <Icon n={icon} />}</button>
    {open && <div ref={box} class={cx("menu", align)} role="menu" aria-label={label}>{items().map((x, i) => x ? <button type="button" key={i} role={x.checked === undefined ? "menuitem" : "menuitemcheckbox"} aria-checked={x.checked} aria-disabled={x.off} class={cx(x.bad && "bad")} onClick={() => { if (x.off) return; setOpen(false); x.run(); }}><span>{x.label}</span>{x.checked ? <Icon n="check" size={15} /> : x.hint && <kbd>{x.hint}</kbd>}</button> : <hr key={i} />)}</div>}
  </div>;
}

export function CopyField({ value, label, secret }: { value: string; label: string; secret?: boolean }) {
  const [done, set] = useState(false);
  return <div class="copyf"><input name={label} readOnly value={value} aria-label={label} onFocus={(e) => e.currentTarget.select()} spellcheck={false} class={cx(secret && "mono")} />
    <button type="button" class="btn" onClick={async () => { await copy(value); set(true); setTimeout(() => set(false), 1600); }}>{done ? "Copied" : "Copy"}</button></div>;
}
export const Who = ({ a }: { a: Actor }) => <span class="who" title={a.handle?"@"+a.handle+(a.session_id?"/"+a.session_id:""):undefined} style={{ "--ink": ink(a) } as any}><i aria-hidden="true">{a.name.trim()[0]?.toUpperCase() ?? "?"}</i>{a.name}{a.kind === "agent" && <small>agent</small>}</span>;

export function Toasts() {
  const l = use(toasts);
  return <div class="toasts" role="status" aria-live="polite">{l.map((t) => <div key={t.id} class={cx("toast", t.bad && "bad")}><span>{t.text}</span>{t.act && <button type="button" onClick={() => { t.act!.run(); T.set(T.get().filter((x) => x !== t)); }}>{t.act.label}</button>}<button type="button" aria-label="Dismiss" onClick={() => T.set(T.get().filter((x) => x !== t))}><Icon n="close" size={14} /></button></div>)}</div>;
}

// A text box that grows with its words and sends on ⌘⏎.
export function Grow({ value, onInput, onSend, onEscape, focus, placeholder, label }: { value: string; onInput: (v: string) => void; onSend?: () => void; onEscape?: () => void; focus?: boolean; placeholder?: string; label: string }) {
  const r = useRef<HTMLTextAreaElement>(null);
  const fit = () => { const t = r.current!; t.style.height = "0"; t.style.height = t.scrollHeight + 2 + "px"; };
  useLayoutEffect(fit, [value]);
  useLayoutEffect(() => { if (focus) { r.current!.focus({ preventScroll: true }); r.current!.setSelectionRange(value.length, value.length); } }, []);
  return <textarea ref={r} rows={1} value={value} placeholder={placeholder} aria-label={label} onInput={(e) => onInput(e.currentTarget.value)} onKeyDown={(e) => {
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) { e.preventDefault(); onSend?.(); } else if (e.key === "Escape") { e.stopPropagation(); onEscape?.(); }
  }} />;
}
export const media = (q: string) => { const m = matchMedia(q); return { use: () => { const [v, s] = useState(m.matches); useEffect(() => { const f = () => s(m.matches); m.addEventListener("change", f); f(); return () => m.removeEventListener("change", f); }, []); return v; }, get: () => m.matches }; };
export const roomy = media("(min-width: 1180px)"), narrow = media("(max-width: 760px)");
export { focusable };
