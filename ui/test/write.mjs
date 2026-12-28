// Capture, reopen, find, offline work and restore.
import { boot, browser, person, snap, step, finish, ok, until, text } from "./kit.mjs";
const srv = await boot(), b = await browser(), p = await person(b, srv), saved = () => until(() => p.locator(".status.saved").count());
const type = (s) => p.keyboard.insertText(s), id = () => p.url().match(/\/d\/([\w-]+)/)?.[1];
const peek = () => p.evaluate(async () => ({ body: document.body.innerText.slice(0, 300), ls: Object.entries(localStorage).filter(([k]) => k.startsWith("x:p")), kv: await new Promise((ok) => { const r = indexedDB.open("exemplar", 1); r.onsuccess = () => { const q = r.result.transaction("kv").objectStore("kv").getAll(); q.onsuccess = () => ok(q.result.map((x) => [x.id, x.version, String(x.text).slice(0, 80)])); }; }) }));
let title, list, long;
await step("a title alone is a document", async () => { await p.keyboard.type("Call the framer", { delay: 15 }); await saved(); title = id(); ok(title); const d = await srv.api("GET", "/docs/" + title); ok(d.text === "Call the framer" && d.title === "Call the framer", d.text); });
await step("nothing is stored for an untouched blank page", async () => { const n = (await srv.api("GET", "/docs")).docs.length; await p.click('[aria-label="New document"]'); await until(async () => !(await text(p))); ok(p.url().endsWith("/")); await p.waitForTimeout(400); ok((await srv.api("GET", "/docs")).docs.length === n); });
await step("a short list continues itself", async () => { for (const l of ["Groceries", "- lemons", "rice", "tea"]) { await p.keyboard.type(l); await p.keyboard.press("Enter"); } await saved(); list = id(); ok(/- lemons\n- rice\n- tea/.test(await text(p)), await text(p)); });
await step("a long transcript pastes and saves", async () => {
  await p.click('[aria-label="New document"]'); await until(async () => !(await text(p)));
  const body = "# Interview, tape 2\n\n" + Array.from({ length: 1800 }, (_, i) => `**${i % 2 ? "Answer" : "Question"} ${i + 1}.** The harbour froze that winter and we walked across it, all of us, carrying lamps number ${i}.`).join("\n\n");
  await p.evaluate((t) => { const v = window.__view, d = new DataTransfer(); d.setData("text/plain", t); v.contentDOM.dispatchEvent(new ClipboardEvent("paste", { clipboardData: d, bubbles: true, cancelable: true })); }, body);
  await saved(); long = id(); ok((await srv.api("GET", "/docs/" + long)).text === body, "text differs"); return { characters: body.length };
});
await step("everything is there after the server restarts", async () => { await srv.stop(); await srv.start(); await p.reload(); await p.waitForSelector(".cm-content"); ok((await text(p)).startsWith("# Interview")); await p.goto(srv.url + "/d/" + title); await p.waitForSelector(".cm-content"); ok(await text(p) === "Call the framer"); });
await step("find, rename, move, trash and recover from the library", async () => {
  await p.keyboard.press("Meta+k"); await p.waitForSelector(".library"); await p.keyboard.type("lemons"); await until(async () => (await p.locator(".row b").allTextContents()).join() === "Groceries"); await p.keyboard.press("Enter"); await until(() => id() === list);
  await p.keyboard.press("Meta+k"); await p.waitForSelector(".row"); const row = p.locator(".row", { hasText: "Call the framer" });
  await row.hover(); await row.locator(".ib").click(); await p.click("text=Rename…"); await p.fill("dialog input", "Call the framer about blue"); await p.keyboard.press("Enter"); await p.waitForSelector(".row >> text=Call the framer about blue");
  await row.hover(); await row.locator(".ib").click(); await p.click("text=Move…"); await p.fill('[aria-label="New collection name"]', "Errands"); await p.click("text=Create and move"); await until(async () => (await srv.api("GET", "/docs/" + title)).collection_id);
  await row.hover(); await row.locator(".ib").click(); await p.click("text=Move to trash"); await until(async () => !(await p.locator(".row", { hasText: "framer" }).count())); await snap(p, "w-library");
  await p.click('.where .menu-b'); await p.click('.menu >> text=Trash'); await p.click("text=Recover"); await until(async () => !(await srv.api("GET", "/docs/" + title)).deleted_at); await p.click('.where .menu-b'); await p.click('.menu >> text=All documents'); await p.waitForSelector(".row >> text=framer"); await p.keyboard.press("Escape");
});
let q;
await step("words written offline are combined with someone else's", async () => {
  await p.goto(srv.url + "/d/" + list); await p.waitForSelector(".cm-content"); q = await person(b, srv); await q.goto(srv.url + "/d/" + list); await q.waitForSelector(".cm-content"); await p.waitForTimeout(500);
  await p.context().setOffline(true); await p.evaluate(() => { const v = window.__view, i = v.state.doc.toString().indexOf("lemons"); v.dispatch({ changes: { from: i, insert: "six " }, userEvent: "input" }); }); await p.waitForSelector(".status.offline"); await snap(p, "w-offline");
  await q.evaluate(() => { const v = window.__view, i = v.state.doc.toString().indexOf("tea"); v.dispatch({ changes: { from: i, insert: "green " }, userEvent: "input" }); }); await until(async () => /green tea/.test((await srv.api("GET", "/docs/" + list)).text));
  await p.context().setOffline(false); await until(async () => /six lemons[\s\S]*green tea/.test((await srv.api("GET", "/docs/" + list)).text), "not combined", 20000); await until(async () => /six lemons/.test(await text(q)) && /green tea/.test(await text(p)));
  await p.waitForSelector("text=Your offline words were combined"); await snap(p, "w-merged"); await p.click("text=See what changed"); await p.waitForSelector(".stage ins >> text=green"); await p.keyboard.press("Escape"); await p.click("text=Dismiss");
});
await step("closing the tab offline loses nothing", async () => {
  await p.waitForTimeout(400); await p.context().setOffline(true); await p.evaluate(() => { const v = window.__view; v.dispatch({ changes: { from: v.state.doc.length, insert: "written in a tunnel" }, userEvent: "input" }); }); await p.waitForSelector(".status.offline"); const u = p.url(); await p.goto("about:blank");
  await p.goto(u); await until(async () => /tunnel/.test(await text(p)), "not shown offline").catch(async (e) => { throw new Error(e.message + JSON.stringify(await peek())); }); await p.context().setOffline(false); await until(async () => /tunnel/.test((await srv.api("GET", "/docs/" + list)).text), "not sent", 20000); ok((await srv.api("GET", "/docs/" + list)).text.match(/tunnel/g).length === 1, "duplicated");
});
await step("a new page can be started offline", async () => { await p.goto(srv.url + "/"); await p.waitForSelector(".cm-content"); await p.waitForTimeout(500); await p.context().setOffline(true); await p.goto(srv.url + "/"); await p.waitForSelector(".cm-content"); await p.keyboard.type("Thought on the train"); await p.waitForTimeout(300); await p.goto("about:blank"); await p.context().setOffline(false); await p.goto(srv.url + "/"); await until(async () => (await srv.api("GET", "/docs?q=train")).docs.length === 1, "not recovered", 15000); });
await step("restoring an earlier version keeps newer history", async () => {
  await p.goto(srv.url + "/d/" + list); await p.waitForSelector(".cm-content"); await p.waitForTimeout(300); const before = await srv.api("GET", "/docs/" + list); await p.click('[aria-label="More"]'); await p.click(".menu >> text=History"); await p.waitForSelector(".rev"); await snap(p, "w-history"); await p.locator(".rev").last().click(); await p.click("text=Restore this version");
  await until(async () => (await srv.api("GET", "/docs/" + list)).version > before.version); const old = await srv.api("GET", `/docs/${list}?version=${before.version}`); ok(old.text === before.text); await p.waitForSelector(".toast >> text=Undo"); await p.click(".toast >> text=Undo"); await until(async () => (await srv.api("GET", "/docs/" + list)).text === before.text); await until(async () => await text(p) === before.text);
});
await step("no script errors", () => ok(!p.errors.length && !q.errors.length, [...p.errors, ...q.errors].join("\n")));
await b.close(); await srv.close(); finish();
