"""One hierarchy: a project is a collection that has a brief. Only HTTP and MCP, and a database written by the release before this."""
from orders import *
from subscriptions import check_rpc
import zipfile

def col(a,name='Tides'): return a.call('collections.create',201,{'name':name}).json
def listed(c): return {x['id']:x for x in c.call('collections.list').json['collections']}

def register(journey):
    @journey('Coordinate')
    def one_hierarchy(s):
        a=s.client()
        # A plain collection asks for nothing.
        c=col(a); assert c=={'id':c['id'],'name':'Tides','count':0,'home_doc_id':None,'project':None}
        d=a.new('# Front page',collection_id=c['id'])['id']; e=a.new('Notes',collection_id=c['id'])['id']; loose=a.new('Loose')['id']; under=a.new('Under loose',parent_id=loose)['id']
        got=a.call('collections.get',collection=c['id']).json; assert got['count']==2 and {x['id'] for x in got['documents']}=={d,e} and got['project'] is None
        w=a.call('collections.work',collection=c['id']).json; assert w['project'] is None and w['orders']==w['reports']==w['threads']==[] and len(w['documents'])==2
        plain=order(a,d,assignee='owner'); assert [o['id'] for o in a.call('collections.work',collection=c['id']).json['orders']]==[plain['id']]
        assert a.call('collections.rename',200,{'name':'Tidal','home_doc_id':d},collection=c['id']).json==listed(a)[c['id']]=={'id':c['id'],'name':'Tidal','count':2,'home_doc_id':d,'project':None}
        # The homepage is an ordinary document, filed here.
        a.call('collections.rename',400,{'home_doc_id':loose},collection=c['id']); a.call('collections.rename',404,{'home_doc_id':'nosuchdocument'},collection=c['id']); a.call('collections.rename',400,{},collection=c['id'])
        a.call('docs.trash',doc=d); assert listed(a)[c['id']]['home_doc_id'] is None; a.call('docs.recover',doc=d); assert listed(a)[c['id']]['home_doc_id']==d
        a.call('docs.patch',body={'collection_id':None},doc=d); assert listed(a)[c['id']]['home_doc_id'] is None; a.call('docs.patch',body={'collection_id':c['id']},doc=d)
        # Give it a brief: same ID, same name, still the same collection.
        p=a.call('projects.create',201,{'collection_id':c['id'],'brief':'Why tides','requirements':'','documents':[d]},key='b').json
        assert p['id']==c['id'] and p['name']=='Tidal' and p['revision']==1
        assert a.call('projects.create',200,{'collection_id':c['id'],'brief':'Why tides','requirements':'','documents':[d]},key='b').json['id']==c['id']
        assert a.call('projects.create',409,{'collection_id':c['id'],'name':'Again','brief':'','requirements':'','documents':[d]}).code=='has_brief'
        a.call('projects.create',404,{'collection_id':'nosuchcol1','name':'X','brief':'','requirements':'','documents':[d]})
        mine=listed(a)[c['id']]; assert mine['project']=={'revision':1,'pin':p['pin']} and mine['home_doc_id']==d
        assert a.call('collections.rename',409,{'name':'Other'},collection=c['id']).code=='has_brief' and a.call('collections.delete',409,collection=c['id']).code=='has_brief'
        assert a.call('projects.get',project=c['id']).json==p and listed(a)[c['id']]==mine
        # Filing is not a change to the brief, and makes no order stale.
        o=order(a,d,project_id=p['id'],project_pin=p['pin'],assignee='owner')
        f=a.new('Later',collection_id=c['id'])['id']; a.call('docs.patch',body={'collection_id':c['id']},doc=loose); a.call('collections.rename',200,{'home_doc_id':f},collection=c['id'])
        assert a.call('projects.get',project=p['id']).json==p and a.call('orders.get',order=o['id']).json['state']=='ready'
        w=a.call('collections.work',collection=c['id']).json; assert w['project']==p and {x['id'] for x in w['documents']}=={d,e,f,loose,under} and {x['id'] for x in w['orders']}=={o['id'],plain['id']}
        # A new project makes its collection, and files what was loose along with what sits under it.
        x=a.new('Alone')['id']; kid=a.new('Kid',parent_id=x)['id']; b=project(a,[x,e],name='Waves')
        assert a.doc(x)['collection_id']==a.doc(kid)['collection_id']==b['id'] and a.doc(x)['version']==1 and a.doc(e)['collection_id']==c['id']
        assert listed(a)[b['id']]=={'id':b['id'],'name':'Waves','count':2,'home_doc_id':None,'project':{'revision':1,'pin':b['pin']}}
        assert [t['id'] for t in a.call('collections.work',collection=b['id']).json['documents']][-1]==e
        n=a.new('New to it')['id']; q=a.call('projects.update',200,{'name':'Wave study','brief':'','requirements':'','documents':[x,e,n],'expected_revision':1},project=b['id']).json
        assert a.doc(n)['collection_id']==b['id'] and listed(a)[b['id']]['name']=='Wave study' and listed(a)[b['id']]['project']['pin']==q['pin']
        # A backup carries it all.
        z=os.path.join(s.data,'one.zip'); open(z,'wb').write(a.call('archive').body); before=listed(a)
        t=SUT(); r=t.cli('restore',z); assert r.returncode==0,r.stderr; t.start()
        try: assert listed(t.client())==before and t.client().call('projects.get',project=b['id']).json==q
        finally: t.stop()

    @journey('Access')
    def collections_widen_nothing(s):
        a=s.client(); team=col(a,'Team')['id']; other=col(a,'SECRETELSE')['id']
        d=a.new('In',collection_id=team)['id']; e=a.new('Also in',collection_id=team)['id']; out=a.new('SECRETOUT',collection_id=other)['id']; free=a.new('Free')['id']
        _,_,near=as_agent(s,'near','edit',team); _,_,far=as_agent(s,'far','edit',other); _,kb,big=as_agent(s,'big','edit'); _,_,rev=as_agent(s,'rev','comment'); _,_,see=as_agent(s,'see','view'); guest=s.client(a.link(d,'edit')[1])
        def home(cl,want,doc,c=team): return cl.call('collections.rename',want,{'home_doc_id':doc},collection=c)
        # Who may choose the front page.
        for cl in (rev,see,guest): home(cl,403,d)
        home(far,404,d); home(near,404,out); home(near,404,out,other)
        assert home(near,200,d).json['home_doc_id']==d; home(near,403,e); home(big,403,e); home(big,403,None); home(near,200,d); assert home(a,200,e).json['home_doc_id']==e
        a.call('docs.trash',doc=e); assert listed(near)[team]['home_doc_id'] is None; home(near,403,d); a.call('docs.recover',doc=e); assert listed(near)[team]['home_doc_id']==e
        for cl in (near,big,rev,see,guest): cl.call('collections.rename',403,{'name':'Mine'},collection=team); cl.call('collections.delete',403,collection=team)
        # A brief's name is as private as the brief.
        hush=project(a,[free],name='SECRETNAME')['id']; bare=project(a,[],name='SECRETBARE')['id']
        for cl,names in ((a,{'Team','SECRETELSE','SECRETNAME','SECRETBARE'}),(big,{'Team','SECRETELSE','SECRETNAME'}),(rev,{'Team','SECRETELSE','SECRETNAME'}),(see,{'Team','SECRETELSE'}),(near,{'Team'}),(far,{'SECRETELSE'}),(guest,set())):
            assert {x['name'] for x in cl.call('collections.list').json['collections']}==names,(cl.name,names)
        # Only the author's own copy of a document names where it is filed.
        assert a.doc(d)['collection_name']=='Team' and a.doc(free)['collection_name']=='SECRETNAME' and a.new('Loose now')['collection_name'] is None and a.new('Filed now',collection_id=other)['collection_name']=='SECRETELSE'
        for cl in (near,big,rev,see,guest): assert cl.doc(d)['collection_name'] is None
        for cl in (big,rev,see,s.client(a.link(free,'edit')[1])): r=cl.call('docs.get',doc=free); assert r.json['collection_name'] is None and 'SECRETNAME' not in r.text
        assert see.doc(free)['collection_id'] is None and next(x for x in see.call('docs.list').json['docs'] if x['id']==free)['collection_id'] is None and big.doc(free)['collection_id']==hush
        assert see.call('docs.list',query={'collection':hush}).json['docs']==[]
        for cl in (see,near,far,guest): assert 'SECRET' not in cl.call('collections.get',404,collection=hush).text; cl.call('projects.get',(404 if cl in (near,far) else 403),project=hush)
        for cl in (big,rev): cl.call('collections.get',404,collection=bare); cl.call('collections.work',404,collection=bare)
        big.call('docs.create',400,{'text':'x','collection_id':bare}); big.call('docs.patch',400,{'collection_id':bare},doc=free)
        for cl in (see,guest): cl.call('collections.work',403,collection=team)
        near.call('collections.work',404,collection=other); near.call('collections.work',404,collection=hush); assert see.call('collections.get',collection=team).json['project'] is None
        # Losing one pinned document closes the brief, not the documents.
        a.call('docs.trash',doc=free); assert hush not in listed(big); big.call('collections.get',404,collection=hush); a.call('docs.recover',doc=free); assert hush in listed(big)
        # Giving a collection its brief.
        give={'collection_id':team,'brief':'B','requirements':'','documents':[d]}
        for cl in (rev,see,guest): cl.call('projects.create',403,give)
        far.call('projects.create',404,give); near.call('projects.create',404,{**give,'documents':[d,out]}); near.call('projects.create',404,{**give,'collection_id':other}); near.call('projects.create',404,{**give,'collection_id':bare})
        assert near.call('projects.create',403,{**give,'name':'Mine now'}).code=='forbidden' and listed(a)[team]['project'] is None
        got=near.call('projects.create',201,give).json; assert got['id']==team and got['name']=='Team' and got['created_by']['handle']=='near'
        assert near.call('collections.list').json['collections'][0]['project']['pin']==got['pin'] and team not in listed(see) and see.doc(d)['collection_id'] is None and guest.doc(d)['collection_id'] is None
        near.call('projects.update',403,{**{k:v for k,v in give.items() if k!='collection_id'},'name':'X','expected_revision':1},project=team)
        # Each sees their own work there, and never a lease.
        o1=order(a,d,project_id=team,project_pin=got['pin'],assignee='near',goal='SECRETNEAR'); o2=order(a,d,project_id=team,project_pin=got['pin'],assignee='big',goal='SECRETBIG')
        lease=near.call('orders.claim',200,{},order=o1['id']).json['lease']
        assert [o['id'] for o in near.call('collections.work',collection=team).json['orders']]==[o1['id']] and [o['id'] for o in big.call('collections.work',collection=team).json['orders']]==[o2['id']]
        assert rev.call('collections.work',collection=team).json['orders']==[] and len(a.call('collections.work',collection=team).json['orders'])==2
        assert all(lease not in cl.call('collections.work',collection=team).text for cl in (a,near,big,rev))
        # A brief that also pins something elsewhere is closed to the limited key, which keeps its collection.
        a.call('projects.update',200,{'name':'SECRETNEW','brief':'SECRETBRIEF','requirements':'','documents':[d,out],'expected_revision':1},project=team)
        w=near.call('collections.work',collection=team); assert w.json['project'] is None and w.json['orders']==w.json['threads']==w.json['reports']==[] and 'SECRETBRIEF' not in w.text and 'SECRETOUT' not in w.text and {x['id'] for x in w.json['documents']}=={d,e}
        near.call('projects.get',404,project=team); assert listed(near)[team]['project'] is None
        a.call('tokens.revoke',token=kb['id']); big.call('collections.get',401,collection=team); big.call('collections.work',401,collection=team)

    @journey('Coordinate')
    def agents_file_and_hear(s):
        a=s.client(); _,k,h=as_agent(s,'builder','edit'); _,kr,r=as_agent(s); m=mcp(s,'/mcp',k['token']); n=mcp(s,'/mcp',kr['token'])
        c=col(a)['id']; ref=m('create_document',text='# Board',collection_id=c,request_id='boardpage1'); assert not ref[0],ref
        assert checked(m,'list_collections')['collections'][0]['home_doc_id'] is None
        assert checked(m,'set_collection_home',collection_id=c,document_id='boardpage1')['home_doc_id']=='boardpage1'
        assert n('set_collection_home',collection_id=c,document_id='boardpage1')[1].startswith('forbidden') and n('read_collection',collection_id='nosuchcol1')[1].startswith('not_found')
        args={'name':'inbox.updated','arguments':{'project_id':c}}; assert 'error' in n.rpc('events/poll',{**args,'cursor':None})
        p=checked(m,'create_project',collection_id=c,brief='Track it',documents=['boardpage1']); assert p['id']==c and p['name']=='Tides'
        assert m('create_project',collection_id=c,brief='Second',documents=['boardpage1'])[1].startswith('has_brief')
        w=checked(n,'read_collection',collection_id=c); assert w['project']==p and w['collection']['home_doc_id']=='boardpage1' and w==r.call('collections.work',collection=c).json
        # Filing and homepages are silent; a mention in the project still arrives by every route.
        cur=check_rpc(n.rpc('events/poll',{**args,'cursor':None}),'poll')['cursor']; seen=r.call('inbox').json['cursor']
        d=a.new('Quiet',collection_id=c)['id']; a.call('collections.rename',200,{'home_doc_id':d},collection=c); a.call('docs.patch',body={'collection_id':None},doc=d)
        assert check_rpc(n.rpc('events/poll',{**args,'cursor':cur}),'poll')['events']==[]
        with ThreadPoolExecutor(max_workers=1) as pool:
            wait=pool.submit(checked,n,'changes_since',after=seen,project_id=c,wait_ms=8000); time.sleep(.15)
            t=a.call('projects.threads.create',201,{'body':'@research HIDDENWORDS ready?'},project=c).json['id']
            assert [x['ref'] for x in wait.result(timeout=10)['events']]==[t]
        got=check_rpc(n.rpc('events/poll',{**args,'cursor':cur}),'poll')['events']; assert len(got)==1 and got[0]['data']=={'project_id':c,'document_id':'','ref':t,'kind':'comment'} and 'HIDDEN' not in json.dumps(got),got
        assert checked(n,'read_collection',collection_id=c)['threads'][0]['id']==t

    @journey('Coordinate')
    def agents_put_documents_in_order(s):
        a=s.client(); _,k,h=as_agent(s,'builder','edit'); m=mcp(s,'/mcp',k['token']); m2=mcp(s,'/mcp',k['token'])
        _,kr,r=as_agent(s,'reviewer'); _,kv,v=as_agent(s,'viewer','view'); team=col(a,'Team')['id']; _,kl,l=as_agent(s,'limited','edit',team); _,kg,_=as_agent(s,'guest','view',team)
        reads=lambda key,d:s.raw('GET','/api/v1/docs/'+d,headers={'Authorization':'Bearer '+key['token']}).status
        d=a.new('# Findings\n\nWords.')['id']; kid=a.new('Under it',parent_id=d)['id']; other=a.new('Elsewhere',collection_id=col(a,'Shelf')['id'])['id']; gone=a.new('Gone')['id']; a.call('docs.trash',doc=gone)
        was=a.doc(d); cur=r.call('inbox').json['cursor']; own=a.call('inbox').json['cursor']; links=a.call('links.list',doc=d).json
        # Found or made once, however often and from wherever it is asked.
        with ThreadPoolExecutor(max_workers=2) as pool: two=list(pool.map(lambda c:checked(c,'create_collection',name='  Research '),(m,m2)))
        assert sorted(x['created'] for x in two)==[False,True] and two[0]['collection']['id']==two[1]['collection']['id'],two
        c=two[0]['collection']['id']; assert two[0]['collection']=={'id':c,'name':'Research','count':0,'home_doc_id':None,'project':None}
        assert checked(m,'create_collection',name='Team')=={'collection':next(x for x in a.call('collections.list').json['collections'] if x['id']==team),'created':False}
        for _ in 'ab': col(a,'Twice')
        assert m('create_collection',name='Twice')[1].startswith('ambiguous_name') and m('create_collection',name='  ')[1].startswith('bad_request')
        # Wrong roles, limited credentials and one-document links get nowhere, by either tool.
        n=len(a.call('collections.list').json['collections']); link=mcp(s,'/s/'+a.link(d,'edit')[1]+'/mcp')
        for x,why in ((mcp(s,'/mcp',kr['token']),'forbidden'),(mcp(s,'/mcp',kv['token']),'forbidden'),(mcp(s,'/mcp',kl['token']),'forbidden'),(link,'forbidden')):
            for call in (('create_collection',dict(name='Sneaky')),('create_collection',dict(name='Research')),('file_document',dict(document_id=d,collection_id=c))):
                e,t=x(call[0],**call[1]); assert e and t.split(':')[0]==why,(call,t)
        assert len(a.call('collections.list').json['collections'])==n and a.doc(d)['collection_id'] is None
        # Filed once, with what is under it. Nothing else about it changes.
        put=lambda doc,to,by=m:by('file_document',document_id=doc,collection_id=to)
        assert put(d,'nosuchcollection')[1].startswith('not_found') and put('nosuchdocument',c)[1].startswith('not_found') and put(gone,c)[1].startswith('not_found')
        assert put(kid,c)[1].startswith('already_filed')
        assert checked(m,'file_document',document_id=d,collection_id=c)=={'document_id':d,'collection_id':c,'changed':True}
        assert checked(m2,'file_document',document_id=d,collection_id=c)=={'document_id':d,'collection_id':c,'changed':False}
        now=a.doc(d); assert now['collection_id']==c and a.doc(kid)['collection_id']==c and a.doc(kid)['parent_id']==d and (now['version'],now['text'])==(was['version'],was['text'])
        assert put(d,team)[1].startswith('already_filed') and put(other,c)[1].startswith('already_filed') and a.doc(other)['collection_id']!=c and a.doc(d)['collection_id']==c
        # Nobody gains a document by it: not by filing, not by giving their collection a brief.
        loose=a.new('SECRET-FINDINGS')['id']; assert reads(kg,loose)==reads(kl,loose)==404
        for e,t in (put(loose,team),m('create_project',collection_id=team,brief='Ours',documents=[loose])): assert e and t.startswith('would_share') and 'guest' not in t.lower(),t
        assert reads(kg,loose)==reads(kl,loose)==404 and a.doc(loose)['collection_id'] is None and a.call('projects.list').json['projects']==[]
        h.call('projects.create',403,{'collection_id':team,'brief':'Ours','documents':[loose]})
        there=a.new('Already there',collection_id=team)['id']; assert not checked(m,'file_document',document_id=there,collection_id=team)['changed']
        for x in (kg,kl): a.call('tokens.revoke',token=x['id'])
        assert checked(m,'file_document',document_id=loose,collection_id=team)['changed']
        # The whole onboarding, retried: one project around a document that already exists.
        one=[checked(x,'create_project',collection_id=c,brief='What we know',documents=[d],request_id='onboard') for x in (m,m2)]; assert one[0]==one[1] and one[0]['id']==c and one[0]['documents']==[d] and one[0]['created_by']['handle']=='builder' and m('create_project',collection_id=c,brief='Other words',documents=[d],request_id='onboard')[1].startswith('idempotency_mismatch'),one
        assert checked(m,'create_collection',name='Research')['collection']['project']['pin']==one[0]['pin']
        # Two documents were started above; that is all anyone hears. Nothing reaches an inbox.
        for c_,at in ((a,own),(r,cur)): assert [(e['kind'],e['doc_id']) for e in c_.call('changes',query={'after':at}).json['events']]==[('revision',loose),('revision',there)],'filing told someone'
        assert r.call('inbox').json['items']==[]
        assert a.call('tokens.list').json['tokens'].__len__()==5 and [x['role'] for x in a.call('links.list',doc=d).json['links']]==['edit'],links
        s.restart(hard=True); assert a.doc(d)['collection_id']==c and a.doc(d)['version']==was['version']

    @journey('Coordinate')
    def agents_move_without_sharing(s):
        a=s.client(); _,k,h=as_agent(s,'builder','edit'); m=mcp(s,'/mcp',k['token']); team=col(a,'Team')['id']; shelf=col(a,'Shelf')['id']; quiet=col(a,'Quiet')['id']
        guests=[as_agent(s,'guest'+r,r,team)[1] for r in ('view','comment','edit')]
        def reads(d): return [s.raw('GET','/api/v1/docs/'+d,headers={'Authorization':'Bearer '+g['token']}).status for g in guests]
        front=a.new('Front',collection_id=team)['id']; inner=a.new('Inner',collection_id=team,parent_id=front)['id']
        loose=a.new('# SECRET loose')['id']; kid=a.new('SECRET kid',parent_id=loose)['id']; filed=a.new('SECRET filed',collection_id=shelf)['id']; old=a.new('SECRET old',parent_id=filed)['id']; a.call('docs.trash',doc=old)
        q=project(a,[filed],name='Pinned'); docs=[front,inner,loose,kid,filed,old]
        def state(): return [[a.call('docs.get',doc=d).json for d in docs],a.call('docs.list',query={'trash':'1'}).json,a.call('collections.list').json,a.call('projects.list').json,a.call('tokens.list').json['tokens'].__len__(),[a.call('links.list',doc=d).json for d in docs[:3]],a.call('changes').json]
        was=state()
        # Every way in is shut, by either surface, and a refused request leaves nothing behind.
        for d in (loose,filed,kid):
            for body in ({'collection_id':team},{'parent_id':front},{'parent_id':inner},{'collection_id':team,'parent_id':front},{'collection_id':shelf,'parent_id':front},{'title':'Renamed','collection_id':team}):
                r=h.call('docs.patch',403,body,doc=d); assert r.code=='would_share' and 'guest' not in r.text.lower(),r.text
                assert reads(d)==[404]*3
        for d in (loose,filed): assert m('file_document',document_id=d,collection_id=team)[1].split(':')[0]==('would_share' if d==loose else 'already_filed')
        assert m('create_project',collection_id=team,brief='x',documents=[loose])[1].startswith('would_share')
        assert state()==was,'a refused move changed something'
        # What shows nothing to anyone new still works, exactly as before.
        ok=lambda d,**b:h.call('docs.patch',200,b,doc=d).json
        assert ok(inner,collection_id=team,parent_id=None)['parent_id'] is None and ok(inner,parent_id=front)['parent_id']==front and reads(inner)==[200]*3
        assert ok(front,title='Front page')['title']=='Front page' and ok(loose,title='SECRET renamed')['title']=='SECRET renamed'
        assert ok(loose,collection_id=quiet)['collection_id']==quiet and a.doc(kid)['collection_id']==quiet and ok(loose,collection_id=shelf)['collection_id']==shelf and ok(loose,collection_id=None)['collection_id'] is None
        assert ok(inner,collection_id=None)['collection_id'] is None and reads(inner)==[404]*3
        h.call('docs.patch',403,{'collection_id':team},doc=inner)
        assert a.doc(filed)['version']==1 and a.call('projects.get',project=q['id']).json==q
        # The author may show it on purpose, and once nobody is limited to it the agent may file there.
        a.call('docs.patch',200,{'collection_id':team},doc=filed); assert reads(filed)==[200]*3; a.call('docs.patch',200,{'collection_id':shelf},doc=filed); assert reads(filed)==[404]*3
        h.call('docs.patch',403,{'collection_id':team},doc=filed)
        for g in guests: a.call('tokens.revoke',token=g['id'])
        assert ok(filed,collection_id=team)['collection_id']==team and reads(filed)==[401]*3

    @journey('Durability')
    def old_projects_become_collections(s):
        fix=os.path.join(ROOT,'.spec/conformance/fixtures/before-collections.zip'); n=SUT()
        with zipfile.ZipFile(fix) as z: z.extract('exemplar.db',n.data); facts=json.loads(z.read('facts.json'))
        i,was,keys=facts['ids'],facts['before'],facts['keys']; n.start()
        def same(b):
            assert b.call('projects.list').json['projects']==was['projects'] and b.call('projects.get',project=i['A'],query={'revision':1}).json==was['first']
            assert b.call('orders.list').json['orders']==was['orders'] and {o['id']:o['state'] for o in was['orders']}[i['order']]=='ready' and b.call('projects.reports',project=i['A']).json==was['reports'] and b.call('projects.threads',project=i['A']).json==was['threads']
            for d,o in was['docs'].items():
                now=b.doc(d); assert now.pop('collection_name')=={None:None,i['col']:'Essays',i['A']:'Alpha'}[now['collection_id']] and {**now,'collection_id':o['collection_id']}==o,(now,o)
                assert now['collection_id']==(i['A'] if d in (i['solo'],i['kid']) else o['collection_id']),(d,now['collection_id'])
            got={x['id']:(x['name'],x['count'],x['home_doc_id'],x['project'] and x['project']['pin']) for x in b.call('collections.list').json['collections']}; pin={p['id']:p['pin'] for p in was['projects']}
            assert got=={i['col']:('Essays',1,None,None),i['A']:('Alpha',2,None,pin[i['A']]),i['B']:('Beta',0,None,pin[i['B']]),i['C']:('Empty SECRETNAME',0,None,pin[i['C']]),i['D']:('Dormant',0,None,pin[i['D']])},got
            return got
        try:
            a=n.client(); got=same(a); who=lambda k:n.client(keys[k],'x','agent')
            assert {x['id'] for x in who('worker').call('collections.list').json['collections']}=={i['col'],i['A'],i['B']} and {x['id'] for x in who('reader').call('collections.list').json['collections']}=={i['col']}=={x['id'] for x in who('scoped').call('collections.list').json['collections']}
            assert who('reader').doc(i['solo'])['collection_id'] is None; who('scoped').call('docs.get',404,doc=i['solo']); who('scoped').call('projects.get',404,project=i['A']); who('reader').call('projects.get',403,project=i['A'])
            assert who('worker').call('inbox').json['items']==was['worker_inbox']['items']; m=mcp(n,'/mcp',keys['worker']); assert checked(m,'read_project',project_id=i['A'])==next(p for p in was['projects'] if p['id']==i['A'])
            lease=who('worker').call('orders.claim',200,{},order=i['order']).json['lease']; who('worker').call('orders.update',200,{'action':'release','lease':lease,'note':'Later'},order=i['order'])
            # A receipt is history: an advisory REVIEW stays one.
            done=a.call('orders.get',order=i['done']).json; assert done==next(o for o in was['orders'] if o['id']==i['done']) and done['status']=='VERIFIED' and done['receipt']['verdict']=='REVIEW' and {r['verdict'] for r in was['reports']['reports']}=={'REVIEW'}
            page=n.raw('GET','/p/'+i['slug'],headers={'Accept':'text/html'}); assert page.status==200 and 'Alpha' not in page.text
            was['orders']=a.call('orders.list').json['orders']
            # Once is enough, also after the author has since moved things.
            n.restart(); same(n.client()); a=n.client(); a.call('docs.patch',body={'collection_id':None},doc=i['solo']); n.restart(); assert n.client().doc(i['solo'])['collection_id'] is None
        finally: n.stop()
