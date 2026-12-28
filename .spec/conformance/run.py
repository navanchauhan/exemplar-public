#!/usr/bin/env python3
"""Black-box conformance. Talks only to the running system. Usage: run.py [filter]"""
import base64, hashlib, http.client, http.cookiejar, io, itertools, json, os, re, sys, tempfile, threading, time, traceback, urllib.parse, urllib.request, warnings, zipfile
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from sut import *

FIX = os.path.join(os.path.dirname(os.path.abspath(__file__)), "fixtures")
J = []
def journey(outcome):
    def d(f): J.append((outcome, f)); return f
    return d
def u16(s): return len(s.encode("utf-16-le")) // 2


ESSAY = """# Tides

The moon pulls the sea toward it. The sea answers late.

Every harbour keeps its own delay. Sailors wrote the delay in tables.

A table is a promise about water. The sea answers late.

Nobody checks the promise until a boat is aground.
"""


@journey("Capture")
def capture_survives_restart(s):
    a = s.client()
    t, l = a.new("On being late"), a.new("groceries\n\n- salt\n- lemons\n- twine")
    long = "Transcript\n\n" + "\n\n".join(f"Speaker {i%2+1}: line {i} ünïcödé 🌊 of a long conversation about harbours." for i in range(4000))
    g = a.new(long); assert a.new("")["title"] == "Untitled"
    assert t["title"] == "On being late" and l["title"] == "groceries"
    s.restart(hard=True)
    assert a.doc(t["id"])["text"] == "On being late" and a.doc(g["id"])["text"] == long
    hits = a.call("docs.list", query={"q": "lemons"}).json["docs"]; assert [d["id"] for d in hits] == [l["id"]]
    c = a.call("collections.create", 201, {"name": "Essays"}).json
    m = a.call("docs.patch", body={"collection_id": c["id"], "title": "On being very late"}, doc=t["id"]).json
    assert m["collection_id"] == c["id"] and m["title"] == "On being very late" and "On being very late" in a.doc(t["id"])["text"]
    a.call("docs.trash", doc=t["id"])
    assert t["id"] not in [d["id"] for d in a.call("docs.list").json["docs"]]
    assert t["id"] in [d["id"] for d in a.call("docs.list", query={"trash": 1}).json["docs"]]
    s.restart(); a.call("docs.recover", doc=t["id"])
    assert "On being very late" in a.doc(t["id"])["text"]


@journey("Capture")
def creating_twice_with_one_id_is_one_draft(s):
    a = s.client(); i = "d" + uuid.uuid4().hex[:15]
    a.call("docs.create", 201, {"id": i, "text": "once"}); r = a.call("docs.create", 200, {"id": i, "text": "twice"}).json
    assert r["text"] == "once"


@journey("Write without losing work")
def concurrent_pushes_conflict_visibly(s):
    a = s.client(); d = a.new("alpha beta"); v, n = d["version"], u16(d["text"])
    a.call("updates.push", 200, {"version": v, "client_id": "one", "updates": [[n, [0, " gamma"]]]}, doc=d["id"])
    r = a.call("updates.push", 409, {"version": v, "client_id": "two", "updates": [[[0, "zero "], n]]}, doc=d["id"]); assert r.code == "version_conflict"
    got = a.call("updates.pull", doc=d["id"], query={"since": v}).json; assert [u["client_id"] for u in got["updates"]] == ["one"]
    a.call("updates.push", 200, {"version": got["version"], "client_id": "two", "updates": [[[0, "zero "], n + 6]]}, doc=d["id"])
    assert a.doc(d["id"])["text"] == "zero alpha beta gamma"
    a.call("updates.push", 400, {"version": got["version"] + 1, "client_id": "x", "updates": [[999]]}, doc=d["id"])


@journey("Write without losing work")
def stale_whole_file_write_is_refused(s):
    a = s.client(); d = a.new(ESSAY); i = d["id"]
    a.write(i, ESSAY.replace("Sailors wrote", "Old sailors wrote"))
    r = a.call("docs.write", 409, {"text": ESSAY.replace("aground", "sunk"), "base_version": d["version"]}, doc=i); assert r.code == "stale_base"
    assert "Old sailors" in a.doc(i)["text"] and "sunk" not in a.doc(i)["text"]
    r = a.call("docs.write", 200, {"text": ESSAY.replace("aground", "sunk"), "base_version": d["version"], "merge": True}, doc=i).json; assert r["merged"]
    t = a.doc(i)["text"]; assert "Old sailors" in t and "sunk" in t
    a.call("docs.write", 409, {"text": ESSAY.replace("Sailors wrote", "Captains wrote"), "base_version": d["version"], "merge": True}, doc=i)
    assert a.doc(i)["text"] == t


@journey("Write without losing work")
def restoring_keeps_newer_history(s):
    a = s.client(); d = a.new("first"); i = d["id"]; v1 = d["version"]
    a.write(i, "second"); v3 = a.write(i, "third")["version"]
    v4 = a.call("revert", 200, {"version": v1}, doc=i).json["version"]
    assert v4 == v3 + 1 and a.doc(i)["text"] == "first" and a.doc(i, version=v3)["text"] == "third"
    assert a.call("history", doc=i).json["version"] == v4
    seg = a.call("diff", doc=i, query={"from": v3, "to": v4}).json["segments"]
    assert "".join(x["text"] for x in seg if x["op"] != "delete") == "first" and "".join(x["text"] for x in seg if x["op"] != "insert") == "third"


@journey("Review")
def two_reviewers_and_moving_text(s):
    a = s.client(); d = a.new(ESSAY); i, v = d["id"], d["version"]
    _, t1 = a.link(i, label="Ada"); _, t2 = a.link(i, label="Grace")
    r1, r2 = s.client(t1, "Ada", "human"), s.client(t2, "Grace bot", "agent")
    rev = {"base_version": v, "summary": "Strong opening.", "comments": [
        {"body": "Which harbours?", "quote": "Every harbour keeps its own delay.", "kind": "question"},
        {"body": "Lovely.", "quote": "A table is a promise about water."}, {"body": "Overall: shorter.", "kind": "document"}],
        "proposals": [{"summary": "Tighter", "edits": [{"quote": "Nobody checks the promise until a boat is aground.", "replace": "Nobody checks until a boat is aground."}]},
                      {"summary": "Add a source", "insert_after": "Sailors wrote the delay in tables.", "edits": [{"replace": " Some still do."}]}]}
    one = r1.call("reviews.create", 201, rev, doc=i, key="k1").json; again = r1.call("reviews.create", 200, rev, doc=i, key="k1").json
    assert again["review_id"] == one["review_id"] and again["replayed"]
    r1.call("reviews.create", 409, {**rev, "summary": "other"}, doc=i, key="k1")
    r2.call("reviews.create", 201, {"base_version": v, "summary": "Pass two", "comments": [{"body": "Repeated line?", "quote": "The sea answers late.", "occurrence": 2}],
        "proposals": [{"summary": "Different cut", "edits": [{"quote": "until a boat is aground", "replace": "until it fails"}]}]}, doc=i, key="k1")
    bad = r2.call("reviews.create", 422, {"base_version": v, "summary": "x", "comments": [{"body": "ok", "quote": "Every harbour"}, {"body": "?", "quote": "The sea answers late."}]}, doc=i); assert bad.code == "ambiguous_quote"
    f = a.feedback(i); assert len(f["reviews"]) == 2 and len(f["threads"]) == 4 and len(f["proposals"]) == 3
    tight = next(p for p in f["proposals"] if p["summary"] == "Tighter"); cut = next(p for p in f["proposals"] if p["summary"] == "Different cut"); src = next(p for p in f["proposals"] if p["summary"] == "Add a source")
    assert cut["id"] in tight["overlaps"] and tight["state"] == "clean" and not src["overlaps"]
    # Move the harbour paragraph to the end, delete the table paragraph.
    p = ESSAY.split("\n\n"); a.write(i, "\n\n".join([p[0], p[1], p[4].strip(), p[2]]) + "\n")
    f = a.feedback(i); th = {t["comments"][0]["body"]: t for t in f["threads"]}; txt = a.doc(i)["text"]
    h = th["Which harbours?"]["anchor"]; assert h["status"] in ("moved", "attached") and txt[h["from"]:h["to"]] == "Every harbour keeps its own delay.", h
    assert th["Lovely."]["anchor"]["status"] == "detached" and th["Lovely."]["anchor"]["quote"] == "A table is a promise about water."
    late = th["Repeated line?"]["anchor"]; assert late["status"] == "detached", late   # its twin sentence still exists and must not be claimed
    assert th["Overall: shorter."]["anchor"] is None
    # Edit under a pending suggestion.
    a.write(i, txt.replace("until a boat is aground", "until some boat is aground"))
    f = a.feedback(i); tight = next(p for p in f["proposals"] if p["id"] == tight["id"]); assert tight["state"] == "stale", tight
    r = a.call("proposals.decide", 409, {"decision": "accept"}, doc=i, proposal=tight["id"]); assert r.code == "needs_reconciliation"
    cv = a.doc(i)["version"]
    r = a.call("proposals.decide", 200, {"decision": "accept", "resolution": ["Nobody checks until some boat is aground."], "expected_version": cv}, doc=i, proposal=tight["id"]).json
    assert r["proposal"]["status"] == "accepted" and "Nobody checks until some boat is aground." in a.doc(i)["text"]
    v5 = a.doc(i)["version"]; r = a.call("proposals.decide", 200, {"decision": "accept"}, doc=i, proposal=tight["id"]).json; assert r["replayed"] and a.doc(i)["version"] == v5
    a.call("proposals.decide", 409, {"decision": "reject"}, doc=i, proposal=tight["id"])
    a.call("proposals.decide", 200, {"decision": "accept"}, doc=i, proposal=src["id"]); assert "in tables. Some still do." in a.doc(i)["text"]
    a.call("proposals.decide", 200, {"decision": "reject"}, doc=i, proposal=cut["id"])
    r1.call("proposals.decide", 403, {"decision": "accept"}, doc=i, proposal=cut["id"])
    s.restart(hard=True); g = a.feedback(i)
    assert {p["id"]: p["status"] for p in g["proposals"]} == {tight["id"]: "accepted", src["id"]: "accepted", cut["id"]: "rejected"}
    assert {x["author"]["name"] for x in g["reviews"]} == {"Ada", "Grace bot"} and len(g["decisions"]) >= 3
    assert a.doc(i, version=v)["text"] == ESSAY


@journey("Review")
def threads_reply_resolve_reopen_ignore(s):
    a = s.client(); d = a.new(ESSAY); i = d["id"]; _, t = a.link(i); r = s.client(t, "Critic", "agent")
    th = r.call("threads.create", 201, {"body": "Why?", "quote": "Every harbour"}, doc=i).json
    a.call("threads.reply", 201, {"body": "Because."}, doc=i, thread=th["id"], key="r1"); a.call("threads.reply", 200, {"body": "Because."}, doc=i, thread=th["id"], key="r1")
    assert a.call("threads.resolve", doc=i, thread=th["id"]).json["resolved"] and not a.call("threads.reopen", doc=i, thread=th["id"]).json["resolved"]
    assert [c["body"] for c in a.feedback(i)["threads"][0]["comments"]] == ["Why?", "Because."]
    rv = r.call("reviews.create", 201, {"base_version": d["version"], "summary": "Meh"}, doc=i).json["review_id"]
    assert a.call("reviews.ignore", doc=i, review=rv).json["ignored"] and not a.call("reviews.restore", doc=i, review=rv).json["ignored"]
    assert a.doc(i)["version"] == d["version"]


@journey("Review")
def anchors_split_join_edit_and_copies(s):
    a = s.client(); d = a.new("Title\n\nOne two three. Four five six.\n\nTail end here."); i = d["id"]
    mk = lambda q: a.call("threads.create", 201, {"body": q, "quote": q}, doc=i).json["id"]
    x, y = mk("One two three. Four five six."), mk("Tail end here.")
    get = lambda k: next(t for t in a.feedback(i)["threads"] if t["id"] == k)["anchor"]
    a.write(i, "Title\n\nOne two three.\n\nFour five six.\n\nTail end here."); assert get(x)["status"] == "edited" and get(x)["from"] == 7
    a.write(i, "Title\n\nOne two three. Four five six. Tail end here."); assert get(x)["status"] == "attached" and get(y)["status"] in ("attached", "moved")
    # Copy first, then delete the original: the copy was already there, so it is not claimed.
    a.write(i, "Title\n\nOne two three. Four five six. Tail end here.\n\nTail end here."); a.write(i, "Title\n\nOne two three. Four five six.\n\nTail end here."); assert get(y)["status"] == "detached", get(y)
    # An explicit cut, then a paste elsewhere, while the same words also exist in untouched text.
    c = a.new("Same words here.\n\nSame words here.\n\nEnd."); i = c["id"]; k = a.call("threads.create", 201, {"body": "k", "quote": "Same words here.", "occurrence": 2}, doc=i).json["id"]
    v = a.call("updates.push", 200, {"version": c["version"], "client_id": "m", "updates": [[18, [18], 4]]}, doc=i).json["version"]; assert get(k)["status"] == "detached"
    a.call("updates.push", 200, {"version": v, "client_id": "m", "updates": [[22, [0, "", "", "Same words here."]]]}, doc=i); g = get(k); assert g["status"] == "moved" and g["from"] == 24, g
    e = a.new("Title\n\nSolitary phrase in place.\n\nMiddle words.\n"); i = e["id"]; z = mk("Solitary phrase in place.")
    a.write(i, "Title\n\nMiddle words.\n"); assert get(z)["status"] == "detached"
    a.write(i, "Title\n\nMiddle words.\n\nSolitary phrase in place.\n\nSolitary phrase in place.\n"); g = get(z); assert g["status"] == "ambiguous" and g["from"] is None and g["quote"] == "Solitary phrase in place."


FIG = """import {scale} from './scale.js';
export default function (root) {
  root.innerHTML = '<input type="range" min="0" max="10" value="3"><output></output><button>Reset</button>';
  const [i, o, b] = root.children; const draw = () => o.textContent = scale(+i.value);
  i.oninput = draw; b.onclick = () => { i.value = 3; draw(); }; draw();
}
"""


@journey("Interactive work")
def multi_file_proposals_and_builds(s):
    a = s.client(); d = a.new("Two figures\n\nText.\n"); i = d["id"]; _, t = a.link(i); r = s.client(t, "Coder", "agent")
    files = [{"path": "fig/a.js", "content": FIG}, {"path": "fig/scale.js", "content": "export const scale = x => x * 2;"}]
    r.call("files.batch", 403, {"files": files}, doc=i)
    r.call("reviews.create", 201, {"base_version": d["version"], "summary": "Figure", "proposals": [
        {"summary": "Add slider", "insert_after": "Text.", "edits": [{"replace": "\n\n![Doubling](fig/a.js)"}], "files": files},
        {"summary": "Broken", "files": [{"path": "fig/b.js", "content": "export default function ( {"}]}]}, doc=i)
    f = {p["summary"]: p for p in a.feedback(i)["proposals"]}; assert a.doc(i)["files"] == []
    assert a.call("build", doc=i, query={"proposal": f["Add slider"]["id"]}).json["ok"]
    b = a.call("build", doc=i, query={"proposal": f["Broken"]["id"]}).json; assert not b["ok"] and b["figures"][0]["errors"][0]["line"] == 1, b
    v = a.call("proposals.decide", 200, {"decision": "accept"}, doc=i, proposal=f["Add slider"]["id"]).json["version"]
    g = a.doc(i); assert v == d["version"] + 1 and {x["path"] for x in g["files"]} == {"fig/a.js", "fig/scale.js"} and "![Doubling](fig/a.js)" in g["text"]
    a.call("proposals.decide", 200, {"decision": "reject"}, doc=i, proposal=f["Broken"]["id"]); assert len(a.doc(i)["files"]) == 2
    # Interrupted or invalid multi-file update: nothing lands.
    raw = json.dumps({"files": [{"path": "fig/scale.js", "content": "export const scale = x => 0;"}, {"path": "fig/c.js", "content": "x" * 200000}]}).encode()
    k = socket.create_connection(("127.0.0.1", s.port)); k.sendall(f"POST /api/v1/docs/{i}/files HTTP/1.1\r\nHost: 127.0.0.1:{s.port}\r\nAuthorization: Bearer {OWNER}\r\nContent-Type: application/json\r\nContent-Length: {len(raw)}\r\n\r\n".encode() + raw[:50000]); k.close(); time.sleep(.2)
    a.call("files.batch", 409, {"files": [{"path": "fig/new.js", "content": "1"}, {"path": "fig/scale.js", "content": "2", "base_sha": "0" * 64}]}, doc=i)
    a.call("files.batch", 400, {"files": [{"path": "ok.js", "content": "1"}, {"path": "../../etc/passwd", "content": "2"}]}, doc=i)
    assert a.doc(i)["version"] == v and b"x * 2" in a.call("files.get", doc=i, path="fig/scale.js").body


SPEC_MD = open(os.path.join(FIX, "everything.md"), encoding="utf8").read() if os.path.exists(os.path.join(FIX, "everything.md")) else ""


@journey("Interactive work")
def rendering_covers_the_blog_dialect(s):
    a = s.client(); d = a.new(SPEC_MD); i = d["id"]
    a.call("files.batch", 200, {"files": [{"path": "fig/a.js", "content": FIG}, {"path": "fig/scale.js", "content": "export const scale = x => x * 2;"}, {"path": "assets/posts/x/viz.js", "content": "window.viz=1"}]}, doc=i)
    u = a.call("render", 200, {}, doc=i).json["url"]; r = s.raw("GET", urllib.parse.urlparse(u).path + "?" + (urllib.parse.urlparse(u).query or "")); h = r.text
    assert r.status == 200 and "sandbox" in r.headers["content-security-policy"] and "allow-same-origin" not in r.headers["content-security-policy"]
    for want in ["<math", "<mfrac>", "mtable", "<table>", 'type="checkbox"', "<del>", "footnote", "sidenote-toggle", "model-viewer", "class=\"mermaid", "<mark>", "callout", "<iframe", "$362,880", "<dt>", "<svg", "kept  blank\n\n  line"]:
        assert want in h, f"missing {want!r}"
    assert "date: 2026" not in h and "<p>&lt;div" not in h
    v = s.raw("GET", urllib.parse.urlparse(urllib.parse.urljoin(u, re.search(r'src="([^"]*viz\.js)"', h)[1])).path); assert v.body == b"window.viz=1", v.status


@journey("Share")
def one_link_is_enough_for_an_agent(s):
    a = s.client(); d = a.new(ESSAY); other = a.new("Private other draft"); i = d["id"]; l, t = a.link(i)
    r = s.raw("GET", "/s/" + t, headers={"Accept": "*/*"}); assert r.status == 200 and "markdown" in r.headers["content-type"] and "Every harbour" in r.text and "/reviews" in r.text and "/mcp" in r.text
    r = s.raw("GET", "/s/" + t, headers={"Accept": "text/html"}); assert "text/html" in r.headers["content-type"]
    m = mcp(s, f"/s/{t}/mcp", name="Essay agent"); names = m.tools(); assert "submit_review" in names and "read_document" in names
    e, txt = m("read_document"); assert not e and "Every harbour" in txt and str(d["version"]) in txt
    e, txt = m("submit_review", base_version=d["version"], summary="From MCP", comments=[{"quote": "Every harbour", "body": "Hi"}], proposals=[{"summary": "p", "edits": [{"quote": "aground", "replace": "stuck"}]}]); assert not e, txt
    f = a.feedback(i); assert f["reviews"][0]["author"]["name"] == "Essay agent" and f["reviews"][0]["author"]["kind"] == "agent"
    e, _ = m("read_document", document_id=other["id"]); assert e
    e, _ = m("write_document", text="gone", base_version=d["version"]); assert e and a.doc(i)["text"] == ESSAY
    tok = a.call("tokens.create", 201, {"name": "My agent", "role": "edit"}).json["token"]
    p = mcp(s, "/mcp", tok, "My agent"); e, txt = p("list_documents"); assert not e and i in txt and other["id"] in txt
    e, txt = p("create_document", text="Agent made this"); assert not e, txt
    e, txt = p("write_document", document_id=other["id"], text="Private other draft, edited", base_version=other["version"]); assert not e and "edited" in a.doc(other["id"])["text"]


@journey("Share")
def access_is_isolated_and_revocable(s):
    a = s.client(); d, o = a.new(ESSAY), a.new("Secret second document"); i = d["id"]; l, t = a.link(i, "edit"); g = s.client(t, "Guest"); _, vt = a.link(i, "view"); v = s.client(vt, "Viewer")
    th = a.call("threads.create", 201, {"body": "secret note", "quote": "Secret"}, doc=o["id"]).json
    for ep, kw in [("docs.get", {}), ("feedback", {}), ("history", {}), ("diff", {}), ("updates.pull", {}), ("export", {}), ("build", {})]: g.call(ep, 404, doc=o["id"], **kw)
    g.call("docs.write", 404, {"text": "x", "base_version": 1}, doc=o["id"]); g.call("threads.reply", 404, {"body": "x"}, doc=i, thread=th["id"]); g.call("render", 404, {}, doc=o["id"])
    g.call("links.list", 403, doc=i); g.call("tokens.list", 403); g.call("archive", 403); g.call("docs.trash", 403, doc=i); g.call("docs.create", 403, {"text": "x"}); assert [x["id"] for x in g.call("docs.list").json["docs"]] == [i]
    v.call("threads.create", 403, {"body": "x"}, doc=i); v.call("docs.write", 403, {"text": "x", "base_version": 1}, doc=i); v.call("updates.push", 403, {"version": 1, "client_id": "v", "updates": []}, doc=i)
    s.client(None).call("docs.get", 401, doc=i); s.client("exl_wrong").call("docs.get", 401, doc=i)
    st = Stream(g, i); st.wait("hello"); other = Stream(a, i); other.wait("hello"); url = g.call("render", 200, {}, doc=i).json["url"]; rp = urllib.parse.urlparse(url); assert s.raw("GET", rp.path).status == 200
    m = mcp(s, f"/s/{t}/mcp"); assert not m("read_document")[0]
    a.write(i, ESSAY + "\nmore"); st.wait("update")
    a.call("links.revoke", doc=i, link=l["id"]); assert st.closed.wait(3), "stream stayed open after revocation"; n = len([e for e in st.events if e[0] == "update"])
    a.write(i, ESSAY + "\nafter revocation"); time.sleep(.2); assert len([e for e in st.events if e[0] == "update"]) == n and not other.closed.is_set(); assert len(other.wait("update", 2)) == 2
    g.call("docs.get", 401, doc=i); g.call("docs.write", 401, {"text": "x", "base_version": 1}, doc=i); assert s.raw("GET", rp.path).status in (401, 403, 404, 410) and Stream(g, i).status == 401
    try: assert m("read_document")[0], "MCP session outlived revocation"
    except AssertionError as e: assert "HTTP 4" in str(e), e
    assert "Tides" not in s.raw("GET", "/s/" + t, headers={"Accept": "*/*"}).text
    l, t = a.link(i, "comment", expires_in=1); g = s.client(t); g.call("docs.get", 200, doc=i); st = Stream(g, i); st.wait("hello"); time.sleep(1.2); g.call("docs.get", 401, doc=i); assert st.closed.wait(4), "stream outlived expiry"
    s.restart(); g.call("docs.get", 401, doc=i)


@journey("Share")
def browser_requests_cannot_be_forged(s):
    a = s.client(); d = a.new("x")
    for o in ("null", "https://evil.example"):
        r = s.raw("POST", "/api/v1/docs", b'{"text":"x"}', {"Origin": o, "Content-Type": "application/json", "Cookie": "exemplar_session=guess"}); assert r.status in (401, 403)


@journey("Share")
def pocket_id_sign_in(s0):
    p = twin("oidc_twin.py", 9311, 0)
    try:
        s = SUT({"EXEMPLAR_OIDC_ISSUER": "http://127.0.0.1:9311", "EXEMPLAR_OIDC_CLIENT_ID": "exemplar", "EXEMPLAR_OIDC_CLIENT_SECRET": "x" * 20, "EXEMPLAR_OWNER_EMAIL": "author@example.test"}).start()
        def login():
            jar = http.cookiejar.CookieJar(); o = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
            try: r = o.open(s.url + "/auth/login"); return o, r.status
            except urllib.error.HTTPError as e: return o, e.code
        def me(o):
            try: return json.load(o.open(s.url + "/api/v1/me"))
            except urllib.error.HTTPError as e: return e.code
        o, st = login(); m = me(o); assert m["kind"] == "owner" and m["name"] == "Test Author", m
        post = lambda path, b, **h: urllib.request.Request("http://127.0.0.1:9311" + path, json.dumps(b).encode(), {"Content-Type": "application/json", **h})
        r = urllib.request.Request(s.url + "/api/v1/docs", b'{"text":"mine"}', {"Content-Type": "application/json", "Origin": "https://evil.example"})
        try: o.open(r); assert False, "cross-origin write accepted"
        except urllib.error.HTTPError as e: assert e.code == 403
        r.headers["Origin"] = s.url; assert o.open(r).status == 201
        urllib.request.urlopen(post("/_twin/user", json.load(open(os.path.join(ROOT, ".spec/twins/seeds/oidc.json")))["users"][1])); x, st = login(); m = me(x); assert m == 401 or (m["kind"] == "user"), m
        if isinstance(m, dict): assert json.load(x.open(s.url + "/api/v1/docs"))["docs"] == []
        urllib.request.urlopen(post("/_twin/fault", {"fault": "nonce"})); x, st = login(); assert me(x) == 401
        o.open(urllib.request.Request(s.url + "/auth/logout", b"", {"Origin": s.url})); assert me(o) == 401
        s.stop()
    finally: p.terminate()


def page_call(s, slug, path, method="GET", body=None, visitor="v1", name="Reader", token=None):
    h = {"X-Exemplar-Visitor": visitor, "X-Exemplar-Name": name, "Content-Type": "application/json"}
    if token: h["Authorization"] = "Bearer " + token
    return s.raw(method, f"/api/v1/pages/{slug}/{path}", json.dumps(body).encode() if body is not None else None, h)


@journey("Shared pages are capable")
def pages_data_connectors_and_isolation(s):
    p = twin("mcp_twin.py", 9312, 0)
    try:
        a = s.client(); d = a.new(ESSAY); i = d["id"]; a.call("threads.create", 201, {"body": "PRIVATE-NOTE", "quote": "Every harbour"}, doc=i)
        a.call("connectors.create", 502, {"name": "bad", "url": "http://127.0.0.1:9312/mcp"})
        c = a.call("connectors.create", 201, {"name": "Weather", "url": "http://127.0.0.1:9312/mcp", "headers": {"X-Api-Key": "twin-secret"}}).json; assert "get_reading" in [t["name"] for t in c["tools"]]
        assert "twin-secret" not in a.call("connectors.list").text
        pg = a.call("page.put", 200, {"slug": "tides", "audience": "anyone", "version": d["version"], "capabilities": {"db": True, "user": True, "connectors": [{"connector": "Weather", "tools": ["get_reading"]}]}}, doc=i).json
        r = s.raw("GET", "/p/tides", headers={"Accept": "text/html"}); assert r.status == 200 and "PRIVATE-NOTE" not in r.text
        info = page_call(s, "tides", "session", "POST", {}).json; html = s.raw("GET", urllib.parse.urlparse(info["render_url"]).path).text; assert "Every harbour" in html and "PRIVATE-NOTE" not in html
        a.write(i, ESSAY + "\nUNPUBLISHED"); info = page_call(s, "tides", "session", "POST", {}).json; assert "UNPUBLISHED" not in s.raw("GET", urllib.parse.urlparse(info["render_url"]).path).text
        assert page_call(s, "tides", "db/votes/one", "PUT", {"n": 1}).status == 200 and page_call(s, "tides", "db/votes/one").json["data"] == {"n": 1}
        assert page_call(s, "tides", "db/users/v1/notes/a", "PUT", {"secret": 1}).status == 200 and page_call(s, "tides", "db/users/v1/notes/a", visitor="v2").status in (403, 404)
        r = page_call(s, "tides", "connectors/call", "POST", {"connector": "Weather", "tool": "get_reading", "input": {"station": "Leith"}}); assert r.status == 200 and "42" in r.text, r.text
        assert page_call(s, "tides", "connectors/call", "POST", {"connector": "Weather", "tool": "delete_everything", "input": {}}).status == 403
        assert page_call(s, "tides", "sample", "POST", {"prompt": "hi"}).status in (403, 404)
        a.call("page.put", 200, {"audience": "owner"}, doc=i); assert s.raw("GET", "/p/tides", headers={"Accept": "text/html"}).status in (401, 403, 404) and page_call(s, "tides", "db/votes/one").status in (401, 403, 404)
        assert s.raw("GET", urllib.parse.urlparse(info["render_url"]).path).status in (401, 403, 404, 410), "an old page address outlived its audience"
        a.call("page.delete", doc=i); assert s.raw("GET", "/p/tides").status == 404
        calls = json.load(urllib.request.urlopen("http://127.0.0.1:9312/_twin/calls")); assert [x["name"] for x in calls] == ["get_reading"]
    finally: p.terminate()


@journey("Shared pages are capable")
def pages_rooms_assets_and_reader_comments(s):
    a = s.client(); i = a.new(ESSAY)["id"]
    a.call("page.put", 200, {"slug": "studio", "audience": "anyone", "capabilities": {"db": True, "room": True, "assets": True, "comments": True}}, doc=i)
    q = page_call(s, "studio", "session", "POST", {}, "secret-one", "Ada").json; assert "secret-one" not in json.dumps(q)
    assert q["visitor"]["id"] != page_call(s, "studio", "session", "POST", {}, "secret-two").json["visitor"]["id"]
    for n in (3, 1, 2): assert page_call(s, "studio", f"db/scores/s{n}", "PUT", {"n": n, "even": n % 2 == 0}).status == 200
    r = page_call(s, "studio", "db/scores?order=" + urllib.parse.quote('["n","desc"]') + "&where=" + urllib.parse.quote('[["n",">",1]]')).json["docs"]; assert [x["data"]["n"] for x in r] == [3, 2], r
    page_call(s, "studio", "db/scores/s1?merge=1", "PUT", {"note": "x"}); assert page_call(s, "studio", "db/scores/s1").json["data"] == {"n": 1, "even": False, "note": "x"}
    assert page_call(s, "studio", "db/scores/s1", "DELETE").status == 200 and page_call(s, "studio", "db/scores/s1").status == 404
    assert page_call(s, "studio", "db/author/notice", "PUT", {"x": 1}).status == 403 and page_call(s, "studio", "db/author/notice", "PUT", {"x": 1}, token=OWNER).status == 200
    mine = f"db/users/{q['visitor']['id']}/notes/a"; assert page_call(s, "studio", mine, "PUT", {"k": "mine"}, "secret-one").status == 200 and page_call(s, "studio", mine, visitor="secret-two").status == 403
    r = page_call(s, "studio", "db/users", visitor="secret-two"); assert "mine" not in r.text
    r = s.raw("POST", "/api/v1/pages/studio/assets?name=a.html", b"<script>alert(1)</script>", {"X-Exemplar-Visitor": "secret-one"}); assert r.status == 201, r.text
    g = page_call(s, "studio", "assets/" + r.json["id"]); assert g.body == b"<script>alert(1)</script>" and "sandbox" in g.headers.get("content-security-policy", "") and "attachment" in g.headers.get("content-disposition", "")
    assert page_call(s, "studio", "comments", "POST", {"body": "Lovely", "quote": "Every harbour"}, "secret-one", "Ada").status == 201
    f = a.feedback(i); th = [t for t in f["threads"] if t["comments"][0]["body"] == "Lovely"]; assert th and th[0]["author"]["name"] == "Ada" and th[0]["author"]["kind"] == "guest" and "secret-one" not in json.dumps(f)
    assert page_call(s, "studio", "connectors/call", "POST", {"connector": "x", "tool": "y", "input": {}}).status == 403


@journey("Capture")
def collections_and_presence(s):
    a = s.client(); c = a.call("collections.create", 201, {"name": "Essays"}).json["id"]; d = a.call("docs.create", 201, {"text": "One", "collection_id": c}).json["id"]
    k = a.call("tokens.create", 201, {"name": "Limited", "role": "view", "collection_id": c}).json["token"]; assert len(s.client(k).call("docs.list").json["docs"]) == 1
    assert a.call("collections.rename", 200, {"name": "Long essays"}, collection=c).json["name"] == "Long essays"
    a.call("collections.delete", collection=c); assert a.doc(d)["collection_id"] is None; s.client(k).call("docs.get", 401, doc=d)
    a.call("presence", 200, {"client_id": "tab", "anchor": 0, "head": 0}, doc=d)


@journey("Review")
def proposals_can_be_discussed(s):
    a = s.client(); i = a.new(ESSAY)["id"]; _, k = a.link(i); b = s.client(k, "Ada")
    b.call("reviews.create", 201, {"base_version": 1, "summary": "s", "proposals": [{"summary": "why", "edits": [{"quote": "Every harbour", "replace": "Each harbour"}]}]}, doc=i); p = a.feedback(i)["proposals"][0]["id"]
    n = [d for d in a.call("docs.list").json["docs"] if d["id"] == i][0]["open_feedback"]
    a.call("threads.reply", 201, {"body": "Tell me more"}, doc=i, thread=p); b.call("threads.reply", 201, {"body": "It reads better"}, doc=i, thread=p)
    f = a.feedback(i); t = [x for x in f["threads"] if x["id"] == p]; assert len(t) == 1 and t[0]["kind"] == "proposal" and [c["body"] for c in t[0]["comments"]] == ["Tell me more", "It reads better"] and f["proposals"][0]["status"] == "pending"
    assert [d for d in a.call("docs.list").json["docs"] if d["id"] == i][0]["open_feedback"] == n
    u = a.call("render", 200, {}, doc=i).json["url"]; assert "Every harbour" not in s.raw("GET", urllib.parse.urlparse(u).path + "?figure=fig/x.js").text


@journey("Share")
def housekeeping_endpoints(s):
    a = s.client(); assert a.call("health").json["ok"] is True; assert a.call("me").json["role"] == "owner"
    i = a.new("One")["id"]; f = a.call("files.put", 200, raw=b"one", doc=i, path="n/a.txt").json; a.call("files.put", 200, raw=b"two", doc=i, path="n/a.txt", query={"base_sha": f["sha256"]})
    a.call("files.put", 409, raw=b"three", doc=i, path="n/a.txt", query={"base_sha": f["sha256"]}); assert a.call("files.get", doc=i, path="n/a.txt").body == b"two"
    k = a.call("tokens.create", 201, {"name": "Mine", "role": "edit"}).json; b = s.client(k["token"]); assert b.call("me").json["kind"] == "agent"
    assert k["token"] not in a.call("tokens.list").text; assert b.call("collections.list").json["collections"] == []; b.call("connectors.list", 403)
    a.call("tokens.revoke", token=k["id"]); b.call("me", 401)
    assert a.call("page.get", doc=i).json["slug"] is None; a.call("page.put", 200, {}, doc=i); g = a.call("page.get", doc=i).json; assert g["audience"] == "owner" and g["version"] == a.doc(i)["version"]
    a.call("connectors.delete", 404, connector="nope")


def outline_zip():
    png = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="); b = io.BytesIO(); z = zipfile.ZipFile(b, "w")
    for n, t in {"Engineering/Handbook.md": "# Handbook\n\nSee [Onboarding](./Handbook/Onboarding.md) and [Rota](../Operations/On%20Call.md).\n\n![diagram](uploads/a/b/diagram.png \" =100x50\")\n\n:::info\nRead me\n:::\n",
                 "Engineering/Handbook/Onboarding.md": "# Onboarding\n\nBack to [Handbook](../Handbook.md).\n", "Operations/On Call.md": "# On Call\n\n- [ ] Pager\n- [x] Phone\n"}.items(): z.writestr(n, t)
    z.writestr("Engineering/uploads/a/b/diagram.png", png); z.close(); return b.getvalue(), png


@journey("Own the output")
def outline_import_twice(s):
    a = s.client(); z, png = outline_zip()
    r1 = a.call("import", 200, raw=z, headers={"Content-Type": "application/zip"}).json; assert (r1["documents"], r1["created"], r1["collections"], r1["assets"], r1["asset_bytes"], r1["links_rewritten"]) == (3, 3, 2, 1, len(png), 3), r1
    r2 = a.call("import", 200, raw=z, headers={"Content-Type": "application/zip"}).json; assert (r2["created"], r2["unchanged"]) == (0, 3), r2
    ds = {d["title"]: d for d in a.call("docs.list").json["docs"]}; assert len(ds) == 3 and ds["Onboarding"]["parent_id"] == ds["Handbook"]["id"]
    h = a.doc(ds["Handbook"]["id"]); assert "/d/" + ds["Onboarding"]["id"] in h["text"] and "/d/" + ds["On Call"]["id"] in h["text"]
    assert a.call("files.get", doc=h["id"], path=h["files"][0]["path"]).body == png
    a.write(h["id"], h["text"] + "\nmy own addition"); r3 = a.call("import", 200, raw=z, headers={"Content-Type": "application/zip"}).json
    assert "my own addition" in a.doc(h["id"])["text"] and r3["updated"] == 0


@journey("Own the output")
def archive_restores_into_clean_storage(s):
    a = s.client(); d = a.new(ESSAY); i = d["id"]; a.call("files.batch", 200, {"files": [{"path": "x.bin", "content_base64": base64.b64encode(bytes(range(256))).decode()}]}, doc=i)
    l, t = a.link(i); s.client(t, "Ada").call("reviews.create", 201, {"base_version": 1, "summary": "Kept", "comments": [{"body": "c", "quote": "Every harbour"}]}, doc=i); a.write(i, ESSAY + "\nv3")
    z = a.call("archive").body; assert t.encode() not in z and OWNER.encode() not in z and all(t.encode() not in zipfile.ZipFile(io.BytesIO(z)).read(n) for n in zipfile.ZipFile(io.BytesIO(z)).namelist())
    f = os.path.join(tempfile.mkdtemp(), "a.zip"); open(f, "wb").write(z); n = SUT(); r = n.cli("restore", f); assert r.returncode == 0, r.stderr
    n.start(); b = n.client()
    try:
        assert b.doc(i)["text"] == a.doc(i)["text"] and b.doc(i, version=1)["text"] == ESSAY and b.call("files.get", doc=i, path="x.bin").body == bytes(range(256))
        assert b.feedback(i)["reviews"][0]["summary"] == "Kept" and b.call("history", doc=i).json["version"] == a.call("history", doc=i).json["version"]
        n.client(t).call("docs.get", 401, doc=i); n.stop(); assert n.cli("restore", f).returncode != 0, "restore overwrote existing data"
    finally: n.stop()


@journey("Own the output")
def exported_site_is_public_and_standalone(s):
    a = s.client(); d = a.new("# Doubling\n\nProse with $x^2$.\n\n![Doubling](fig/a.js)\n\n![Cube](fig/c.js)\n"); i = d["id"]
    a.call("files.batch", 200, {"files": [{"path": "fig/a.js", "content": FIG}, {"path": "fig/scale.js", "content": "export const scale = x => x * 2;"}, {"path": "fig/c.js", "content": "import * as THREE from 'three';\nexport default root => { root.dataset.rev = THREE.REVISION }"}]}, doc=i)
    _, t = a.link(i, label="SECRETLABEL"); s.client(t, "REVIEWERNAME").call("reviews.create", 201, {"base_version": 2, "summary": "SECRETSUMMARY", "comments": [{"body": "SECRETCOMMENT", "quote": "Prose"}], "proposals": [{"edits": [{"quote": "Prose", "replace": "SECRETPROPOSAL"}]}]}, doc=i)
    z = zipfile.ZipFile(io.BytesIO(a.call("export", doc=i, query={"format": "site"}).body)); names = z.namelist(); assert "index.html" in names
    blob = b"\n".join(n.encode() + z.read(n) for n in names)
    for bad in ("SECRET", "REVIEWERNAME", t, i, s.url): assert bad.encode() not in blob, bad
    html = z.read("index.html").decode(); assert "<math" in html and not re.search(r'(?:src|href)="(?:/|https?:)', html), re.search(r'(?:src|href)="(?:/|https?:)[^"]*', html)
    for ref in re.findall(r'(?:src|href)="(?!#|data:)([^"]+)"', html): assert ref.split("?")[0].removeprefix("./") in names, ref
    m = zipfile.ZipFile(io.BytesIO(a.call("export", doc=i, query={"format": "markdown"}).body)); assert "fig/scale.js" in " ".join(m.namelist()) and any(n.endswith(".md") for n in m.namelist())


SAME = "The sea answers late."


def whose(text, at):
    """The first word of the paragraph a position falls in."""
    return None if at is None else text[text.rfind("\n", 0, at) + 1:].split()[0].strip(".")


@journey("Review")
def look_alikes_never_take_feedback(s):
    a = s.client(); names = ["Harbour", "Kettle", "Lantern"]
    shapes = [lambda n: f"{n} opens the day. {SAME} Then {n} closes.", lambda n: f"{n}. {SAME}"]
    for shape in shapes:
        ps = {n: shape(n) for n in names}; start = "\n\n".join(ps[n] for n in names)
        for own in names:
            for order in itertools.chain(itertools.permutations(names), itertools.permutations([n for n in names if n != own]), itertools.permutations([n for n in names if n != "Kettle"])):
                if list(order) == names: continue
                d = a.new(start)["id"]; a.call("threads.create", 201, {"body": own, "quote": SAME, "occurrence": names.index(own) + 1, "base_version": 1}, doc=d)
                text = "\n\n".join(ps[n] for n in order); a.write(d, text); g = a.feedback(d)["threads"][0]["anchor"]
                assert whose(text, g["from"]) in (own, None), (own, order, g)
                if own in order: assert g["from"] is not None, ("followed its paragraph nowhere", own, order, g)
                a.call("revert", 200, {"version": 1}, doc=d); g = a.feedback(d)["threads"][0]["anchor"]; assert whose(start, g["from"]) in (own, None), ("restore", own, order, g)
    # Whole paragraphs that repeat under different headings.
    d = a.new(f"# Harbour\n\n{SAME}\n\n# Kettle\n\n{SAME}\n")["id"]; a.call("threads.create", 201, {"body": "h", "quote": SAME, "occurrence": 1}, doc=d)
    a.write(d, f"# Kettle\n\n{SAME}\n\n# Harbour\n\n{SAME}\n"); g = a.feedback(d)["threads"][0]["anchor"]; assert g["from"] is None or g["from"] > 30, g
    # A suggestion and a merge follow the same rule.
    x, y = f"Harbour. {SAME}", f"Kettle. {SAME}"; d = a.new(x + "\n\n" + y)["id"]
    a.call("reviews.create", 201, {"base_version": 1, "summary": "s", "proposals": [{"edits": [{"quote": SAME, "prefix": "Harbour. ", "replace": "High tide is at six."}]}]}, doc=d); a.write(d, y + "\n\n" + x)
    p = a.feedback(d)["proposals"][0]; r = a.call("proposals.decide", 200 if p["state"] == "clean" else 409, {"decision": "accept"}, doc=d, proposal=p["id"]); assert y in a.doc(d)["text"], a.doc(d)["text"]
    d = a.new(x + "\n\n" + y)["id"]; a.write(d, y + "\n\n" + x); body = {"text": x.replace("late", "early") + "\n\n" + y, "base_version": 1, "merge": True}
    try: a.call("docs.write", 409, body, doc=d)
    except AssertionError: assert "Harbour. The sea answers early." in a.doc(d)["text"] and y in a.doc(d)["text"], a.doc(d)["text"]
    # The sibling is cut and pasted while the original is gone.
    d = a.new("One. It was so.\n\nTwo. It was so.\n\nEnd.")["id"]; a.call("reviews.create", 201, {"base_version": 1, "summary": "s", "proposals": [{"edits": [{"quote": "It was so.", "occurrence": 1, "replace": "FIX"}]}]}, doc=d)
    for k, u in enumerate(([4, [11], 23], [6, [17], 4], [10, [0, "", "", "Two. It was so."]])): a.call("updates.push", 200, {"version": k + 1, "client_id": "e", "updates": [u]}, doc=d)
    p = a.feedback(d)["proposals"][0]; assert p["state"] == "conflict", p; a.call("proposals.decide", 409, {"decision": "accept"}, doc=d, proposal=p["id"])
    # Words an insertion was placed after have changed.
    d = a.new("The moon is made of rock.\n\nEnd.")["id"]; a.call("reviews.create", 201, {"base_version": 1, "summary": "s", "proposals": [{"insert_after": "The moon is made of rock.", "edits": [{"replace": " (Samples prove it.)"}]}]}, doc=d)
    a.write(d, "The moon is made of cheese.\n\nEnd."); p = a.feedback(d)["proposals"][0]; assert p["state"] == "stale", p["state"]; assert a.call("proposals.decide", 409, {"decision": "accept"}, doc=d, proposal=p["id"]).json["error"]["code"] == "needs_reconciliation"


@journey("Write without losing work")
def every_retry_replays(s):
    a = s.client(); d = a.new("first")["id"]; col = a.call("collections.create", 201, {"name": "C"}).json["id"]
    def twice(ep, body, other, count=None, raw=False, **path):
        send = lambda b: a.call(ep, None, **({"raw": b.encode()} if raw else {"body": b}), key="k-" + ep, **path)
        r1, n = send(body), count and count(); r2 = send(body); assert r1.status == r2.status and r1.body == r2.body and r2.headers.get("idempotency-replayed") == "true", (ep, r1.text, r2.text)
        assert not count or count() == n, ep
        r3 = a.call(ep, 409, **({"raw": other.encode()} if raw else {"body": other}), key="k-" + ep, **path); assert r3.json["error"]["code"] == "idempotency_mismatch", (ep, r3.text)
        return r1.json
    v = lambda: a.doc(d)["version"]
    twice("docs.create", {"text": "made once"}, {"text": "other"}, lambda: len(a.call("docs.list").json["docs"]))
    twice("collections.create", {"name": "D"}, {"name": "E"}, lambda: len(a.call("collections.list").json["collections"]))
    twice("links.create", {"role": "view"}, {"role": "edit"}, lambda: len(a.call("links.list", doc=d).json["links"]), doc=d)
    twice("tokens.create", {"name": "t", "role": "view"}, {"name": "t", "role": "edit"}, lambda: len(a.call("tokens.list").json["tokens"]))
    twice("docs.write", {"text": "second", "base_version": 1}, {"text": "third", "base_version": 2}, v, doc=d)
    twice("updates.push", {"version": 2, "client_id": "c", "updates": [[6, [0, "!"]]]}, {"version": 3, "client_id": "c", "updates": [[7, [0, "?"]]]}, v, doc=d)
    twice("files.put", "old", "other", v, raw=True, doc=d, path="a.txt"); a.call("files.put", 200, raw=b"newer work", doc=d, path="a.txt")
    a.call("files.put", 200, raw=b"old", key="k-files.put", doc=d, path="a.txt"); assert a.call("files.get", doc=d, path="a.txt").body == b"newer work"
    # A restore that is retried must not take back what was written after it.
    a.call("revert", 200, {"version": 1}, key="R", doc=d); a.write(d, "first plus an hour of writing"); a.call("revert", 200, {"version": 1}, key="R", doc=d); assert a.doc(d)["text"] == "first plus an hour of writing"
    # Twelve at once are still one, and a restart does not forget.
    ids = []; ts = [threading.Thread(target=lambda: ids.append(s.client().call("docs.create", None, {"text": "race"}, key="race").json["id"])) for _ in range(12)]; [t.start() for t in ts]; [t.join() for t in ts]; assert len(ids) == 12 and len(set(ids)) == 1, ids
    s.restart(hard=True); assert s.client().call("docs.create", 201, {"text": "race"}, key="race").json["id"] == ids[0]
    # Another person's key is another key.
    t = a.call("tokens.create", 201, {"name": "B", "role": "edit"}).json["token"]; assert s.client(t).call("docs.create", 201, {"text": "race"}, key="race").json["id"] != ids[0]
    # Over MCP, a request_id used for other words is refused, never reported as a success.
    m, n = mcp(s, "/mcp", a.call("tokens.create", 201, {"name": "A", "role": "edit"}).json["token"]), mcp(s, "/mcp", t)
    assert not m("create_document", text="Agent one words", request_id="draft0001")[0]; assert not m("create_document", text="Agent one words", request_id="draft0001")[0]; e, said = n("create_document", text="Agent two words", request_id="draft0001"); assert e, said


@journey("Share")
def access_ends_and_says_nothing_extra(s):
    a = s.client(); d = a.new("A shared draft. Nine weeks.")["id"]; l, t = a.link(d, "view"); _, c = a.link(d); r = s.client(c, "SECRETREV", "agent"); r.call("reviews.create", 201, {"base_version": 1, "summary": "SECRETSUM", "comments": [{"quote": "Nine weeks.", "body": "SECRETBODY"}], "proposals": [{"summary": "SECRETPS", "edits": [{"quote": "Nine", "replace": "Ten"}]}]}, doc=d)
    g = s.client(t); st = Stream(g, d); a.call("proposals.decide", 200, {"decision": "accept"}, doc=d, proposal=a.feedback(d)["proposals"][0]["id"]); st.wait("update")
    inv = s.raw("GET", "/s/" + t, headers={"Accept": "*/*"}).text; seen = json.dumps([st.events, g.call("updates.pull", doc=d, query={"since": 0}).json, g.call("history", doc=d).json, g.call("docs.get", doc=d).json, inv]); assert "SECRET" not in seen and "open_feedback" not in seen, re.findall(".{60}SECRET.{30}|.{40}open_feedback.{10}", seen); g.call("feedback", 403, doc=d); assert "/feedback" not in inv
    # Streams over MCP end with the access, like any other.
    def listen(path, token=None):
        h = {"Accept": "application/json, text/event-stream", "Content-Type": "application/json", "MCP-Protocol-Version": "2025-06-18", **({"Authorization": "Bearer " + token} if token else {})}
        q = s.raw("POST", path, json.dumps({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "x", "version": "1"}}}).encode(), h); h["Mcp-Session-Id"] = q.headers["mcp-session-id"]; s.raw("POST", path, b'{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}', h)
        k = http.client.HTTPConnection("127.0.0.1", s.port, timeout=8); k.request("GET", path, headers=h); x = k.getresponse(); assert x.status == 200, x.status; done = threading.Event()
        def drain():
            try:
                while x.read1(4096): pass
            except OSError: return
            done.set()
        threading.Thread(target=drain, daemon=True).start(); return done
    tk = a.call("tokens.create", 201, {"name": "T", "role": "view"}).json; one, two = listen(f"/s/{t}/mcp"), listen("/mcp", tk["token"]); time.sleep(.3); assert not one.is_set() and not two.is_set()
    a.call("links.revoke", doc=d, link=l["id"]); a.call("tokens.revoke", token=tk["id"]); assert one.wait(5) and two.wait(5), "an MCP stream outlived its access"
    # A preview address ends with the reach that made it.
    col = a.call("collections.create", 201, {"name": "A"}).json["id"]; e = a.new("In A.", collection_id=col)["id"]; o = a.new("Outside A.")["id"]; k = s.client(a.call("tokens.create", 201, {"name": "K", "role": "edit", "collection_id": col}).json["token"])
    u = urllib.parse.urlparse(k.call("render", 200, {}, doc=e).json["url"]).path; assert s.raw("GET", u).status == 200; a.call("docs.patch", 200, {"collection_id": None}, doc=e); k.call("docs.get", 404, doc=e); assert s.raw("GET", u).status in (401, 403, 404)
    x, y = k.call("docs.create", 400, {"text": "q", "parent_id": o}).json, k.call("docs.create", 400, {"text": "q", "parent_id": "nosuchdoc1"}).json; assert x == y, (x, y)


@journey("Access")
def refusals_are_clear(s):
    a = s.client(); d = a.new("wave \U0001F30A end")["id"]
    a.call("updates.push", 200, raw=b'{"version":1,"client_id":"c","updates":[[6,[1,"\\udf08"],4]]}', headers={"Content-Type": "application/json"}, doc=d); assert a.doc(d)["text"] == "wave \U0001F308 end"
    assert a.call("updates.push", 400, {"version": 2, "client_id": "c", "updates": [[6, [0, "x"], 5]]}, doc=d).json["error"]["code"] == "bad_changes"; assert a.doc(d)["version"] == 2
    a.call("threads.create", 422, {"body": "b", "from": 6, "to": 8, "base_version": 2}, doc=d)
    for caps in ({"comments": 0}, {"comments": ""}, {"assets": []}, {"room": {}}, {"db": "yes"}, {"nonsense": True}, {"connectors": True}): a.call("page.put", 400, {"audience": "anyone", "capabilities": caps}, doc=d)
    for ex in (0, -5, 10**10, 10**18): a.call("links.create", 400, {"role": "view", "expires_in": ex}, doc=d); a.call("tokens.create", 400, {"name": "x", "role": "view", "expires_in": ex})
    a.call("tokens.create", 400, {"name": "x", "role": "edit", "collection_id": "nosuchcol1"})
    for m, p, st in (("GET", "/api/v1/nothing", 404), ("PATCH", "/api/v1/me", 405), ("DELETE", "/api/v1/docs", 405), ("GET", "/api/v2/docs", 404)): r = s.raw(m, p, headers=a.headers()); assert r.status == st and r.json["error"]["code"] and "json" in r.headers["content-type"], (m, p, r.status, r.text)
    def zipped(*entries):
        b = io.BytesIO(); z = zipfile.ZipFile(b, "w")
        with warnings.catch_warnings():
            warnings.simplefilter("ignore"); [z.writestr(n, x) for n, x in entries]
        z.close(); return b.getvalue()
    a.call("import", 400, raw=zipped(("a/x.md", "one"), ("a/x.md", "two"))); r = a.call("import", 200, raw=zipped(("a/y.md", b"caf\xe9 now"))).json; assert r["warnings"], r
    # Notes to oneself stay out of what is published.
    e = a.new("Out loud.\n\n<!-- NOTETOSELF block -->\n\nInline <!-- NOTETOSELF inline --> note.\n\n```html\n<!-- shown in code -->\n```\n")["id"]; page = a.call("page.put", 200, {"audience": "anyone"}, doc=e).json; u = json.loads(s.raw("POST", f"/api/v1/pages/{page['slug']}/session", b"{}", {"Content-Type": "application/json", "X-Exemplar-Visitor": "v" * 32}).text)["render_url"]
    html = s.raw("GET", urllib.parse.urlparse(u).path).text; z = zipfile.ZipFile(io.BytesIO(a.call("export", doc=e, query={"format": "site"}).body)); assert "NOTETOSELF" not in html and "shown in code" in html and "NOTETOSELF" not in z.read("index.html").decode()


@journey("Review")
def repeats_stay_with_their_surroundings(s):
    a = s.client()
    def start(parts, own, quote):
        d = a.new("\n\n".join(parts))["id"]; n = "\n\n".join(parts[:parts.index(own)]).count(quote) + 1
        a.call("reviews.create", 201, {"base_version": 1, "summary": "s", "comments": [{"quote": quote, "occurrence": n, "body": "c"}], "proposals": [{"edits": [{"quote": quote, "occurrence": n, "replace": "FIX"}]}]}, doc=d); return d
    def judge(d, own, quote, parts, must):
        """Feedback is on its own part, or nowhere. Accepting changes its own part, or is refused."""
        text = "\n\n".join(parts); f = a.feedback(d); at = f["threads"][0]["anchor"]["from"]; lo = text.find(own) if own in parts else None
        if at is not None: assert lo is not None and lo <= at < lo + len(own), ("on a look-alike", own, parts, f["threads"][0]["anchor"])
        elif must: raise AssertionError(("lost although its part is intact", own, parts, f["threads"][0]["anchor"]))
        pr = f["proposals"][0]; r = s.raw("POST", f"/api/v1/docs/{d}/proposals/{pr['id']}/decision", b'{"decision":"accept"}', {**a.headers(), "Content-Type": "application/json"})
        if r.status == 200: assert own in parts and a.doc(d)["text"] == "\n\n".join(p.replace(quote, "FIX", 1) if p == own else p for p in parts), (own, parts, a.doc(d)["text"])
        else: assert r.status == 409, r.text
    S = "The sea answers late."; names = ["Ann", "Bob", "Cid"]
    shapes = [("Status: open", lambda n: f"Status: open\nOwner: {n}"), ("Yes.", lambda n: f"**Did {n} go?**\n\nYes."), ("}", lambda n: f"write_{n.lower()}()\n}}"), ("Notes", lambda n: f"## Notes\n\nAbout {n} and what {n} said by the harbour."), (S, lambda n: f"## {n}\n\n{S}"), ("not done", lambda n: f"- {n}\n  - [ ] not done"), ("return None", lambda n: f"def {n.lower()}():\n    return None"), (S, lambda n: f"{n}. {S}")]
    for quote, shape in shapes:
        ps = [shape(n) for n in names]
        for own in ps:
            for k in (2, 3):
                for new in itertools.permutations(ps, k):
                    if list(new) == ps: continue
                    d = start(ps, own, quote); a.write(d, "\n\n".join(new)); judge(d, own, quote, list(new), own in new)
        # Two reorders in a row, and a merge.
        for own in ps:
            d = start(ps, own, quote); a.write(d, "\n\n".join([ps[1], ps[2], ps[0]])); a.write(d, "\n\n".join([ps[0], ps[2], ps[1]])); judge(d, own, quote, [ps[0], ps[2], ps[1]], True)
            d = start(ps, own, quote); a.write(d, "\n\n".join(ps + ["The end."])); r = s.raw("PUT", f"/api/v1/docs/{d}/content", json.dumps({"base_version": 1, "merge": True, "text": "\n\n".join([ps[1], ps[0], ps[2]])}).encode(), {**a.headers(), "Content-Type": "application/json"})
            if r.status == 200: judge(d, own, quote, a.doc(d)["text"].split("\n\n") if "\n\n" not in ps[0] else [ps[1], ps[0], ps[2], "The end."], False)
    # Words that were there before the cut are never claimed, whoever makes the cut and whatever is typed near them.
    ps = [f"Ann. {S}", f"Bob. {S}"]; more = ps + [f"Cid. {S}"]; d = start(ps, ps[0], S); a.write(d, "\n\n".join(more)); a.write(d, "\n\n".join(more[1:])); judge(d, ps[0], S, more[1:], False)
    d = a.new("- Harbour: check twice\n- Violin: check twice\nEnd")["id"]; a.call("threads.create", 201, {"quote": "check twice", "occurrence": 2, "body": "c"}, doc=d)
    for k, u in enumerate(([23, [22], 3], [[23], 3], [[0, "- Harbour: check twice", ""], 3], [10, [0, " "], 16])): a.call("updates.push", 200, {"version": k + 1, "client_id": "e", "updates": [u]}, doc=d)
    assert a.doc(d)["text"] == "- Harbour:  check twice\nEnd"; g = a.feedback(d)["threads"][0]["anchor"]; assert g["from"] is None, g
    # Told apart by the lines below, under one title. With blank lines between, it is right or says so.
    for sep in ("\n", "\n\n"):
        ps = [f"Status: open{sep}Owner: {n}" for n in names]
        for own in ps:
            for new in itertools.chain(itertools.permutations(ps), itertools.permutations(ps, 2)):
                if list(new) != ps: d = start(["# Tasks"] + ps, own, "Status: open"); a.write(d, "\n\n".join(("# Tasks",) + new)); judge(d, own, "Status: open", ["# Tasks", *new], sep == "\n" and own in new)
    # Adding or removing one leaves the rest alone.
    ps = [f"**Did {n} go?**\n\nYes." for n in names]
    for own, new in ((ps[0], [ps[0], ps[2]]), (ps[0], [ps[0], "**Did Zed go?**\n\nYes.", *ps[1:]]), (ps[2], ps[1:])): d = start(ps, own, "Yes."); a.write(d, "\n\n".join(new)); judge(d, own, "Yes.", new, True)
    # Cut and pasted twice.
    d = a.new("x" * 26 + "\nBob. " + S + "\nEnd.")["id"]; a.call("threads.create", 201, {"quote": S, "body": "c"}, doc=d); v = 1
    for _ in range(3):
        for u in ([27, [27], 4], [27, [0, "Bob. " + S, ""], 4]): v = a.call("updates.push", 200, {"version": v, "client_id": "e", "updates": [u]}, doc=d).json["version"]
        g = a.feedback(d)["threads"][0]["anchor"]; assert g["from"] == 32, g
    # What it says now is what the draft says now.
    d = a.new("A fee of 100 dollars.")["id"]; a.call("threads.create", 201, {"quote": "fee of 100 dollars", "body": "c"}, doc=d)
    for n in (900, 500): a.write(d, f"A fee of {n} dollars.")
    assert a.feedback(d)["threads"][0]["anchor"]["current"] == "fee of 500 dollars"
    # An edit with nothing to aim at is refused.
    for e in ({"prefix": "nowhere", "replace": "x"}, {"quote": "", "suffix": "nowhere", "replace": "x"}): a.call("reviews.create", 422, {"base_version": 3, "summary": "s", "proposals": [{"edits": [e]}]}, doc=d)


@journey("Share")
def every_way_out_ends_access(s):
    a = s.client(); col = a.call("collections.create", 201, {"name": "A"}).json["id"]
    def token(): return s.client(a.call("tokens.create", 201, {"name": "K", "role": "edit", "collection_id": col}).json["token"])
    def quiet(st, d):
        a.write(d, a.doc(d)["text"] + " SECRETAFTER"); assert st.closed.wait(4), "still open"; assert "SECRETAFTER" not in json.dumps(st.events), st.events
    for out in ("moved", "trashed", "collection"):
        d = a.new("In A.", collection_id=col)["id"]; k = token(); st = Stream(k, d); st.wait("hello")
        if out == "moved": a.call("docs.patch", 200, {"collection_id": None}, doc=d)
        elif out == "trashed": a.call("docs.trash", 200, doc=d); a.call("docs.recover", 200, doc=d); a.call("docs.patch", 200, {"collection_id": None}, doc=d)
        else: a.call("collections.delete", collection=col)
        quiet(st, d)
    # The author's own sign-in, on a stream and on a preview address.
    code = urllib.parse.urlparse(s.cli("login-link").stdout.strip()).path; h = {"Origin": s.url, "Content-Type": "application/json"}; r = s.raw("POST", code, b"", h); ck = r.headers["set-cookie"].split(";")[0]; me = {"Cookie": ck, **h}
    d = a.new("Mine.")["id"]; assert s.raw("GET", "/api/v1/me", headers=me).status == 200; u = urllib.parse.urlparse(s.raw("POST", f"/api/v1/docs/{d}/render", b"{}", me).json["url"]).path; assert s.raw("GET", u).status == 200
    class Me:
        sut = s
        def headers(_): return {"Cookie": ck}
    st = Stream(Me(), d); st.wait("hello"); s.raw("POST", "/auth/logout", b"", me); assert s.raw("GET", "/api/v1/me", headers=me).status == 401; quiet(st, d); assert s.raw("GET", u).status in (401, 403, 404), "a preview outlived the sign-in that made it"
    # A page whose audience narrows.
    pg = a.call("page.put", 200, {"audience": "anyone", "capabilities": {"db": True, "room": True}}, doc=d).json["slug"]; k = http.client.HTTPConnection("127.0.0.1", s.port, timeout=5); k.request("GET", f"/api/v1/pages/{pg}/events?client=c", headers={"X-Exemplar-Visitor": "v9"}); x = k.getresponse(); got = b""
    while b"hello" not in got: got += x.read1(4096)
    a.call("page.put", 200, {"audience": "owner"}, doc=d); assert page_call(s, pg, "db/notes/a", "PUT", {"t": "SECRETAFTER"}, token=OWNER).status == 200; got += x.read(); assert b"notes/a" not in got, got
    # A retry is checked like any request.
    col = a.call("collections.create", 201, {"name": "B"}).json["id"]; d = a.new("In B.", collection_id=col)["id"]; k = token(); b = {"text": "Changed.", "base_version": 1}; k.call("docs.write", 200, b, doc=d, key="w1"); a.call("docs.patch", 200, {"collection_id": None}, doc=d); k.call("docs.write", 404, b, doc=d, key="w1")
    # Nothing about what lies outside.
    o = a.new("Outside.")["id"]; d = a.new("Child.", parent_id=o)["id"]; r = s.raw("PATCH", f"/api/v1/docs/{d}", json.dumps({"parent_id": o}).encode(), {**a.headers(), "Content-Type": "application/json"}); e = a.new("Kid.", collection_id=col)["id"]; kid = k.call("docs.get", 200, doc=e).json; assert kid["parent_id"] is None
    # A reviewer who also edited stays unnamed to someone who may only view.
    d = a.new("Shared.")["id"]; _, w = a.link(d, "edit", label="SECRETLABEL"); s.client(w, "SECRETNAME", "agent").write(d, "Shared again.", 1); v = s.client(a.link(d, "view")[1]); seen = json.dumps([v.call("history", doc=d).json, v.call("updates.pull", doc=d, query={"since": 0}).json]); assert "SECRET" not in seen and "A collaborator" in seen, seen
    # Refuse rather than guess.
    for b in ({"name": "x", "role": "edit", "colection_id": col}, ): a.call("tokens.create", 400, b)
    assert a.call("tokens.create", 201, {"name": "x", "role": "view", "expires_at": "2030-01-01T00:00:00Z"}).json["expires_at"].startswith("2030"); a.call("tokens.create", 400, {"name": "x", "role": "view", "expires_at": "2001-01-01T00:00:00Z"})
    a.call("docs.write", 400, raw=b'{"text":"caf\xe9","base_version":2}', headers={"Content-Type": "application/json"}, doc=d); a.call("updates.push", 400, raw=b'{"version":2,"client_id":"x\\ud83c","updates":[[0,[0,"!"],13]]}', headers={"Content-Type": "application/json"}, doc=d)
    a.call("docs.write", 400, raw=b'{"text":"half \\ud83c here","base_version":2}', headers={"Content-Type": "application/json"}, doc=d)


@journey("Shared pages are capable")
def pages_publish_only_what_they_use(s):
    a = s.client(); d = a.new("---\ntitle: Tides <!-- NOTESELF1 -->\ndescription: d <!-- NOTESELF5 --> e\n---\n\n## Results <!-- NOTESELF2 -->\n\n![F](fig/a.js)\n\nSee [the data](data/table.csv \"t <!-- NOTESELF6 -->\") ![l <!-- NOTESELF7 -->](a.png \"t <!-- NOTESELF8 -->\").\n\n![m](b.png \"u <!-- NOTESELF9 -->\")\n")["id"]
    a.call("files.batch", 200, {"files": [{"path": "fig/a.js", "content": "import { k } from './k.js';\nexport default async (root, ctx) => { root.textContent = k + await (await fetch(ctx.url('data/more.json'))).text() }"}, {"path": "fig/k.js", "content": "export const k = 1"}, {"path": "data/table.csv", "content": "a,b"}, {"path": "data/more.json", "content": "{}"}, {"path": "private-notes.txt", "content": "NOTESELF3"}, {"path": "src/old.md", "content": "NOTESELF4"}]}, doc=d)
    pg = a.call("page.put", 200, {"audience": "anyone", "capabilities": {"db": True, "assets": True, "comments": True}}, doc=d).json; q = page_call(s, pg["slug"], "session", "POST", {}); base = urllib.parse.urlparse(q.json["render_url"]).path; html = s.raw("GET", base).text; shell = s.raw("GET", "/p/" + pg["slug"]).text
    z = zipfile.ZipFile(io.BytesIO(a.call("export", doc=d, query={"format": "site"}).body)); names = z.namelist(); alltext = html + shell + q.text + z.read("index.html").decode() + pg["slug"]
    for n in ("NOTESELF", "noteself", "private-notes", "old.md"): assert n not in alltext, n
    for f, ok in (("data/table.csv", True), ("data/more.json", True), ("private-notes.txt", False), ("src/old.md", False)): assert (s.raw("GET", base + f).status == 200) == ok and (f in names) == ok, (f, names)
    # A late retry never puts old data back.
    def put(b, key): return s.raw("PUT", f"/api/v1/pages/{pg['slug']}/db/n/one", json.dumps(b).encode(), {"X-Exemplar-Visitor": "v1", "Content-Type": "application/json", "Idempotency-Key": key})
    assert put({"t": 1}, "a").status == 200 and put({"t": 2}, "b").status == 200; r = put({"t": 1}, "a"); assert r.status == 200 and r.headers.get("idempotency-replayed") == "true" and page_call(s, pg["slug"], "db/n/one").json["data"] == {"t": 2}; assert put({"t": 3}, "a").status == 409
    for _ in range(2): r = s.raw("POST", f"/api/v1/pages/{pg['slug']}/assets?name=a.txt", b"x", {"X-Exemplar-Visitor": "v1", "Idempotency-Key": "z"})
    assert len(page_call(s, pg["slug"], "assets").json["assets"]) == 1
    t = [a.call("threads.create", None, {"body": "one"}, doc=d, key="t1") for _ in range(2)]; assert t[1].status == 200 and t[1].json["replayed"] is True and t[1].headers.get("idempotency-replayed") == "true"
    # Files that could not be unpacked are never accepted.
    a.call("files.batch", 400, {"files": [{"path": "data", "content": "x"}]}, doc=d); a.call("files.batch", 400, {"files": [{"path": "private-notes.txt/b", "content": "x"}]}, doc=d); a.call("files.batch", 400, {"files": [{"path": "_x/a.js", "content": "x"}]}, doc=d)


@journey("Interactive work")
def folded_sections_hold_markdown(s):
    a = s.client()
    def page(text, files=None):
        d = a.new(text)["id"]
        if files: a.call("files.batch", 200, {"files": files}, doc=d)
        h = zipfile.ZipFile(io.BytesIO(a.call("export", doc=d, query={"format": "site"}).body)).read("index.html").decode()
        return h[h.index("<main"):h.index("</main>")]
    fold = lambda body, head="<details>\n<summary>How it's <em>done</em></summary>": f"# T\n\nBefore.\n\n{head}\n\n{body}\n</details>\n\nAfter **all**.\n"
    def inside(h): i = h.index("<details"); return h[i:h.rindex("</details>")], h[h.rindex("</details>"):]
    h, after = inside(page(fold("A **bold** claim about $x^2$, ==marked==.[^1]\n\n$$\n\\frac{a}{b}\n$$\n\n- one\n- two\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n\n:::info\nCallout.\n:::\n\n![Tide](fig/a.js)\n\n<details>\n<summary>Deeper</summary>\n\n*Nested* $y$\n\n</details>\n\nStill *in*.\n\n[^1]: Footnote."), [{"path": "fig/a.js", "content": "export default r => { r.textContent = 'ok' }"}]))
    for want in ("<summary>How it's <em>done</em></summary>", "<strong>bold</strong>", "<mark>marked</mark>", "<mfrac>", "<li>one</li>", "<td>1</td>", 'class="callout info"', "figure-root", "<summary>Deeper</summary>", "<em>Nested</em>", "Still <em>in</em>."): assert want in h, (want, h)
    assert h.count("<math") >= 3 and "$" not in h and h.count("<details") == 2 and h.count("</details>") == 1 and "**" not in h, h
    assert "<strong>all</strong>" in after and "Footnote." in after, after
    # No summary, attributes, a last line that also closes, and a closing tag that is only shown.
    assert "<em>it</em>" in inside(page(fold("Read *it*.", "<details open class=\"x\">")))[0]
    h, after = inside(page("# T\n\n<details>\n<summary>S</summary>\n\nEnds *here*.</details>\n\nAfter **all**.")); assert "<em>here</em>" in h and "<strong>all</strong>" in after
    h, after = inside(page(fold("Write `</details>` or:\n\n```html\n</details>\n```\n\nThen *stop*."))); assert "<em>stop</em>" in h and "<strong>all</strong>" in after and re.sub("<[^>]+>", "", h).count("&lt;/details&gt;") == 2, h
    # Left as HTML, exactly as before.
    for raw in ("<details>\n<summary>S</summary>\n<p>Keep **this** and $x$</p>\n\n<p>and *this*</p>\n</details>", "<details><summary>S</summary>Keep **this**</details>", "<div>\n\nKeep **this**\n\n</div>"): assert raw in page("# T\n\n" + raw + "\n\nAfter.\n"), raw
    h = page("# T\n\n<details>\n<summary>S</summary>\n\nNever **closed**.\n"); assert "<strong>closed</strong>" in h and "S</summary>" in h


import coordination
coordination.register(journey)
import projects
projects.register(journey)
import orders
orders.register(journey)
import oauth
oauth.register(journey)
import subscriptions
subscriptions.register(journey)
import discussions
discussions.register(journey)
import filing
filing.register(journey)
import live
live.register(journey)
import attachments
attachments.register(journey)

def main():
    flt = sys.argv[1] if len(sys.argv) > 1 else ""; res = []; ok = True
    for outcome, f in J:
        if flt not in f.__name__: continue
        s = SUT(); t0 = time.time()
        try: s.start(); f(s); st = "PASS"; msg = ""
        except Exception as e: st, ok = "FAIL", False; tb = traceback.extract_tb(e.__traceback__); msg = " | ".join(f"{os.path.basename(x.filename)}:{x.lineno}" for x in tb[-3:]) + f" {type(e).__name__}: {str(e)[:600]}"
        finally: s.stop()
        res.append({"journey": f.__name__, "outcome": outcome, "status": st, "ms": int((time.time() - t0) * 1000), "detail": msg}); print(f"{st} {f.__name__} ({res[-1]['ms']} ms) {msg}", flush=True)
    missing = sorted(set(EP) - SEEN)
    if not flt:
        print("contract endpoints exercised:", f"{len(SEEN)}/{len(EP)}", ("missing: " + ", ".join(missing)) if missing else "")
        if missing: ok = False
    if os.environ.get("CONFORMANCE_JSON"): json.dump({"results": res, "endpoints_missing": missing}, open(os.environ["CONFORMANCE_JSON"], "w"), indent=1)
    sys.exit(0 if ok else 1)


main()
