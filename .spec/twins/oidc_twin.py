#!/usr/bin/env python3
"""Local OpenID provider twin: the subset of Pocket ID that sign-in needs. Stdlib only.

/authorize signs in whoever ?twin_user or the last POST /_twin/user named, without a prompt.
"""
import base64, hashlib, hmac, http.server, json, os, sys, time, urllib.parse, secrets

PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 9311
ISS = f"http://127.0.0.1:{PORT}"
SEED = json.load(open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "seeds/oidc.json")))
STATE = {"user": SEED["users"][0], "codes": {}, "fault": None}


def _prime(bits):
    while True:
        n = secrets.randbits(bits) | (1 << (bits - 1)) | 1
        if all(n % p for p in (3, 5, 7, 11, 13, 17, 19, 23, 29, 31)) and all(pow(a, n - 1, n) == 1 for a in (2, 3, 5, 7, 11, 13)):
            return n


def _key():
    while True:
        p, q = _prime(1024), _prime(1024)
        phi = (p - 1) * (q - 1)
        if p != q and phi % 65537:
            return p * q, pow(65537, -1, phi)


N, DKEY = _key()
b64 = lambda b: base64.urlsafe_b64encode(b).rstrip(b"=").decode()
i2b = lambda i: i.to_bytes((i.bit_length() + 7) // 8, "big")


def jwt(claims):
    head = b64(json.dumps({"alg": "RS256", "kid": "twin", "typ": "JWT"}).encode())
    msg = head + "." + b64(json.dumps(claims).encode())
    pre = bytes.fromhex("3031300d060960864801650304020105000420") + hashlib.sha256(msg.encode()).digest()
    em = b"\x00\x01" + b"\xff" * (256 - len(pre) - 3) + b"\x00" + pre
    return msg + "." + b64(pow(int.from_bytes(em, "big"), DKEY, N).to_bytes(256, "big"))


class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass

    def out(self, code, obj=None, headers=()):
        body = json.dumps(obj).encode() if obj is not None else b""
        self.send_response(code)
        for k, v in headers: self.send_header(k, v)
        self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(body)))
        self.end_headers(); self.wfile.write(body)

    def do_GET(self):
        u = urllib.parse.urlparse(self.path); q = dict(urllib.parse.parse_qsl(u.query))
        if u.path == "/.well-known/openid-configuration":
            return self.out(200, {"issuer": ISS, "authorization_endpoint": ISS + "/authorize", "token_endpoint": ISS + "/token",
                "jwks_uri": ISS + "/jwks", "userinfo_endpoint": ISS + "/userinfo", "response_types_supported": ["code"],
                "subject_types_supported": ["public"], "id_token_signing_alg_values_supported": ["RS256"], "code_challenge_methods_supported": ["S256"]})
        if u.path == "/jwks":
            return self.out(200, {"keys": [{"kty": "RSA", "kid": "twin", "alg": "RS256", "use": "sig", "n": b64(i2b(N)), "e": "AQAB"}]})
        if u.path == "/authorize":
            code = secrets.token_urlsafe(16); STATE["codes"][code] = (q, STATE["user"])
            sep = "&" if "?" in q["redirect_uri"] else "?"
            return self.out(302, headers=[("Location", q["redirect_uri"] + sep + urllib.parse.urlencode({"code": code, "state": q.get("state", "")}))])
        self.out(404, {})

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0))).decode()
        if self.path == "/_twin/user": STATE["user"] = json.loads(body); return self.out(200, {})
        if self.path == "/_twin/fault": STATE["fault"] = json.loads(body).get("fault"); return self.out(200, {})
        if self.path == "/token":
            f = dict(urllib.parse.parse_qsl(body)); got = STATE["codes"].pop(f.get("code"), None)
            if not got: return self.out(400, {"error": "invalid_grant"})
            q, user = got
            if q.get("code_challenge"):
                want = b64(hashlib.sha256(f.get("code_verifier", "").encode()).digest())
                if not hmac.compare_digest(want, q["code_challenge"]): return self.out(400, {"error": "invalid_grant"})
            now = int(time.time()); nonce = "wrong" if STATE["fault"] == "nonce" else q.get("nonce")
            claims = {"iss": ISS, "aud": q["client_id"], "iat": now, "exp": now + 600, "nonce": nonce, **user}
            return self.out(200, {"access_token": "twin", "token_type": "Bearer", "expires_in": 600, "id_token": jwt(claims)})
        self.out(404, {})


http.server.ThreadingHTTPServer(("127.0.0.1", PORT), H).serve_forever()
