import { useState } from "preact/hooks";
import { api, ago, complain, download, go, newId, plural, type Actor, type Feedback, type Meta } from "./lib";
import { IconButton } from "./ui";
import { loadColls } from "./library";
import { Field, Heading, Loading, Route, Select, State, dateOf, useResource } from "./workspace-ui";

type Source = { id: string; title: string; text: string; url?: string };
const kinds = {
  contains: "Contains text",
  excludes: "Excludes text",
  words_at_most: "Word limit",
  quote: "Exact quotation",
  citation: "Source reference",
  calculation: "Arithmetic",
  csv_total: "CSV column total",
  slides: "Slide count",
  figure: "Interactive figure builds",
  judgment: "Editorial judgment",
};
type Kind = keyof typeof kinds;
type Criterion = {
  kind: Kind;
  label?: string;
  value?: string;
  source_id?: string;
  path?: string;
  expression?: string;
  column?: string;
};
type Brief = {
  name: string;
  brief: string;
  requirements: string;
  documents: string[];
  sources: Source[];
  checks: Criterion[];
};
export type Project = Brief & {
  id: string;
  revision: number;
  pin: string;
  created_at: string;
  created_by?: Actor;
};
export type Report = {
  id: string;
  doc_id: string;
  project_id: string;
  project_revision: number;
  project_pin: string;
  version: number;
  proposal_id?: string;
  created_at: string;
  actor: Actor;
  verdict: "PASS" | "FAIL" | "REVIEW";
  checks: { kind: Kind; label: string; status: string; enforcement: string; detail: string }[];
};
const empty: Brief = { name: "", brief: "", requirements: "", documents: [], sources: [], checks: [] };

function CheckEditor({
  v,
  change,
  sources,
  index,
}: {
  v: Criterion;
  change: (c: Criterion) => void;
  sources: Source[];
  index: number;
}) {
  const label: Partial<Record<Kind, string>> = {
    contains: "Required text",
    excludes: "Forbidden text",
    words_at_most: "Maximum words",
    quote: "Exact passage",
    calculation: "Expected value",
    csv_total: "Expected total",
    slides: "Number of slides",
  };
  const f = (key: keyof Criterion, title: string, placeholder?: string) => (
    <Field
      name={key + "-" + index}
      label={title}
      value={v[key] || ""}
      placeholder={placeholder}
      onInput={(x) => change({ ...v, [key]: x })}
      required
    />
  );
  return (
    <>
      <Select
        name={"kind-" + index}
        label="Check type"
        value={v.kind}
        onChange={(x) => change({ kind: x as Kind })}
      >
        {Object.entries(kinds).map(([k, n]) => (
          <option key={k} value={k}>
            {n}
          </option>
        ))}
      </Select>
      {(v.kind === "quote" || v.kind === "citation") && (
        <Select
          name={"source-" + index}
          label="Source"
          required
          value={v.source_id || ""}
          onChange={(source_id) => change({ ...v, source_id })}
        >
          <option value="">{sources.length ? "Choose a source" : "Add a source above"}</option>
          {sources.map((s, i) => (
            <option key={i} value={s.id}>
              {s.title || s.id}
            </option>
          ))}
        </Select>
      )}
      {v.kind === "calculation" && f("expression", "Expression", "(2.25 + 2.5) / 2")}
      {v.kind === "csv_total" && (
        <div class="work-columns">
          {f("path", "CSV file", "measurements.csv")}
          {f("column", "Column", "hours")}
        </div>
      )}
      {v.kind === "figure" && f("path", "Figure file", "fig/tides.js")}
      {v.kind === "judgment" && (
        <>
          {f("label", "Review question", "Is each inference supported?")}
          <p class="quiet">This records a question for a reviewer. It can’t pass automatically.</p>
        </>
      )}
      {v.kind === "citation" && (
        <p class="quiet">Looks for [@{v.source_id || "source"}] or the saved URL in the draft.</p>
      )}
      {v.kind === "slides" && <p class="quiet">Separate slides with three hyphens on a line of their own.</p>}
      {label[v.kind] && f("value", label[v.kind]!)}
      {v.kind !== "judgment" && (
        <Field
          name={"label-" + index}
          label="Label (optional)"
          value={v.label || ""}
          onInput={(x) => change({ ...v, label: x })}
        />
      )}
    </>
  );
}

export function EditProject({
  project,
  collection,
}: {
  project?: Project;
  collection?: { id: string; name: string; documents: string[] };
}) {
  const docs = useResource<{ docs: Meta[] }>("/docs");
  const [form, set] = useState<Brief>(() =>
    project
      ? {
          name: project.name,
          brief: project.brief,
          requirements: project.requirements,
          documents: project.documents,
          sources: project.sources,
          checks: project.checks,
        }
      : { ...empty, name: collection?.name ?? "", documents: collection?.documents ?? [] },
  );
  const [busy, working] = useState(false),
    [error, mistake] = useState(""),
    [search, find] = useState("");
  const [key] = useState(newId);
  const at = project ?? collection,
    path = "/collections" + (at ? "/" + at.id : "");
  const change = (part: Partial<Brief>) => set((prev) => ({ ...prev, ...part }));
  const setSource = (i: number, part: Partial<Source>) => {
    const prev = form.sources[i].id;
    change({
      sources: form.sources.map((s, j) => (i === j ? { ...s, ...part } : s)),
      checks:
        part.id !== undefined && prev
          ? form.checks.map((c) => (c.source_id === prev ? { ...c, source_id: part.id } : c))
          : form.checks,
    });
  };
  const save = async () => {
    if (busy) return;
    working(true);
    mistake("");
    try {
      const updated = project
        ? await api.put<Project>("/projects/" + project.id, { ...form, expected_revision: project.revision }, { key })
        : await api.post<Project>("/projects", { ...form, collection_id: collection?.id }, { key });
      loadColls();
      go("/collections/" + updated.id, true);
    } catch (e) {
      mistake((e as Error).message);
    } finally {
      working(false);
    }
  };
  return (
    <>
      <Heading title={project ? "Edit brief" : collection ? "Add a brief" : "New project"} back={path} label={at?.name || "Collections"} />
      <form
        class="work-form"
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <Field
          label="Project name"
          name="project"
          required
          value={form.name}
          onInput={(name) => change({ name })}
          placeholder="Tidal records"
        />
        <Field
          label="Brief"
          name="brief"
          multi
          rows={4}
          value={form.brief}
          onInput={(brief) => change({ brief })}
          placeholder="Who is this for, and what should the work accomplish?"
        />
        <Field
          label="Requirements"
          name="requirements"
          multi
          value={form.requirements}
          onInput={(requirements) => change({ requirements })}
          placeholder="What must be true of the finished piece?"
        />
        <fieldset class="work-pick">
          <legend>Documents</legend>
          <p class="quiet">A profile needs review access to every selected document to see this project, including its name.</p>
          {!docs.data ? (
            <Loading source={docs} />
          ) : !docs.data.docs.length ? (
            <p>There are no drafts to add yet.</p>
          ) : (
            <>
              {docs.data.docs.length > 8 && (
                <input
                  name="search"
                  type="search"
                  aria-label="Filter documents"
                  value={search}
                  placeholder="Find a document"
                  onInput={(e) => find(e.currentTarget.value)}
                />
              )}
              <div class="doc-pick">
                {docs.data.docs
                  .filter((d) => d.title.toLowerCase().includes(search.trim().toLowerCase()))
                  .map((d) => (
                    <label key={d.id} class="work-check">
                      <input
                        name="document"
                        type="checkbox"
                        checked={form.documents.includes(d.id)}
                        onChange={() =>
                          change({
                            documents: form.documents.includes(d.id)
                              ? form.documents.filter((x) => x !== d.id)
                              : [...form.documents, d.id],
                          })
                        }
                      />
                      {d.title || "Untitled"}
                    </label>
                  ))}
              </div>
            </>
          )}
          {docs.data &&
            form.documents
              .filter((id) => !docs.data!.docs.some((d) => d.id === id))
              .map((id) => (
                <button
                  key={id}
                  class="ln"
                  type="button"
                  onClick={() => change({ documents: form.documents.filter((x) => x !== id) })}
                >
                  Remove unavailable document {id}
                </button>
              ))}
        </fieldset>
        <section class="project-fields">
          <div class="work-row">
            <h2>Sources</h2>
            <button
              type="button"
              class="btn"
              onClick={() => change({ sources: [...form.sources, { id: "", title: "", text: "" }] })}
            >
              Add source
            </button>
          </div>
          <p class="quiet">Save the exact evidence here. Links are references and are never fetched.</p>
          {form.sources.map((s, i) => (
            <div class="work-note flow-fields" key={i}>
              <div class="work-row">
                <b>Source {i + 1}</b>
                <IconButton
                  icon="trash"
                  label={"Remove source " + (i + 1)}
                  onClick={() => change({ sources: form.sources.filter((_, j) => j !== i) })}
                />
              </div>
              <div class="work-columns">
                <Field
                  name={"source-id-" + i}
                  label="Source ID"
                  required
                  placeholder="station"
                  value={s.id}
                  onInput={(id) => setSource(i, { id })}
                />
                <Field
                  name={"source-title-" + i}
                  label="Source title"
                  required
                  value={s.title}
                  onInput={(title) => setSource(i, { title })}
                />
              </div>
              <Field
                name={"url-" + i}
                label="URL (optional)"
                type="url"
                placeholder="https://"
                value={s.url || ""}
                onInput={(url) => setSource(i, { url })}
              />
              <Field
                name={"text-" + i}
                label="Captured text"
                required
                multi
                value={s.text}
                onInput={(text) => setSource(i, { text })}
              />
            </div>
          ))}
        </section>
        <section class="project-fields">
          <div class="work-row">
            <h2>Checks</h2>
            <button
              type="button"
              class="btn"
              onClick={() => change({ checks: [...form.checks, { kind: "contains" }] })}
            >
              Add check
            </button>
          </div>
          <p class="quiet">Test a draft or proposed change against these requirements.</p>
          {form.checks.map((c, i) => (
            <div key={i} class="work-note flow-fields">
              <div class="work-row">
                <b>Check {i + 1}</b>
                <IconButton
                  icon="trash"
                  label={"Remove check " + (i + 1)}
                  onClick={() => change({ checks: form.checks.filter((_, j) => j !== i) })}
                />
              </div>
              <CheckEditor
                index={i}
                v={c}
                sources={form.sources}
                change={(v) => change({ checks: form.checks.map((prev, j) => (i === j ? v : prev)) })}
              />
            </div>
          ))}
        </section>
        {project && (
          <p class="quiet">Saving a new revision makes open work orders tied to the current brief stale.</p>
        )}
        {error && (
          <p role="alert">
            {error}{" "}
            {project && (
              <a href={path} target="_blank" rel="noopener">
                Open current project in another tab
              </a>
            )}
          </p>
        )}
        <div class="work-end">
          <Route cls="btn plain" to={path}>
            Cancel
          </Route>
          <button type="submit" class="btn main" disabled={busy || !form.name.trim()}>
            {project ? "Save revision" : "Create project"}
          </button>
        </div>
      </form>
    </>
  );
}

function criterion(c: Criterion) {
  switch (c.kind) {
    case "quote":
      return "“" + c.value + "” in @" + c.source_id;
    case "citation":
      return "Reference @" + c.source_id;
    case "calculation":
      return c.expression + " = " + c.value;
    case "csv_total":
      return c.path + " · " + c.column + " = " + c.value;
    case "figure":
      return "Build " + c.path;
    case "judgment":
      return c.label;
    default:
      return kinds[c.kind] + " · " + c.value;
  }
}

export const Sources = ({ v }: { v: Project }) =>
  v.sources.length ? (
    <section>
      <h2>Sources</h2>
      {v.sources.map((s) => (
        <details class="work-disclosure" key={s.id}>
          <summary>
            {s.title} <span class="quiet">[@{s.id}]</span>
          </summary>
          {s.url && (
            <a href={s.url} rel="noopener noreferrer" target="_blank">
              {s.url}
            </a>
          )}
          <blockquote class="preserve">{s.text}</blockquote>
        </details>
      ))}
    </section>
  ) : null;

export const Criteria = ({ v }: { v: Project }) => (
  <details class="work-disclosure">
    <summary>{plural(v.checks.length, "check")} in this brief</summary>
    <ul class="criteria" role="list">
      {v.checks.map((c, i) => (
        <li key={i}>
          {criterion(c)}
          {c.kind === "judgment" && <span class="quiet"> · Advisory</span>}
        </li>
      ))}
    </ul>
  </details>
);

export function Reports({
  project: v,
  initial,
  title,
}: {
  project: Project;
  initial: string | null;
  title: (s: string) => string;
}) {
  const base = "/projects/" + v.id;
  const list = useResource<{ reports: Report[] }>(base + "/reports");
  const [doc, select] = useState(v.documents[0] || ""),
    [proposal, propose] = useState(""),
    [busy, working] = useState(false),
    [selected, pick] = useState(initial);
  const feedback = useResource<Feedback>(doc ? "/docs/" + doc + "/feedback" : "");
  const reports = list.data?.reports || [],
    report = selected ? reports.find((x) => x.id === selected) : reports[0];
  async function run() {
    working(true);
    try {
      const r = await api.post<Report>(base + "/checks", { doc_id: doc, proposal_id: proposal }, { key: newId() });
      list.replace({ reports: [r, ...reports] });
      pick(r.id);
    } catch (e) {
      complain(e);
    } finally {
      working(false);
    }
  }
  return (
    <>
      {!!v.documents.length && (
        <div class="check-run">
          <Select
            label="Check document"
            name="doc"
            value={doc}
            onChange={(id) => {
              select(id);
              propose("");
            }}
          >
            {v.documents.map((d) => (
              <option key={d} value={d}>
                {title(d)}
              </option>
            ))}
          </Select>
          <Select label="Check version" name="proposal" value={proposal} onChange={propose}>
            <option value="">Current draft</option>
            {feedback.data?.proposals
              .filter((p) => p.status === "pending")
              .map((p) => (
                <option value={p.id} key={p.id}>
                  {p.summary || "Proposal by " + p.author.name}
                </option>
              ))}
          </Select>
          <button type="button" class="btn main" disabled={busy || !list.data || !doc} onClick={run}>
            {busy ? "Checking…" : "Run checks"}
          </button>
        </div>
      )}
      {!list.data && <Loading source={list} />}
      {report && (
        <div class="work-note report">
          <div class="work-row">
            <h3>
              {title(report.doc_id)} · Version {report.version}
            </h3>
            <State value={report.verdict} />
          </div>
          <p class="quiet">
            Brief {report.project_revision} · {dateOf(report.created_at)} · {report.actor.name}
          </p>
          {report.project_pin !== v.pin && (
            <p>
              This report uses an earlier brief.{" "}
              <Route to={"/collections/" + v.id + "?revision=" + report.project_revision}>See that revision</Route>
            </p>
          )}
          {report.proposal_id && (
            <Route to={"/d/" + report.doc_id + "?feedback=" + report.proposal_id}>
              Review the proposed changes
            </Route>
          )}
          {report.checks.length ? (
            <ul class="check-results" role="list">
              {report.checks.map((c, i) => (
                <li class="work-row" key={i}>
                  <div>
                    <b>{c.label}</b>
                    <p>{c.detail}</p>
                  </div>
                  <span class={"result " + c.status.toLowerCase()}>
                    {c.enforcement === "advisory" ? "Advisory" : c.status === "PASS" ? "Pass" : "Fail"}
                  </span>
                </li>
              ))}
            </ul>
          ) : (
            <p>This brief has no automated checks. Review the result yourself.</p>
          )}
          <p class="quiet">Report {report.id}</p>
        </div>
      )}
      {list.data && selected && !report && <p>This report is unavailable.</p>}
      {reports.length > 1 && (
        <details class="work-disclosure">
          <summary>Check history · {reports.length}</summary>
          <ul class="work-list" role="list">
            {reports.map((r) => (
              <li key={r.id}>
                <button type="button" class="work-row item" onClick={() => pick(r.id)}>
                  <div>
                    {title(r.doc_id)} · Version {r.version}
                    <p>
                      Brief {r.project_revision} · {dateOf(r.created_at)} · {r.proposal_id ? "Proposal" : "Draft"}
                    </p>
                  </div>
                  <State value={r.verdict} />
                </button>
              </li>
            ))}
          </ul>
        </details>
      )}
    </>
  );
}
