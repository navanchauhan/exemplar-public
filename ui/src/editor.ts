import { answer, liveUrl, mayPress, tie, untie, want } from "./live";
import { EditorSelection, EditorState, Prec, StateEffect, StateField, type Extension, type Range, type Text } from "@codemirror/state";
import { Decoration, EditorView, ViewPlugin, WidgetType, drawSelection, dropCursor, keymap, placeholder, type DecorationSet, type KeyBinding, type ViewUpdate } from "@codemirror/view";
import { defaultKeymap, history, historyKeymap, indentLess, indentMore } from "@codemirror/commands";
import { markdown, markdownKeymap, markdownLanguage } from "@codemirror/lang-markdown";
import { HighlightStyle, LanguageDescription, syntaxHighlighting, syntaxTree } from "@codemirror/language";
import { closeSearchPanel, highlightSelectionMatches, openSearchPanel, search, searchKeymap } from "@codemirror/search";
import { autocompletion, completionKeymap, type Completion, type CompletionContext } from "@codemirror/autocomplete";
import { tags as t } from "@lezer/highlight";
import type { Session, Peer } from "./session";
import { api, bytes, ink, newId, plural, request, say, complain, type Actor, type Feedback, type Meta, type Proposal, type Thread } from "./lib";

// --- effects the app sends in ---
export type Mark = { id: string; from: number; to: number; color: string; kind: "note" | "cut" | "stale"; add?: string };
export const setMarks = StateEffect.define<Mark[]>();
export const setActive = StateEffect.define<string | null>();
export const setPeers = StateEffect.define<Peer[]>();
export const redraw = StateEffect.define<null>();

// --- mathematics ---
let temml: any = null, asked = false;
const views = new Set<EditorView>(); // open editors, told once the typesetter has loaded
const watching = ViewPlugin.fromClass(class { constructor(readonly v: EditorView) { views.add(v); } destroy() { views.delete(this.v); } });
export function math() {
  if (temml || asked) return temml;
  asked = true;
  import("temml").then((m) => { temml = (m as any).default ?? m; for (const v of views) v.dispatch({ effects: redraw.of(null) }); }).catch(() => { asked = false; });
  return null;
}
class MathWidget extends WidgetType {
  constructor(readonly tex: string, readonly block: boolean) { super(); }
  eq(o: MathWidget) { return o.tex === this.tex && o.block === this.block; }
  toDOM() {
    const e = document.createElement(this.block ? "div" : "span"); e.className = this.block ? "cm-mathblock" : "cm-math";
    try { math().render(this.tex, e, { displayMode: this.block, throwOnError: false }); } catch { e.textContent = this.tex; }
    if (!e.firstChild) e.textContent = "∅";
    return e;
  }
  ignoreEvent() { return false; }
}

// --- images and figures, shown above their own caption line ---
const blobs = new Map<string, Promise<string>>();
const blobURL = (s: Session, path: string, sha: string) => { let p = blobs.get(sha); if (!p) blobs.set(sha, (p = request("GET", `/docs/${s.id}/files/${path.split("/").map(encodeURIComponent).join("/")}`).then(async (r) => URL.createObjectURL(new Blob([await r.arrayBuffer()], { type: s.info.get().files.find((f) => f.path === path)?.mime ?? "" }))))); return p; };
const frames = new Map<Window, HTMLIFrameElement>();
export const theme = () => (document.documentElement.dataset.theme || (matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light"));
export const paint = (w: Window) => w.postMessage({ x: 1, t: "theme", theme: theme() }, "*");
addEventListener("message", (e) => {
  const f = e.source && frames.get(e.source as Window);
  if (!f || e.data?.x !== 1) return;
  if (e.data.t === "size") { const h = Math.min(Math.max(e.data.h, 24), 2400); if (Math.abs(parseFloat(f.style.height) - h) > 1) { f.style.height = h + "px"; f.dispatchEvent(new CustomEvent("sized", { bubbles: true })); } }
  if (e.data.t === "ready") paint(e.source as Window);
  if (e.data.t === "call") answer(f, e.data);
  if (e.data.t === "want" && e.data.name === "work") want(f);
  if (e.data.t === "key" && mayPress(f)) { f.blur(); dispatchEvent(new KeyboardEvent("keydown", { key: e.data.key, metaKey: e.data.meta, ctrlKey: e.data.meta, shiftKey: e.data.shift, cancelable: true })); }
});
const grants = new WeakMap<Session, { key: string; url: Promise<string> }>();
export function previewBase(s: Session): Promise<string> {
  const key = JSON.stringify(s.info.get().files.map((f) => f.path + f.sha256));
  const g = grants.get(s);
  if (g?.key === key) return g.url;
  const url = api.post<{ url: string }>(`/docs/${s.id}/render`).then((r) => r.url);
  url.catch(() => grants.delete(s));
  grants.set(s, { key, url });
  return url;
}
const forget = (f: HTMLIFrameElement) => { untie(f); if (f.contentWindow) frames.delete(f.contentWindow); };
export function figureFrame(url: string, title: string, height = "120px") {
  const f = document.createElement("iframe");
  f.setAttribute("sandbox", "allow-scripts allow-forms allow-popups allow-modals allow-downloads allow-pointer-lock");
  f.allow = "fullscreen"; f.title = title; f.src = url; f.style.height = height; f.loading = "lazy";
  f.addEventListener("load", () => { frames.set(f.contentWindow!, f); paint(f.contentWindow!); });
  requestAnimationFrame(() => f.contentWindow && frames.set(f.contentWindow, f));
  return f;
}
const CODE = /\.(js|mjs|ts|jsx|tsx|html|stl|glb|gltf)$/i, MOVIE = /\.(mp4|webm|mov)$/i, SOUND = /\.(mp3|m4a|wav|ogg)$/i;
class MediaWidget extends WidgetType {
  readonly key: string;
  constructor(readonly s: Session, readonly path: string, readonly alt: string, readonly attrs: string, readonly wide: boolean) {
    super();
    const f = s.info.get().files.find((x) => x.path === path);
    // A figure may import other files, so any change to the attached files can change it.
    this.key = [path, attrs, f?.sha256, CODE.test(path) ? s.filesAt.get() : 0].join("|");
  }
  eq(o: MediaWidget) { return o.key === this.key && o.s === this.s; }
  get estimatedHeight() { return parseInt(this.attrs.match(/height=["']?(\d+)/)?.[1] ?? "") || 260; }
  toDOM(view: EditorView) {
    const box = document.createElement("div"); box.className = "cm-media" + (this.wide ? " wide" : "");
    const file = this.s.info.get().files.find((x) => x.path === this.path), remote = /^(https?:)?\/\//.test(this.path);
    const note = (m: string) => { const p = document.createElement("p"); p.className = "cm-missing"; p.textContent = m; box.append(p); view.requestMeasure(); };
    const grow = () => view.requestMeasure();
    if (CODE.test(this.path) && !remote) {
      if (!file) { note(`${this.path} is not attached to this document.`); return box; }
      const h = this.attrs.match(/height=["']?([\w.%]+)/)?.[1] ?? "";
      previewBase(this.s).then((u) => {
        let now: HTMLIFrameElement | undefined;
        const show = () => {
          if (now && !box.isConnected) return;
          const live = liveUrl(this.s), base = live || u;
          const f = figureFrame(`${base}?figure=${encodeURIComponent(this.path)}${h ? "&height=" + encodeURIComponent(h) : ""}`, this.alt || this.path, now?.style.height || this.estimatedHeight + "px");
          if (live) { f.setAttribute("sandbox", "allow-scripts allow-pointer-lock"); f.allow = ""; }
          f.addEventListener("sized", grow); if (now) { forget(now); now.remove(); } box.prepend(f); now = f; tie(this.s, f, show); grow();
        };
        show();
      }, () => note("The preview needs a connection."));
      if (/\.(js|mjs|ts|jsx|tsx|html)$/i.test(this.path)) {
        const b = document.createElement("button"); b.type = "button"; b.className = "cm-open"; b.textContent = this.s.canEdit ? "Edit code" : "View code";
        b.onclick = () => view.dom.dispatchEvent(new CustomEvent("open-file", { bubbles: true, detail: this.path })); box.append(b);
      }
      return box;
    }
    if (!file && !remote && !/^data:/.test(this.path)) { note(`${this.path || "This image"} is not attached to this document.`); return box; }
    const e = MOVIE.test(this.path) ? Object.assign(document.createElement("video"), { controls: true, playsInline: true }) : SOUND.test(this.path) ? Object.assign(document.createElement("audio"), { controls: true }) : Object.assign(document.createElement("img"), { alt: this.alt, referrerPolicy: "no-referrer" });
    e.addEventListener("load", grow); e.addEventListener("loadedmetadata", grow);
    e.addEventListener("error", () => { e.remove(); note(remote ? "This file could not be loaded from its address." : `${this.path} could not be shown.`); });
    const w = this.attrs.match(/(?:width=["']?|=)(\d+)/)?.[1]; if (w) e.style.width = w + "px";
    if (file) blobURL(this.s, this.path, file.sha256).then((u) => (e.src = u), () => note("This file needs a connection.")); else e.src = this.path;
    box.append(e);
    return box;
  }
  destroy(dom: HTMLElement) { const f = dom.querySelector("iframe"); if (f) forget(f); }
  ignoreEvent() { return true; }
}
class ChipWidget extends WidgetType {
  constructor(readonly label: string, readonly detail: string, readonly at: number) { super(); }
  eq(o: ChipWidget) { return o.label === this.label && o.detail === this.detail && o.at === this.at; }
  toDOM(view: EditorView) {
    const d = document.createElement("div"); d.className = "cm-chip";
    const b = document.createElement("button"); b.type = "button"; b.append(this.label);
    const s = document.createElement("span"); s.textContent = this.detail; b.append(s);
    b.onclick = () => { view.dispatch({ selection: { anchor: this.at }, scrollIntoView: true }); view.focus(); };
    d.append(b); return d;
  }
  ignoreEvent() { return true; }
}
class CheckWidget extends WidgetType {
  constructor(readonly on: boolean) { super(); }
  eq(o: CheckWidget) { return o.on === this.on; }
  toDOM(view: EditorView) {
    const i = document.createElement("input"); i.type = "checkbox"; i.checked = this.on; i.className = "cm-check"; i.setAttribute("aria-label", "Done");
    i.onmousedown = (e) => { e.preventDefault(); const p = view.posAtDOM(i); if (!view.state.readOnly) view.dispatch({ changes: { from: p + 1, to: p + 2, insert: this.on ? " " : "x" }, userEvent: "input" }); };
    i.onclick = (e) => e.preventDefault();
    return i;
  }
  ignoreEvent() { return true; }
}
class DotWidget extends WidgetType { eq() { return true; } toDOM() { const s = document.createElement("span"); s.className = "cm-bullet"; s.textContent = "•"; return s; } ignoreEvent() { return false; } }
class RuleWidget extends WidgetType { eq() { return true; } toDOM() { const s = document.createElement("span"); s.className = "cm-rule"; return s; } ignoreEvent() { return false; } }

// --- block constructs ---
type Block = { kind: "media" | "math" | "chip"; from: number; to: number; a?: string; b?: string; c?: string };
const MEDIA = /^!\[([^\]]*)\]\(\s*<?([^)\s>]+)>?(?:\s+"([^"]*)")?\s*\)\s*(?:\{([^}]*)\})?\s*$/;
function scan(d: Text): Block[] {
  const out: Block[] = [];
  let n = 1, fence = "";
  if (d.line(1).text === "---") for (let i = 2; i <= Math.min(d.lines, 80); i++) if (d.line(i).text.trim() === "---") {
    const names = []; for (let j = 2; j < i; j++) { const m = d.line(j).text.match(/^([\w-]+):/); if (m) names.push(m[1]); }
    out.push({ kind: "chip", from: 0, to: d.line(i).to, a: "Details", b: names.join(", ") }); n = i + 1; break;
  }
  for (; n <= d.lines; n++) {
    const l = d.line(n), s = l.text;
    if (s.length > 4000) continue;
    const f = s.match(/^\s{0,3}(```+|~~~+)/);
    if (f) { if (!fence) fence = f[1]; else if (f[1][0] === fence[0] && f[1].length >= fence.length && !s.trim().slice(f[1].length)) fence = ""; continue; }
    if (fence) continue;
    if (s.startsWith("![")) { const m = s.match(MEDIA); if (m) out.push({ kind: "media", from: l.from, to: l.to, a: decode(m[2]), b: m[1], c: (m[4] ?? "") + (m[3]?.match(/=\d+x\d*/) ?? "") }); continue; }
    if (s.startsWith("$$")) {
      if (s.length > 4 && s.trimEnd().endsWith("$$")) { out.push({ kind: "math", from: l.from, to: l.to, a: s.trim().slice(2, -2) }); continue; }
      for (let i = n + 1; i <= Math.min(d.lines, n + 200); i++) if (d.line(i).text.trimEnd().endsWith("$$")) { out.push({ kind: "math", from: l.from, to: d.line(i).to, a: d.sliceString(l.from, d.line(i).to).trim().slice(2, -2) }); n = i; break; }
      continue;
    }
    const h = s.match(/^<(script|style)\b/i);
    if (h) {
      const end = new RegExp(`</${h[1]}\\s*>`, "i");
      for (let i = n; i <= d.lines; i++) if (end.test(d.line(i).text)) { if (i > n + 1) out.push({ kind: "chip", from: l.from, to: d.line(i).to, a: h[1].toLowerCase() === "script" ? "Script" : "Styles", b: plural(i - n + 1, "line") }); n = i; break; }
    }
  }
  return out;
}
const decode = (s: string) => { try { return decodeURIComponent(s).replace(/^\.?\//, ""); } catch { return s; } };

const blocksOf = (s: Session): Extension => {
  const make = (st: EditorState, bl: Block[], focused: boolean) => {
    const r: Range<Decoration>[] = [], sel = st.selection.ranges;
    for (const b of bl) {
      const on = focused && sel.some((x) => x.from <= b.to && x.to >= b.from);
      if (b.kind === "media") {
        r.push(Decoration.widget({ widget: new MediaWidget(s, b.a!, b.b!, b.c!, /\bwide\b/.test(b.c!)), side: -1, block: true }).range(b.from));
        r.push(Decoration.line({ class: on ? "cm-caption on" : "cm-caption" }).range(b.from));
        if (!on) {
          const t = b.from + 2, e = t + b.b!.length;
          r.push(Decoration.replace({}).range(b.from, t));
          if (b.b) r.push(Decoration.replace({}).range(e, b.to));
          else { r.push(Decoration.replace({}).range(e, e + 2)); const p = st.sliceDoc(e + 2, b.to).indexOf(")"); r.push(Decoration.replace({}).range(e + 2 + p, b.to)); }
        }
      } else if (!on) {
        if (b.kind === "math" && math()) r.push(Decoration.replace({ widget: new MathWidget(b.a!, true), block: true }).range(b.from, b.to));
        if (b.kind === "chip") r.push(Decoration.replace({ widget: new ChipWidget(b.a!, b.b!, b.from), block: true }).range(b.from, b.to));
      } else if (b.kind === "chip") for (let p = b.from; p <= b.to;) { const l = st.doc.lineAt(p); r.push(Decoration.line({ class: "cm-raw" }).range(l.from)); p = l.to + 1; }
    }
    return Decoration.set(r, true);
  };
  const focus = StateEffect.define<boolean>();
  const field = StateField.define<{ bl: Block[]; on: string; focused: boolean; deco: DecorationSet; typeset: boolean }>({
    create: (st) => { const bl = scan(st.doc); return { bl, on: "", focused: false, deco: make(st, bl, false), typeset: !!temml }; },
    update(v, tr) {
      let { bl, focused } = v, fresh = tr.docChanged;
      for (const e of tr.effects) { if (e.is(focus)) focused = e.value; if (e.is(redraw)) fresh = true; }
      if (tr.docChanged) bl = scan(tr.newDoc);
      const on = focused ? bl.map((b) => tr.state.selection.ranges.some((x) => x.from <= b.to && x.to >= b.from) ? 1 : 0).join("") : "";
      return !fresh && on === v.on ? (focused === v.focused ? v : { ...v, focused }) : { bl, on, focused, deco: make(tr.state, bl, focused), typeset: !!temml };
    },
    provide: (f) => EditorView.decorations.from(f, (v) => v.deco),
  });
  // The typesetter can arrive between making the document and showing it, when no open editor is there to be told.
  const late = ViewPlugin.define((v) => { if (temml && !v.state.field(field).typeset) queueMicrotask(() => { if (views.has(v)) v.dispatch({ effects: redraw.of(null) }); }); return {}; });
  return [field, late, EditorView.focusChangeEffect.of((_, on) => focus.of(on))];
};

// --- inline constructs, for what is on screen ---
const hide = Decoration.replace({}), LINE: Record<string, Decoration> = {};
const lineClass = (c: string) => (LINE[c] ??= Decoration.line({ class: c }));
const span = (c: string) => Decoration.mark({ class: c });
const S = { mark: span("cm-hl"), dim: span("cm-syntax"), code: span("cm-icode"), link: span("cm-link"), html: span("cm-tag") };
const inline = ViewPlugin.fromClass(class {
  deco: DecorationSet;
  constructor(v: EditorView) { this.deco = this.make(v); }
  update(u: ViewUpdate) { if (u.docChanged || u.viewportChanged || u.selectionSet || u.focusChanged || syntaxTree(u.startState) !== syntaxTree(u.state) || u.transactions.some((x) => x.effects.some((e) => e.is(redraw)))) this.deco = this.make(u.view); }
  make(view: EditorView) {
    const r: Range<Decoration>[] = [], st = view.state, d = st.doc, sel = st.selection.ranges, foc = view.hasFocus;
    const on = (a: number, b: number) => foc && sel.some((x) => x.from <= b && x.to >= a);
    const lines = (a: number, b: number, c: string) => { for (let p = a; p <= b;) { const l = d.lineAt(p); r.push(lineClass(c).range(l.from)); p = l.to + 1; } };
    for (const { from, to } of view.visibleRanges) {
      const skip: [number, number][] = [];
      syntaxTree(st).iterate({
        from, to, enter: (n) => {
          const name = n.name;
          if (name.startsWith("ATXHeading")) {
            const l = d.lineAt(n.from), live = on(l.from, l.to);
            r.push(lineClass("cm-h cm-h" + name.slice(10)).range(l.from));
            const m = n.node.firstChild; if (m && m.name === "HeaderMark") { const e = Math.min(m.to + 1, l.to); live ? r.push(S.dim.range(m.from, m.to)) : e > m.from && l.to > e && r.push(hide.range(m.from, e)); }
          } else if (name === "SetextHeading1" || name === "SetextHeading2") lines(n.from, d.lineAt(n.from).to, "cm-h cm-h" + name.slice(-1));
          else if (name === "FencedCode" || name === "CodeBlock") { lines(n.from, n.to, "cm-codeline"); r.push(lineClass("cm-first").range(d.lineAt(n.from).from), lineClass("cm-last").range(d.lineAt(n.to).from)); skip.push([n.from, n.to]); }
          else if (name === "HTMLBlock" || name === "CommentBlock") { lines(n.from, n.to, "cm-raw"); skip.push([n.from, n.to]); return false; }
          else if (name === "HTMLTag" || name === "Comment") r.push(S.html.range(n.from, n.to));
          else if (name === "Table") lines(n.from, n.to, "cm-tableline");
          else if (name === "Blockquote") lines(n.from, n.to, "cm-quote");
          else if (name === "QuoteMark") { const l = d.lineAt(n.from); if (!on(l.from, l.to)) r.push(hide.range(n.from, Math.min(n.to + (d.sliceString(n.to, n.to + 1) === " " ? 1 : 0), l.to))); else r.push(S.dim.range(n.from, n.to)); }
          else if (name === "HorizontalRule" && !on(n.from, n.to)) r.push(Decoration.replace({ widget: new RuleWidget() }).range(n.from, n.to));
          else if (name === "ListItem") {
            const l = d.lineAt(n.from), m = n.node.firstChild!, pad = m.to - l.from + 1;
            r.push(Decoration.line({ class: "cm-item", attributes: { style: `--pad:${pad}ch` } }).range(l.from));
            if (/^[-*+]$/.test(d.sliceString(m.from, m.to))) { if (!d.sliceString(m.to, m.to + 4).match(/^ \[[ xX]\]/)) { if (!on(m.from, m.to)) r.push(Decoration.replace({ widget: new DotWidget() }).range(m.from, m.to)); } else if (!on(m.from, m.to + 4)) r.push(hide.range(m.from, m.to + 1)); }
            else r.push(span("cm-num").range(m.from, m.to));
          } else if (name === "TaskMarker") { const done = /x/i.test(d.sliceString(n.from, n.to)); if (!on(n.from, n.to)) r.push(Decoration.replace({ widget: new CheckWidget(done) }).range(n.from, n.to)); if (done) r.push(lineClass("cm-done").range(d.lineAt(n.from).from)); }
          else if (name === "InlineCode") { r.push(S.code.range(n.from, n.to)); skip.push([n.from, n.to]); if (!on(n.from, n.to)) { const k = n.node.firstChild!, e = n.node.lastChild!; r.push(hide.range(k.from, k.to), hide.range(e.from, e.to)); } return false; }
          else if (name === "Emphasis" || name === "StrongEmphasis" || name === "Strikethrough") { const live = on(n.from, n.to); for (let c = n.node.firstChild; c; c = c.nextSibling) if (c.name === "EmphasisMark" || c.name === "StrikethroughMark") r.push((live ? S.dim : hide).range(c.from, c.to)); }
          else if (name === "Link") {
            const ms = n.node.getChildren("LinkMark"), url = n.node.getChild("URL");
            if (ms.length < 2) return;
            if (ms[1].from > ms[0].to) r.push((url ? Decoration.mark({ class: "cm-link", attributes: { "data-href": d.sliceString(url.from, url.to), title: d.sliceString(url.from, url.to) } }) : S.link).range(ms[0].to, ms[1].from));
            if (url) { if (!on(n.from, n.to) && ms[1].from > ms[0].to) r.push(hide.range(ms[0].from, ms[0].to), hide.range(ms[1].from, n.to)); else r.push(S.dim.range(ms[1].from, n.to)); }
          } else if (name === "URL" && n.node.parent?.name !== "Link" && n.node.parent?.name !== "Image") r.push(Decoration.mark({ class: "cm-link", attributes: { "data-href": d.sliceString(n.from, n.to) } }).range(n.from, n.to));
          else if (name === "Image" && !MEDIA.test(d.lineAt(n.from).text)) r.push(S.dim.range(n.from, n.to));
        },
      });
      // The two marks Markdown's own grammar does not know.
      for (let p = from; p <= to;) {
        const l = d.lineAt(p); p = l.to + 1;
        if (l.length > 6000 || !/\$|==/.test(l.text)) continue;
        const free = (a: number, b: number) => !skip.some(([x, y]) => a < y && b > x);
        for (const m of l.text.matchAll(/==([^=\s](?:[^=]*[^=\s])?)==/g)) { const a = l.from + m.index!, b = a + m[0].length; if (!free(a, b)) continue; r.push(S.mark.range(a + 2, b - 2)); const k = on(a, b) ? S.dim : hide; r.push(k.range(a, a + 2), k.range(b - 2, b)); }
        if (l.text.startsWith("$$")) continue;
        for (const m of l.text.matchAll(/(?<![\\$])\$(?![\s$])((?:\\.|[^$\\])*?[^\s\\]|\S)\$(?![\d$])/g)) {
          const a = l.from + m.index!, b = a + m[0].length;
          if (!free(a, b)) continue;
          if (on(a, b)) { r.push(span("cm-tex").range(a, b)); continue; }
          if (math()) r.push(Decoration.replace({ widget: new MathWidget(m[1], false) }).range(a, b));
        }
      }
    }
    return Decoration.set(r, true);
  }
}, { decorations: (p) => p.deco });

const looks = HighlightStyle.define([
  { tag: t.strong, fontWeight: "680" }, { tag: t.emphasis, fontStyle: "italic" }, { tag: t.strikethrough, textDecoration: "line-through" },
  { tag: [t.processingInstruction, t.meta], color: "var(--faint)" },
  { tag: [t.keyword, t.modifier, t.operatorKeyword], color: "var(--syn-key)" }, { tag: [t.string, t.special(t.string), t.regexp], color: "var(--syn-str)" }, { tag: [t.number, t.bool, t.null, t.atom], color: "var(--syn-num)" },
  { tag: t.comment, color: "var(--faint)", fontStyle: "italic" }, { tag: [t.function(t.variableName), t.function(t.propertyName), t.tagName], color: "var(--syn-fn)" }, { tag: [t.typeName, t.className, t.attributeName], color: "var(--syn-type)" },
]);
export const codeLooks = syntaxHighlighting(looks);

// --- feedback drawn on the text ---
class AddWidget extends WidgetType {
  constructor(readonly id: string, readonly text: string, readonly color: string) { super(); }
  eq(o: AddWidget) { return o.id === this.id && o.text === this.text; }
  toDOM() { const s = document.createElement("ins"); s.className = "cm-add"; s.dataset.mark = this.id; s.style.setProperty("--ink", this.color); s.textContent = this.text.length > 600 ? this.text.slice(0, 600) + "…" : this.text; return s; }
  ignoreEvent() { return false; }
}
export const marksField = StateField.define<{ list: Mark[]; active: string | null; deco: DecorationSet }>({
  create: () => ({ list: [], active: null, deco: Decoration.none }),
  update(v, tr) {
    let { list, active } = v, fresh = false;
    if (tr.docChanged && list.length) { list = list.map((m) => ({ ...m, from: tr.changes.mapPos(m.from, m.from === m.to ? -1 : 1), to: tr.changes.mapPos(m.to, -1) })).map((m) => m.to < m.from ? { ...m, to: m.from } : m); fresh = true; }
    for (const e of tr.effects) { if (e.is(setMarks)) { list = e.value; fresh = true; } if (e.is(setActive)) { active = e.value; fresh = true; } }
    if (!fresh) return v;
    const r: Range<Decoration>[] = [];
    for (const m of list) {
      const attributes = { "data-mark": m.id, style: `--ink:${m.color}` }, on = m.id === active ? " on" : "";
      if (m.to > m.from) r.push(Decoration.mark({ class: `cm-m cm-m-${m.kind}${on}`, attributes }).range(m.from, m.to));
      if (m.add) r.push(Decoration.widget({ widget: new AddWidget(m.id, m.add, m.color), side: 1 }).range(m.to));
    }
    return { list, active, deco: Decoration.set(r, true) };
  },
  provide: (f) => EditorView.decorations.from(f, (v) => v.deco),
});

const words = (s: string) => s.match(/\s+|[\p{L}\p{N}_'’]+|[^\s\p{L}\p{N}_]/gu) ?? [];
// The smallest readable difference between two passages.
export function difference(a: string, b: string): { op: "=" | "-" | "+"; text: string }[] {
  const x = words(a), y = words(b), out: { op: "=" | "-" | "+"; text: string }[] = [];
  const put = (op: "=" | "-" | "+", text: string) => { const l = out[out.length - 1]; if (l?.op === op) l.text += text; else if (text) out.push({ op, text }); };
  if (x.length * y.length > 400000) return [{ op: "-", text: a }, { op: "+", text: b }];
  const w = y.length + 1, L = new Uint32Array((x.length + 1) * w);
  for (let i = x.length - 1; i >= 0; i--) for (let j = y.length - 1; j >= 0; j--) L[i * w + j] = x[i] === y[j] ? L[(i + 1) * w + j + 1] + 1 : Math.max(L[(i + 1) * w + j], L[i * w + j + 1]);
  let i = 0, j = 0, dels = "", ins = "";
  const flush = () => { put("-", dels); put("+", ins); dels = ins = ""; };
  while (i < x.length || j < y.length) {
    if (i < x.length && j < y.length && x[i] === y[j]) { // a lone space between two changes reads better as part of them
      if (/^\s+$/.test(x[i]) && (dels || ins) && !(x[i + 1] === y[j + 1])) { dels += x[i]; ins += y[j]; } else { flush(); put("=", x[i]); }
      i++; j++;
    } else if (j >= y.length || i < x.length && L[(i + 1) * w + j] >= L[i * w + j + 1]) dels += x[i++]; else ins += y[j++];
  }
  flush();
  const kept = out.filter((p) => p.op === "=").reduce((n, p) => n + p.text.trim().length, 0);
  return kept < Math.min(a.length, b.length) * 0.25 && a && b ? [{ op: "-", text: a }, { op: "+", text: b }] : out;
}

export const isOpen = (f: Feedback, x: Thread | Proposal) => ("status" in x ? x.status === "pending" : !x.resolved && x.kind !== "proposal") && !f.reviews.find((r) => r.id === x.review_id)?.ignored;
export function marksFor(s: Session, f: Feedback, active: string | null): Mark[] {
  const drawn: [number, number][] = []; // two rewrites of one passage can't be read at once, so only one is written out
  const out: Mark[] = [], at = (n: number, side: -1 | 1) => s.place(n, f.version, side);
  for (const th of f.threads) {
    if (!isOpen(f, th) || th.anchor?.from == null) continue;
    const a = at(th.anchor.from, 1), b = at(th.anchor.to!, -1);
    if (a != null && b != null && b > a) out.push({ id: th.id, from: a, to: b, color: ink(th.author), kind: "note" });
  }
  for (const p of [...f.proposals].sort((x, y) => +(y.id === active) - +(x.id === active))) {
    if (!isOpen(f, p)) continue;
    const color = ink(p.author);
    for (const e of p.edits) {
      if (e.anchor?.from == null) continue;
      const a = at(e.anchor.from, 1), b = at(e.anchor.to!, -1);
      if (a == null || b == null || b < a) continue;
      if (e.insert) { const pos = e.insert === "after" ? b : a; out.push({ id: p.id, from: pos, to: pos, color, kind: "note", add: e.after }); continue; }
      if (p.state !== "clean" || s.state.sliceDoc(a, b) !== e.before) { out.push({ id: p.id, from: a, to: b, color, kind: "stale" }); continue; }
      if (drawn.some(([x, y]) => a < y && b > x)) { out.push({ id: p.id, from: a, to: b, color, kind: "note" }); continue; }
      drawn.push([a, b]);
      let pos = a, last: Mark | null = null;
      for (const x of difference(e.before, e.after)) {
        if (x.op === "=") { pos += x.text.length; last = null; }
        else if (x.op === "-") { out.push((last = { id: p.id, from: pos, to: pos + x.text.length, color, kind: "cut" })); pos += x.text.length; }
        else if (last && last.to === pos) last.add = x.text;
        else out.push({ id: p.id, from: pos, to: pos, color, kind: "note", add: x.text });
      }
    }
  }
  return out;
}

// --- other people's cursors ---
class CaretWidget extends WidgetType {
  constructor(readonly name: string, readonly color: string) { super(); }
  eq(o: CaretWidget) { return o.name === this.name && o.color === this.color; }
  toDOM() { const s = document.createElement("span"); s.className = "cm-peer"; s.style.setProperty("--ink", this.color); const b = document.createElement("b"); b.textContent = this.name; s.append(b); return s; }
}
const peersField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(v, tr) {
    v = v.map(tr.changes);
    for (const e of tr.effects) if (e.is(setPeers)) {
      const n = tr.newDoc.length, r: Range<Decoration>[] = [];
      for (const p of e.value) {
        if (p.head == null) continue;
        const color = ink({ kind: p.kind, name: p.name, id: p.id }), h = Math.min(p.head, n), a = Math.min(p.anchor ?? h, n);
        if (a !== h) r.push(Decoration.mark({ class: "cm-peersel", attributes: { style: `--ink:${color}` } }).range(Math.min(a, h), Math.max(a, h)));
        r.push(Decoration.widget({ widget: new CaretWidget(p.name, color), side: 1 }).range(h));
      }
      v = Decoration.set(r, true);
    }
    return v;
  },
  provide: (f) => EditorView.decorations.from(f),
});
// A name beside the right edge hangs back over the words. Forward, it would make the page wider than its window.
const flags = ViewPlugin.fromClass(class {
  constructor(v: EditorView) { this.place(v); }
  update(u: ViewUpdate) { if (u.geometryChanged || u.startState.field(peersField) !== u.state.field(peersField)) this.place(u.view); }
  place(v: EditorView) {
    v.requestMeasure({
      key: this,
      read: () => { const edge = v.contentDOM.getBoundingClientRect().right; return [...v.contentDOM.querySelectorAll<HTMLElement>(".cm-peer > b")].map((b) => ({ b, back: b.parentElement!.getBoundingClientRect().left + b.offsetWidth > edge })); },
      write: (l) => { for (const { b, back } of l) b.classList.toggle("back", back); },
    });
  }
});

// --- focus: everything but the paragraph being written steps back ---
const nearby = ViewPlugin.fromClass(class {
  deco: DecorationSet;
  constructor(v: EditorView) { this.deco = this.make(v); }
  update(u: ViewUpdate) { if (u.docChanged || u.selectionSet) this.deco = this.make(u.view); }
  make(v: EditorView) {
    const d = v.state.doc, at = d.lineAt(v.state.selection.main.head).number;
    let a = at, b = at;
    while (a > 1 && d.line(a - 1).text.trim() && at - a < 60) a--;
    while (b < d.lines && d.line(b + 1).text.trim() && b - at < 60) b++;
    const r = []; for (let n = a; n <= b; n++) r.push(lineClass("cm-near").range(d.line(n).from));
    return Decoration.set(r);
  }
}, { decorations: (p) => p.deco });

// --- commands ---
export const wrap = (mark: string, end = mark) => (view: EditorView) => {
  if (view.state.readOnly) return false;
  view.dispatch(view.state.changeByRange((r) => {
    const s = view.state, a = mark.length, b = end.length;
    if (s.sliceDoc(r.from - a, r.from) === mark && s.sliceDoc(r.to, r.to + b) === end) return { changes: [{ from: r.from - a, to: r.from }, { from: r.to, to: r.to + b }], range: EditorSelection.range(r.from - a, r.to - a) };
    const x = s.sliceDoc(r.from, r.to);
    if (x.length >= a + b && x.startsWith(mark) && x.endsWith(end)) return { changes: [{ from: r.from, to: r.from + a }, { from: r.to - b, to: r.to }], range: EditorSelection.range(r.from, r.to - a - b) };
    return { changes: [{ from: r.from, insert: mark }, { from: r.to, insert: end }], range: EditorSelection.range(r.from + a, r.to + a) };
  }), { userEvent: "input", scrollIntoView: true });
  return true;
};
export const makeLink = (view: EditorView) => {
  if (view.state.readOnly) return false;
  const { from, to } = view.state.selection.main, text = view.state.sliceDoc(from, to), url = /^https?:\S+$/.test(text);
  view.dispatch({ changes: { from, to, insert: url ? `[](${text})` : `[${text}]()` }, selection: { anchor: url ? from + 1 : from + text.length + 3 }, userEvent: "input" });
  view.focus();
  return true;
};
export const heading = (n: number) => (view: EditorView) => {
  if (view.state.readOnly) return false;
  const l = view.state.doc.lineAt(view.state.selection.main.head), m = l.text.match(/^#{1,6}\s+/)?.[0] ?? "";
  view.dispatch({ changes: { from: l.from, to: l.from + m.length, insert: m.length === n + 1 || !n ? "" : "#".repeat(n) + " " }, userEvent: "input" });
  return true;
};

const STARTER = `// Runs in the reader's browser, in a frame of its own.
// Import "three", "d3", "@observablehq/plot" and others by name, or your own files with "./other.js".
export default function (root, { theme }) {
  root.innerHTML = \`
    <label>Waves <input type="range" min="1" max="12" value="4"></label>
    <svg viewBox="0 0 600 160" width="100%"><path fill="none" stroke="#6431d1" stroke-width="3"/></svg>\`;
  const input = root.querySelector("input"), path = root.querySelector("path");
  const draw = () => {
    const n = +input.value;
    path.setAttribute("d", Array.from({ length: 301 }, (_, i) =>
      (i ? "L" : "M") + i * 2 + "," + (80 - 60 * Math.sin((i / 300) * n * 2 * Math.PI))).join(""));
  };
  input.addEventListener("input", draw);
  draw();
}
`;
const slug = (s: string) => s.toLowerCase().normalize("NFKD").replace(/[^\w.]+/g, "-").replace(/^-+|-+$/g, "") || "file";
export async function attach(s: Session, view: EditorView, list: Iterable<globalThis.File>, at?: number) {
  const files = [...list]; if (!files.length || !s.canEdit) return;
  const have = new Set(s.info.get().files.map((f) => f.path)), out: string[] = [];
  let pos = at ?? view.state.selection.main.head;
  const track = (u: { changes: any }) => { pos = u.changes.mapPos(pos, 1); };
  trackers.add(track);
  try {
    if (!s.created) { s.apply({ changes: { from: pos, insert: "" } }); await api.post("/docs", { id: s.id, text: "" }); s.created = true; }
    for (const f of files) {
      if (f.size > 64 << 20) { say(`${f.name} is ${bytes(f.size)}. Files can be up to 64 MB.`, undefined, true); continue; }
      let name = slug(f.name === "image.png" ? "image-" + newId(5) + ".png" : f.name), dir = /\.(m?js|tsx?|jsx)$/i.test(name) ? "fig/" : "files/", path = dir + name;
      for (let i = 2; have.has(path); i++) path = dir + name.replace(/(\.\w+)?$/, (e) => "-" + i + e);
      have.add(path);
      await request("PUT", `/docs/${s.id}/files/${path}`, { raw: f, type: "application/octet-stream" });
      const label = f.name.replace(/\.\w+$/, "").replace(/[-_[\]]+/g, " ").trim();
      out.push(/^(image|video|audio)\//.test(f.type) || CODE.test(name) ? `![${/^image\s?\w{0,5}$/.test(label) ? "" : label}](${path})` : `[${f.name.replace(/[[\]]/g, "")}](${path})`);
    }
    await s.reload();
  } catch (e) { complain(e); } finally { trackers.delete(track); }
  if (!out.length) return;
  const l = view.state.doc.lineAt(pos), pre = l.text.trim() ? "\n\n" : "";
  if (pre) pos = l.to;
  const insert = pre + out.join("\n\n") + "\n";
  view.dispatch({ changes: { from: pos, insert }, selection: { anchor: pos + insert.length }, scrollIntoView: true, userEvent: "input.paste" });
}
const trackers = new Set<(u: { changes: any }) => void>();

export async function newFigure(s: Session, view: EditorView, from: number, to: number) {
  const have = s.info.get().files.map((f) => f.path); let n = 1; while (have.includes(`fig/figure-${n}.js`)) n++;
  const path = `fig/figure-${n}.js`;
  view.dispatch({ changes: { from, to, insert: `![Say what it shows](${path})\n` }, selection: { anchor: from + 2, head: from + 19 }, userEvent: "input" });
  try { await s.flush(); await api.post(`/docs/${s.id}/files`, { files: [{ path, content: STARTER }] }); await s.reload(); view.dom.dispatchEvent(new CustomEvent("open-file", { bubbles: true, detail: path })); } catch (e) { complain(e); }
}
function pickFile(accept: string, use: (f: FileList) => void) { const i = Object.assign(document.createElement("input"), { type: "file", accept, multiple: true }); i.onchange = () => i.files && use(i.files); i.click(); }

type Cmd = { label: string; detail: string; run: (v: EditorView, from: number, to: number) => void };
const put = (text: string, sel?: [number, number]) => (v: EditorView, from: number, to: number) => v.dispatch({ changes: { from, to, insert: text }, selection: sel ? { anchor: from + sel[0], head: from + sel[1] } : { anchor: from + text.length }, scrollIntoView: true, userEvent: "input" });
export const commands = (s: Session): Cmd[] => [
  { label: "Heading", detail: "##", run: put("## ") }, { label: "Smaller heading", detail: "###", run: put("### ") },
  { label: "List", detail: "-", run: put("- ") }, { label: "Numbered list", detail: "1.", run: put("1. ") }, { label: "To-do", detail: "- [ ]", run: put("- [ ] ") }, { label: "Quote", detail: ">", run: put("> ") },
  { label: "Image or file", detail: "or drop it in", run: (v, a, b) => { v.dispatch({ changes: { from: a, to: b } }); pickFile("", (f) => attach(s, v, f, a)); } },
  { label: "Interactive figure", detail: "JavaScript", run: (v, a, b) => void newFigure(s, v, a, b) },
  { label: "Equation", detail: "$$", run: put("$$\n\n$$\n", [3, 3]) }, { label: "Diagram", detail: "Mermaid", run: put("```mermaid\ngraph LR\n  A[Idea] --> B[Draft]\n```\n", [22, 22]) },
  { label: "Table", detail: "| |", run: put("| Name | Value |\n| --- | --- |\n|  |  |\n", [2, 6]) }, { label: "Code", detail: "```", run: put("```\n\n```\n", [3, 3]) },
  { label: "Note", detail: ":::", run: put(":::note\n\n:::\n", [8, 8]) }, { label: "Footnote", detail: "[^1]", run: (v, a, b) => { const n = Math.max(0, ...[...v.state.doc.toString().matchAll(/\[\^(\d+)\]/g)].map((m) => +m[1])) + 1, end = v.state.doc.length; const tail = `\n\n[^${n}]: `; v.dispatch({ changes: [{ from: a, to: b, insert: `[^${n}]` }, { from: end, insert: tail }], selection: { anchor: end - (b - a) + `[^${n}]`.length + tail.length }, scrollIntoView: true, userEvent: "input" }); } },
  { label: "Divider", detail: "---", run: put("---\n\n") }, { label: "Link to a document", detail: "[[", run: put("[[") },
];
const complete = (s: Session) => async (c: CompletionContext) => {
  const d = c.matchBefore(/\[\[[^\]\n]*$/);
  if (d && s.role === "owner") {
    const q = d.text.slice(2);
    try {
      const { docs } = await api.get<{ docs: Meta[] }>("/docs" + (q ? "?q=" + encodeURIComponent(q) : ""));
      return { from: d.from, filter: false, options: docs.filter((x) => x.id !== s.id).slice(0, 12).map((x): Completion => ({ label: x.title, apply: `[${x.title.replace(/[[\]]/g, "")}](/d/${x.id})` })) };
    } catch { return null; }
  }
  const m = c.matchBefore(/^[ \t]*\/[\w -]*$/) ?? (c.matchBefore(/(?:^|\s)\/[a-z]*$/i));
  if (!m) return null;
  const from = m.from + m.text.indexOf("/");
  return { from, options: commands(s).map((x, i): Completion => ({ label: "/" + x.label, displayLabel: x.label, detail: x.detail, boost: 50 - i, apply: (v, _, a, b) => x.run(v, a, b) })), validFor: /^\/[\w -]*$/ };
};

const cleanHTML = (h: string) => { // keep structure when pasting from a web page or a document
  const doc = new DOMParser().parseFromString(h, "text/html");
  const walk = (n: Node, li = ""): string => {
    if (n.nodeType === 3) return n.textContent!.replace(/\s+/g, " ");
    if (!(n instanceof HTMLElement)) return "";
    const kids = (sep = "") => [...n.childNodes].map((c) => walk(c, li)).join(sep), g = n.tagName, w = (m: string) => { const x = kids(), t = x.trim(); return t ? x.replace(t, m + t + m) : x; };
    const bold = +n.style.fontWeight >= 600 || n.style.fontWeight === "bold", it = n.style.fontStyle === "italic";
    if (/^H[1-6]$/.test(g)) return `\n\n${"#".repeat(+g[1])} ${kids().trim()}\n\n`;
    switch (g) {
      case "SCRIPT": case "STYLE": case "META": case "TITLE": return "";
      case "B": case "STRONG": return n.style.fontWeight === "normal" ? kids() : w("**");
      case "I": case "EM": return w("*"); case "S": case "DEL": return w("~~"); case "CODE": return n.closest("pre") ? n.textContent! : "`" + n.textContent + "`";
      case "PRE": return "\n\n```\n" + n.textContent!.replace(/\n$/, "") + "\n```\n\n"; case "BR": return "\n"; case "HR": return "\n\n---\n\n";
      case "A": { const u = n.getAttribute("href") ?? "", x = kids().trim(); return /^(https?:|mailto:)/.test(u) && x ? `[${x}](${u})` : kids(); }
      case "IMG": { const u = n.getAttribute("src") ?? ""; return /^https?:/.test(u) ? `![${n.getAttribute("alt") ?? ""}](${u})` : ""; }
      case "UL": case "OL": return "\n" + [...n.children].map((c, i) => "\n" + li + (g === "OL" ? i + 1 + ". " : "- ") + walk2(c, li + "  ")).join("") + "\n\n";
      case "BLOCKQUOTE": return "\n\n" + kids().trim().split("\n").map((l) => "> " + l).join("\n") + "\n\n";
      case "TR": return "\n| " + [...n.children].map((c) => walk(c).trim().replace(/\n+/g, " ").replace(/\|/g, "\\|")).join(" | ") + " |" + (!n.previousElementSibling && n.parentElement?.firstElementChild === n && !n.parentElement.previousElementSibling ? "\n|" + " --- |".repeat(n.children.length) : "");
      case "P": case "DIV": case "SECTION": case "ARTICLE": case "TABLE": return "\n\n" + kids().trim() + "\n\n";
      case "SPAN": return bold ? w("**") : it ? w("*") : kids();
    }
    return kids();
  };
  const walk2 = (n: Node, li: string) => [...n.childNodes].map((c) => walk(c, li)).join("").trim().replace(/\n{2,}/g, "\n");
  return walk(doc.body).replace(/[ \t]+\n/g, "\n").replace(/\n{3,}/g, "\n\n").trim();
};

export type Hooks = { selection: (v: EditorView) => void; change: (v: EditorView) => void; keys: KeyBinding[]; open: (href: string) => void; mark: (id: string) => void };
export function writing(s: Session, h: Hooks): Extension {
  return [
    marksField, peersField, flags, watching,
    history(), drawSelection({ cursorBlinkRate: 1060 }), dropCursor(), EditorView.lineWrapping,
    EditorState.allowMultipleSelections.of(true),
    markdown({ base: markdownLanguage, codeLanguages: (info) => codeLanguage(info), addKeymap: false }), codeLooks,
    blocksOf(s), inline, nearby, search({ top: true }), highlightSelectionMatches({ minSelectionLength: 3 }),
    placeholder("Start writing"),
    autocompletion({ override: [complete(s)], icons: false, closeOnBlur: true, aboveCursor: false }),
    Prec.highest(keymap.of(h.keys)),
    keymap.of([
      { key: "Mod-b", run: wrap("**") }, { key: "Mod-i", run: wrap("*") }, { key: "Mod-e", run: wrap("`") }, { key: "Mod-Shift-h", run: wrap("==") }, { key: "Mod-Shift-x", run: wrap("~~") }, { key: "Mod-Shift-k", run: makeLink },
      { key: "Mod-Alt-0", run: heading(0) }, { key: "Mod-Alt-1", run: heading(1) }, { key: "Mod-Alt-2", run: heading(2) }, { key: "Mod-Alt-3", run: heading(3) },
      { key: "Mod-]", run: indentMore }, { key: "Mod-[", run: indentLess },
      { key: "Tab", run: (v) => /^\s*([-*+]|\d+[.)])\s/.test(v.state.doc.lineAt(v.state.selection.main.head).text) && !v.state.readOnly ? indentMore(v) : false, shift: (v) => /^\s+/.test(v.state.doc.lineAt(v.state.selection.main.head).text) && !v.state.readOnly ? indentLess(v) : false },
      ...completionKeymap, ...markdownKeymap, ...searchKeymap.filter((k) => k.key !== "Mod-Alt-g"), ...historyKeymap, ...defaultKeymap.filter((k) => k.key !== "Mod-Alt-\\" && k.key !== "Shift-Mod-k" && k.key !== "Mod-/"),
    ]),
    EditorView.contentAttributes.of({ "aria-label": "Document text", spellcheck: "true", autocapitalize: "sentences", autocorrect: "on", "data-gramm": "false" }),
    EditorView.updateListener.of((u) => {
      if (u.docChanged) for (const f of trackers) f(u);
      s.moved(u.state, u.docChanged);
      if (u.docChanged || u.geometryChanged) h.change(u.view);
      if (u.selectionSet || u.docChanged || u.focusChanged) h.selection(u.view);
    }),
    EditorView.domEventHandlers({
      mousedown(e, v) {
        const el = e.target as HTMLElement, a = el.closest<HTMLElement>("[data-href]");
        if (a && (e.metaKey || e.ctrlKey || v.state.readOnly)) { e.preventDefault(); h.open(a.dataset.href!); return true; }
        return false;
      },
      click(e) { const m = (e.target as HTMLElement).closest<HTMLElement>("[data-mark]"); if (m) h.mark(m.dataset.mark!); return false; },
      paste(e, v) {
        const f = e.clipboardData?.files; if (f?.length && !e.clipboardData!.getData("text/plain")) { attach(s, v, f); return true; }
        const html = e.clipboardData?.getData("text/html"), text = e.clipboardData?.getData("text/plain") ?? "", sel = v.state.selection.main;
        if (v.state.readOnly) return false;
        if (/^https?:\/\/\S+$/.test(text.trim()) && !sel.empty) { v.dispatch({ changes: [{ from: sel.from, insert: "[" }, { from: sel.to, insert: `](${text.trim()})` }], userEvent: "input.paste" }); return true; }
        if (html && !/vscode|codemirror|data-pm-slice="0 0 \[\]"/i.test(html.slice(0, 400)) && /<(h[1-6]|strong|b|em|i|a|ul|ol|table|blockquote|img|pre)\b/i.test(html) && !inCode(v)) {
          const md = cleanHTML(html); if (md) { v.dispatch(v.state.replaceSelection(md), { userEvent: "input.paste", scrollIntoView: true }); return true; }
        }
        return false;
      },
      drop(e, v) { const f = e.dataTransfer?.files; if (!f?.length) return false; e.preventDefault(); attach(s, v, f, v.posAtCoords({ x: e.clientX, y: e.clientY }) ?? undefined); return true; },
    }),
  ];
}
const inCode = (v: EditorView) => { for (let n: any = syntaxTree(v.state).resolveInner(v.state.selection.main.head, -1); n; n = n.parent) if (/Code|HTML|Script|Style/.test(n.name)) return true; return false; };

let langs: LanguageDescription[] | null = null;
import("@codemirror/language-data").then((m) => (langs = m.languages));
export function codeLanguage(info: string) { const n = info.trim().split(/[\s{]/)[0].toLowerCase(); return langs && n ? LanguageDescription.matchLanguageName(langs, n, true) : null; }
export const languageFor = (path: string) => (langs ? LanguageDescription.matchFilename(langs, path) : null);
export { openSearchPanel, closeSearchPanel };
export type { Actor };
