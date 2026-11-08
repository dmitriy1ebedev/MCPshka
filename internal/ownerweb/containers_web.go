package ownerweb

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mcpshka/internal/containerctl"
)

// «Контейнеры» (owner 08.11: «нативно, просто, удобно, быстро»): every Docker
// container of the host, derived live — no hand-kept list — with state,
// health, restarts and usage; start/stop/restart and a log tail behind the
// same Face ID session as «Подключения». The root broker family "containers"
// (internal/containerctl) does the work and heals a dead containerd task.

type containerRequest struct {
	Container string `json:"container"`
	Action    string `json:"action"`
	Lines     int    `json:"lines"`
}

func (p *connPortal) containersPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	nonce := RandomHex(16)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, strings.Replace(containersHTML, "<script>", "<script nonce=\""+nonce+"\">", 1))
}

// containersAPI serves list (GET), container-act and container-logs (POST).
func (p *connPortal) containersAPI(ctx context.Context, w http.ResponseWriter, r *http.Request, action string) {
	var args []string
	switch {
	case action == "containers" && r.Method == http.MethodGet:
		args = []string{"list"}
	case (action == "container-act" || action == "container-logs") && r.Method == http.MethodPost:
		var in containerRequest
		if err := ReadBody(r, &in); err != nil {
			JSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
			return
		}
		if !containerctl.ValidName(in.Container) {
			JSON(w, map[string]string{"error": "неверное имя контейнера"}, http.StatusBadRequest)
			return
		}
		if action == "container-act" {
			switch in.Action {
			case "start", "stop", "restart":
			default:
				JSON(w, map[string]string{"error": "действие: start, stop или restart"}, http.StatusBadRequest)
				return
			}
			args = []string{"act", in.Container, in.Action}
		} else {
			args = []string{"logs", in.Container, strconv.Itoa(min(max(in.Lines, 1), containerctl.MaxLogLines))}
		}
	default:
		http.NotFound(w, r)
		return
	}
	if p.broker == nil {
		JSON(w, map[string]string{"error": "брокер недоступен"}, http.StatusServiceUnavailable)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	raw, err := p.broker(cctx, "containers", args...)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		JSON(w, map[string]string{"error": err.Error()}, status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(json.RawMessage(raw))
}

const containersHTML = `<!doctype html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Контейнеры — MCPshka</title><style>
:root{color-scheme:light dark;--bg:#f6f7f9;--card:#fff;--ink:#16181d;--mute:#5d6470;--line:#dde1e7;--ok:#137a3a;--bad:#b42318;--warn:#9a6700;--acc:#2457d6}
@media (prefers-color-scheme:dark){:root{--bg:#111318;--card:#1a1d24;--ink:#e8eaee;--mute:#9aa1ad;--line:#2c313b;--ok:#4cc27a;--bad:#ff7b6e;--warn:#e0b341;--acc:#7aa2ff}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:15px/1.45 -apple-system,system-ui,Segoe UI,Roboto,sans-serif}
main{max-width:760px;margin:0 auto;padding:16px}h1{font-size:22px;margin:4px 0 2px}.sub{color:var(--mute);margin:0 0 12px}a{color:var(--acc)}
.card{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:12px 14px;margin:0 0 10px}
.row{display:flex;gap:8px;align-items:baseline;justify-content:space-between;flex-wrap:wrap}.t{font-weight:600;overflow-wrap:anywhere}.meta{color:var(--mute);font-size:13px;margin-top:4px;overflow-wrap:anywhere}
.st{font-size:12px;font-weight:600;padding:2px 8px;border-radius:999px;border:1px solid currentColor;white-space:nowrap}.ok{color:var(--ok)}.bad{color:var(--bad)}.warn{color:var(--warn)}
.acts{display:flex;gap:8px;margin-top:8px;flex-wrap:wrap}button{min-height:40px;padding:9px 14px;border:0;border-radius:8px;background:var(--acc);color:#fff;font:inherit;font-weight:600}button.sec{background:transparent;color:var(--acc);border:1px solid var(--acc)}button:disabled{opacity:.5}
pre{background:var(--bg);border:1px solid var(--line);border-radius:8px;padding:8px;font:12px/1.4 ui-monospace,Menlo,monospace;max-height:360px;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere;margin:8px 0 0}
#status{min-height:1.4em;color:var(--mute)}.msg{font-size:13px;margin-top:6px;overflow-wrap:anywhere}
@media (max-width:560px){.acts button{flex:1 1 40%}}
</style></head><body><main>
<h1>Контейнеры</h1><p class="sub">Все контейнеры H96 прямо из Docker. Упавшие — сверху. <a href="/connections">← Подключения</a></p>
<div id="status">Загрузка…</div><div id="list"></div>
<script>
const $=s=>document.querySelector(s);
async function call(path,body){const r=await fetch(path,{method:body?'POST':'GET',headers:body?{'Content-Type':'application/json'}:{},body:body?JSON.stringify(body):undefined,cache:'no-store',credentials:'same-origin'});let d={};try{d=await r.json();}catch(e){}if(!r.ok){const e=Error(d.error||('HTTP '+r.status));e.status=r.status;throw e;}return d;}
function el(tag,cls,text){const e=document.createElement(tag);if(cls)e.className=cls;if(text!==undefined)e.textContent=text;return e;}
function badge(c){if(c.state!=='running')return['bad',c.state==='restarting'?'перезапуск':'остановлен'];if(c.health==='unhealthy')return['bad','нездоров'];if(c.health==='starting')return['warn','запуск'];return['ok','работает'];}
function card(c){const box=el('div','card');const row=el('div','row');row.append(el('span','t',c.name));const [cls,txt]=badge(c);row.append(el('span','st '+cls,txt));box.append(row);
const bits=[c.status,c.image];if(c.cpu)bits.push('CPU '+c.cpu);if(c.memory)bits.push('RAM '+c.memory.split(' / ')[0]);if(c.restarts)bits.push('рестартов: '+c.restarts);if(c.compose)bits.push('compose: '+c.compose);box.append(el('div','meta',bits.filter(Boolean).join(' · ')));
const acts=el('div','acts');const msg=el('div','msg');const logs=el('pre');logs.hidden=true;
const act=(a,label)=>{const b=el('button',a==='start'?'':'sec',label);b.onclick=async()=>{if(a==='stop'&&!confirm('Остановить '+c.name+'?'))return;acts.querySelectorAll('button').forEach(x=>x.disabled=true);msg.textContent='Выполняю…';try{const d=await call('/connections/api/container-act',{container:c.name,action:a});msg.textContent=(d.healed?'Убрал зависшую задачу containerd. ':'')+'Готово.';setTimeout(load,800);}catch(e){msg.textContent='Ошибка: '+e.message;acts.querySelectorAll('button').forEach(x=>x.disabled=false);}};return b;};
if(c.state==='running'){acts.append(act('restart','Перезапустить'),act('stop','Остановить'));}else{acts.append(act('start','Запустить'));}
const lb=el('button','sec','Логи');lb.onclick=async()=>{if(!logs.hidden){logs.hidden=true;return;}logs.hidden=false;logs.textContent='Загрузка…';try{const d=await call('/connections/api/container-logs',{container:c.name,lines:200});logs.textContent=d.logs||'(пусто)';logs.scrollTop=logs.scrollHeight;}catch(e){logs.textContent='Ошибка: '+e.message;}};acts.append(lb);
box.append(acts,msg,logs);return box;}
async function load(){try{const d=await call('/connections/api/containers');const list=d.containers||[];const down=list.filter(c=>c.state!=='running').length;$('#status').textContent=list.length+' контейнеров'+(down?', не работают: '+down:', все работают');$('#list').replaceChildren(...list.map(card));}catch(e){if(e.status===401){$('#status').replaceChildren('Нужен вход через Face ID: ',Object.assign(el('a','','открыть «Подключения»'),{href:'/connections'}));}else{$('#status').textContent='Ошибка: '+e.message;}}}
load();setInterval(()=>{if(!document.hidden&&!document.querySelector('pre:not([hidden])'))load();},15000);
</script></main></body></html>`
