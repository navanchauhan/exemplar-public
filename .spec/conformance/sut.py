"""Harness: starts the system under test, speaks HTTP to it, and checks every response against the contract."""
import http.client, json, os, re, shlex, signal, socket, subprocess, sys, tempfile, threading, time, urllib.parse, uuid

ROOT = os.path.abspath(os.path.join(os.path.dirname(os.path.abspath(__file__)), "../.."))
CONTRACT = json.load(open(os.path.join(ROOT, ".spec/contracts/api.json")))
EP = {e["id"]: e for e in CONTRACT["endpoints"]}
SEEN = set()
OWNER = "conformance-owner-token-0123456789"


def validate(v, s, path="$"):
    if "$ref" in s: return validate(v, CONTRACT["definitions"][s["$ref"]], path)
    if "anyOf" in s:
        errs = []
        for o in s["anyOf"]:
            try: return validate(v, o, path)
            except AssertionError as e: errs.append(str(e))
        raise AssertionError(" | ".join(errs))
    t = s.get("type")
    if t:
        ok = {"string": lambda: isinstance(v, str), "integer": lambda: isinstance(v, int) and not isinstance(v, bool), "boolean": lambda: isinstance(v, bool),
              "object": lambda: isinstance(v, dict), "array": lambda: isinstance(v, list), "null": lambda: v is None}
        assert any(ok[x]() for x in ([t] if isinstance(t, str) else t)), f"{path}: want {t}, got {json.dumps(v)[:80]}"
    if "enum" in s: assert v in s["enum"], f"{path}: {v!r} not in {s['enum']}"
    if isinstance(v, dict):
        for k in s.get("required", []): assert k in v, f"{path}: missing {k}"
        for k, sub in s.get("properties", {}).items():
            if k in v: validate(v[k], sub, f"{path}.{k}")
    if isinstance(v, list) and "items" in s:
        for i, x in enumerate(v): validate(x, s["items"], f"{path}[{i}]")


class Resp:
    def __init__(s, status, headers, body): s.status, s.headers, s.body = status, headers, body
    @property
    def json(s): return json.loads(s.body)
    @property
    def text(s): return s.body.decode("utf-8", "replace")
    @property
    def code(s): return s.json["error"]["code"]


class SUT:
    def __init__(s, env=None, data=None):
        s.data = data or tempfile.mkdtemp(prefix="exemplar-sut-"); s.extra = env or {}; s.proc = None
        with socket.socket() as k: k.bind(("127.0.0.1", 0)); s.port = k.getsockname()[1]
        s.url = f"http://127.0.0.1:{s.port}"

    def env(s):
        return {**os.environ, "EXEMPLAR_DATA": s.data, "EXEMPLAR_ADDR": f"127.0.0.1:{s.port}", "EXEMPLAR_URL": s.url, "EXEMPLAR_OWNER_TOKEN": OWNER, **s.extra}

    def start(s):
        cmd = shlex.split(os.environ.get("SUT_CMD", os.path.join(ROOT, "bin/exemplar") + " serve"))
        s.log = open(os.path.join(s.data, "log.txt"), "ab") if os.path.isdir(s.data) else subprocess.DEVNULL
        s.proc = subprocess.Popen(cmd, env=s.env(), stdout=s.log, stderr=s.log)
        for _ in range(200):
            try:
                if s.raw("GET", "/healthz").status == 200: return s
            except OSError: pass
            if s.proc.poll() is not None: break
            time.sleep(0.05)
        raise RuntimeError("the system did not start; see " + s.data + "/log.txt")

    def cli(s, *args):
        base = shlex.split(os.environ.get("SUT_CMD", os.path.join(ROOT, "bin/exemplar") + " serve"))[:-1]
        return subprocess.run(base + list(args), env=s.env(), capture_output=True, text=True, timeout=60)

    def stop(s, hard=False):
        if s.proc and s.proc.poll() is None:
            s.proc.send_signal(signal.SIGKILL if hard else signal.SIGTERM); s.proc.wait(10)

    def restart(s, hard=False): s.stop(hard); return s.start()

    def raw(s, method, path, body=None, headers=None, timeout=30):
        c = http.client.HTTPConnection("127.0.0.1", s.port, timeout=timeout)
        c.request(method, path, body, headers or {}); r = c.getresponse()
        out = Resp(r.status, {k.lower(): v for k, v in r.getheaders()}, r.read()); c.close(); return out

    def client(s, token=OWNER, name="Author", kind="human"): return Client(s, token, name, kind)


class Client:
    def __init__(s, sut, token, name, kind): s.sut, s.token, s.name, s.kind = sut, token, name, kind

    def headers(s):
        h = {"X-Exemplar-Name": urllib.parse.quote(s.name), "X-Exemplar-Kind": s.kind}
        if s.token: h["Authorization"] = "Bearer " + s.token
        return h

    def call(s, ep, want=None, body=None, query=None, key=None, raw=None, headers=None, **path):
        e = EP[ep]; SEEN.add(ep)
        p = re.sub(r"\{(\w+)\}", lambda m: urllib.parse.quote(path[m[1]], safe="/" if m[1] == "path" else ""), e["path"])
        if query: p += "?" + urllib.parse.urlencode(query)
        h = {**s.headers(), **(headers or {})}
        if key: h["Idempotency-Key"] = key
        if raw is None and body is not None: raw = json.dumps(body).encode(); h["Content-Type"] = "application/json"
        elif raw is not None: h.setdefault("Content-Type", "application/octet-stream")
        r = s.sut.raw(e["method"], p, raw, h)
        schema = e["responses"].get(str(r.status))
        assert schema is not None, f"{ep}: undeclared status {r.status}: {r.text[:300]}"
        for h,kind in schema.get('headers',{}).items():validate(r.headers.get(h.lower()),kind,ep+'.'+h)
        if "binary" not in schema and "stream" not in schema: validate(r.json, schema, ep)
        if want is not None: assert r.status == want, f"{ep}: want {want}, got {r.status}: {r.text[:400]}"
        else: assert r.status < 400, f"{ep}: {r.status}: {r.text[:400]}"
        return r

    def new(s, text="", **kw): return s.call("docs.create", 201, {"text": text, **kw}).json
    def doc(s, d, **q): return s.call("docs.get", doc=d, query=q or None).json
    def write(s, d, text, base=None): return s.call("docs.write", 200, {"text": text, "base_version": s.doc(d)["version"] if base is None else base}, doc=d).json
    def feedback(s, d): return s.call("feedback", doc=d).json
    def link(s, d, role="comment", **kw):
        l = s.call("links.create", 201, {"role": role, **kw}, doc=d).json
        return l, l["url"].rsplit("/", 1)[1]


class Stream:
    """Reads a server-sent event stream on a thread."""
    def __init__(s, cl, doc):
        SEEN.add("events"); s.events, s.closed = [], threading.Event()
        s.c = http.client.HTTPConnection("127.0.0.1", cl.sut.port, timeout=30)
        s.c.request("GET", f"/api/v1/docs/{doc}/events", headers=cl.headers()); s.r = s.c.getresponse(); s.status = s.r.status
        if s.status == 200: threading.Thread(target=s._run, daemon=True).start()

    def _run(s):
        ev = None
        try:
            while line := s.r.readline():
                line = line.decode().rstrip("\n")
                if line.startswith("event:"): ev = line[6:].strip()
                elif line.startswith("data:"): s.events.append((ev, json.loads(line[5:])))
        except (OSError, ValueError, AttributeError, http.client.HTTPException): pass
        s.closed.set()

    def wait(s, kind, n=1, timeout=5):
        end = time.time() + timeout
        while time.time() < end:
            got = [d for k, d in s.events if k == kind]
            if len(got) >= n: return got
            time.sleep(0.02)
        raise AssertionError(f"no {kind} event; saw {[k for k, _ in s.events]}")


def twin(script, port, ready):
    try: socket.create_connection(("127.0.0.1", port), 0.2).close()
    except OSError: pass
    else: raise RuntimeError(f"port {port} is already in use; a leftover twin would answer with old state")
    p = subprocess.Popen([sys.executable, "-I", os.path.join(ROOT, ".spec/twins", script), str(port)])
    for _ in range(200):
        try: socket.create_connection(("127.0.0.1", port), 0.2).close(); return p
        except OSError: time.sleep(0.05)
    raise RuntimeError(script + " did not start")


def mcp(sut, path, token=None, name="Agent"):
    """Minimal MCP client over streamable HTTP. Returns call(tool, **args) -> (is_error, text)."""
    st = {"id": 0, "sid": None}

    def rpc(method, params, notify=False):
        h = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-06-18"}
        if token: h["Authorization"] = "Bearer " + token
        if st["sid"]: h["Mcp-Session-Id"] = st["sid"]
        m = {"jsonrpc": "2.0", "method": method, "params": params}
        if not notify: st["id"] += 1; m["id"] = st["id"]
        r = sut.raw("POST", path, json.dumps(m).encode(), h)
        if r.headers.get("mcp-session-id"): st["sid"] = r.headers["mcp-session-id"]
        if notify: return None
        if r.status != 200: raise AssertionError(f"mcp {method}: HTTP {r.status} {r.text[:200]}")
        if "event-stream" in r.headers.get("content-type", ""):
            for line in r.text.splitlines():
                if line.startswith("data:"):
                    d = json.loads(line[5:])
                    if d.get("id") == st["id"]: return d
        return r.json
    init = rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": name, "version": "1"}})
    rpc("notifications/initialized", {}, True)

    def call(tool, **args):
        r = rpc("tools/call", {"name": tool, "arguments": args})
        if "error" in r: return True, r["error"]["message"]
        return bool(r["result"].get("isError")), "\n".join(c.get("text", "") for c in r["result"]["content"])
    call.tools = lambda: [t["name"] for t in rpc("tools/list", {})["result"]["tools"]]
    call.rpc = rpc
    call.init = init
    return call
