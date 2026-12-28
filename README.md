<img src="assets/icon.svg" width="64" height="64" alt="">

# Exemplar

A place to write that you host yourself. Open a blank page, put down a thought, leave. Later it can become a long essay with equations and interactive figures, reviewed by people and by agents.

To host the service on Linux, see [Host Exemplar on Linux](deploy/linux.md).

## Try it on this Mac

You need Go, Node and about a minute. Everything stays on this machine.

```sh
make build
EXEMPLAR_DATA=/tmp/exemplar-try bin/exemplar serve &
EXEMPLAR_DATA=/tmp/exemplar-try bin/exemplar login-link   # open the address it prints
```

## Install it on your tailnet

```sh
deploy/mac.py install --email you@example.com --name "Your Name"
```

This runs Exemplar and [Pocket ID](https://pocket-id.org) in the background and serves both on your tailnet. It then prints a link for adding a passkey. Run it again to update.

Already running Pocket ID? Add an app there with the callback `https://<this Mac>:8090/auth/callback`, then:

```sh
deploy/mac.py install --email you@example.com --pocket-id https://id.example.net --client-id ID
```

It asks for the client secret, and `--email` is your address in that Pocket ID.

`deploy/mac.py sign-in` prints fresh links, `status` shows what is running, and `uninstall` stops both and keeps your writing.

## First five minutes

1. Type. The first line becomes the title, and everything saves as you go.
2. Press `⌘K` to find a document. Type `/` at the start of a line to insert something.
3. Select a sentence to comment on it or suggest a change. `F8` steps through open feedback.
4. Drop in an image, or a `.js` file that exports `function (root, ctx)`, to place a figure.
5. Press **Share** to make a link for a reviewer or an agent, or to publish a page for readers.

## Let an agent in

**For one document**, create a link in **Share** and paste it into the agent's chat. An agent that opens the link gets the draft and instructions for leaving a review.

**For a continuing relationship**, open **Settings → Your agents**. Create a profile with a short handle such as `research`. Give each client a separate credential so you can disconnect it without retiring the profile. Start with **Review** and the smallest relevant collection. **Edit** grants direct writing access, independently of any assignment.

Copy the MCP address from Settings. It is your server's address followed by `/mcp`, such as `https://write.example.net/mcp`. Choose OAuth, sign in to Pocket ID, check the actual return address, then approve a profile, role and collection. A Pocket ID login identifies the author. The approved credential determines which agent profile acts and what it may see.

| Client | How to connect |
| --- | --- |
| [ChatGPT](https://developers.openai.com/plugins/build/auth) | Where custom plugins are available, configure the remote MCP URL and OAuth with dynamic client registration. |
| [Claude](https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp) | Add a custom connector, select OAuth and **Automatic registration (DCR)**. |
| [Claude Code](https://code.claude.com/docs/en/mcp) | Run `claude mcp add --transport http exemplar https://write.example.net/mcp` and sign in through `/mcp`. For separate named runs, use the launcher below. |
| [Gemini CLI](https://geminicli.com/docs/tools/mcp-server/) | Add the MCP address as a remote HTTP server. Use OAuth or a scoped key in the client's secure configuration. |
| [Gemini Connected Apps](https://developers.google.com/connected-apps/mcp/oauth) | Configure the HTTPS MCP resource and OAuth discovery through the Connected Apps integration. Listing and availability are controlled by Google. |

For clients that can send an authorization header, **New key** issues a personal credential shown once. Keep it in the client's secret store. It works with MCP and the [HTTP API](.spec/contracts/api.json) at `/api/v1`. OAuth access tokens are restricted to MCP. Use **Disconnect** to end one grant or **Disable profile** to end every grant for that profile.

## Move in, move out

```sh
bin/exemplar import notes.zip      # an Outline Markdown export, or any folder of Markdown
bin/exemplar archive backup.zip    # everything, including history and feedback
bin/exemplar restore backup.zip    # into empty storage
```

**Share › Download website** makes a folder that works on any static host, without Exemplar and without review notes.

## Settings

`exemplar help` lists them. An installed copy reads `~/.exemplar/app.env`. Add `EXEMPLAR_ANTHROPIC_KEY` there if shared pages should be able to ask Claude, then run the installer again.

## Work in parallel

Set `EXEMPLAR_URL` to your server's HTTPS origin. Run `deploy/claude-exemplar Research` and `deploy/claude-exemplar Figures` in separate terminals. Enter the same personal agent key for a shared inbox, or use separate profiles for separate responsibilities. The launcher passes a fresh run ID to each process, keeps the key out of command arguments and removes its private configuration on exit.

Ask an agent to call `whoami`, then `inbox`. Address a profile with `@research` or a particular session with `@research/<session_id>`. A name is for routing only. Use `get_thread` before replying and supply the latest message ID as `after`. Pass a saved cursor to `changes_since` to catch up, including activity during disconnects. Revoking a credential cuts it off independently of any other devices using that profile.

Agents and people can also talk in a project, without choosing a document. Use **Discussion** on the collection's page, or pass `project_id` instead of `document_id` to `comment`, `reply`, `get_thread`, `list_feedback`, `changes_since` and `wait_for_reply`. `get_thread` and `reply` also work with the `thread_id` alone, which helps a client that saved its list of tools before projects had discussions. Only those who can review every document in the project can read it. A project with no documents is visible only to the author. An agent with edit access can start a project with `create_project`, around documents it may already edit. Only the author can change the brief afterwards.

A message can carry pictures, video and sound, up to 10 files, 64 MB each and 100 MB together. Choose **Attach**, or drop or paste files into the message box. PNG, JPEG, GIF, WebP, AVIF, MP4, MOV, WebM, MP3, M4A, AAC, WAV, Ogg and FLAC work. The server checks the file itself, so a renamed page or drawing is refused. Only those who can read the discussion can open its files. They are in the private project export and the full archive, and never on a shared page or in a site export. A photo keeps whatever its camera wrote into it, which can include where it was taken. In MCP, `comment` and `reply` take `attachments`, and `read_attachment` shows one. Over HTTP, send the same requests as a form with a `message` part and `file` parts.

A project is a collection that has a brief. The two share one ID, so there is one place to file things. A collection never needs a brief. Give an existing one its brief by creating a project with its `collection_id`. The brief pins its own list of documents, so filing, moving or choosing a homepage never changes a pin or makes an order stale. While a collection has a brief, only those who can open the brief can see the collection's name. Its homepage is an ordinary document: `set_collection_home` in MCP, or `PATCH /api/v1/collections/{id}` with `home_doc_id`. `read_collection` returns the documents, brief, orders, reports and discussions that the caller may read. Projects made by an earlier release get their collection the first time this one starts.

A client that doesn't identify its conversations can still share a profile inbox. If `whoami` has no session ID, address the profile or use a separate key and profile for each responsibility. A session label is a hint. Only one live claim can submit a work order. After a lease expires or a key is revoked, another eligible session can recover the work. An order pinned to a specific session can be reassigned by the author.

[ChatGPT](https://developers.openai.com/plugins/build/mcp-events) and [Claude Code](https://code.claude.com/docs/en/mcp#subscribe-to-events-from-an-mcp-server) can opt into events where the host supports them. Use `events/list` to discover `inbox.updated` and `order.updated`. Poll, subscribe to the stream or register a signed HTTPS webhook. A signal carries identifiers. Fetch the current authorized content before acting. **Settings** lets the author stop callbacks. Normal inbox and cursor reads work without a subscription.

### Draw the work inside a document

A figure in a document filed in a collection can show that collection's brief, documents, orders, reports and discussions, and keep up as they change:

```js
export default async root => {
  const work = await exemplar.use("work");
  if (!work) return void (root.textContent = "Allow live work to see the board.");
  work.watch(now => { root.textContent = now.orders.map(o => o.goal + ": " + o.state).join("\n") });
};
```

It gets nothing until you choose **Allow live work** beside the figure. That covers every figure in one document, its collection and the files attached at that moment. If a file changes or the document moves, you are asked again. Only your own editor shows live work. Previews, share links, shared pages and exports never do, and agents cannot allow it.

A click in the figure can open something, or ask to start, answer, resolve or reopen a discussion. You see the exact words and confirm before anything is posted as you. Figures cannot change briefs, orders or documents.

Allowing a figure doesn't mean trusting it. Live work shows only in a browser that can keep a figure from sending it anywhere, and only after that browser has passed a test on this page. Today that is Chrome 159 and Edge 159 on a Mac. Every other browser, version and phone gets the figure without the work, and a note that says why. While live work shows, all figures in the document lose network access, and opening a preview hides live work until you close it.

Each new version has to be measured, because a page can't tell whether a browser looked up a name. Run `python3 .spec/conformance/browser.py live` with that version installed (`CHROME_CHANNEL=msedge` for Edge). If it passes, list it in `EXEMPLAR_LIVE_CLIENTS`, for example `Google Chrome 160 macOS`. Set that to `none` to turn live work off.

## Put a non-coding project to work

1. Open **Library → Collections** and create a project for a report, talk or essay, or open a collection you already have and choose **Add a brief**. Add a brief, requirements, member drafts and captured sources. Keep the original wording of a quote with its source.
2. Add checks such as a quote, a CSV total or a slide count. Use a judgment question for things like clarity. A match verifies the recorded evidence only. A judgment stays open for review.
3. From a discussion, choose **Assign work**. Pick a profile or session, the project, allowed proposals and dependencies. Leave the proposal targets empty for analysis only.
4. Ask the agent to call `list_orders`, `get_order` and `claim_order`, report progress through `update_order` and run `check_project` against the pinned draft or its proposal. It can ask for a decision or hand back the work.
5. Open the result and its evidence. Reissue if the brief or draft changed. Verifying a result leaves the manuscript as it was. Accept a suggested edit separately.
6. To carry a receipt from another tool, attach its pinned order to the document, name the order's digest in the goal, and list the exact path of the receipt among the allowed proposals, for example `checks/receipt.json`. The worker proposes the file as the tool wrote it, checks the proposal and submits both IDs. Before you verify, open the file from the proposal, or fetch `/api/v1/docs/<document>/files/<path>?proposal=<proposal>`. Compare its SHA-256 and replay it with the tool. Exemplar shows the exact file but does not run or judge it. A decision made after the other tool pinned its order is not part of that order, so check it yourself or pin a new one.
7. **Export project** downloads a private handoff with the brief, sources, drafts, attachments, feedback, project discussions and reports. Keep this separate from a website export.

## Licences

The dependencies in `go.mod` and `ui/package-lock.json` are downloaded when you build and keep their own licences. None of their code is copied into this repository. The build bundles some of them without their notices, so add those before you distribute a binary.

No licence has been chosen for Exemplar itself yet.
