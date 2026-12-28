import json,glob,os,re,sys
R=sys.argv[1]; full=len(sys.argv)>2
for lg in sorted(glob.glob(R+'/TC-*.log')):
    tc=os.path.basename(lg)[:-4]; r=glob.glob(R+f'/{tc}/*/result.json')
    if not r:
        t=re.sub(r'\x1b\[[0-9;]*m','',open(lg).read()); m=[l.strip()[:300] for l in t.splitlines() if re.search(r'skip|not supported|PICS|unsupported',l,re.I)]
        print(tc,'NO-RECORD',m[:2]); continue
    d=json.load(open(r[0])); v={}
    for s in d['steps']: v.setdefault(s['verdict'],[]).append(str(s['step']))
    print(tc,d['verdict'].upper(),{k:(len(x) if k=='pass' else ','.join(x)) for k,x in v.items()})
    seen=set()
    for s in d['steps']:
        if s['verdict'] in('skipped',) and s.get('skipReason') and s['skipReason'] not in seen:
            seen.add(s['skipReason']); print('    skip',s['step'],s['skipReason'][:260])
        if s['verdict'] in('fail','error','unverified','aborted'):
            c=[x for x in s.get('checks',[]) if x.get('verdict',x.get('result'))!='pass' or 'error' in x]
            print('   ',s['verdict'],s['step'],json.dumps(c)[:700])
    if d.get('runError'): print('    runError',json.dumps(d['runError'])[:700])
