import { boot, browser, person, snap, until, text, shots } from "./kit.mjs";
const srv = await boot(), b = await browser();
const ESSAY = `# The tide inside a cup

A cup of coffee carried across a room keeps its own time. Walk at the wrong pace and the surface climbs the wall; walk a little slower and it lies flat. This essay is about **why the pace matters**, and about [the old experiments](https://example.org) that found it.

## A sloshing frequency

For a cup of radius $R$ filled to depth $h$, the first mode has a frequency of about

$$
\\omega^2 = \\frac{1.84\\, g}{R} \\tanh\\left(\\frac{1.84\\, h}{R}\\right)
$$

![Drag the slider to change the cup's radius. A wider cup rocks more slowly.](fig/slosh.js)

A person's steps land about twice a second, close enough to matter. ==The trouble is resonance==, not clumsiness.

- Walk slower than the cup's own beat
- Leave a finger of space at the rim
- [ ] Measure my own cup
- [x] Borrow a stopwatch

> The surface is never still; it is only sometimes slower than we notice.

\`\`\`js
const beat = Math.sqrt(1.84 * 9.81 / radius);
\`\`\`

| Cup | Radius | Beat |
| --- | --- | --- |
| Espresso | 2.5 cm | 4.3 Hz |
| Mug | 4 cm | 3.4 Hz |
`;
const FIG = `export default function (root, { theme }) {
  root.innerHTML = '<label>Radius <input type="range" min="2" max="8" step="0.1" value="4"> <output>4.0 cm</output></label> <button>Reset</button><svg viewBox="0 0 600 170" width="100%"><path fill="none" stroke="#6431d1" stroke-width="3"/></svg>';
  const i = root.querySelector("input"), o = root.querySelector("output"), p = root.querySelector("path");
  const draw = () => { const w = Math.sqrt(1.84*981/i.value); o.textContent = (+i.value).toFixed(1)+" cm"; p.setAttribute("d", Array.from({length:301},(_,k)=>(k?"L":"M")+k*2+","+(85-60*Math.sin(k/300*w*0.6)).toFixed(1)).join("")); };
  i.oninput = draw; root.querySelector("button").onclick = () => { i.value = 4; draw(); }; draw();
}`;
const d = await srv.api("POST", "/docs", { text: ESSAY });
await srv.api("POST", `/docs/${d.id}/files`, { files: [{ path: "fig/slosh.js", content: FIG }] });
await srv.api("POST", "/docs", { text: "Call the framer about the blue print" }); await srv.api("POST", "/docs", { text: "# Groceries\n\n- lemons\n- rice" });
const link = await srv.api("POST", `/docs/${d.id}/links`, { role: "comment", label: "Reviewer" });
const v = (await srv.api("GET", `/docs/${d.id}`)).version;
await fetch(`${srv.url}/api/v1/docs/${d.id}/reviews`, { method: "POST", headers: { Authorization: "Bearer " + link.url.split("/s/")[1], "Content-Type": "application/json", "X-Exemplar-Name": "Marlowe" }, body: JSON.stringify({ base_version: v, summary: "The argument lands, and the figure earns its place. The opening could reach the point sooner, and one claim needs a source.", comments: [{ quote: "A person's steps land about twice a second", body: "Is there a source for this? Walking cadence varies a lot by height.", kind: "question" }, { body: "Consider ending on the measurement rather than the quotation.", kind: "document" }], proposals: [{ summary: "Gets to the point in fewer words.", edits: [{ quote: "Walk at the wrong pace and the surface climbs the wall; walk a little slower and it lies flat.", replace: "Walk at the wrong pace and it climbs the wall; slow down and it lies flat." }] }] }) }).then(async (r) => console.log(r.status, await r.text()));
const p = await person(b, srv); await snap(p, "01-blank");
await p.goto(srv.url + "/d/" + d.id); await p.waitForSelector(".card").catch(async () => { await snap(p, "02-fail"); console.log(p.errors); }); await p.waitForTimeout(1500); await snap(p, "02-essay");
await p.keyboard.press("Meta+Alt+ArrowDown"); await p.waitForTimeout(500); await p.keyboard.press("j"); await p.waitForTimeout(500); await snap(p, "03-active");
await p.keyboard.press("Escape"); await p.keyboard.press("Meta+k"); await p.waitForTimeout(500); await snap(p, "04-library"); await p.keyboard.press("Escape");
await p.click("text=Share"); await p.waitForTimeout(400); await p.click("text=Create link"); await p.waitForTimeout(500); await snap(p, "05-share"); await p.click("text=Show the finished page"); await p.waitForTimeout(300); await p.click("text=Publish for anyone"); await p.waitForTimeout(600); await snap(p, "06-publish"); await p.keyboard.press("Escape");
await p.click('[aria-label="Preview"]'); await p.waitForTimeout(1500); await snap(p, "07-preview");
await p.goto(srv.url + "/settings"); await p.waitForTimeout(500); await snap(p, "08-settings");
console.log("errors", p.errors, shots); await b.close(); await srv.close();
