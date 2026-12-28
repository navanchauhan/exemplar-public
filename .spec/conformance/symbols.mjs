// External browser only. No application imports or private editor state.
import { createRequire } from 'node:module';
import path from 'node:path';
import { mkdirSync } from 'node:fs';
import { strict as assert } from 'node:assert';
const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve('playwright-core', {
  paths: [process.env.PLAYWRIGHT_ROOT || process.cwd(), path.join(process.cwd(), 'ui')]
}));
const { SUT_URL:url, SIGNED_LINKS:links, SYNTHETIC_DOCUMENT:doc, SYNTHETIC_PROJECT:project, SYNTHETIC_OWNER:owner, SYMBOL_SHOTS:shots }=process.env;
const api=async p=>(await fetch(url+'/api/v1/'+p,{headers:{Authorization:'Bearer '+owner}})).json();
const talk='projects/'+project+'/threads';
// Everything the page itself says: words, labels, tooltips, placeholders and characters added by styles.
// The two messages this journey writes are the only emoji expected, so they are taken out first.
const words='Low water 🌊 at six ↩ ❤️',nod='Agreed 👍',written=[words,nod];
const emoji=written=>{
  const bad=/[\p{Extended_Pictographic}\p{Regional_Indicator}](?!\uFE0E)|\uFE0F/u,out=[],see=(t,where)=>{for(const w of written)t=t?.replaceAll(w,'');if(t&&bad.test(t))out.push(where+': '+t.trim().slice(0,60))};
  const walk=document.createTreeWalker(document.body,NodeFilter.SHOW_TEXT);
  while(walk.nextNode()){const p=walk.currentNode.parentElement;if(!p.closest('script,style'))see(walk.currentNode.data,p.tagName);}
  for(const e of document.querySelectorAll('*')){for(const a of ['title','aria-label','placeholder','alt','data-hint','value'])see(e.getAttribute(a),a);for(const w of ['::before','::after'])see(getComputedStyle(e,w).content,w);}
  return out;
};
const run=async(link,{name,platform,view,scheme,hint,small,mod})=>{
  const browser=await chromium.launch({channel:process.env.CHROME_CHANNEL||'chrome',headless:true});
  const page=await browser.newPage({viewport:view,colorScheme:scheme,serviceWorkers:'block'}),errors=[];
  page.on('pageerror',e=>errors.push(e.message));page.setDefaultTimeout(6500);
  await page.addInitScript(p=>Object.defineProperty(Navigator.prototype,'platform',{get:()=>p}),platform);
  const btn=n=>page.getByRole('button',{name:n,exact:true}),field=n=>page.getByLabel(n,{exact:true});
  const snap=async what=>{if(shots){mkdirSync(shots,{recursive:true});await page.screenshot({path:path.join(shots,name+'-'+what+'.png'),animations:'disabled'});}};
  const plain=async where=>assert.deepEqual(await page.evaluate(emoji,written),[],name+' '+where);
  const hints=async()=>(await page.locator('kbd').allInnerTexts()).map(t=>t.trim());
  try{
    await page.goto(link);await btn('Sign in').click();await page.waitForURL(u=>!u.pathname.startsWith('/auth'));
    for(const p of ['/','/inbox','/collections','/settings','/orders']){await page.goto(url+p);await page.waitForTimeout(350);await plain(p);}
    await page.goto(url+'/d/'+doc);await page.locator('.cm-content').waitFor();
    // The editor's own keys still work, and every hint in the list of shortcuts is plain.
    await page.locator('.cm-content').click();await page.keyboard.press(mod+'+Enter');await btn('Back to writing').waitFor();
    let sheet;for(let i=0;i<60&&!sheet;i++){for(const f of page.frames())if(/\/r\//.test(f.url())&&await f.locator('.footnote-backref').count().catch(()=>0))sheet=f;if(!sheet)await page.waitForTimeout(100);}
    assert(sheet,'no preview');assert.deepEqual(await sheet.evaluate(emoji,written),[],name+' preview');
    await btn('Back to writing').click();await page.locator('.cm-content').waitFor();
    await btn('More').click();await plain('menu');await page.getByRole('menuitem',{name:'Keyboard shortcuts',exact:true}).click();
    assert((await hints()).includes(hint),name+' shortcuts: '+await hints());await plain('shortcuts');await snap('shortcuts');await page.keyboard.press('Escape');
    // The discussion's message box. Return alone is a new line, and the keys in the hint send.
    await page.goto(url+'/collections/'+project);const box=field('Message');await box.click();await box.pressSequentially('First line');
    await page.keyboard.press('Enter');await box.pressSequentially('second line');
    assert.deepEqual(await hints(),[hint],name+' composer');await plain('composer');await snap('composer');
    const before=(await api(talk)).threads.length;assert.equal(await box.inputValue(),'First line\nsecond line');
    // What people write is left alone.
    await box.fill(words);await page.keyboard.press(mod+'+Enter');for(let i=0;i<60&&await box.inputValue();i++)await page.waitForTimeout(100);
    const now=(await api(talk)).threads;assert.equal(now.length,before+1);assert.equal(now.at(-1).comments[0].body,words);assert.equal(await box.inputValue(),'');
    const card=page.locator('article[data-id="'+now.at(-1).id+'"]');await card.getByText(words,{exact:true}).waitFor();await card.getByRole('button',{name:'Reply',exact:true}).click();
    await card.getByLabel('Reply',{exact:true}).fill(nod);await page.keyboard.press(mod+'+Enter');await card.getByText(nod,{exact:true}).waitFor();await snap('discussion');
    // A comment on the document.
    if(!small){await page.goto(url+'/d/'+doc);await page.locator('.cm-content').waitFor();await page.locator('.cm-line',{hasText:'4.75'}).dblclick();await page.keyboard.press(mod+'+Alt+KeyM');
      await field('Your comment').fill('Which clock?');assert((await hints()).includes(hint),name+' comment: '+await hints());await plain('comment');await snap('comment');
      await page.keyboard.press(mod+'+Enter');await page.getByText('Which clock?',{exact:true}).first().waitFor();}
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,name+' overflow');assert.deepEqual(errors,[],name);
  }catch(e){await snap('failure');throw e}finally{await browser.close()}
};
const [a,b,c]=links.split(' '),desk={width:1360,height:920},phone={width:375,height:780};
await run(a,{name:'mac',platform:'MacIntel',view:desk,scheme:'light',hint:'⌘⏎',mod:'Meta'});
await run(b,{name:'phone',platform:'iPhone',view:phone,scheme:'dark',hint:'⌘⏎',mod:'Meta',small:true});
await run(c,{name:'other',platform:'Win32',view:desk,scheme:'dark',hint:'Ctrl+Enter',mod:'Control'});
