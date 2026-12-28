# Host Exemplar on Linux

Building or testing never deploys anything. These steps use example names: replace `write.example.net` and `/srv/exemplar` with your own.

## Build

On a clean checkout with Git, Make, Python 3.12+, Go and Node, choose an unused directory:

```sh
deploy/package-linux .work/package
```

Copy the two files to the server and compare `sha256sum exemplar` with `manifest.json`.

## Configure

Register an app in [Pocket ID](https://pocket-id.org), or another OpenID Connect provider, with the callback `https://write.example.net/auth/callback`. Then write `/srv/exemplar/app.env`, readable by root only:

```text
EXEMPLAR_URL=https://write.example.net
EXEMPLAR_ADDR=0.0.0.0:8090
EXEMPLAR_DATA=/data
EXEMPLAR_OIDC_ISSUER=https://id.example.net
EXEMPLAR_OIDC_CLIENT_ID=your-client-id
EXEMPLAR_OIDC_CLIENT_SECRET=your-client-secret
EXEMPLAR_OWNER_EMAIL=you@example.com
```

Keep this file and your backups out of the image and out of version control. `exemplar help` lists every setting.

## Run

Put a copy of the host's CA bundle beside the executable and build an image there:

```dockerfile
FROM scratch
COPY ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY exemplar /exemplar
USER 65532:65532
ENTRYPOINT ["/exemplar"]
CMD ["serve"]
```

The data directory belongs to that user. Publish the port only where your HTTPS proxy can reach it, here on the same machine:

```sh
docker run -d --name exemplar --restart unless-stopped \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  --tmpfs /tmp:rw,noexec,nosuid,nodev --env-file /srv/exemplar/app.env \
  -v /srv/exemplar/data:/data:rw -p 127.0.0.1:8090:8090 "$IMAGE"
```

Point the proxy for `https://write.example.net` at `http://127.0.0.1:8090`.

## Check

```sh
SUT_URL=https://write.example.net PUBLIC_URL=https://write.example.net ISSUER_URL=https://id.example.net \
  EXPECTED_REVISION=$(git rev-parse HEAD) python3 .spec/conformance/hosted.py
```

It signs in to nothing and creates nothing.

## Update and recover

Before an update, stop the service and copy its data and settings. Try the new version on a copy first. Keep the old image. To go back, stop the new version, keep its data aside, restore the copy and start the old image. Carry over anything written in between by hand.

`exemplar archive backup.zip` saves everything, history and feedback included. Protect it like the originals. `exemplar restore backup.zip` needs an empty data directory. Restored pages start private, and keys, sessions and connectors are not restored.
