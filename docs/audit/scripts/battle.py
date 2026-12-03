import json,glob,collections,re
f='/var/lib/mcpshka/audit.jsonl'
c=collections.Counter(); ex={}; tl=collections.Counter(); hours=collections.Counter()
for line in open(f,errors='replace'):
  o=json.loads(line); t=o['time']
  if t<'2026-12-02T12:00': continue
  ty=o.get('type'); r=str(o.get('result','')); d=o.get('details') or {}
  if ty=='mutation_contract':
    tool=d.get('tool','?')
    if r=='started': tl[tool]+=1; hours[t[:13]]+=1
    if r in('UNKNOWN','rejected_no_effect'):
      rc=d.get('reason_code') or d.get('error','')[:60] or '-'
      k=(tool,r,str(rc)[:80]); c[k]+=1; ex.setdefault(k,line[:600])
  elif any(s in r for s in ('BUSY','FENCED','HOLD','UNKNOWN','denied','DENIED','NOT_FOUND','failed','error')):
    k=(ty,r[:90]); c[k]+=1; ex.setdefault(k,line[:400])
print('calls by tool',tl.most_common(40))
print('calls/hour',sorted(hours.items()))
for k,v in c.most_common(30): print(v,k)
