import { useEffect, useState } from "preact/hooks";
import { Rich } from "./words";
import {
  api,
  ago,
  complain,
  copy,
  go,
  newId,
  say,
  type Actor,
  type Doc,
  type Feedback,
  type Thread,
  type Proposal,
} from "./lib";
import { Icon, IconButton } from "./ui";
import type { Agent } from "./agents";
import type { Project, Report } from "./projects";
import { Field, Heading, Loading, Route, Select, State, dateOf, useResource } from "./workspace-ui";

type OrderEvent = {
  action: string;
  actor: Actor;
  at: string;
  note: string;
  assignee: string;
  base_version: number;
  session_id?: string;
  project_pin?: string;
  proposal_id?: string;
  report_id?: string;
};
export type Order = {
  id: string;
  doc_id: string;
  project_id?: string;
  thread_id?: string;
  assignee: string;
  session_id?: string;
  goal: string;
  acceptance: string;
  state: string;
  status: string;
  created_at: string;
  history: OrderEvent[];
  sequence: number;
  base_version: number;
  project_pin?: string;
  scope: string[];
  dependencies: string[];
  holder?: Actor;
  lease_until?: string;
  proposal_id?: string;
  report_id?: string;
  receipt?: { id: string; at: string; author: Actor; note: string; verdict: "REVIEW" | "PASS" };
};
type Catalog = { agents: Agent[] };
type Target = { assignee: string; session_id: string };
type Docs = { docs: Doc[] };
const targetName = (o: { assignee: string; session_id?: string }) =>
  "@" + o.assignee + (o.session_id ? "/" + o.session_id : "");
const actions: Record<string, string> = {
  issue: "Issued",
  claim: "Claimed",
  release: "Released",
  progress: "Progress",
  block: "Decision requested",
  submit: "Submitted",
  verify: "Verified",
  reissue: "Reissued",
  renew: "Renewed",
};
const updateList = (items: string[], v: string) =>
  items.includes(v) ? items.filter((x) => x !== v) : [...items, v];
const docPath = (id: string, ref?: string) => "/d/" + id + (ref ? "?feedback=" + ref : "");

function Assignment({ list, value, change }: { list: Agent[]; value: Target; change: (t: Target) => void }) {
  const runs = list.find((a) => a.handle === value.assignee)?.sessions.filter((r) => r.active) || [];
  return (
    <div class="work-columns">
      <Select
        name="assignee"
        label="Assignee"
        required
        value={value.assignee}
        onChange={(assignee) => change({ assignee, session_id: "" })}
      >
        <option value="">Choose a profile</option>
        <option value="owner">Me · @owner</option>
        {list
          .filter((a) => !a.disabled)
          .map((a) => (
            <option key={a.id} value={a.handle}>
              {a.name} · @{a.handle}
            </option>
          ))}
      </Select>
      <Select
        name="session"
        label="Session"
        value={value.session_id}
        onChange={(session_id) => change({ ...value, session_id })}
      >
        <option value="">Any session</option>
        {value.session_id && !runs.some((r) => r.id === value.session_id) && (
          <option value={value.session_id}>Inactive · {value.session_id}</option>
        )}
        {runs.map((r) => (
          <option key={r.id} value={r.id}>
            {r.name} · {r.id.slice(-6)}
          </option>
        ))}
      </Select>
    </div>
  );
}
function NewOrder({ query }: { query: URLSearchParams }) {
  const profiles = useResource<Catalog>("/agents"),
    docs = useResource<Docs>("/docs"),
    projects = useResource<{ projects: Project[] }>("/projects");
  const [doc, selectDoc] = useState(query.get("doc") || ""),
    [project, selectProject] = useState(query.get("project") || "");
  const thread = query.get("thread") || "";
  const [target, setTarget] = useState<Target>({ assignee: "", session_id: "" }),
    [goal, setGoal] = useState(""),
    [accept, setAccept] = useState("");
  const [scope, setScope] = useState<string[]>([]),
    [paths, setPaths] = useState(""),
    [deps, setDeps] = useState<string[]>([]);
  const [busy, setBusy] = useState(false),
    [key] = useState(newId),
    [problem, setProblem] = useState("");
  const selected = projects.data?.projects.find((p) => p.id === project);
  const draft = useResource<Doc>(doc ? "/docs/" + doc : "");
  const related = useResource<{ orders: Order[] }>(doc ? "/orders?doc_id=" + doc : "");
  const candidates = related.data?.orders.filter((o) => (o.project_id || "") === project) || [];
  const discussion = useResource<{ thread?: Thread; proposal?: Proposal }>(
    doc && thread ? "/docs/" + doc + "/threads/" + thread : "",
  );
  const memo = discussion.data?.thread?.comments.at(-1)?.body || discussion.data?.proposal?.summary;
  const ready =
    !!draft.data &&
    !!goal.trim() &&
    !!accept.trim() &&
    !!target.assignee &&
    (!project || selected?.documents.includes(doc)) &&
    (!thread || !!discussion.data);
  const submit = async () => {
    if (!ready || busy) return;
    setBusy(true);
    setProblem("");
    try {
      const result = await api.post<Order>(
        "/orders",
        {
          doc_id: doc,
          project_id: project,
          thread_id: thread,
          project_pin: selected?.pin,
          base_version: draft.data!.version,
          goal,
          acceptance: accept,
          ...target,
          dependencies: deps,
          scope: [
            ...new Set([
              ...scope,
              ...paths
                .split("\n")
                .map((x) => x.trim())
                .filter(Boolean),
            ]),
          ],
        },
        { key },
      );
      go("/orders/" + result.id, true);
    } catch (e) {
      setProblem((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <Heading title="New work order" back="/orders" label="Work orders" />
      <form
        class="work-form"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        {thread && (
          <div class="work-note">
            {discussion.data ? (
              <>
                <Route to={docPath(doc, thread)}>{draft.data?.title || "Open discussion"}</Route>
                {discussion.data.thread?.anchor && <blockquote>{discussion.data.thread.anchor.quote}</blockquote>}
                {memo && <Rich text={memo} />}
              </>
            ) : (
              <Loading source={discussion} />
            )}
          </div>
        )}
        <Field
          label="Goal"
          name="goal"
          required
          value={goal}
          onInput={setGoal}
          placeholder="Check the table against the station log"
        />
        <Field
          label="Acceptance"
          name="acceptance"
          multi
          required
          value={accept}
          onInput={setAccept}
          placeholder="What evidence would make this complete?"
        />
        <div class="work-columns">
          {!thread && (
            <Select
              name="document"
              label="Document"
              required
              value={doc}
              onChange={(d) => {
                selectDoc(d);
                setScope([]);
                setPaths("");
                setDeps([]);
              }}
            >
              <option value="">Choose a document</option>
              {docs.data?.docs
                .filter((d) => !selected || selected.documents.includes(d.id))
                .map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.title || "Untitled"}
                  </option>
                ))}
            </Select>
          )}
          <Select
            name="project"
            label="Project"
            value={project}
            onChange={(p) => {
              selectProject(p);
              setDeps([]);
            }}
          >
            <option value="">No project</option>
            {projects.data?.projects
              .filter((p) => !doc || p.documents.includes(doc))
              .map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name} · revision {p.revision}
                </option>
              ))}
          </Select>
        </div>
        {draft.data ? (
          <p class="quiet">
            Pinned to draft version {draft.data.version}
            {selected ? " and brief revision " + selected.revision + " · " + selected.pin.slice(0, 12) : ""}.
          </p>
        ) : doc ? (
          <Loading source={draft} />
        ) : null}
        {profiles.data ? (
          <Assignment list={profiles.data.agents} value={target} change={setTarget} />
        ) : (
          <Loading source={profiles} />
        )}
        <p class="quiet">
          Assigning work doesn’t grant access. Manage profiles and keys in <Route to="/settings">Settings</Route>.
        </p>
        <fieldset class="work-pick">
          <legend>Allowed proposals</legend>
          <p class="quiet">Leave empty for analysis only. You decide whether to apply changes.</p>
          {["draft", ...(draft.data?.files.map((f) => f.path) || [])].map((name) => (
            <label class="work-check" key={name}>
              <input
                type="checkbox"
                name="scope"
                checked={scope.includes(name)}
                onChange={() => setScope(updateList(scope, name))}
              />
              {name === "draft" ? "Draft text" : name}
            </label>
          ))}
          <details>
            <summary>Allow new files</summary>
            <Field
              label="New file paths"
              multi
              rows={2}
              name="paths"
              value={paths}
              onInput={setPaths}
              placeholder="One exact path per line"
            />
          </details>
        </fieldset>
        {!!candidates.length && (
          <fieldset class="work-pick">
            <legend>Wait for verification of</legend>
            {candidates.map((o) => (
              <label class="work-check" key={o.id}>
                <input
                  type="checkbox"
                  name="dependency"
                  checked={deps.includes(o.id)}
                  onChange={() => setDeps(updateList(deps, o.id))}
                />
                {o.goal}
                <State value={o.state} />
              </label>
            ))}
          </fieldset>
        )}
        {problem && (
          <p role="alert">
            {problem}{" "}
            <button
              type="button"
              class="ln"
              onClick={() => {
                draft.refresh();
                projects.refresh();
                profiles.refresh();
                setProblem("");
              }}
            >
              Refresh pins
            </button>
          </p>
        )}
        <div class="work-end">
          <Route to={thread ? docPath(doc, thread) : "/orders"} cls="btn plain">
            Cancel
          </Route>
          <button type="submit" class="btn main" disabled={!ready || busy}>
            Issue order
          </button>
        </div>
      </form>
    </>
  );
}
export function OrderList({ items }: { items: Order[] }) {
  return (
    <ul role="list" class="work-list">
      {items.map((o) => (
        <li key={o.id}>
          <Route cls="work-row item" to={"/orders/" + o.id}>
            <div>
              <h3>{o.goal}</h3>
              <p>
                {targetName(o)} · Draft {o.base_version} · {ago(o.history.at(-1)?.at || o.created_at)}
              </p>
            </div>
            <State value={o.state} />
          </Route>
        </li>
      ))}
    </ul>
  );
}
export function Orders({ id, query }: { id?: string; query: URLSearchParams }) {
  const list = useResource<{ orders: Order[] }>(id ? "" : "/orders", 12000);
  const [filter, set] = useState("Active");
  if (id === "new") return <NewOrder query={query} />;
  if (id) return <OrderDetail id={id} />;
  const visible = list.data?.orders.filter(
    (o) =>
      filter === "All" ||
      (filter === "Active"
        ? o.state !== "verified"
        : filter === "Decisions"
          ? o.state === "blocked" || o.state === "review" || o.state === "stale"
          : o.state === "verified"),
  );
  return (
    <>
      <Heading title="Work orders">
        <Route cls="btn main" to="/orders/new">
          New order
        </Route>
      </Heading>
      <div class="work-filters">
        {["Active", "Decisions", "Verified", "All"].map((name) => (
          <button
            type="button"
            key={name}
            aria-pressed={name === filter}
            class={name === filter ? "btn" : "btn plain"}
            onClick={() => set(name)}
          >
            {name}
          </button>
        ))}
      </div>
      {!visible ? (
        <Loading source={list} />
      ) : visible.length ? (
        <OrderList items={visible} />
      ) : (
        <div class="work-empty">
          <h2>No {filter === "All" ? "" : filter.toLowerCase() + " "}work orders</h2>
          <p>Assign a document or a discussion to a profile. Progress and decisions stay with the order.</p>
        </div>
      )}
    </>
  );
}

function OrderDetail({ id }: { id: string }) {
  const source = useResource<Order>("/orders/" + id, 8000),
    o = source.data;
  const doc = useResource<Doc>(o ? "/docs/" + o.doc_id : "", 15000);
  const project = useResource<Project>(o?.project_id ? "/projects/" + o.project_id : "", 15000);
  const [seconds, setSeconds] = useState(0);
  useEffect(() => {
    if (!o?.lease_until) return;
    const remaining = () => Math.max(0, Math.ceil((Date.parse(o.lease_until!) - Date.now()) / 1000));
    setSeconds(remaining());
    const interval = setInterval(() => {
      const n = remaining();
      setSeconds(n);
      if (!n) {
        clearInterval(interval);
        source.refresh();
      }
    }, 1000);
    return () => clearInterval(interval);
  }, [o?.lease_until]);
  if (!o) return <Loading source={source} />;
  const base = "/orders/" + id;
  const pin = project.data?.pin;
  const ready = !!doc.data && (!o.project_id || !!project.data?.documents.includes(o.doc_id));
  const update = async (data: Record<string, unknown>) => {
    try {
      const next = await api.post<Order>(base + "/actions", data, { key: newId() });
      source.replace(next);
      return true;
    } catch (x) {
      complain(x);
      source.refresh();
      doc.refresh();
      project.refresh();
      return false;
    }
  };
  return (
    <>
      <Heading title={o.goal} back="/orders" label="Work orders">
        <State value={o.state} />
      </Heading>
      <div class="work-stack">
        <div class="work-details">
          <dl>
            <dt>Assigned to</dt>
            <dd>
              <button
                type="button"
                class="address"
                title="Copy address"
                onClick={() => copy(targetName(o)).then(() => say("Address copied."))}
              >
                {targetName(o)}
              </button>
            </dd>
            {o.holder && (
              <>
                <dt>Claimed by</dt>
                <dd>
                  {o.holder.name} {o.holder.session_id && "· " + o.holder.session_id} · {seconds}s remaining
                </dd>
              </>
            )}
            <dt>Document</dt>
            <dd>
              <Route to={docPath(o.doc_id)}>{doc.data?.title || "Open draft"}</Route> · version {o.base_version}
              {o.thread_id && (
                <>
                  {" "}
                  · <Route to={docPath(o.doc_id, o.thread_id)}>Open discussion</Route>
                </>
              )}
            </dd>
            {o.project_id && (
              <>
                <dt>Project</dt>
                <dd>
                  <Route to={"/collections/" + o.project_id}>{project.data?.name || "Open project"}</Route> ·{" "}
                  <code title={o.project_pin}>{o.project_pin?.slice(0, 12)}</code>
                </dd>
              </>
            )}
            <dt>Proposal scope</dt>
            <dd>{o.scope.map((v) => (v === "draft" ? "Draft text" : v)).join(", ") || "Analysis only"}</dd>
            {!!o.dependencies.length && (
              <>
                <dt>Depends on</dt>
                <dd>
                  {o.dependencies.map((v) => (
                    <Route cls="order-dep" key={v} to={"/orders/" + v}>
                      {v}
                    </Route>
                  ))}
                </dd>
              </>
            )}
            <dt>Acceptance</dt>
            <dd class="preserve">{o.acceptance}</dd>
          </dl>
          <div class="actions-row">
            <button type="button" class="quiet" onClick={() => copy(o.id).then(() => say("Order ID copied."))}>
              Copy order ID
            </button>
            <button
              type="button"
              class="quiet"
              onClick={() => {
                source.refresh();
                doc.refresh();
                project.refresh();
              }}
            >
              Refresh
            </button>
          </div>
        </div>
        {o.receipt && (
          <section class="work-note receipt">
            <div class="work-row">
              <h2>Verification receipt</h2>
              <State value={o.receipt.verdict} />
            </div>
            <p class="preserve">{o.receipt.note}</p>
            <p class="quiet">
              {o.receipt.author.name} · {dateOf(o.receipt.at)} · {o.receipt.id}
            </p>
            {o.receipt.verdict === "REVIEW" && <p>Author judgment recorded. Advisory checks remain advisory.</p>}
          </section>
        )}
        {o.state === "waiting" && <p class="work-note">Waiting for the orders listed above to be verified.</p>}
        {o.state === "stale" && (
          <p class="work-note">The document or project has changed. Review the new version before reissuing.</p>
        )}
        {(o.proposal_id || o.report_id) && (
          <div class="actions-row">
            {o.proposal_id && (
              <Route to={docPath(o.doc_id, o.proposal_id)} cls="btn">
                Review proposal
              </Route>
            )}
            {o.report_id && (
              <Route to={"/collections/" + o.project_id + "?report=" + o.report_id} cls="btn">
                View check report
              </Route>
            )}
          </div>
        )}
        {!o.receipt && o.assignee === "owner" && ["ready", "claimed"].includes(o.state) && (
          <PersonalWork order={o} update={update} claimed={source.replace} />
        )}
        <section>
          <h2>Progress and decisions</h2>
          <ol role="list" class="work-log">
            {o.history.map((ev, i) => (
              <li key={i}>
                <div class="work-row">
                  <h3>{actions[ev.action] || ev.action}</h3>
                  <time title={dateOf(ev.at)}>{ago(ev.at)}</time>
                </div>
                {ev.note && <p class="preserve">{ev.note}</p>}
                <p class="quiet">
                  {ev.actor.handle ? "@" + ev.actor.handle : ev.actor.name}
                  {ev.actor.session_id && " · " + ev.actor.session_id}
                  {["issue", "reissue"].includes(ev.action) && " → " + targetName(ev)} · Draft {ev.base_version}
                  {ev.project_pin && " · " + ev.project_pin.slice(0, 10)}
                </p>
              </li>
            ))}
          </ol>
        </section>
        {!o.receipt && <Decision order={o} ready={ready} pin={pin} version={doc.data?.version} update={update} />}
      </div>
    </>
  );
}

type Action = (data: Record<string, unknown>) => Promise<boolean>;
function Decision({
  order: o,
  ready,
  pin,
  version,
  update,
}: {
  order: Order;
  ready: boolean;
  pin?: string;
  version?: number;
  update: Action;
}) {
  const profiles = useResource<Catalog>("/agents");
  const [note, set] = useState(""),
    [target, assign] = useState<Target | null>(null),
    [sequence, expect] = useState<number | null>(null),
    [busy, working] = useState(false);
  const review = o.state === "review",
    urgent = review || ["blocked", "stale"].includes(o.state);
  const input = target || { assignee: o.assignee, session_id: o.session_id || "" };
  const changed = sequence != null && o.sequence !== sequence;
  const send = async (action: string) => {
    if (busy || changed || !note.trim()) return;
    working(true);
    const ok = await update({
      action,
      note,
      ...input,
      expected_sequence: o.sequence,
      base_version: version,
      project_pin: pin,
    });
    if (ok) {
      assign(null);
      set("");
      expect(null);
    }
    working(false);
  };
  const form = (
    <div class="flow-fields">
      {review && (
        <p>Verification records your assessment. Any proposal still needs a separate decision in the draft.</p>
      )}
      <Field
        label="Decision"
        name="decision"
        multi
        value={note}
        onInput={(v) => {
          set(v);
          expect((old) => (v ? old ?? o.sequence : null));
        }}
        placeholder={review ? "What did you verify?" : "What should the assignee do next?"}
      />
      {profiles.data && (
        <Assignment
          list={profiles.data.agents}
          value={input}
          change={(v) => {
            assign(v);
            expect(o.sequence);
          }}
        />
      )}
      <p class="quiet">
        Reissuing ends the current claim and returns the order to the assignee with draft version {version || "…"}
        {pin && " and brief " + pin.slice(0, 12)}.
      </p>
      {!ready && <p class="quiet">The draft must be available and still belong to its project.</p>}
      {changed && (
        <p role="alert">
          This order changed.{" "}
          <button type="button" class="ln" onClick={() => expect(o.sequence)}>
            I’ve reviewed the update
          </button>
        </p>
      )}
      <div class="work-end">
        <button
          type="button"
          class={review ? "btn" : "btn main"}
          disabled={!ready || changed || busy || !note.trim() || !input.assignee}
          onClick={() => send("reissue")}
        >
          Reissue order
        </button>
        {review && (
          <button
            type="button"
            class="btn main"
            disabled={!ready || changed || busy || !note.trim()}
            onClick={() => send("verify")}
          >
            Verify result
          </button>
        )}
      </div>
    </div>
  );
  return urgent ? (
    <section class="work-decision">
      <h2>{review ? "Review the result" : o.state === "stale" ? "Refresh the assignment" : "Your decision"}</h2>
      {form}
    </section>
  ) : (
    <details class="work-disclosure">
      <summary>Reassign or recover this order</summary>
      {form}
    </details>
  );
}

function PersonalWork({
  order: o,
  claimed,
  update,
}: {
  order: Order;
  claimed: (o: Order) => void;
  update: Action;
}) {
  const [lease, hold] = useState(""),
    [note, set] = useState(""),
    [busy, working] = useState(false);
  const [proposal, select] = useState("");
  const feedback = useResource<Feedback>(lease ? "/docs/" + o.doc_id + "/feedback" : "");
  const claim = async () => {
    working(true);
    try {
      const c = await api.post<{ order: Order; lease: string }>("/orders/" + o.id + "/claim");
      hold(c.lease);
      claimed(c.order);
    } catch (e) {
      complain(e);
    } finally {
      working(false);
    }
  };
  const send = async (action: string) => {
    if (busy) return;
    working(true);
    try {
      let report: Report | undefined;
      if (action === "submit" && o.project_id) {
        report = await api.post<Report>("/projects/" + o.project_id + "/checks", {
          doc_id: o.doc_id,
          proposal_id: proposal,
        });
        if (report.verdict === "FAIL") {
          say(
            "A check failed. Review the report before submitting.",
            { label: "View report", run: () => go("/collections/" + o.project_id + "?report=" + report!.id) },
            true,
          );
          return;
        }
      }
      const ok = await update({ action, lease, note, report_id: report?.id, proposal_id: proposal });
      if (ok && action !== "renew") {
        set("");
        if (action !== "progress") hold("");
      }
    } catch (e) {
      complain(e);
    } finally {
      working(false);
    }
  };
  if (o.state === "ready")
    return (
      <div>
        <button type="button" class="btn main" onClick={claim} disabled={busy}>
          Claim order
        </button>
      </div>
    );
  if (!lease)
    return <p class="work-note">Another session holds this claim. Wait for it to expire or reissue the order.</p>;
  const proposals =
    feedback.data?.proposals.filter(
      (p) => p.status === "pending" && p.author.kind === "owner" && p.base_version === o.base_version,
    ) || [];
  return (
    <div class="flow-fields">
      <Field name="progress" label="Progress or result" multi value={note} onInput={set} />
      {!!proposals.length && (
        <Select name="proposal" label="Proposal" value={proposal} onChange={select}>
          <option value="">No proposal</option>
          {proposals.map((p) => (
            <option key={p.id} value={p.id}>
              {p.summary}
            </option>
          ))}
        </Select>
      )}
      <div class="actions-row">
        {["renew", "release", "progress", "block", "submit"].map((a, i) => (
          <button
            key={a}
            type="button"
            disabled={busy || (a !== "renew" && !note.trim())}
            class={a === "submit" ? "btn main" : "btn"}
            onClick={() => send(a)}
          >
            {["Renew", "Release", "Save progress", "Ask for a decision", "Submit result"][i]}
          </button>
        ))}
      </div>
    </div>
  );
}
