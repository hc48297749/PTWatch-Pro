const CACHE="ptwatch-v2.0.1";
const BASE=new URL(self.registration.scope).pathname.replace(/\/$/,"");
self.addEventListener("install",e=>e.waitUntil(caches.open(CACHE).then(c=>c.addAll([`${BASE}/static/app.css?v=2.0.1`,`${BASE}/static/fonts.css?v=2.0.1`,`${BASE}/static/app.js?v=2.0.1`,`${BASE}/static/icon.svg`]))));
self.addEventListener("activate",e=>e.waitUntil(caches.keys().then(keys=>Promise.all(keys.filter(k=>k!==CACHE).map(k=>caches.delete(k))))));
self.addEventListener("fetch",e=>{if(e.request.method!=="GET")return;e.respondWith(fetch(e.request).then(r=>{if(e.request.url.includes("/static/fonts/"))caches.open(CACHE).then(c=>c.put(e.request,r.clone()));return r}).catch(()=>caches.match(e.request)))});
