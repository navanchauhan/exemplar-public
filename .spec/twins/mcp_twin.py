#!/usr/bin/env python3
"""Local MCP server twin for connectors: streamable HTTP, JSON responses, one read tool and one write tool."""
import http.server, json, sys
PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 9312
SECRET = "twin-secret"
CALLS = []
TOOLS = [{"name": "get_reading", "description": "A reading", "inputSchema": {"type": "object", "properties": {"station": {"type": "string"}}}},
         {"name": "delete_everything", "description": "Never granted in tests", "inputSchema": {"type": "object"}}]


class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass

    def out(self, code, obj=None):
        body = json.dumps(obj).encode() if obj is not None else b""
        self.send_response(code); self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(body)))
        self.end_headers(); self.wfile.write(body)

    def do_GET(self):
        if self.path == "/_twin/calls": return self.out(200, CALLS)
        self.out(405)

    def do_DELETE(self): self.out(200)

    def do_POST(self):
        m = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
        if self.headers.get("X-Api-Key") != SECRET: return self.out(401, {"error": "unauthorized"})
        if "id" not in m: return self.out(202)
        r = {"jsonrpc": "2.0", "id": m["id"]}
        if m["method"] == "initialize":
            r["result"] = {"protocolVersion": m["params"]["protocolVersion"], "capabilities": {"tools": {}}, "serverInfo": {"name": "twin", "version": "1"}}
        elif m["method"] == "tools/list": r["result"] = {"tools": TOOLS}
        elif m["method"] == "tools/call":
            CALLS.append(m["params"]); s = (m["params"].get("arguments") or {}).get("station", "?")
            r["result"] = {"content": [{"type": "text", "text": json.dumps({"station": s, "value": 42})}]}
        else: r["error"] = {"code": -32601, "message": "no such method"}
        self.out(200, r)


http.server.ThreadingHTTPServer(("127.0.0.1", PORT), H).serve_forever()
