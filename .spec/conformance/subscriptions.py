"""Signed webhooks are received by the independent loopback service, never inline mocks."""
from coordination import *
import urllib.request,zipfile,io

def rpc_headers(token,method):
    return {'Authorization':'Bearer '+token,'Mcp-Protocol-Version':'2026-07-28','Mcp-Method':method,
            'Content-Type':'application/json','Accept':'application/json, text/event-stream'}

def rpc_body(method,**args):
    meta={'io.modelcontextprotocol/protocolVersion':'2026-07-28','io.modelcontextprotocol/clientInfo':{'name':'claude-code','version':'1'},'io.modelcontextprotocol/clientCapabilities':{}}
    return json.dumps({'jsonrpc':'2.0','id':18,'method':method,'params':{'_meta':meta,**args}}).encode()

def modern(s,token,method,**kw):
    headers=rpc_headers(token,method)
    if method=='tools/call':headers['Mcp-Name']=kw['name']
    r=s.raw('POST','/mcp',rpc_body(method,**kw),headers)
    assert r.status==200,(method,r.status,r.text[:300])
    return r.json

def check_rpc(response,method,error=None):
    c=CONTRACT['mcp']['events']['events/'+method]
    if error is not None:
        validate(response['error'],c['error'])
        assert response['error']['code']==error,response
        return response['error']
    assert 'result' in response,response
    validate(response['result'],c['result'])
    return response['result']

def register(journey):
    @journey('Coordinate')
    def mcp_event_poll_and_push(s):
        a=s.client();d=a.new('HIDDENDRAFT')['id'];p,k,h=as_agent(s)
        _,_,v=as_agent(s,'viewer','view')
        m=mcp(s,'/mcp',k['token'])
        assert 'events' in m.init['result']['capabilities']
        assert 'events' in modern(s,k['token'],'server/discover')['result']['capabilities']
        profile=modern(s,k['token'],'tools/call',name='get_profile',arguments={})
        assert profile['result']['structuredContent']['id']==p['id']
        cat=check_rpc(m.rpc('events/list',{}),'list')['events']
        assert {e['name'] for e in cat}=={'inbox.updated','order.updated'}
        assert all(set(e['delivery'])=={'poll','push','webhook'} for e in cat)
        check_rpc(modern(s,v.token,'events/list'),'list',-32024)
        args={'name':'inbox.updated','arguments':{'document_id':d}}
        def poll(cur=None,**extra):
            return check_rpc(m.rpc('events/poll',{**args,'cursor':cur,**extra}),'poll')
        first=poll();assert not first['events'] and first['cursor']
        check_rpc(m.rpc('events/poll',{'name':'bogus'}),'poll',-32023)
        check_rpc(m.rpc('events/poll',{**args,'arguments':{'text':'anything'}}),'poll',-32602)
        check_rpc(m.rpc('events/poll',{**args,'cursor':'bad'}),'poll',-32602)
        a.call('threads.create',201,{'body':'Unaddressed'},doc=d)
        for phrase in ('HIDDENONE','HIDDENTWO'):a.call('threads.create',201,{'body':'@research '+phrase},doc=d)
        page=poll(first['cursor'],maxEvents=1)
        assert page['hasMore'] and len(page['events'])==1
        nxt=poll(page['cursor']);assert len(nxt['events'])==1 and not nxt['hasMore'] and 'HIDDEN' not in json.dumps(nxt)
        assert len(poll(first['cursor'])['events'])==2
        stream=http.client.HTTPConnection('127.0.0.1',s.port,timeout=4)
        stream.request('POST','/mcp',rpc_body('events/stream',**args,cursor=page['cursor']),rpc_headers(k['token'],'events/stream'))
        r=stream.getresponse();assert r.status==200 and 'text/event-stream' in r.headers['Content-Type']
        def frame():
            for line in r:
                if line.startswith(b'data:'):return json.loads(line[5:])
        active=frame();assert active['method']=='notifications/events/active' and active['params']['_meta']['io.modelcontextprotocol/subscriptionId']==18
        replay=frame();assert replay['method']=='notifications/events/event' and replay['params']['eventId']==nxt['events'][0]['eventId']
        a.call('threads.create',201,{'body':'@research HIDDENTHREE'},doc=d)
        event=frame();assert event['method']=='notifications/events/event' and 'HIDDEN' not in json.dumps(event)
        a.call('tokens.revoke',token=k['id'])
        a.call('threads.create',201,{'body':'@research after'},doc=d)
        assert b'notifications/events/event' not in r.read()
        stream.close()

    @journey('Coordinate')
    def mcp_event_callback_delivery(_):
        proc=twin('event_twin.py',9313,0);base='http://127.0.0.1:9313'
        s=SUT({'EXEMPLAR_EVENT_TWIN':base})
        def state():return json.load(urllib.request.urlopen(base+'/_twin/state',timeout=2))
        def fault(x):urllib.request.urlopen(base+'/_twin/fault',json.dumps({'fault':x}).encode(),timeout=2).read()
        def delivered(n):
            for _ in range(120):
                data=state()['deliveries']
                if len(data)>=n:return data
                time.sleep(.06)
            raise AssertionError(('missing delivery',n,len(data)))
        try:
            s.start();a=s.client();d=a.new('HIDDEN')['id'];p,k,h=as_agent(s)
            keys=state()['keys'];m=mcp(s,'/mcp',k['token'],'ChatGPT')
            args={'name':'inbox.updated','arguments':{'document_id':d}}
            def sub(path='/receive',error=None,secret=keys[0],url=None,**kw):
                q={**args,'delivery':{'mode':'webhook','url':url or base+path,'secret':secret},**kw}
                return check_rpc(m.rpc('events/subscribe',q),'subscribe',error)
            for url in ('http://example.test/hook','https://100.122.1.2/','https://127.0.0.1/','https://[::1]/','https://name@example.test/','https://[::ffff:127.0.0.1]/','http://127.0.0.1:1'):
                sub(url=url,error=-32602)
            sub(secret='bad',error=-32602)
            fault('bad');assert sub(error=-32015)['data']['reason']=='challenge_failed'
            fault('redirect');sub(error=-32015)
            assert len(state()['challenges'])==2
            fault('none')
            original=sub();ident=original['id']
            assert sub()['id']==ident and len(state()['challenges'])==3
            items=a.call('subscriptions.list').json['subscriptions']
            assert len(items)==1 and items[0]['id']==ident and '/receive' not in str(items)
            h.call('subscriptions.list',403)
            def signal():return a.call('threads.create',201,{'body':'@research HIDDEN'},doc=d).json['id']
            fault('once');t=signal()
            data=delivered(2);first,second=data
            assert first['sub']==ident and first['id']==second['id'] and first['body']['data']['ref']==t and 'HIDDEN' not in str(first)
            validate(first['body'],CONTRACT['definitions']['Occurrence'])
            s.restart(hard=True);m=mcp(s,'/mcp',k['token'],'ChatGPT')
            t=signal()
            assert delivered(3)[2]['body']['data']['ref']==t
            assert sub(secret=keys[1])['id']==ident
            signal();assert set(delivered(4)[3]['keys'])=={0,1}
            z=zipfile.ZipFile(io.BytesIO(a.call('archive').body))
            assert not any(x.encode() in z.read(n) for n in z.namelist() for x in keys+[base+'/receive'])
            for _ in range(2):
                check_rpc(m.rpc('events/unsubscribe',{**args,'delivery':{'mode':'webhook','url':base+'/receive'}}),'unsubscribe')
            assert not a.call('subscriptions.list').json['subscriptions']
            s1=sub('/break');a.call('subscriptions.stop',200,subscription=s1['id'])
            sub('/expires',ttlMs=200);time.sleep(.35);signal()
            time.sleep(.6);assert len(state()['deliveries'])==4
            fault('gone');sub('/gone');signal();delivered(5)
            time.sleep(.5);assert a.call('subscriptions.list').json['subscriptions']==[]
            fault('none');sub('/revoked')
            a.call('tokens.revoke',token=k['id']);signal();time.sleep(.8)
            assert len(state()['deliveries'])==5 and not a.call('subscriptions.list').json['subscriptions']
        finally:
            s.stop();proc.terminate();proc.wait(timeout=5)
