// External browser only. Pictures and recordings in discussions, with made-up media.
import { createRequire } from 'node:module';
import path from 'node:path';
import { mkdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { strict as assert } from 'node:assert';
const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve('playwright-core', {
  paths: [process.env.PLAYWRIGHT_ROOT || process.cwd(), path.join(process.cwd(), 'ui')]
}));
const { SUT_URL:url, SIGNED_LINKS:links, SYNTHETIC_OWNER:owner, MEDIA_SHOTS:shots }=process.env, places=JSON.parse(process.env.SYNTHETIC_PLACES);
const dir=path.join(path.dirname(fileURLToPath(import.meta.url)),'fixtures/media'), file=n=>path.join(dir,n), base64=n=>readFileSync(file(n)).toString('base64');
const call=async(p,body)=>{const r=await fetch(url+'/api/v1/'+p,{method:body?'POST':'GET',headers:{Authorization:'Bearer '+owner,...(body&&{'Content-Type':'application/json'})},body:body&&JSON.stringify(body)});assert(r.ok,p+' '+r.status);return r.json();};
const until=async(f,what)=>{for(let i=0;i<70;i++){const v=await f();if(v)return v;await new Promise(r=>setTimeout(r,100));}assert.fail('waited for '+what);};
const run=async(link,{name,view,scheme,touch,place:{doc,project,share},guest})=>{
  const browser=await chromium.launch({channel:process.env.CHROME_CHANNEL||'chrome',headless:true});
  const context=await browser.newContext({viewport:view,colorScheme:scheme,serviceWorkers:'block',hasTouch:!!touch,isMobile:!!touch,acceptDownloads:true}),page=await context.newPage(),errors=[],sent=[];
  page.on('pageerror',e=>errors.push(e.message));page.on('request',r=>r.method()==='POST'&&/threads/.test(r.url())&&sent.push(r));page.setDefaultTimeout(7000);
  const snap=async what=>{if(shots){mkdirSync(shots,{recursive:true});await page.waitForTimeout(250);await page.screenshot({path:path.join(shots,name+'-'+what+'.png'),animations:'disabled'});}};
  const btn=(at,n)=>at.getByRole('button',{name:n,exact:true});
  const pick=async(at,...names)=>{const [c]=await Promise.all([page.waitForEvent('filechooser'),btn(at,'Attach').click()]);assert(c.isMultiple());const all=names.map(n=>typeof n==='string'?file(n):n);await c.setFiles(all.some(n=>typeof n!=='string')?names.map(n=>typeof n==='string'?{name:n,mimeType:'image/gif',buffer:readFileSync(file(n))}:n):all);};
  const waiting=async(at,n)=>{await until(async()=>await at.getByRole('list',{name:'Files to send'}).getByRole('listitem').count()===n,n+' files to send');};
  const none=async at=>assert.equal(await at.getByRole('list',{name:'Files to send'}).count(),0);
  // What a browser hands over when something is pasted or dropped.
  const give=(box,kind,files,text)=>box.evaluate((el,[kind,files,text])=>{const d=new DataTransfer();for(const [n,t,b] of files)d.items.add(new File([Uint8Array.from(atob(b),c=>c.charCodeAt(0))],n,{type:t}));if(text)d.setData('text/plain',text);
    if(kind==='drop')el.dispatchEvent(new DragEvent('dragover',{bubbles:true,cancelable:true,dataTransfer:d}));
    const e=kind==='drop'?new DragEvent('drop',{bubbles:true,cancelable:true,dataTransfer:d}):new ClipboardEvent('paste',{bubbles:true,cancelable:true,clipboardData:d});el.dispatchEvent(e);return e.defaultPrevented;},[kind,files,text]);
  const seen=(at,n)=>until(()=>at.getByRole('img',{name:n,exact:true}).first().evaluate(i=>i.complete&&i.naturalWidth).catch(()=>0),n+' drawn');
  const plays=async(at,tag,n)=>{const m=at.locator(tag+'[aria-label="'+n+'"]').first();await m.waitFor();assert.deepEqual(await m.evaluate(e=>[e.controls,e.autoplay,e.paused]),[true,false,true]);
    await until(()=>m.evaluate(e=>e.readyState>=1&&e.duration>1),n+' ready');await m.evaluate(e=>{e.muted=true;return e.play()});await until(()=>m.evaluate(e=>e.currentTime>.2),n+' playing');await m.evaluate(e=>e.pause());
    if(tag==='video')assert(await m.evaluate(e=>e.videoWidth>0));};
  const fits=async()=>assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,name+' overflow');
  const threads=async()=>project?(await call('projects/'+project+'/threads')).threads:(await call('docs/'+doc+'/feedback')).threads;
  try{
    if(!guest){await page.goto(link);await btn(page,'Sign in').click();await page.waitForURL(u=>!u.pathname.startsWith('/auth'));
      // A new discussion in a project.
      await page.goto(url+'/collections/'+project);const start=page.locator('.reply').filter({has:page.getByLabel('Message',{exact:true})}),box=start.getByLabel('Message',{exact:true});
      await box.waitFor();await none(start);await pick(start,'chart.png','screen.mp4','voice.m4a','photo.jpg');await waiting(start,4);await box.fill('Here is the reading 🌊');
      await btn(start,'Remove photo.jpg').click();await waiting(start,3);await start.scrollIntoViewIfNeeded();await snap('chosen');await fits();
      // Choosing sends nothing.
      assert.equal(sent.length,0);assert.equal((await threads()).length,0);
      // The message arrives but the answer is lost. Everything is still in the box, and sending again does not post it twice.
      let lost=false;await page.route('**/threads',async r=>{if(lost||r.request().method()!=='POST')return r.continue();lost=true;await r.fetch();await r.abort();});
      await btn(start,'Start discussion').click();await page.getByText(/offline/).first().waitFor();await waiting(start,3);assert.equal(await box.inputValue(),'Here is the reading 🌊');
      await btn(start,'Start discussion').click();await start.getByRole('list',{name:'Files to send'}).waitFor({state:'detached'});await page.unroute('**/threads');assert.equal((await threads()).length,1);const t=(await threads())[0];
      assert.deepEqual([t.comments[0].body,t.comments[0].attachments.map(a=>a.name)],['Here is the reading 🌊',['chart.png','screen.mp4','voice.m4a']]);assert.equal(sent.length,2);
      const card=page.locator('article[data-id="'+t.id+'"]');await seen(card,'chart.png');await plays(card,'video','screen.mp4');await plays(card,'audio','voice.m4a');assert.equal(await box.inputValue(),'');await none(start);await card.scrollIntoViewIfNeeded();await snap('sent');await fits();
      // Full size, by keyboard too, and saved under its name.
      await btn(card,'Open chart.png').focus();await page.keyboard.press('Enter');const full=page.getByRole('dialog',{name:'chart.png'});await seen(full,'chart.png');assert(await full.getByRole('img').evaluate((i,small)=>i.clientWidth>=Math.min(small,innerWidth*.8),300));await snap('open');
      const [d]=await Promise.all([page.waitForEvent('download'),full.getByRole('link',{name:'Download chart.png'}).click()]);assert.equal(d.suggestedFilename(),'chart.png');assert(readFileSync(await d.path()).equals(readFileSync(file('chart.png'))));
      await page.keyboard.press('Escape');await full.waitFor({state:'detached'});
      // A reply: pasted and dropped files, and pasted words that stay words.
      await btn(card,'Reply').click();const re=card.locator('.reply'),area=re.getByLabel('Reply',{exact:true});
      assert.equal(await give(area,'paste',[['image.png','image/png',base64('chart.png')]]),true);await waiting(re,1);
      assert.equal(await give(area,'paste',[['cell.png','image/png',base64('chart.png')]],'just words'),false);await waiting(re,1);
      assert.equal(await give(area,'drop',[['voice.mp3','audio/mpeg',base64('voice.mp3')]]),true);await waiting(re,2);
      await give(area,'drop',[['notes.pdf','application/pdf','JVBERi0='],['drawing.svg','image/svg+xml','PHN2Zy8+']]);await page.getByRole('status').getByText(/can’t be attached/).first().waitFor();await waiting(re,2);
      // A newer reply stops it and loses nothing.
      await call('projects/'+project+'/threads/'+t.id+'/replies',{body:'Meanwhile.'});await btn(re,'Send reply').click({timeout:3000}).catch(()=>{});await re.getByText(/newer reply/).waitFor();await waiting(re,2);await snap('conflict');
      assert.equal((await threads())[0].comments.length,2);await btn(re,'I’ve read the update').click();
      // So does a lost connection.
      await page.route('**/replies',r=>r.abort());await btn(re,'Send reply').click();await page.getByText(/offline/).first().waitFor();await waiting(re,2);await page.unroute('**/replies');
      await btn(re,'Send reply').click();await re.waitFor({state:'detached'});const now=(await threads())[0].comments;assert.equal(now.length,3);assert.deepEqual([now[2].body,now[2].attachments.map(a=>a.name)],['',['image.png','voice.mp3']]);
      await seen(card,'image.png');await plays(card,'audio','voice.mp3');
      // Something that only claims to be a picture is refused, and the message stays.
      await btn(card,'Reply').click();await area.fill('Look');await pick(re,{name:'fake.png',mimeType:'image/png',buffer:Buffer.from('<svg onload=alert(1)>')},'wave.gif');await btn(re,'Send reply').click();await page.getByText(/fake\.png.*can’t be attached/).first().waitFor();await waiting(re,2);
      assert.equal(await area.inputValue(),'Look');await btn(re,'Remove fake.png').click();await waiting(re,1);await page.keyboard.press('Tab');await area.focus();await page.keyboard.press((process.platform==='darwin'?'Meta':'Control')+'+Enter');await seen(card,'wave.gif');assert.equal((await threads())[0].comments.length,4);
      // It is all there after a reload, and a file this browser cannot play says so.
      await page.route('**/attachments/'+t.comments[0].attachments[2].id+'*',r=>r.fulfill({status:200,contentType:'audio/mp4',body:'nothing to hear'}));await page.reload();await seen(card,'chart.png');await seen(card,'wave.gif');await card.getByText(/can’t play this file/).waitFor();await card.getByRole('link',{name:'Download voice.m4a'}).waitFor();await fits();await snap('discussion');
    }
    // On the document: a comment on a passage, and a reply, by the author or a guest with a share link.
    await page.goto(guest?share:url+'/d/'+doc);await page.locator('.cm-content').waitFor();const had=(await call('docs/'+doc+'/feedback')).threads.length;
    await page.locator('.cm-line',{hasText:'4.75'}).dblclick();if(touch)await btn(page,'Comment').first().click();else await page.keyboard.press((process.platform==='darwin'?'Meta':'Control')+'+Alt+KeyM');
    const draft=page.locator('.card.draft');if(guest)await draft.getByLabel('Your name').fill('Ada').catch(()=>{});await pick(draft,'tide.webp','screen.webm');await waiting(draft,2);await draft.scrollIntoViewIfNeeded();await snap('comment');await btn(draft,'Comment').click();
    const c=await until(async()=>(await call('docs/'+doc+'/feedback')).threads[had],'the comment');assert.deepEqual(c.comments[0].attachments.map(a=>a.type),['image/webp','video/webm']);await draft.waitFor({state:'detached'});
    if(touch)await page.locator('button[aria-label="Feedback"]').click();
    const it=page.locator('.card[data-id="'+c.id+'"]').last();await it.waitFor();if(!(await it.evaluate(e=>e.classList.contains('on')))){await it.getByText('2 files',{exact:true}).waitFor();await it.click();}
    const on=page.locator('.card.on[data-id="'+c.id+'"]').first();await seen(on,'tide.webp');if(guest)await btn(on,'Load screen.webm').click();await plays(on,'video','screen.webm');
    const word=at=>at.locator('button',{hasText:/^Reply$/});await word(on).click();await pick(on.locator('.reply'),'voice.wav');await waiting(on,1);await word(on.locator('.reply')).click();
    await until(async()=>(await call('docs/'+doc+'/feedback')).threads[had].comments.length===2,'the reply');if(guest)await btn(on,'Load voice.wav').click();await plays(on,'audio','voice.wav');await on.scrollIntoViewIfNeeded();await snap('document');await fits();
    if(guest){const [d]=await Promise.all([page.waitForEvent('download'),(async()=>{await btn(on,'Open tide.webp').click();await page.getByRole('link',{name:'Download tide.webp'}).click()})()]);assert.equal(d.suggestedFilename(),'tide.webp');assert(readFileSync(await d.path()).equals(readFileSync(file('tide.webp'))));}
    assert.deepEqual(errors,[],name);
  }catch(e){await snap('failure');throw new Error(name+': '+e.stack)}finally{await browser.close()}
};
const [a,b]=links.split(' '),desk={width:1360,height:920},phone={width:375,height:780};
const done=await Promise.allSettled([
  run(a,{name:'desk',view:desk,scheme:'light',place:places[0]}),
  run(b,{name:'phone',view:phone,scheme:'dark',touch:true,place:places[1]}),
  run('',{name:'guest',view:desk,scheme:'dark',place:places[2],guest:true}),
  run('',{name:'guest-phone',view:phone,scheme:'light',touch:true,place:places[3],guest:true})]);
const bad=done.filter(x=>x.status==='rejected');for(const x of bad)console.error(x.reason.message);process.exit(bad.length?1:0);
