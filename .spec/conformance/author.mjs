// External browser only. No application imports or private editor state.
import { createRequire } from 'node:module';
import path from 'node:path';
import { mkdirSync } from 'node:fs';
import { strict as assert } from 'node:assert';
const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve('playwright-core', {
  paths: [process.env.PLAYWRIGHT_ROOT || process.cwd(), path.join(process.cwd(), 'ui')]
}));
const { SUT_URL:url, SIGNED_LINK:login, SYNTHETIC_DOCUMENT:doc, SYNTHETIC_OWNER:owner, AUTHOR_SHOTS:shots }=process.env;
const browser=await chromium.launch({channel:process.env.CHROME_CHANNEL||'chrome', headless:true});
const page=await browser.newPage({viewport:{width:1360,height:920}, serviceWorkers:'block'});
const errors=[];
page.on('pageerror',e=>errors.push(e.message));
page.setDefaultTimeout(6500);
const role=(r,name)=>page.getByRole(r,{name,exact:true});
const btn=name=>role('button',name);
const field=name=>page.getByLabel(name,{exact:true});
const click=name=>btn(name).click();
const follow=name=>role('link',name).click();
const check=async text=>page.getByText(text,{exact:true}).first().waitFor();
const snap=async name=>{
  if(!shots)return;
  mkdirSync(shots,{recursive:true});
  await page.screenshot({path:path.join(shots,name+'.png'),animations:'disabled'});
};
const api=async (method,payload,token=owner,extra={})=>{
  const r=await fetch(url+'/api/v1/'+method,{method:payload?'POST':'GET',headers:{'Content-Type':'application/json',Authorization:'Bearer '+token,...extra},body:JSON.stringify(payload)});
  assert(r.ok,method+' failed with '+r.status);
  return r.json();
};
const fit=async()=>{
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth &&
    [...document.querySelectorAll('main,main form')].every(n=>n.scrollWidth<=n.clientWidth+1)),true,'horizontal overflow');
};
try {
  await page.goto(login);await click('Sign in');
  await click('Library');await follow('Settings');
  await click('New profile');await field('Display name').fill('Research assistant');await field('Handle').fill('research');await click('Create profile');
  await check('@research');
  await click('New key');
  await field('Key name').fill('Station laptop');await field('Permission').selectOption('comment');
  await field('Expiry').selectOption('2592000');
  const issued=page.waitForResponse(r=>r.url().endsWith('/api/v1/tokens')&&r.request().method()==='POST');
  await click('Create key');
  const key=(await (await issued).json()).token;
  assert(key);await click('Done');
  const ident=await api('identity',undefined,key,{'X-Exemplar-Run':'laptop-a','X-Exemplar-Session-Name':'Station'});
  await page.reload();await check('Station');await snap('profiles');
  const thread=await api('docs/'+doc+'/threads',{body:'Could you check this duration?',quote:'4.75 hours',base_version:1},key);
  await page.goto(url+'/');await click('Library');await follow('Inbox');
  await check('Could you check this duration?');await snap('inbox');
  await click('Mark read');await click('Mark unread');await click('Snooze');await click('Snoozed');await click('Bring back');
  await click('All');await follow('Open discussion');
  await page.locator('article[data-id="'+thread.id+'"]').getByRole('button',{name:'Assign work',exact:true}).click();
  await field('Goal').fill('Reconcile station times');await field('Acceptance').fill('Identify the source.');
  await field('Assignee').selectOption('research');await field('Session').selectOption(ident.session_id);
  await snap('issue');await click('Issue order');
  await role('heading','Reconcile station times').waitFor();
  const job=(await api('orders')).orders[0];assert.equal(job.thread_id,thread.id);assert.equal(job.session_id,ident.session_id);
  assert.equal((await api('inbox?unread=true')).items.length,0);
  const path='orders/'+job.id+'/',act=(action,lease,note)=>api(path+'actions',{action,lease,note},key,{'X-Exemplar-Run':'laptop-a'});
  const claim=async()=>(await api(path+'claim',{},key,{'X-Exemplar-Run':'laptop-a'})).lease;
  await act('block',await claim(),'Use both sites?');
  await page.reload();await check('Use both sites?');await snap('decision');
  await field('Decision').fill('Yes, include both.');await click('Reissue order');
  await check('Yes, include both.');
  await act('submit',await claim(),'Both sites match the table.');
  await page.reload();await check('Both sites match the table.');
  await field('Decision').fill('I checked the original table.');await click('Verify result');
  await check('Verification receipt');await snap('receipt');
  await follow('Collections');await follow('New project');
  await field('Project name').fill('Tidal records');await field('Brief').fill('Explain the length of a tide.');
  await field('Requirements').fill('Include a primary measurement.');
  await page.getByRole('checkbox',{name:/Port study/}).check();
  await click('Add source');await field('Source ID').fill('station');await field('Source title').fill('Station log');await field('Captured text').fill('4.75 hours');
  await click('Add check');await field('Check type').selectOption('quote');await field('Source').selectOption('station');
  await field('Exact passage').fill('4.75 hours');
  await click('Add check');await field('Check type').last().selectOption('judgment');
  await field('Review question').fill('Is the explanation clear?');
  await snap('edit-project');await click('Create project');await role('heading','Tidal records').waitFor();
  await click('Run checks');await check('Is the explanation clear?');await check('Needs review');await snap('project');
  const project=(await api('projects')).projects[0];
  const report=(await api('projects/'+project.id+'/reports')).reports[0];
  assert.deepEqual(report.checks.map(c=>c.status),['PASS','REVIEW']);
  const [download]=await Promise.all([page.waitForEvent('download'),click('Export project')]);
  assert((await download.suggestedFilename()).endsWith('.zip'));assert.equal(await download.failure(),null);
  // Talk in the project itself.
  await field('Message').fill('Which station comes first?');await click('Mention an agent');
  await field('Mention a profile or session').selectOption('@research');await click('Start discussion');
  await check('Which station comes first? @research');
  const talk='projects/'+project.id+'/threads',topic=(await api(talk)).threads[0];
  assert.equal((await api('inbox?unread=true',undefined,key)).items.filter(m=>m.event.ref===topic.id&&m.event.project_id===project.id).length,1);
  const card=page.locator('article[data-id="'+topic.id+'"]'),within=name=>card.getByRole('button',{name,exact:true}),answer=card.getByLabel('Reply',{exact:true});
  await within('Reply').click();await answer.fill('I had a thought');
  await api(talk+'/'+topic.id+'/replies',{body:'Start at the harbour.'},key);
  await card.getByText('Start at the harbour.',{exact:true}).waitFor({timeout:12000});
  assert.equal(await answer.inputValue(),'I had a thought');assert(await within('Send reply').isDisabled());
  await card.getByRole('button',{name:'I’ve read the update',exact:true}).click();await within('Send reply').click();
  await card.getByText('I had a thought',{exact:true}).waitFor();await snap('discussion');
  assert.deepEqual((await api(talk)).threads[0].comments.map(c=>c.body),['Which station comes first? @research','Start at the harbour.','I had a thought']);
  await within('Resolve').click();await card.waitFor({state:'hidden'});
  await api(talk+'/'+topic.id+'/replies',{body:'One more thing.'},key);
  await page.goto(url+'/inbox');await page.locator('li.mail-row',{hasText:'One more thing.'}).getByRole('link',{name:'Open discussion',exact:true}).click();
  await role('heading','Tidal records').waitFor();await card.getByText('One more thing.',{exact:true}).waitFor();
  assert.equal(new URL(page.url()).searchParams.get('thread'),topic.id);await within('Reopen').click();await within('Resolve').waitFor();
  await click('Edit brief');await field('Brief').fill('Second brief');await click('Save revision');await check('Second brief');
  await page.setViewportSize({width:375,height:780});await page.emulateMedia({colorScheme:'dark'});
  await fit();await snap('phone-project');
  for(const pathname of ['/inbox','/orders/'+job.id,'/projects/'+project.id,'/collections','/collections/'+project.id,'/settings']){
    await page.goto(url+pathname);await page.getByRole('heading',{level:1}).first().waitFor();await page.waitForTimeout(250);await fit();await snap('phone-'+pathname.split('/')[1]);
  }
  // A collection asks for nothing, and can gain a brief later without changing what it is.
  await page.setViewportSize({width:1360,height:920});await page.emulateMedia({colorScheme:'light'});
  await page.goto(url+'/');await page.locator('.cm-content').waitFor();assert.equal(await role('button','Add a brief').count()+await role('heading','Brief').count(),0);
  await click('Library');await follow('Collections');await role('heading','Collections').waitFor();await page.getByRole('link',{name:/Tidal records/}).waitFor();
  await click('New collection');await field('Name').fill('Essays');await click('Create');await role('heading','Essays').waitFor();
  const shelf=(await api('collections')).collections.find(c=>c.name==='Essays'),at='/collections/'+shelf.id,now=async()=>(await api('collections')).collections.find(c=>c.id===shelf.id);
  assert.equal(new URL(page.url()).pathname,at);assert.equal(shelf.project,null);
  for(const name of ['Brief','Discussion','Verification','Work orders'])assert.equal(await role('heading',name).count(),0,name);
  await snap('collection-empty');await click('Write a homepage');await page.waitForURL(/\/d\//);
  const front=new URL(page.url()).pathname.split('/')[2];await page.locator('.cm-content',{hasText:'Essays'}).waitFor();assert.equal((await now()).home_doc_id,front);
  const essay=await api('docs',{text:'# On harbours\n\nSlack water.',collection_id:shelf.id}),note=await api('docs',{text:'# Pilot notes',collection_id:shelf.id,parent_id:essay.id});
  await click('More');await role('menuitem','Open collection').click();await role('heading','Essays').waitFor();
  const row=name=>page.locator('main li',{has:page.getByRole('link',{name})});
  await row(/On harbours/).first().waitFor();await row(/Pilot notes/).first().waitFor();await snap('collection');
  await btn('Options for On harbours').click();await role('menuitem','Make homepage').click();await row(/On harbours/).first().getByText('Homepage',{exact:true}).waitFor();assert.equal((await now()).home_doc_id,essay.id);
  await btn('Options for On harbours').click();await role('menuitem','Stop using as homepage').click();await btn('Write a homepage').waitFor();assert.equal((await now()).home_doc_id,null);
  await api('orders',{doc_id:essay.id,base_version:1,goal:'Tighten the opening',acceptance:'Shorter',assignee:'owner',scope:['draft'],dependencies:[]});
  await page.reload();await page.getByRole('link',{name:/Tighten the opening/}).waitFor();
  await follow('Add a brief');assert.equal(await field('Project name').inputValue(),'Essays');
  await page.getByRole('checkbox',{name:/Pilot notes/}).waitFor();assert.equal(await page.locator('.doc-pick input:checked').count(),3);await page.getByRole('checkbox',{name:/Pilot notes/}).uncheck();
  await field('Brief').fill('A small book of essays.');await click('Create project');await role('heading','Brief').waitFor();
  assert.equal(new URL(page.url()).pathname,at);const brief=await api('projects/'+shelf.id);assert.equal(brief.name,'Essays');assert.equal((await now()).project.pin,brief.pin);
  await row(/Pilot notes/).first().getByText('Not in the brief',{exact:true}).waitFor();await role('heading','Discussion').waitFor();await snap('collection-brief');
  await page.goto(url+'/d/'+essay.id);await click('Library');await click('Choose a collection');await role('menuitemcheckbox','Essays').click();
  await click('Choose a collection');assert.equal(await role('menuitem','Remove collection').count(),0);await role('menuitem','Open collection').click();await role('heading','Essays').waitFor();
  await page.goto(url+at+'?edit=1');await field('Project name').fill('Harbour essays');await click('Save revision');await role('heading','Harbour essays').waitFor();assert.equal((await now()).name,'Harbour essays');
  // Leaving a document with feedback and coming back within the app: the comment is level with its words and nothing breaks.
  const level=async when=>{
    const note=page.locator('article[data-id="'+thread.id+'"]');await note.waitFor();
    let off;for(let i=0;i<40;i++){const [n,w]=await Promise.all([note.boundingBox(),page.locator('.cm-line',{hasText:'4.75 hours'}).boundingBox()]);off=n&&w?Math.abs(n.y-w.y):null;if(off!==null&&off<24)break;await page.waitForTimeout(100);}
    assert(off!==null&&off<24,when+': the comment is '+off+'px from its words');assert.deepEqual(errors,[],when);
  };
  await page.setViewportSize({width:1360,height:920});await page.goto(url+'/d/'+doc);await level('first opening');
  await click('Library');await follow('Inbox');await role('heading','Inbox').waitFor();
  await role('link','Back to writing').first().click();await level('back from the inbox');
  await click('Library');await follow('Settings');await role('heading','Settings').waitFor();
  await click('Back');await level('back from settings');
  // A folded section: typeset while writing, and its figure draws at full width once opened.
  const fold=(await api('docs',{text:'# Folded\n\n<details>\n<summary>More</summary>\n\nAbout $x^2$.\n\n![Wide](fig/wide.js)\n\n</details>\n'})).id;
  await api('docs/'+fold+'/files',{files:[{path:'fig/wide.js',content:'export default (r,c)=>{const show=()=>{r.textContent="drawn at "+Math.round(r.getBoundingClientRect().width)};show();new ResizeObserver(show).observe(r)}'}]});
  await page.setViewportSize({width:1360,height:920});await page.goto(url+'/d/'+fold);
  await page.locator('.cm-content math').first().waitFor();await click('Preview');
  let piece;for(let i=0;i<80&&!piece;i++){for(const f of page.frames())if(/\/r\//.test(f.url())&&await f.locator('main details').count().catch(()=>0))piece=f;if(!piece)await page.waitForTimeout(100);}
  assert(piece,'no preview');assert.equal(await piece.locator('details math').isVisible(),false);
  await piece.locator('summary').click();await piece.locator('details math').waitFor();
  await piece.waitForFunction(()=>{const f=document.querySelector('details .figure-root'),n=+(/drawn at (\d+)/.exec(f.textContent)||[])[1];return n>300&&Math.abs(n-f.getBoundingClientRect().width)<2});
  await snap('folded');await page.goto(url+'/settings');
  await click('Disconnect');await click('Revoke key');
  await check('No active keys.');
  assert.deepEqual(errors,[]);
} catch(e) {await snap('failure');throw e} finally {await browser.close()}
