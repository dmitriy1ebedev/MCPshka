package ownerweb

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"sync"
	"time"

	"mcpshka/internal/webpush"
)

// PushStore is set by the server; nil keeps the PWA pages but disables pushes.
var PushStore *webpush.Store

const pwaManifest = `{"name":"MCPshka","short_name":"MCPshka","id":"/connections/push","start_url":"/connections/push","scope":"/","display":"standalone","background_color":"#111827","theme_color":"#111827","icons":[{"src":"/connections/push/icon-192.png","sizes":"192x192","type":"image/png","purpose":"any"},{"src":"/connections/push/icon-512.png","sizes":"512x512","type":"image/png","purpose":"any"}]}`

// The worker only shows pushes and opens their link; it caches nothing, so
// the portal is never served stale. WebKit has no WindowClient.navigate and
// /approval/ is outside the worker scope, so an open PWA only came to the
// front (01.12); without a working navigate the link opens via openWindow.
const pwaWorker = `self.addEventListener('install',e=>self.skipWaiting());
self.addEventListener('activate',e=>e.waitUntil(self.clients.claim()));
self.addEventListener('push',e=>{let d={title:'MCPshka',body:'',url:'/connections'};try{d={...d,...e.data.json()}}catch{}
e.waitUntil(self.registration.showNotification(d.title,{body:d.body,icon:'/connections/push/icon-192.png',badge:'/connections/push/icon-192.png',tag:d.tag||undefined,data:{url:d.url||'/connections'}}))});
self.addEventListener('notificationclick',e=>{e.notification.close();const url=new URL(e.notification.data?.url||'/connections',self.location.origin);if(url.origin!==self.location.origin){
if(e.notification.tag==='gigaide-open'&&url.protocol==='https:'&&!url.username&&!url.password)e.waitUntil(clients.openWindow(url.href));return;}
e.waitUntil(clients.matchAll({type:'window',includeUncontrolled:true}).then(async ws=>{for(const w of ws){if(typeof w.navigate==='function'){try{const n=await w.navigate(url.href);if(n)return n.focus()}catch{}}}return clients.openWindow(url.href)}))});
`

const pwaPage = `<!doctype html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>MCPshka — уведомления</title><link rel="manifest" href="/connections/push/manifest.webmanifest"><link rel="apple-touch-icon" href="/connections/push/icon-192.png">
<meta name="apple-mobile-web-app-capable" content="yes"><meta name="theme-color" content="#111827">
<style>body{font:17px -apple-system,system-ui,sans-serif;background:#111827;color:#f9fafb;margin:0;padding:24px;max-width:560px}
button{font:inherit;padding:12px 18px;border-radius:12px;border:0;background:#2563eb;color:#fff;margin:6px 0;width:100%}
button.sec{background:#374151}a{color:#93c5fd}p{line-height:1.45}#s{color:#d1d5db}</style></head><body>
<h2>MCPshka · уведомления</h2><p id="s">Проверяю…</p>
<button id="on" hidden>Включить уведомления</button><button id="test" class="sec" hidden>Прислать проверочное</button>
<p><a href="/connections">Подключения</a></p><script src="/connections/push/app.js"></script></body></html>`

const pwaScript = `(async()=>{const s=document.getElementById('s'),on=document.getElementById('on'),test=document.getElementById('test');
const say=t=>{s.textContent=t};const b=x=>{const p='='.repeat((4-x.length%4)%4),r=atob((x+p).replace(/-/g,'+').replace(/_/g,'/'));return Uint8Array.from(r,c=>c.charCodeAt(0))};
const api=async(p,o)=>{const r=await fetch(p,{credentials:'same-origin',headers:{'Content-Type':'application/json'},...o});const j=await r.json().catch(()=>({}));if(!r.ok)throw new Error(j.error||('HTTP '+r.status));return j};
const standalone=matchMedia('(display-mode: standalone)').matches||navigator.standalone;
if(!('serviceWorker'in navigator)){say('Браузер не поддерживает уведомления.');return}
const reg=await navigator.serviceWorker.register('/connections/sw.js',{scope:'/connections/'});await navigator.serviceWorker.ready;
let st;try{st=await api('/connections/push/state')}catch(e){say('Ошибка: '+e.message);return}
if(!st.authed){s.innerHTML='Сначала войдите по Face ID на странице <a href="/connections">Подключения</a>, затем вернитесь сюда.';return}
if(!('PushManager'in window)){say(standalone?'Уведомления недоступны: нужна iOS 16.4 или новее.':'На iPhone: «Поделиться» → «На экран Домой», откройте MCPshka с экрана Домой и включите уведомления там.');return}
const cur=await reg.pushManager.getSubscription();
say(cur&&st.mine?'Уведомления включены на этом устройстве. Устройств: '+st.count+'.':'Уведомления на этом устройстве выключены.');
on.hidden=!!(cur&&st.mine);test.hidden=!(cur&&st.mine);
on.onclick=async()=>{try{const p=await Notification.requestPermission();if(p!=='granted'){say('Разрешение не выдано — включите в Настройках iPhone → Уведомления → MCPshka.');return}
const sub=(await reg.pushManager.getSubscription())||await reg.pushManager.subscribe({userVisibleOnly:true,applicationServerKey:b(st.public_key)});
await api('/connections/push/subscribe',{method:'POST',body:JSON.stringify(sub.toJSON())});say('Готово: уведомления включены.');on.hidden=true;test.hidden=false}catch(e){say('Ошибка: '+e.message)}};
test.onclick=async()=>{try{const r=await api('/connections/push/test',{method:'POST',body:'{}'});say('Отправлено устройствам: '+r.sent+'.')}catch(e){say('Ошибка: '+e.message)}};
})();`

var (
	iconOnce sync.Once
	icons    map[int][]byte
)

// icon draws the app tile: a dark square with a blue rounded «M»-less mark —
// generated, so there is no binary asset to ship.
func icon(size int) []byte {
	iconOnce.Do(func() {
		icons = map[int][]byte{}
		for _, n := range []int{192, 512} {
			img := image.NewRGBA(image.Rect(0, 0, n, n))
			bg, fg := color.RGBA{17, 24, 39, 255}, color.RGBA{37, 99, 235, 255}
			for y := 0; y < n; y++ {
				for x := 0; x < n; x++ {
					c := bg
					// three vertical bars and a top beam: a stylised «M»
					u, v := x*16/n, y*16/n
					if v >= 4 && v < 12 && (u == 4 || u == 7 || u == 8 || u == 11) || v == 4 && u >= 4 && u <= 11 {
						c = fg
					}
					img.SetRGBA(x, y, c)
				}
			}
			var buf bytes.Buffer
			_ = png.Encode(&buf, img)
			icons[n] = buf.Bytes()
		}
	})
	return icons[size]
}

// PushSubject is the VAPID "sub": the portal origin.
func PushSubject() string {
	origin, _ := OriginConfigured()
	return origin
}

func pwaStatic(body, ctype, csp string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !portalGuard(w, r) {
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if csp != "" {
			w.Header().Set("Content-Security-Policy", csp)
		}
		w.Header().Set("Content-Type", ctype)
		_, _ = w.Write([]byte(body))
	}
}

func pwaIcon(size int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !portalGuard(w, r) {
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(icon(size))
	}
}

// pushAPI: state is readable after login only; subscribe and test need the
// Face ID connections session (a stranger's subscription would receive
// approval links).
func pushAPI(w http.ResponseWriter, r *http.Request) {
	if !portalGuard(w, r) {
		return
	}
	authed := connWeb.authed(r)
	path := strings.TrimPrefix(r.URL.Path, "/connections/push/")
	if path == "state" && r.Method == http.MethodGet {
		out := map[string]any{"authed": authed}
		if authed && PushStore != nil {
			key, err := PushStore.PublicKey()
			if err != nil {
				jsonErr(w, "ключ уведомлений недоступен", http.StatusServiceUnavailable)
				return
			}
			subs, _ := PushStore.List()
			out["public_key"], out["count"] = key, len(subs)
			out["mine"] = len(subs) > 0
		}
		JSON(w, out, http.StatusOK)
		return
	}
	if !authed {
		jsonErr(w, "войдите по Face ID на странице Подключения", http.StatusForbidden)
		return
	}
	if PushStore == nil {
		jsonErr(w, "уведомления не настроены на сервере", http.StatusServiceUnavailable)
		return
	}
	switch {
	case path == "subscribe" && r.Method == http.MethodPost:
		var sub webpush.Subscription
		if err := ReadBody(r, &sub); err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := PushStore.Add(sub); err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		JSON(w, map[string]bool{"ok": true}, http.StatusOK)
	case path == "test" && r.Method == http.MethodPost:
		origin, _ := OriginConfigured()
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		n, err := PushStore.Send(ctx, origin, webpush.Message{Title: "MCPshka", Body: "Проверка: уведомления работают", URL: "/connections/push", Tag: "test"})
		if err != nil {
			jsonErr(w, "сервис уведомлений отказал: "+err.Error(), http.StatusBadGateway)
			return
		}
		JSON(w, map[string]int{"sent": n}, http.StatusOK)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func registerPWARoutes(mux *http.ServeMux) {
	page := "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; img-src 'self'; manifest-src 'self'; worker-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	// Everything lives under /connections/: the public Caddy allowlist already
	// passes it, and the session cookie is scoped there.
	mux.HandleFunc("/connections/push/manifest.webmanifest", pwaStatic(pwaManifest, "application/manifest+json", ""))
	mux.HandleFunc("/connections/sw.js", pwaStatic(pwaWorker, "text/javascript; charset=utf-8", ""))
	mux.HandleFunc("/connections/push/icon-192.png", pwaIcon(192))
	mux.HandleFunc("/connections/push/icon-512.png", pwaIcon(512))
	mux.HandleFunc("/connections/push", pwaStatic(pwaPage, "text/html; charset=utf-8", page))
	mux.HandleFunc("/connections/push/app.js", pwaStatic(pwaScript, "text/javascript; charset=utf-8", ""))
	mux.HandleFunc("/connections/push/", pushAPI)
}
