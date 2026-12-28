// Lets the app open without a connection. Documents are kept by the page itself, never here.
const FILES = __FILES__, CACHE = "x-" + FILES.join("").split("").reduce((h, c) => (h * 31 + c.charCodeAt(0)) | 0, 7);
self.addEventListener("install", (e) => e.waitUntil(caches.open(CACHE).then((c) => c.addAll(FILES)).then(() => self.skipWaiting())));
self.addEventListener("activate", (e) => e.waitUntil(caches.keys().then((k) => Promise.all(k.filter((n) => n !== CACHE).map((n) => caches.delete(n)))).then(() => self.clients.claim())));
self.addEventListener("fetch", (e) => {
  const u = new URL(e.request.url);
  if (e.request.method !== "GET" || u.origin !== location.origin) return;
  if (u.pathname.startsWith("/app/") || u.pathname.startsWith("/_x/")) {
    e.respondWith(caches.match(e.request).then((hit) => hit || fetch(e.request).then((r) => { if (r.ok && u.pathname.startsWith("/app/")) { const c = r.clone(); caches.open(CACHE).then((s) => s.put(e.request, c)); } return r; })));
  } else if (e.request.mode === "navigate" && (u.pathname === "/" || u.pathname === "/settings" || u.pathname.startsWith("/d/"))) {
    e.respondWith(fetch(e.request).catch(() => caches.match("/")));
  }
});
