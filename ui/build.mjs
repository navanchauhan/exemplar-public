// Builds everything the Go binary embeds: the editor, the page runtime and the figure libraries.
import * as esbuild from "esbuild";
import { cp, mkdir, rm, writeFile, readFile, readdir } from "node:fs/promises";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import path from "node:path";

const LIB = "../internal/libs/dist", WEB = "../internal/web/dist", nm = "node_modules";
const quick = process.argv.includes("--app"); // only the app and page runtime, for working on them
if (!quick) await rm(LIB, { recursive: true, force: true });
await rm(WEB, { recursive: true, force: true });
await mkdir(LIB + "/lib", { recursive: true });
await mkdir(WEB, { recursive: true });

const common = { bundle: true, format: "esm", minify: true, legalComments: "none", target: "es2022", define: { "process.env.NODE_ENV": '"production"' }, logLevel: "warning" };

if (!quick) {
// One file per library, so a figure and an exported page load only what they import.
const libs = {
  d3: "export * from 'd3';",
  plot: "export * from '@observablehq/plot';",
  mermaid: "export { default } from 'mermaid';",
  leaflet: "import L from 'leaflet'; export default L; export * from 'leaflet';",
  plotly: "import P from 'plotly.js-dist-min'; export default P; export const { newPlot, react, relayout, restyle, update, animate, addTraces, deleteTraces, extendTraces, purge, toImage, Plots } = P;",
  chart: "import Chart from 'chart.js/auto'; export default Chart; export * from 'chart.js';",
  mathjs: "export * from 'mathjs';",
  "model-viewer": "export * from '@google/model-viewer';",
};
for (const [name, contents] of Object.entries(libs))
  await esbuild.build({ ...common, stdin: { contents, resolveDir: "." }, outfile: `${LIB}/lib/${name}.js`, external: name === "plot" ? ["d3"] : name === "model-viewer" ? [] : [], alias: {}, loader: { ".png": "dataurl", ".css": "empty" } });
// Plot shares the page's d3.
await writeFile(`${LIB}/lib/plot.js`, (await readFile(`${LIB}/lib/plot.js`, "utf8")).replace(/from\s*"d3"/g, 'from"./d3.js"'));

// three keeps its own split so that three/webgpu and addons share one core.
await esbuild.build({ ...common, entryPoints: { three: "three", "three-webgpu": "three/webgpu", "three-tsl": "three/tsl" }, splitting: true, chunkNames: "three-[hash]", outdir: `${LIB}/lib` });
// React's pieces must share one instance too.
await esbuild.build({ ...common, splitting: true, chunkNames: "react-[hash]", outdir: `${LIB}/lib`, stdin: undefined,
  entryPoints: { react: "src/libs/react.js", "react-dom": "src/libs/react-dom.js", "react-dom-client": "src/libs/react-dom-client.js", "react-jsx-runtime": "src/libs/react-jsx-runtime.js" } });

// Classic builds for posts that use script tags.
await cp(nm + "/d3/dist/d3.min.js", LIB + "/lib/d3.min.js");
await cp(nm + "/leaflet/dist/leaflet.js", LIB + "/lib/leaflet.min.js");
await cp(nm + "/leaflet/dist/leaflet.css", LIB + "/lib/leaflet.css");
await cp(nm + "/leaflet/dist/images", LIB + "/lib/images", { recursive: true });

// Addon sources are bundled into figures on demand.
const jsm = path.resolve(nm, "three/examples/jsm");
const skip = ["ammo.wasm.js", "ammo.wasm.wasm", "rhino3dm", "ecsy.module.js", "mikktspace.module.js", "draco", "basis", "jsm"];
const list = [];
for (const f of await readdir(jsm, { recursive: true })) if (/\.(js|json)$/.test(f) && !skip.some((s) => f.startsWith("libs/" + s))) list.push(f);
execFileSync("zip", ["-q", "-X", "-9", path.resolve(LIB, "addons.zip"), "-@"], { cwd: jsm, input: list.sort().join("\n") });

// Server-side math.
await esbuild.build({ ...common, format: "iife", globalName: "temml", target: "es2017", stdin: { contents: "export { default } from 'temml';", resolveDir: "." }, outfile: LIB + "/temml.js" });
}

// Rendered page: styles, runtime and type.
await esbuild.build({ ...common, format: "iife", entryPoints: ["page/page.ts"], outfile: LIB + "/page.js" });
await esbuild.build({ ...common, entryPoints: ["page/figure.ts"], outfile: LIB + "/figure.js", external: ["./lib/*"] });
await esbuild.build({ bundle: true, minify: true, entryPoints: ["page/page.css"], outfile: LIB + "/page.css", external: ["*.woff2"], logLevel: "warning" });
await mkdir(LIB + "/font", { recursive: true });
const L = nm + "/@fontsource-variable/literata/files/literata-", I = nm + "/@fontsource-variable/instrument-sans/files/instrument-sans-";
for (const [a, b] of [["latin-opsz-normal", "literata"], ["latin-opsz-italic", "literata-italic"], ["latin-ext-opsz-normal", "literata-ext"]]) await cp(L + a + ".woff2", `${LIB}/font/${b}.woff2`);
await cp(I + "latin-wght-normal.woff2", `${LIB}/font/instrument.woff2`);

// The writing app.
const app = await esbuild.build({ ...common, splitting: true, entryPoints: { app: "src/main.tsx" }, outdir: WEB + "/app", entryNames: "[name]-[hash]", chunkNames: "c-[hash]", metafile: true, jsx: "automatic", jsxImportSource: "preact" });
const host = await esbuild.build({ ...common, entryPoints: { host: "src/host.ts" }, outdir: WEB + "/app", entryNames: "[name]-[hash]", metafile: true });
const css = await esbuild.build({ bundle: true, minify: true, entryPoints: ["src/app.css"], outdir: WEB + "/app", entryNames: "[name]-[hash]", external: ["*.woff2"], metafile: true });
const out = (m, re) => path.basename(Object.keys(m.metafile.outputs).find((f) => re.test(f)));
await writeFile(WEB + "/manifest.json", JSON.stringify({ js: out(app, /app-\w+\.js$/), css: out(css, /app-\w+\.css$/), host: out(host, /host-\w+\.js$/) }));
// What the app needs to open without a connection: its own code, and the mathematics it loads on demand.
const outs = app.metafile.outputs, need = new Set(), walk = (f) => { if (need.has(f)) return; need.add(f); for (const i of outs[f].imports) if (i.kind === "import-statement") walk(i.path); };
walk(Object.keys(outs).find((f) => /app-\w+\.js$/.test(f)));
for (const [f, o] of Object.entries(outs)) if (Object.keys(o.inputs).some((i) => /temml|language-data/.test(i))) walk(f);
const pre = ["/", "/icon.svg", ...[...need].map((f) => "/app/" + path.basename(f)), "/app/" + out(css, /app-\w+\.css$/), "/_x/app/font/literata.woff2", "/_x/app/font/literata-italic.woff2", "/_x/app/font/instrument.woff2"];
await writeFile(WEB + "/sw.js", (await readFile("src/sw.js", "utf8")).replace("__FILES__", JSON.stringify(pre)));
await cp("../assets/icon.svg", WEB + "/icon.svg");
await writeFile(WEB + "/version.txt", createHash("sha256").update(await readFile(WEB + "/manifest.json")).update(await readFile(LIB + "/page.js")).update(await readFile(LIB + "/page.css")).update(await readFile(LIB + "/figure.js")).update(await readFile("package-lock.json")).digest("hex").slice(0, 12));
