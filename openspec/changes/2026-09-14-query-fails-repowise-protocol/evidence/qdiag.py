import json,re,subprocess,sys,os,statistics
B=sys.argv[1]; tree=os.path.expanduser('~/ctx-bench-arena/bakeoff-trees/lb-ctx-optimize-django-django')
tasks=[t for t in json.load(open(os.path.expanduser('~/ctx-bench-arena/repowise-bench/data/swe_qa/tasks.json'))) if t['repo']=='django/django']
PATH=re.compile(r'((?:django|tests|docs|scripts)/[\w/.\-]+\.(?:py|txt|html|js))')
rows=[]
for t in tasks:
    gold={p for p in PATH.findall(t['answer']) if os.path.exists(os.path.join(tree,p))}
    p=subprocess.run([B,'query',t['question']],cwd=tree,capture_output=True,text=True)
    hits=[]
    for line in p.stdout.splitlines():
        m=re.match(r'^\S.*?\]\s+(\S+\.(?:py|txt|html|js|md))\b',line)
        if m and m.group(1) not in hits: hits.append(m.group(1))
    ranks=[hits.index(g)+1 for g in gold if g in hits]
    rows.append(dict(id=t['id'],gold=len(gold),found=len(ranks),first=min(ranks) if ranks else None,files=len(hits),bytes=len(p.stdout),rc=p.returncode))
g=[r for r in rows if r['gold']]
print("questions",len(rows),"with gold paths",len(g))
print("empty stdout",sum(r['bytes']==0 for r in rows),"nonzero rc",sum(r['rc']!=0 for r in rows))
print("any gold file in output: %d/%d"%(sum(r['found']>0 for r in g),len(g)))
print("gold file ranked #1 file: %d/%d"%(sum(r['first']==1 for r in g),len(g)))
print("file coverage mean %.3f"%statistics.mean(r['found']/r['gold'] for r in g))
print("files served median",statistics.median(r['files'] for r in rows),"bytes median",statistics.median(r['bytes'] for r in rows))
json.dump(rows,open(sys.argv[2],'w'),indent=1)
for r in sorted(g,key=lambda r:(r['found']/r['gold'])):
    if r['found']==0: print("  MISS",r['id'],"gold",r['gold'],"files",r['files'])
