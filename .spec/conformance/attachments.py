"""Pictures and recordings in discussions. Only HTTP and MCP, with made-up media."""
from discussions import *
from live import *
import base64

MEDIA=os.path.join(os.path.dirname(os.path.abspath(__file__)),'fixtures','media')
def media(name): return open(os.path.join(MEDIA,name),'rb').read()
def b64(b): return base64.b64encode(b).decode()
CHART,CLIP,VOICE=media('chart.png'),media('screen.mp4'),media('voice.m4a')

def form(message,files):
    """A multipart body as a browser writes it. files is a list of (name, bytes) or (name, bytes, claimed type)."""
    edge=b'----exemplar'+uuid.uuid4().hex.encode(); out=[]
    if message is not None: out.append(b'Content-Disposition: form-data; name="message"\r\n\r\n'+json.dumps(message).encode())
    for name,data,*kind in files:
        quoted=name.replace('"','%22').replace('\r','%0D').replace('\n','%0A').encode()
        out.append(b'Content-Disposition: form-data; name="file"; filename="'+quoted+b'"\r\nContent-Type: '+(kind[0] if kind else 'application/octet-stream').encode()+b'\r\n\r\n'+data)
    return b''.join(b'--'+edge+b'\r\n'+p+b'\r\n' for p in out)+b'--'+edge+b'--\r\n',{'Content-Type':'multipart/form-data; boundary='+edge.decode()}

def post(cl,ep,want,message,files,key=None,**at):
    raw,h=form(message,files); return cl.call(ep,want,raw=raw,headers=h,key=key,**at)

def register(journey):
    @journey('Coordinate')
    def attachments_round_trip(s):
        a=s.client(); d=a.new('# Tides\n\nHarbour time.')['id']; proj=project(a,[d])['id']; p,k,h=as_agent(s)
        kinds={'chart.png':'image/png','photo.jpg':'image/jpeg','wave.gif':'image/gif','tide.webp':'image/webp','tide.avif':'image/avif','screen.mp4':'video/mp4','screen.mov':'video/quicktime','screen.webm':'video/webm',
               'voice.mp3':'audio/mpeg','voice.m4a':'audio/mp4','voice.mp4':'audio/mp4','voice.aac':'audio/aac','voice.wav':'audio/wav','voice.ogg':'audio/ogg','voice.flac':'audio/flac','voice.webm':'audio/webm'}
        for at,make,answer,get,read in (({'doc':d},'threads.create','threads.reply','attachments.get','threads.get'),({'project':proj},'projects.threads.create','projects.threads.reply','projects.attachments.get','projects.threads.get')):
            names=list(kinds)
            t=post(a,make,201,{'body':'Look at this.'},[(n,media(n)) for n in names[:8]],**at).json
            r=post(h,answer,201,{'body':'And this.','after':t['comments'][0]['id']},[(n,media(n),'text/html') for n in names[8:]],thread=t['id'],**at).json
            for got,part in ((t['comments'][0],names[:8]),(r,names[8:])):
                assert [(x['type'],x['size'],x['sha256']) for x in got['attachments']]==[(kinds[n],len(media(n)),hashlib.sha256(media(n)).hexdigest()) for n in part],got
                for n,x in zip(part,got['attachments']):
                    assert x['name'].rsplit('.',1)[0]==n.rsplit('.',1)[0] and set(x)=={'id','name','type','size','sha256'}
                    for cl in (a,h):
                        g=cl.call(get,200,attachment=x['id'],**at); assert g.body==media(n) and g.headers['content-type']==kinds[n],(n,g.headers)
                        assert g.headers['x-content-type-options']=='nosniff' and 'no-store' in g.headers['cache-control'] and g.headers['cross-origin-resource-policy']=='same-origin'
                        csp=g.headers['content-security-policy']; assert 'sandbox' in csp and "default-src 'none'" in csp and 'script' not in csp
                        assert g.headers['content-disposition'].startswith('inline') and g.headers['accept-ranges']=='bytes'
            v=next(x for x in t['comments'][0]['attachments'] if x['type']=='video/mp4')
            g=a.call(get,206,attachment=v['id'],headers={'Range':'bytes=0-1'},**at); assert g.body==CLIP[:2] and g.headers['content-range']==f'bytes 0-1/{len(CLIP)}'
            g=a.call(get,206,attachment=v['id'],headers={'Range':'bytes=-100'},**at); assert g.body==CLIP[-100:]
            u=EP[get]['path'].format(attachment=v['id'],**at); assert s.raw('GET',u,None,{**a.headers(),'Range':'bytes=99999999-'}).status==416
            g=a.call(get,200,attachment=v['id'],query={'download':1},**at); assert g.headers['content-disposition'].startswith('attachment') and 'screen.mp4' in g.headers['content-disposition']
            # They stay where the words are, in order, after a restart.
            s.restart(hard=True); now=a.call(read,thread=t['id'],**at).json['thread']['comments']
            assert [c.get('attachments') for c in now]==[t['comments'][0]['attachments'],r['attachments']]
            # Words are optional, and a message without files looks exactly as it did.
            w=post(a,answer,201,{'body':''},[('chart.png',CHART)],thread=t['id'],**at).json; assert w['body']=='' and len(w['attachments'])==1
            plain=a.call(answer,201,{'body':'Just words.'},thread=t['id'],**at).json; assert 'attachments' not in plain
            assert 'attachments' not in post(a,answer,201,{'body':'A form without files.'},[],thread=t['id'],**at).json
            for body in ({'body':''},{'body':' '}): a.call(answer,400,body,thread=t['id'],**at); post(a,answer,400,body,[],thread=t['id'],**at)
        # On a passage, and as the first answer to a proposal.
        q=post(a,'threads.create',201,{'body':'This harbour.','quote':'Harbour time.','base_version':1},[('p.png',CHART)],doc=d).json; assert q['anchor']['quote']=='Harbour time.' and q['comments'][0]['attachments'][0]['name']=='p.png'
        a.call('reviews.create',201,{'base_version':1,'summary':'','proposals':[{'summary':'Shorter','edits':[{'quote':'Harbour time.','replace':'Harbour.'}]}]},doc=d); pr=a.feedback(d)['proposals'][0]['id']
        x=post(h,'threads.reply',201,{'body':'','after':pr},[('v.m4a',VOICE)],doc=d,thread=pr).json['attachments'][0]
        talk=next(t for t in a.feedback(d)['threads'] if t['id']==pr); assert talk['comments'][0]['attachments']==[x]

    @journey('Coordinate')
    def attachments_are_all_or_nothing(s):
        a=s.client(); d=a.new('Tides')['id']; proj=project(a,[d])['id']; _,k,h=as_agent(s); m=mcp(s,'/mcp',k['token'])
        t=a.call('projects.threads.create',201,{'body':'@research start'},project=proj).json; ref=t['id']; root=t['comments'][0]['id']
        cur=h.call('inbox').json['cursor']; at=dict(project=proj,thread=ref)
        size=lambda: (len(a.call('projects.threads',project=proj).json['threads']),len(a.call('projects.threads.get',**at).json['thread']['comments']),len(a.feedback(d)['threads']))
        assert size()==(1,1,0); ok=('ok.png',CHART)
        svg=b'<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>'; page=b'<!doctype html><script>alert(1)</script>'
        bad=[('x.svg',svg,'image/svg+xml'),('x.png',svg,'image/png'),('x.png',page,'image/png'),('x.mp4',page,'video/mp4'),('phone.heic',media('phone.heic')),('screen.mkv',media('screen.mkv')),('x.pdf',b'%PDF-1.7\n','application/pdf'),
             ('x.js',b'export default 1','text/javascript'),('x.png',CHART[:8]+page),('x.gif',b'GIF89a'+page[:3]),('x.jpg',b'\xff\xd8\xff'+page),('x.mp4',CLIP[:32]+page),('x.webm',media('screen.webm')[:40]+page),('x.mp3',b'ID3'+page),('x.ogg',b'OggS'+page),('x.webp',b'RIFF\0\0\0\0WEBP'+page),('x.zip',b'PK\x03\x04'+page)]
        for i,f in enumerate(bad):
            r=post(h,'projects.threads.reply',415,{'body':'x'},[ok,f],key='bad%d'%i,**at); assert r.code=='unsupported_media' and f[0] in r.json['error']['message'],r.text
        post(a,'projects.threads.create',415,{'body':'x'},[ok,bad[0]],project=proj); post(a,'threads.create',415,{'body':'x'},[ok,bad[0]],doc=d)
        post(h,'projects.threads.reply',400,{'body':'x'},[ok,('empty.png',b'')],**at)
        post(h,'projects.threads.reply',400,{'body':'x'},[ok]*11,**at)
        post(h,'projects.threads.reply',400,{'body':'x','quote':'y'},[ok],**at); post(h,'projects.threads.reply',400,None,[ok],**at); post(h,'projects.threads.reply',400,['x'],[ok],**at)
        raw,hd=form({'body':'x'},[ok]); more=raw.split(b'\r\n')[0]+b'\r\nContent-Disposition: form-data; name="note"\r\n\r\nx\r\n'
        h.call('projects.threads.reply',400,raw=more+raw,headers=hd,**at)
        h.call('projects.threads.reply',400,raw=raw[:-900],headers=hd,**at)
        # A connection lost half way leaves nothing.
        c=http.client.HTTPConnection('127.0.0.1',s.port,timeout=10); c.putrequest('POST',f'/api/v1/projects/{proj}/threads/{ref}/replies')
        for x,y in {**h.headers(),**hd,'Content-Length':str(len(raw))}.items(): c.putheader(x,y)
        c.endheaders(); c.send(raw[:len(raw)//2]); c.close(); time.sleep(.3)
        # Too large, one file or together.
        big=media('voice.wav'); wav=lambda n: big+bytes(n-len(big))
        r=post(h,'projects.threads.reply',413,{'body':'x'},[('big.wav',wav((64<<20)+1))],**at); assert r.code=='too_large'
        r=post(h,'projects.threads.reply',413,{'body':'x'},[('a.wav',wav(52<<20)),('b.wav',wav(52<<20))],**at); assert r.code=='too_large'
        # An answer to an older message is refused with its files.
        a.call('projects.threads.reply',201,{'body':'newer'},**at); r=post(h,'projects.threads.reply',409,{'body':'x','after':root},[ok],**at); assert r.code=='newer_message'
        post(h,'projects.threads.reply',404,{'body':'x'},[ok],project=proj,thread='nosuchthread0000')
        assert size()==(1,2,0) and [e['summary'] for e in h.call('changes',query={'after':cur}).json['events']]==['newer']
        # Repeats are one message. Anything different under the same key is refused.
        last=a.call('projects.threads.get',**at).json['latest']; say={'body':'Here.','after':last}; two=[ok,('voice.m4a',VOICE)]
        one=post(h,'projects.threads.reply',201,say,two,key='k',**at).json; again=post(h,'projects.threads.reply',200,say,two,key='k',**at).json
        assert again['replayed'] is True and again['id']==one['id'] and again['attachments']==one['attachments']
        for b,f in ((say,[ok]),(say,two[::-1]),(say,[('other.png',CHART),two[1]]),(say,[('ok.png',media('photo.jpg')),two[1]]),({**say,'body':'There.'},two)):
            assert post(h,'projects.threads.reply',409,b,f,key='k',**at).code=='idempotency_mismatch'
        assert h.call('projects.threads.reply',409,say,key='k',**at).code=='idempotency_mismatch'
        for ep,w in (('threads.create',{'doc':d}),('projects.threads.create',{'project':proj})):
            x=post(h,ep,201,{'body':'New'},[ok],key='n',**w).json; y=post(h,ep,200,{'body':'New'},[ok],key='n',**w).json; assert x['id']==y['id'] and x['comments']==y['comments']; post(h,ep,409,{'body':'New'},[two[1]],key='n',**w)
        with ThreadPoolExecutor(max_workers=4) as pool: got=list(pool.map(lambda _: post(h,'projects.threads.reply',None,{'body':'Once'},[ok],key='race',**at),range(4)))
        assert len({g.json['id'] for g in got})==1 and size()==(2,4,1)
        # The oldest kind of request still replays as itself.
        r=[h.call('projects.threads.reply',w,{'body':'Words'},key='w',**at).json['id'] for w in (201,200)]; assert r[0]==r[1]

    @journey('Coordinate')
    def attachment_names_are_safe(s):
        a=s.client(); d=a.new('Tides')['id']; t=a.call('threads.create',201,{'body':'x'},doc=d).json['id']
        for given,want in (('../../etc/passwd.png','passwd.png'),('C:\\Users\\me\\shot.png','shot.png'),('evil.html','evil.html.png'),('photo\u202egnp.exe','photognp.exe.png'),('a\tb\u0007.png','ab.png'),('.png',None),('',None),('Tide 🌊 "low".PNG','Tide 🌊 "low".PNG'),('x'*400+'.png',None),('noext','noext.png'),('a.jpeg','a.jpeg.png')):
            m=mcp(s,'/s/'+a.link(d)[1]+'/mcp')
            failed,said=m('reply',thread_id=t,body='',attachments=[{'name':given,'content_base64':b64(CHART)}]); assert not failed,said
            x=a.feedback(d)['threads'][0]['comments'][-1]['attachments'][0]; n=x['name']; assert n==want or want is None and n.lower().endswith('.png') and 4<len(n)<=120,(given,n)
            g=a.call('attachments.get',doc=d,attachment=x['id'],query={'download':1}); cd=g.headers['content-disposition']; assert cd.startswith('attachment') and '\n' not in cd and 'filename' in cd
        # A browser sends the same name in its own way.
        x=post(a,'threads.reply',201,{'body':''},[('Tide \u202e 🌊.png',CHART)],doc=d,thread=t).json['attachments'][0]['name']; assert x=='Tide  🌊.png' or x=='Tide 🌊.png',x

    @journey('Coordinate')
    def attachments_stay_with_the_discussion(s):
        a=s.client(); col=a.call('collections.create',201,{'name':'Team'}).json['id']; d=a.new('# In\n\nSHARED',collection_id=col)['id']; out=a.new('Out')['id']; d2=a.new('Two',collection_id=col)['id']
        proj=project(a,[d])['id']; bare=project(a,[],name='Bare')['id']
        _,k,h=as_agent(s,collection=col); _,kv,v=as_agent(s,'reader','view'); _,kf,far=as_agent(s,'far',collection=a.call('collections.create',201,{'name':'Else'}).json['id'])
        (l,tok),(_,look)=a.link(d),a.link(d,'view'); guest,seer=s.client(tok,'Ada'),s.client(look,'Bo'); secret='SECRETNAME.png'
        put=lambda ep,**at: post(a,ep,201,{'body':'@research @far SECRETWORDS'},[(secret,CHART),('SECRETCLIP.mp4',CLIP)],**at).json
        tp=put('projects.threads.create',project=proj); td=put('threads.create',doc=d); lone=put('projects.threads.create',project=bare); to=put('threads.create',doc=out)
        first=lambda t: t['comments'][0]['attachments'][0]['id']; ap,ad,al,ao=map(first,(tp,td,lone,to))
        pa,da='projects.attachments.get','attachments.get'
        assert h.call(pa,200,project=proj,attachment=ap).body==CHART==h.call(da,200,doc=d,attachment=ad).body==guest.call(da,200,doc=d,attachment=ad).body
        # Its own address and no other, even for the author.
        for cl in (a,h):
            for ref in (ap,al,ao,'nosuchattachment'): cl.call(da,404,doc=d,attachment=ref)
            for ref in (ad,al,ao,'nosuchattachment'): cl.call(pa,404,project=proj,attachment=ref)
            for w in (proj,'project:'+proj): cl.call(da,404,doc=w,attachment=ap)
        a.call(da,404,doc=d2,attachment=ad); h.call(pa,404,project=bare,attachment=al); h.call(da,404,doc=out,attachment=ao)
        for cl in (v,seer): cl.call(da,403,doc=d,attachment=ad); cl.call(da,403,doc=d,attachment='nosuchattachment'); post(cl,'threads.create',403,{'body':'x'},[('a.png',CHART)],doc=d); post(cl,'threads.reply',403,{'body':'x'},[('a.png',CHART)],doc=d,thread=td['id'])
        for cl in (guest,v): cl.call(pa,403,project=proj,attachment=ap); post(cl,'projects.threads.create',403,{'body':'x'},[('a.png',CHART)],project=proj)
        far.call(pa,404,project=proj,attachment=ap); far.call(da,404,doc=d,attachment=ad); post(far,'projects.threads.reply',404,{'body':'x'},[('a.png',CHART)],project=proj,thread=tp['id'])
        nobody=s.client(None); nobody.call(da,401,doc=d,attachment=ad); post(nobody,'threads.create',401,{'body':'x'},[('a.png',CHART)],doc=d)
        # Refused before the files are read: the answer comes while the body is still on its way.
        c=http.client.HTTPConnection('127.0.0.1',s.port,timeout=4); c.putrequest('POST',f'/api/v1/projects/{proj}/threads')
        for x,y in {**far.headers(),**form({},[])[1],'Content-Length':str(90<<20)}.items(): c.putheader(x,y)
        c.endheaders(); assert c.getresponse().status==404; c.close()
        # Events and lists say that something came, never what.
        m=mcp(s,'/mcp',k['token']); args={'name':'inbox.updated','arguments':{}}; c0=check_rpc(m.rpc('events/poll',{**args,'cursor':None}),'poll')['cursor']; cur=h.call('inbox').json['cursor']
        h.call('projects.threads.reply',201,{'body':'I am here.'},project=proj,thread=tp['id']); cur=h.call('inbox').json['cursor']
        said=[]
        for files,want in (([(secret,CHART)],'Attached 1 picture'),([(secret,CHART)]*2,'Attached 2 pictures'),([('SECRETCLIP.mp4',CLIP)],'Attached 1 video'),([('SECRETVOICE.m4a',VOICE)],'Attached 1 recording'),([(secret,CHART),('SECRETVOICE.m4a',VOICE)],'Attached 2 files')):
            post(a,'projects.threads.reply',201,{'body':''},files,project=proj,thread=tp['id']); said.append(want)
        ev=h.call('changes',query={'after':cur}).json['events']; assert [e['summary'] for e in ev]==said and 'attachments' not in json.dumps(ev),ev
        poll=check_rpc(m.rpc('events/poll',{**args,'cursor':c0}),'poll'); flat=json.dumps(poll); assert poll['events'] and 'SECRET' not in flat and 'ttach' not in flat and all(set(e['data'])<={'project_id','document_id','ref','kind','session_id'} for e in poll['events'])
        # Nothing that leaves the app carries one.
        ids=[x['id'].encode() for t in (tp,td) for x in t['comments'][0]['attachments']]
        for fmt in ('site','markdown'):
            z=zipfile.ZipFile(io.BytesIO(a.call('export',doc=d,query={'format':fmt}).body)); flat=b'\n'.join(n.encode()+z.read(n) for n in z.namelist()); assert b'SECRET' not in flat and CHART[:60] not in flat and not any(i in flat for i in ids)
        for cl in (v,seer): assert 'SECRET' not in cl.call('docs.get',doc=d).text+cl.call('history',doc=d).text and cl.call('files.get',404,doc=d,path=secret)
        a.call('files.get',404,doc=d,path=secret); assert a.doc(d)['files']==[]
        slug=a.call('page.put',200,{'audience':'anyone'},doc=d).json['slug']
        base=urllib.parse.urlparse(page(s,slug)['render_url']).path; html=s.raw('GET',base).text; shell=s.raw('GET','/p/'+slug).text; assert 'SHARED' in html
        for x in (html,shell): assert 'SECRET' not in x and not any(i.decode() in x for i in ids)
        for i in ids:
            for root in ('/p/'+slug+'/',base.rstrip('/')+'/'):
                for path in ('attachments/'+i.decode(),secret): assert s.raw('GET',root+path).status==404,root
        # Access ends with the discussion's.
        mine=lambda want: (h.call(pa,want,project=proj,attachment=ap),post(h,'projects.threads.reply',want if want!=200 else 201,{'body':'x'},[('a.png',CHART)],project=proj,thread=tp['id']))
        def widen(docs,rev): a.call('projects.update',200,{'name':'Tides','brief':'Explain the tides.','requirements':'Cite sources.','documents':docs,'expected_revision':rev},project=proj)
        widen([d,out],1); mine(404); widen([d],2); mine(200)
        a.call('docs.patch',body={'collection_id':None},doc=d); mine(404); h.call(da,404,doc=d,attachment=ad); a.call('docs.patch',body={'collection_id':col},doc=d)
        a.call('docs.trash',200,doc=d); h.call(da,404,doc=d,attachment=ad); a.call('docs.recover',200,doc=d); assert h.call(da,200,doc=d,attachment=ad).body==CHART
        a.call('links.revoke',link=l['id'],doc=d); guest.call(da,401,doc=d,attachment=ad); post(guest,'threads.create',401,{'body':'x'},[('a.png',CHART)],doc=d)
        a.call('tokens.revoke',token=k['id']); h.call(pa,401,project=proj,attachment=ap); post(h,'projects.threads.reply',401,{'body':'x'},[('a.png',CHART)],project=proj,thread=tp['id'])

    @journey('Coordinate')
    def a_forged_form_posts_nothing(s):
        """The author's own cookie, sent by another site as a plain form. No script or preflight is needed for that."""
        a=s.client(); d=a.new('Tides')['id']; proj=project(a,[d])['id']
        way=urllib.parse.urlparse(s.cli('login-link').stdout.strip()).path; cookie=s.raw('POST',way,b'',{'Origin':s.url}).headers['set-cookie'].split(';')[0]; raw,h=form({'body':'forged'},[('a.png',CHART)])
        for path in (f'/api/v1/docs/{d}/threads',f'/api/v1/projects/{proj}/threads'):
            for more in ({'Origin':'https://evil.example'},{'Origin':'null'},{'Sec-Fetch-Site':'cross-site'},{'Origin':'https://evil.example','Sec-Fetch-Site':'cross-site'}):
                assert s.raw('POST',path,raw,{**h,'Cookie':cookie,**more}).status in (401,403),more
            assert s.raw('POST',path,raw,{**h,'Cookie':cookie,'Origin':s.url,'Sec-Fetch-Site':'same-origin'}).status==201
        assert len(a.feedback(d)['threads'])==1==len(a.call('projects.threads',project=proj).json['threads'])

    @journey('Coordinate')
    def attachments_for_agents(s):
        a=s.client(); d=a.new('Tides')['id']; other=a.new('Other')['id']; proj=project(a,[d])['id']; _,k,h=as_agent(s); m=mcp(s,'/mcp',k['token']); g=mcp(s,'/s/'+a.link(d)[1]+'/mcp'); _,kv,_=as_agent(s,'reader','view'); view=mcp(s,'/mcp',kv['token'])
        tools={t['name']:t for t in m.rpc('tools/list',{})['result']['tools']}
        for n in ('comment','reply'): sc=tools[n]['inputSchema']; assert 'attachments' in sc['properties'] and 'attachments' not in sc.get('required',[])
        assert tools['read_attachment']['annotations']['readOnlyHint'] is True and tools['read_attachment']['inputSchema']['required']==['attachment_id']
        send=lambda *n: [{'name':x,'content_base64':b64(media(x))} for x in n]
        assert not m('comment',project_id=proj,body='Look.',attachments=send('chart.png'))[0] and not g('comment',document_id=d,body='',attachments=send('voice.mp3'))[0]
        t=a.call('projects.threads',project=proj).json['threads'][0]; td=a.feedback(d)['threads'][0]; assert t['comments'][0]['author']['handle']=='research'
        for _ in range(2): assert not m('reply',thread_id=t['id'],body='',attachments=send('screen.mp4','voice.wav'))[0]
        x=checked(m,'get_thread',thread_id=t['id'])['thread']['comments']; assert [[y['type'] for y in c['attachments']] for c in x]==[['image/png'],['video/mp4','audio/wav']],x
        failed,said=m('list_feedback',project_id=proj); assert not failed and x[0]['attachments'][0]['id'] in said
        def look(cl,**args):
            r=cl.rpc('tools/call',{'name':'read_attachment','arguments':args})['result']; c=r['content']
            if r.get('isError'): return c[0]['text'].split(':')[0]
            validate(json.loads(c[0]['text']),CONTRACT['definitions']['Attachment']); assert len(c)==2; return c[1]
        pic,(clip,wav),snd=x[0]['attachments'][0],x[1]['attachments'],td['comments'][0]['attachments'][0]
        for at in ({},{'project_id':proj},{'document_id':''}): c=look(m,attachment_id=pic['id'],**at); assert c['type']=='image' and c['mimeType']=='image/png' and base64.b64decode(c['data'])==CHART
        c=look(m,attachment_id=wav['id']); assert c['type']=='audio' and c['mimeType']=='audio/wav' and base64.b64decode(c['data'])==media('voice.wav')
        c=look(m,attachment_id=clip['id']); assert c['type']=='resource' and c['resource']['mimeType']=='video/mp4' and base64.b64decode(c['resource']['blob'])==CLIP
        assert look(g,attachment_id=snd['id'])['type']=='audio' and look(m,attachment_id=snd['id'],document_id=d)['type']=='audio'
        r=modern(s,k['token'],'tools/call',name='read_attachment',arguments={'attachment_id':pic['id']})['result']; assert r['content'][1]['type']=='image'
        for cl,at in ((m,{'document_id':d}),(m,{'document_id':other}),(g,{}),(g,{'project_id':proj})): assert look(cl,attachment_id=pic['id'],**at) in ('not_found','forbidden')
        assert look(g,attachment_id=pic['id'])==look(g,attachment_id='nosuchattachment')=='not_found'==look(m,attachment_id='nosuchattachment'); assert look(view,attachment_id=pic['id'])=='forbidden'==look(view,attachment_id='nosuchattachment')
        assert look(m,attachment_id=pic['id'],document_id=d,project_id=proj)=='bad_request'
        # The same refusals, and nothing is left behind.
        n=len(x)
        for att,code in (([{'name':'x.svg','content_base64':b64(b'<svg/>')}],'unsupported_media'),([{'name':'x.png','content_base64':'not base64!'}],'bad_request'),([{'name':'x.png','content_base64':''}],'bad_request'),(send(*['chart.png']*11),'bad_request')):
            failed,said=m('reply',thread_id=t['id'],body='x',attachments=att); assert failed and said.startswith(code),said
        failed,said=m('reply',thread_id=t['id'],body='x',after=x[0]['id'],attachments=send('chart.png')); assert failed and said.startswith('newer_message')
        assert len(a.call('projects.threads.get',project=proj,thread=t['id']).json['thread']['comments'])==n
        big=post(a,'projects.threads.reply',201,{'body':'long'},[('long.wav',media('voice.wav')+bytes(9<<20))],project=proj,thread=t['id']).json['attachments'][0]; assert look(m,attachment_id=big['id'])=='too_large'
        a.call('tokens.revoke',token=k['id'])
        try: assert look(m,attachment_id=pic['id'])=='unauthorized'
        except AssertionError as e: assert '401' in str(e),e

    @journey('Coordinate')
    def attachments_are_kept_and_counted(s):
        a=s.client(); d=a.new('Tides')['id']; proj=project(a,[d])['id']; bare=project(a,[],name='Bare')['id']
        t=post(a,'projects.threads.create',201,{'body':'One'},[('Low "tide".png',CHART),('Low "tide".png',CHART)],project=proj).json; q=post(a,'threads.create',201,{'body':''},[('screen.mp4',CLIP)],doc=d).json; post(a,'projects.threads.create',201,{'body':'x'},[('SECRETBARE.gif',media('wave.gif'))],project=bare)
        z=zipfile.ZipFile(io.BytesIO(a.call('projects.export',project=proj).body)); man=json.loads(z.read('manifest.json'))['sha256']; names=z.namelist(); assert len(names)==len(set(names))
        talk=json.loads(z.read('discussions.json')); assert talk['threads'][0]['comments'][0]['attachments']==t['comments'][0]['attachments']
        held=[n for n in names if 'attachments/' in n]; assert len(held)==3,held
        for root,c in (('',t),(f'documents/{d}/',q)):
            for x in c['comments'][0]['attachments']: n=next(n for n in held if n.startswith(f'{root}attachments/{x["id"]}/')); assert hashlib.sha256(z.read(n)).hexdigest()==x['sha256']==man[n]
        assert not any(b'SECRETBARE' in n.encode()+z.read(n) for n in names)
        # The backup holds them, and one that lost a file is refused.
        whole=a.call('archive').body; f=os.path.join(s.data,'all.zip'); open(f,'wb').write(whole); n=SUT(); r=n.cli('restore',f); assert r.returncode==0,r.stderr; n.start()
        try:
            b=n.client(); assert b.call('projects.threads',project=proj).json==a.call('projects.threads',project=proj).json and b.feedback(d)['threads']==a.feedback(d)['threads']
            assert b.call('attachments.get',doc=d,attachment=q['comments'][0]['attachments'][0]['id']).body==CLIP
        finally: n.stop()
        src=zipfile.ZipFile(io.BytesIO(whole)); lost=os.path.join(s.data,'lost.zip'); dropped=0
        with zipfile.ZipFile(lost,'w') as w:
            for x in src.namelist():
                b=src.read(x)
                if b==CLIP: dropped+=1; continue
                w.writestr(x,b)
        assert dropped==1; n=SUT(); r=n.cli('restore',lost); assert r.returncode!=0,'restored an archive that lost an attachment'
        # One made before attachments existed restores, and takes them from then on.
        q=SUT().start(); e=q.client().new('Before')['id']; q.client().call('threads.create',201,{'body':'Old words'},doc=e); src=zipfile.ZipFile(io.BytesIO(q.client().call('archive').body)); q.stop()
        prior=os.path.join(s.data,'prior.zip')
        with zipfile.ZipFile(prior,'w') as w:
            for x in src.namelist():
                if 'attachments' not in x: w.writestr(x,src.read(x))
        assert len(zipfile.ZipFile(prior).namelist())==len(src.namelist())-1
        for old in (prior,os.path.join(os.path.dirname(MEDIA),'before-projects.zip')):
            n=SUT(); r=n.cli('restore',old); assert r.returncode==0,(old,r.stderr); n.start()
            try:
                b=n.client()
                if old==prior: assert b.feedback(e)['threads'][0]['comments'][0]['body']=='Old words'
                k=b.new('After')['id']; assert post(b,'threads.create',201,{'body':''},[('a.png',CHART)],doc=k).json['comments'][0]['attachments']
            finally: n.stop()
        # Guests share an allowance on one document. It does not touch the author's.
        g1,g2=s.client(a.link(d)[1],'Ada'),s.client(a.link(d)[1],'Bo'); e=a.new('Else')['id']; g3=s.client(a.link(e)[1],'Cy')
        wav=media('voice.wav')+bytes((60<<20)-len(media('voice.wav')))
        for cl in (g1,g2,g1,g2): post(cl,'threads.create',201,{'body':''},[('a.wav',wav)],doc=d)
        for cl in (g1,g2): assert post(cl,'threads.create',413,{'body':''},[('a.wav',wav)],doc=d).code=='too_large'
        cl=g1; cl.call('threads.create',201,{'body':'Words still fit.'},doc=d); post(a,'threads.create',201,{'body':''},[('a.wav',wav)],doc=d); post(g3,'threads.create',201,{'body':''},[('a.wav',wav)],doc=e)
