# Hosting on Linux

Every release is made by hand. Automatic release is off. Hosting the service does not publish any document.

## Self-hosting package

From the root of a clean committed source tree, run `deploy/package-linux OUTPUT`. OUTPUT is one new directory under an existing directory. The only other invocation is `deploy/package-linux --help`. The build includes the editor, offline libraries and server for Linux x86-64 without a dynamic loader. Set the reported version to the full Git revision. The package has exactly two regular files, executable `exemplar` and `manifest.json`. Manifest schema and process outcomes are in [package.json](package.json). A failure must preserve existing paths, leave no partial package at OUTPUT and never echo configuration values. Neither packaging nor checking a candidate may update a service, account, DNS or proxy.

## Acceptance and recovery

- Use a verified revision. Confirm the package digest at the destination. Run as a user without privileges, with private persistent storage, no added capabilities and a read-only root. Bind the host port to a private address and put an HTTPS proxy in front.
- Restore an archive only into empty storage. All restored pages start private. Access keys, cookies, share links and connector secrets are never carried over.
- Public acceptance requires working DNS and TLS, the exact revision, a working app shell and assets, no anonymous access to private data, the correct sign-in redirect with S256, and canonical MCP discovery and access challenges. Interactive sign-in with a passkey is separate evidence.
- Take a snapshot with the service stopped before replacing it. Never open an upgraded database with an older binary unless that pair was tested on a copy. Preserve every copy of new writing.
