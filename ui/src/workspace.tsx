import { useEffect, useState } from "preact/hooks";
import { api, ago, complain, cx, go, me, use, type Actor } from "./lib";
import { Icon, IconButton, Who } from "./ui";
import { Heading, Loading, Route, useResource } from "./workspace-ui";
import { Collections } from "./collections";
import { plain } from "./words";
import { Orders } from "./orders";

type Activity = {
  cursor: string;
  doc_id: string;
  project_id?: string;
  title: string;
  ref: string;
  kind: string;
  summary: string;
  actor: Actor;
  created_at: string;
  session_id?: string;
};
type Mail = { event: Activity; unread: boolean; following: boolean; snoozed_until?: string; reason: string };
type MailList = { items: Mail[]; cursor: string };
export const inWorkspace = (p: string) => /^\/(inbox|orders|collections|projects)(?:[/?]|$)/.test(p);
const sections = [
  ["inbox", "Inbox"],
  ["orders", "Work orders"],
  ["collections", "Collections"],
];

export function LibraryLinks({ close }: { close: () => void }) {
  const profile = use(me);
  const mail = useResource<MailList>(profile?.role === "owner" ? "/inbox?unread=true" : "");
  if (profile?.role !== "owner") return null;
  return (
    <div class="library-work">
      {sections.map(([route, name], i) => (
        <Route key={route} to={"/" + route} label={name} close={close}>
          <Icon n={["talk", "check", "folder"][i]} size={16} />
          {name}
          {!i && !!mail.data?.items.length && <span aria-hidden="true">{mail.data.items.length}</span>}
        </Route>
      ))}
    </div>
  );
}

export function Workspace({ path, writing }: { path: string; writing: string }) {
  const who = use(me);
  const url = new URL(path, location.origin);
  const [, first, id] = url.pathname.split("/");
  const section = first === "projects" ? "collections" : first; // earlier addresses open the same pages
  const active = sections.find((x) => x[0] === section);
  useEffect(() => {
    document.title = (active?.[1] || "Library") + " · Exemplar";
    document.querySelector(".workspace")?.scrollTo({ top: 0 });
  }, [path]);
  if (!who) return null;
  if (who.role !== "owner")
    return (
      <main class="lost">
        <h1>Private workspace</h1>
        <p>Only the author can open this page.</p>
        <Route to="/">Back to writing</Route>
      </main>
    );
  return (
    <div class="workspace">
      <header class="workspace-top">
        <Route to={writing} label="Back to writing" cls="write-back">
          <Icon n="back" size={16} />
          <span>Writing</span>
        </Route>
        <nav aria-label="Workspace">
          {sections.map(([route, name]) => (
            <Route key={route} current={section === route} to={"/" + route}>
              {name}
            </Route>
          ))}
        </nav>
        <IconButton icon="cog" label="Settings" onClick={() => go("/settings")} />
      </header>
      <main class="work-body" key={path}>
        {section === "inbox" ? (
          <Inbox />
        ) : section === "collections" ? (
          <Collections id={id} query={url.searchParams} />
        ) : (
          <Orders id={id} query={url.searchParams} />
        )}
      </main>
    </div>
  );
}

function Inbox() {
  const [filter, setFilter] = useState("All"),
    [busy, setBusy] = useState("");
  const list = useResource<MailList>(filter === "Snoozed" ? "/inbox?snoozed=true" : "/inbox", 15000);
  const waiting = list.data?.items.filter((row) => row.unread).length || 0;
  const shown = list.data?.items.filter((row) => filter !== "Unread" || row.unread);
  async function update(row: Mail, action: string, destination?: string) {
    if (busy) return;
    setBusy(row.event.ref);
    try {
      const m = await api.put<Mail>("/inbox/" + row.event.ref, {
        action,
        cursor: row.event.cursor,
        until: action === "snooze" ? new Date(Date.now() + 86400000).toISOString() : undefined,
      });
      if (list.data)
        list.replace({
          ...list.data,
          items: list.data.items
            .map((x) => (x.event.ref === row.event.ref ? m : x))
            .filter((x) => !!x.snoozed_until === (filter === "Snoozed")),
        });
      if (destination) go(destination);
    } catch (e) {
      complain(e);
    } finally {
      setBusy("");
    }
  }
  return (
    <>
      <Heading title="Inbox">
        <IconButton icon="clock" label="Refresh inbox" onClick={list.refresh} />
      </Heading>
      <div class="work-filters">
        {["All", "Unread", "Snoozed"].map((x) => (
          <button
            type="button"
            key={x}
            class={cx("btn", filter !== x && "plain")}
            aria-label={x}
            aria-pressed={filter === x}
            onClick={() => setFilter(x)}
          >
            {x}
            {x === "Unread" && filter !== "Snoozed" && !!waiting && <span>{waiting}</span>}
          </button>
        ))}
      </div>
      {!shown ? (
        <Loading source={list} />
      ) : !shown.length ? (
        <div class="work-empty">
          <h2>
            {filter === "Unread"
              ? "You’re caught up"
              : filter === "Snoozed"
                ? "Nothing snoozed"
                : "No feedback yet"}
          </h2>
          <p>
            {filter === "Snoozed"
              ? "Snooze a conversation to bring it back tomorrow."
              : "New feedback and updates from your agents will appear here."}
          </p>
        </div>
      ) : (
        <ul role="list" class="work-list mail">
          {shown.map((row) => {
            const e = row.event,
              isOrder = e.kind.startsWith("order."),
              isReview = e.kind.startsWith("review.");
            const dest = isOrder
              ? "/orders/" + e.ref
              : e.project_id
                ? "/collections/" + e.project_id + "?thread=" + e.ref
                : "/d/" + e.doc_id + "?feedback=" + e.ref;
            const link = isOrder ? "Open order" : isReview ? "Open review" : "Open discussion";
            return (
              <li class={cx("mail-row", row.unread && "new")} key={e.ref}>
                <div class="work-row">
                  <div class="mail-sender">
                    <Who a={e.actor} />
                    {e.actor.handle && <span class="quiet">@{e.actor.handle}</span>}
                  </div>
                  <time title={new Date(e.created_at).toLocaleString()}>{ago(e.created_at)}</time>
                </div>
                <a
                  class="mail-subject"
                  aria-label={link}
                  href={dest}
                  onClick={(ev) => {
                    if (ev.metaKey || ev.ctrlKey || ev.shiftKey) return;
                    ev.preventDefault();
                    if (row.unread) update(row, "read", dest);
                    else go(dest);
                  }}
                >
                  <h2>{e.title || "Untitled"}</h2>
                  <p>{(e.summary && plain(e.summary)) || link}</p>
                </a>
                <div class="actions-row">
                  <button
                    type="button"
                    class="quiet"
                    disabled={!!busy}
                    onClick={() => update(row, row.unread ? "read" : "unread")}
                  >
                    {row.unread ? "Mark read" : "Mark unread"}
                  </button>
                  <button
                    type="button"
                    class="quiet"
                    disabled={!!busy}
                    title={row.snoozed_until ? "Return to inbox" : "Hide for 24 hours"}
                    onClick={() => update(row, row.snoozed_until ? "unsnooze" : "snooze")}
                  >
                    {row.snoozed_until ? "Bring back" : "Snooze"}
                  </button>
                  <button
                    type="button"
                    class="quiet"
                    disabled={!!busy}
                    onClick={() => update(row, row.following ? "unfollow" : "follow")}
                  >
                    {row.following ? "Unfollow" : "Follow"}
                  </button>
                  {row.snoozed_until && (
                    <small class="quiet">Until {new Date(row.snoozed_until).toLocaleString()}</small>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </>
  );
}
