// External browser only. How messages read beside a document and on a project's page. `words.mjs cases <site>` lists the messages to post.
import { createRequire } from 'node:module';
import path from 'node:path';
import { mkdirSync } from 'node:fs';
import { strict as assert } from 'node:assert';
const T=process.argv[2]==='cases'?process.argv[3]:process.env.FAR, host=new URL(T).host;
// body, the words shown, the links as [label, address], and what else must hold. `same` means it reads as typed.
const same=(body,links=[])=>({body,text:body,links});
const cases=[
  {body:`Read the [project brief](${T}/brief) now.`,text:'Read the project brief now.',links:[['project brief',T+'/brief']]},
  {body:`See [a (nested) [label], *really*!](${T}/wiki/Tide_(sea)?a=1&b=2#x_y).`,text:'See a (nested) [label], really!.',links:[['a (nested) [label], really!',T+'/wiki/Tide_(sea)?a=1&b=2#x_y']]},
  same(`Go to ${T}/x_(y), or (${T}/a_b_c). Then ${T}/z?q=1!`,[[T+'/x_(y)'],[T+'/a_b_c'],[T+'/z?q=1']]),
  {body:'`[x]('+T+'/c)` stays\n\n```js\n[y]('+T+'/d) **n**\n```\n\n**Bold '+T+'/e**',text:`[x](${T}/c) stays [y](${T}/d) **n** Bold ${T}/e`,links:[[T+'/e']]},
  {body:'\\[not a link\\](/nowhere) \\*plain\\* \\`tick\\` \\<b\\>',text:'[not a link](/nowhere) *plain* `tick` <b>',links:[]},
  ...['javascript:alert(1)','JaVaScRiPt:alert(1)','java&#115;cript:alert(1)','&#x6A;avascript:alert(1)','java\tscript:alert(1)','data:text/html,x','vbscript:x','file:///etc/passwd','blob:null/x','mailto:a@far.test','//far.test/x','/\\far.test/x','https://bank.test@far.test/x','https://','https:far.test','settings','#top','?a=1'].map(u=>same(`[go](${u})`)),
  same('<javascript:alert(1)> and https://bank.test@far.test/ and ftp://far.test/x'),
  same(`[open](${T}/m and [lost] (${T}/n) and []() [a] [a][b] ](x) [ ![`,[[T+'/m'],[T+'/n']]),
  same(`[a]: ${T}/ref`,[[T+'/ref']]),
  same(`<img src="${T}/pixel.png" onerror="alert(1)"><script>alert(1)</script><a href="javascript:alert(1)" onclick="alert(1)">a</a><style>body{display:none}</style><!-- note --><iframe src="${T}/frame"></iframe>`),
  {body:`![Chart of tides](${T}/pixel.png) and ![](${T}/blank.png)`,text:`Chart of tides and ${T}/blank.png`,links:[['Chart of tides',T+'/pixel.png'],[T+'/blank.png']]},
  {body:`[![Badge](${T}/badge.png)](${T}/build)`,text:'Badge',links:[['Badge',T+'/build']]},
  {body:`[https://bank.test/login](${T}/spoof) and [bank.test](${T}/spoof2) but [notes.txt](${T}/f/notes.txt)`,has:['https://bank.test/login','bank.test','notes.txt'],hosts:2,links:[['https://bank.test/login',T+'/spoof'],['bank.test',T+'/spoof2'],['notes.txt',T+'/f/notes.txt']]},
  {body:`## Plan\n\n**4 of 4** _done_ ~~late~~ snake_case_name 2 * 3 * 4\n\n- one [a](${T}/l1)\n- two\n  - deeper\n\n3. three\n5. five\n\n> quoted\n> twice\n\n---\n\n| a | b |\n|---|---|`,text:'Plan 4 of 4 done late snake_case_name 2 * 3 * 4 one a two deeper three five quoted twice | a | b | |---|---|',links:[['a',T+'/l1']],
    also:e=>{const n=s=>e.querySelectorAll(s).length,v=[...e.querySelectorAll('ol>li')].map(x=>x.value);const looks=(q,k)=>getComputedStyle(e.querySelector(q))[k];return looks('em','fontStyle')==='italic'&&+looks('strong','fontWeight')>+getComputedStyle(e).fontWeight&&/line-through/.test(looks('del,s','textDecorationLine'))&&n('strong')>=1&&n('em')===1&&n('del,s')===1&&n('ul>li')===3&&n('blockquote')===1&&n('hr')===1&&v.join()==='3,5'&&!n('h1,h2,h3')&&!n('table')}},
  {body:'Line one\nLine two\r\nLine three',text:'Line one Line two Line three',links:[],lines:3},
  {body:'[the `list` of **collections**](/collections) and [more]('+T+'/t "a title") and <'+T+'/angle>',text:`the list of collections and more and ${T}/angle`,links:[['the list of collections','/collections'],['more',T+'/t'],[T+'/angle']]},
  {body:`[a very long address](${T}/${'long/'.repeat(80)}) ${T}/${'w'.repeat(300)}`,text:`a very long address ${T}/${'w'.repeat(300)}`,links:[['a very long address',`${T}/${'long/'.repeat(80)}`],[`${T}/${'w'.repeat(300)}`]]},
];
if(process.argv[2]==='cases'){console.log(JSON.stringify(cases.map(c=>c.body)));process.exit(0)}
const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve('playwright-core', { paths: [process.env.PLAYWRIGHT_ROOT || process.cwd(), path.join(process.cwd(), 'ui')] }));
const { SUT_URL:url, SIGNED_LINKS:links, SYNTHETIC_OWNER:owner, WORDS_SHOTS:shots }=process.env, places=JSON.parse(process.env.SYNTHETIC_PLACES), opened='/brief';
const call=async p=>{const r=await fetch(url+'/api/v1/'+p,{headers:{Authorization:'Bearer '+owner}});assert(r.ok,p+' '+r.status);return r.json();};
const seen=async()=>(await (await fetch(T+'/seen')).json()).filter(x=>x.path!=='/seen'), flat=s=>s.replace(/\s+/g,' ').trim();
const until=async(f,what,ms=8000)=>{for(const end=Date.now()+ms;Date.now()<end;){const v=await f().catch(()=>null);if(v)return v;await new Promise(r=>setTimeout(r,80));}throw new Error('waited for '+what);};
const run=async(link,{name,view,scheme,touch,at})=>{
  const browser=await chromium.launch({channel:process.env.CHROME_CHANNEL||'chrome',headless:true}), open=o=>browser.newContext({viewport:view,colorScheme:scheme,serviceWorkers:'block',hasTouch:!!touch,isMobile:!!touch,...o});
  const context=await open(),page=await context.newPage(),errors=[],out=[];
  const mind=(p,own)=>{p.on('pageerror',e=>errors.push(e.stack));p.on('dialog',d=>{errors.push('dialog '+d.message());d.dismiss()});p.on('request',r=>{if(!r.url().startsWith(url)&&!/^(data|blob):/.test(r.url()))out.push(r.url())});p.setDefaultTimeout(8000);};mind(page);
  const snap=async(what,p=page)=>{if(shots){mkdirSync(shots,{recursive:true});await p.waitForTimeout(250);await p.screenshot({path:path.join(shots,name+'-'+what+'.png'),animations:'disabled'});}};
  const fits=async p=>assert.equal(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth&&[...document.querySelectorAll('.workspace')].every(e=>e.scrollWidth<=e.clientWidth)),true,name+' overflow');
  const btn=(p,n)=>p.getByRole('button',{name:n,exact:true});
  // Every message in one discussion, against what it must read as.
  const reads=async(box,where)=>{
    const all=box.locator('.rich');await until(async()=>await all.count()>=cases.length,where+' messages');
    for(const [i,c] of cases.entries()){const e=all.nth(i),what=name+' '+where+' '+JSON.stringify(c.body.slice(0,60));
      const got=await e.evaluate(e=>({text:e.innerText,links:[...e.querySelectorAll('a')].map(a=>[a.innerText,a.href,a.target,a.rel]),odd:[...e.querySelectorAll('*')].filter(x=>!/^(P|A|STRONG|EM|DEL|S|CODE|PRE|UL|OL|LI|BLOCKQUOTE|HR|BR|SPAN|DIV|BDI)$/.test(x.tagName)||[...x.attributes].some(t=>/^on/.test(t.name))).map(x=>x.tagName)}));
      assert.deepEqual(got.odd,[],what);assert.deepEqual(got.links.map(l=>[flat(l[0]),l[1]]),c.links.map(([l,h])=>[l,new URL(h||l,url).href]),what);
      for(const l of got.links){assert.equal(l[2],'_blank',what);assert(/noopener/.test(l[3])&&/noreferrer/.test(l[3]),what)}
      if(c.text!==undefined)assert.equal(flat(got.text),flat(c.text),what);for(const h of c.has||[])assert(got.text.includes(h),what);if(c.hosts)assert.equal(got.text.split(host).length-1,c.hosts,what+' '+got.text);
      if(c.lines)assert.equal(got.text.trim().split('\n').length,c.lines,what);if(c.also)assert.equal(await e.evaluate(c.also),true,what+' formatting');
    }};
  const card=(p,id)=>p.locator('.card[data-id="'+id+'"]').last();
  const unfold=async(p,id)=>{const it=card(p,id);await it.waitFor();if(!(await it.evaluate(e=>e.classList.contains('on'))))await it.locator('.by').click();const on=p.locator('.card.on[data-id="'+id+'"]').first();await on.waitFor();return on};
  const beside=async(p,u)=>{await p.goto(u);await p.locator('.cm-content').waitFor();const f=btn(p,'Feedback');if(await f.count()&&await f.first().isVisible())await f.first().click();else await p.getByLabel('Feedback',{exact:true}).first().click();};
  try{
    await page.goto(link);await btn(page,'Sign in').click();await page.waitForURL(u=>!u.pathname.startsWith('/auth'));
    // On the project's page, with messages made to break it beside them.
    const t=at.at.project;await page.goto(url+'/collections/'+at.project+'?thread='+t.thread);const talk=page.locator('article[data-id="'+t.thread+'"]');await talk.waitFor();await reads(talk,'project');
    for(const id of at.deep)assert((await page.locator('article[data-id="'+id+'"] .rich').first().innerText()).length>0,name+' lost a broken message');await fits(page);await talk.scrollIntoViewIfNeeded();await snap('project');
    // A reply keeps its words as typed, while a link opens elsewhere, and once sent.
    await btn(talk,'Reply').click();const typed='**Mine** [draft]('+T+'/mine) \\*',box=talk.getByLabel('Reply',{exact:true});await box.fill(typed);
    const first=talk.locator('.rich a',{hasText:'project brief'}).first(),[far]=await Promise.all([context.waitForEvent('page'),first.click()]);await far.waitForLoadState();assert.equal(await far.locator('#o').innerText(),'null|',name+' the new tab learned where it came from');await far.close();
    assert.equal(await box.inputValue(),typed);assert.equal(new URL(page.url()).pathname,'/collections/'+at.project);await btn(talk,'Send reply').click();await box.waitFor({state:'detached'});
    const mine=talk.locator('.rich').nth(cases.length);assert.equal(flat(await mine.innerText()),'Mine draft *');assert.equal(await mine.locator('a').getAttribute('href'),T+'/mine');assert.equal((await call('projects/'+at.project+'/threads/'+t.thread)).thread.comments.at(-1).body,typed);
    // Beside the document. A folded card is cut between words, not inside a link.
    await beside(page,url+'/d/'+at.doc);const short=card(page,at.long);await short.waitFor();const cut=await short.innerText();assert(/Folded the first part of the story and then/.test(flat(cut))&&!/\]\(|folded\/x/.test(cut),name+' folded card '+cut);
    await reads(await unfold(page,at.at.doc.thread),'document');await fits(page);await snap('document');
    // The inbox shows the label, and the item is the only link.
    await page.goto(url+'/inbox');const item=page.locator('li',{hasText:'Read the tide table first.'}).first();await item.waitFor();const text=await item.innerText();assert(/cut off here/.test(text)&&!/\]\(|\[|localhost/.test(text),name+' inbox '+text);assert.equal(await item.locator('a a').count(),0);
    // A share link that may read them sees the same. One that may not is sent none of it.
    const g=await (await open()).newPage();mind(g);await beside(g,at.links.comment);await reads(await unfold(g,at.at.doc.thread),'share link');await fits(g);await snap('guest',g);
    const v=await (await open()).newPage(),sent=[];mind(v);v.on('response',r=>{if(/\/api\//.test(r.url())&&!/events/.test(r.url()))sent.push(r.text().catch(()=>''))});await v.goto(at.links.view);await v.getByText('Our estimate is 4.75 hours.').first().waitFor({state:'attached'});await v.waitForTimeout(700);assert(!((await Promise.all(sent)).join('\n')+await v.content()).includes('project brief'),name+' a view link was sent a discussion');
    // Reading asked nothing of anyone.
    assert.deepEqual(out,[],name+' requested something');assert.deepEqual(errors,[],name+' '+errors);
  }catch(e){await snap('failure').catch(()=>{});throw new Error(name+': '+e.stack)}finally{await browser.close()}
};
const [a,b]=links.split(' ');
const done=await Promise.allSettled([run(a,{name:'desk',view:{width:1360,height:920},scheme:'light',at:places[0]}),run(b,{name:'phone',view:{width:375,height:780},scheme:'dark',touch:true,at:places[1]})]);
const bad=done.filter(x=>x.status==='rejected');for(const x of bad)console.error(x.reason.message);
if(!bad.length){const s=await seen();assert.deepEqual([...new Set(s.map(x=>x.path).filter(p=>p!=='/favicon.ico'))],[opened],'the other site was asked for '+JSON.stringify(s));assert(s.every(x=>!x.referer&&!x.cookie||x.path==='/favicon.ico'),JSON.stringify(s))}
process.exit(bad.length?1:0);
