"""A portable non-coding project verified strictly through the public interfaces."""
from coordination import *
import io,zipfile,hashlib

def project(a,docs,**extra):
    return a.call('projects.create',201,{'name':'Tides','brief':'Explain the tides.','requirements':'Cite sources.','documents':docs,**extra}).json

def register(journey):
    @journey('Coordinate')
    def portable_project_and_evidence(s):
        a=s.client()
        a.call('projects.create',400,{'name':'Bad','documents':[],'checks':[{'kind':'execute'}]})
        d=a.new('# Port study\n\nOur table includes 4.75 hours. [@waves]\n\n---\n\n![Tide](fig/time.js)')['id']
        data='site,hours\nW,2.25\nE,2.50\n'
        a.call('files.batch',200,{'files':[{'path':'observations.csv','content':data},{'path':'fig/time.js','content':'export default function(el){el.textContent = "ok"}'}]},doc=d)
        checks=[{'kind':'contains','value':'Port'},{'kind':'excludes','value':'fantasy'},{'kind':'words_at_most','value':'40'},
            {'kind':'quote','source_id':'waves','value':'4.75 hours'},{'kind':'citation','source_id':'waves'},
            {'kind':'calculation','expression':'(4 + 5.50) / 2','value':'4.75'},
            {'kind':'csv_total','path':'observations.csv','column':'hours','value':'4.75'},
            {'kind':'slides','value':'2'},{'kind':'figure','path':'fig/time.js'}]
        sources=[{'id':'waves','title':'Measurements','url':'https://example.test/tides','text':'The result is 4.75 hours.'}]
        q=project(a,[d],checks=checks,sources=sources)
        proj=q['id']; assert q['revision']==1 and len(q['pin'])==64
        agent,t,h=as_agent(s)
        m=mcp(s,'/mcp',t['token'])
        assert checked(m,'list_projects')['projects'][0]['id']==proj
        assert checked(m,'read_project',project_id=proj)==q
        good=checked(m,'check_project',project_id=proj,doc_id=d)
        assert good['verdict']=='PASS' and len(good['checks'])==9 and good['version']==2,good
        assert checked(m,'verification_history',project_id=proj)['reports']==[good]
        repl={'name':'Study','brief':'SECRETPROJECT','documents':[d],'requirements':'New','sources':sources,'expected_revision':1,'checks':checks+[{'kind':'judgment','label':'Persuasive?'}]}
        q2=a.call('projects.update',200,repl,project=proj).json
        assert q2['revision']==2 and q2['pin']!=q['pin']
        a.call('projects.update',409,repl,project=proj)
        assert a.call('projects.get',project=proj,query={'revision':1}).json==q
        def assess(**kw):return a.call('projects.check',201,{'doc_id':d,**kw},project=proj).json
        rep=assess()
        assert rep['verdict']=='REVIEW' and rep['checks'][-1]['enforcement']=='advisory'
        h.call('reviews.create',201,{'summary':'Fix this','base_version':2,'proposals':[{'summary':'Try a change','edits':[{'quote':'4.75','replace':'14.75'}],'files':[{'path':'fig/time.js','content':'export default function( broken!'}]}]},doc=d)
        pid=a.feedback(d)['proposals'][0]['id']
        bad=assess(proposal_id=pid)
        assert bad['verdict']=='FAIL' and {c['kind'] for c in bad['checks'] if c['status']=='FAIL'}>={'calculation','csv_total','quote','figure'},bad
        assert '14.75' not in a.doc(d)['text']
        a.new('SECRETOTHERDOC');other=project(a,[],checks=[])
        a.call('projects.check',404,body={'doc_id':d},project=other['id'])
        assert len(h.call('projects.list').json['projects'])==1
        h.call('projects.export',403,project=proj)
        z=zipfile.ZipFile(io.BytesIO(a.call('projects.export',project=proj).body))
        assert z.read('documents/'+d+'/files/observations.csv')==data.encode()
        assert json.loads(z.read('project.json'))==q2 and len(json.loads(z.read('reports.json')))==3
        assert b'14.75' in z.read('documents/'+d+'/feedback.json') and z.read('brief.md')==b'SECRETPROJECT'
        assert z.read('sources/waves.md') and z.read('requirements.md') and z.read('documents/'+d+'/draft.md')
        manifest=json.loads(z.read('manifest.json'))
        assert all(manifest['sha256'][name]==hashlib.sha256(z.read(name)).hexdigest() for name in z.namelist() if name!='manifest.json')
        assert not any(needle in z.read(n) for n in z.namelist() for needle in [b'SECRETOTHERDOC',t['token'].encode(),OWNER.encode()])
        pub=zipfile.ZipFile(io.BytesIO(a.call('export',doc=d,query={'format':'site'}).body))
        assert all(b'SECRETPROJECT' not in pub.read(n) for n in pub.namelist())
        s.restart()
        assert len(a.call('projects.reports',project=proj).json['reports'])==3
        f=os.path.join(s.data,'backup.zip');open(f,'wb').write(a.call('archive').body)
        n=SUT();res=n.cli('restore',f);assert res.returncode==0,res.stderr;n.start()
        try:
            b=n.client()
            assert b.call('projects.get',project=proj).json==q2
            assert len(b.call('projects.reports',project=proj).json['reports'])==3
            assert b.call('agents.list').json['agents'][0]['id']==agent['id'] and not b.call('tokens.list').json['tokens']
            assert b.call('inbox').json['items'] and b.call('changes').json['events']
            n.client(t['token']).call('identity',401)
        finally:n.stop()
    @journey('Coordinate')
    def project_boundaries_and_old_backup(s):
        a=s.client()
        col=a.call('collections.create',201,{'name':'Team'}).json['id']
        d=a.new('Local',collection_id=col)['id']; x=a.new('Outside')['id']
        _,_,h=as_agent(s,collection=col)
        inside=project(a,[d]); over=project(a,[d,x]); link=s.client(a.link(d)[1])
        link.call('projects.list',403)
        assert h.call('projects.list').json['projects']==[inside]
        h.call('projects.get',404,project=over['id'])
        a.call('docs.patch',body={'collection_id':None},doc=d)
        h.call('projects.get',404,project=inside['id'])
        h.call('projects.check',404,body={'doc_id':d},project=inside['id'])
        n=SUT();f=os.path.join(ROOT,'.spec/conformance/fixtures/before-projects.zip')
        r=n.cli('restore',f);assert r.returncode==0,r.stderr;n.start()
        try:
            assert n.client().doc('sampleowner01')['text']=='# Fixture\n\nBefore a project.'
            assert n.client().feedback('sampleowner01')['threads'][0]['comments'][0]['body']=='Keep this comment.'
        finally:n.stop()
