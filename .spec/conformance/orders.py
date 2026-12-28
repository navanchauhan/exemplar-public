"""Race two actual MCP connections. Use the HTTP surface to cross-check observable state."""
from projects import *
import base64

def order(a,d,**kw):
    payload=dict(doc_id=d,base_version=1,goal='Check the tides',acceptance='Identify the source',scope=['draft'],assignee='research')
    return a.call('orders.create',201,{**payload,**kw}).json

def act(a,o,action,want=200,**kw):
    return a.call('orders.update',want,{'action':action,'expected_sequence':o['sequence'],**kw},order=o['id']).json

def register(journey):
    @journey('Coordinate')
    def order_parallel_claims_and_handoff(s):
        a=s.client(); d=a.new('North')['id']; p,k,h=as_agent(s)
        t=a.call('threads.create',201,{'body':'Find sources'} ,doc=d).json['id']
        m,n=[mcp(s,'/mcp',k['token'],'Claude Code') for _ in range(2)]
        sid=checked(m,'whoami')['session_id']
        one=order(a,d,thread_id=t); oid=one['id']
        two=order(a,d,dependencies=[oid],session_id=sid)
        assert one['state']=='ready' and two['state']=='waiting'
        assert {z['event']['ref'] for z in checked(m,'inbox')['items']}=={oid,two['id']}
        assert len(checked(m,'list_orders',thread_id=t)['orders'])==1
        assert len(h.call('orders.list',query={'doc_id':d}).json['orders'])==2
        assert m('claim_order',order_id=two['id'])[0]
        with ThreadPoolExecutor(max_workers=2) as pool:
            replies=list(pool.map(lambda c:c('claim_order',order_id=oid),[m,n]))
        assert sorted([r[0] for r in replies])==[False,True],replies
        x,y=(n,m) if replies[0][0] else (m,n)
        z=json.loads(next(r[1] for r in replies if not r[0]))
        validate(z,CONTRACT['definitions']['OrderClaim'])
        lease=z['lease']
        assert lease and z['order']['holder']['session_id']==checked(x,'whoami')['session_id']
        assert lease not in json.dumps(checked(y,'get_order',order_id=oid))
        assert y('update_order',order_id=oid,action='submit',note='impersonate',lease=lease)[0]
        def update(action,**kw):return checked(x,'update_order',action=action,order_id=oid,lease=lease,**kw)
        update('renew',seconds=180)
        update('progress',note='Checked station A')
        blocked=update('block',note='Which station should we use?')
        assert blocked['status']=='BLOCKED' and not blocked.get('holder')
        assert y('claim_order',order_id=oid)[0] and a.call('inbox').json['items'][0]['event']['ref']==oid
        act(h,blocked,'reissue',403,note='Both',base_version=1)
        act(a,one,'reissue',409,note='Both',base_version=1)
        ready=act(a,blocked,'reissue',note='Use both stations',base_version=1)
        assert ready['state']=='ready'
        new=checked(y,'claim_order',order_id=oid)['lease']
        assert x('update_order',order_id=oid,lease=lease,action='submit',note='late')[0]
        result=checked(y,'update_order',order_id=oid,action='submit',lease=new,note='Both supported')
        assert result['state']=='review'
        act(h,result,'verify',403,note='self approve')
        final=act(a,result,'verify',note='Sources confirmed')
        assert final['status']=='VERIFIED' and final['receipt']['verdict']=='REVIEW'
        assert not a.call('threads.get',doc=d,thread=t).json['thread']['resolved']
        assert n('claim_order',order_id=two['id'])[0]
        target=checked(m,'claim_order',order_id=two['id'])
        assert checked(m,'update_order',action='release',order_id=two['id'],lease=target['lease'],note='Ready for another pass')['state']=='ready'
        s.restart(hard=True)
        saved=a.call('orders.get',order=oid).json
        assert saved==final and 'Checked station A' in json.dumps(saved)
        assert all(secret not in json.dumps(saved) for secret in [lease,new])

    @journey('Coordinate')
    def order_pins_proposals_and_private_recovery(s):
        a=s.client(); d=a.new('North')['id']; p,k,h=as_agent(s)
        peer,_,u=as_agent(s,'other')
        q=project(a,[d],checks=[{'kind':'contains','value':'South'}]); pid=q['id']
        def issue(**kw):return order(a,d,project_id=pid,project_pin=q['pin'],goal='PRIVATE-ORDER',**kw)
        def claim(o):return h.call('orders.claim',200,{},order=o['id']).json['lease']
        one=issue(); oid=one['id']; lease=claim(one)
        u.call('orders.get',404,order=oid)
        assert u.call('orders.list').json['orders']==[]
        assert all(e['ref']!=oid for e in u.call('changes').json['events'])
        h.call('orders.claim',409,{},order=oid)
        def report(**kw):return h.call('projects.check',201,{'doc_id':d,**kw},project=pid).json
        bad=report()
        act(h,one,'submit',409,note='Fail',report_id=bad['id'],lease=lease)
        h.call('reviews.create',201,{'base_version':1,'summary':'Direction','proposals':[{'summary':'Change','edits':[{'quote':'North','replace':'South'}]}]},doc=d)
        proposal=a.feedback(d)['proposals'][0]['id']
        rep=report(proposal_id=proposal)
        act(h,one,'submit',409,note='Wrong evidence',report_id=rep['id'],lease=lease)
        narrow=issue(scope=[])
        act(h,narrow,'submit',409,note='Outside scope',lease=claim(narrow),report_id=rep['id'],proposal_id=proposal)
        submitted=act(h,one,'submit',note='Turn south',lease=lease,report_id=rep['id'],proposal_id=proposal)
        final=act(a,submitted,'verify',note='Result confirmed')
        assert final['receipt']['verdict']=='PASS' and a.doc(d)['text']=='North'
        assert a.feedback(d)['proposals'][0]['status']=='pending'
        arc=zipfile.ZipFile(io.BytesIO(a.call('projects.export',project=pid).body))
        assert final in json.loads(arc.read('orders.json')) and lease.encode() not in arc.read('orders.json')
        f=os.path.join(s.data,'restore.zip');open(f,'wb').write(a.call('archive').body)
        full=zipfile.ZipFile(f)
        assert all(lease.encode() not in full.read(name) for name in full.namelist())
        n=SUT();res=n.cli('restore',f);assert res.returncode==0,res.stderr;n.start()
        try:
            assert n.client().call('orders.get',order=oid).json==final
            assert n.client().call('orders.get',order=narrow['id']).json['state']=='ready'
        finally:n.stop()
        q2=a.call('projects.update',200,{'expected_revision':1,'name':'Updated','brief':'Now include time','requirements':'None','documents':[d]},project=pid).json
        stale=a.call('orders.get',order=narrow['id']).json
        assert stale['status']=='STALE'
        act(a,stale,'reissue',409,note='Old',base_version=1,project_pin=q['pin'])
        ready=act(a,stale,'reissue',note='New pin',base_version=1,project_pin=q2['pin'])
        assert ready['state']=='ready'
        a.call('files.batch',200,{'files':[{'path':'test.csv','content':'x\n1'}]},doc=d)
        assert a.call('orders.get',order=narrow['id']).json['status']=='STALE'
        assert a.call('orders.get',order=oid).json==final

    @journey('Coordinate')
    def order_expired_and_revoked(s):
        a=s.client(); d=a.new('Tide')['id']; p,k,h=as_agent(s)
        o=order(a,d); oid=o['id']
        h.call('orders.claim',400,{'seconds':301},order=oid)
        first=h.call('orders.claim',200,{'seconds':1},order=oid).json
        time.sleep(1.1)
        act(h,o,'progress',409,note='Late',lease=first['lease'])
        second=h.call('orders.claim',200,{},order=oid).json
        s.restart(hard=True)
        assert h.call('orders.get',order=oid).json['state']=='claimed'
        act(h,o,'release',409,note='Late',lease=first['lease'])
        a.call('tokens.revoke',token=k['id'])
        assert a.call('orders.get',order=oid).json['state']=='ready'
        assert first['lease']!=second['lease']

    @journey('Coordinate')
    def submitted_files_can_be_read_before_deciding(s):
        a=s.client(); d=a.new('North')['id']; other=a.new('Elsewhere')['id']; p,k,h=as_agent(s); _,k2,_=as_agent(s,'second')
        m,n=[mcp(s,'/mcp',t['token']) for t in (k,k2)]
        a.call('files.batch',200,{'files':[{'path':'work/rule.py','content':'old = 1\n'},{'path':'work/gone.txt','content':'x'},{'path':'work/same.txt','content':'as it was'}]},doc=d)
        o=order(a,d,base_version=2,scope=['draft','work/rule.py','work/gone.txt','out/receipt.json','out/raw.bin']); lease=checked(m,'claim_order',order_id=o['id'])['lease']
        receipt='{"verdict": "rejected", "note": "caf\u00e9 <script>1</script>"}\n'; raw=bytes(range(256))
        failed,t=m('submit_review',document_id=d,base_version=2,summary='Result',proposals=[{'summary':'Result','edits':[{'quote':'North','replace':'South'}],'files':[{'path':'work/rule.py','content':'new = 2\n'},{'path':'work/gone.txt','delete':True},{'path':'out/receipt.json','content':receipt},{'path':'out/raw.bin','content_base64':base64.b64encode(raw).decode()}]}]); assert not failed,t
        q=a.feedback(d)['proposals'][0]; ref=q['id']; want={'work/rule.py':b'new = 2\n','out/receipt.json':receipt.encode(),'out/raw.bin':raw}
        listed={f['path']:f for f in q['files']}; assert {x:f['op'] for x,f in listed.items()}=={'work/rule.py':'modify','work/gone.txt':'delete','out/receipt.json':'add','out/raw.bin':'add'}
        checked(m,'update_order',order_id=o['id'],lease=lease,action='submit',note='Read the receipt',proposal_id=ref)
        view,friend=[s.client(a.link(d,r)[1]) for r in ('view','comment')]
        def readable():
            for path,b in want.items():
                sha=hashlib.sha256(b).hexdigest(); assert listed[path]['sha256']==sha
                for c in (a,h,friend):
                    r=c.call('files.get',200,query={'proposal':ref},doc=d,path=path); assert r.body==b and r.headers['x-content-sha256']==sha and r.headers['content-type']=='application/octet-stream' and 'sandbox' in r.headers['content-security-policy']
                for c in (m,n):
                    failed,t=c('read_file',document_id=d,path=path,proposal_id=ref); assert not failed,t
                    head,body=t.split('\n\n',1); assert sha in head and ref in head and body.encode()==(base64.b64encode(b) if path.endswith('.bin') else b),(head,body)
                assert view.call('files.get',403,query={'proposal':ref},doc=d,path=path).body.find(b)<0
            for path in ('work/gone.txt','no/such.txt'):
                a.call('files.get',404,query={'proposal':ref},doc=d,path=path); assert m('read_file',document_id=d,path=path,proposal_id=ref)[0]
            assert not m('read_file',document_id=d,path='work/same.txt',proposal_id=ref)[0]
            # Never through another document, by a made-up name, or mixed with a version.
            a.call('files.get',404,query={'proposal':ref},doc=other,path='out/receipt.json')
            assert m('read_file',document_id=other,path='out/receipt.json',proposal_id=ref)[0] and m('read_file',document_id=d,path='out/receipt.json',proposal_id='nosuchproposal00')[0]
            assert m('read_file',document_id=d,path='out/receipt.json',proposal_id=ref,version=2)[0]
        readable()
        failed,t=m('read_file',document_id=d,path='work/rule.py'); assert not failed and t.endswith('old = 1\n') and 'version 2' in t
        assert a.doc(d)['version']==2 and a.feedback(d)['proposals'][0]['status']=='pending'
        a.call('proposals.decide',200,{'decision':'reject'},doc=d,proposal=ref); readable()
        # Someone whose access ended reads nothing.
        a.call('tokens.revoke',token=k2['id']); assert s.raw('GET','/api/v1/docs/%s/files/out/receipt.json?proposal=%s'%(d,ref),headers={'Authorization':'Bearer '+k2['token']}).status==401

    @journey('Coordinate')
    def order_tools_say_how(s):
        _,k,_=as_agent(s); m=mcp(s,'/mcp',k['token']); tools={t['name']:t for t in m.rpc('tools/list',{})['result']['tools']}
        u=tools['update_order']; f=u['inputSchema']['properties']; words=json.dumps(u)
        assert all(x in f['action']['description'] for x in ('renew','progress','block','release','submit','reissue','verify')),f['action']
        assert all(f[x].get('description') for x in ('lease','note','report_id','proposal_id','base_version','project_pin','expected_sequence','seconds')),[x for x in f if not f[x].get('description')]
        assert 'ends your claim' in words and 'reissue' in tools['get_order']['description'] and 'history' in tools['get_order']['description'] and 'again' in tools['claim_order']['description']
