"""Live views: a figure the author allowed reads one collection's work, in a frame with no way out. HTTP only; live.mjs is the browser half."""
from filing import *

LOCK=('allow-same-origin','allow-popups','allow-forms','allow-downloads','allow-modals','allow-top-navigation','allow-top-navigation-by-user-activation')
def policy(r): return {p.split()[0]:p.split()[1:] for p in r.headers['content-security-policy'].split(';') if p.strip()}

ME={'Sec-CH-UA':'"Google Chrome";v="159", "Chromium";v="159", "Not_A Brand";v="24"','Sec-CH-UA-Mobile':'?0','Sec-CH-UA-Platform':'"macOS"'}
GOOD={k:'blocked' for k in ('out','turn','worker','rtc')}
def begin(a,d,me=ME): return a.call('live.check',200,{},doc=d,headers=me).json
def probe(a,c,path,body=None): u=c['url'].removeprefix(a.sut.url)+path; return a.sut.raw('GET' if body is None else 'POST',u,None if body is None else json.dumps(body).encode(),{'Content-Type':'text/plain'})
def passed(a,d,me=ME):
    c=begin(a,d,me); assert probe(a,c,'in/ok').status==200; assert probe(a,c,'in/done',GOOD).status<300; return c['id']

def register(journey):
    @journey('Access')
    def live_views_need_the_author(s):
        a=s.client(); c=col(a,'Team')['id']; other=col(a,'Other')['id']; loose=a.new('Loose')['id']
        d=a.new('# Board\n\n![Board](fig/board.js)',collection_id=c)['id']; code=lambda v:a.call('files.batch',200,{'files':[{'path':'fig/board.js','content':'import {k} from "./k.js"; export default r=>{r.textContent=k+%d}'%v},{'path':'fig/k.js','content':'export const k=1'}]},doc=d)
        code(1); a.call('projects.create',201,{'collection_id':c,'brief':'SECRETBRIEF','requirements':'','documents':[d]}); order(a,d,assignee='owner',base_version=2,goal='SECRETGOAL')
        others=[as_agent(s,'big','edit')[2],as_agent(s,'near','edit',c)[2],as_agent(s,'rev','comment')[2],s.client(a.link(d,'edit')[1])]
        was=a.call('live.get',doc=d).json; pin=was['files_pin']; ask={'files_pin':pin,'collection_id':c}; assert was=={'state':'off','collection_id':c,'files_pin':pin} and pin
        def nobody():
            for cl in others:
                assert cl.call('live.work',403,doc=d).code=='forbidden'; cl.call('live.get',403,doc=d); cl.call('live.put',403,ask,doc=d); cl.call('live.delete',403,doc=d); cl.call('render',403,{'live':True},doc=d); cl.call('live.check',403,{},doc=d,headers=ME)
        def shut():
            assert a.call('live.work',409,doc=d).code=='not_live' and a.call('render',409,{'live':True},doc=d).code=='not_live'
        def work(want=200): return a.call('live.work',want,doc=d,query={'check':ok},headers=ME)
        nobody(); shut()
        # Only for what the author was shown.
        assert a.call('live.put',409,{**ask,'files_pin':'0'*64},doc=d).code==a.call('live.put',409,{**ask,'collection_id':other},doc=d).code=='stale_live'
        assert a.call('live.put',400,{'files_pin':a.call('live.get',doc=loose).json['files_pin'],'collection_id':c},doc=loose).code=='no_collection'; shut()
        assert a.call('live.put',200,ask,doc=d).json=={**was,'state':'on'}==a.call('live.get',doc=d).json; nobody()
        ok=passed(a,d); assert work().json==a.call('collections.work',collection=c).json and 'SECRETGOAL' in work().text
        # The frame: a holder that only our own address may fill, and a figure that may load only its own files.
        get=lambda u:s.raw('GET',u.removeprefix(s.url)); url=a.call('render',200,{'live':True,'check':ok},doc=d,headers=ME).json['url']; assert url.startswith(s.url+'/r/')
        hold=get(url+'?figure=fig/board.js'); src=html.unescape(re.search(r'<iframe[^>]* src="([^"]+)"',hold.text)[1]); src=src if src.startswith('http') else urllib.parse.urljoin(url,src); assert hold.status==200 and src.startswith(url)
        inside=get(src); js=get(url+re.search(r'(_x/fig/[^"\']+)',inside.text)[1]); assert inside.status==js.status==200
        h,i=policy(hold),policy(inside); assert h['default-src']==["'none'"] and h['frame-src']==[url]
        for r in (hold,inside,js):
            p=policy(r); assert 'allow-scripts' in p['sandbox'] and not set(LOCK)&set(p['sandbox']) and 'SECRET' not in r.text and r.headers.get('connection-allowlist')
        assert all(x.startswith(s.url+'/') or x in ('data:','blob:',"'unsafe-inline'","'unsafe-eval'") for x in i['default-src']) and i['frame-src']==i['form-action']==["'none'"] and not {'connect-src','img-src','script-src'}&set(i)
        assert get(url).status==404
        # An ordinary preview gains nothing.
        plain=a.call('render',200,{},doc=d).json['url']; assert plain!=url and 'connection-allowlist' not in get(plain+'?figure=fig/board.js').headers
        # Words may change. Files may not, nor may the shelf.
        a.write(d,'# Board\n\nMore.\n\n![Board](fig/board.js)'); assert a.call('live.get',doc=d).json['state']=='on' and get(src).status==200
        code(2); now=a.call('live.get',doc=d).json; assert now['state']=='changed' and now['files_pin']!=pin and get(src).status==get(url+'fig/k.js').status==404; shut()
        assert a.call('live.put',409,ask,doc=d).code=='stale_live'; code(1); assert a.call('live.get',doc=d).json=={**was,'state':'on'}
        a.call('docs.patch',body={'collection_id':other},doc=d); assert a.call('live.get',doc=d).json['state']=='changed' and get(src).status==404; shut(); a.call('docs.patch',body={'collection_id':c},doc=d)
        a.call('docs.trash',doc=d); assert get(src).status==404; shut(); a.call('docs.recover',doc=d); assert get(src).status==200
        # Nothing of it reaches readers, or a copy.
        assert a.call('page.put',400,{'audience':'anyone','capabilities':{'work':True}},doc=d).code=='bad_request'
        pg=a.call('page.put',200,{'audience':'anyone','capabilities':{}},doc=d).json; q=page(s,pg['slug']); assert q['capabilities']=={} and 'SECRET' not in json.dumps(q)+get(q['render_url']).text and 'connection-allowlist' not in get(q['render_url']).headers
        z=a.call('archive').body; names=zipfile.ZipFile(io.BytesIO(z)).namelist(); assert not [n for n in names if 'live' in n]
        f=os.path.join(s.data,'copy.zip'); open(f,'wb').write(z); t=SUT(); r=t.cli('restore',f); assert r.returncode==0,r.stderr; t.start()
        try: assert t.client().call('live.get',doc=d).json=={**was,'state':'off'} and t.client().call('live.work',409,doc=d).code=='not_live'
        finally: t.stop()
        s.restart(); a=s.client(); assert a.call('live.get',doc=d).json['state']=='on'
        assert a.call('live.delete',200,doc=d).json=={**was,'state':'off'} and get(src).status==404; shut()

    @journey('Access')
    def live_views_need_a_browser_that_keeps_them_in(s):
        a=s.client(); c=col(a,'Team')['id']; d,e=(a.new('# Board\n\n![Board](fig/board.js)',collection_id=c)['id'] for _ in '12'); a.call('projects.create',201,{'collection_id':c,'brief':'SECRETBRIEF','requirements':'','documents':[d]})
        for x in (d,e): a.call('live.put',200,{'files_pin':a.call('live.get',doc=x).json['files_pin'],'collection_id':c},doc=x)
        def no(check=None,me=ME,doc=d):
            r=a.call('live.work',409,doc=doc,query=check and {'check':check},headers=me); q=a.call('render',409,{'live':True,**({'check':check} if check else {})},doc=doc,headers=me)
            assert r.code==q.code=='not_isolated' and 'SECRET' not in r.text+q.text
        # Allowed, and still nothing without a check that passed.
        no(); no('nosuchcheck'); assert begin(a,d)['id']!=begin(a,d)['id']
        # Only a browser whose isolation was measured may even begin.
        brand=lambda n,v:'"Chromium";v="%s", "%s";v="%s", "Not_A Brand";v="24"'%(v,n,v)
        for me in ({},{**ME,'Sec-CH-UA':brand('Google Chrome','158')},{**ME,'Sec-CH-UA':brand('Google Chrome','160')},{**ME,'Sec-CH-UA':brand('Brave','159')},{**ME,'Sec-CH-UA':'"Chromium";v="159"'},{**ME,'Sec-CH-UA':'Google Chrome 159'},{**ME,'Sec-CH-UA-Mobile':'?1'},
          {**ME,'Sec-CH-UA-Platform':'"Android"'},{**ME,'Sec-CH-UA-Platform':'"Windows"'},{k:v for k,v in ME.items() if k!='Sec-CH-UA-Platform'},{k:v for k,v in ME.items() if k!='Sec-CH-UA-Mobile'},{'User-Agent':'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/159.0.0.0 Safari/537.36'}):
            r=a.call('live.check',409,{},doc=d,headers=me); assert r.code=='not_isolated' and 'browser' in r.json['error']['message'],me
        assert begin(a,d,{**ME,'Sec-CH-UA':brand('Microsoft Edge','159')})
        # The check page: held by the list alone, so that a browser that ignores the list is found out.
        t=begin(a,d); r=probe(a,t,''); p=policy(r); assert r.status==200 and set(p['sandbox'])=={'allow-scripts'} and "'none'" not in p.get('connect-src',[]) and 'no-store' in r.headers['cache-control']
        l=r.headers['connection-allowlist']; assert t['url']+'in/' in l and 'allow' not in l.split(')')[1]
        assert probe(a,t,'in/turn').status==302 and probe(a,t,'in/turn').headers['location'].endswith('in/turned')
        no(t['id'])
        def tried(*paths,said=GOOD):
            t=begin(a,d)
            for x in paths: probe(a,t,x)
            probe(a,t,'in/done',said); probe(a,t,'in/done',GOOD); return t['id']
        no(tried()); no(tried('in/ok','out')); no(tried('in/ok','in/turned')); no(tried('in/ok',said=[]))
        for k in GOOD: no(tried('in/ok',said={**GOOD,k:'open'})); no(tried('in/ok',said={x:v for x,v in GOOD.items() if x!=k}))
        t=begin(a,d); probe(a,t,'in/ok'); probe(a,t,'in/done',GOOD); a.call('live.work',200,doc=d,query={'check':t['id']},headers=ME); probe(a,t,'out'); no(t['id'])
        # A pass is for one sign-in, one document and one browser.
        ok=passed(a,d); a.call('live.work',200,doc=d,query={'check':ok},headers=ME); no(ok,doc=e); no(ok,{}); no(ok,{**ME,'Sec-CH-UA':brand('Google Chrome','158')}); no(ok,{**ME,'Sec-CH-UA':brand('Microsoft Edge','159')})
        way=urllib.parse.urlparse(s.cli('login-link').stdout.strip()).path; him={**ME,'Origin':s.url,'Content-Type':'application/json','Cookie':s.raw('POST',way,b'',{'Origin':s.url}).headers['set-cookie'].split(';')[0]}
        assert s.raw('GET','/api/v1/docs/%s/live'%d,None,him).status==200; r=s.raw('GET','/api/v1/docs/%s/live/work?check=%s'%(d,ok),None,him); assert r.status==409 and 'not_isolated' in r.text
        url=a.call('render',200,{'live':True,'check':ok},doc=d,headers=ME).json['url']; assert url+'*' in s.raw('GET',url.removeprefix(s.url)+'?figure=fig/x.js&inside=1').headers['connection-allowlist']
        s.restart(); a=s.client(); no(ok)
        # The author of the server chooses the list. Nothing else widens it.
        t=SUT({'EXEMPLAR_LIVE_CLIENTS':'none'}).start()
        try: b=t.client(); k=b.new('x')['id']; assert b.call('live.check',409,{},doc=k,headers=ME).code=='not_isolated'
        finally: t.stop()

def page(s,slug): return s.raw('POST','/api/v1/pages/'+slug+'/session',b'{}',{'X-Exemplar-Visitor':'v1','Content-Type':'application/json'}).json
import html, io
