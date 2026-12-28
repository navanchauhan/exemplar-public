"""People and agents talk in a project. Only HTTP and MCP, never the application's own code."""
from projects import *
from subscriptions import check_rpc, modern

def register(journey):
    @journey('Coordinate')
    def project_discussion(s):
        a=s.client(); d=a.new('# Tides\n\nHarbour time.')['id']
        q=project(a,[d]); proj=q['id']; assert proj
        p,k,h=as_agent(s); _,k2,_=as_agent(s,'writer')
        m,n=mcp(s,'/mcp',k['token']),mcp(s,'/mcp',k2['token'])
        sid=checked(m,'whoami')['session_id']; start=checked(m,'inbox')['cursor']
        assert a.call('projects.threads',project=proj).json=={'project_id':proj,'revision':1,'threads':[]}
        body={'body':'@research/'+sid+' which port first?','kind':'question'}
        t=a.call('projects.threads.create',201,body,project=proj,key='one').json; ref=t['id']; root=t['comments'][0]['id']
        assert t['kind']=='question' and t['anchor'] is None and t['base_version']==1 and not t['resolved']
        r=a.call('projects.threads.create',200,body,project=proj,key='one'); assert r.json['id']==ref and r.json['replayed'] is True
        a.call('projects.threads.create',409,{'body':'Other words'},project=proj,key='one')
        for bad in ({'body':' '},{'body':'x','quote':'Harbour time.'},{'body':'x','kind':'document'},{'body':'x','kind':'proposal'}):
            a.call('projects.threads.create',400,bad,project=proj)
        # It arrives once, under the project's name, where the agent can answer it.
        got=checked(m,'inbox',unread=True)['items']; assert len(got)==1,got
        e=got[0]['event']; assert (e['project_id'],e['doc_id'],e['title'],e['ref'],e['session_id'],e['thread_id'])==(proj,'','Tides',ref,sid,ref) and got[0]['reason']=='mention'
        assert not checked(n,'inbox')['items'] and not a.call('inbox').json['items']
        x=checked(m,'get_thread',project_id=proj,thread_id=ref); assert x['latest']==root and x['project_id']==proj and x['version']==1 and x['thread']['id']==ref
        assert not m('reply',project_id=proj,thread_id=ref,body='Start with the north. @writer agrees?',after=root,request_id='r1')[0]
        assert not m('reply',project_id=proj,thread_id=ref,body='Start with the north. @writer agrees?',after=root,request_id='r1')[0]
        late=checked(n,'inbox')['items']; assert len(late)==1 and late[0]['event']['project_id']==proj
        r=a.call('projects.threads.reply',409,{'body':'late','after':root},project=proj,thread=ref); assert r.code=='newer_message'
        latest=a.call('projects.threads.get',project=proj,thread=ref).json['latest']; assert latest not in (root,ref)
        assert len(a.call('projects.threads',project=proj).json['threads'][0]['comments'])==2
        box=a.call('inbox').json['items']; assert len(box)==1 and box[0]['event']['project_id']==proj and box[0]['event']['actor']['handle']=='research'
        with ThreadPoolExecutor(max_workers=1) as pool:
            f=pool.submit(checked,m,'wait_for_reply',project_id=proj,thread_id=ref,after=latest,wait_ms=6000); time.sleep(.15)
            a.call('projects.threads.reply',201,{'body':'Go ahead.','after':latest},project=proj,thread=ref); ans=f.result(timeout=8)
        assert len(ans['events'])==1 and ans['events'][0]['summary']=='Go ahead.'
        # An agent can open one too, and list what is said.
        failed,said=n('comment',project_id=proj,body='@research who has the table?'); assert not failed,said
        other=next(t for t in a.call('projects.threads',project=proj).json['threads'] if t['id']!=ref); assert other['kind']=='comment' and other['author']['handle']=='writer'
        failed,said=m('list_feedback',project_id=proj); validate(json.loads(said),CONTRACT['definitions']['ProjectThreads']); assert not failed and len(json.loads(said)['threads'])==2
        h.call('projects.threads.resolve',200,project=proj,thread=ref); assert a.call('projects.threads.get',project=proj,thread=ref).json['thread']['resolved']
        failed,said=m('list_feedback',project_id=proj,open_only=True); assert [t['id'] for t in json.loads(said)['threads']]==[other['id']]
        a.call('projects.threads.reopen',200,project=proj,thread=ref)
        # Filters tell a project from a document, and naming both is refused.
        a.call('threads.create',201,{'body':'On the page'},doc=d)
        ev=checked(m,'changes_since',after=start,project_id=proj)['events']; assert ev and all(z['project_id']==proj and z['doc_id']=='' for z in ev)
        ev=checked(m,'changes_since',after=start,doc_id=d)['events']; assert ev and all('project_id' not in z and z['doc_id']==d for z in ev)
        a.call('changes',400,query={'project_id':proj,'doc_id':d})
        for tool,args in (('comment',{'body':'x'}),('reply',{'body':'x','thread_id':ref}),('get_thread',{'thread_id':ref}),('list_feedback',{}),('wait_for_reply',{'thread_id':ref,'after':latest,'wait_ms':10})):
            assert m(tool,document_id=d,project_id=proj,**args)[0],tool
        assert m('comment',project_id=proj,body='x',quote='Harbour')[0]
        # A thread is found only where it was started, and a project is not a document.
        a.call('threads.get',404,doc=d,thread=ref); a.call('threads.reply',404,{'body':'x'},doc=d,thread=ref)
        page=a.feedback(d)['threads'][0]['id']; a.call('projects.threads.get',404,project=proj,thread=page); a.call('projects.threads.reply',404,{'body':'x'},project=proj,thread=page)
        for guess in (proj,'project:'+proj): a.call('feedback',404,doc=guess); a.call('threads.create',404,{'body':'x'},doc=guess); assert m('list_feedback',document_id=guess)[0]
        assert a.feedback(d)['threads'][0]['comments'][0]['body']=='On the page' and len(a.feedback(d)['threads'])==1
        # Talk is not a change to the brief, and events carry no words.
        assert a.call('projects.get',project=proj).json==q
        args={'name':'inbox.updated','arguments':{'project_id':proj}}
        c0=check_rpc(m.rpc('events/poll',{**args,'cursor':None}),'poll')['cursor']
        a.call('threads.create',201,{'body':'@research HIDDENDOC'},doc=d); a.call('projects.threads.reply',201,{'body':'@research HIDDENTALK'},project=proj,thread=ref)
        poll=check_rpc(m.rpc('events/poll',{**args,'cursor':c0}),'poll'); assert len(poll['events'])==1 and 'HIDDEN' not in json.dumps(poll)
        assert poll['events'][0]['data']=={'project_id':proj,'document_id':'','ref':ref,'kind':'reply'},poll
        check_rpc(m.rpc('events/poll',{'name':'inbox.updated','arguments':{'project_id':proj,'document_id':d}}),'poll',-32602)

    @journey('Coordinate')
    def project_talk_stays_inside(s):
        a=s.client(); col=a.call('collections.create',201,{'name':'Team'}).json['id']
        d=a.new('In SHAREDTEXT',collection_id=col)['id']; out=a.new('Outside')['id']
        proj=project(a,[d])['id']; bare=project(a,[],name='Bare')['id']
        _,k,h=as_agent(s,collection=col); _,_,far=as_agent(s,'far',collection=a.call('collections.create',201,{'name':'Else'}).json['id'])
        _,kv,v=as_agent(s,'reader','view'); guest=s.client(a.link(d)[1])
        t=a.call('projects.threads.create',201,{'body':'@research @far @reader SECRETTALK'},project=proj).json['id']
        lone=a.call('projects.threads.create',201,{'body':'@research SECRETBARE'},project=bare).json['id']
        assert [i['event']['ref'] for i in h.call('inbox').json['items']]==[t]
        for cl in (guest,v):
            cl.call('projects.threads',403,project=proj); cl.call('projects.threads.create',403,{'body':'x'},project=proj)
        def shut(cl,project,ref):
            cl.call('projects.threads',404,project=project); cl.call('projects.threads.get',404,project=project,thread=ref)
            cl.call('projects.threads.create',404,{'body':'x'},project=project); cl.call('projects.threads.reply',404,{'body':'x'},project=project,thread=ref)
            cl.call('projects.threads.resolve',404,project=project,thread=ref); cl.call('projects.threads.reopen',404,project=project,thread=ref)
            cl.call('changes',404,query={'project_id':project}); cl.call('inbox.set',404,{'action':'follow'},ref=ref)
            assert 'SECRET' not in cl.call('inbox').text+cl.call('changes').text
        shut(far,proj,t); assert 'SECRETBARE' not in h.call('changes').text
        h.call('projects.threads',404,project=bare); h.call('projects.threads.get',404,project=bare,thread=lone)
        h.call('projects.threads.reply',201,{'body':'Noted.'},project=proj,thread=t,key='again'); cur=h.call('inbox').json['cursor']
        # Nothing said here reaches a reader of the document or a published piece.
        assert 'SECRETTALK' not in json.dumps([guest.call('feedback',doc=d).json,guest.call('history',doc=d).json])
        pub=zipfile.ZipFile(io.BytesIO(a.call('export',doc=d,query={'format':'site'}).body)); assert all(b'SECRETTALK' not in pub.read(x) for x in pub.namelist())
        # Widening the project shuts out whoever cannot read all of it, including a wait already open.
        def widen(docs,rev): a.call('projects.update',200,{'name':'Tides','brief':'Explain the tides.','requirements':'Cite sources.','documents':docs,'expected_revision':rev},project=proj)
        with ThreadPoolExecutor(max_workers=1) as pool:
            f=pool.submit(h.call,'changes',404,query={'project_id':proj,'after':cur,'wait_ms':3000}); time.sleep(.15)
            widen([d,out],1); a.call('projects.threads.reply',201,{'body':'@research SECRETLATER'},project=proj,thread=t); assert 'SECRET' not in f.result(timeout=5).text
        shut(h,proj,t); h.call('projects.threads.reply',404,{'body':'Noted.'},project=proj,thread=t,key='again')
        widen([d],2); assert h.call('projects.threads',project=proj).json['revision']==3
        a.call('docs.patch',body={'collection_id':None},doc=d); shut(h,proj,t); a.call('docs.patch',body={'collection_id':col},doc=d)
        a.call('tokens.revoke',token=k['id']); h.call('projects.threads',401,project=proj)
        # The private handoff and the backup keep it; the backup of a backup does too.
        z=zipfile.ZipFile(io.BytesIO(a.call('projects.export',project=proj).body)); talk=json.loads(z.read('discussions.json'))
        validate(talk,CONTRACT['definitions']['ProjectThreads']); assert [c['body'] for c in talk['threads'][0]['comments']]==['@research @far @reader SECRETTALK','Noted.','@research SECRETLATER']
        assert json.loads(z.read('manifest.json'))['sha256']['discussions.json']==hashlib.sha256(z.read('discussions.json')).hexdigest()
        assert not any(b'SECRETBARE' in z.read(x) for x in z.namelist())
        before=a.call('projects.threads',project=proj).json; f=os.path.join(s.data,'talk.zip'); open(f,'wb').write(a.call('archive').body)
        n=SUT(); res=n.cli('restore',f); assert res.returncode==0,res.stderr; n.start()
        try:
            b=n.client(); assert b.call('projects.threads',project=proj).json==before
            assert any(i['event'].get('project_id')==proj for i in b.call('inbox').json['items'])
        finally: n.stop()

    @journey('Coordinate')
    def agents_create_projects(s):
        a=s.client(); col=a.call('collections.create',201,{'name':'Team'}).json['id']
        d=a.new('In',collection_id=col)['id']; out=a.new('HIDDENOUT')['id']
        p,k,h=as_agent(s,'builder','edit'); _,kc,near=as_agent(s,'near','edit',col); _,_,c=as_agent(s); _,_,v=as_agent(s,'reader','view'); guest=s.client(a.link(d,'edit')[1])
        m=mcp(s,'/mcp',k['token']); q=checked(m,'create_project',name='Tides',brief='Explain the tides.',documents=[d],request_id='once')
        assert (q['name'],q['brief'],q['requirements'],q['documents'],q['revision'],q['sources'],q['checks'])==('Tides','Explain the tides.','',[d],1,[],[]) and len(q['pin'])==64
        assert q['created_by']['kind']=='agent' and q['created_by']['handle']=='builder',q
        assert checked(m,'create_project',name='Tides',brief='Explain the tides.',documents=[d],request_id='once')['id']==q['id']
        same=[checked(m,'create_project',name='Waves',documents=[d])['id'] for _ in range(2)]; assert same[0]==same[1]!=q['id']
        assert [x['id'] for x in a.call('projects.list').json['projects']]==[same[0],q['id']] and a.call('projects.get',project=q['id']).json['pin']==q['pin']
        # Only what it may edit, and never an empty one it could not open.
        whole={'name':'X','brief':'','requirements':'','documents':[d]}
        for docs,want in (([],400),([d,'nosuchdocument'],404)): h.call('projects.create',want,{**whole,'documents':docs})
        r=near.call('projects.create',404,{**whole,'documents':[d,out]}); assert 'HIDDENOUT' not in r.text
        assert near.call('projects.create',201,whole,key='n').json['id']==near.call('projects.create',200,whole,key='n').json['id']
        near.call('projects.create',409,{**whole,'name':'Y'},key='n')
        for cl in (c,v,guest): cl.call('projects.create',403,whole)
        assert len(a.call('projects.list').json['projects'])==3
        # Starting it gives no hold over it: the author alone changes it, and keeps who began it.
        repl={**whole,'name':'Tides','brief':'Mine now.','expected_revision':1}; h.call('projects.update',403,repl,project=q['id']); h.call('projects.export',403,project=q['id'])
        now=a.call('projects.update',200,repl,project=q['id']).json; assert now['created_by']==q['created_by'] and h.call('projects.get',project=q['id']).json['brief']=='Mine now.'
        assert not m('comment',project_id=q['id'],body='@near ready?')[0] and near.call('inbox').json['items'][0]['event']['project_id']==q['id']
        a.call('docs.patch',body={'collection_id':None},doc=d); near.call('projects.create',404,whole,key='n')
        a.call('tokens.revoke',token=k['id']); h.call('projects.create',401,whole)
        assert a.call('projects.create',201,{**whole,'documents':[]}).json['created_by']['kind']=='owner'

    @journey('Coordinate')
    def a_thread_id_is_enough(s):
        """What a connection with an older saved tool list can send: thread_id, after, body, request_id."""
        a=s.client(); d=a.new('# Tides\n\nHarbour time.')['id']; proj=project(a,[d])['id']
        p,k,h=as_agent(s); m=mcp(s,'/mcp',k['token'])
        # A fresh list offers project_id and never asks for a place.
        tools={t['name']:t['inputSchema'] for t in m.rpc('tools/list',{})['result']['tools']}
        for name in ('comment','reply','get_thread','list_feedback','wait_for_reply'):
            assert {'document_id','project_id'}<=set(tools[name]['properties']) and not {'document_id','project_id'}&set(tools[name].get('required',[])),name
        # The event carries a project and an empty document. Its ref alone leads to the words and back.
        args={'name':'inbox.updated','arguments':{}}; c0=check_rpc(m.rpc('events/poll',{**args,'cursor':None}),'poll')['cursor']
        a.call('projects.threads.create',201,{'body':'@research which port first?'},project=proj)
        got=check_rpc(m.rpc('events/poll',{**args,'cursor':c0}),'poll')['events']; assert len(got)==1
        data=got[0]['data']; ref=data['ref']; assert data['project_id']==proj and data['document_id']==''
        x=checked(m,'get_thread',thread_id=ref); assert (x['project_id'],x['doc_id'],x['thread']['id'])==(proj,'',ref) and 'which port' in x['thread']['comments'][0]['body']
        assert x==checked(m,'get_thread',thread_id=ref,document_id='')==checked(m,'get_thread',thread_id=ref,project_id=proj)
        first=dict(thread_id=ref,after=x['latest'],body='The north.',request_id='r1')
        for extra in ({},{},{'document_id':''},{'project_id':proj}): failed,said=m('reply',**first,**extra); assert not failed,said
        failed,said=m('reply',**{**first,'body':'The south.'}); assert failed and said.startswith('idempotency_mismatch'),said
        failed,said=m('reply',**{**first,'request_id':'r2'}); assert failed and said.startswith('newer_message'),said
        talk=lambda: a.call('projects.threads.get',project=proj,thread=ref).json
        assert [c['body'] for c in talk()['thread']['comments']]==['@research which port first?','The north.'] and talk()['thread']['comments'][1]['author']['handle']=='research'
        # Without a key of its own the same reply is still one reply.
        at=talk()['latest']
        for _ in range(2): assert not m('reply',thread_id=ref,after=at,body='Then the west.')[0]
        assert len(talk()['thread']['comments'])==3
        a.call('projects.threads.reply',201,{'body':'Go.'},project=proj,thread=ref)
        assert [e['summary'] for e in checked(m,'wait_for_reply',thread_id=ref,after=talk()['thread']['comments'][-2]['id'],wait_ms=2000)['events']]==['Go.']
        # The newer protocol gives the same answer.
        r=modern(s,k['token'],'tools/call',name='get_thread',arguments={'thread_id':ref})['result']; assert not r.get('isError') and json.loads(r['content'][0]['text'])['project_id']==proj
        # So do a comment on a document, a proposal and a review.
        t=a.call('threads.create',201,{'body':'On the page'},doc=d).json['id']; x=checked(m,'get_thread',thread_id=t); assert x['doc_id']==d and 'project_id' not in x and x['thread']['id']==t
        assert not m('reply',thread_id=t,after=x['latest'],body='Seen.',request_id='d1')[0]
        failed,said=m('reply',thread_id=t,after=x['latest'],body='Late.'); assert failed and said.startswith('newer_message')
        rev=a.call('reviews.create',201,{'base_version':1,'summary':'Fine.','proposals':[{'summary':'Shorter','edits':[{'quote':'Harbour time.','replace':'Harbour.'}]}]},doc=d).json
        f=a.feedback(d); pr=f['proposals'][0]['id']; rv=f['reviews'][0]['id']
        assert checked(m,'get_thread',thread_id=pr)['proposal']['id']==pr and not m('reply',thread_id=pr,after=pr,body='Agreed.')[0]
        assert checked(m,'get_thread',thread_id=rv)['review']['id']==rv and m('reply',thread_id=rv,body='x')[1].startswith('not_found')
        # A place that is named is never corrected, and a project is still not a document.
        for wrong in ({'document_id':d},{'document_id':proj},{'document_id':'project:'+proj},{'project_id':d}):
            for tool,more in (('get_thread',{}),('reply',{'body':'x'})):
                failed,said=m(tool,thread_id=ref,**wrong,**more); assert failed and said.startswith('not_found'),(tool,wrong,said)
        for tool,more in (('get_thread',{}),('reply',{'body':'x'})):
            assert m(tool,thread_id=t,project_id=proj,**more)[1].startswith('not_found')
            assert m(tool,thread_id=ref,document_id=d,project_id=proj,**more)[1].startswith('bad_request')
        for tool,more in (('comment',{'body':'x'}),('list_feedback',{})):
            failed,said=m(tool,**more); assert failed and said.startswith('bad_request') and 'project_id' in said and 'document_id' in said,said
        n=(len(talk()['thread']['comments']),len(a.feedback(d)['threads'])); assert n==(4,2),n

    @journey('Coordinate')
    def a_thread_id_opens_nothing_new(s):
        a=s.client(); col=a.call('collections.create',201,{'name':'Team'}).json['id']; other=a.call('collections.create',201,{'name':'Else'}).json['id']
        d=a.new('In',collection_id=col)['id']; out=a.new('Out',collection_id=other)['id']; loose=a.new('Loose')['id']
        proj=project(a,[d])['id']; both=project(a,[d,out],name='Both')['id']; bare=project(a,[],name='Bare')['id']
        say=lambda at: a.call('projects.threads.create',201,{'body':'SECRETTALK'},project=at).json['id']
        page=lambda at: a.call('threads.create',201,{'body':'SECRETPAGE'},doc=at).json['id']
        t,wide,lone=say(proj),say(both),say(bare); td,to,tl=page(d),page(out),page(loose)
        _,k,h=as_agent(s,collection=col); _,kf,_=as_agent(s,'far',collection=other); _,kv,_=as_agent(s,'reader','view')
        m,far,view=(mcp(s,'/mcp',x['token']) for x in (k,kf,kv)); tok=a.link(d)[1]; look=a.link(d,'view')[1]
        guest,seer=mcp(s,'/s/'+tok+'/mcp'),mcp(s,'/s/'+look+'/mcp')
        nothing=m('get_thread',thread_id='nosuchthread0000')[1]; assert nothing.startswith('not_found')
        def shut(cl,ref,want=None):
            for tool,more in (('get_thread',{}),('reply',{'body':'x'}),('reply',{'body':' '}),('reply',{'body':'x','after':'wrong'})):
                failed,said=cl(tool,thread_id=ref,**more); assert failed and said==(want or nothing),(tool,more,said)
        for ref in (wide,lone,to,tl): shut(m,ref)
        for ref in (t,wide,lone,td,tl): shut(far,ref)
        # A link stays in its document, and says the same of a project's thread as of nothing.
        for ref in (t,wide,lone,to,tl,'nosuchthread0000'): shut(guest,ref)
        assert checked(guest,'get_thread',thread_id=td)['doc_id']==d and not guest('reply',thread_id=td,body='From the link.')[0]
        # View access is told the same of every ID.
        for cl in (view,seer):
            no=cl('get_thread',thread_id='nosuchthread0000')[1]; assert no.startswith('forbidden'),no
            for ref in (t,wide,lone,td,to): shut(cl,ref,no)
        # What is in reach works, and stops the moment it is not.
        assert checked(m,'get_thread',thread_id=t)['project_id']==proj and checked(m,'get_thread',thread_id=td)['doc_id']==d and checked(far,'get_thread',thread_id=to)['doc_id']==out
        assert not m('reply',thread_id=t,body='Noted.',request_id='once')[0]
        def widen(docs,rev): a.call('projects.update',200,{'name':'Tides','brief':'Explain the tides.','requirements':'Cite sources.','documents':docs,'expected_revision':rev},project=proj)
        def gone(): shut(m,t); assert m('reply',thread_id=t,body='Noted.',request_id='once')[1]==nothing
        widen([d,out],1); gone(); widen([d],2); assert not m('reply',thread_id=t,body='Noted.',request_id='once')[0]
        a.call('docs.patch',body={'collection_id':None},doc=d); gone(); shut(m,td); a.call('docs.patch',body={'collection_id':col},doc=d)
        a.call('docs.trash',200,doc=d); gone(); shut(m,td); a.call('docs.recover',200,doc=d)
        said=[c['body'] for c in a.call('projects.threads.get',project=proj,thread=t).json['thread']['comments']]; assert said==['SECRETTALK','Noted.'],said
        assert all(len(a.call('projects.threads.get',project=x,thread=y).json['thread']['comments'])==1 for x,y in ((both,wide),(bare,lone)))
        a.call('tokens.revoke',token=k['id'])
        try: failed,said=m('get_thread',thread_id=t); assert failed and 'SECRET' not in said
        except AssertionError as e: assert '401' in str(e),e
