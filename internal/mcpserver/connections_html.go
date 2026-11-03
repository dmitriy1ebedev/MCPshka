package mcpserver

// connectionsHTML is the «Подключения» page. All data is rendered with
// textContent; the CSP nonce is injected into the single <script> tag.
const connectionsHTML = `<!doctype html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Подключения MCPshka</title>
<style>
:root{color-scheme:light dark;--bg:#f6f7f9;--card:#fff;--ink:#16181d;--mute:#5d6470;--line:#dde1e7;--ok:#137a3a;--bad:#b42318;--warn:#9a6700;--acc:#2457d6}
@media (prefers-color-scheme:dark){:root{--bg:#111318;--card:#1a1d24;--ink:#e8eaee;--mute:#9aa1ad;--line:#2c313b;--ok:#4cc27a;--bad:#ff7b6e;--warn:#e0b341;--acc:#7aa2ff}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:15px/1.45 -apple-system,system-ui,Segoe UI,Roboto,sans-serif}
main{max-width:760px;margin:0 auto;padding:16px}h1{font-size:22px;margin:4px 0 2px}h2{font-size:15px;margin:22px 0 8px;color:var(--mute);text-transform:uppercase;letter-spacing:.04em}
.sub{color:var(--mute);margin:0 0 12px}.card{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:12px 14px;margin:0 0 10px}
.row{display:flex;gap:8px;align-items:baseline;justify-content:space-between;flex-wrap:wrap}.t{font-weight:600}.why,.hint,.meta{color:var(--mute);font-size:13px;margin-top:4px;overflow-wrap:anywhere}
.st{font-size:12px;font-weight:600;padding:2px 8px;border-radius:999px;border:1px solid currentColor;white-space:nowrap}
.connected{color:var(--ok)}.invalid,.missing{color:var(--bad)}.saved,.needs_app,.unknown{color:var(--warn)}.planned{color:var(--mute)}
form,.acts{display:flex;gap:8px;margin-top:8px;flex-wrap:wrap}input{flex:1 1 220px;min-width:0;padding:9px 10px;border:1px solid var(--line);border-radius:8px;background:var(--bg);color:var(--ink);font:inherit}
button{padding:9px 14px;border:0;border-radius:8px;background:var(--acc);color:#fff;font:inherit;font-weight:600}button.sec{background:transparent;color:var(--acc);border:1px solid var(--acc)}button:disabled{opacity:.5}
a{color:var(--acc)}.msg{font-size:13px;margin-top:6px;overflow-wrap:anywhere}.code{font:600 22px ui-monospace,Menlo,monospace;letter-spacing:.08em}
#status{min-height:1.4em;color:var(--mute)}
</style></head><body><main>
<h1>Подключения</h1><p class="sub">Токены, облака и вход агентов MCPshka. Секреты только записываются: страница показывает аккаунт, права и последние 4 символа.</p>
<section id="gate" class="card"><div class="t">Вход через Face ID</div><div class="why">Сессия на 30 минут в этом браузере.</div><div class="acts"><button id="login">Войти</button></div></section>
<p id="status"></p><div id="list" hidden></div>
<div class="acts" id="tail" hidden><button class="sec" id="logout">Выйти</button></div>
</main><script>
const $=id=>document.getElementById(id);const status=$('status');
const b64bytes=x=>{const s=x.replace(/-/g,'+').replace(/_/g,'/');const a=atob(s+'='.repeat((4-s.length%4)%4));return Uint8Array.from(a,c=>c.charCodeAt(0));};
const bytesb64=x=>{const b=new Uint8Array(x);let s='';for(const v of b)s+=String.fromCharCode(v);return btoa(s).replace(/=/g,'').replace(/\+/g,'-').replace(/\//g,'_');};
const getOptions=o=>{const p=structuredClone(o.publicKey||o);p.challenge=b64bytes(p.challenge);for(const x of (p.allowCredentials||[]))x.id=b64bytes(x.id);return {publicKey:p};};
const serialize=c=>({id:c.id,rawId:bytesb64(c.rawId),type:c.type,authenticatorAttachment:c.authenticatorAttachment,clientExtensionResults:c.getClientExtensionResults(),response:Object.fromEntries(['clientDataJSON','authenticatorData','signature','userHandle'].filter(k=>c.response[k]).map(k=>[k,bytesb64(c.response[k])]))});
async function call(path,body){const r=await fetch(path,{method:body?'POST':'GET',headers:body?{'Content-Type':'application/json'}:{},body:body?JSON.stringify(body):undefined,cache:'no-store',credentials:'same-origin'});let d={};try{d=await r.json();}catch(e){}if(!r.ok){const e=Error(d.error||('HTTP '+r.status));e.status=r.status;throw e;}return d;}
const el=(tag,cls,text)=>{const e=document.createElement(tag);if(cls)e.className=cls;if(text!==undefined)e.textContent=text;return e;};
const LABEL={connected:'подключено',invalid:'токен отклонён',saved:'сохранён, не проверен',missing:'не подключено',needs_app:'нужно OAuth-приложение',unknown:'проверьте вход',planned:'скоро'};
function checkLine(c){if(!c)return '';const p=[];if(c.account)p.push('аккаунт '+c.account);if(c.scopes)p.push('права: '+c.scopes);if(c.expires)p.push('до '+c.expires);if(c.detail)p.push(c.detail);return p.join(' · ');}
function tokenForm(c,box,msg){const f=el('form');const i=el('input');i.type='password';i.autocomplete='off';i.placeholder=c.state==='missing'?'вставьте токен':'новый токен (заменит '+(c.last4||'текущий')+')';const b=el('button',null,'Проверить и сохранить');f.append(i,b);
 f.onsubmit=async e=>{e.preventDefault();if(!i.value.trim())return;b.disabled=true;msg.textContent='Проверяю у провайдера…';try{const r=await call('/connections/api/token',{id:c.id,token:i.value});i.value='';msg.textContent='Сохранён '+r.last4+'. '+checkLine(r.check);await load();}catch(x){msg.textContent=x.message;if(x.status===401)relogin();}b.disabled=false;};box.append(f);
 if(c.state!=='missing'){const a=el('div','acts');const k=el('button','sec','Проверить сейчас');k.onclick=async()=>{k.disabled=true;msg.textContent='Проверяю…';try{const r=await call('/connections/api/check',{id:c.id});msg.textContent=(r.check.ok?'Работает. ':'Не работает. ')+checkLine(r.check);await load();}catch(x){msg.textContent=x.message;}k.disabled=false;};a.append(k);box.append(a);}}
function cloudForm(c,box,msg){if(c.redirect_uri)box.append(el('div','meta','Redirect URI для приложения: '+c.redirect_uri));
 const f=el('form');const id=el('input');id.placeholder='Client ID';id.autocomplete='off';const sec=el('input');sec.type='password';sec.placeholder='Client secret';sec.autocomplete='off';const b=el('button','sec','Сохранить приложение');f.append(id,sec,b);
 f.onsubmit=async e=>{e.preventDefault();b.disabled=true;try{await call('/connections/api/cloud-app',{id:c.id,clientid:id.value,clientsecret:sec.value});id.value=sec.value='';msg.textContent='Приложение сохранено. Теперь «Подключить».';await load();}catch(x){msg.textContent=x.message;}b.disabled=false;};box.append(f);
 if(c.state!=='needs_app'){const a=el('div','acts');const k=el('button',null,c.state==='connected'?'Переподключить':'Подключить');k.onclick=async()=>{k.disabled=true;try{const r=await call('/connections/api/cloud-connect',{id:c.id});location.assign(r.url);}catch(x){msg.textContent=x.message;k.disabled=false;}};a.append(k);box.append(a);}}
function agentForm(c,box,msg){const a=el('div','acts');const k=el('button',null,'Войти по коду');const s=el('button','sec','Статус');a.append(k,s);box.append(a);
 const show=r=>{msg.replaceChildren();if(r.url){const l=el('a',null,r.url);l.href=r.url;l.target='_blank';l.rel='noopener';msg.append(el('div',null,'1. Откройте: '),l,el('div',null,'2. Введите код:'),el('div','code',r.code||'…'),el('div','meta','Код живёт 15 минут. После входа нажмите «Статус».'));}else msg.textContent=r.message||r.state||'';};
 k.onclick=async()=>{k.disabled=true;msg.textContent='Запрашиваю код…';try{show(await call('/connections/api/agent-login',{id:c.id}));}catch(x){msg.textContent=x.message;}k.disabled=false;};
 s.onclick=async()=>{try{show(await call('/connections/api/agent-status',{id:c.id}));}catch(x){msg.textContent=x.message;}};}
function render(list){const root=$('list');root.replaceChildren();let group='';
 for(const c of list){if(c.group!==group){group=c.group;root.append(el('h2',null,group));}
  const box=el('section','card');const head=el('div','row');head.append(el('span','t',c.title),el('span','st '+c.state,LABEL[c.state]||c.state));box.append(head,el('div','why',c.why));
  const meta=[];if(c.last4)meta.push('токен '+c.last4);if(c.updated)meta.push('обновлён '+c.updated);const cl=checkLine(c.check);if(cl)meta.push(cl);if(meta.length)box.append(el('div','meta',meta.join(' · ')));
  if(c.hint){const h=el('div','hint',c.hint+' ');if(c.hint_url){const l=el('a',null,'Открыть');l.href=c.hint_url;l.target='_blank';l.rel='noopener';h.append(l);}box.append(h);}
  const msg=el('div','msg');
  if(c.kind==='token')tokenForm(c,box,msg);else if(c.kind==='cloud')cloudForm(c,box,msg);else if(c.kind==='agent')agentForm(c,box,msg);
  box.append(msg);root.append(box);}}
async function load(){const d=await call('/connections/api/catalog');render(d.connections);$('gate').hidden=true;$('list').hidden=false;$('tail').hidden=false;status.textContent='';}
function relogin(){$('gate').hidden=false;$('list').hidden=true;$('tail').hidden=true;status.textContent='Сессия истекла — войдите снова.';}
$('login').onclick=async()=>{const b=$('login');b.disabled=true;status.textContent='Жду Face ID…';try{const s=await call('/connections/login',{});const c=await navigator.credentials.get(getOptions(s.options));await call('/approval/'+s.id+'/finish',{credential:serialize(c)});await call('/connections/session',{});await load();}catch(x){status.textContent=String(x.message||x);}b.disabled=false;};
$('logout').onclick=async()=>{try{await call('/connections/logout',{});}catch(e){}relogin();status.textContent='Вы вышли.';};
load().catch(e=>{if(e.status!==401)status.textContent=e.message;});
</script></body></html>`
