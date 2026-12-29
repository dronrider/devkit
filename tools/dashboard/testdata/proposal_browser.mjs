import { createRequire } from 'node:module';
import assert from 'node:assert/strict';
const { chromium } = createRequire(import.meta.url)('playwright');
const [base, executablePath, token, sid] = process.argv.slice(2);
const browser = await chromium.launch({ executablePath, headless: true });
const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
await context.addInitScript(() => {
  for (const [key, ms] of Object.entries({ ask: 250, groom: 250, pulse: 250 }))
    localStorage.setItem("devkit.poll." + key, String(ms));
});

try {
  assert.equal((await context.request.post(base+'/api/login',{data:{token}})).status(),200);
  // Потеря подтверждения не разрешает автоматическую повторную отправку.
  const probe = await browser.newContext({ storageState: await context.storageState() });
  try {
    const tab = await probe.newPage();
    let attempts = 0;
    const refused = 'Клиент не подтвердил приём выбора';
    await tab.route('**/say', route => {
      attempts++;
      return route.fulfill({ status: 502, json: { refused } });
    });
    await tab.goto(base+'/#demo/chat/'+sid);
    await tab.getByRole('button',{name:'По рекомендации',exact:true}).click();
    const held = tab.locator('.m-local.m-held').filter({hasText:refused});
    await held.waitFor({timeout:5000});
    await tab.reload();
    await held.waitFor({timeout:5000});
    await tab.evaluate(() => window.dispatchEvent(new Event('online')));
    await held.getByText('доставка не подтверждена', {exact:true}).waitFor({timeout:5000});
    assert.equal(attempts,1);
  } finally {
    await probe.close();
  }
  const page=await context.newPage(); const sent=[];
  page.on('request',(r)=>{ if(r.method()==='POST' && r.url().endsWith('/say')) sent.push(r.postDataJSON()); });
  await page.goto(base+'/#demo/chat/'+sid);
  const first = () => page.getByLabel('Подтвердить разбор XR-4', {exact:true});
  const second = () => page.getByLabel('Подтвердить разбор XR-5', {exact:true});
  await first().waitFor(); await second().waitFor();
  assert.equal(await page.locator('.askfb input.caskpick').count(),2);
  assert.equal(await first().isChecked(),true); assert.equal(await second().isChecked(),true);
  await page.getByRole('button',{name:'По рекомендации',exact:true}).waitFor();
  await page.locator('.askfb').filter({hasText:'Удалить устаревший фрагмент и лишнее.'}).waitFor();
  await page.locator('.askfb').getByText('Состав разбора',{exact:true}).first().waitFor();
  assert.equal(await page.locator('.askfb li').filter({hasText:'Удалить материал'}).count(),3,'потеряны операции всего Ask');
  await page.locator('.askfb a[href="#demo/draft/XR-4"]').waitFor();
  assert.equal(await page.locator('.askfb a[href*="/prepared/"]').count(),0,'операции показаны ссылками задач');
  // Свободный текст остаётся обсуждением даже при ранее отмеченном согласии.
  await first().check();
  const ta=page.locator('textarea.csay'); await ta.fill('почему такой исход?');
  await page.reload(); await first().waitFor(); assert.equal(await ta.inputValue(),'почему такой исход?');
  let response=page.waitForResponse(r=>r.url().endsWith('/say') && r.request().method()==='POST');
  await page.getByRole('button',{name:'Выбрать и обсудить',exact:true}).click();
  { const reply = await response; assert.equal(reply.status(),200,await reply.text()); }
  assert.equal(sent[0].proposal.mode,'comment'); assert.equal(sent[0].proposal.decisions.length,0);
  let view=await (await context.request.get(base+'/__proposal')).json();
  assert.ok(view.state.proposals.every(p=>!p.status));
  await page.reload(); await first().waitFor(); assert.equal(await first().isChecked(),false);
  await first().check(); await second().check();
  await page.reload(); await first().waitFor();
  assert.equal(await first().isChecked(),true); assert.equal(await second().isChecked(),true);
  assert.equal((await context.request.get(base+'/__delivery?mode=break')).status(),200);
  response=page.waitForResponse(r=>r.url().endsWith('/say') && r.request().method()==='POST');
  await page.getByRole('button',{name:'По рекомендации',exact:true}).click(); assert.equal((await response).status(),502);
  const failed=page.locator('.m-local').filter({hasText:'Подтверждение разбора'});
  await failed.getByText(/доставка агенту/).waitFor();
  assert.equal(await failed.locator('details').count(),0);
  const attempt=sent.at(-1);
  assert.equal(attempt.text,'');
  const answer=attempt.proposal;
  assert.equal(answer.decisions.length,3);
  assert.ok(answer.snapshots.every(s=>s.revision>0));
  view=await (await context.request.get(base+'/__proposal')).json();
  assert.ok(view.state.proposals.every(p=>p.status==='accepted')); assert.equal(view.state.state,'history');
  view=await (await context.request.get(base+'/__proposal?id=XR-5')).json();
  assert.equal(view.state.proposals[0].status,'accepted'); assert.equal(view.state.state,'history');
  assert.equal((await context.request.get(base+'/__delivery?mode=restore')).status(),200);
  let accepted;
  let interrupted=0;
  await page.route('**/say',async route=>{
    if(++interrupted===2) {
      const upstream=await route.fetch();
      accepted={status:upstream.status(),body:await upstream.json()};
    }
    await route.abort('internetdisconnected');
  },{times:2});
  await page.reload(); await page.locator('textarea.csay').waitFor();
  for(const reachedServer of [false,true]) {
    const lost=page.waitForEvent('requestfailed',request=>request.url().endsWith('/say'));
    await page.evaluate(()=>window.dispatchEvent(new Event('online')));
    await lost;
    await failed.getByText('доставка не подтверждена',{exact:true}).waitFor();
    assert.equal(Boolean(accepted),reachedServer);
    assert.equal(sent.at(-1).msg_id,attempt.msg_id);
    assert.deepEqual(sent.at(-1).proposal,attempt.proposal);
    assert.equal(await page.getByText('Ответ по разбору доставлен',{exact:true}).count(),0);
  }
  response=page.waitForResponse(r=>r.url().endsWith('/say') && r.request().method()==='POST' && r.status()===200);
  await page.evaluate(()=>window.dispatchEvent(new Event('online')));
  const applied=await response;
  assert.equal(sent.at(-1).msg_id,attempt.msg_id);
  assert.deepEqual(sent.at(-1).proposal,attempt.proposal);
  const duplicate=await applied.json();
  assert.equal(duplicate.way,'dup');
  assert.equal(duplicate.was,'ask');
  assert.equal(accepted.status,200);
  const {wire}=accepted.body;
  const receipt=JSON.parse(wire.slice('Ответ панели обработан taskctl: '.length));
  assert.deepEqual(receipt.proposal.decisions,answer.decisions);
  assert.deepEqual(receipt.proposal.snapshots,answer.snapshots);
  await page.getByText('Ответ по разбору доставлен',{exact:true}).waitFor();
  await failed.waitFor({state:'detached'});
  view=await (await context.request.get(base+'/__proposal')).json();
  assert.ok(view.state.proposals.every(p=>p.status==='accepted'));
  await page.reload();
  await page.locator('.msg.me').getByText('почему такой исход?',{exact:true}).waitFor();
  const history=await context.request.get(base+'/api/projects/demo/sessions/'+sid);
  assert.equal(history.status(),200);
  const confirmation=(await history.json()).items.find(item=>item.wire===wire);
  assert.ok(confirmation?.key,'в истории нет канонической квитанции');
  assert.ok(confirmation.proposal);
  assert.equal(confirmation.text || '','');
  assert.equal(await page.locator('[data-message-key="'+confirmation.key+'"]').count(),0,'служебная квитанция оставила пустую строку');
  assert.equal(await page.getByText('Решения по разбору',{exact:true}).count(),0);
  assert.equal(await page.locator('.m-local').count(),0);

  const pendingKey='devkit.chat.pend.demo/'+sid;
  await page.evaluate(({key,proposal,wire})=>{
    const born=Date.now()-120000;
    const common={text:'',proposal,born,since:born,why:'дошло ли, неизвестно'};
    localStorage.setItem(key,JSON.stringify([
      {...common,id:'legacy-success',wire,state:'held'},
      {...common,id:'legacy-unknown',wire:'',state:'held'},
      {...common,id:'in-flight',wire:'',state:'wait'},
    ]));
  },{key:pendingKey,proposal:answer,wire});
  const beforeReload=sent.length;
  await page.reload();
  await page.waitForFunction(()=>document.querySelectorAll('.m-local.m-held').length===2);
  for(const pending of await page.locator('.m-local').all()) {
    await pending.getByText('Подтверждение разбора',{exact:true}).waitFor();
    await pending.getByText('доставка не подтверждена',{exact:true}).waitFor();
    assert.equal(await pending.getByText('не доставлено',{exact:true}).count(),0);
    assert.equal(await pending.locator('details').count(),0);
  }
  assert.equal(await page.evaluate(key=>JSON.parse(localStorage.getItem(key)).some(row=>row.id==='legacy-success'),pendingKey),false);
  assert.equal(sent.length,beforeReload);
  assert.equal(await page.locator('.askresume').count(),0);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
  console.log(JSON.stringify({comment:true,refresh:true,whole:true,retry:true,conclusion:true,cleanDelivery:true,networkRetry:true,unknown:true,taskLinks:0,mobile:390}));
} finally { await context.close(); await browser.close(); }
