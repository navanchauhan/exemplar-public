import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { bytes, complain, cx, headers, link, plural, Refused, request, save, say, Unreachable, type Attachment } from "./lib";
import { Dialog, Icon } from "./ui";

// The same limits as the server's, so that nobody waits for an upload that cannot succeed.
const MOST = 10,
  ONE = 64 << 20,
  ALL = 100 << 20;
// HEIC is left out on purpose: an iPhone then hands over a JPEG by itself.
const ACCEPT =
  "image/png,image/jpeg,image/gif,image/webp,image/avif,video/mp4,video/quicktime,video/webm,audio/mpeg,audio/mp4,audio/x-m4a,audio/aac,audio/wav,audio/ogg,audio/flac,audio/webm,.m4a,.mov,.m4v";

export type Pending = { id: string; file: File; url: string };
export type Files = {
  list: Pending[];
  add: (files: Iterable<File>) => void;
  remove: (id: string) => void;
  clear: () => void;
};

// Files chosen for a message that is not sent yet, by message box. They outlast the box, but not the page.
const waiting = new Map<string, Pending[]>(),
  none: Pending[] = [];
let count = 0;

export function useFiles(slot: string): Files {
  const [, redraw] = useState(0);
  const list = waiting.get(slot) ?? none;
  const put = (next: Pending[]) => {
    next.length ? waiting.set(slot, next) : waiting.delete(slot);
    redraw((n) => n + 1);
  };
  const now = () => waiting.get(slot) ?? none;
  return {
    list,
    add(files) {
      const next = [...now()];
      for (const file of files) {
        const total = next.reduce((n, x) => n + x.file.size, file.size);
        const no = !file.size
          ? "is empty."
          : /heic|heif/i.test(file.type + file.name.slice(-5))
            ? "is a HEIC picture. Save it as JPEG or PNG first."
            : file.type && (!/^(image|video|audio)\//.test(file.type) || /svg/.test(file.type))
              ? "can’t be attached. Pictures, video and sound can."
              : file.size > ONE
                ? "is larger than 64 MB."
                : total > ALL
                  ? "doesn’t fit. The files in one message can total 100 MB."
                  : next.length >= MOST
                    ? "doesn’t fit. A message can carry 10 files."
                    : "";
        if (no) say(`“${file.name}” ${no}`, undefined, true);
        else next.push({ id: String(++count), file, url: URL.createObjectURL(file) });
      }
      put(next);
    },
    remove(id) {
      const x = now().find((x) => x.id === id);
      if (x) URL.revokeObjectURL(x.url);
      put(now().filter((x) => x.id !== id));
    },
    clear() {
      for (const x of now()) URL.revokeObjectURL(x.url);
      put([]);
    },
  };
}

// post sends a message, with its files if it has any. progress runs from 0 to 1.
export function post(path: string, message: object, files: Pending[], key: string, progress: (part: number) => void): Promise<any> {
  if (!files.length) return request("POST", path, { body: message, key }).then((r) => r.json());
  const form = new FormData();
  form.append("message", JSON.stringify(message));
  for (const x of files) form.append("file", x.file, x.file.name);
  return new Promise((ok, no) => {
    const x = new XMLHttpRequest();
    x.open("POST", "/api/v1" + path);
    for (const [k, v] of Object.entries(headers({ "Idempotency-Key": key }))) x.setRequestHeader(k, v);
    x.upload.onprogress = (e) => e.lengthComputable && progress(e.loaded / e.total);
    x.onerror = x.onabort = () => no(new Unreachable("The files did not arrive."));
    x.onload = () => {
      let v: any = null;
      try {
        v = JSON.parse(x.responseText);
      } catch {}
      if (x.status < 300 && v) ok(v);
      else no(new Refused(x.status, v?.error?.code ?? "unavailable", v?.error?.message ?? "The server did not answer properly.", v?.error?.details));
    };
    x.send(form);
  });
}

// Around a message box: takes files dropped on it or pasted into it. Text that is pasted stays text.
export function Holding({ files, busy, children, class: c }: { files: Files; busy: boolean; children: ComponentChildren; class?: string }) {
  const [over, setOver] = useState(false);
  const has = (e: DragEvent) => !!e.dataTransfer && [...e.dataTransfer.types].includes("Files");
  return (
    <div
      class={cx(c, "holding", over && "over")}
      onPaste={(e) => {
        const f = e.clipboardData?.files;
        if (!f?.length || e.clipboardData!.getData("text/plain")) return;
        e.preventDefault();
        if (!busy) files.add(f);
      }}
      onDragOver={(e) => {
        if (!has(e)) return;
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={(e) => !e.currentTarget.contains(e.relatedTarget as Node) && setOver(false)}
      onDrop={(e) => {
        if (!has(e)) return;
        e.preventDefault();
        e.stopPropagation();
        setOver(false);
        if (!busy) files.add(e.dataTransfer!.files);
      }}
    >
      {children}
    </div>
  );
}

export function Attach({ files, busy }: { files: Files; busy: boolean }) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <button type="button" class="btn plain attach" disabled={busy} onClick={() => input.current!.click()}>
        <Icon n="clip" size={16} />
        Attach
      </button>
      <input
        ref={input}
        type="file"
        multiple
        hidden
        accept={ACCEPT}
        aria-label="Files to attach"
        onChange={(e) => {
          files.add([...(e.currentTarget.files ?? [])]);
          e.currentTarget.value = "";
        }}
      />
    </>
  );
}

const sort = (type: string) => type.split("/")[0];

// What will go with the message, before it is sent.
export function Chosen({ files, busy, part }: { files: Files; busy: boolean; part: number }) {
  if (!files.list.length) return null;
  return (
    <>
      <ul class="chosen" role="list" aria-label="Files to send">
        {files.list.map((x) => (
          <li key={x.id}>
            {sort(x.file.type) === "image" ? (
              <img src={x.url} alt="" />
            ) : sort(x.file.type) === "video" ? (
              <video src={x.url + "#t=0.001"} muted playsInline preload="metadata" aria-hidden="true" tabIndex={-1} />
            ) : (
              <span class="tile">
                <Icon n="sound" />
              </span>
            )}
            <span class="what">
              <b>{x.file.name}</b>
              <small>{bytes(x.file.size)}</small>
            </span>
            <button type="button" class="ib" aria-label={"Remove " + x.file.name} disabled={busy} onClick={() => files.remove(x.id)}>
              <Icon n="close" size={16} />
            </button>
          </li>
        ))}
      </ul>
      {busy && (
        <p class="note" role="status">
          {part < 1 ? `Sending, ${Math.round(part * 100)}%` : "Finishing"}
        </p>
      )}
    </>
  );
}

// For a card that is not open: how much there is to see.
export const Tally = ({ list }: { list?: Attachment[] }) =>
  list?.length ? (
    <p class="note tally">
      <Icon n="clip" size={14} />
      {plural(list.length, list.every((a) => sort(a.type) === "image") ? "picture" : list.every((a) => sort(a.type) === "video") ? "video" : list.every((a) => sort(a.type) === "audio") ? "recording" : "file")}
    </p>
  ) : null;

// The files of a message that was sent. at is the address of the document or project.
export function Attached({ at, list }: { at: string; list?: Attachment[] }) {
  if (!list?.length) return null;
  return (
    <div class="attached">
      {list.map((a) => (
        <Media key={a.id} at={at + "/attachments/" + a.id} a={a} />
      ))}
    </div>
  );
}

function Media({ at, a }: { at: string; a: Attachment }) {
  const kind = sort(a.type);
  // The author's browser fetches files by address. A share link's key only travels in a header, so those are fetched first.
  const [src, setSrc] = useState(link ? "" : "/api/v1" + at),
    [state, set] = useState<"" | "loading" | "failed" | "unplayable">(""),
    [open, show] = useState(false),
    made = useRef("");
  async function fetchIt() {
    set("loading");
    try {
      const b = await (await request("GET", at)).blob();
      made.current = URL.createObjectURL(b);
      setSrc(made.current);
      set("");
    } catch {
      set("failed");
    }
  }
  useEffect(() => {
    if (link && kind === "image") fetchIt();
    return () => URL.revokeObjectURL(made.current);
  }, []);
  async function take(e: Event) {
    if (!link) return;
    e.preventDefault();
    try {
      save(await (await request("GET", at)).blob(), a.name);
    } catch (e) {
      complain(e);
    }
  }
  const down = (
    <a class="ln" href={"/api/v1" + at + "?download=1"} download={a.name} aria-label={"Download " + a.name} onClick={take}>
      Download
    </a>
  );
  const facts = (
    <figcaption>
      <span class="name">{a.name}</span>
      <span>{bytes(a.size)}</span>
      {down}
    </figcaption>
  );
  if (state === "failed" || state === "unplayable")
    return (
      <figure class="file">
        <p class="note" role="status">
          {state === "failed" ? "This file didn’t load." : kind === "image" ? "This browser can’t show this picture." : "This browser can’t play this file."}
        </p>
        {facts}
      </figure>
    );
  if (kind === "image")
    return (
      <figure>
        <button type="button" class="pic" aria-label={"Open " + a.name} onClick={() => src && show(true)}>
          {src && <img src={src} alt={a.name} decoding="async" onError={() => set("unplayable")} />}
        </button>
        {open && (
          <Dialog title={a.name} wide class="viewer" onClose={() => show(false)}>
            <div class="full">
              <img src={src} alt={a.name} />
            </div>
            <footer>
              <span class="note">{bytes(a.size)}</span>
              {down}
            </footer>
          </Dialog>
        )}
      </figure>
    );
  return (
    <figure class={kind}>
      {!src ? (
        <button type="button" class="btn" disabled={state === "loading"} aria-label={"Load " + a.name} onClick={fetchIt}>
          <Icon n="play" size={16} />
          {state === "loading" ? "Loading" : kind === "video" ? "Load video" : "Load recording"}
        </button>
      ) : kind === "video" ? (
        // Asking for a moment just after the start makes phones draw the first picture.
        <video src={src + "#t=0.001"} controls playsInline preload="metadata" aria-label={a.name} onError={() => set("unplayable")} />
      ) : (
        <audio src={src} controls preload="metadata" aria-label={a.name} onError={() => set("unplayable")} />
      )}
      {facts}
    </figure>
  );
}
