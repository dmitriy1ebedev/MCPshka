import json,glob,collections,re,sys
files=sorted(glob.glob('/var/lib/mcpshka/audit.jsonl*'), key=lambda f:(f=='/var/lib/mcpshka/audit.jsonl', f))
types=collections.Counter(); days=collections.defaultdict(collections.Counter)
codes=collections.defaultdict(collections.Counter)
CODES=['OWNER_BUSY','FENCED_UNKNOWN','HOLD_EVIDENCE_MISSING','NOT_FOUND','reconciliation_required','APPROVAL','UNKNOWN','HOLD','TIMEOUT','LEASE','STALE','DENIED','CONFLICT']
n=0; first=None; last=None; results=collections.Counter()
for f in files:
  for line in open(f,errors='replace'):
    n+=1
    try:o=json.loads(line)
    except: continue
    t=o.get('time','')[:10]; first=first or t; last=t
    ty=o.get('type'); types[ty]+=1; days[t][ty]+=1
    s=line
    for c in CODES:
      if c in s: codes[t][c]+=1
    r=str(o.get('result',''))[:40]; results[(ty,r)]+=1
print('lines',n,'range',first,last,'files',len(files))
print('TYPES',types.most_common(60))
print('RESULTS',[x for x in results.most_common(80)])
json.dump({'days':days,'codes':codes},open('./audit_days.json','w'))
