// Keeps the page usable offline. Only the site's own static files are cached.
const CACHE = 'marklessx-__VERSION__';
const FILES = ['./', 'app.js', 'engine.js', 'i18n.js', 'landing.js', 'save.js', 'zip.js', 'style.css', 'landing.css', 'sample.jpg', 'fonts/inter-latin.woff2', 'fonts/space-grotesk-latin.woff2', 'icon.svg', 'manifest.webmanifest', 'worker.js', 'wasm_exec.js', 'marklessx.wasm'];
addEventListener('install', e => e.waitUntil(caches.open(CACHE).then(c => c.addAll(FILES)).then(() => skipWaiting())));
addEventListener('activate', e => e.waitUntil(caches.keys().then(ks => Promise.all(ks.filter(k => k !== CACHE).map(k => caches.delete(k)))).then(() => clients.claim())));
addEventListener('fetch', e => {
  if (e.request.method !== 'GET' || new URL(e.request.url).origin !== location.origin || e.request.url.includes('/api/')) return;
  e.respondWith(caches.match(e.request, { ignoreSearch: true }).then(r => r || fetch(e.request)));
});
