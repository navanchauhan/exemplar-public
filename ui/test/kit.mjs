// Starts a private copy of the server with synthetic content and drives it in Chrome.
import { chromium } from "playwright-core";
import { spawn, execFileSync } from "node:child_process";
import { mkdtempSync, rmSync, mkdirSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import net from "node:net";
const root = path.resolve(import.meta.dirname, "../.."), bin = path.join(root, "bin/exemplar");
export const shots = process.env.SHOTS || path.join(tmpdir(), "exemplar-shots"); mkdirSync(shots, { recursive: true });
const free = () => new Promise((ok) => { const s = net.createServer().listen(0, "127.0.0.1", () => { const p = s.address().port; s.close(() => ok(p)); }); });
export const TOKEN = "test-owner-token-0123456789abcdef";
export async function boot(env = {}) {
  const port = await free(), dir = mkdtempSync(path.join(tmpdir(), "exemplar-ui-")), url = `http://localhost:${port}`;
  const e = { PATH: process.env.PATH, HOME: dir, EXEMPLAR_URL: url, EXEMPLAR_ADDR: `127.0.0.1:${port}`, EXEMPLAR_DATA: dir, EXEMPLAR_OWNER_EMAIL: "author@example.test", EXEMPLAR_OWNER_TOKEN: TOKEN, ...env };
  let p;
  const start = async () => { p = spawn(bin, ["serve"], { env: e, stdio: ["ignore", process.env.LOG ? "inherit" : "ignore", process.env.LOG ? "inherit" : "ignore"] }); for (let i = 0; i < 100; i++) { try { if ((await fetch(url + "/healthz")).ok) return; } catch {} await new Promise((r) => setTimeout(r, 50)); } throw new Error("server did not start"); };
  const stop = () => new Promise((ok) => { if (p.exitCode !== null) return ok(); p.once("exit", ok); p.kill("SIGTERM"); });
  await start();
  const api = async (method, pth, body, o = {}) => { const r = await fetch(url + "/api/v1" + pth, { method, headers: { Authorization: "Bearer " + (o.token ?? TOKEN), ...(o.raw ? {} : { "Content-Type": "application/json" }), ...o.headers }, body: o.raw ?? (body === undefined ? undefined : JSON.stringify(body)) }); const t = await r.text(); let j; try { j = JSON.parse(t); } catch { j = t; } if (!r.ok && !o.any) throw new Error(`${method} ${pth} ${r.status} ${t}`); return o.any ? { status: r.status, body: j } : j; };
  const login = () => execFileSync(bin, ["login-link"], { env: e }).toString().match(/https?:\S+/)[0];
  return { url, dir, api, login, start, stop, env: e, close: async () => { await stop(); rmSync(dir, { recursive: true, force: true }); } };
}
export const browser = () => chromium.launch({ channel: "chrome", headless: true, args: ["--use-angle=swiftshader", "--enable-unsafe-swiftshader"] });
export async function person(b, srv, o = {}) {
  const c = await b.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: "allow", ...o }), p = await c.newPage(); p.errors = []; p.setDefaultTimeout(6000);
  p.on("pageerror", (e) => p.errors.push("page: " + e.message)); p.on("console", (m) => { if (m.type() === "error" && !/ERR_INTERNET_DISCONNECTED|ERR_CONNECTION_REFUSED|status of (401|403|404|409)/.test(m.text())) p.errors.push("console: " + m.text() + " " + m.location().url); });
  (globalThis.watch ??= []).push(p);
  if (!o.guest) { await p.goto(srv.login()); await p.click("button"); await p.waitForSelector(".cm-content"); }
  return p;
}
// Waits for movement to finish, so a picture never shows a half-way state.
export const snap = async (p, n) => { await p.waitForTimeout(320); return p.screenshot({ path: path.join(shots, n + ".png") }); };
const results = [];
export async function step(name, f) { const t = performance.now(); try { const v = await f(); results.push({ name, ok: true, ms: Math.round(performance.now() - t), ...(v && typeof v === "object" ? { detail: v } : {}) }); console.log("PASS", name, v && typeof v === "object" ? JSON.stringify(v) : ""); } catch (e) { results.push({ name, ok: false, error: e.message }); for (const c of globalThis.watch ?? []) await snap(c, "fail-" + name.replace(/\W+/g, "-")).catch(() => {}); console.log("FAIL", name, "\n    ", e.message.split("\n").slice(0, 6).join("\n     ")); } }
export function finish() { const bad = results.filter((r) => !r.ok).length; console.log(`${results.length - bad}/${results.length} passed`); if (process.env.JSON_OUT) import("node:fs").then((fs) => fs.writeFileSync(process.env.JSON_OUT, JSON.stringify(results, null, 1))); process.exitCode = bad ? 1 : 0; return results; }
export const ok = (c, m = "expected something else") => { if (!c) throw new Error(m); };
export const until = async (f, m = "timed out: " + f.toString().slice(0, 160), ms = 5000) => { const end = Date.now() + ms; for (;;) { const v = await f(); if (v) return v; if (Date.now() > end) throw new Error(m); await new Promise((r) => setTimeout(r, 60)); } };
export const text = (p) => p.evaluate(() => window.__view?.state.doc.toString() ?? "");
