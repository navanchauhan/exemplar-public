// External browser only. From a work order to the exact files submitted with it, before anything is decided.
import { createRequire } from 'node:module';
import path from 'node:path';
import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync } from 'node:fs';
import { strict as assert } from 'node:assert';
const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve('playwright-core', { paths: [process.env.PLAYWRIGHT_ROOT || process.cwd(), path.join(process.cwd(), 'ui')] }));
const { SUT_URL:url, SIGNED_LINKS:links, SHOTS:shots }=process.env, at=JSON.parse(process.env.SYNTHETIC_PLACE), sha=b=>createHash('sha256').update(b).digest('hex');
const run=async(link,{name,size,scheme,touch,guest})=>{
  const browser=await chromium.launch({channel:process.env.CHROME_CHANNEL||'chrome',headless:true}),errors=[],asked=[];
  const context=await browser.newContext({viewport:size,colorScheme:scheme,serviceWorkers:'block',hasTouch:!!touch,isMobile:!!touch,acceptDownloads:true}),page=await context.newPage();page.setDefaultTimeout(8000);page.on('pageerror',e=>errors.push(e.stack));page.on('request',r=>asked.push(r.url()));page.on('dialog',d=>{errors.push('a dialog opened: '+d.message());d.dismiss()});
  const snap=async what=>{if(shots){mkdirSync(shots,{recursive:true});await page.screenshot({path:path.join(shots,name+'-'+what+'.png'),animations:'disabled'})}};
  const btn=(n,p=page)=>p.getByRole('button',{name:n,exact:true}),fits=async where=>assert.deepEqual(await page.evaluate(()=>[document.scrollingElement.scrollWidth>innerWidth?'page':'',...[...document.querySelectorAll('dialog[open], dialog[open] .dialog-in, dialog[open] .bar')].filter(e=>e.scrollWidth>e.clientWidth+1||e.getBoundingClientRect().right>innerWidth+1).map(e=>e.className)].filter(Boolean)),[],name+' '+where+' slides sideways');
  try{
    await page.goto(link);
    if(!guest){await btn('Sign in').click();await page.waitForURL(u=>!u.pathname.startsWith('/auth'));await page.goto(url+'/orders/'+at.order);await snap('order');await page.getByRole('link',{name:'Review proposal',exact:true}).click();await page.waitForURL(u=>u.search.includes(at.proposal));}
    else await page.locator('.card').filter({hasText:'The finished rule.',visible:true}).first().click();
    const card=page.locator('.card.on').filter({visible:true}).last();await card.waitFor();await snap('card');
    assert.equal(await card.getByRole('button',{name:/gone\.txt/}).count(),0,name+' offers a removed file');await card.getByText('Removes').first().waitFor();
    for(const f of at.files){
      const b=btn((f.op==='add'?'Adds ':'Changes ')+f.path,card);await b.click();const dlg=page.getByRole('dialog',{name:f.path,exact:true});await dlg.waitFor();
      await dlg.getByText(f.sha256).waitFor();const words=dlg.locator('pre');
      if(f.text==null){await dlg.getByText('This file is not text.',{exact:false}).waitFor();assert.equal(await words.count(),0)}else{await words.waitFor();assert.equal(await words.evaluate(e=>e.textContent),f.text,name+' '+f.path);assert.equal(await words.locator('*').count(),0,'markup became elements')}
      await fits(f.path);await snap(f.path.replace(/\W+/g,'-'));
      const [d]=await Promise.all([page.waitForEvent('download'),btn('Download',dlg).click()]);assert.equal(sha(readFileSync(await d.path())),f.sha256,name+' downloaded other bytes');assert.equal(d.suggestedFilename(),f.path.split('/').pop());
      if(f.was!=null){await dlg.getByRole('tab',{name:'As it is now'}).click();await dlg.locator('pre',{hasText:f.was.trim()}).waitFor();await dlg.getByRole('tab',{name:'With this change'}).click();await dlg.locator('pre',{hasText:f.text.trim()}).waitFor()}
      else assert.equal(await dlg.getByRole('tab').count(),0);
      await page.keyboard.press('Escape');await dlg.waitFor({state:'detached'});assert(await b.evaluate(e=>e===document.activeElement),name+' focus was lost after '+f.path);
    }
    assert(!asked.some(u=>u.includes('nowhere.invalid')),name+' asked for something named in a file');assert.deepEqual(errors,[]);
  }catch(e){await snap('failure').catch(()=>{});throw new Error(name+': '+e.stack)}finally{await browser.close()}
};
const [a,b]=links.split(' ');
const done=await Promise.allSettled([run(a,{name:'desk',size:{width:1360,height:860},scheme:'light'}),run(b,{name:'phone',size:{width:402,height:760},scheme:'dark',touch:true}),run(at.guest,{name:'guest',size:{width:1440,height:860},scheme:'light',guest:true})]);
const bad=done.filter(x=>x.status==='rejected');for(const x of bad)console.error(x.reason.message);process.exit(bad.length?1:0);
