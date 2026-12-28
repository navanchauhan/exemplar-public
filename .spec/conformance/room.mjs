// External browser only. Lists, panels and pages scroll only the way their content runs, whatever the titles hold. AUDIT=1 lists every fault instead of stopping.
import { createRequire } from 'node:module';
import path from 'node:path';
import { mkdirSync } from 'node:fs';
import { strict as assert } from 'node:assert';
const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve('playwright-core', { paths: [process.env.PLAYWRIGHT_ROOT || process.cwd(), path.join(process.cwd(), 'ui')] }));
const { SUT_URL:url, SIGNED_LINKS:links, ROOM_SHOTS:shots, AUDIT:audit }=process.env, at=JSON.parse(process.env.SYNTHETIC_PLACE);
const until=async(f,what,ms=8000)=>{for(const end=Date.now()+ms;Date.now()<end;){const v=await f().catch(()=>null);if(v)return v;await new Promise(r=>setTimeout(r,60));}throw new Error('waited for '+what);};
// Runs in the page. Every box that scrolls or cuts off must be as wide as what it holds, and hold its controls whole. Only code, tables, figures, one-line labels and the row of tabs may be wider.
const faults=()=>{
  const out=[],name=e=>e.tagName.toLowerCase()+(e.getAttribute('aria-label')?'['+e.getAttribute('aria-label').slice(0,40)+']':e.className&&typeof e.className==='string'?'.'+e.className.split(' ').join('.'):'');
  const root=document.scrollingElement;if(root.scrollWidth>innerWidth)out.push('the page '+root.scrollWidth+' in '+innerWidth);
  const seen=e=>{const r=e.getBoundingClientRect();return r.width>1&&r.height>1&&getComputedStyle(e).visibility!=='hidden'};
  for(const e of document.querySelectorAll('body *')){
    const c=getComputedStyle(e);if(c.overflowX==='visible'||!seen(e)||e.matches('pre,table,input,textarea,select,iframe,svg,svg *,video,.workspace-top nav,.cm-scroller')||e.closest('pre,.cm-editor')||c.textOverflow==='ellipsis')continue;
    const b=e.getBoundingClientRect();if(e.scrollWidth>e.clientWidth+1){const far=[...e.querySelectorAll('*')].filter(x=>x.getBoundingClientRect().right>b.right+1).map(name);out.push(name(e)+' holds '+e.scrollWidth+' in '+e.clientWidth+(far.length?', past its side: '+far.slice(0,4).join(' > '):''))}
    for(const x of e.querySelectorAll('button,a,input,textarea,select')){if(!seen(x)||x.closest('pre,.workspace-top nav,.cm-editor')||x.closest('.rich'))continue;const r=x.getBoundingClientRect();if(r.left<b.left-1||r.right>b.right+1)out.push(name(x)+' crosses the side of '+name(e))}
  }
  return [...new Set(out)];
};
const run=async(link,{name,sizes,scheme,touch})=>{
  const browser=await chromium.launch({channel:process.env.CHROME_CHANNEL||'chrome',headless:true}), found=[], errors=[];
  const context=await browser.newContext({viewport:sizes[0],colorScheme:scheme,serviceWorkers:'block',hasTouch:!!touch,isMobile:!!touch}),page=await context.newPage();page.setDefaultTimeout(8000);page.on('pageerror',e=>errors.push(e.stack));
  const btn=(n,p=page)=>p.getByRole('button',{name:n,exact:true}), snap=async what=>{if(shots){mkdirSync(shots,{recursive:true});await page.screenshot({path:path.join(shots,name+'-'+what+'.png'),animations:'disabled'});}};
  const say=(where,l)=>{for(const f of l)found.push(name+' '+where+': '+f);if(l.length&&!audit)assert.fail(found.join('\n'))};
  const fits=async(where,turn=true)=>{for(const v of turn?sizes:[sizes[0]]){if(turn)await page.setViewportSize(v);await page.waitForTimeout(turn?140:60);say(where+' '+v.width+'x'+v.height,await page.evaluate(faults));}if(turn)await page.setViewportSize(sizes[0]);await snap(where.replace(/\W+/g,'-'));};
  // Resting on a control shows its hint whole, and nothing around it grows or slides.
  const hints=async(where,box)=>{if(touch)return;
    for(const b of await box.locator('button[aria-label]').all()){if(!await b.isVisible())continue;await b.scrollIntoViewIfNeeded();await page.mouse.move(2,2);await page.waitForTimeout(60);
      const state=()=>b.evaluate(e=>{const l=[];for(let p=e.parentElement;p;p=p.parentElement)if(getComputedStyle(p).overflowX!=='visible')l.push([p.scrollWidth,p.scrollHeight]);return l});const was=await state(),r=await b.boundingBox();if(!r)continue;
      await page.mouse.move(r.x+r.width/2,r.y+r.height/2);await page.waitForTimeout(750);assert.deepEqual(await state(),was,name+' '+where+' grew under '+await b.getAttribute('aria-label'));
      const tip=await b.evaluate(e=>{const c=getComputedStyle(e,'::after');if(c.content==='none'||c.position!=='absolute')return null;const r=e.getBoundingClientRect(),n=parseFloat,x=c.translate==='none'?0:/%/.test(c.translate)?n(c.translate)/100:0,w=n(c.width)+n(c.paddingLeft)+n(c.paddingRight),left=r.left+n(c.left)+x*w;let lo=0,hi=innerWidth;for(let p=e.parentElement;p;p=p.parentElement)if(getComputedStyle(p).overflowX!=='visible'){const q=p.getBoundingClientRect();lo=Math.max(lo,q.left);hi=Math.min(hi,q.right)}return {words:c.content,shown:n(c.opacity),left,right:left+w,lo,hi}});
      if(tip){const l=await b.getAttribute('aria-label');if(tip.shown!==1)say(where,['no hint for '+l]);if(tip.left<tip.lo-1||tip.right>tip.hi+1)say(where,['the hint for '+l+' is cut off '+JSON.stringify(tip)])}}
    await page.mouse.move(2,2);};
  const library=async()=>{await btn('Library').first().click();const l=page.getByRole('navigation',{name:'Library'});await l.waitFor();return l};
  const doc=async()=>{await page.goto(url+'/d/'+at.doc);await page.locator('.cm-content').waitFor();};
  try{
    await page.goto(link);await btn('Sign in').click();await page.waitForURL(u=>!u.pathname.startsWith('/auth'));await doc();
    // The Library, in every place it lists, with the search box in use.
    const l=await library(),list=l.getByRole('list',{name:'Documents'}),rows=list.getByRole('listitem');await until(async()=>await rows.count()>=at.many,'the documents');
    await fits('library');
    await list.hover();await page.mouse.wheel(400,0);await page.waitForTimeout(150);if(await list.evaluate(e=>e.scrollLeft))say('library',['slides sideways']);
    await page.mouse.wheel(0,500);await until(()=>list.evaluate(e=>e.scrollTop>200),name+' the Library to scroll down');
    await list.evaluate(e=>{e.scrollTop=1e6});await page.waitForTimeout(100);const end=await rows.last().evaluate((e,b)=>document.querySelector('nav ul').getBoundingClientRect().bottom-e.getBoundingClientRect().bottom);assert(end>=0&&end<48,name+' the list ends '+end+' after its last row');
    // The row's menu still opens, whole, at the edge of the list.
    const opt=list.getByRole('button',{name:/^Options for /});assert.equal(await opt.count(),await rows.count());await list.evaluate(e=>{e.scrollTop=0});await opt.nth(1).click();await list.getByRole('menuitem',{name:'Move…'}).waitFor();await fits('library row menu',false);await list.getByRole('menuitem',{name:'Move…'}).click();await page.getByRole('dialog').waitFor();await fits('move dialog',false);await btn('Close',page.getByRole('dialog')).click();await page.getByRole('dialog').waitFor({state:'detached'});
    await hints('library',l.locator('header'));for(const i of [0,1,2,await rows.count()-1])await hints('library row',rows.nth(i));
    const find=l.getByLabel('Find a document',{exact:true});await find.fill('tide');await until(async()=>await rows.count()>1,'results');await fits('library search');await find.fill('nothingholdsthis'+'x'.repeat(120));await list.getByText('Nothing matches').waitFor();await fits('library no match');await find.fill('');
    await btn('Choose a collection',l).click();await fits('library places',false);await l.getByRole('menuitemcheckbox',{name:at.collectionName,exact:true}).click();await until(async()=>await rows.count()===at.nested,'the nested documents');await fits('library collection');
    await btn('Choose a collection',l).click();await l.getByRole('menuitemcheckbox',{name:'Trash',exact:true}).click();await list.getByRole('button',{name:'Recover'}).first().waitFor();await fits('library trash');
    await page.evaluate(()=>sessionStorage.removeItem('x:where'));
    // Someone else's cursor, with a long name beside it, anywhere along the lines.
    await doc();const reader={Authorization:'Bearer '+at.readers[name]},client='reader-'+name,stop=new AbortController();const stream=await fetch(url+'/api/v1/docs/'+at.doc+'/events?client='+client,{headers:{...reader,Accept:'text/event-stream'},signal:stop.signal});assert(stream.ok,'stream '+stream.status);stream.body.pipeTo(new WritableStream()).catch(()=>{});
    const flag=page.locator('.cm-content b').filter({hasText:name+', someone'}).first(),lefts=new Set();
    for(let head=0;head<=140;head+=10){const r=await fetch(url+'/api/v1/docs/'+at.doc+'/presence',{method:'POST',headers:{...reader,'Content-Type':'application/json'},body:JSON.stringify({client_id:client,anchor:head,head})});assert(r.ok,'presence '+r.status);await flag.waitFor({state:'attached'});await page.waitForTimeout(140);
      say('a cursor at '+head,await page.evaluate(faults));const f=await flag.evaluate(e=>{const r=e.getBoundingClientRect(),w=document.querySelector('.cm-content').getBoundingClientRect();return {left:r.left,right:r.right,lo:Math.max(0,w.left-2),hi:Math.min(innerWidth,w.right+2)}});lefts.add(Math.round(f.left));if(f.left<f.lo-1||f.right>f.hi+1)say('a cursor at '+head,['its name leaves the words '+JSON.stringify(f)])}
    assert(lefts.size>4,name+' the cursor did not move');await fits('a cursor');stop.abort();
    // The panels and dialogs beside a document.
    await doc();await btn('Feedback').first().click();const panel=n=>page.getByLabel(n,{exact:true}).last();await page.locator('.card').first().waitFor();await fits('feedback');
    const card=page.locator('.card[data-id="'+at.thread+'"]').last();if(!await card.evaluate(e=>e.classList.contains('on')))await card.locator('.by').click();await fits('feedback open');await page.locator('.card.on').getByRole('button').filter({hasText:/^Reply$/}).first().click();await fits('feedback reply');await hints('feedback',page.locator('.panel'));
    await until(()=>page.locator('.card.on .rich pre').filter({visible:true}).first().evaluate(e=>{e.scrollLeft=200;return e.scrollLeft>100}),name+' long code to slide');
    for(const n of ['History','Files and figures']){await doc();await btn('More').click();await page.getByRole('menuitem',{name:n}).click();await page.waitForTimeout(400);await fits(n);await hints(n,page.locator('.panel'))}
    await page.locator('.filer button').first().click();await page.waitForTimeout(400);await fits('a file');
    await doc();await btn('Share').click();await page.getByRole('dialog').waitFor();await page.waitForTimeout(300);await fits('share');await hints('share',page.getByRole('dialog'));
    await doc();await btn('More').click();await fits('more menu',false);await page.getByRole('menuitem',{name:'Keyboard shortcuts'}).click();await fits('shortcuts');
    // The pages.
    for(const [w,p] of Object.entries({inbox:'/inbox',orders:'/orders',assign:'/orders/new?doc='+at.doc,collections:'/collections',collection:'/collections/'+at.collection,project:'/collections/'+at.project+'?thread='+at.talk,settings:'/settings'})){await page.goto(url+p);await page.waitForLoadState('load');await page.waitForTimeout(500);await fits(w);if(!touch)await hints(w,page.locator('header').first())}
    assert.deepEqual(errors,[],name+' '+errors);if(found.length)throw new Error('\n'+found.join('\n'));
  }catch(e){await snap('failure').catch(()=>{});throw new Error(name+': '+(found.length?found.join('\n')+'\n':'')+e.stack)}finally{await browser.close()}
};
const [a,b,c]=links.split(' ');
const done=await Promise.allSettled([
  run(a,{name:'desk',sizes:[{width:1360,height:860},{width:900,height:700}],scheme:'light'}),
  run(b,{name:'phone',sizes:[{width:402,height:700},{width:402,height:400},{width:874,height:402}],scheme:'dark',touch:true}),
  run(c,{name:'tablet',sizes:[{width:834,height:1120},{width:1194,height:760},{width:1194,height:420}],scheme:'light',touch:true})]);
const bad=done.filter(x=>x.status==='rejected');for(const x of bad)console.error(x.reason.message);
process.exit(bad.length?1:0);
