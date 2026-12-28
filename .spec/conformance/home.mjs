// External browser only. From a document to its collection and back, and the homepage drawn on the collection's page.
import { createRequire } from 'node:module';
import path from 'node:path';
import { mkdirSync } from 'node:fs';
import { strict as assert } from 'node:assert';
const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve('playwright-core', {
  paths: [process.env.PLAYWRIGHT_ROOT || process.cwd(), path.join(process.cwd(), 'ui')]
}));
const { SUT_URL:url, SIGNED_LINKS:links, SYNTHETIC_OWNER:owner, HOME_SHOTS:shots }=process.env, places=JSON.parse(process.env.SYNTHETIC_PLACES);
const call=async(p,method='GET',body)=>{const r=await fetch(url+'/api/v1/'+p,{method,headers:{Authorization:'Bearer '+owner,...(body&&{'Content-Type':'application/json'})},body:body&&JSON.stringify(body)});assert(r.ok,method+' '+p+' '+r.status);return r.status===204?null:r.json();};
const until=async(f,what,ms=8000)=>{for(const end=Date.now()+ms;Date.now()<end;){const v=await f().catch(()=>null);if(v)return v;await new Promise(r=>setTimeout(r,80));}throw new Error('waited for '+what);};
const run=async(link,{name,view,scheme,touch,at})=>{
  const browser=await chromium.launch({channel:process.env.CHROME_CHANNEL||'chrome',headless:true});
  const context=await browser.newContext({viewport:view,colorScheme:scheme,serviceWorkers:'block',hasTouch:!!touch,isMobile:!!touch}),page=await context.newPage(),errors=[];
  page.on('pageerror',e=>errors.push(e.stack));page.setDefaultTimeout(7000);
  const snap=async what=>{if(shots){mkdirSync(shots,{recursive:true});await page.waitForTimeout(250);await page.screenshot({path:path.join(shots,name+'-'+what+'.png'),animations:'disabled'});}};
  const to=(n,p=page)=>p.getByRole('link',{name:n,exact:true}),btn=n=>page.getByRole('button',{name:n,exact:true}),head=n=>page.getByRole('heading',{name:n,exact:true,level:1});
  const fits=async()=>assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth&&[...document.querySelectorAll('.workspace')].every(e=>e.scrollWidth<=e.clientWidth)),true,name+' overflow');
  // The frame that holds these words, however it is built.
  const drawn=(words)=>until(async()=>{for(const f of page.frames())if(f!==page.mainFrame()&&(await f.locator('body').innerText({timeout:500}).catch(()=>'')).includes(words))return f},'a page with '+words);
  const open=async d=>{await page.goto(url+'/d/'+d);await page.locator('.cm-content').waitFor();};
  // Clear of every other control, on the screen, and big enough for a finger.
  const clear=async(l,what)=>{const b=await l.boundingBox();assert(b&&b.x>=0&&b.y>=0&&b.x+b.width<=view.width&&b.y+b.height<=view.height,name+' '+what+' off the screen');assert(b.height>=(touch?40:24),name+' '+what+' is '+b.height+' high');
    for(const o of await page.getByRole('button').all()){const c=await o.boundingBox();if(c&&c.width&&c.height&&await o.isVisible())assert(b.x+b.width<=c.x+1||c.x+c.width<=b.x+1||b.y+b.height<=c.y+1||c.y+c.height<=b.y+1,name+' '+what+' lies over '+await o.getAttribute('aria-label'));}};
  try{
    await page.goto(link);await btn('Sign in').click();await page.waitForURL(u=>!u.pathname.startsWith('/auth'));
    // A blank page and a loose document name no collection.
    await page.goto(url+'/');await page.locator('.cm-content').waitFor();await page.waitForTimeout(500);assert.equal(await page.locator('a[href^="/collections/"]').count(),0);
    await open(at.loose);await page.waitForTimeout(500);assert.equal(await page.locator('a[href^="/collections/"]').count(),0,name+' loose');
    // Filed in one project and listed by another's brief: only where it is filed is named.
    await open(at.doc);const up=to('Tidal work');await up.waitFor();assert.equal(await up.getAttribute('href'),'/collections/'+at.project);assert.equal(await page.locator('a[href^="/collections/"]').count(),1);assert.equal(await page.getByText('Other brief').count(),0);await clear(up,'link');await fits();await snap('document');
    // Words typed just before are kept, and going back returns to them.
    await page.locator('.cm-line',{hasText:'4.75'}).click();await page.keyboard.press('End');await page.keyboard.type(' Kept words.');if(!touch)await page.mouse.move(300,300,{steps:4});await up.click();await page.waitForURL(url+'/collections/'+at.project);await head('Tidal work').waitFor();
    await until(async()=>(await call('docs/'+at.doc)).text.includes('4.75 hours. Kept words.'),'the last words to be saved');
    await page.goBack();await page.waitForURL(url+'/d/'+at.doc);await page.locator('.cm-line',{hasText:'Kept words.'}).waitFor();await page.locator('.cm-content').click();await page.keyboard.press('ControlOrMeta+z');await page.locator('.cm-line',{hasText:'Kept words.'}).waitFor({state:'detached'});
    await until(async()=>!(await call('docs/'+at.doc)).text.includes('Kept words.'),'undo to be saved');await to('Tidal work').click();
    // The homepage is drawn there, figure and all, without its title a second time, and the page scrolls as one.
    let f=await drawn('Front words.');await until(async()=>(await f.locator('#said').innerText())==='work none, session none','the figure');await until(async()=>f.locator('#bars').isVisible(),'the bars');
    assert.equal(await head('Tidal work').count(),1);assert.equal(await f.getByRole('heading',{name:'Tidal work',exact:true}).isVisible(),false,name+' says its name twice');
    const whole=async()=>{const [need,has]=await f.evaluate(()=>[document.documentElement.scrollHeight,innerHeight]);return need<=has+1&&has>900;};await until(whole,'the whole homepage');assert.equal(await f.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,name+' homepage too wide');
    await fits();await snap('project');
    // Everything the page had is still there.
    await btn('Edit brief').waitFor();await page.getByRole('heading',{name:'Brief',exact:true}).waitFor();await page.getByLabel('Message',{exact:true}).waitFor();const row=page.getByRole('listitem').filter({hasText:'Homepage'});assert.equal(await row.count(),1);await btn('Options for Tidal work').waitFor();
    // A newer version takes its place without a reload.
    const was=await call('docs/'+at.home);await call('docs/'+at.home+'/content','PUT',{text:was.text.replace('Front words.','Newer words.'),base_version:was.version});await page.waitForTimeout(300);await page.evaluate(()=>dispatchEvent(new Event('focus')));f=await drawn('Newer words.');await until(whole,'the newer homepage');assert.equal(page.url(),url+'/collections/'+at.project);
    // A link in it opens that document, and it opens in the editor.
    await f.getByText('Read the study').click();await page.waitForURL(url+'/d/'+at.doc);await page.goBack();await to('Edit homepage').click();await page.waitForURL(url+'/d/'+at.home);await page.locator('.cm-content').waitFor();await to('Tidal work').waitFor();
    // Opened at a discussion, that is what shows, once the homepage has drawn.
    // The homepage comes late here, to a window tall enough to have shown the discussion without moving.
    const tall=touch?view.height:1700;await page.setViewportSize({...view,height:tall});await page.route('**/render',async r=>{await new Promise(d=>setTimeout(d,1200));await r.continue()});
    await page.goto(url+'/collections/'+at.project+'?thread='+at.thread);await page.locator('article[data-id="'+at.thread+'"]').waitFor();assert.equal(page.frames().length,1);f=await drawn('Newer words.');await until(()=>f.evaluate(()=>innerHeight>900),'the homepage');const talk=page.locator('article[data-id="'+at.thread+'"]');
    await until(async()=>{const b=await talk.boundingBox();return b&&b.y>=0&&b.y<tall-40},'the discussion in view');await page.waitForTimeout(600);const b=await talk.boundingBox();assert(b.y>=0&&b.y<tall-40,name+' discussion moved away to '+b.y);await page.unroute('**/render');await page.setViewportSize(view);
    // No brief, nothing asked for. An empty homepage says so.
    await open(at.leaf);await to('Loose leaves').click();await page.waitForURL(url+'/collections/'+at.plain);await head('Loose leaves').waitFor();await page.getByText('The homepage is empty.',{exact:true}).waitFor();await to('Edit homepage').waitFor();assert.equal(await page.getByRole('heading',{name:'Brief',exact:true}).count(),0);
    // Filing it somewhere else changes the link, however long the name is.
    await open(at.leaf);await to('Loose leaves').waitFor();await btn('More').click();await page.getByRole('menuitem',{name:'Move…',exact:true}).click();await page.getByRole('dialog').getByRole('button',{name:at.long,exact:true}).click();
    const far=to(at.long);await far.waitFor();assert.equal(await to('Loose leaves').count(),0);await page.waitForTimeout(300);await clear(far,'long name');await fits();await snap('long');
    // In the trash it names none, and the project offers a new homepage.
    await call('docs/'+at.home,'DELETE');await open(at.home).catch(()=>{});await page.getByText('This document is in the trash.').waitFor();assert.equal(await page.locator('a[href^="/collections/"]').count(),0);
    await page.goto(url+'/collections/'+at.project);await btn('Write a homepage').waitFor();assert.equal(page.frames().length,1);
    // A share link learns nothing, on the page or in what it is sent.
    const other=await browser.newContext({viewport:view,colorScheme:scheme,serviceWorkers:'block'}),guest=await other.newPage(),sent=[];guest.on('response',r=>{if(/\/api\//.test(r.url())&&!/events/.test(r.url()))sent.push(r.text().catch(()=>''));});
    await guest.goto(at.share);await guest.locator('.cm-content').waitFor();await guest.waitForTimeout(700);assert.equal(await guest.locator('a[href*="collections"]').count(),0);const all=(await Promise.all(sent)).join('\n')+await guest.content();assert(sent.length&&!all.includes('Tidal work')&&!all.includes(at.project),name+' a share link learned where the document is filed');
    assert.deepEqual(errors,[],name+' '+errors);
  }catch(e){await snap('failure');throw new Error(name+': '+e.stack)}finally{await browser.close()}
};
const [a,b]=links.split(' ');
const done=await Promise.allSettled([run(a,{name:'desk',view:{width:1360,height:920},scheme:'light',at:places[0]}),run(b,{name:'phone',view:{width:375,height:780},scheme:'dark',touch:true,at:places[1]})]);
const bad=done.filter(x=>x.status==='rejected');for(const x of bad)console.error(x.reason.message);process.exit(bad.length?1:0);
