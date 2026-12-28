"""Only HTTP and MCP against SUT_CMD. No application or database imports."""
from sut import *
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timedelta, timezone

def as_agent(s, name='research', role='comment', collection=None):
    a=s.client()
    profile=a.call('agents.create',201,{'name':name.title(),'handle':name}).json
    grant=a.call('tokens.create',201,{'agent_id':profile['id'],'name':'laptop','role':role,'collection_id':collection}).json
    assert grant['agent_id']==profile['id']
    return profile, grant, s.client(grant['token'], 'claimed alias','agent')

def checked(m,tool,**args):
    failed,raw=m(tool,**args)
    assert not failed,(tool,raw)
    val=json.loads(raw)
    validate(val,CONTRACT['mcp']['contracts'][tool]['result'],tool)
    return val

def register(journey):
    @journey('Coordinate')
    def separate_profiles_and_parallel_sessions(s):
        a=s.client()
        p,k,h=as_agent(s)
        a.call('agents.create',409,{'name':'Someone else','handle':'Research'})
        a.call('agents.create',400,{'name':'Bad','handle':'owner'})
        h.call('agents.list',403)
        name=a.call('agents.rename',200,{'name':'Ada'},agent=p['id']).json
        assert name['handle']=='research'
        m,n=[mcp(s,'/mcp',k['token'],'Claude Code') for _ in range(2)]
        x,y=[checked(t,'whoami') for t in (m,n)]
        assert x['id']==y['id']==p['id'] and x['session_id'] and y['session_id'] and x['session_id']!=y['session_id']
        assert checked(m,'whoami')==x and checked(n,'get_profile')=={'id':p['id'],'name':'Ada'}
        assert n.rpc('tools/call',{'name':'get_profile','arguments':{}})['result']['structuredContent']['id']==p['id']
        assert next(t for t in m.rpc('tools/list',{})['result']['tools'] if t['name']=='get_profile')['_meta']['openai/profile'] is True
        run={'X-Exemplar-Run':uuid.uuid4().hex,'X-Exemplar-Session-Name':'Writing'}
        q=h.call('identity',headers=run).json
        assert q['id']==x['id'] and q['session_id'] and q==h.call('identity',headers=run).json
        r=a.call('agents.list').json['agents'][0]
        assert len({t['id'] for t in r['sessions'] if t['active']})==3 and 'Writing' in [t['name'] for t in r['sessions']]
        token=a.call('tokens.create',201,{'agent_id':p['id'],'name':'desktop','role':'comment'}).json
        a.call('tokens.revoke',token=k['id'])
        h.call('identity',401)
        other=s.client(token['token'])
        assert other.call('identity').json['id']==x['id']
        s.restart()
        assert other.call('identity').json['id']==x['id']
        a.call('agents.disable',agent=p['id'])
        other.call('identity',401)
        a.call('tokens.create',404,{'agent_id':p['id'],'name':'another','role':'edit'})

    @journey('Coordinate')
    def durable_inbox_replies_and_cursor(s):
        a=s.client(); d=a.new('# Tides\nHarbour time.')['id']
        p,k,h=as_agent(s)
        m=mcp(s,'/mcp',k['token'])
        sid=checked(m,'whoami')['session_id']
        before=checked(m,'inbox')['cursor']
        t=a.call('threads.create',201,{'body':'Ask @research/'+sid+' for a source','quote':'Harbour time.'},doc=d).json
        rid=t['id']; root=t['comments'][0]['id']
        items=checked(m,'inbox',unread=True)['items']
        assert len(items)==1 and items[0]['event']['session_id']==sid and items[0]['event']['ref']==rid
        cursor=items[0]['event']['cursor']
        assert checked(m,'changes_since',after=before)['events'][0]['ref']==rid
        assert checked(m,'get_thread',thread_id=rid,document_id=d)['latest']==root
        assert checked(m,'mark_inbox',ref=rid,action='read',cursor=cursor)['unread'] is False
        assert not a.call('threads.get',doc=d,thread=rid).json['thread']['resolved']
        assert not m('reply',document_id=d,thread_id=rid,body='Check the table.',after=root,request_id='explicit-key')[0]
        assert len(a.call('inbox').json['items'])==1
        oid=a.call('threads.get',doc=d,thread=rid).json['latest']
        assert oid!=root
        r=a.call('threads.reply',409,{'after':root,'body':'late'},doc=d,thread=rid)
        assert r.code=='newer_message'
        assert not m('reply',document_id=d,thread_id=rid,body='Check the table.',after=root,request_id='explicit-key')[0]
        assert len(a.feedback(d)['threads'][0]['comments'])==2
        a.call('threads.reply',201,{'after':oid,'body':'Corrected.'},doc=d,thread=rid)
        res=checked(m,'wait_for_reply',document_id=d,thread_id=rid,after=oid,wait_ms=50)
        assert len(res['events'])==1 and 'Corrected.' in res['events'][0]['summary']
        assert checked(m,'mark_inbox',ref=rid,action='read',cursor=cursor)['unread']
        def act(action,**kw):return h.call('inbox.set',200,{'action':action,**kw},ref=rid).json
        assert act('read')['unread']==False and act('unread')['unread']==True
        assert act('unfollow')['following']==False and act('follow')['following']
        act('snooze',until=(datetime.now(timezone.utc)+timedelta(days=1)).isoformat())
        s.restart(hard=True)
        assert h.call('inbox').json['items']==[] and len(h.call('inbox',query={'snoozed':1}).json['items'])==1
        act('unsnooze')
        assert len(h.call('inbox').json['items'])==1
        assert len(h.call('changes',query={'after':cursor,'thread_id':rid}).json['events'])==2
        h.call('changes',400,query={'after':'forged'})
        end=h.call('changes',query={'after':res['cursor'],'wait_ms':50}).json
        assert end['events']==[] and end['cursor']==res['cursor']
        with ThreadPoolExecutor(max_workers=1) as pool:
            future=pool.submit(h.call,'changes',401,query={'after':end['cursor'],'wait_ms':3000})
            time.sleep(.12)
            a.call('tokens.revoke',token=k['id'])
            a.call('threads.reply',201,{'body':'PRIVATE'},doc=d,thread=rid)
            assert 'PRIVATE' not in future.result(timeout=2).text

    @journey('Coordinate')
    def activity_follows_live_grants(s):
        a=s.client(); col=a.call('collections.create',201,{'name':'Inside'}).json['id']
        d=a.new('In',collection_id=col)['id']; out=a.new('HIDDENREF')['id']
        p,k,h=as_agent(s,collection=col)
        _,_,v=as_agent(s,'reader','view')
        _,tok=a.link(d); guest=s.client(tok)
        for cl in (guest,v):
            cl.call('inbox',403); cl.call('changes',403)
        for doc in (out,d):
            a.call('reviews.create',201,{'base_version':1,'summary':'@research review','comments':[{'body':'@research Does it fit?'}],'proposals':[{'summary':'@research Add','edits':[{'replace':'yes'}]}]},doc=doc)
        rows=h.call('inbox').json['items']; assert len(rows)>=2 and all(z['event']['doc_id']==d for z in rows)
        assert 'HIDDENREF' not in h.call('changes').text
        r=rows[0]['event']['ref']
        a.call('docs.patch',body={'collection_id':None},doc=d)
        assert not h.call('inbox').json['items'] and not h.call('changes').json['events']
        h.call('inbox.set',404,{'action':'read'},ref=r)
