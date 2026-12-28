# Observable behaviour (required)

## Document
- A document is one Markdown text plus attached files. Every change, to text or files, gets the next version number. Versions are never reused or deleted.
- The title is front matter `title`, else the first heading, else the first non-empty line. An empty document is "Untitled".
- Restoring version N writes a new version whose content equals N.

## Collaboration
- `updates` are CodeMirror change sets: a list of `n` (keep n), `[n]` (delete n) or `[n, "line", …]` (replace n). Lengths are UTF-16 units.
- A push must name the current version. Otherwise 409 `version_conflict` and nothing is written.
- A push repeated with the same client_id and changes after a lost response must be recoverable by pulling: updates carry `client_id`.
- Positions never split a character. A change that would leave half of one is refused with 400 `bad_changes`; one that replaces half of a pair with the matching half of another is stored as a whole character.

## Anchors
- Anchors follow edits. `attached`: same words. `edited`: same place, different words. `moved`: the passage was cut and re-inserted and has exactly one candidate among text inserted in the version that cut it or later. `ambiguous`: it may be at one or more places and nothing settles which. `detached`: gone. A passage can be cut and re-inserted any number of times.
- Text that already existed elsewhere is never a candidate, even once the passage is cut or someone edits near it. `quote` always holds the original words. `current` holds the words at `from`–`to`, and for a passage that is gone, the last words it had.
- Feedback never changes hands between look-alikes. When a whole-file write, merge or restore reorders passages that share a sentence, each piece of feedback stays with its own surroundings, or says `ambiguous` or `detached`.
- Surroundings are the rest of the line, then what names it (the heading, parent line or question above), then the lines touching it without a blank between, then the neighbouring lines. Neighbours that point to different places settle nothing. Adding or removing a look-alike elsewhere leaves the others' feedback in place when their surroundings still tell them apart. This covers repeated headings, list items, table rows and code lines alike. A later rewrite is judged against the version just before it, not the one the feedback was made in.
- When a look-alike was cut as well, words pasted later belong to whichever passage their surroundings match better. If neither matches better they are not claimed.

## Feedback beside the text
- On a wide window each open comment sits level with the words it is about. That holds when the document first opens, and when the author goes to another page of the app and comes back.
- Opening, leaving and returning to a document with feedback raises no script error.

## Room to scroll
- The Library, panels, dialogs, menus and pages are exactly as wide as the room they have, whatever the titles, names, searches and nesting in them, on a phone, a tablet and a computer, turned either way, and with a keyboard taking part of the screen. They do not slide sideways.
- Wide code and tables, and the row of tabs on a narrow screen, slide within themselves.
- Nothing is cut off to achieve this. Every row's controls stay whole and in reach, a list scrolls down to its last row, and it ends there.
- A control's hint takes no room until it is shown. When shown it is whole, and what is around it neither grows nor moves.
- The name beside another person's cursor stays within the words' own width, wherever in a line the cursor is.

## Symbols in the interface
- The app's own words, labels, hints and tooltips hold no character that a browser may draw as an emoji, unless it is followed by U+FE0E, which asks for plain text. In key hints the choice is a character with no emoji form at all.
- On Apple devices key hints read ⌘ ⌥ ⇧ ↑ ↓ and, for Return, ⏎ (U+23CE). Elsewhere the keys are spelled out, as in Ctrl+Enter.
- Documents, comments, names and imported or quoted material keep every emoji they were written with.
- Command-Return and Ctrl-Return send from any message box, Return alone starts a new line, and in the editor the same keys open the preview.

## Proposals
- `clean` can be accepted. `stale` means the target words changed, including the words an insertion was placed after. `conflict` means the target is gone or ambiguous, or a target file changed.
- An edit names its target with `quote`, with `from` and `to`, or with `insert_after`. An edit with no target adds its text at the end. A `prefix`, `suffix` or `occurrence` without a `quote` is refused with 422, for comments as well.
- `overlaps` lists other pending proposals touching the same words or files.
- A proposal's text and files apply in one version or not at all.
- Whoever may review the document can read each file a proposal adds or changes, byte for byte, before and after it is decided: over HTTP with `files.get` and `proposal`, over MCP with `read_file` and `proposal_id`, and on the page by opening the file's name on the proposal. The proposal lists each such file's SHA-256, and the page shows it beside the words. A file the proposal removes answers 404, as does a proposal of another document. A view-only link cannot read a proposed file. On the page the file is shown as plain text and never runs, and a file that is not text can be downloaded.
- Repeating the same decision returns the first result with `replayed: true`.

## Access
- Roles: view < comment < edit < owner. A link reaches exactly one document; any other document answers 404.
- Revocation and expiry apply to the next request and end open event streams, including MCP streams. A preview address stops working as soon as the access that made it no longer reaches the document.
- View access reads the draft, its history and files. It never receives feedback, how much there is, or the names and words of reviewers, wherever they are recorded. In history everyone except the author is "A collaborator", with no id, link label or note. Reviewers' cursors send it nothing.
- "Ends" covers every way access can end: a link or token revoked or expired, a session signed out, a document moved out of a token's collection or trashed, a collection deleted, a page's audience narrowed. Nothing written afterwards is delivered, on event streams or MCP streams.
- A repeated request is checked for access before its first answer is replayed.
- A parent outside a token's collection is shown as `null`. A document id chosen by a client that is already taken answers 404.
- An MCP session belongs to the access that opened it. Anyone else naming it gets 404.
- Unknown fields in a request body are refused with 400, and so is JSON text holding half a character, outside the change sets of a push, or bytes that are not UTF-8.
- A token limited to a collection cannot name, find or attach to anything outside it; the answer is the same as for something that does not exist.
- Every refusal under `/api/` has the Error shape, including unknown addresses and methods.
- Opening `/s/<token>` without a browser Accept header returns Markdown instructions and the current draft.

## Figures
- An equation is typeset in the editor whenever the caret is elsewhere, also when the typesetter arrives after the document.
- An image whose target is .js .mjs .ts .jsx .tsx .html .glb .gltf .stl is interactive. Module contract: `export default function (root, ctx)`.
- `three`, `d3`, `@observablehq/plot`, `mermaid`, `leaflet`, `plotly`, `chart.js`, `mathjs` and `model-viewer` resolve without the network.
- A figure that fails to build shows its error in place; the rest of the page still works.
- Figure code runs in an opaque origin and cannot read the author's session.
- An `<iframe>` to another site over https is drawn by the window outside the sandbox, at the place the page leaves for it, and keeps its own origin. One that points at the service itself is never drawn. An export keeps the plain `<iframe>`.

## Folded sections
- `<details>` holds Markdown when a blank line follows its `<summary>`, or its own opening tag when it has no summary. Everything a draft can hold works there, including formulas, figures, tables, code, callouts, footnotes and further folded sections, up to the matching `</details>`. One shown inside code is not a match.
- Without that blank line, and in every other raw HTML element, the contents stay HTML exactly as written. The summary itself is always HTML.
- What follows `</details>` is unaffected by it. A folded section that never closes stays ordinary text and HTML, and loses nothing.
- A figure inside a folded section draws at its full width when the section is opened.
- The editor typesets formulas in a folded section as it does elsewhere. A published piece and a site export match the preview. The Markdown export keeps the section as written.

## Files
- A path cannot be both a file and a folder, and cannot start with `_x/`. Such a change is refused with 400.

## Shared pages
- `/p/<slug>` shows only the rendered piece and the files it uses. An attached file is used when the draft, or a file already used, mentions its path, its name or its folder. Other files answer 404 and are not listed. A site export carries the same set. Capabilities a page did not declare resolve to null. A declaration that is not `true`, `false` or a complete setting is refused with 400.
- `window.exemplar.use(name)` offers db, room, user, assets, downloads, connectors (alias mcp), sample, comments. `window.claude.use` is the same function. It also offers work, only as described under live views in coordination.md.

## Export
- The site export opens from any folder on any static host. It contains no comments, proposals, names of reviewers, links or tokens.
- HTML comments in the draft are notes to the author. They are left out, including from titles, descriptions, link and image titles and heading addresses, of shared pages and site exports, and kept in the Markdown export and archive.

## Import
- An import never drops a document silently: two entries with the same name are refused, and text that had to be repaired is listed in `warnings`. A zip that unpacks to more than 1 GB is refused with 413.
- `import` ignores `Idempotency-Key`, because the same zip imported again changes nothing.

## Installing on a Mac
- One command installs or updates Exemplar and Pocket ID, for one user, without administrator rights. Running it again keeps all data, secrets and accounts.
- Both listen on loopback only. The tailnet reaches them through `tailscale serve`; nothing is made public, and ports already served for something else are left alone and reported.
- The author's Pocket ID account exists before the tailnet can reach Pocket ID, so nobody else can claim it. The setup key is gone once setup ends.
- With `--pocket-id URL` it uses a Pocket ID that already runs elsewhere: it installs none, stops one it installed earlier, and stops serving that one's port. The client secret is read from the environment or a hidden prompt, never from an argument. The new address and client are tried before anything changes, and a refusal changes nothing. Later runs keep the choice.
- Secrets live in files only that user can read. They are never printed, except one-time sign-in links.
- Downloads are pinned by SHA-256.
- Both start again after a crash or login.
