#!/usr/bin/env python3
"""A/B of two ctx-optimize binaries on arena corpora (macOS: /usr/bin/time -l, cp -c).

  compare.py MAIN_BIN NEW_BIN CORPORA_DIR WORK_DIR ts-hono,go-gin,...

Per corpus: 3 interleaved cold builds each, determinism of NEW, store identity and
node/calls-edge differences. ts-hono also checks the upgrade re-read; go-kubernetes
also runs 5 alternating one-file edits. WORK_DIR is deleted and recreated.
"""
import os,re,json,glob,shutil,hashlib,subprocess,statistics as st,sys
if len(sys.argv)!=6: sys.exit(__doc__)
W=os.path.abspath(sys.argv[4]); C=os.path.abspath(sys.argv[3])
BIN={'main':os.path.abspath(sys.argv[1]),'new':os.path.abspath(sys.argv[2])}
shutil.rmtree(W,ignore_errors=True); os.makedirs(W+'/home')
env={k:v for k,v in os.environ.items() if not k.startswith(('CTX_','CLAUDE_'))}
env.update(HOME=W+'/home',XDG_CONFIG_HOME=W+'/xdg',XDG_CACHE_HOME=W+'/cache',CLAUDE_CONFIG_DIR=W+'/claude',CTX_OPTIMIZE_CACHE_DIR=W+'/wazero',CTX_OPTIMIZE_GLOBAL_ENV=W+'/none.env')
def add(b,repo,store):
    p=subprocess.run(['/usr/bin/time','-l',BIN[b],'add','.'],cwd=repo,env=dict(env,CTX_OPTIMIZE_STORE=store),capture_output=True,text=True)
    if p.returncode: print(p.stdout[-800:],p.stderr[-800:]); sys.exit(2)
    w,u,s=map(float,re.search(r'([\d.]+) real\s+([\d.]+) user\s+([\d.]+) sys',p.stderr).groups())
    return {'wall':w,'cpu':u+s,'rss':int(re.search(r'(\d+)\s+maximum resident',p.stderr).group(1))/1048576,'out':p.stdout}
def hashes(store):
    o={}
    for d,_,fs in os.walk(store):
        for f in fs:
            if f.endswith('.stamp') or f=='source.json': continue
            p=os.path.join(d,f); o[os.path.relpath(p,store)]=hashlib.sha256(open(p,'rb').read()).hexdigest()
    return o
def diff(a,b): return sorted(k for k in set(a)|set(b) if a.get(k)!=b.get(k))
def load(store,n): return [json.loads(l) for l in open(glob.glob(store+'/**/'+n,recursive=True)[0])]
def size(d): return sum(os.path.getsize(os.path.join(p,f)) for p,_,fs in os.walk(d) for f in fs)/1e6
def graphdiff(o,n,name):
    a={x['id']:x.get('kind') for x in load(o,'nodes.ndjson')}; b={x['id']:x.get('kind') for x in load(n,'nodes.ndjson')}
    lost=[k for k in a if k not in b]; ch=[k for k in a if k in b and a[k]!=b[k]]
    print(name,'nodes main',len(a),'new',len(b),'main-ids lost',len(lost),'kind changed',len(ch),'store MB %.1f -> %.1f'%(size(o),size(n)))
    E=lambda s,c:{(e['source'],e['target']) for e in load(s,'edges.ndjson') if e['relation']=='calls' and e['confidence']==c}
    for c in ['INFERRED','EXTRACTED','AMBIGUOUS']:
        x,y=E(o,c),E(n,c); print(name,'calls',c,len(x),'->',len(y),'lost',len(x-y),'gained',len(y-x))
def cold(name,repo,runs):
    res={'main':[],'new':[]}; hs={'main':[],'new':[]}
    for i in range(runs):
        for b in (['main','new'] if i%2==0 else ['new','main']):
            store=W+'/st-'+b; shutil.rmtree(store,ignore_errors=True)
            res[b].append(add(b,repo,store)); hs[b].append(hashes(store))
    for b in res:
        r=res[b]; print(name,b,'cold: rss worst %.0f MB  cpu best %.2f median %.2f  wall best %.2f'%(max(x['rss'] for x in r),min(x['cpu'] for x in r),st.median(x['cpu'] for x in r),min(x['wall'] for x in r)),flush=True)
    print(name,'determinism new: %d cold builds, differing files'%runs,sorted({f for h in hs['new'][1:] for f in diff(hs['new'][0],h)}),'of',len(hs['new'][0]))
    print(name,'main vs new store files that differ:',diff(hs['main'][-1],hs['new'][-1]))
    graphdiff(W+'/st-main',W+'/st-new',name)
def clone(c):
    d=W+'/'+c; subprocess.run(['cp','-c','-R',C+'/'+c,d],check=True); return d
for c in sys.argv[5].split(','):
    repo=clone(c)
    cold(c,repo,3)
    if c=='ts-hono':
        u=W+'/st-up'; add('main',repo,u)
        a=add('new',repo,u); b=add('new',repo,u)
        print('UPGRADE first new add:',a['out'].strip().splitlines()[:3],'cpu %.2f'%a['cpu']); print('UPGRADE second new add:',b['out'].strip().splitlines()[:3],'cpu %.2f'%b['cpu']); shutil.rmtree(u)
    if c=='go-kubernetes':
        f=repo+'/pkg/kubelet/kubelet.go'; res={'main':[],'new':[]}; same=[]
        for b in res: add(b,repo,W+'/st-'+b)
        for i in range(5):
            open(f,'a').write('\nfunc ctxBenchEdit%d() {}\n'%i)
            for b in (['main','new'] if i%2==0 else ['new','main']): res[b].append(add(b,repo,W+'/st-'+b))
            same.append(diff(hashes(W+'/st-main'),hashes(W+'/st-new')))
            m,n=res['main'][-1],res['new'][-1]
            print('edit pair',i+1,'main wall %.2f cpu %.2f rss %.0f | new wall %.2f cpu %.2f rss %.0f'%(m['wall'],m['cpu'],m['rss'],n['wall'],n['cpu'],n['rss']),'differs',same[-1],'load %.0f'%os.getloadavg()[0],flush=True)
        for k in ['wall','cpu','rss']:
            d=[n[k]-m[k] for m,n in zip(res['main'],res['new'])]
            print('edit',k,'median main %.2f new %.2f, median pair diff %.2f'%(st.median(x[k] for x in res['main']),st.median(x[k] for x in res['new']),st.median(d)))
        cs=W+'/st-cold'; add('new',repo,cs); print('edited tree: new incremental vs new cold differs',diff(hashes(cs),hashes(W+'/st-new'))); shutil.rmtree(cs)
    for d in [repo,W+'/st-main',W+'/st-new']: shutil.rmtree(d,ignore_errors=True)
    print('done',c,'disk',subprocess.run('df -h /System/Volumes/Data | tail -1',shell=True,capture_output=True,text=True).stdout.split()[3],flush=True)
