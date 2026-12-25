"""SpannerCG's own 12 Elasticsearch cases, asked of both tools through their command lines.
python3 elastic.py <scratch dir> <elasticsearch checkout>"""
import subprocess,time,re,json,os,shutil,sys,statistics as st
S,C=sys.argv[1:3]  # scratch dir, Elasticsearch checkout
R=os.path.abspath(os.path.join(os.path.dirname(__file__),'..','..','..'));B=R+'/bin/ctx-optimize';I=S+'/es-idx'
T=os.environ.get('CTX_ARENA',os.path.expanduser('~/ctx-bench-arena'))+'/tools/spannercg'
N=['node',T+'/dist/bin/codegraph.js']
env=dict(os.environ,HOME=S+'/home',XDG_CACHE_HOME=S+'/home/.cache',CODEGRAPH_TELEMETRY='0',SPANNERCG_TELEMETRY='0',CODEGRAPH_NO_DAEMON='1',SPANNERCG_NO_DAEMON='1',DO_NOT_TRACK='1')
for k in ('CTX_OPTIMIZE_STORE','CLAUDE_CONFIG_DIR'): env.pop(k,None)
def run(a):
    t=time.perf_counter();p=subprocess.run(a,cwd=C,env=env,capture_output=True,text=True);return time.perf_counter()-t,p
shutil.rmtree(C+'/.spannercg',ignore_errors=True)
d,p=run(N+['index',C,'--quiet']);print('spannercg cold %.1f'%d,p.returncode,p.stderr[-200:])
d,p=run([B,'init','--path',C,'--store',I]);d2,p=run([B,'add',C,'--path',C,'--store',I]);print('ctx cold %.1f'%(d+d2),p.returncode,p.stderr[-200:],p.stdout[-300:])
ts=open(T+'/__tests__/evaluation/test-cases.ts').read()
cases=[(a,b,c,re.findall("'([^']+)'",e)) for a,b,c,e in re.findall(r"id: '([^']+)',\s+query: '([^']+)',\s+api: '([^']+)',\s+expectedSymbols: \[([^\]]+)\]",ts)]
assert len(cases)==12
def score(exp,out): return sum(bool(re.search(r'(?<!\w)'+re.escape(x)+r'(?!\w)',out)) for x in exp)/len(exp)
full={}
for name in ('ctx','spannercg'):
    ps=0;rec=[];ms=[];sz=[]
    for id,q,api,exp in cases:
        if name=='ctx': a=[B,'query',q,'--path',C,'--store',I]
        else: a=N+['query' if api=='searchNodes' else 'explore',q,'--path',C]+([] if api=='searchNodes' else ['--no-daemon'])
        r=[run(a) for _ in range(3)];out=r[0][1].stdout
        # drop lines that merely repeat the question
        body='\n'.join(l for l in out.splitlines() if q.lower() not in l.lower() or api=='searchNodes' and not re.search(r'(?i)search results for|no results',l))
        s=score(exp,body);ps+=s>=.5;rec.append(s);m=st.median(x[0] for x in r)*1000;ms.append(m);sz.append(len(out))
        full[name+':'+id]=out
        print(f'{name:10}{id:32}{s:.2f} {m:6.0f}ms {len(out):6}B rc{r[0][1].returncode} miss',[x for x in exp if score([x],body)==0])
    print(name,'PASS',ps,'/12 recall %.2f median %.0fms bytes %d'%(st.mean(rec),st.median(ms),sum(sz)))
json.dump(full,open(S+'/es-out.json','w'))
