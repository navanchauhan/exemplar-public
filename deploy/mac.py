#!/usr/bin/env python3
"""Runs Exemplar and Pocket ID on this Mac, reachable from your tailnet.

  deploy/mac.py install --email you@example.com --name "Your Name"
  deploy/mac.py sign-in       print one-time links that sign a browser in
  deploy/mac.py status
  deploy/mac.py uninstall     stop both; your writing stays in the data folder

Run install again to update. To use a Pocket ID you already run, add this app there with the callback
https://<this Mac>:8090/auth/callback, then install with --pocket-id https://id.example.net --client-id ID.
It asks for the client secret, or reads EXEMPLAR_OIDC_CLIENT_SECRET. Add --local to try it on this Mac without Tailscale.
"""
import argparse, base64, getpass, hashlib, json, os, pathlib, plistlib, secrets, shlex, shutil, socket, subprocess, sys, tempfile, time, urllib.error, urllib.parse, urllib.request

POCKET_ID = ("https://github.com/pocket-id/pocket-id/releases/download/v3.4.0/pocket-id_darwin_arm64",
             "beb6ef538d96b70342511bed6cc949cf8a4d75217f2f386fed585e8572af042d")
REPO = pathlib.Path(__file__).resolve().parent.parent


def die(m):
    sys.exit("mac.py: " + m)


def run(*cmd, **k):
    r = subprocess.run([str(c) for c in cmd], capture_output=True, text=True, **k)
    if r.returncode:
        die(f"{pathlib.Path(str(cmd[0])).name} failed: {(r.stderr or r.stdout).strip()[-600:]}")
    return r.stdout


def call(method, url, body=None, key=None):
    h = {"Content-Type": "application/json"}
    if key:
        h["X-API-Key"] = key
    q = urllib.request.Request(url, None if body is None else json.dumps(body).encode(), h, method=method)
    try:
        with urllib.request.urlopen(q, timeout=10) as r:
            return json.loads(r.read() or b"null")
    except urllib.error.HTTPError as e:
        die(f"Pocket ID refused {method} {url.split('/api/')[-1]}: {e.code} {e.read()[:300].decode(errors='replace')}")


def wait(url, log):
    for _ in range(100):
        try:
            urllib.request.urlopen(url, timeout=2).read()
            return
        except OSError:
            time.sleep(.2)
    die(f"{url} did not answer. See {log}")


class Site:
    def __init__(self, a):
        self.a, self.home = a, pathlib.Path(a.home).expanduser().resolve()
        self.port, self.idp = a.port, a.port + 1
        self.labels = {"app": a.label, "id": a.label + "-id"}
        self.log = {k: self.home / "logs" / (k + ".log") for k in self.labels}
        self.apphost = f"http://127.0.0.1:{self.port}"
        self.idhost = f"http://127.0.0.1:{self.idp}"

    def env(self, name):
        p = self.home / (name + ".env")
        if not p.exists():
            return {}
        return dict(x.split("=", 1) for x in shlex.split(p.read_text(), comments=True))

    def save(self, name, values):
        p = self.home / (name + ".env")
        fd, tmp = tempfile.mkstemp(dir=self.home)
        with os.fdopen(fd, "w") as f:
            f.writelines(f"{k}={shlex.quote(str(v))}\n" for k, v in values.items())
        os.replace(tmp, p)

    def agent(self, k):
        return pathlib.Path.home() / "Library/LaunchAgents" / (self.labels[k] + ".plist")

    def stop(self, k):
        t = f"gui/{os.getuid()}/{self.labels[k]}"
        subprocess.run(["launchctl", "bootout", t], capture_output=True)
        for _ in range(100):
            if subprocess.run(["launchctl", "print", t], capture_output=True).returncode:
                return
            time.sleep(.1)
        die(f"{self.labels[k]} did not stop")

    def start(self, k):
        self.stop(k)
        cmd = {"app": "exemplar serve", "id": "pocket-id"}[k]
        sh = f'set -a; . "$0/{k}.env"; set +a; cd "$0/{k}" && exec "$0/bin/"{cmd}'
        p = self.agent(k)
        p.parent.mkdir(exist_ok=True)
        p.write_bytes(plistlib.dumps({
            "Label": self.labels[k], "ProgramArguments": ["/bin/sh", "-c", sh, str(self.home)],
            "RunAtLoad": True, "KeepAlive": True, "ThrottleInterval": 5, "ProcessType": "Interactive", "Umask": 0o077,
            "StandardOutPath": str(self.log[k]), "StandardErrorPath": str(self.log[k])}))
        run("launchctl", "bootstrap", f"gui/{os.getuid()}", p)
        wait(self.apphost + "/healthz" if k == "app" else self.idhost + "/healthz", self.log[k])

    def own(self):
        """Whether the Pocket ID in use is the one this script installed."""
        e = self.env("app")
        return bool(e) and e.get("EXEMPLAR_OIDC_ISSUER") == self.env("id").get("APP_URL")

    def drop(self, k):
        self.stop(k)
        if self.agent(k).exists():
            self.agent(k).unlink()

    def free(self, port):
        with socket.socket() as s:
            if s.connect_ex(("127.0.0.1", port)) == 0:
                die(f"port {port} is already in use. Choose another with --port.")


def existing(url, cid, secret):
    """Checks that a Pocket ID running elsewhere answers and knows this client. Returns its exact address."""
    url = url.rstrip("/")
    try:
        with urllib.request.urlopen(url + "/.well-known/openid-configuration", timeout=10) as r:
            d = json.loads(r.read())
        issuer, token = d["issuer"], d["token_endpoint"]
    except (OSError, ValueError, KeyError) as e:
        die(f"{url} does not answer like Pocket ID ({e}). Nothing was changed.")
    if issuer.rstrip("/") != url or not token.startswith("https://"):
        die(f"{url} calls itself {issuer}. Use that address, over https. Nothing was changed.")
    basic = base64.b64encode(f"{urllib.parse.quote(cid, '')}:{urllib.parse.quote(secret, '')}".encode()).decode()
    # A made-up code: a known client is told the code is wrong, an unknown one that it is unknown.
    form = urllib.parse.urlencode({"grant_type": "authorization_code", "code": "check", "code_verifier": "c" * 43, "redirect_uri": "https://localhost/"}).encode()
    try:
        urllib.request.urlopen(urllib.request.Request(token, form, {"Authorization": "Basic " + basic}), timeout=10)
    except urllib.error.HTTPError as e:
        body = e.read(2000).decode(errors="replace")
        if "invalid_grant" not in body:
            die(f"{url} refused the client: {e.code} {body[:300]} Nothing was changed.")
    except OSError as e:
        die(f"{url} did not answer ({e}). Nothing was changed.")
    return issuer


def tailnet(site, ports):
    """The address of this Mac, after checking that the ports are not serving something else."""
    ts = shutil.which("tailscale") or "/Applications/Tailscale.app/Contents/MacOS/Tailscale"
    if not os.path.exists(ts):
        die("Tailscale is not installed. Install it, or add --local.")
    st = json.loads(run(ts, "status", "--json"))
    if st.get("BackendState") != "Running":
        die("Tailscale is not connected.")
    host = st["Self"]["DNSName"].rstrip(".")
    served = json.loads(run(ts, "serve", "status", "--json") or "{}")
    for port in ports:
        web = served.get("Web", {}).get(f"{host}:{port}", {}).get("Handlers", {})
        if any(h.get("Proxy") != f"http://127.0.0.1:{port}" for h in web.values()) or str(port) in served.get("TCP", {}) and not web:
            die(f"Tailscale already serves something else on port {port}. Choose another with --port.")
        if served.get("AllowFunnel", {}).get(f"{host}:{port}"):
            die(f"Funnel makes port {port} public. Turn it off first: tailscale funnel --https={port} off")
    return ts, host


def binaries(site, own):
    b = site.home / "bin"
    print("Building Exemplar")
    run("make", "build", cwd=REPO)
    shutil.copy2(REPO / "bin/exemplar", b / "exemplar.new")
    os.replace(b / "exemplar.new", b / "exemplar")
    if not own:
        return
    url, want = POCKET_ID
    p = b / "pocket-id"
    if not p.exists() or hashlib.sha256(p.read_bytes()).hexdigest() != want:
        print("Downloading Pocket ID")
        with urllib.request.urlopen(url, timeout=120) as r:
            data = r.read()
        if hashlib.sha256(data).hexdigest() != want:
            die("the Pocket ID download does not match its checksum. Nothing was installed.")
        (b / "pocket-id.new").write_bytes(data)
        (b / "pocket-id.new").chmod(0o700)
        os.replace(b / "pocket-id.new", p)


def install(site):
    a = site.a
    app, idp = site.env("app"), site.env("id")
    own = not a.pocket_id and (not app or site.own())
    if own and os.uname().machine != "arm64":
        die("this script installs the Apple silicon build of Pocket ID.")
    email = a.email or app.get("EXEMPLAR_OWNER_EMAIL") or die("add --email, the address you will sign in with.")
    if not app:
        for p in (site.port, site.idp)[:1 + own]:
            site.free(p)
    ports = (site.port, site.idp) if own or site.own() else (site.port,)
    ts, host = (None, "localhost") if a.local else tailnet(site, ports)
    urls = [f"{'http' if a.local else 'https'}://{host}:{p}" for p in (site.port, site.idp)]
    if app and app["EXEMPLAR_URL"] != urls[0]:
        die(f"this folder already serves {app['EXEMPLAR_URL']}. Use the same options, or another --home.")
    was_own = site.own()
    if own:
        issuer = urls[1]
    elif a.pocket_id:
        cid = a.client_id or die("add --client-id, from the app's page in Pocket ID.")
        secret = os.environ.get("EXEMPLAR_OIDC_CLIENT_SECRET") or getpass.getpass("Client secret: ")
        issuer = existing(a.pocket_id, cid, secret)
        app = {**app, "EXEMPLAR_OIDC_CLIENT_ID": cid, "EXEMPLAR_OIDC_CLIENT_SECRET": secret}
    else:
        issuer = app["EXEMPLAR_OIDC_ISSUER"]
    os.umask(0o077)
    for d in ("bin", "logs", "app", "id"):
        (site.home / d).mkdir(parents=True, exist_ok=True)
    site.home.chmod(0o700)
    binaries(site, own)

    idp = {"ENCRYPTION_KEY": secrets.token_urlsafe(32), **idp,
           "APP_URL": urls[1], "HOST": "127.0.0.1", "PORT": site.idp, "TRUST_PROXY": "true", "ANALYTICS_DISABLED": "true",
           "DB_CONNECTION_STRING": ".", "UPLOAD_PATH": "uploads", "CACHE_PATH": "cache"}
    if own and not app.get("EXEMPLAR_OIDC_CLIENT_ID"):
        print("Setting up sign-in")
        key = secrets.token_urlsafe(32)
        site.save("id", {**idp, "STATIC_API_KEY": key})
        site.start("id")
        api = site.idhost + "/api/admin/"
        name = (a.name or email.split("@")[0]).strip()
        first, _, last = name.partition(" ")
        have = [u for u in call("GET", api + "users", key=key)["data"] if u["email"] == email]
        user = {"username": "author", "email": email, "emailVerified": True, "firstName": first, "lastName": last, "displayName": name, "isAdmin": True}
        if not have:
            have = [call("POST", api + "users", user, key)]
        call("PUT", api + "users/" + have[0]["id"], user, key)
        client = call("POST", api + "clients", {"name": "Exemplar", "callbackURLs": [urls[0] + "/auth/callback"], "isPublic": False, "pkceEnabled": True}, key)
        app = {"EXEMPLAR_OIDC_CLIENT_ID": client["id"], "EXEMPLAR_OIDC_CLIENT_SECRET": client["createdSecret"]["secret"]}
    if own:
        site.save("id", idp)
    site.save("app", {**app, "EXEMPLAR_URL": urls[0], "EXEMPLAR_ADDR": f"127.0.0.1:{site.port}", "EXEMPLAR_DATA": site.home / "data",
                      "EXEMPLAR_OWNER_EMAIL": email, "EXEMPLAR_OIDC_ISSUER": issuer})
    if own:
        site.start("id")
    if ts:
        for p in (site.port, site.idp)[:1 + own]:
            run(ts, "serve", "--bg", f"--https={p}", f"http://127.0.0.1:{p}", timeout=60)
    site.start("app")
    if was_own and not own:
        site.drop("id")
        if ts:
            subprocess.run([ts, "serve", f"--https={site.idp}", "off"], capture_output=True)
        print(f"Stopped the Pocket ID on this Mac. Its accounts are still in {site.home / 'id'}")
    print(f"\nExemplar is at {urls[0]}\nPocket ID is at {issuer}\n")
    sign_in(site)


def sign_in(site):
    def once(k, *cmd):
        e = {"PATH": "/usr/bin:/bin", "HOME": str(site.home), **site.env(k)}
        out = run(site.home / "bin" / cmd[0], *cmd[1:], env=e, cwd=site.home / k)
        return next(w for w in reversed(out.split()) if w.startswith("http"))
    e = site.env("app") or die("nothing is installed yet.")
    if site.own():
        print("1. Open this once and add a passkey. It works for an hour:\n   " + once("id", "pocket-id", "one-time-access-token", e["EXEMPLAR_OWNER_EMAIL"]))
        print("2. Then sign in at " + e["EXEMPLAR_URL"])
    else:
        print(f"Sign in at {e['EXEMPLAR_URL']} with the {e['EXEMPLAR_OWNER_EMAIL']} account at {e['EXEMPLAR_OIDC_ISSUER']}")
    print("\nTo skip Pocket ID on this browser, open this instead. It works once:\n   " + once("app", "exemplar", "login-link"))


def status(site):
    e = site.env("app")
    own, issuer = site.own(), e.get("EXEMPLAR_OIDC_ISSUER", "")
    for name, at, check, hint in (("Pocket ID", issuer, site.idhost + "/healthz" if own else issuer + "/.well-known/openid-configuration", f", see {site.log['id']}" if own else ""),
                                  ("Exemplar ", e.get("EXEMPLAR_URL"), site.apphost + "/healthz", f", see {site.log['app']}")):
        try:
            urllib.request.urlopen(check, timeout=5).read()
            up = "running"
        except (OSError, ValueError):
            up = "not answering" + hint
        print(f"{name}  {at or 'not installed'}  {up}")


def uninstall(site):
    app = site.env("app")
    ports = (site.port, site.idp)[:1 + site.own()]
    for k in site.labels:
        site.drop(k)
    if app.get("EXEMPLAR_URL", "").startswith("https"):
        ts, _ = tailnet(site, ports)
        for p in ports:
            subprocess.run([ts, "serve", f"--https={p}", "off"], capture_output=True)
    print(f"Stopped. Your writing and accounts are still in {site.home}")


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("command", choices=["install", "sign-in", "status", "uninstall"])
    p.add_argument("--email", help="the address of the author's Pocket ID account")
    p.add_argument("--name", help="the author's name, shown to readers and reviewers")
    p.add_argument("--pocket-id", metavar="URL", help="use the Pocket ID already running at this address")
    p.add_argument("--client-id", help="this app's client ID in that Pocket ID")
    p.add_argument("--home", default="~/.exemplar", help="where everything is kept (default ~/.exemplar)")
    p.add_argument("--port", type=int, default=8090, help="Exemplar's port; Pocket ID takes the next one (default 8090)")
    p.add_argument("--label", default="exemplar", help="name of the background service (default exemplar)")
    p.add_argument("--local", action="store_true", help="serve this Mac only, without Tailscale")
    a = p.parse_args()
    {"install": install, "sign-in": sign_in, "status": status, "uninstall": uninstall}[a.command](Site(a))
