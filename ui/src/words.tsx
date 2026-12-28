// How a message reads. What was written is never changed: this only draws it, and asks nothing of any address in it.
import { parser, Strikethrough, type InlineContext } from "@lezer/markdown";
import type { SyntaxNode } from "@lezer/common";
import type { ComponentChildren } from "preact";
import { useMemo } from "preact/hooks";

const plainMark = /\\([!-/:-@[-`{-~])/g;

// The full address when it is fit to be a link: the web, or a path on this site, with no user or password.
export function web(raw: string): string | null {
  const s = raw.replace(plainMark, "$1");
  if (/[\s\\\x00-\x1f\x7f]/.test(s) || !/^(https?:\/\/[^/]|\/(?!\/))/i.test(s)) return null;
  try {
    const u = new URL(s, location.origin);
    return /^https?:$/.test(u.protocol) && !u.username && !u.password && (s[0] !== "/" || u.origin === location.origin) ? u.href : null;
  } catch { return null; }
}

// Where the bracket opened at i closes, passing over code and escaped marks. Both ends are bounded, so no message is slow.
function close(s: string, i: number, open: string, shut: string, most: number, code: boolean): number {
  for (let n = 0, end = Math.min(s.length, i + most); i < end; i++) {
    const c = s[i];
    if (c === "\\") i++;
    else if (code && c === "`") { const run = /^`+/.exec(s.slice(i, i + 99))![0], to = s.indexOf(run, i + run.length); i = to < 0 || to >= end ? i + run.length - 1 : to + run.length - 1; }
    else if (!code && /\s/.test(c)) return -1;
    else if (c === open) n++;
    else if (c === shut && !--n) return i;
  }
  return -1;
}

// [label](address "title"). Anything short of a good link is left to read as typed.
function link(cx: InlineContext, next: number, pos: number): number {
  const image = next === 33;
  if (image ? cx.char(pos + 1) !== 91 : next !== 91) return -1;
  const s = cx.slice(pos, Math.min(cx.end, pos + 6000)), a = image ? 1 : 0, b = close(s, a, "[", "]", 1200, true);
  if (b < 0 || s[b + 1] !== "(") return -1;
  const m = /^\([ \t]*/.exec(s.slice(b + 1, b + 50))!, from = b + 1 + m[0].length, angle = s[from] === "<";
  // The address ends at a space, or at the bracket that balances the one before it.
  let to = angle ? s.indexOf(">", from) + 1 : from;
  if (angle && !to) return -1;
  if (!angle) for (let n = 0; to < s.length && !/\s/.test(s[to]); to++) { if (s[to] === "\\") to++; else if (s[to] === "(") n++; else if (s[to] === ")" && !n--) break; }
  const rest = /^(?:\s+(?:"(?:[^"\\]|\\.){0,500}"|'(?:[^'\\]|\\.){0,500}'))?[ \t]*\)/.exec(s.slice(to, to + 600));
  if (!rest || !web(angle ? s.slice(from + 1, to - 1) : s.slice(from, to))) return -1;
  const label = s.slice(a + 1, b), end = pos + to + rest[0].length;
  return cx.addElement(cx.elt(image ? "Image" : "Link", pos, end, [
    ...(image ? [] : cx.parser.parseInline(label, pos + a + 1)),
    cx.elt("LinkMark", pos + b, pos + b + 1), cx.elt("URL", pos + from + (angle ? 1 : 0), pos + to - (angle ? 1 : 0)),
  ]));
}

// A bare address, without the punctuation that ends the sentence.
function bare(cx: InlineContext, next: number, pos: number): number {
  if (next !== 104 && next !== 72 || pos > cx.offset && /\w/.test(String.fromCharCode(cx.char(pos - 1)))) return -1;
  let s = /^https?:\/\/[^\s<>\]`]*/i.exec(cx.slice(pos, Math.min(cx.end, pos + 6000)))?.[0] ?? "";
  for (let n = 0, i = 0; i < s.length; i++) if (s[i] === "(") n++; else if (s[i] === ")" && --n < 0) s = s.slice(0, i);
  s = s.replace(/[?!.,:;*_~'"\\…]+$/, "");
  return web(s) ? cx.addElement(cx.elt("URL", pos, pos + s.length)) : -1;
}

const md = parser.configure([Strikethrough, {
  remove: ["Link", "Image", "LinkEnd", "HTMLBlock", "LinkReference", "SetextHeading"],
  parseInline: [{ name: "Words", parse: link, before: "Emphasis" }, { name: "Bare", parse: bare, after: "Words" }],
}]);

const host = (s: string) => { try { return new URL(/^https?:\/\//i.test(s) ? s : "https://" + s).host.replace(/^www\./, ""); } catch { return ""; } };
// A label that is itself an address on another site is followed by the site the link leads to.
function elsewhere(label: string, href: string): string {
  const s = label.trim(), to = new URL(href);
  if (!/^(https?:\/\/\S+|[\p{L}\p{N}-]+(\.[\p{L}\p{N}-]+)*\.\p{L}{2,}([/?#:]\S*)?)$/iu.test(s) || to.pathname.endsWith("/" + s)) return "";
  return host(s) === to.host.replace(/^www\./, "") ? "" : ` (${to.host})`;
}

const flat = (n: ComponentChildren): string => typeof n === "string" ? n : Array.isArray(n) ? n.map(flat).join("") : n && typeof n === "object" && "props" in n ? flat((n as any).props.children) : "";

// At most `most` letters are drawn. Text is cut, never the source, so no half of a link shows.
function draw(src: string, most = Infinity): ComponentChildren[] {
  let left = most;
  const say = (s: string): string => {
    if (left < 0 || !s) return "";
    if (s.length <= left) { left -= s.length; return s; }
    s = s.slice(0, left).trimEnd() + "…"; left = -1; return s;
  };
  // The words between two places in n, with its own children drawn and its marks left out.
  const inside = (n: SyntaxNode, from: number, to: number, deep: number, tight: boolean, linked: boolean): ComponentChildren[] => {
    const out: ComponentChildren[] = [], text = (a: number, b: number) => { if (b > a) out.push(say(tight ? src.slice(a, b).replace(/\n[ \t]+/g, "\n") : src.slice(a, b))); };
    let at = from;
    for (let c = n.firstChild; c && left >= 0; c = c.nextSibling) {
      if (c.from < from || c.to > to) continue;
      text(at, c.from); at = c.to;
      if (/^(Emphasis|Strikethrough|Header|List|Quote|Code)Mark$/.test(c.name)) { if (c.name === "QuoteMark" && src[at] === " ") at++; } else out.push(one(c, deep + 1, tight, linked));
    }
    text(at, to);
    return out;
  };
  const link = (href: string, label: ComponentChildren) => { const more = elsewhere(flat(label), href); return <><a href={href} target="_blank" rel="noopener noreferrer">{label}</a>{more}</>; };
  const one = (n: SyntaxNode, deep: number, tight: boolean, linked: boolean): ComponentChildren => {
    const raw = src.slice(n.from, n.to), all = (t = tight) => inside(n, n.from, n.to, deep, t, linked);
    if (deep > 16) return say(raw);
    switch (n.name) {
      case "Paragraph": return <p>{all()}</p>;
      case "Blockquote": return <blockquote>{blocks(n, deep, true)}</blockquote>;
      case "BulletList": return <ul>{items(n, deep)}</ul>;
      case "OrderedList": return <ol>{items(n, deep)}</ol>;
      case "HorizontalRule": return <hr />;
      case "FencedCode": case "CodeBlock": return <pre><code>{say(n.getChildren("CodeText").map((c) => src.slice(c.from, c.to)).join(""))}</code></pre>;
      case "Emphasis": return <em>{all()}</em>;
      case "StrongEmphasis": return <strong>{all()}</strong>;
      case "Strikethrough": return <del>{all()}</del>;
      case "InlineCode": { const c = raw.replace(/^(`+)([^]*)\1$/, "$2"); return <code>{say(/^ .*[^ ].* $/.test(c) ? c.slice(1, -1) : c)}</code>; }
      case "Escape": return say(raw.slice(1));
      case "HardBreak": return say("\n");
      case "Link": case "Image": {
        const u = n.getChildren("URL").at(-1)!, address = src.slice(u.from, u.to), to = n.getChildren("LinkMark").at(-1)!.from, href = web(address)!;
        let label: ComponentChildren = n.name === "Image" ? say(src.slice(n.from + 2, to).replace(plainMark, "$1")) : inside(n, n.from + 1, to, deep, tight, true);
        if (!flat(label).trim() && left >= 0) label = say(address);
        return linked ? label : link(href, label);
      }
      case "URL": { const href = web(raw); return linked || !href ? say(raw) : link(href, say(raw)); }
      case "Autolink": { const u = raw.slice(1, -1), href = web(u); return linked || !href ? say(raw) : link(href, say(u)); }
      default: return /^ATXHeading/.test(n.name) ? <p><strong>{inside(n, n.firstChild!.to + (src[n.firstChild!.to] === " " ? 1 : 0), n.to, deep, tight, linked)}</strong></p> : say(raw);
    }
  };
  const blocks = (n: SyntaxNode, deep: number, tight = false) => { const out: ComponentChildren[] = []; for (let c = n.firstChild; c && left >= 0; c = c.nextSibling) if (!/Mark$/.test(c.name)) out.push(one(c, deep + 1, tight, false)); return out; };
  const items = (n: SyntaxNode, deep: number) => n.getChildren("ListItem").map((c) => left < 0 ? null : <li value={n.name === "OrderedList" ? parseInt(src.slice(c.from, c.to)) : undefined}>{blocks(c, deep + 1, true)}</li>);
  return blocks(md.parse(src).topNode, 0);
}

export function Rich({ text, most }: { text: string; most?: number }) {
  // Whatever cannot be read as Markdown still reads as typed.
  const body = useMemo(() => { const s = text.replace(/\r\n?/g, "\n").trim(); try { return draw(s, most); } catch { return [<p>{most && s.length > most ? s.slice(0, most) + "…" : s}</p>]; } }, [text, most]);
  return <div class="rich">{body}</div>;
}
// The words alone, for a line that is itself a link. A link the server cut short keeps its label.
export function plain(text: string): string {
  const s = text.replace(/!?\[([^\[\]\n]*)\]\([^()\s]*…$/, "$1…");
  try { return draw(s).map(flat).join(" ").trim(); } catch { return s; }
}
