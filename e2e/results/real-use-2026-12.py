
import json,glob,os,re,collections,datetime,statistics as st
S=os.environ['REAL_USE_DIR']  # holds snap.ndjson, a copy of compress.ndjson
C=collections.Counter; DD=collections.defaultdict
H=os.path.expanduser('~')
CFG=['.claude-cys','.claude-cyb','.claude-direct','.claudedefault']
HARNESS=re.compile(r'private-tmp|private-var|var-folders|arms2|askx|scratchpad|ctxo-')
ART=re.compile(r'Original: /Users/[^ \\"]*?/ctxoptimize/artifacts/([0-9a-f]{16}\.\w+)')
CUT='2026-11-08'
rows=[json.loads(l) for l in open(S+'/snap.ndjson') if l.strip()]
WIN0,WIN1=rows[0]['ts'],rows[-1]['ts']
def utc(ts): return datetime.datetime.fromisoformat(ts.replace('Z','+00:00')).astimezone(datetime.timezone.utc)
W0,W1=utc(WIN0),utc(WIN1)
files=[]; seen=set()
for c in CFG:
    for f in glob.glob(H+'/'+c+'/projects/**/*.jsonl',recursive=True):
        rp=os.path.realpath(f)
        if rp in seen: continue
        seen.add(rp)
        if not os.path.exists(f): continue
        if os.environ.get('REAL_USE_EXCLUDE') and os.environ['REAL_USE_EXCLUDE'] in f: continue
        if os.path.getmtime(f) < datetime.datetime(2026,11,8).timestamp(): continue
        files.append(f)
def period(d):
    if d<'2026-11-08': return None
    if d<'2026-12-06': return 'before (11-08..12-05)'
    if d<'2026-12-15': return 'on, no log (12-06..12-14)'
    return 'on, logged (12-15..12-22)'
msize={}; shunt_hits=[]; WS=W0.strftime('%Y-%m-%dT%H:%M:%S'); WE=W1.strftime('%Y-%m-%dT%H:%M:%S')
usage={}; calls={}; results=[]; art=DD(set); err_orig=[]; agentcalls=[]; seenres=set(); sessions_seen=DD(set)
def text_of(c):
    if isinstance(c,str): return c
    if isinstance(c,list): return ''.join(b.get('text','') for b in c if isinstance(b,dict))
    return ''
for f in files:
    proj=f.split('/projects/')[1].split('/')[0]
    harness=bool(HARNESS.search(proj))
    for l in open(f,errors='replace'):
        try: r=json.loads(l)
        except Exception: continue
        t=r.get('type'); m=r.get('message')
        if t not in('assistant','user') or not isinstance(m,dict): continue
        ts=r.get('timestamp','')
        if not ts or ts[:10]<CUT: continue
        sid=r.get('sessionId'); side=bool(r.get('isSidechain')); virt=bool(r.get('isVirtual'))
        c=m.get('content')
        if t=='assistant':
            u=m.get('usage'); model=m.get('model')
            if u and model!='<synthetic>' and m.get('id'):
                usage[m['id']]=dict(ts=ts,sid=sid,side=side,model=model,harness=harness,agent=r.get('attributionAgent'),
                    inp=u.get('input_tokens',0),cw=u.get('cache_creation_input_tokens',0),cr=u.get('cache_read_input_tokens',0),out=u.get('output_tokens',0),aid=r.get('agentId'))
            if isinstance(c,list):
                for b in c:
                    if isinstance(b,dict) and b.get('type')=='tool_use':
                        calls[b['id']]=dict(name=b['name'],input=b.get('input') or {},ts=ts,sid=sid,side=side,virt=virt,harness=harness)
        else:
            if not isinstance(c,list): continue
            for b in c:
                if not(isinstance(b,dict) and b.get('type')=='tool_result'): continue
                tid=b.get('tool_use_id','')
                if tid in seenres: continue
                seenres.add(tid)
                v=virt or tid.startswith('repl_')
                body=text_of(b.get('content'))
                tur=r.get('toolUseResult')
                turs=json.dumps(tur) if (v and tur is not None) else ''
                found=set(ART.findall(turs if v else body))
                for a in found: art[(sid,a)].add('script' if v else 'model')
                if not v:
                    for a in found: msize[(sid,a)]=max(msize.get((sid,a),0),len(body.encode('utf-8','replace')))
                size=len(body.encode('utf-8','replace'))
                if not v and '<error>SyntaxError' in body and '"Original"' in body and WS<=ts<=WE: err_orig.append((sid,ts))
                if 'ctx-optimize shunt:' in body and 'too large to load whole' in body and WS<=ts<=WE: shunt_hits.append((v,(calls.get(tid) or {}).get('name')))
                results.append(dict(id=tid,sid=sid,ts=ts,side=side,virt=v,size=size,prev=body.startswith('Original: ') and bool(found),harness=harness,nart=len(found),
                    call=None, body_has_art=('ctxoptimize/artifacts/' in body)))
for x in results:
    x['call']=calls.get(x['id'])
json.dump(dict(files=len(files)),open(S+'/meta.json','w'))
out={'window':[WIN0,WIN1],'transcript_files':len(files)}
# ---- ceilings
direct=[x for x in results if not x['virt'] and x['call'] and not x['harness']]
ceil={}
for name in ['Bash','Read','Grep','WebFetch','Glob']:
    s=sorted(x['size'] for x in direct if x['call']['name']==name and not x['prev'])
    if s: ceil[name]=dict(n=len(s),p99=s[int(len(s)*.99)],p999=s[int(len(s)*.999)],max=s[-1])
out['direct_result_ceiling_bytes']=ceil
CAP={k:v['max'] for k,v in ceil.items()}
# ---- rows
dec=[r for r in rows if r['kind']=='decision' and r.get('host')=='claude']
comp=[r for r in dec if r.get('outcome')=='compressed']
def sv(r): return r.get('bytes_shown',0)-r.get('bytes_out',0)
def capped(r):
    cap=CAP.get(r.get('tool'),max(CAP.values()))
    return max(0,min(r.get('bytes_shown',0),cap)-r.get('bytes_out',0))
sess_has_tr={x['sid'] for x in results}
def cls(r):
    a=art.get((r['session'],r.get('artifact')))
    if not a: return 'unmatched' if r['session'] in sess_has_tr else 'no transcript'
    return 'script' if 'script' in a else 'model'
TOP=C(); 
for r in comp: TOP[r['session']]+=sv(r)
outlier=TOP.most_common(1)[0][0]
def summar(rs):
    by=DD(lambda:[0,0,0])
    for r in rs:
        k=cls(r); by[k][0]+=1; by[k][1]+=sv(r); by[k][2]+=capped(r)
    return dict(rows=len(rs),logged_bytes=sum(map(sv,rs)),capped_bytes=sum(map(capped,rs)),by_class={k:dict(rows=v[0],logged=v[1],capped=v[2]) for k,v in by.items()})
out['outlier_session']=outlier[:8]
out['all']=summar(comp); out['outlier']=summar([r for r in comp if r['session']==outlier]); out['without_outlier']=summar([r for r in comp if r['session']!=outlier])
out['all_rows_shown_minus_out_by_host']={ (h if h in('claude','opencode','run') else 'other'):sum(sv(r) for r in rows if r.get('host')==h and r.get('outcome')=='compressed') for h in {r.get('host') for r in rows if r['kind']=='decision'}}
# per session
ps=DD(lambda:[0,0,0])
for r in dec:
    p=ps[r['session']]
    if r.get('outcome')=='compressed':
        p[0]+=sv(r)
        if cls(r)=='model': p[1]+=capped(r)
    p[2]+=1
def med(a): return st.median(a) if a else 0
out['per_session']=dict(n=len(ps),median_logged=med([v[0] for v in ps.values()]),median_model=med([v[1] for v in ps.values()]),
    sessions_with_model_saving=sum(v[1]>0 for v in ps.values()),sessions_with_logged_saving=sum(v[0]>0 for v in ps.values()),
    median_logged_among_nonzero=med([v[0] for v in ps.values() if v[0]>0]),median_model_among_nonzero=med([v[1] for v in ps.values() if v[1]>0]))
big=[r for r in comp if r['session']==outlier and sv(r)>100000]
out['outlier_detail']=dict(rows_over_100k=len(big),bytes_over_100k=sum(map(sv,big)),by_tool=dict(C(r['tool'] for r in big)),largest=sorted([r['bytes_shown'] for r in big])[-5:],distinct_artifacts=len({r['artifact'] for r in big}))
# ---- recoveries: model-context reads of our artifacts
def cmdtext(x): return json.dumps(x['call']['input']) if x['call'] else ''
rec=[x for x in results if x['call'] and not x['harness'] and utc(x['ts'])>=W0 and utc(x['ts'])<=W1 and ('ctxoptimize/artifacts/' in cmdtext(x))]
def recsum(rs): 
    return dict(model_calls=sum(not x['virt'] for x in rs),model_bytes=sum(x['size'] for x in rs if not x['virt']),script_calls=sum(x['virt'] for x in rs),
        by_tool=dict(C(x['call']['name'] for x in rs if not x['virt'])))
out['recovery_all']=recsum(rec); out['recovery_outlier']=recsum([x for x in rec if x['sid']==outlier])
rr=[r for r in rows if r['kind']=='recovery']
out['recovery_rows_logged']=dict(n=len(rr),bytes=sum(r.get('bytes_out',0) for r in rr))
# ---- re-runs after a preview (model-issued, identical tool+input later in session)
seq=DD(list)
for x in sorted((x for x in results if x['call'] and not x['virt'] and not x['harness']),key=lambda x:x['ts']):
    seq[(x['sid'],x['call']['name'],json.dumps(x['call']['input'],sort_keys=True))].append(x)
rerun_n=rerun_b=0
for k,v in seq.items():
    first=next((i for i,x in enumerate(v) if x['prev']),None)
    if first is not None:
        for y in v[first+1:]: rerun_n+=1; rerun_b+=y['size']
out['reruns_model']=dict(n=rerun_n,bytes=rerun_b)
net=out['all']['by_class'].get('model',{}).get('capped',0)
out['net_model_bytes']=net-out['recovery_all']['model_bytes']-rerun_b
# ---- harm: scripts got previews
vprev=[x for x in results if x['virt'] and x['nart']==0]
scr=[r for r in comp if cls(r)=='script']
out['script_previews']=dict(rows=len(scr),sessions=len({r['session'] for r in scr}),json_parse_errors_on_preview=len(err_orig),sessions_with_parse_error=len({s for s,_ in err_orig}))
# ---- what reaches context, window
inw=[x for x in direct if W0<=utc(x['ts'])<=W1]
by=DD(lambda:[0,0,0,0])
for x in inw:
    n=x['call']['name']; n='mcp' if n.startswith('mcp__') else n
    b=by[n]; b[0]+=1; b[1]+=x['size']
    if x['size']>10240: b[2]+=1; b[3]+=x['size']
out['context_by_tool_window']={k:dict(calls=v[0],bytes=v[1],over10k=v[2],over10k_bytes=v[3]) for k,v in sorted(by.items(),key=lambda k:-k[1][1])[:14]}
out['context_total_bytes_window']=sum(v[1] for v in by.values())
out['passthrough_reasons']=dict(C(r.get('reason') for r in dec if r.get('outcome')!='compressed').most_common(20))
out['unknown_shape_by_tool']=dict(C(r.get('tool') for r in dec if r.get('reason')=='unknown-shape'))
# ---- whole session
per=DD(lambda:dict(sessions=set(),turns=0,inp=0,cw=0,cr=0,out=0,calls=0,res=0,repl=0,ctx=[]))
for u in usage.values():
    if u['harness']: continue
    p=period(u['ts'][:10])
    if not p: continue
    d=per[p]; d['sessions'].add(u['sid']); d['turns']+=1
    for k in ('inp','cw','cr','out'): d[k]+=u[k]
    d['ctx'].append(u['inp']+u['cw']+u['cr'])
for x in direct:
    p=period(x['ts'][:10])
    if p: d=per[p]; d['calls']+=1; d['res']+=x['size']; d['repl']+=x['call']['name']=='REPL'
out['periods']={p:dict(sessions=len(d['sessions']),assistant_turns=d['turns'],model_tool_calls=d['calls'],repl_share=round(d['repl']/max(1,d['calls']),3),
    input=d['inp'],cache_write=d['cw'],cache_read=d['cr'],output=d['out'],
    total_tokens_per_tool_call=round((d['inp']+d['cw']+d['cr']+d['out'])/max(1,d['calls'])),
    fresh_tokens_per_tool_call=round((d['inp']+d['cw']+d['out'])/max(1,d['calls'])),
    median_context_per_turn=med(d['ctx']),result_bytes_per_tool_call=round(d['res']/max(1,d['calls']))) for p,d in sorted(per.items())}
# ---- subagents
ag=[c for c in calls.values() if c['name']=='Agent' and not c['harness'] and c['ts'][:10]>='2026-12-06']
out['agent_dispatches_since_1206']=dict(n=len(ag),by_model_param=dict(C(str(c['input'].get('model')) for c in ag)),by_type=dict(C(c['input'].get('subagent_type') for c in ag).most_common(10)),
    by_type_model=dict(C('%s / %s'%(c['input'].get('subagent_type'),c['input'].get('model')) for c in ag).most_common(20)))
sub=DD(lambda:dict(runs=set(),inp=0,cw=0,cr=0,out=0))
lead=C()
for u in usage.values():
    if u['harness'] or u['ts'][:10]<'2026-12-06': continue
    if u['side']:
        a=u['agent'] or '?'
        if not a.startswith('ctx-') and a not in('general-purpose','Explore','claude','fork'): a='other'
        d=sub[(a,u['model'])]; d['runs'].add(u['aid'])
        for k in ('inp','cw','cr','out'): d[k]+=u[k]
    else: lead[u['model']]+=1
out['subagent_usage_since_1206']=[dict(agent=a,model=m,runs=len(d['runs']),input=d['inp'],cache_write=d['cw'],cache_read=d['cr'],output=d['out']) for (a,m),d in sorted(sub.items(),key=lambda k:-k[1]['cr'])]
out['lead_turns_by_model_since_1206']=dict(lead)
sh=[r for r in rows if r['kind']=='shunt' and r.get('host')=='claude']
out['shunt']=dict(C(r.get('reason') for r in sh)); out['shunt_denied_tokens_before']=sum(r.get('tokens_before',0) for r in sh if r.get('reason')=='denied')
im=[r for r in rows if r['kind']=='image' and r.get('host')=='claude']
out['images']=dict(n=len(im),before=sum(r.get('tokens_before',0) for r in im if r.get('reason')=='shrunk'),after=sum(r.get('tokens_after',0) for r in im if r.get('reason')=='shrunk'),shrunk=sum(r.get('reason')=='shrunk' for r in im),
    outlier_shrunk_saved=sum(r.get('tokens_before',0)-r.get('tokens_after',0) for r in im if r.get('reason')=='shrunk' and r.get('session')==outlier))
scr2=[r for r in comp if art.get((r['session'],r.get('artifact')))=={'script','model'}]
out['script_preview_later_in_model_output']=dict(rows=len(scr2),bytes_saved_bounded_by_30k=sum(max(0,min(r['bytes_shown'],30000)-r['bytes_out']) for r in scr2))
um=[r for r in comp if cls(r) in('unmatched','no transcript')]
out['unmatched_by_tool']=dict(C(r.get('tool') for r in um))
out['shunt_messages']=dict(script_read=sum(v and n=='Read' for v,n in shunt_hits),model_read=sum((not v) and n=='Read' for v,n in shunt_hits))
lm=DD(C)
for u in usage.values():
    if not u['harness'] and not u['side'] and period(u['ts'][:10]): lm[period(u['ts'][:10])][u['model']]+=1
out['lead_models_by_period']={k:dict(v.most_common(5)) for k,v in sorted(lm.items())}
whole=[r for r in scr2 if msize.get((r['session'],r['artifact']),0)>=r['bytes_out']]
out['script_preview_returned_whole']=dict(rows=len(whole),bytes_saved=sum(max(0,min(r['bytes_shown'],30000)-r['bytes_out']) for r in whole))
json.dump(out,open(S+'/result.json','w'),indent=1,default=list)
print('ok')
