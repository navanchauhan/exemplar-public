// A sandboxed page hands its restrictions down to whatever it embeds, which stops video players and most other embeds from
// starting. So the page only marks where an embed goes, and the real one is drawn here, over that spot. It keeps its own
// origin, which can never be this one: a frame allowed both scripts and this origin would be out of the sandbox.
export const FRAME_NAME = "exemplar";
type Spot = { id: number; src: string; title: string; x: number; y: number; w: number; h: number };
const live = new WeakMap<HTMLIFrameElement, { layer: HTMLElement; made: Map<number, HTMLIFrameElement> }>();
const allowed = (src: unknown) => { try { const u = new URL(String(src)); return u.protocol === "https:" && u.host !== location.host ? u.href : null; } catch { return null; } };

export function placeEmbeds(frame: HTMLIFrameElement, spots: Spot[]) {
  let l = live.get(frame);
  if (!l) { const layer = document.createElement("div"); layer.className = "embeds"; frame.after(layer); live.set(frame, l = { layer, made: new Map() }); }
  const { layer, made } = l, seen = new Set<number>();
  Object.assign(layer.style, { left: frame.offsetLeft + "px", top: frame.offsetTop + "px", width: frame.clientWidth + "px", height: frame.clientHeight + "px" });
  for (const s of (Array.isArray(spots) ? spots : []).slice(0, 60)) {
    const src = allowed(s?.src); if (!src) continue;
    seen.add(s.id); let f = made.get(s.id);
    if (!f || f.dataset.src !== src) {
      f?.remove(); f = document.createElement("iframe"); f.dataset.src = src; f.title = String(s.title || new URL(src).host).slice(0, 200); f.loading = "lazy";
      f.setAttribute("sandbox", "allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox allow-presentation");
      f.allow = "fullscreen; autoplay; encrypted-media; picture-in-picture"; f.referrerPolicy = "strict-origin"; // players refuse to start without a referring site
      f.src = src; made.set(s.id, f); layer.append(f);
    }
    Object.assign(f.style, { transform: `translate(${+s.x || 0}px, ${+s.y || 0}px)`, width: (+s.w || 0) + "px", height: (+s.h || 0) + "px" });
  }
  for (const [id, f] of made) if (!seen.has(id)) { f.remove(); made.delete(id); }
}
export function dropFrame(frame?: HTMLIFrameElement) { if (!frame) return; live.get(frame)?.layer.remove(); live.delete(frame); frame.remove(); }
