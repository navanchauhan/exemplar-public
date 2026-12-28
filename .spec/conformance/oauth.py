"""OAuth over real HTTP, with the same Pocket ID twin as browser sign-in."""
from coordination import *
import base64, hashlib, secrets, urllib.request, http.cookiejar, html.parser

class Inputs(html.parser.HTMLParser):
    def __init__(self):
        super().__init__();self.fields={}
    def handle_starttag(self,tag,attrs):
        if tag=='input':
            a=dict(attrs);self.fields[a.get('name')]=a.get('value')

def public(s):return s.client('')
def form(c,name,want,data,**headers):
    return c.call(name,want,raw=urllib.parse.urlencode(data).encode(),headers={'Content-Type':'application/x-www-form-urlencoded',**headers})
def register(journey):
    @journey('Coordinate')
    def oauth_mcp_discovery_and_pkce(s):
        u=public(s)
        challenge=s.raw('POST','/mcp',b'{}')
        assert challenge.status==401 and s.url+'/.well-known/oauth-protected-resource/mcp' in challenge.headers.get('www-authenticate','')
        r=u.call('oauth.resource',200).json
        assert r==u.call('oauth.root',200).json and r['resource']==s.url+'/mcp' and r['authorization_servers']==[s.url]
        meta=u.call('oauth.discovery',200).json
        assert meta['issuer']==s.url and meta['code_challenge_methods_supported']==['S256'] and meta['authorization_response_iss_parameter_supported']
        for k in ('registration','token','authorization','revocation'):
            assert meta[k+'_endpoint'].startswith(s.url+'/oauth/')
        for uri in ('http://public.example/cb','javascript:foo','https://x.test/#secret','https://user@evil.test','https://*.test/callback','https://x.example\\@evil.test/'):
            u.call('oauth.register',400,{'redirect_uris':[uri]})
        redirect='http://127.0.0.1:57891/callback'
        client=u.call('oauth.register',201,{'client_name':'Claude Code','redirect_uris':[redirect],'token_endpoint_auth_method':'none'}).json
        assert 'client_secret' not in client
        req=dict(client_id=client['client_id'],response_type='code',resource=s.url+'/mcp',redirect_uri=redirect,code_challenge_method='S256',code_challenge=secrets.token_urlsafe(32))
        for bad in (dict(resource='https://bad.example/mcp'),dict(code_challenge_method='plain'),dict(redirect_uri=redirect+'/'),dict(response_type='token'),dict(client_id='no'),dict(scope='owner'),dict(code_challenge='')):
            x=u.call('oauth.authorize',400,query={**req,**bad});assert not x.headers.get('location')
        assert u.call('oauth.authorize',302,query=req).headers['location'].startswith('/auth/login?')
        form(u,'oauth.consent',403,dict(consent='guess',decision='allow'),Origin=s.url)
        form(u,'oauth.token',400,dict(grant_type='password',resource=s.url+'/mcp',client_id=client['client_id']))
    @journey('Coordinate')
    def oauth_author_consent_rotation_and_revocation(_):
        proc=twin('oidc_twin.py',9311,0)
        s=SUT({'EXEMPLAR_OIDC_ISSUER':'http://127.0.0.1:9311','EXEMPLAR_OIDC_CLIENT_ID':'exemplar','EXEMPLAR_OIDC_CLIENT_SECRET':'x'*20,'EXEMPLAR_OWNER_EMAIL':'author@example.test'})
        try:
            s.start();a=s.client();u=public(s)
            profile,key,h=as_agent(s)
            col=a.call('collections.create',201,{'name':'Shared'}).json['id']
            inside=a.new('Shared text',collection_id=col)['id'];outside=a.new('Private')['id']
            dest='https://chatgpt.com/connector_platform_oauth_redirect'
            def reg(method):
                return u.call('oauth.register',201,{'client_name':'<script>alert(1)</script>','redirect_uris':[dest],'token_endpoint_auth_method':method,'grant_types':['authorization_code','refresh_token']}).json
            c=reg('none');other=reg('client_secret_basic')
            jar=http.cookiejar.CookieJar()
            op=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
            op.open(s.url+'/auth/login').read()
            cookie='; '.join(z.name+'='+z.value for z in jar)
            verifier=secrets.token_urlsafe(48)
            challenge=base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).decode().rstrip('=')
            resource=s.url+'/mcp'
            def authorize(client,allow=True):
                params=dict(response_type='code',resource=resource,client_id=client['client_id'],redirect_uri=dest,code_challenge_method='S256',code_challenge=challenge,scope='mcp offline_access',state='sample /?&')
                page=u.call('oauth.authorize',200,query=params,headers={'Cookie':cookie})
                assert '<script>alert' not in page.text and 'chatgpt.com' in page.text and 'frame-ancestors' in page.headers.get('content-security-policy','')
                inputs=Inputs();inputs.feed(page.text)
                fields=dict(consent=inputs.fields['consent'],decision='allow' if allow else 'deny',agent_id=profile['id'],role='comment',collection_id=col)
                def decide(status,origin=s.url):return form(u,'oauth.consent',status,fields,Origin=origin,Cookie=cookie)
                decide(403,'https://bad.example')
                jump=decide(303);decide(403)
                assert jump.headers['location'].startswith(dest+'?')
                q=dict(urllib.parse.parse_qsl(urllib.parse.urlparse(jump.headers['location']).query))
                assert q['iss']==s.url and q['state']==params['state'] and not q.get('access_token')
                if not allow:assert q.get('error')=='access_denied' and 'code' not in q;return
                return dict(grant_type='authorization_code',code=q['code'],client_id=client['client_id'],redirect_uri=dest,code_verifier=verifier,resource=resource)
            def exchange(body,want=200,**headers):
                r=form(u,'oauth.token',want,body,**headers)
                assert 'no-store' in r.headers.get('cache-control','')
                return r.json
            def refresh(t):
                return dict(client_id=c['client_id'],resource=resource,grant_type='refresh_token',refresh_token=t['refresh_token'])
            def dead(t):
                assert s.raw('POST','/mcp',b'{}',{'Authorization':'Bearer '+t['access_token']}).status==401
            authorize(c,False)
            assert len(a.call('tokens.list').json['tokens'])==1
            for bad in (dict(code_verifier=secrets.token_urlsafe(48)),dict(resource=s.url),dict(redirect_uri=dest+'?x=1')):
                exchange({**authorize(c),**bad},400)
            fields=authorize(c)
            def redeem(_):
                r=s.raw('POST',EP['oauth.token']['path'],urllib.parse.urlencode(fields).encode(),{'Content-Type':'application/x-www-form-urlencoded'})
                validate(r.json,EP['oauth.token']['responses'][str(r.status)])
                assert 'no-store' in r.headers.get('cache-control','')
                return r
            with ThreadPoolExecutor(max_workers=2) as pool:
                rs=list(pool.map(redeem,range(2)))
            assert sorted(r.status for r in rs)==[200,400]
            assert next(r.json for r in rs if r.status==400)['error']=='invalid_grant'
            assert exchange(fields,400)['error']=='invalid_grant'
            t=next(r.json for r in rs if r.status==200)
            assert 0<t['expires_in']<=3600 and t['token_type'].lower()=='bearer'
            m=mcp(s,'/mcp',t['access_token'],'ChatGPT')
            assert checked(m,'get_profile')['id']==profile['id'] and checked(m,'whoami')['role']=='comment'
            assert not m('read_document',document_id=inside)[0] and m('read_document',document_id=outside)[0]
            s.client(t['access_token']).call('identity',401)
            s.restart(hard=True)
            exchange({**refresh(t),'scope':'owner'},400)
            new=exchange(refresh(t));assert new['refresh_token']!=t['refresh_token'];dead(t)
            assert checked(mcp(s,'/mcp',new['access_token']),'whoami')['id']==profile['id']
            exchange(refresh(t),400);dead(new);exchange(refresh(new),400)
            t=exchange(authorize(c))
            form(u,'oauth.revoke',200,dict(token=t['refresh_token'],client_id=c['client_id']))
            dead(t);exchange(refresh(t),400)
            private=authorize(other);private.pop('client_id')
            basic=base64.b64encode((other['client_id']+':'+other['client_secret']).encode()).decode()
            exchange(private,401,Authorization='Basic '+base64.b64encode((other['client_id']+':wrong').encode()).decode())
            private_grant=exchange(private,Authorization='Basic '+basic)
            assert checked(mcp(s,'/mcp',private_grant['access_token']),'whoami')['id']==profile['id']
            for row in a.call('tokens.list').json['tokens']:
                if row['id']!=key['id']:a.call('tokens.revoke',token=row['id'])
            dead(private_grant);assert h.call('identity').json['id']==profile['id']
            t=exchange(authorize(c));a.call('agents.disable',agent=profile['id']);dead(t);exchange(refresh(t),400)
        finally:
            s.stop();proc.terminate();proc.wait(timeout=5)
