const VERSION = new URL(self.location.href).searchParams.get("v") || "2.2.0";
const CACHE_PREFIX = "ptwatch-static-";
const LEGACY_CACHE_PREFIX = "ptwatch-v";
const CACHE = `${CACHE_PREFIX}${VERSION}`;
const BASE = new URL(self.registration.scope).pathname.replace(/\/$/, "");
const STATIC_ASSETS = [
  `${BASE}/static/app.css?v=${VERSION}`,
  `${BASE}/static/fonts.css?v=${VERSION}`,
  `${BASE}/static/app.js?v=${VERSION}`,
  `${BASE}/static/icon.svg`,
  `${BASE}/static/icon-180.png`,
  `${BASE}/static/icon-192.png`,
  `${BASE}/static/icon-512.png`,
];

const wait = milliseconds => new Promise(resolve => setTimeout(resolve, milliseconds));

function offlineResponse() {
  // 认证页面不写入缓存，离线时返回可重试的安全壳，避免 iOS 主屏只显示纯白页。
  const html = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover"><meta name="theme-color" content="#f4f8fc"><title>PTWatch Pro 正在恢复</title><style>html{background:#f4f8fc;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;color:#10233d}body{margin:0;min-height:100dvh;display:grid;place-items:center;padding:calc(24px + env(safe-area-inset-top)) 24px calc(24px + env(safe-area-inset-bottom));box-sizing:border-box}.card{width:min(390px,100%);background:#fff;border:1px solid #dce6f0;border-radius:24px;padding:28px;box-shadow:0 18px 48px rgba(31,61,94,.12);text-align:center}.mark{width:56px;height:56px;border-radius:17px;display:grid;place-items:center;margin:0 auto 18px;background:linear-gradient(135deg,#21d2b1,#52a4ff);font-weight:900;font-size:25px}h1{font-size:24px;margin:0 0 10px}p{color:#718198;line-height:1.7;margin:0 0 18px}button{border:0;border-radius:13px;padding:12px 18px;background:linear-gradient(90deg,#20cda9,#3e91ff);color:#fff;font:700 16px inherit}</style></head><body><main class="card"><div class="mark">P</div><h1>PTWatch Pro 正在恢复</h1><p>系统可能刚完成升级或网络暂时中断。页面会自动重试，不需要删除主屏图标。</p><button onclick="location.reload()">立即重试</button></main><script>setTimeout(()=>location.reload(),2500)<\/script></body></html>`;
  return new Response(html, {status: 503, headers: {"Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-store"}});
}

async function fetchNavigation(request) {
  let lastResponse;
  for (let attempt = 0; attempt < 7; attempt += 1) {
    try {
      const response = await fetch(request, {cache: "no-store"});
      lastResponse = response;
      if (response.status < 500) return response;
    } catch (_) {
      // 升级切换期间服务端会短暂断开，留在同一次导航中等待重启。
    }
    await wait(700 + attempt * 180);
  }
  return lastResponse || offlineResponse();
}

async function cacheStatic(request) {
  const cached = await caches.match(request);
  if (cached) return cached;
  const response = await fetch(request);
  if (response.ok) {
    const cache = await caches.open(CACHE);
    await cache.put(request, response.clone());
  }
  return response;
}

self.addEventListener("install", event => {
  event.waitUntil((async () => {
    const cache = await caches.open(CACHE);
    await Promise.allSettled(STATIC_ASSETS.map(asset => cache.add(asset)));
    await self.skipWaiting();
  })());
});

self.addEventListener("activate", event => {
  event.waitUntil((async () => {
    const keys = await caches.keys();
    await Promise.all(keys.filter(key => key !== CACHE && (key.startsWith(CACHE_PREFIX) || key.startsWith(LEGACY_CACHE_PREFIX))).map(key => caches.delete(key)));
    await self.clients.claim();
  })());
});

self.addEventListener("message", event => {
  if (event.data?.type === "SKIP_WAITING") self.skipWaiting();
});

self.addEventListener("fetch", event => {
  if (event.request.method !== "GET") return;
  const target = new URL(event.request.url);
  if (target.origin !== self.location.origin) return;
  if (event.request.mode === "navigate") {
    event.respondWith(fetchNavigation(event.request));
    return;
  }
  if (target.pathname.startsWith(`${BASE}/static/`)) {
    event.respondWith(cacheStatic(event.request).catch(() => caches.match(event.request)));
  }
});
