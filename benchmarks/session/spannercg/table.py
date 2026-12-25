"""Medians per tool and corpus from run.sh results: python3 table.py <results dir>"""
import json,glob,os,statistics as st,sys
O=sys.argv[1]
def j(c,t): return [json.load(open(p))['results'][0] for p in sorted(glob.glob(f'{O}/{c}-{t}-[0-9].json'))]
for c in ['go-gin','py-flask','ts-hono','go-kubernetes']:
  for t in ['ctx-optimize','ctx-optimize-modules','spannercg','spannercg-explore']:
    R=j(c,t)
    if not R: continue
    m=st.median
    q=lambda cl:m([x['seconds'] for r in R for ph in [r['cold_queries']]+r['rounds'] for x in ph['queries'] if x['class']==cl and 'seconds' in x])*1000
    sc=lambda cl:'%d/%d'%(sum(x.get('correct',0) for x in R[0]['cold_queries']['queries'] if x['class']==cl),sum(1 for x in R[0]['cold_queries']['queries'] if x['class']==cl))
    print(f"{c:14}{t:22} n={len(R)} cold {m([r['build']['seconds'] for r in R]):.2f} edit {m([r['rounds'][0]['incremental']['seconds'] for r in R]):.2f} touch {m([r['rounds'][1]['incremental']['seconds'] for r in R]):.2f} idx {R[0]['build']['index_bytes']/1e6:.1f} peak {m([r['build']['rss'] for r in R])/1e9:.2f} find {q('locate'):.0f} callers {q('relate'):.0f} | find {sc('locate')} callers {sc('relate')}")
