// Mounts one interactive figure: export default function (root, ctx) { … }
type Ctx = { width: number; theme: "light" | "dark"; signal: AbortSignal; url(path: string): string; display(v: any): void };

export async function run(id: string, load: () => Promise<any>) {
  const root = document.getElementById(id)!, abort = new AbortController();
  const show = (e: any) => { root.innerHTML = ""; const p = document.createElement("pre"); p.className = "figure-error"; p.textContent = "This figure stopped: " + (e?.message || e); root.append(p); setTimeout(() => { throw e; }); };
  try {
    const m = await load();
    let f = m.default;
    if (f === undefined) throw new Error("it needs a default export, like export default function (root) { … }");
    const ctx: Ctx = {
      width: root.clientWidth, theme: matchMedia("(prefers-color-scheme: dark)").matches && document.documentElement.dataset.theme !== "light" || document.documentElement.dataset.theme === "dark" ? "dark" : "light",
      signal: abort.signal, url: (p) => new URL(p, document.baseURI).href,
      display: (v) => root.append(v instanceof Node ? v : Object.assign(document.createElement("pre"), { textContent: typeof v === "string" ? v : JSON.stringify(v, null, 2) })),
    };
    if (m.__react) { m.__react(root, f, ctx); return; }
    let out = typeof f === "function" ? f(root, ctx) : f;
    if (out?.then) out = await out;
    if (out instanceof Node && !root.contains(out)) root.append(out);
    if (typeof out === "function") abort.signal.addEventListener("abort", out);
  } catch (e) { show(e); }
  addEventListener("pagehide", () => abort.abort(), { once: true });
}
