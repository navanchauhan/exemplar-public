"""Black-box browser contract. SUT_CMD may point at an independent implementation."""
from sut import *
import shutil
from pathlib import Path

def live():
    """Live views, on a system of their own, beside the author's journey."""
    # This journey is what measures a browser, so it lists the one it runs. CHROME_CHANNEL=msedge measures Edge.
    find="const r=require('module').createRequire(process.cwd()+'/ui/x.js');r('playwright-core').chromium.launch({channel:process.env.CHROME_CHANNEL||'chrome'}).then(async b=>{console.log(b.version());await b.close()})"
    major=subprocess.run(['node','-e',find],capture_output=True,text=True,check=True,timeout=60,cwd=Path(__file__).resolve().parents[2]).stdout.split('.')[0]
    client=f"{'Microsoft Edge' if os.environ.get('CHROME_CHANNEL')=='msedge' else 'Google Chrome'} {major} {'macOS' if sys.platform=='darwin' else 'Linux'}"
    s=SUT({'EXEMPLAR_LIVE_CLIENTS':client})
    try:
        s.start(); links=[re.search('https?://[^\\s]+',s.cli('login-link').stdout)[0] for _ in range(3)]
        env={**os.environ,'SUT_URL':s.url,'SIGNED_LINK':links[0],'MORE_LINKS':' '.join(links[1:]),'NET_LOG':os.path.join(s.data,'net.json'),'SYNTHETIC_OWNER':OWNER}
        subprocess.run(['node',str(Path(__file__).with_name('live.mjs'))],env=env,check=True,timeout=120)
        print('PASS live views, their consent, their actions and their isolation, measured on',client)
    finally:
        s.stop(); shutil.rmtree(s.data,ignore_errors=True)

def author():
    s=SUT()
    try:
        s.start();a=s.client()
        d=a.new('# Port study\n\nOur estimate is 4.75 hours.')
        login=s.cli('login-link')
        assert login.returncode==0
        env={**os.environ,'SUT_URL':s.url,'SIGNED_LINK':re.search('https?://[^\\s]+',login.stdout)[0],
             'SYNTHETIC_DOCUMENT':d['id'],'SYNTHETIC_OWNER':OWNER}
        subprocess.run(['node',str(Path(__file__).with_name('author.mjs'))],env=env,check=True,timeout=120)
        assert a.doc(d['id'])['text']==d['text']
        assert not a.feedback(d['id'])['threads'][0]['resolved']
        assert a.call('orders.list').json['orders'][-1]['receipt']['verdict']=='REVIEW'
        assert [p['revision'] for p in a.call('projects.list').json['projects']]==[2,2]
        assert all(t['revoked_at'] for t in a.call('tokens.list').json['tokens'])
        print('PASS signed-in author, assignments, decisions, verifications, private exports and mobile navigation')
    finally:
        s.stop()
        shutil.rmtree(s.data,ignore_errors=True)

def symbols():
    """The interface's own characters, on a system of their own."""
    s=SUT()
    try:
        s.start(); a=s.client(); d=a.new('# Port study\n\nOur estimate is 4.75 hours.[^1]\n\n[^1]: Station log.')['id']
        proj=a.call('projects.create',201,{'name':'Tides','brief':'Explain the tides.','requirements':'','documents':[d]}).json['id']
        links=[re.search('https?://[^\\s]+',s.cli('login-link').stdout)[0] for _ in range(3)]
        env={**os.environ,'SUT_URL':s.url,'SIGNED_LINKS':' '.join(links),'SYNTHETIC_DOCUMENT':d,'SYNTHETIC_PROJECT':proj,'SYNTHETIC_OWNER':OWNER}
        subprocess.run(['node',str(Path(__file__).with_name('symbols.mjs'))],env=env,check=True,timeout=120)
        print('PASS plain symbols in the interface, emoji kept in the writing, and sending by keyboard')
    finally:
        s.stop(); shutil.rmtree(s.data,ignore_errors=True)

def attachments():
    """Pictures and recordings in messages: the author and a guest, on a computer and a phone, each with work of their own."""
    s=SUT()
    try:
        s.start(); a=s.client(); places=[]
        for _ in range(4):
            d=a.new('# Port study\n\nOur estimate is 4.75 hours.')['id']; places.append({'doc':d,'share':a.link(d)[0]['url'],'project':a.call('projects.create',201,{'name':'Tides','brief':'Explain the tides.','requirements':'','documents':[d]}).json['id']})
        links=[re.search('https?://[^\\s]+',s.cli('login-link').stdout)[0] for _ in range(2)]
        env={**os.environ,'SUT_URL':s.url,'SIGNED_LINKS':' '.join(links),'SYNTHETIC_PLACES':json.dumps(places),'SYNTHETIC_OWNER':OWNER}
        subprocess.run(['node',str(Path(__file__).with_name('attachments.mjs'))],env=env,check=True,timeout=120)
        print('PASS files chosen, pasted and dropped into messages, sent deliberately, kept on failure, seen and played')
    finally:
        s.stop(); shutil.rmtree(s.data,ignore_errors=True)

FRONT="""# Tidal work

Front words.

![Bars](fig/bars.js)

[Read the study](/d/%s)

"""+"\n\n".join("Line %d of a long page."%i for i in range(1,41))+"\n\nLast words."
BARS="""import {rows} from './rows.js';
export default async function(root){
  const b=document.createElement('div');b.id='bars';b.textContent=rows.join(' ');b.style.height='120px';root.append(b);
  const work=await exemplar.use('work');let session='none';try{const r=await fetch('/api/v1/me',{credentials:'include'});if(r.ok)session='open'}catch{}
  try{parent.document.body;session='open'}catch{}
  const p=document.createElement('p');p.id='said';p.textContent='work '+(work?'given':'none')+', session '+session;root.append(p);
}"""

def home():
    """Between a document and its collection, and the homepage on the collection's page, on a system of its own."""
    s=SUT()
    try:
        s.start(); a=s.client(); places=[]
        for _ in range(2):
            new=lambda text,**kw:a.call('docs.create',201,{'text':text,**kw}).json['id']; col=lambda n:a.call('collections.create',201,{'name':n}).json['id']
            proj=lambda n,docs:a.call('projects.create',201,{'name':n,'brief':'Explain the tides.','requirements':'','documents':docs}).json['id']
            d=new('# Port study\n\nOur estimate is 4.75 hours.'); p=proj('Tidal work',[d]); other=proj('Other brief',[d])
            h=new(FRONT%d,collection_id=p); a.call('files.put',doc=h,path='fig/rows.js',raw=b"export const rows=['High','Low'];"); a.call('files.put',doc=h,path='fig/bars.js',raw=BARS.encode()); a.call('collections.rename',200,{'home_doc_id':h},collection=p)
            t=[a.call('projects.threads.create',201,{'body':'Question %d'%i},project=p).json['id'] for i in range(3)][1]
            plain=col('Loose leaves'); bare=new('# Loose leaves\n',collection_id=plain); a.call('collections.rename',200,{'home_doc_id':bare},collection=plain); long='Everything we know about the tides of the northern harbours %d'%len(places); col(long)
            places.append({'doc':d,'project':p,'home':h,'thread':t,'plain':plain,'leaf':new('# Leaf\n\nOne line.',collection_id=plain),'loose':new('# Loose\n\nOne line.'),'long':long,'share':a.link(d)[0]['url']})
        links=[re.search('https?://[^\\s]+',s.cli('login-link').stdout)[0] for _ in range(2)]
        env={**os.environ,'SUT_URL':s.url,'SIGNED_LINKS':' '.join(links),'SYNTHETIC_PLACES':json.dumps(places),'SYNTHETIC_OWNER':OWNER}
        subprocess.run(['node',str(Path(__file__).with_name('home.mjs'))],env=env,check=True,timeout=120)
        print('PASS from a document to its collection and back, and the homepage drawn on the collection\'s page')
    finally:
        s.stop(); shutil.rmtree(s.data,ignore_errors=True)

def words():
    """How messages read, beside a document and on a project's page, with a second site that records what reaches it."""
    import http.server,threading
    seen=[]
    class Far(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            seen.append({'path':self.path,'referer':self.headers.get('Referer'),'cookie':self.headers.get('Cookie')}); b=json.dumps(seen).encode() if self.path=='/seen' else b'<!doctype html><title>far</title><p id=o></p><script>o.textContent=String(window.opener)+"|"+document.referrer</script>'
            self.send_response(200); self.send_header('Content-Type','application/json' if self.path=='/seen' else 'text/html'); self.send_header('Access-Control-Allow-Origin','*'); self.end_headers(); self.wfile.write(b)
        def log_message(self,*a): pass
    far=http.server.ThreadingHTTPServer(('127.0.0.1',0),Far); threading.Thread(target=far.serve_forever,daemon=True).start(); there='http://localhost:%d'%far.server_port
    s=SUT()
    try:
        s.start(); a=s.client(); places=[]; cases=json.loads(subprocess.run(['node',str(Path(__file__).with_name('words.mjs')),'cases',there],check=True,capture_output=True,text=True).stdout)
        for _ in range(2):
            d=a.new('# Port study\n\nOur estimate is 4.75 hours.')['id']; p=a.call('projects.create',201,{'name':'Tidal work','brief':'Explain the tides.','requirements':'','documents':[d]}).json['id']; at={}
            for where,verb,kw in (('project','projects.threads',{'project':p}),('doc','threads',{'doc':d})):
                first=a.call(verb+'.create',201,{'body':cases[0]},**kw).json; t=first['id']; ids=[first['comments'][0]['id']]
                for b in cases[1:]: ids.append(a.call(verb+'.reply',201,{'body':b},thread=t,**kw).json['id'])
                at[where]={'thread':t,'ids':ids}
            long=a.call('threads.create',201,{'body':'Folded [the first part of the story]('+there+'/folded/'+'x'*300+') and then '+'more words '*40},doc=d).json['id']
            deep=[a.call('projects.threads.create',201,{'body':b},project=p).json['id'] for b in ('['*30000,'!['*6000+']('+there+')'*6000,'>'*8000+' deep','**a '*12000,'[a]('*12000,'\n'.join(' '*i*2+'- a' for i in range(300)))]
            links={r:a.link(d,r)[0]['url'] for r in ('comment','view')}; places.append({'doc':d,'project':p,'at':at,'long':long,'deep':deep,'links':links})
        # Mentions put a cut-off link in a profile's inbox, and the author's inbox gathers an agent's words.
        _,k,h=__import__('coordination').as_agent(s,'builder','edit')
        for x in places: h.call('threads.create',201,{'body':'Read [the tide table]('+there+'/inbox) first. '+'word '*38+'[cut off here]('+there+'/'+'y'*200+')'},doc=x['doc'])
        links=[re.search('https?://[^\\s]+',s.cli('login-link').stdout)[0] for _ in range(2)]
        env={**os.environ,'SUT_URL':s.url,'SIGNED_LINKS':' '.join(links),'SYNTHETIC_PLACES':json.dumps(places),'SYNTHETIC_OWNER':OWNER,'FAR':there}
        subprocess.run(['node',str(Path(__file__).with_name('words.mjs'))],env=env,check=True,timeout=120)
        for x in places:
            for where,kw in (('project',{'project':x['project']}),('doc',{'doc':x['doc']})):
                t=next(t for t in a.call('projects.threads' if where=='project' else 'feedback',**kw).json['threads'] if t['id']==x['at'][where]['thread']); assert [c['body'] for c in t['comments']][:len(cases)]==[c.replace('\r\n','\n') for c in cases],'a stored message changed'
        print('PASS messages read as formatted words with safe links, request nothing, and stay as written')
    finally:
        far.shutdown(); s.stop(); shutil.rmtree(s.data,ignore_errors=True)

def room():
    """Lists, panels and pages holding long titles, names and nesting, on a computer, a phone and a tablet, each turned and with a keyboard's room taken away."""
    s=SUT()
    try:
        s.start(); a=s.client(); word='Northernharbourtideandcurrentobservations'*4; name='Everything we know about the tides of the northern harbours, in one place'
        new=lambda t,**kw:a.call('docs.create',201,{'text':'# '+t+'\n\nThis does not establish anything new, it repeats what is known about the tide tables.',**kw}).json['id']
        col=a.call('collections.create',201,{'name':name}).json['id']; up=None; nested=12
        for i in range(nested): up=new('Part %d of the harbour study, with the notes on reliability and recovery'%i,collection_id=col,**({'parent_id':up} if up else {}))
        for i in range(24): new(('Leaf %d'%i,'PRD %d: reliability and recovery of the northern harbour tide tables'%i,word)[i%3])
        for t in ('Old notes on the reliability and recovery of the tide tables',word): a.call('docs.trash',doc=new(t))
        d=new('Port study of the northern harbour, its tides, currents and reliability',collection_id=col); a.call('files.put',doc=d,path='fig/'+'observations-of-the-northern-harbour-'*3+'.js',raw=('export const row="'+'x'*600+'";').encode())
        p=a.call('projects.create',201,{'name':name+', as a project','brief':'Explain '+word+'.','requirements':'- '+word,'documents':[d]}).json['id']
        body='See '+word+' and\n\n```\n'+'code '*120+'\n```'
        t=a.call('threads.create',201,{'body':body},doc=d).json['id']; talk=a.call('projects.threads.create',201,{'body':body},project=p).json['id']
        reader=a.call('agents.create',201,{'name':'Reader','handle':'reader'}).json['id']; readers={k:a.call('tokens.create',201,{'agent_id':reader,'name':k+', someone at the northern harbour office who is reading along','role':'comment','collection_id':None}).json['token'] for k in ('desk','phone','tablet')}
        many=a.call('docs.list').json['docs']; links=[re.search('https?://[^\\s]+',s.cli('login-link').stdout)[0] for _ in range(3)]
        env={**os.environ,'SUT_URL':s.url,'SIGNED_LINKS':' '.join(links),'SYNTHETIC_PLACE':json.dumps({'doc':d,'collection':col,'collectionName':name,'nested':nested+1,'many':len(many),'project':p,'thread':t,'talk':talk,'readers':readers})}
        subprocess.run(['node',str(Path(__file__).with_name('room.mjs'))],env=env,check=True,timeout=240)
        print('PASS lists, panels and pages scroll only the way they run, with long titles, turned, and beside a keyboard')
    finally:
        s.stop(); shutil.rmtree(s.data,ignore_errors=True)

def submitted():
    """The author, on a computer and a phone, and an invited reviewer read the files an order's worker submitted, before deciding."""
    import base64,hashlib
    s=SUT()
    try:
        s.start(); a=s.client(); _,k,h=__import__('coordination').as_agent(s,'builder')
        d=a.new('# Page addresses\n\nNot done yet.')['id']; a.call('files.batch',200,{'files':[{'path':'work/rule.py','content':'old = 1\n'},{'path':'work/gone.txt','content':'x'}]},doc=d)
        o=a.call('orders.create',201,{'doc_id':d,'base_version':2,'goal':'Finish the rule','acceptance':'The receipt says accepted','scope':['draft','work/rule.py','work/gone.txt','out/receipt.json','out/raw.bin'],'assignee':'builder'}).json
        lease=h.call('orders.claim',200,{},order=o['id']).json['lease']; texts={'work/rule.py':'new = 2\n','out/receipt.json':'{\n  "verdict": "rejected",\n  "tree": "sha256:'+'ab'*32+'",\n  "note": "<img src=https://nowhere.invalid/x onerror=alert(1)><script>alert(2)</script>"\n}\n'}; raw=bytes(range(256))
        h.call('reviews.create',201,{'base_version':2,'summary':'','proposals':[{'summary':'The finished rule.','edits':[{'quote':'Not done yet.','replace':'Done.'}],'files':[{'path':x,'content':t} for x,t in texts.items()]+[{'path':'out/raw.bin','content_base64':base64.b64encode(raw).decode()},{'path':'work/gone.txt','delete':True}]}]},doc=d)
        q=a.feedback(d)['proposals'][0]; h.call('orders.update',200,{'action':'submit','expected_sequence':o['sequence'],'lease':lease,'note':'Read the receipt first.','proposal_id':q['id']},order=o['id'])
        files=[{'path':x,'op':'add' if x.startswith('out/') else 'modify','text':t,'was':'old = 1\n' if x=='work/rule.py' else None,'sha256':hashlib.sha256(t.encode() if t else raw).hexdigest()} for x,t in [*texts.items(),('out/raw.bin',None)]]
        links=[re.search('https?://[^\\s]+',s.cli('login-link').stdout)[0] for _ in range(2)]
        env={**os.environ,'SUT_URL':s.url,'SIGNED_LINKS':' '.join(links),'SYNTHETIC_PLACE':json.dumps({'order':o['id'],'proposal':q['id'],'files':files,'guest':a.link(d,'comment')[0]['url']})}
        subprocess.run(['node',str(Path(__file__).with_name('submitted.mjs'))],env=env,check=True,timeout=120)
        assert a.doc(d)['version']==2 and a.feedback(d)['proposals'][0]['status']=='pending' and a.call('orders.get',order=o['id']).json['state']=='review','looking decided something'
        print('PASS submitted files read exactly, as plain words, from the order and before a decision')
    finally:
        s.stop(); shutil.rmtree(s.data,ignore_errors=True)

def main():
    from concurrent.futures import ThreadPoolExecutor
    pick={'author':author,'live':live,'symbols':symbols,'attachments':attachments,'home':home,'words':words,'room':room,'submitted':submitted}; names=sys.argv[1:] or list(pick)
    with ThreadPoolExecutor() as pool:
        for done in [pool.submit(pick[n]) for n in names]: done.result()

if __name__=='__main__':main()
