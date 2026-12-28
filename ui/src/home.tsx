// A collection's homepage, drawn on the collection's page. It is the ordinary preview of that document, in the ordinary
// sandbox, made as tall as what it holds. Its figures are given nothing.
import { useEffect, useRef, useState } from "preact/hooks";
import { api, offline, type Meta } from "./lib";
import { answer, useOrdinaryFrame } from "./live";
import { dropFrame, FRAME_NAME, placeEmbeds } from "./embeds";
import { paint } from "./editor";
import { SANDBOX } from "./history";

const TALLEST = 30000,
  steady = CSS.supports("overflow-anchor", "auto"); // the browser keeps the reader's place when something above grows

export function Front({ doc, name, onSize }: { doc: Meta; name: string; onSize: () => void }) {
  const box = useRef<HTMLDivElement>(null),
    frames = useRef<{ live?: HTMLIFrameElement; next?: HTMLIFrameElement; grew: number[] }>({ grew: [] }),
    sized = useRef(onSize);
  const [state, setState] = useState<"opening" | "drawn" | "empty">("opening"),
    [failed, setFailed] = useState(""),
    [attempt, again] = useState(0);
  sized.current = onSize;
  useOrdinaryFrame();
  useEffect(() => {
    const r = frames.current;
    const heard = (e: MessageEvent) => {
      const m = e.data,
        from = [r.next, r.live].find((f) => f && f.contentWindow === e.source);
      if (!from || !box.current || m?.x !== 1) return; // a last word may come just as the page is left
      if (m.t === "ready") {
        paint(from.contentWindow!);
        from.contentWindow!.postMessage({ x: 1, t: "fit", title: name }, "*");
      } else if (m.t === "size") size(from, +m.h || 0, !!m.empty);
      else if (m.t === "embeds") placeEmbeds(from, m.list);
      else if (m.t === "call") answer(from, m);
      else if (m.t === "open") dispatchEvent(new CustomEvent("open-doc", { detail: m.doc }));
    };
    const size = (from: HTMLIFrameElement, h: number, empty: boolean) => {
      if (from === r.next) {
        dropFrame(r.live);
        r.live = from;
        r.next = undefined;
        r.grew = [];
        from.classList.add("live");
        setFailed("");
      }
      const b = box.current!,
        was = b.offsetHeight,
        now = empty ? 0 : Math.min(Math.ceil(h), TALLEST);
      // Something sized by its window grows with it for ever. Stop following, and let it scroll.
      if (now > was && was) {
        const t = Date.now();
        r.grew = [...r.grew.filter((x) => t - x < 2000), t];
        if (r.grew.length > 20) return;
      }
      const page = b.closest(".workspace"),
        above = !!page && page.scrollTop > 0 && b.getBoundingClientRect().bottom < innerHeight / 2;
      b.style.height = now + "px";
      if (above && !steady) page!.scrollTop += now - was;
      setState(empty ? "empty" : "drawn");
      sized.current();
    };
    const theme = () => r.live && paint(r.live.contentWindow!),
      dark = matchMedia("(prefers-color-scheme: dark)");
    addEventListener("message", heard);
    addEventListener("theme", theme);
    dark.addEventListener("change", theme);
    return () => {
      removeEventListener("message", heard);
      removeEventListener("theme", theme);
      dark.removeEventListener("change", theme);
    };
  }, [name]);
  useEffect(() => {
    let on = true;
    const r = frames.current;
    api.post<{ url: string }>(`/docs/${doc.id}/render`).then(
      ({ url }) => {
        if (!on) return;
        dropFrame(r.next);
        const f = document.createElement("iframe");
        f.title = doc.title || "Homepage";
        f.name = FRAME_NAME;
        f.setAttribute("sandbox", SANDBOX);
        f.allow = "fullscreen";
        f.src = url;
        r.next = f;
        box.current!.append(f);
      },
      (e) => on && setFailed(offline(e) ? "The homepage needs a connection." : e.message),
    );
    return () => {
      on = false;
    };
  }, [doc.id, doc.version, attempt]);
  return (
    <section class="front-page" aria-label="Homepage">
      <div class="front-frame" ref={box} />
      {failed ? (
        <p role="alert">
          {failed}{" "}
          <button type="button" class="btn" onClick={() => again(attempt + 1)}>
            Try again
          </button>
        </p>
      ) : state === "opening" ? (
        <p class="quiet">Opening…</p>
      ) : state === "empty" ? (
        <p class="quiet">The homepage is empty.</p>
      ) : null}
    </section>
  );
}
