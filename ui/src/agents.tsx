import { useEffect, useState } from "preact/hooks";
import { api, ago, complain, copy, newId, say, use, type Role } from "./lib";
import { colls, loadColls } from "./library";
import { CopyField, Dialog, IconButton } from "./ui";

export type Run = { id: string; name: string; active: boolean; last_seen: string };
export type Agent = { id: string; name: string; handle: string; disabled: boolean; sessions: Run[] };
export type Credential = {
  id: string;
  agent_id: string;
  name: string;
  role: Role;
  created_at: string;
  revoked_at: string | null;
  expires_at: string | null;
  token?: string;
  collection_id: string | null;
  last_used_at?: string | null;
};
type Subscription = {
  id: string;
  agent_id: string;
  token_id: string;
  name: string;
  destination: string;
  expires_at: string;
  failures: number;
};
export const agents = () => api.get<{ agents: Agent[] }>("/agents").then((x) => x.agents);
type DialogState =
  | { kind: "profile" | "key" | "disable"; agent?: Agent }
  | { kind: "revoke"; key: Credential }
  | { kind: "stop"; hook: Subscription }
  | { kind: "issued"; key: Credential };
const access: Record<Role, string> = { view: "Read", comment: "Review", edit: "Edit", owner: "Author" };
export const validKey = (t: Credential) =>
  !t.revoked_at && !(t.expires_at && +new Date(t.expires_at) <= Date.now());

export function Agents() {
  const [data, set] = useState<{
    profiles: Agent[];
    keys: Credential[];
    url: string;
    hooks: Subscription[];
  } | null>(null);
  const [dlg, open] = useState<DialogState | null>(null),
    collections = use(colls);
  const reload = async () => {
    try {
      const [profiles, grants, events] = await Promise.all([
        agents(),
        api.get<{ tokens: Credential[]; mcp_url: string }>("/tokens"),
        api.get<{ subscriptions: Subscription[] }>("/subscriptions"),
      ]);
      set({ profiles, keys: grants.tokens.filter(validKey), url: grants.mcp_url, hooks: events.subscriptions });
    } catch (e) {
      complain(e);
    }
  };
  useEffect(() => {
    reload();
    loadColls();
    const timer = setInterval(() => {
      if (!document.hidden) reload();
    }, 30000);
    return () => clearInterval(timer);
  }, []);
  const close = () => open(null);
  const remove = async (path: string) => {
    try {
      await api.del(path);
      close();
      await reload();
    } catch (e) {
      complain(e);
    }
  };
  return (
    <section class="agent-settings">
      <div class="agent-head">
        <h2>Your agents</h2>
        <button type="button" class="btn" onClick={() => open({ kind: "profile" })}>
          New profile
        </button>
      </div>
      <p class="lead">
        Use this MCP address in ChatGPT, Claude, Claude Code or Gemini. Sign in with Pocket ID and choose the
        profile and documents to share.
      </p>
      {data && <CopyField value={data.url} label="MCP address" />}
      <details class="agent-help">
        <summary>Connecting several sessions</summary>
        <p>
          Give each agent a profile. Its inbox follows it across chats. A key connects one client to that profile.
          For a single document, use Share in the editor.
        </p>
        <p>
          For Claude Code, add the server with OAuth or use the Exemplar launcher for a named session. You can copy
          a session address below. Mentions never change access.
        </p>
        {data && (
          <CopyField value={"claude mcp add --transport http exemplar " + data.url} label="Claude Code command" />
        )}
      </details>
      {data?.profiles.length === 0 && (
        <p class="fine">No profiles yet. Create one here or when connecting an app.</p>
      )}
      {data?.profiles.map((a) => {
        const keys = data.keys.filter((t) => t.agent_id === a.id),
          sessions = a.sessions.filter((s) => s.active);
        const hooks = data.hooks.filter((h) => h.agent_id === a.id);
        return (
          <div class="agent-block" key={a.id}>
            <div class="agent-head">
              <div>
                <b>{a.name}</b>{" "}
                <button
                  type="button"
                  title="Copy mention"
                  onClick={() => copy("@" + a.handle).then(() => say("Mention copied."))}
                  class="address"
                >
                  @{a.handle}
                </button>
              </div>
              {a.disabled ? (
                <span class="quiet">Disabled</span>
              ) : (
                <div class="actions-row">
                  <button type="button" class="btn plain" onClick={() => open({ kind: "profile", agent: a })}>
                    Rename
                  </button>
                  <button type="button" class="btn" onClick={() => open({ kind: "key", agent: a })}>
                    New key
                  </button>
                </div>
              )}
            </div>
            {!a.disabled && (
              <>
                {sessions.length > 0 && (
                  <div class="agent-sessions">
                    <p>Active sessions</p>
                    {sessions.map((r) => (
                      <div class="agent-head" key={r.id}>
                        <div>
                          <b>{r.name}</b> <span class="quiet">{ago(r.last_seen)}</span>
                          <div class="address">
                            @{a.handle}/{r.id}
                          </div>
                        </div>
                        <IconButton
                          icon="copy"
                          label={"Copy address for " + r.name}
                          onClick={() =>
                            copy("@" + a.handle + "/" + r.id).then(() => say("Session address copied."))
                          }
                        />
                      </div>
                    ))}
                  </div>
                )}
                {keys.length ? (
                  <ul class="links" role="list">
                    {keys.map((k) => (
                      <li key={k.id}>
                        <div>
                          <b>{k.name}</b>
                          <small>
                            {access[k.role]} ·{" "}
                            {k.collection_id
                              ? collections.find((c) => c.id === k.collection_id)?.name || "One collection"
                              : "All documents"}
                            {k.expires_at
                              ? " · Expires " + new Date(k.expires_at).toLocaleDateString()
                              : " · No expiry"}
                            {k.last_used_at ? " · Used " + ago(k.last_used_at) : ""}
                          </small>
                        </div>
                        <button
                          type="button"
                          class="btn plain bad"
                          onClick={() => open({ kind: "revoke", key: k })}
                        >
                          Disconnect
                        </button>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p class="fine">No active keys.</p>
                )}
                {hooks.map((h) => (
                  <div class="agent-head" key={h.id}>
                    <div>
                      <b>{h.destination}</b>
                      <p class="fine">
                        {h.name} · {h.failures ? "Retrying delivery" : "Active"} · Expires{" "}
                        {new Date(h.expires_at).toLocaleString()}
                      </p>
                    </div>
                    <button type="button" class="btn plain" onClick={() => open({ kind: "stop", hook: h })}>
                      Stop callbacks
                    </button>
                  </div>
                ))}
                <button type="button" class="quiet" onClick={() => open({ kind: "disable", agent: a })}>
                  Disable profile
                </button>
              </>
            )}
          </div>
        );
      })}
      {dlg?.kind === "profile" && (
        <ProfileForm
          agent={dlg.agent}
          done={() => {
            close();
            reload();
          }}
          close={close}
        />
      )}
      {dlg?.kind === "key" && dlg.agent && (
        <KeyForm
          agent={dlg.agent}
          done={(key) => {
            open({ kind: "issued", key });
            reload();
          }}
          close={close}
        />
      )}
      {dlg?.kind === "issued" && (
        <Dialog title="Save this key" onClose={close} class="small">
          <div class="pane flow-fields">
            <p>Copy the key into your client’s secure credential store. It will only be shown once.</p>
            <CopyField value={dlg.key.token!} label="Key" secret />
            <div class="acts end">
              <button type="button" class="btn main" onClick={close}>
                Done
              </button>
            </div>
          </div>
        </Dialog>
      )}
      {dlg?.kind === "revoke" && (
        <Confirmation
          title="Disconnect this client?"
          text={"“" + dlg.key.name + "” will immediately lose access. Other keys stay connected."}
          action="Revoke key"
          close={close}
          run={() => remove("/tokens/" + dlg.key.id)}
        />
      )}
      {dlg?.kind === "disable" && dlg.agent && (
        <Confirmation
          title={"Disable @" + dlg.agent.handle + "?"}
          text="All keys, sessions and callbacks for this profile will stop. The handle stays reserved. This cannot be undone."
          action="Disable profile"
          close={close}
          run={() => remove("/agents/" + dlg.agent!.id)}
        />
      )}
      {dlg?.kind === "stop" && (
        <Confirmation
          title="Stop this subscription?"
          text={"Exemplar will stop sending events to " + dlg.hook.destination + "."}
          action="Stop subscription"
          close={close}
          run={() => remove("/subscriptions/" + dlg.hook.id)}
        />
      )}
    </section>
  );
}

function Confirmation({
  title,
  text,
  action,
  close,
  run,
}: {
  title: string;
  text: string;
  action: string;
  close: () => void;
  run: () => void;
}) {
  return (
    <Dialog title={title} onClose={close} class="small">
      <div class="pane flow-fields">
        <p>{text}</p>
        <div class="acts end">
          <button type="button" class="btn plain" onClick={close}>
            Cancel
          </button>
          <button type="button" class="btn main bad" onClick={run}>
            {action}
          </button>
        </div>
      </div>
    </Dialog>
  );
}
function ProfileForm({ agent, done, close }: { agent?: Agent; done: () => void; close: () => void }) {
  const [name, setName] = useState(agent?.name || ""),
    [handle, setHandle] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <Dialog title={agent ? "Rename @" + agent.handle : "New profile"} onClose={close} class="small">
      <form
        class="pane flow-fields"
        onSubmit={async (e) => {
          e.preventDefault();
          if (busy) return;
          setBusy(true);
          try {
            if (agent) await api.patch("/agents/" + agent.id, { name });
            else await api.post("/agents", { name, handle: handle.replace(/^@/, "") });
            done();
          } catch (x) {
            complain(x);
          } finally {
            setBusy(false);
          }
        }}
      >
        <label>
          Display name
          <input
            name="name"
            required
            autofocus
            value={name}
            maxLength={100}
            placeholder="Research assistant"
            onInput={(e) => setName(e.currentTarget.value)}
          />
        </label>
        {!agent && (
          <>
            <label>
              Handle
              <input
                name="handle"
                required
                placeholder="research"
                maxLength={40}
                autoCapitalize="none"
                value={handle}
                onInput={(e) => setHandle(e.currentTarget.value)}
              />
            </label>
            <p class="fine">
              Mention @{handle.replace(/^@/, "") || "research"} anywhere in feedback. Handles are permanent.
            </p>
          </>
        )}
        <div class="acts end">
          <button type="button" class="btn plain" onClick={close}>
            Cancel
          </button>
          <button type="submit" class="btn main" disabled={busy || !name.trim() || (!agent && !handle.trim())}>
            {agent ? "Save name" : "Create profile"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function KeyForm({ agent, done, close }: { agent: Agent; done: (key: Credential) => void; close: () => void }) {
  const [busy, setBusy] = useState(false),
    collections = use(colls),
    [nonce] = useState(newId);
  return (
    <Dialog title={"Key for @" + agent.handle} onClose={close} class="small">
      <form
        class="pane flow-fields"
        onSubmit={async (e) => {
          e.preventDefault();
          if (busy) return;
          const f = new FormData(e.currentTarget);
          setBusy(true);
          try {
            done(
              await api.post<Credential>(
                "/tokens",
                {
                  agent_id: agent.id,
                  name: f.get("name"),
                  role: f.get("permission"),
                  collection_id: f.get("collection") || null,
                  expires_in: Number(f.get("expiry")) || undefined,
                },
                { key: nonce },
              ),
            );
          } catch (x) {
            complain(x);
          } finally {
            setBusy(false);
          }
        }}
      >
        <label>
          Key name
          <input name="name" required autofocus placeholder="Work laptop" maxLength={80} />
        </label>
        <label>
          Permission
          <select name="permission" aria-label="Permission">
            <option value="view">Read</option>
            <option value="comment" selected>
              Review and propose
            </option>
            <option value="edit">Edit directly</option>
          </select>
        </label>
        <label>
          Documents
          <select name="collection" aria-label="Documents">
            <option value="">All documents</option>
            {collections.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          Expiry
          <select name="expiry" aria-label="Expiry">
            <option value="86400">One day</option>
            <option value="604800">One week</option>
            <option selected value="2592000">
              30 days
            </option>
            <option value="7776000">90 days</option>
            <option value="0">No expiry</option>
          </select>
        </label>
        <div class="acts end">
          <button type="button" class="btn plain" onClick={close}>
            Cancel
          </button>
          <button type="submit" class="btn main" disabled={busy}>
            Create key
          </button>
        </div>
      </form>
    </Dialog>
  );
}
