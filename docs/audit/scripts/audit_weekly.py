import json,glob,collections,datetime
files=sorted(glob.glob('/var/lib/mcpshka/audit.jsonl*'), key=lambda f:(f=='/var/lib/mcpshka/audit.jsonl', f))
W=collections.defaultdict(collections.Counter); tools=collections.defaultdict(set); unk=collections.defaultdict(collections.Counter)
rej=collections.defaultdict(collections.Counter)
def wk(t):
  d=datetime.date.fromisoformat(t[:10]); return (d-datetime.timedelta(days=d.weekday())).isoformat()
for f in files:
  for line in open(f,errors='replace'):
    try:o=json.loads(line)
    except: continue
    t=o.get('time','');
    if not t: continue
    w=wk(t); ty=o.get('type'); r=str(o.get('result','')); d=o.get('details') or {}
    if ty=='mutation_contract':
      tl=d.get('tool','?'); tools[w].add(tl)
      if r=='started': W[w]['mc_started']+=1
      if r=='UNKNOWN': W[w]['mc_UNKNOWN']+=1; unk[w][tl]+=1
      if r=='rejected_no_effect': W[w]['mc_rejected']+=1; rej[w][(tl,d.get('reason_code',''))]+=1
    if ty=='job_finished': W[w]['job_'+r]+=1
    if ty=='job_started' and r=='QUEUED': W[w]['job_queued']+=1
    if 'OWNER_BUSY' in line: W[w]['OWNER_BUSY']+=1
    if 'FENCED' in line: W[w]['FENCED']+=1
    if 'HOLD_EVIDENCE' in line: W[w]['HOLD_EVIDENCE']+=1
    if 'BROKER_CIRCUIT_OPEN' in r: W[w]['broker_circuit_open']+=1
    if ty in('workflow_maintenance','idempotency_pruned','self_heal_pass') and ('deadline' in r or 'TIMEOUT' in r or 'budget init' in r): W[w]['state_timeout']+=1
    if ty=='executor_self_heal' and 'UNKNOWN' in r: W[w]['selfheal_unknown']+=1
    if ty=='project_lease_recovery': W[w]['lease_recovery_'+r[:20]]+=1
    if ty=='project_lease_acquire': W[w]['lease_acq']+=1
    if ty=='project_lease_release' and 'OWNER_BUSY' in r: W[w]['release_owner_busy']+=1
keys=['mc_started','mc_UNKNOWN','mc_rejected','job_done','job_failed','job_timed_out','job_queued','lease_acq','release_owner_busy','OWNER_BUSY','FENCED','HOLD_EVIDENCE','broker_circuit_open','state_timeout','selfheal_unknown']
print('week|tools|'+'|'.join(keys))
for w in sorted(W):
  print(w+'|'+str(len(tools[w]))+'|'+'|'.join(str(W[w][k]) for k in keys))
print()
for w in sorted(unk): print('UNK',w,unk[w].most_common(6))
for w in sorted(rej): print('REJ',w,rej[w].most_common(5))
