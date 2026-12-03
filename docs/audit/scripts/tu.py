import json;d=json.load(open("/var/lib/mcpshka/tool-usage.json"))["tools"]
tot=sum(v["calls"] for v in d.values()); er=sum(v.get("errors",0) for v in d.values())
print("tools",len(d),"calls",tot,"errors",er)
rows=sorted(d.items(), key=lambda kv:-kv[1].get("errors",0))[:35]
for k,v in rows: print(k, v["calls"], "err", v.get("errors",0), "rec", v.get("recovered",0), "FAILING" if v.get("failing") else "", v["last"][:10])
print("rarely used (<5 calls):", sum(1 for v in d.values() if v["calls"]<5))
