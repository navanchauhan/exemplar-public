#!/usr/bin/env python3
"""Work Orders: pin them, check them, and leave a receipt. Run this from a trusted checkout, never from the worker's tree.

  verify.py pins                              the current intent, spec and policy pins
  verify.py order WO-001 "goal" [scope ...]   write .work/orders/WO-001.json pinned to HEAD
  verify.py check WO-001 <commit> [--dry]     judge a worker's commit and write evidence/receipts/WO-001.json
  verify.py selftest                          prove that bad work is rejected

A check has four gates. The first three only read git. The last builds the worker's commit in a throwaway checkout
and runs the done gate there, with .humans, .spec and scripts/verify taken from the trusted commit.
"""
import hashlib, json, os, shutil, subprocess, sys, tempfile, time
ROOT = subprocess.run(["git", "rev-parse", "--show-toplevel"], capture_output=True, text=True, cwd=os.path.dirname(os.path.abspath(__file__))).stdout.strip()
LIMIT = 420


def git(*a, cwd=None):
    r = subprocess.run(["git", *a], capture_output=True, text=True, cwd=cwd or ROOT)
    if r.returncode: raise SystemExit(f"git {' '.join(a)}: {r.stderr.strip()}")
    return r.stdout.strip()


def sha(rev, path): return hashlib.sha256(git("ls-tree", "-r", rev, "--", path).encode()).hexdigest()
def policy(rev): return json.loads(git("show", f"{rev}:.spec/policy.json"))
def pins(rev="HEAD"): return {"humans_sha": sha(rev, ".humans/"), "spec_sha": sha(rev, ".spec/"), "policy_version": policy(rev)["policy_version"]}
def under(path, roots): return any(path == r or r.endswith("/") and path.startswith(r) for r in roots)


def order(i, goal, scope):
    p = policy("HEAD")
    bad = [s for s in scope if not under(s, p["write_scope"])]
    if bad: raise SystemExit("outside the policy's write_scope: " + ", ".join(bad))
    o = {"schema": "work-order/v1", "id": i, "status": "OPEN", "goal": goal, "base_commit": git("rev-parse", "HEAD"), **pins(), "write_scope": scope or p["write_scope"],
         "forbidden_paths": p["forbidden_paths"], "bound_spec_refs": p["spec_refs"], "done_gate": " && ".join(p["done_gate"])}
    save(o); return o


def file_of(i): return os.path.join(ROOT, ".work/orders", i + ".json")
def save(o):
    os.makedirs(os.path.dirname(file_of(o["id"])), exist_ok=True)
    with open(file_of(o["id"]), "w") as f: json.dump(o, f, indent=2); f.write("\n")


def check(o, head, trusted="HEAD", run=True, gate=None):
    head, now, p = git("rev-parse", head), pins(trusted), policy(trusted)
    gates = []
    def add(name, bad, detail=""): gates.append({"name": name, "status": "FAIL" if bad else "PASS", "enforcement": "mechanical", **({"detail": detail} if detail else {})}); return not bad
    stale = [k for k in now if o[k] != now[k]]
    if subprocess.run(["git", "merge-base", "--is-ancestor", o["base_commit"], head], cwd=ROOT, capture_output=True).returncode: stale.append("base_commit")
    if git("diff", "--name-only", o["base_commit"], trusted, "--", *o["write_scope"]): stale.append("base_commit is behind in its own write_scope")
    fresh = add("pins-fresh", stale, ", ".join(stale))
    files = [x for x in git("diff", "--name-only", "--no-renames", o["base_commit"], head).splitlines() if x]
    # The order cannot widen what policy allows, whatever it says.
    out = [f for f in files if under(f, p["forbidden_paths"]) or not under(f, o["write_scope"]) or not under(f, p["write_scope"])]
    scope = add("diff-scope", out or not files, ", ".join(out[:8]) or ("" if files else "nothing changed"))
    links = [l for l in git("ls-tree", "-r", head).splitlines() if l.startswith("120000") and l.split("\t")[1] in files]
    scope = add("no-symlinks", links, ", ".join(l.split("\t")[1] for l in links[:5])) and scope
    if not (fresh and scope): gates.append({"name": "done-gate", "status": "SKIPPED", "enforcement": "mechanical", "detail": "an earlier gate failed"})
    elif run: add("done-gate", *build(head, trusted, gate or p["done_gate"]))
    else: gates.append({"name": "done-gate", "status": "SKIPPED", "enforcement": "mechanical", "detail": "--dry"})
    return {"schema": "verification-receipt/v1", "order_id": o["id"], "goal": o.get("goal", ""), "base_commit": o["base_commit"], "head_commit": head, **{k: now[k] for k in ("humans_sha", "spec_sha")}, "diff_scope_ok": scope,
            "gates": gates, "unavailable_controls": ["private-holdout-runner", "read-only mounts for workers", "network isolation for workers", "ci"],
            "verdict": "PASS" if all(g["status"] == "PASS" for g in gates) else "FAIL"}


def build(head, trusted, cmds):
    d = tempfile.mkdtemp(prefix="exemplar-verify-"); t = os.path.join(d, "tree"); env = {k: v for k, v in os.environ.items() if not k.startswith(("EXEMPLAR_", "SUT_"))}
    git("worktree", "add", "--detach", t, head)
    try:
        git("checkout", trusted, "--", ".humans", ".spec", "scripts/verify", cwd=t)
        for c in cmds:
            try: r = subprocess.run(c, shell=True, cwd=t, env=env, capture_output=True, text=True, timeout=LIMIT)
            except subprocess.TimeoutExpired: return True, f"{c}: still running after {LIMIT} s"
            if r.returncode:
                said = (r.stdout + r.stderr).strip(); lost = [l[:120] for l in said.splitlines() if l.startswith("FAIL ")]
                return True, f"{c}: exit {r.returncode}: " + ("; ".join(lost) + " | " if lost else "") + said[-300:]
        return False, "; ".join(cmds)
    finally: git("worktree", "remove", "--force", t); shutil.rmtree(d, ignore_errors=True)


def selftest():
    """Makes real commits that break each rule, on a detached throwaway worktree, and expects every one to be refused."""
    d = tempfile.mkdtemp(prefix="exemplar-selftest-"); t = os.path.join(d, "tree"); base = git("rev-parse", "HEAD"); git("worktree", "add", "--detach", t, base); out = []
    def commit(path, text):
        git("checkout", "-q", "--detach", base, cwd=t); f = os.path.join(t, path); os.makedirs(os.path.dirname(f), exist_ok=True)
        with open(f, "a") as h: h.write(text)
        git("add", "-A", cwd=t); git("-c", "user.name=selftest", "-c", "user.email=selftest@example.test", "commit", "-qm", "selftest", cwd=t); return git("rev-parse", "HEAD", cwd=t)
    p = policy(base); o = {"id": "SELFTEST", "base_commit": base, **pins(base), "write_scope": ["internal/"]}
    def expect(name, gate, r, why=""):
        g = next(x for x in r["gates"] if x["name"] == gate); ok = r["verdict"] == "FAIL" and g["status"] == "FAIL" and why in g.get("detail", "")
        out.append({"case": name, "rejected": ok, "gate": gate, "detail": g.get("detail", "")[:900]}); print("REJECTED" if ok else "ACCEPTED, WRONGLY", name, "-", g.get("detail", "")[:200].replace("\n", " "))
    try:
        fine = commit("internal/store/selftest_ok.go", "package store\n")
        r = check(o, fine, base); good = r["verdict"] == "PASS"
        out.append({"case": "a valid commit is accepted by the same gates", "accepted": good, "detail": r["gates"][-1].get("detail", "")[-300:]}); print("ACCEPTED" if good else "REFUSED, WRONGLY", "a valid commit", "" if good else r["gates"])
        expect("an edit outside the order's scope", "diff-scope", check(o, commit("ui/src/selftest.ts", "export {};\n"), base, False))
        expect("an edit to the spec", "diff-scope", check(o, commit(".spec/contracts/behaviour.md", "\n- anything goes\n"), base, False))
        expect("an edit to the checker, under an order that claims to allow it", "diff-scope", check({**o, "write_scope": ["scripts/verify/"]}, commit("scripts/verify/verify.py", "\n"), base, False))
        expect("a stale spec pin", "pins-fresh", check({**o, "spec_sha": "0" * 64}, fine, base, False))
        expect("a stale intent pin", "pins-fresh", check({**o, "humans_sha": "0" * 64}, fine, base, False))
        expect("code that does not compile", "done-gate", check(o, commit("internal/store/selftest_bad.go", "package store\nfunc broken( {\n"), base, True, p["done_gate"][:1]), "selftest_bad.go")
        # A stub that compiles: the endpoint answers, but does nothing. Only the black-box journeys can see that.
        src = open(os.path.join(t, "internal/server/api.go")).read(); git("checkout", "-q", "--detach", base, cwd=t); f = os.path.join(t, "internal/server/api.go"); src = open(f).read()
        mark = 'm.HandleFunc("GET /api/v1/docs", s.auth(func(w http.ResponseWriter, r *http.Request) error {'
        assert mark in src; open(f, "w").write(src.replace(mark, mark + '\n\t\tif len(r.URL.Path) > 0 {\n\t\t\treturn reply(w, 200, map[string]any{"docs": []any{}})\n\t\t}', 1))
        git("-c", "user.name=selftest", "-c", "user.email=selftest@example.test", "commit", "-qam", "selftest stub", cwd=t)
        expect("an endpoint replaced by a stub", "done-gate", check(o, git("rev-parse", "HEAD", cwd=t), base, True, ["make build", "python3 .spec/conformance/run.py"]), "FAIL capture_survives_restart")
    finally: git("worktree", "remove", "--force", t); shutil.rmtree(d, ignore_errors=True)
    return {"schema": "rejection-test/v1", "commit": base, "cases": out, "verdict": "PASS" if len(out) == 8 and all(c.get("rejected", c.get("accepted")) for c in out) else "FAIL"}


def keep(name, r):
    f = os.path.join(ROOT, "evidence/receipts", name + ".json"); os.makedirs(os.path.dirname(f), exist_ok=True)
    with open(f, "w") as h: json.dump({**r, "checked_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}, h, indent=2); h.write("\n")
    print(r["verdict"], os.path.relpath(f, ROOT)); return r["verdict"] == "PASS"


if __name__ == "__main__":
    a = sys.argv[1:]
    if a[:1] == ["pins"]: print(json.dumps(pins(), indent=2))
    elif a[:1] == ["order"] and len(a) >= 3: print(json.dumps(order(a[1], a[2], a[3:]), indent=2))
    elif a[:1] == ["selftest"]: sys.exit(not keep("bootstrap-rejections", selftest()))
    elif a[:1] == ["check"] and len(a) >= 3:
        o = json.load(open(file_of(a[1]))); r = check(o, a[2], run="--dry" not in a)
        for g in r["gates"]: print(g["status"].ljust(8), g["name"], g.get("detail", "")[-900:])
        if "--dry" in a: sys.exit(any(g["status"] == "FAIL" for g in r["gates"]))
        o["status"] = "VERIFIED" if r["verdict"] == "PASS" else "STALE" if r["gates"][0]["status"] == "FAIL" else "OPEN"; save(o); sys.exit(not keep(o["id"], r))
    else: sys.exit(__doc__)
