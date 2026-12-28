import { useEffect, useRef, useState } from "preact/hooks";
import { ago, api, complain, cx, download, go, plural, say, type Meta, type Thread } from "./lib";
import { Dialog, Menu, type Item } from "./ui";
import { Ask, loadColls, Move, type Coll } from "./library";
import { Discussions } from "./discussion";
import { Front } from "./home";
import { OrderList, type Order } from "./orders";
import { Criteria, EditProject, Reports, Sources, type Project, type Report } from "./projects";
import { Heading, Loading, Route, dateOf, useResource } from "./workspace-ui";

export type Work = {
  collection: Coll;
  project: Project | null;
  documents: Meta[];
  orders: Order[];
  reports: Report[];
  threads: Thread[];
};

// A project is a collection with a brief, so both have this one page.
export function Collections({ id, query }: { id?: string; query: URLSearchParams }) {
  if (id === "new") return <EditProject />;
  if (!id) return <List />;
  const revision = query.get("revision");
  if (revision) return <Prior id={id} revision={revision} />;
  if (query.has("edit")) return <Edit id={id} />;
  return <Page id={id} report={query.get("report")} thread={query.get("thread")} />;
}

function List() {
  const list = useResource<{ collections: Coll[] }>("/collections");
  const briefs = useResource<{ projects: Project[] }>("/projects");
  const [naming, name] = useState(false);
  return (
    <>
      <Heading title="Collections">
        <div class="actions-row">
          <Route to="/collections/new" cls="btn plain">
            New project
          </Route>
          <button type="button" class="btn main" onClick={() => name(true)}>
            New collection
          </button>
        </div>
      </Heading>
      {!list.data ? (
        <Loading source={list} />
      ) : list.data.collections.length ? (
        <ul role="list" class="work-list projects">
          {list.data.collections.map((c) => {
            const brief = c.project && briefs.data?.projects.find((p) => p.id === c.id)?.brief;
            return (
              <li key={c.id}>
                <Route cls="work-row item" to={"/collections/" + c.id}>
                  <div>
                    <h2>{c.name}</h2>
                    {brief && <p class="work-excerpt">{brief}</p>}
                    <p>
                      {plural(c.count ?? 0, "document")}
                      {c.project && " · Project"}
                    </p>
                  </div>
                </Route>
              </li>
            );
          })}
        </ul>
      ) : (
        <div class="work-empty">
          <h2>Keep related writing together</h2>
          <p>
            A collection holds documents. Give it a brief when there is work to manage. You can always write without
            one.
          </p>
        </div>
      )}
      {naming && (
        <Ask
          title="New collection"
          label="Name"
          action="Create"
          onClose={() => name(false)}
          onDone={(v) =>
            api.post<Coll>("/collections", { name: v }).then((c) => {
              loadColls();
              go("/collections/" + c.id);
            }, complain)
          }
        />
      )}
    </>
  );
}

// The form keeps what it opened with, so nobody's newer brief is replaced unseen.
function Edit({ id }: { id: string }) {
  const work = useResource<Work>("/collections/" + id + "/work");
  if (!work.data) return <Loading source={work} />;
  const { project, collection, documents } = work.data;
  return project ? (
    <EditProject project={project} />
  ) : (
    <EditProject collection={{ ...collection, documents: documents.map((d) => d.id) }} />
  );
}

function Prior({ id, revision }: { id: string; revision: string }) {
  const project = useResource<Project>("/projects/" + id + "?revision=" + encodeURIComponent(revision));
  const docs = useResource<{ docs: Meta[] }>("/docs");
  const v = project.data;
  if (!v) return <Loading source={project} />;
  return (
    <>
      <Heading title={v.name} back={"/collections/" + id} label="Current revision" />
      <div class="work-stack">
        <Revision v={v} />
        <p class="work-note">This is a previous brief. Document links open the current drafts.</p>
        <Purpose v={v} />
        <section>
          <h2>Documents</h2>
          {!docs.data ? (
            <Loading source={docs} />
          ) : (
            <ul class="work-list" role="list">
              {v.documents.map((d) => (
                <li key={d}>
                  <Route cls="work-row item" to={"/d/" + d}>
                    <b>{docs.data!.docs.find((x) => x.id === d)?.title || "Unavailable document"}</b>
                  </Route>
                </li>
              ))}
            </ul>
          )}
        </section>
        <Sources v={v} />
        <section>
          <h2>Verification</h2>
          <Criteria v={v} />
        </section>
      </div>
    </>
  );
}

const Revision = ({ v }: { v: Project }) => (
  <div class="work-row revision">
    <span>
      Revision {v.revision} · {dateOf(v.created_at)}
      {v.created_by?.kind === "agent" && " · Started by " + v.created_by.name}
    </span>
    <code title={v.pin}>{v.pin.slice(0, 12)}</code>
  </div>
);

const Purpose = ({ v }: { v: Project }) => (
  <>
    {v.brief && (
      <section>
        <h2>Brief</h2>
        <p class="preserve">{v.brief}</p>
      </section>
    )}
    {v.requirements && (
      <section>
        <h2>Requirements</h2>
        <p class="preserve">{v.requirements}</p>
      </section>
    )}
  </>
);

// The homepage leads, then everything where it is filed.
function nest(docs: Meta[], home?: string | null) {
  const ids = new Set(docs.map((d) => d.id)),
    placed = new Set<string>(),
    out: { d: Meta; n: number }[] = [];
  const add = (d: Meta, n: number) => {
    if (placed.has(d.id)) return;
    placed.add(d.id);
    out.push({ d, n });
    for (const k of docs) if (k.parent_id === d.id) add(k, n + 1);
  };
  for (const d of docs) if (d.id === home) add(d, 0);
  for (const d of docs) if (!d.parent_id || !ids.has(d.parent_id)) add(d, 0);
  return out;
}

function Page({ id, report, thread }: { id: string; report: string | null; thread: string | null }) {
  const base = "/collections/" + id;
  const work = useResource<Work>(base + "/work", 15000);
  const [busy, working] = useState(false),
    [dialog, show] = useState<"name" | "remove" | Meta | null>(null);
  const moved = useRef(false);
  useEffect(() => {
    const move = () => (moved.current = true),
      ways = ["wheel", "touchstart", "pointerdown", "keydown"];
    for (const w of ways) addEventListener(w, move, { passive: true });
    return () => ways.forEach((w) => removeEventListener(w, move));
  }, []);
  if (!work.data) return <Loading source={work} />;
  const { collection: c, project: v, documents, orders } = work.data;
  const here = documents.filter((d) => d.collection_id === id),
    away = documents.filter((d) => d.collection_id !== id),
    front = here.find((d) => d.id === c.home_doc_id);
  // The homepage grows as it draws. Until the author moves, the discussion they came for stays in view.
  const settle = () => {
    if (thread && !moved.current) document.querySelector(".topic.on")?.scrollIntoView({ block: "center" });
  };
  const attempt = async (what: () => Promise<unknown>) => {
    if (busy) return;
    working(true);
    try {
      await what();
    } catch (e) {
      complain(e);
    } finally {
      working(false);
    }
  };
  const home = (doc: string | null) =>
    attempt(async () => {
      await api.patch("/collections/" + id, { home_doc_id: doc });
      work.refresh();
    });
  const start = (text: string, front: boolean) =>
    attempt(async () => {
      const d = await api.post<Meta>("/docs", { text, collection_id: id });
      if (front) await api.patch("/collections/" + id, { home_doc_id: d.id });
      go("/d/" + d.id);
    });
  const options = (d: Meta): Item[] => [
    d.id === c.home_doc_id
      ? { label: "Stop using as homepage", run: () => home(null) }
      : { label: "Make homepage", run: () => home(d.id) },
    { label: "Move…", run: () => show(d) },
  ];
  return (
    <>
      <Heading title={c.name} back="/collections" label="Collections">
        <div class="actions-row">
          {front && (
            <Route cls="btn plain" to={"/d/" + front.id}>
              Edit homepage
            </Route>
          )}
          {v ? (
            <>
              <button
                type="button"
                disabled={busy}
                class="btn plain"
                title="This ZIP includes private drafts and feedback."
                onClick={() => attempt(() => download("/projects/" + id + "/export"))}
              >
                {busy ? "Working…" : "Export project"}
              </button>
              <button type="button" class="btn" onClick={() => go(base + "?edit=1")}>
                Edit brief
              </button>
            </>
          ) : (
            <>
              <Route cls="btn" to={base + "?edit=1"}>
                Add a brief
              </Route>
              <Menu
                label="Collection options"
                items={() => [
                  { label: "Rename…", run: () => show("name") },
                  { label: "Remove collection…", bad: true, run: () => show("remove") },
                ]}
              />
            </>
          )}
        </div>
      </Heading>
      <div class="work-stack">
        {v && <Revision v={v} />}
        {front && <Front key={front.id} doc={front} name={c.name} onSize={settle} />}
        <section>
          <div class="work-row">
            <h2>Documents</h2>
            <div class="actions-row">
              {!c.home_doc_id && (
                <button type="button" class="btn plain" disabled={busy} onClick={() => start("# " + c.name + "\n\n", true)}>
                  Write a homepage
                </button>
              )}
              <button type="button" class="btn" disabled={busy} onClick={() => start("", false)}>
                New document
              </button>
            </div>
          </div>
          {!here.length && <p class="quiet">Nothing is filed here yet.</p>}
          <ul class="work-list shelf" role="list">
            {nest(here, c.home_doc_id).map(({ d, n }) => {
              const front = d.id === c.home_doc_id;
              return (
                <li key={d.id} class={cx("shelf-row", front && "front")} style={{ "--in": Math.min(n, 5) } as any}>
                  <Route cls="item" to={"/d/" + d.id}>
                    <b>{d.title || "Untitled"}</b>
                    <span class="quiet marks">
                      {front && <span class="mark">Homepage</span>}
                      <span>{ago(d.updated_at)}</span>
                      {!!d.open_feedback && <span>{plural(d.open_feedback, "open item")}</span>}
                      {v && !v.documents.includes(d.id) && <span>Not in the brief</span>}
                    </span>
                  </Route>
                  <Menu label={"Options for " + (d.title || "Untitled")} items={() => options(d)} />
                </li>
              );
            })}
          </ul>
          {!!away.length && (
            <>
              <h3>In the brief, filed elsewhere</h3>
              <ul class="work-list shelf" role="list">
                {away.map((d) => (
                  <li key={d.id} class="shelf-row">
                    <Route cls="item" to={"/d/" + d.id}>
                      <b>{d.title || "Untitled"}</b>
                      <span class="quiet marks">
                        <span>{ago(d.updated_at)}</span>
                      </span>
                    </Route>
                    <Menu
                      label={"Options for " + (d.title || "Untitled")}
                      items={() => [{ label: "Move…", run: () => show(d) }]}
                    />
                  </li>
                ))}
              </ul>
            </>
          )}
        </section>
        {v && <Purpose v={v} />}
        {v && <Discussions project={id} focus={thread} shared={!!v.documents.length} />}
        {v && <Sources v={v} />}
        {v && (
          <section>
            <h2>Verification</h2>
            <Criteria v={v} />
            <Reports
              project={v}
              initial={report}
              title={(d) => documents.find((x) => x.id === d)?.title || "Untitled"}
            />
          </section>
        )}
        {(v || !!orders.length) && (
          <section>
            <div class="work-row">
              <h2>Work orders</h2>
              {!!v?.documents.length && (
                <Route
                  cls="btn"
                  to={"/orders/new?project=" + id + (v.documents.length === 1 ? "&doc=" + v.documents[0] : "")}
                >
                  New order
                </Route>
              )}
            </div>
            {orders.length ? <OrderList items={orders} /> : <p class="quiet">No work has been assigned.</p>}
          </section>
        )}
        {!!v && v.revision > 1 && (
          <details class="work-disclosure">
            <summary>Previous revisions</summary>
            <div class="actions-row">
              {Array.from({ length: v.revision - 1 }, (_, i) => v.revision - 1 - i).map((n) => (
                <Route key={n} to={base + "?revision=" + n}>
                  Revision {n}
                </Route>
              ))}
            </div>
          </details>
        )}
      </div>
      {dialog === "name" && (
        <Ask
          title="Rename collection"
          label="Name"
          value={c.name}
          action="Rename"
          onClose={() => show(null)}
          onDone={(name) =>
            attempt(async () => {
              await api.patch("/collections/" + id, { name });
              loadColls();
              work.refresh();
            })
          }
        />
      )}
      {dialog === "remove" && (
        <Remove
          c={c}
          onClose={() => show(null)}
          onDone={() => {
            go("/collections");
            say(`Removed “${c.name}”. Its documents are still in your library.`);
          }}
        />
      )}
      {dialog && typeof dialog === "object" && (
        <Move
          doc={dialog.id}
          title={dialog.title || "Untitled"}
          at={dialog.collection_id}
          onClose={() => show(null)}
          onDone={work.refresh}
        />
      )}
    </>
  );
}

export function Remove({ c, onClose, onDone }: { c: Coll; onClose: () => void; onDone: () => void }) {
  return (
    <Dialog title={`Remove “${c.name}”?`} class="small" onClose={onClose}>
      <div class="pane">
        <p>Its documents stay, without a collection. Agents limited to it lose access.</p>
        <div class="acts end">
          <button type="button" class="btn plain" onClick={onClose}>
            Cancel
          </button>
          <button
            type="button"
            class="btn main bad"
            onClick={() => {
              onClose();
              api.del("/collections/" + c.id).then(() => {
                loadColls();
                onDone();
              }, complain);
            }}
          >
            Remove
          </button>
        </div>
      </div>
    </Dialog>
  );
}
