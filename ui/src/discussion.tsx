import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { api, ago, complain, cx, ink, keys, newId, Refused, say, type Thread } from "./lib";
import { Attach, Attached, Chosen, Holding, post, useFiles } from "./attachments";
import { Mention } from "./feedback";
import { Rich } from "./words";
import { Grow, Who } from "./ui";
import { Loading, useResource } from "./workspace-ui";

type Talk = { project_id: string; revision: number; threads: Thread[] };

// Words not yet sent stay in this browser until they are sent or cancelled.
function useDraft(slot: string) {
  const [value, set] = useState(sessionStorage.getItem(slot) ?? "");
  return [
    value,
    (v: string) => {
      set(v);
      v ? sessionStorage.setItem(slot, v) : sessionStorage.removeItem(slot);
    },
  ] as const;
}
const add = (text: string, who: string) => (text ? text.trimEnd() + " " : "") + who + " ";

export function Discussions({ project, focus, shared }: { project: string; focus: string | null; shared: boolean }) {
  const base = "/projects/" + project + "/threads";
  const list = useResource<Talk>(base, 4000);
  // A dropped connection must not take the conversation, or a half-written reply, off the page.
  const last = useRef<Talk | undefined>(undefined);
  if (list.data) last.current = list.data;
  const threads = last.current?.threads;
  const newest = (t: Thread) => t.comments[t.comments.length - 1].created_at;
  const sorted = [...(threads || [])].sort((a, b) => newest(b).localeCompare(newest(a)));
  const open = sorted.filter((t) => !t.resolved),
    settled = sorted.filter((t) => t.resolved);
  const card = (t: Thread) => (
    <li key={t.id}>
      <Topic thread={t} base={base} focus={t.id === focus} refresh={list.refresh} />
    </li>
  );
  return (
    <section>
      <h2>Discussion</h2>
      <Start base={base} refresh={list.refresh} />
      {!shared && <p class="quiet">Only you can see this. Add a document to bring in your agents.</p>}
      {!threads ? (
        <Loading source={list} />
      ) : (
        <>
          {!!open.length && (
            <ul class="work-list talk" role="list">
              {open.map(card)}
            </ul>
          )}
          {!!settled.length && (
            <details class="work-disclosure" open={settled.some((t) => t.id === focus)}>
              <summary>Resolved · {settled.length}</summary>
              <ul class="work-list talk" role="list">
                {settled.map(card)}
              </ul>
            </details>
          )}
          {focus && !threads.some((t) => t.id === focus) && <p role="status">This discussion is unavailable.</p>}
        </>
      )}
    </section>
  );
}

function Start({ base, refresh }: { base: string; refresh: () => void }) {
  const [body, set] = useDraft("x:t:" + base),
    files = useFiles("x:t:" + base),
    [part, setPart] = useState(0),
    [busy, setBusy] = useState(false),
    [key, setKey] = useState(newId());
  const ready = !!body.trim() || files.list.length > 0;
  // Other files make another message, even if an earlier try got through unnoticed.
  useEffect(() => setKey(newId()), [files.list]);
  async function send() {
    if (!ready || busy) return;
    setPart(0);
    setBusy(true);
    try {
      await post(base, { body: body.trim() }, files.list, key, setPart);
      set("");
      files.clear();
      setKey(newId());
      refresh();
    } catch (e) {
      complain(e);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Holding class="reply" files={files} busy={busy}>
      <Grow label="Message" placeholder="Ask something, or leave a note" value={body} onInput={set} onSend={send} />
      <Chosen files={files} busy={busy} part={part} />
      {body && <Mention insert={(who) => set(add(body, who))} />}
      <div class="actions-row">
        {(body || files.list.length > 0) && (
          <button type="button" class="btn main" disabled={busy || !ready} onClick={send}>
            Start discussion
          </button>
        )}
        <Attach files={files} busy={busy} />
        {body && <kbd>{keys("Mod-Enter")}</kbd>}
      </div>
    </Holding>
  );
}

function Topic({
  thread: t,
  base,
  focus,
  refresh,
}: {
  thread: Thread;
  base: string;
  focus: boolean;
  refresh: () => void;
}) {
  const slot = "x:t:" + t.id,
    at = base + "/" + t.id,
    latest = t.comments[t.comments.length - 1].id;
  const [body, set] = useDraft(slot),
    files = useFiles(slot),
    [part, setPart] = useState(0),
    begun = !!body || files.list.length > 0,
    ready = !!body.trim() || files.list.length > 0,
    [writing, write] = useState(begun),
    [read, setRead] = useState(sessionStorage.getItem(slot + ":after") || latest),
    [busy, setBusy] = useState(false),
    [key, setKey] = useState(newId());
  const card = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    if (focus) card.current?.scrollIntoView({ block: "center" });
  }, [focus]);
  // A reply answers what was on the page when it was begun.
  useEffect(() => {
    if (begun) sessionStorage.setItem(slot + ":after", read);
    else {
      sessionStorage.removeItem(slot + ":after");
      setRead(latest);
    }
  }, [begun, read, latest]);
  useEffect(() => setKey(newId()), [files.list]);
  const changed = begun && read !== latest;
  async function act(fn: () => Promise<unknown>) {
    if (busy) return;
    setBusy(true);
    try {
      await fn();
    } catch (e) {
      if (e instanceof Refused && e.code === "newer_message") say("Someone replied while you were writing.");
      else complain(e);
    } finally {
      setBusy(false);
      refresh();
    }
  }
  const send = () => {
    if (!ready || changed) return;
    act(async () => {
      setPart(0);
      await post(at + "/replies", { body: body.trim(), after: read }, files.list, key, setPart);
      set("");
      files.clear();
      setKey(newId());
      write(false);
    });
  };
  return (
    <article class={cx("topic", focus && "on")} data-id={t.id} ref={card} style={{ "--ink": ink(t.author) } as any}>
      {t.comments.map((c, i) => (
        <div class={i ? "turn" : "root"} key={c.id}>
          <p class="by">
            <Who a={c.author} />
            {!i && t.kind === "question" && <span class="kind">asks</span>}
            <time title={new Date(c.created_at).toLocaleString()}>{ago(c.created_at, true)}</time>
          </p>
          {c.body && <Rich text={c.body} />}
          <Attached at={base.replace(/\/threads$/, "")} list={c.attachments} />
        </div>
      ))}
      {t.resolved && <p class="quiet">Resolved{t.resolved_by && " by " + t.resolved_by.name}</p>}
      {writing ? (
        <Holding class="reply" files={files} busy={busy}>
          <Grow label="Reply" placeholder="Reply" value={body} onInput={set} onSend={send} focus />
          <Chosen files={files} busy={busy} part={part} />
          <Mention insert={(who) => set(add(body, who))} />
          {changed && (
            <p role="status">
              A newer reply arrived. {files.list.length ? "Your message is" : "Your words are"} still here.{" "}
              <button
                type="button"
                class="ln"
                onClick={() => {
                  setRead(latest);
                  setKey(newId());
                }}
              >
                I’ve read the update
              </button>
            </p>
          )}
          <div class="actions-row">
            <button type="button" class="btn main" disabled={busy || changed || !ready} onClick={send}>
              Send reply
            </button>
            <Attach files={files} busy={busy} />
            <button
              type="button"
              class="btn plain"
              disabled={busy}
              onClick={() => {
                set("");
                files.clear();
                write(false);
              }}
            >
              Cancel
            </button>
          </div>
        </Holding>
      ) : (
        <div class="actions-row">
          <button type="button" class="quiet" onClick={() => write(true)}>
            Reply
          </button>
          <button
            type="button"
            class="quiet"
            disabled={busy}
            onClick={() => act(() => api.post(at + (t.resolved ? "/reopen" : "/resolve")))}
          >
            {t.resolved ? "Reopen" : "Resolve"}
          </button>
        </div>
      )}
    </article>
  );
}
