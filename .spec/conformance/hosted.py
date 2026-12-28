"""Manually invoked release checks. Does not authenticate or create user data."""
import http.client
import json
import os
import re
from urllib.parse import parse_qs, urlsplit

public = os.environ['PUBLIC_URL'].rstrip('/')   # the https address people use
issuer = os.environ['ISSUER_URL'].rstrip('/')   # the identity provider it signs in with

def check(url, revision):
    dest = urlsplit(url)
    assert not (dest.path or dest.fragment or dest.query or dest.username or dest.password)
    assert re.fullmatch('[0-9a-f]{40}',revision)
    assert url == public or (dest.scheme=='http' and dest.hostname and dest.port)
    transport = http.client.HTTPSConnection if dest.scheme=='https' else http.client.HTTPConnection
    c = transport(dest.hostname, dest.port, timeout=15)
    def read(path, want=200, payload=None):
        c.request('GET' if payload is None else 'POST',path,body=payload,
                  headers={'Host':urlsplit(public).netloc, 'Content-Type':'application/json'})
        r = c.getresponse()
        assert r.status == want, (path,r.status)
        assert r.getheader('Strict-Transport-Security')
        assert r.getheader('X-Content-Type-Options') == 'nosniff'
        return r.headers, r.read()
    try:
        assert json.loads(read('/healthz')[1]) == {'ok':True,'version':revision}
        h, shell = read('/')
        assert 'text/html' in h['Content-Type'] and 'Content-Security-Policy' in h
        for path in ('/settings','/inbox','/orders','/projects'):
            assert read(path)[1] == shell
        for suffix in ('js','css'):
            asset = re.search(r'(?:href|src)="(/app/[^"]+\.'+suffix+r')"',shell.decode())[1]
            assert read(asset)[1]
        assert read('/sw.js')[1]
        print('PASS revision, shell, offline assets and response headers')
        for name in ('me','docs','inbox','agents','orders','projects','tokens','archive'):
            read('/api/v1/'+name,401)
        h,_ = read('/mcp',401,b'{}')
        meta = '/.well-known/oauth-protected-resource/mcp'
        assert public+meta in h['WWW-Authenticate']
        r = json.loads(read(meta)[1])
        assert r['resource'] == public+'/mcp' and r['authorization_servers']==[public]
        provider = json.loads(read('/.well-known/oauth-authorization-server')[1])
        assert provider['issuer']==public and provider['code_challenge_methods_supported']==['S256']
        assert all(provider[k+'_endpoint']==public+'/oauth/'+v for k,v in {
            'authorization':'authorize','registration':'register','token':'token','revocation':'revoke'}.items())
        print('PASS private HTTP and MCP boundaries, resource challenge and canonical OAuth endpoints')
        h,_ = read('/auth/login?next=%2Finbox',302)
        dest = urlsplit(h['Location'])
        assert dest.scheme+'://'+dest.netloc == issuer
        q = parse_qs(dest.query)
        assert q['redirect_uri']==[public+'/auth/callback'] and q['code_challenge_method']==['S256']
        assert all(q.get(k) for k in ['client_id','state','nonce','code_challenge'])
        assert 'Secure' in h['Set-Cookie'] and 'HttpOnly' in h['Set-Cookie']
        print('PASS Pocket ID challenge, callback and secure login cookie')
    finally:
        c.close()

if __name__=='__main__':
    check(os.environ['SUT_URL'],os.environ['EXPECTED_REVISION'])
