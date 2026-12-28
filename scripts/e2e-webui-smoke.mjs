#!/usr/bin/env node
/**
 * Nisoo WebUI 真实无头浏览器冒烟回归 + 可选实机截图脚本
 * 复用系统 Chrome 与全局 Playwright，不下载任何新浏览器。
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, '..');

function parseArgs(argv) {
  const opts = {
    url: process.env.ERDAI_E2E_URL || 'http://127.0.0.1:8080',
    token: process.env.ERDAI_E2E_TOKEN || '',
    captureScreenshots: false,
    chromePath: process.env.ERDAI_CHROME_PATH || '',
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === '--url' && argv[i + 1]) {
      opts.url = argv[++i];
    } else if (arg === '--token' && argv[i + 1]) {
      opts.token = argv[++i];
    } else if (arg === '--chrome' && argv[i + 1]) {
      opts.chromePath = argv[++i];
    } else if (arg === '--capture-screenshots') {
      opts.captureScreenshots = true;
    }
  }
  return opts;
}

async function loadPlaywright() {
  for (const pkg of ['playwright', 'playwright-core']) {
    try {
      const mod = await import(pkg);
      return mod.default || mod;
    } catch {
      // try next candidate
    }
  }
  const globalCandidates = [
    process.env.PLAYWRIGHT_MODULE_PATH || '',
    '/tmp/pw-e2e/node_modules/playwright-core/index.mjs',
    'D:/Nodejs/node_global/node_modules/playwright/index.mjs',
    'C:/Program Files/nodejs/node_modules/playwright/index.mjs',
    path.join(process.env.APPDATA || '', 'npm/node_modules/playwright/index.mjs'),
  ];
  for (const candidate of globalCandidates) {
    if (candidate && fs.existsSync(candidate)) {
      const mod = await import(pathToFileURL(candidate).href);
      return mod.default || mod;
    }
  }
  throw new Error('Playwright module not found locally or in global node_modules');
}

function findChromeExecutable(explicitPath) {
  if (explicitPath && fs.existsSync(explicitPath)) return explicitPath;
  const candidates = [
    'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
    'C:\\Program Files (x86)\\Google\\Chrome\\Application\\chrome.exe',
    'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe',
    '/usr/bin/google-chrome',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
  ];
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) return candidate;
  }
  return undefined;
}

function assert(cond, message) {
  if (!cond) {
    throw new Error(`E2E assertion failed: ${message}`);
  }
}

async function maybeLogin(page, token) {
  await page.waitForLoadState('networkidle').catch(() => {});
  const passwordInput = page.locator('input[type="password"], input[placeholder*="口令"], input[placeholder*="Token"]');
  if (await passwordInput.count()) {
    assert(Boolean(token), 'login form detected but --token / ERDAI_E2E_TOKEN was not provided');
    await passwordInput.first().fill(token);
    const submitBtn = page.locator('button[type="submit"]');
    if (await submitBtn.count()) {
      await submitBtn.first().click();
    } else {
      await passwordInput.first().press('Enter');
    }
    await page.waitForTimeout(800);
  }
}

async function checkRouting(page, baseUrl) {
  await page.goto(`${baseUrl}/?admin=1&view=models&section=routing`);
  const edit = page.getByRole('button', {name:'编辑控制', exact:true});
  const dialog = page.getByRole('dialog', {name:'编辑全局路由控制'});
  const button = name => dialog.getByRole('button', {name, exact:true});
  const isWrite = req => req.method() === 'PUT' && req.url().endsWith('/routing/control');
  const writes = [];
  const collect = req => { if (isWrite(req)) writes.push(req.postDataJSON()); };
  page.on('request',collect);
  await edit.click({timeout:6000});
  const mode = dialog.locator('select').filter({has:page.locator('option[value="manual"]')}).first();
  await mode.selectOption('manual',{timeout:5000});
  await page.keyboard.press('Control+s');
  await dialog.getByText('核对即将生效的全局设置').waitFor({timeout:4000});
  assert(!writes.length, 'preview wrote data');
  await button('返回编辑').click();
  await button('预览修改').click();
  const confirm = async (label) => {
    const [res] = await Promise.all([page.waitForResponse(r=>isWrite(r.request()),{timeout:5000}),button(label).click()]);
    assert(res.ok(),`route ${label} ${res.status()}`);
    await dialog.waitFor({state:'hidden',timeout:4000});
    return (await res.json()).data;
  };
  const saved = await confirm('确认保存');
  assert(saved.mode==='manual' && saved.previous.mode==='auto' && writes[0].revision,'missing route versions');
  await edit.click();
  await button('撤销上次路由修改').click({timeout:5000});
  const viewport=page.viewportSize();
  await page.setViewportSize({width:360,height:800});
  await dialog.getByText('撤销后将恢复以下设置').waitFor();
  if (process.env.NISOO_QA_DIR) await page.screenshot({path:path.join(process.env.NISOO_QA_DIR,'routing-undo-360.png')});
  assert(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+2),'route preview overflow');
  const restored = await confirm('确认撤销');
  assert(restored.mode==='auto' && !restored.previous && writes.length===2 && writes[1].undo,'undo did not restore');
  await page.setViewportSize(viewport);
  page.off('request',collect);
  console.log('PASS routing preview, Ctrl+S, revision and undo');
}

async function checkNativeAssistants(page) {
  const viewport = page.viewportSize();
  const endpoint = '/api/v1/system/native-assistants';
  const requests = [];
  const track = req => { if (new URL(req.url()).pathname === endpoint) requests.push(req.method()); };
  page.on('request', track);
  try {
    await page.getByRole('button', { name: '设置', exact: true }).click();
    await page.getByRole('button', { name: '工具连接', exact: true }).click();
    const panel = page.getByRole('region', { name: '原生助手' });
    const check = panel.getByRole('button', { name: '检测连接' });
    await check.waitFor({ timeout: 8000 });
    assert(requests.length && requests.every(method => method === 'GET'), 'opening settings started a CLI');
    const result = page.waitForResponse(resp => new URL(resp.url()).pathname === endpoint && resp.request().method() === 'POST', {timeout:45000});
    await check.click();
    const { data } = await (await result).json();
    for (const item of data.items) console.log(`Native ${item.id} versionRead=${!!item.version} status=${item.status}`);
    assert(data.executionEnabled === false && data.items.length >= 6, 'invalid probe scope');
    await panel.getByRole('button', { name: '重新检测' }).waitFor();
    assert(requests.filter(m => m === 'POST').length === 1, 'duplicate CLI probe');
    for (const item of data.items.filter(i => i.id === 'codex' || i.id === 'dsh')) {
      assert(item.status === 'initialized', `unexpected ${item.id} status: ${item.status}`);
      await panel.getByText(new RegExp(item.version.replaceAll('.', '[.]'))).waitFor();
    }
    assert(await panel.getByText('握手通过').count() === 2, 'connection statuses missing');
    for (const width of [1440, 390, 360]) {
      await page.setViewportSize({ width, height: 800 });
      await panel.scrollIntoViewIfNeeded();
      assert(await panel.evaluate(el => el.scrollWidth <= el.clientWidth + 2 && el.getBoundingClientRect().right <= innerWidth + 2), `native panel overflow at ${width}`);
      if (process.env.NISOO_QA_DIR) await panel.screenshot({ path: path.join(process.env.NISOO_QA_DIR, `native-${width}.png`) });
    }
    console.log('PASS Codex and DSH initialize only, desktop and mobile widths');
  } finally {
    page.off('request', track);
    await page.setViewportSize(viewport);
    await page.getByRole('button', { name: '关闭设置' }).click();
  }
}

async function checkWorkRecords(page, token) {
  const area = page.getByRole('region', { name: '我的事务' });
  const button = name => area.getByRole('button', { name, exact: true });
  const viewport = page.viewportSize();
  const click = async name => {
    const response = page.waitForResponse(r => r.url().endsWith('/api/v1/jobs/workspace') && r.request().method() === 'POST');
    await button(name).click({ timeout: 5000 });
    const res = await response;
    assert(res.ok(), `work ${name} failed: ${res.status()}`);
    return (await res.json()).data;
  };
  await button('新建事务').click();
  await area.getByRole('textbox', { name: '目标', exact: true }).fill('核对项目交付');
  const job = await click('创建事务');
  await area.getByRole('textbox', { name: '成果', exact: true }).fill('private result');
  await area.getByRole('textbox', { name: '下一步', exact: true }).fill('检查文件版本');
  await area.getByLabel('经验候选').fill('private rule');
  await click('保存进度');
  if (process.env.NISOO_TEST_CODEX_SESSION === '1') {
    let previous;
    for (const prompt of ['NISOO_LOCAL_CHECK', 'NISOO_LOCAL_CHECK second']) {
      const block = area.locator('.codex-questions');
      if (!previous) await block.locator('summary').first().click({timeout:6000});
      await block.getByLabel('给 Codex 的问题').fill(prompt);
      assert(await block.locator('input[type=checkbox]:checked').count()===0,'attachments persisted');
      if (previous) await block.getByRole('checkbox',{name:'下一步'}).check();
      await button('预览问题').click();
      const expected=previous ? `${prompt}\n\n【下一步】\n检查文件版本` : prompt;
      assert(await block.locator('.codex-preview').textContent()===expected,'unexpected Codex preview');
      assert(!(await block.innerText()).includes('private result'),'unselected result in Codex request');
      const work = await click('确认发送给 Codex');
      const turn = work.codex.at(-1);
      assert(turn.prompt===expected,'Codex receipt differs from preview');
      assert(turn.state === 'completed' && turn.reply === 'LOCAL_OK',`native turn ${turn.state}`);
      assert(!previous || (previous.thread === turn.thread && previous.turn !== turn.turn),'wrong resumed thread');
      if (!previous && process.env.NISOO_TEST_DSH_SESSION==='1') {
        await block.getByRole('button',{name:'追加到成果草稿'}).click();
        const result=area.getByRole('textbox',{name:'成果',exact:true});
        assert((await result.inputValue())==='private result\n\nLOCAL_OK','draft changed unexpectedly');
        await result.fill('LOCAL_OK');
        await click('保存进度');
        await button('DSH').click();
        const dsh=area.locator('.dsh-questions');
        await dsh.locator('summary').first().click();
        await dsh.getByLabel('给 DSH 的问题').fill('DSH_HANDOFF');
        await dsh.getByRole('checkbox',{name:'成果'}).check();
        await button('预览问题').click();
        const answer=(await click('确认发送给 DSH')).dsh.at(-1);
        assert(answer.state==='completed' && answer.reply==='DSH_OK' && answer.thread && answer.thread!==turn.thread,`DSH ${answer.state}`);
        await dsh.getByLabel('给 DSH 的问题').waitFor();
        await dsh.getByLabel('给 DSH 的问题').fill('DSH_CONTINUE');
        await button('预览问题').click();
        const continued=(await click('确认发送给 DSH')).dsh.at(-1);
        assert(continued.thread===answer.thread && continued.reply==='DSH_OK','DSH failed to resume');
        await dsh.getByLabel('给 DSH 的问题').waitFor();
        if(process.env.NISOO_QA_DIR) await dsh.screenshot({path:path.join(process.env.NISOO_QA_DIR,'dual-dsh.png')});
        await result.fill('private result');
        await click('保存进度');
        await button('Codex').click();
        console.log('PASS selected Codex result to separate DSH session, resume and return to Codex');
      }
      previous = turn;
    }
    const block=area.locator('.codex-questions');
    await block.getByLabel('给 Codex 的问题').waitFor({state:'visible'});
    assert(await block.locator('details[open] p').last().innerText()==='LOCAL_OK','latest reply hidden');
    assert(await block.evaluate(el=>el.scrollWidth<=el.clientWidth+2),'Codex panel overflow');
    await block.getByText('查看原生回执').last().click();
    assert((await block.innerText()).includes(previous.turn),'missing original receipt');
    await block.getByText('查看原生回执').last().click();
    if(process.env.NISOO_QA_DIR) await block.screenshot({path:path.join(process.env.NISOO_QA_DIR,'codex-turns.png')});
    await page.setViewportSize({width:360,height:800});
    assert(await block.evaluate(el=>el.scrollWidth<=el.clientWidth+2 && el.getBoundingClientRect().right<=innerWidth),'Codex panel overflow at 360');
    if(process.env.NISOO_QA_DIR) await block.screenshot({path:path.join(process.env.NISOO_QA_DIR,'codex-mobile.png')});
    await page.setViewportSize(viewport);
    assert(await area.getByPlaceholder('结论、已完成事项或检查结果').inputValue()==='private result','Codex overwrote result');
    if (process.env.NISOO_TEST_CODEX_STOP==='1') {
      await block.getByLabel('给 Codex 的问题').fill('NISOO_LOCAL_CHECK stop');
      await block.getByRole('checkbox',{name:'另开会话'}).check();
      await button('预览问题').click();
      const reply = page.waitForResponse(r=>r.url().endsWith('/api/v1/jobs/workspace') && r.request().method()==='POST' && r.request().postDataJSON().action==='codex_request');
      await button('确认发送给 Codex').click();
      await button('停止本轮').waitFor({state:'visible'});
      const until=Date.now()+15000;
      while (!(await fetch(`http://127.0.0.1:${Number(process.env.NISOO_TEST_LOCAL_PORT)}/waiting`)).ok) {
        assert(Date.now()<until,'local fixture never received stop prompt');
        await new Promise(resolve=>setTimeout(resolve,100));
      }
      await click('停止本轮');
      const stopped = (await (await reply).json()).data.codex.at(-1);
      assert(stopped.state==='local_stopped' && !stopped.reply,'stop did not settle');
      await block.getByText(/本机已停止等待/).waitFor();
      assert(!await block.getByRole('checkbox',{name:'另开会话'}).count(),'stopped thread allowed to resume');
      console.log('PASS stopped an in-flight native question without reusing the interrupted thread');
    }
    await block.locator('summary').first().click();
    console.log('PASS installed Codex two turns, same thread, local Responses fixture');
  }
  const second = await page.context().browser().newContext({viewport:{width:390,height:844}});
  try {
    const other = await second.newPage();
    other.setDefaultTimeout(8000);
    await other.goto(new URL('/?admin=1', page.url()).href);
    await maybeLogin(other,token);
    await other.locator('.bento-overview').waitFor();
    await other.goto(new URL('/chat', page.url()).href);
    const local = other.getByRole('button',{name:'先体验角色和家园'});
    await local.or(other.locator('.muse-shell')).first().waitFor();
    if(await local.isVisible()) await local.click();
    await other.locator('.muse-composer-wrap textarea').first().waitFor();
    const skipIntro=other.getByText('跳过开场',{exact:true});
    if(await skipIntro.isVisible()) await skipIntro.click();
    if (process.env.NISOO_QA_DIR) await other.screenshot({path:path.join(process.env.NISOO_QA_DIR,'second-client.png')});
    await other.getByRole('button',{name:'事务与提醒', exact:true}).last().click();
    const detail=other.getByRole('region',{name:'我的事务'});
    await detail.getByText('核对项目交付',{exact:true}).first().click();
    await detail.getByRole('textbox', { name: '下一步', exact: true }).fill('保留手机草稿');
    await click('采纳经验');
    const conflict=other.waitForResponse(r=>r.url().endsWith('/api/v1/jobs/workspace') && r.request().method()==='POST');
    await detail.getByRole('button',{name:'保存进度'}).click();
    assert((await conflict).status()===409,'second client overwrote an existing version');
    await detail.getByText(/另一端已保存/).waitFor();
    await detail.getByRole('button',{name:'保留草稿并合并'}).click();
    assert(await detail.getByRole('textbox', { name: '下一步', exact: true }).inputValue()==='保留手机草稿','local draft lost');
    await detail.getByLabel('已采纳的经验').waitFor();
    console.log('PASS two independently authenticated clients, stale write blocked, draft kept');
  } finally {await second.close();}
  const privateFile = page.waitForEvent('download');
  await button('导出私人档案').click();
  const summary = fs.readFileSync(await (await privateFile).path(),'utf8');
  assert(summary.includes('private result') && summary.includes('private rule') && summary.includes(job.id),'private archive missing content');
  await click('预览写入我的空间');
  await click('拒绝写入');
  await click('预览写入我的空间');
  await button('在对话中跟进').click();
  const progress=page.getByRole('region',{name:'事务进展'});
  await progress.getByText('等你批准',{exact:true}).waitFor({timeout:6000});
  assert(await page.locator('.assistant-chat-empty').count()===0,'tracking duplicated welcome');
  await page.setViewportSize({width:360,height:820});
  const dark=page.getByRole('button',{name:'切换为暗色主题'});
  const light=page.getByRole('button',{name:'切换为浅色主题'});
  const wasLight=await dark.isVisible();
  if(wasLight) await dark.click();
  await light.waitFor({timeout:4000});
  const preview=page.getByRole('dialog',{name:'确认本地写入'});
  const review=progress.getByRole('button',{name:'查看写入计划'});
  await review.click({timeout:5000});
  await preview.getByText(/private result/).waitFor({timeout:4000});
  assert(!(await preview.innerText()).includes('private rule'),'rule in preview');
  assert(await preview.evaluate(el=>el.scrollWidth<=el.clientWidth+2),'approval overflow');
  if(process.env.NISOO_QA_DIR) await page.screenshot({path:path.join(process.env.NISOO_QA_DIR,'approval-360.png')});
  await page.keyboard.press('Escape');
  await preview.waitFor({state:'hidden'});
  await review.click();
  const result = page.waitForResponse(r => r.url().endsWith('/api/v1/jobs/workspace') && r.request().method() === 'POST');
  await preview.getByRole('button',{name:'批准本次写入'}).click();
  const receipt=(await (await result).json()).data;
  assert(receipt.plan.state==='verified' && receipt.plan.sha256.length===64,'write not verified');
  await progress.getByText('已核实',{exact:true}).waitFor({timeout:6000});
  await progress.getByText(/回读内容与预览一致/).waitFor({timeout:6000});
  assert(!(await progress.innerText()).includes('private'),'private data entered progress');
  for (const width of [1440,390,360]){
    await page.setViewportSize({width,height:820});
    await page.waitForTimeout(300);
    assert(await progress.evaluate(el=>el.scrollWidth<=el.clientWidth+2),'progress overflow');
    if(process.env.NISOO_QA_DIR) await page.screenshot({path:path.join(process.env.NISOO_QA_DIR,`progress-${width}.png`)});
  }
  const outage = '**/api/v1/jobs/workspace?view=progress*';
  await page.route(outage,route => route.fulfill({status:200,contentType:'application/json',body:'not-json'}));
  await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
  await progress.getByText('暂时无法核对进度').waitFor({timeout:5000});
  await page.unroute(outage);
  await page.evaluate(()=>window.dispatchEvent(new Event('online')));
  await progress.getByText('已核实',{exact:true}).waitFor({timeout:5000});
  console.log('PASS invalid response clears action, online event restores receipt');
  if(wasLight) await light.click();
  await progress.getByText('核对项目交付').click();
  assert(!await progress.getByText('打开事务').isVisible(),'progress did not collapse');
  await progress.getByText('核对项目交付').click();
  await progress.getByText('打开事务').click();
  console.log('PASS dark progress stream, private write preview, cancel, approval and verified receipt');
  await page.setViewportSize(viewport);
  await area.getByText('手工交接').click();
  for (const width of [1440, 390, 360]) {
    await page.setViewportSize({ width, height: 840 });
    await area.scrollIntoViewIfNeeded();
    assert(await area.evaluate(el => el.scrollWidth <= el.clientWidth + 2 && el.getBoundingClientRect().right <= innerWidth + 2), `work overflow at ${width}`);
    if (process.env.NISOO_QA_DIR) await area.screenshot({ path: path.join(process.env.NISOO_QA_DIR, `work-${width}.png`) });
  }
  await button('生成交接单').scrollIntoViewIfNeeded();
  if (process.env.NISOO_QA_DIR) await page.screenshot({path:path.join(process.env.NISOO_QA_DIR,'handoff-360.png')});
  const frozen = await click('生成交接单');
  await page.setViewportSize(viewport);
  for (const format of ['JSON', 'Markdown']) {
    const [download] = await Promise.all([page.waitForEvent('download'), button(`导出 ${format}`).click()]);
    const text = fs.readFileSync(await download.path(), 'utf8');
    assert(text.includes(job.id) && !text.includes('private') && text.includes('检查文件版本'), 'wrong handoff fields');
    if (format === 'JSON') assert(JSON.parse(text).revision === frozen.revision, 'wrong handoff version');
  }
  const accepted = await click('已核实对方接手');
  assert(accepted.holder === 'codex' && accepted.revision === frozen.revision + 1, 'manual handoff missing');
  await click('撤回经验');
  await click('确认完成');
  await click('继续办理');
  await button('引用到对话').click();
  const input = page.locator('.muse-composer-wrap textarea').first();
  await input.waitFor();
  const draft = await input.inputValue();
  assert(draft.includes('private result') && !draft.includes('private rule'), 'withdrawn rule referenced');
  const switchParty = async name => {
    await page.getByRole('button',{name:'快速切换伴侣角色'}).click();
    await page.getByRole('menuitemcheckbox',{name}).click();
  };
  await switchParty('开启圆桌群聊');
  assert(!(await input.inputValue()).includes('private') && !await progress.count(),'private draft leaked into group');
  await input.fill('group draft');
  await switchParty('关闭圆桌群聊');
  assert(await input.inputValue()===draft,'private draft lost on group exit');
  await input.fill('');
  console.log('PASS group switch isolates private draft and clears tracking');
  await page.locator('.assistant-chat-empty').waitFor({timeout:5000});
  await page.getByRole('button', { name: '事务与提醒', exact: true }).click();
  await area.getByText('核对项目交付', {exact:true}).first().waitFor();
  console.log('PASS work checkpoints, scoped handoff downloads, manual acceptance, reopen and reference');
}

async function checkWorkshopPack(page) {
  const viewport=page.viewportSize();
  const modal=page.getByRole('dialog',{name:'创意工坊'});
  const pack=modal.getByRole('region',{name:'角色包管理'});
  const openPack=async()=>{
    await page.locator('.nisoo-sb-profile').click();
    await page.getByRole('menuitem',{name:/创意工坊/}).click();
    await modal.getByRole('tab',{name:'角色包'}).click();
  };
  await openPack();
  const fixture={spec:'chara_card_v3',spec_version:'3.0',data:{name:'临时观星员',description:'本地测试卡',creator:'测试作者',personality:'温和'}};
  await pack.locator('input[type=file]').setInputFiles({name:'test-card.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(fixture))});
  await pack.getByRole('button',{name:'确认安装'}).waitFor({timeout:5000});
  await pack.getByText('临时观星员',{exact:true}).waitFor({timeout:3000});
  for (const width of [1440,360]) {
    await page.setViewportSize({width,height:820});
    await page.waitForTimeout(250);
    if(process.env.NISOO_QA_DIR) await page.screenshot({path:path.join(process.env.NISOO_QA_DIR,`pack-${width}.png`)});
    assert(await pack.evaluate(el=>el.scrollWidth<=el.clientWidth+2 && el.getBoundingClientRect().right<=innerWidth+2),'pack panel overflow');
  }
  await page.setViewportSize(viewport);
  const install=page.waitForResponse(r=>r.url().endsWith('/nisoo-pack/import'));
  await pack.getByRole('button',{name:'确认安装'}).click();
  const result=(await (await install).json()).data;
  assert(result.rollbackId && result.createdPersonaIds.length===1,'installation journal missing');
  await pack.getByRole('button',{name:'撤销本次安装'}).waitFor({timeout:6000});
  await page.keyboard.press('Escape');
  await modal.waitFor({state:'hidden'});
  await openPack();
  await pack.getByText(/最近安装/).click({timeout:5000});
  await pack.getByText(new RegExp(result.rollbackId.slice(-6))).waitFor({timeout:5000});
  page.once('dialog',d=>d.accept());
  await pack.getByRole('button',{name:'撤销安装',exact:true}).first().click();
  await pack.getByText(/已撤销本次安装/).waitFor({timeout:5000});
  await page.keyboard.press('Escape');
  await modal.waitFor({state:'hidden'});
  console.log('PASS CCv3 preview, workshop install, reopen and undo from history');
}

async function checkWorkshop(page) {
  const viewport = page.viewportSize();
  const skip = page.getByText('跳过开场', { exact: true });
  if (await skip.isVisible()) await skip.click();
  await page.locator('.nisoo-sb-profile').click();
  await page.getByRole('menuitem', { name: /创意工坊/ }).click();
  await page.getByRole('tab', { name: '六维库' }).click();
  await page.locator('.muse-workshop-dim-card').nth(5).waitFor({ timeout: 8000 });
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: '家园', exact: true }).click();
  await page.locator('canvas.homestead-game-canvas').waitFor({ timeout: 10000 });
  await page.locator('.hg-loading').waitFor({ state: 'hidden', timeout: 15000 });
  assert(!(await page.locator('.hg-error').count()), '3D room failed to load');
  const resident = page.locator('.hg-resident');
  await resident.waitFor({state:'visible',timeout:8000});
  const role=page.locator('.homestead-role-current');
  const firstName=await role.innerText();
  await role.click();
  const choices=page.locator('.homestead-role-menu button');
  const names=await choices.allInnerTexts();
  const next=names.findIndex(name=>name!==firstName);
  if(next>=0){
    await choices.nth(next).click();
    await page.getByRole('button',{name:`摸摸${names[next]}`,exact:true}).waitFor({timeout:12000});
    await role.click();await page.locator('.homestead-role-menu button').filter({hasText:firstName}).first().click();
    await page.getByRole('button',{name:`摸摸${firstName}`,exact:true}).waitFor({timeout:12000});
    console.log('PASS room resident switch and return');
  } else await role.click();
  await page.locator('.hg-room-actions:visible').getByRole('button', { name: '创意工坊' }).click();
  await page.locator('.hg-miniature img').first().waitFor();
  try {
    for (const [width, height, view] of [[1240, 800, '物品格'], [390, 844, '展柜'], [360, 780, '物品格']]) {
      await page.setViewportSize({ width, height });
      await page.getByRole('button', { name: view, exact: true }).click();
      await page.waitForFunction(() => {
        const images = [...document.querySelectorAll('.hg-miniature img')];
        return images.length > 0 && images.every(img => img.naturalWidth > 0);
      }, null, { timeout: 6000 });
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 2),
        `workshop overflow at ${width}px`);
    }
  } finally {
    await page.setViewportSize(viewport);
  }
  await page.getByRole('button', { name: '关闭创意工坊' }).click();
  await page.getByRole('button', { name: '返回对话', exact: true }).click();
  await page.locator('.muse-composer-wrap textarea').waitFor();
  console.log('PASS six dimensions, 3D room, workshop thumbnails and responsive layout');
}

// Emulate the two origins, forwarding API requests only to the isolated local Core.
// Actual TLS and WebView policy are checked on the Android release build separately.
async function checkNativeBinding(browser, baseUrl, token) {
  if (!token || !['127.0.0.1', 'localhost'].includes(new URL(baseUrl).hostname)) return;
  const context = await browser.newContext({ viewport: { width: 360, height: 780 } });
  try {
    await context.addInitScript(() => { window.Capacitor = { isNativePlatform: () => true }; });
    const page = await context.newPage();
    const shell = 'https://localhost';
    const core = 'https://core.invalid';
    const sessions = [];
    const errors = [];
    page.on('pageerror', err => errors.push(err.message));
    await page.route('**/*', async route => {
      const { origin, pathname, search } = new URL(route.request().url());
      if (origin !== shell && origin !== core) return route.abort();
      if (pathname === '/auth/session') sessions.push(origin);
      const response = await route.fetch({ url: `${baseUrl}${pathname}${search}`, maxRedirects: 0 });
      // Capacitor serves the bundled HTML, not the Go web dashboard's HTTP headers.
      if (origin === shell && pathname === '/') {
        return route.fulfill({ contentType: 'text/html; charset=utf-8', body: await response.body() });
      }
      await route.fulfill({ response });
    });
    await page.goto(`${shell}/?admin=1`);
    await page.getByRole('heading', { name: /连接 Nisoo/ }).waitFor();
    assert(sessions.length === 0, 'unbound client contacted /auth/session');
    const submit = page.getByRole('button', { name: '连接并登录' });
    const secret = page.locator('input[type=password]');
    await page.locator('input[type=url]').fill(core);
    await secret.fill('invalid-test-credential');
    await submit.click();
    await page.getByText(/密钥校验未通过/).waitFor({ timeout: 6000 });
    assert(await page.evaluate(() => !localStorage.getItem('erdai:cloud-connection:v1')), 'failed binding persisted');
    await secret.fill(token);
    await submit.click();
    await page.locator('.bento-overview').waitFor({ timeout: 12000 });
    await page.reload();
    await page.locator('.bento-overview').waitFor({ timeout: 12000 });
    assert(sessions.length === 3 && sessions.every(origin => origin === core), 'unexpected session routing');
    assert(!errors.length, 'unexpected page error during binding');
    await page.unrouteAll({ behavior: 'wait' });
    console.log('PASS native binding, denied token, authenticated Core and restored session');
  } finally {
    await context.close();
  }
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const baseUrl = opts.url.replace(/\/+$/, '');
  const { chromium } = await loadPlaywright();
  const executablePath = findChromeExecutable(opts.chromePath);
  const browser = await chromium.launch({
    headless: true,
    ...(executablePath ? { executablePath } : {}),
    args: ['--no-sandbox', '--disable-dev-shm-usage', ...(process.env.NISOO_TEST_STT==='1' ? ['--use-fake-device-for-media-stream','--use-fake-ui-for-media-stream'] : [])],
  });

  const consoleErrors = [];
  const pageErrors = [];
  const serverErrors = [];
  const failedResponses = [];

  try {
    await checkNativeBinding(browser, baseUrl, opts.token);
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
    const page = await context.newPage();

    page.on('console', (msg) => {
      if (msg.type() === 'error') {
        consoleErrors.push(msg.text());
      }
    });
    page.on('pageerror', (err) => {
      pageErrors.push(err?.message || String(err));
    });
    page.on('response', (resp) => {
      if (resp.status() >= 400) {
        failedResponses.push(`${resp.status()} ${resp.request().method()} ${resp.url()}`);
      }
      if (resp.status() >= 500) {
        serverErrors.push(`${resp.status()} ${resp.request().method()} ${resp.url()}`);
      }
    });

    // 1. 打开管理总览页（/?admin=1）并登录（含四角色互动登录页）
    await page.goto(`${baseUrl}/?admin=1`, { waitUntil: 'domcontentloaded', timeout: 20000 });
    await maybeLogin(page, opts.token);
    await page.waitForSelector('.bento-overview', { timeout: 15000 });
    await page.waitForSelector('.bento-pulse-grid .erdai-card-breath', { timeout: 10000 });

    const defaultTheme = await page.locator('html').getAttribute('data-erdai-theme');
    assert(defaultTheme === 'muse', `expected default theme "muse", got "${defaultTheme}"`);

    const screenshotDir = path.join(REPO_ROOT, 'docs', 'screenshots');
    if (opts.captureScreenshots) {
      fs.mkdirSync(screenshotDir, { recursive: true });
      await page.waitForTimeout(300);
      await page.screenshot({ path: path.join(screenshotDir, 'console-overview.png') });
    }

    // 2. Verify the four current appearance bundles and restore the default.
    await page.getByRole('button', { name: '外观与主题设置' }).click();
    const appearance = page.getByRole('dialog', { name: '外观设置' });
    for (const label of ['温润纸墨', '液态玻璃', '黑金奢曜', '极简工程']) {
      const choice = appearance.getByRole('button', { name: new RegExp(label) });
      await choice.click();
      await appearance.getByRole('button', { name: new RegExp(label), pressed: true }).waitFor({ timeout: 4000 });
    }
    await appearance.getByRole('button', { name: '恢复默认' }).click();
    await page.locator('html[data-erdai-theme="muse"]').waitFor({ timeout: 4000 });
    await page.keyboard.press('Escape');

    // 3. 验证管理台 Ctrl+K 全局快捷跳转面板与 ModulePage 按需拆包导航
    const adminCmdBtn = page.locator('button[aria-label="打开全局快捷命令面板"]');
    assert((await adminCmdBtn.count()) === 1, 'admin global command trigger missing');
    await adminCmdBtn.click();
    await page.waitForTimeout(200);
    await page.keyboard.press('Escape');
    await page.waitForTimeout(150);

    const modelsNav = page.locator('nav button, .sidebar button').filter({ hasText: /模型/ });
    if (await modelsNav.count()) {
      await modelsNav.first().click();
      await page.waitForTimeout(450);
    }

    if (process.env.NISOO_TEST_WORK === '1') await checkRouting(page, baseUrl);
    // 4. 跳转 /chat 并验证 Muse 伴侣工作台 3.0 核心页面、自由悬浮形象、双弹簧页签、SSE 与 MCP
    await page.goto(`${baseUrl}/chat`, { waitUntil: 'domcontentloaded', timeout: 20000 });
    const tryLocal = page.getByRole('button', { name: '先体验角色和家园' });
    await tryLocal.or(page.locator('.muse-shell')).first().waitFor();
    if (await tryLocal.isVisible()) {
      await page.getByText('欢迎来到 Nisoo',{exact:true}).waitFor({timeout:4000});
      await tryLocal.click();
    }
    await page.waitForSelector('.muse-shell', { timeout: 15000 });
    await page.waitForSelector('.muse-composer-wrap textarea', { timeout: 10000 });

    if (process.env.NISOO_TEST_STT==='1') await checkTranscription(page);
    await checkWorkshop(page);
    if (process.env.NISOO_TEST_WORK === '1') await checkWorkshopPack(page);
    if (process.env.NISOO_TEST_NATIVE === '1') await checkNativeAssistants(page);

    if (process.env.NISOO_TEST_CODEX_SESSION === '1') {
      await page.getByRole('button', {name:'设置',exact:true}).click();
      await page.getByRole('button', {name:'工具连接',exact:true}).click();
      const panel=page.getByRole('region',{name:'原生助手'});
      await panel.locator('.codex-local-setup summary').click({timeout:6000});
      await panel.getByLabel('本机端口').fill(process.env.NISOO_TEST_LOCAL_PORT);
      await panel.getByLabel('本机模型名称').fill('fixture');
      await panel.getByRole('button',{name:'保存本机连接'}).click();
      await panel.getByText(/已保存。打开/).waitFor({timeout:4000});
      if(process.env.NISOO_TEST_DSH_SESSION==='1') {
        await panel.locator('.dsh-local-setup summary').click();
        await panel.getByLabel('DSH 端口').fill(process.env.NISOO_TEST_LOCAL_PORT);
        await panel.getByRole('button',{name:'保存 DSH 连接'}).click();
        await panel.getByText(/已保存。打开.*DSH/).waitFor({timeout:4000});
      }
      await page.keyboard.press('Escape');
    }
    const [newSession] = await Promise.all([
      page.waitForResponse(resp => resp.request().method() === 'POST' && new URL(resp.url()).pathname === '/api/v1/chat/sessions'),
      page.getByRole('button', { name: '开启新对话', exact: true }).click(),
    ]);
    assert(newSession.ok() && (await newSession.json())?.data?.id, 'new chat session was not created');

    // 验证「提醒与约定」菜单、动态与空间、沉浸陪聊舞台的实际入口。
    await page.getByRole('button', { name: '事务与提醒', exact: true }).click();
    await page.waitForSelector('.muse-goals-page h1', { timeout: 8000 });
    if (process.env.NISOO_TEST_WORK === '1') await checkWorkRecords(page, opts.token);
    await page.getByRole('button', { name: '目标更多操作' }).click();
    await page.getByRole('menuitem', { name: '打开动态与空间' }).click();
    await page.waitForSelector('.muse-feed-pane h2', { timeout: 8000 });
    await page.getByRole('button', { name: '沉浸陪聊舞台' }).click();
    await page.waitForSelector('.erdai-char-stage.is-floating-frame', { timeout: 8000 });
    const legacySvgCount = await page.locator('.erdai-spirit-svg').count();
    assert(legacySvgCount === 0, `expected legacy BuiltinStarSpirit SVG removed, got ${legacySvgCount}`);
    const legacyHandleCount = await page.locator('.erdai-avatar-resize-handle').count();
    assert(legacyHandleCount === 0, `expected resize dot handles removed, got ${legacyHandleCount}`);
    await page.getByRole('button', { name: '对话', exact: true }).click();
    await page.waitForSelector('.muse-composer-wrap textarea', { timeout: 8000 });

    // 验证聊天区冗余悬浮形象开关与浮层已移除，以及右栏双弹簧指示器就绪
    const floatBtnCount = await page.locator('button[aria-label="悬浮虚拟形象"]').count();
    assert(floatBtnCount === 0, `expected floating avatar toggle button removed, got ${floatBtnCount}`);
    const floatLayerCount = await page.locator('.erdai-chat-floating-layer').count();
    assert(floatLayerCount === 0, `expected floating avatar layer removed, got ${floatLayerCount}`);
    if (!(await page.locator('.muse-segmented-tabs').isVisible())) {
      await page.getByRole('button', { name: '快速切换伴侣角色' }).click();
      await page.getByRole('menuitemcheckbox', { name: '打开角色资料面板' }).click();
    }
    await page.locator('.muse-segmented-tabs[data-indicator-ready="true"]').waitFor({ timeout: 4500 });
    const segReady = await page.locator('.muse-segmented-tabs').getAttribute('data-indicator-ready');
    assert(segReady === 'true', `expected dual-spring inspector tabs ready, got ${segReady}`);

    // 验证定时提醒 CRUD + PUT 状态切换
    const reminderCycle = await page.evaluate(async () => {
      const createRes = await fetch('/api/v1/companion/reminders', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({
          title: 'E2E 定时喝水',
          message: '记得喝水休息一下',
          personaId: 'erdai',
          delayMinutes: 30,
        }),
      });
      const created = await createRes.json();
      const id = created?.data?.id || '';
      if (!id) return { ok: false, step: 'create', status: createRes.status };
      const putRes = await fetch(`/api/v1/companion/reminders/${encodeURIComponent(id)}`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({ status: 'done' }),
      });
      const delRes = await fetch(`/api/v1/companion/reminders/${encodeURIComponent(id)}`, {
        method: 'DELETE',
        credentials: 'same-origin',
      });
      return { ok: createRes.status === 201 && putRes.status === 200 && delRes.status === 200, id };
    });
    assert(reminderCycle.ok, `reminder API cycle failed: ${JSON.stringify(reminderCycle)}`);

    // 验证 /api/v1/companion/events 实时推送进入 /chat 消息列表与服务端持久化
    await page.evaluate(async () => {
      await fetch('/api/v1/companion/events/publish', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({
          type: 'proactive_message',
          title: 'E2E 主动提醒',
          text: 'SSE 实时主动伴侣通道已在线验证。',
        }),
      });
    });
    await page.waitForFunction(
      () => document.body.innerText.includes('SSE 实时主动伴侣通道已在线验证'),
      null,
      { timeout: 8000 },
    );

    if (process.env.NISOO_TEST_STT==='1') {
      const speak = page.locator('button[title="用角色声线朗读"]').last();
      await speak.waitFor({timeout:5000,state:'attached'});
      const playback = page.waitForResponse(r=>r.url().endsWith('/voice/tts'),{timeout:6000});
      const media = page.waitForResponse(r=>r.url().includes('/companion/media/cvoice'),{timeout:7000});
      await speak.evaluate(el=>el.click());
      const receipt = (await (await playback).json()).data;
      assert(receipt?.voice==='fixture-role' && receipt?.model==='fixture-tts' && receipt?.connection==='qa-stt-b', 'wrong role speech');
      assert((await media).ok(), 'audio download failed');
      console.log('PASS chat TTS, inherited model and role-specific voice, authenticated media');
    }
    // 验证会内搜索自动聚焦、命中刚才推送的实时消息与 Esc 关闭
    const searchToggle = page.locator('button[aria-label="搜索消息"]');
    assert((await searchToggle.count()) === 1, 'in-session search toggle missing');
    await searchToggle.click();
    await page.waitForSelector('.assistant-search-bar input', { timeout: 5000 });
    await page.waitForTimeout(80);
    const searchFocused = await page.evaluate(() => document.activeElement?.matches('.assistant-search-bar input'));
    assert(searchFocused, 'expected in-session search input to auto-focus on open');
    await page.locator('.assistant-search-bar input').fill('主动伴侣通道');
    await page.waitForFunction(() => document.body.innerText.includes('命中 1 条'), null, { timeout: 4000 });
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => !document.querySelector('.assistant-search-bar'), null, { timeout: 3000 });

    if (process.env.NISOO_TEST_WORK === '1') {
      const payloads = [];
      const stream = '**/api/v1/mobile/chat/stream';
      const toggle = async name => {
        await page.getByRole('button',{name:'快速切换伴侣角色'}).click();
        await page.getByRole('menuitemcheckbox',{name}).click();
      };
      const input = page.locator('.muse-composer-wrap textarea').first();
      await page.route(stream, async route => {
        payloads.push(route.request().postDataJSON());
        await route.fulfill({ contentType:'text/event-stream', body:'event: done\ndata: {"reply":"ROUND-REPLY"}\n\n' });
      });
      await toggle('开启圆桌群聊');
      await input.fill('ROUND-QUESTION');
      await input.press('Enter');
      await page.getByText('ROUND-REPLY',{exact:true}).first().waitFor({timeout:5000});
      assert(payloads.length === 1 && payloads[0].partyPersonaIds.length >= 2 && payloads[0].messages.length === 1 &&
        !JSON.stringify(payloads[0]).includes('主动伴侣通道'), 'private history in party request');
      const [md] = await Promise.all([page.waitForEvent('download'),page.evaluate(()=>window.dispatchEvent(new CustomEvent('erdai:export-md-shortcut')))]);
      const body = fs.readFileSync(await md.path(),'utf8');
      assert(md.suggestedFilename()==='圆桌讨论记录.md' && body.includes('ROUND-REPLY') && !body.includes('主动伴侣通道'),'private metadata in party export');
      await toggle('关闭圆桌群聊');
      await page.waitForFunction(() => document.body.innerText.includes('SSE 实时主动伴侣通道已在线验证') && !document.body.innerText.includes('ROUND-REPLY'),null,{timeout:4000});
      await page.unroute(stream);
      console.log('PASS private history excluded from party request, private view restored (mock stream)');
    }

    // 验证顶栏 1 步角色速切 Popover
    const quickPersonaBtn = page.locator('button[aria-label="快速切换伴侣角色"]');
    if (await quickPersonaBtn.count()) {
      await quickPersonaBtn.click();
      await page.waitForSelector('.muse-persona-quick-menu', { timeout: 4000 });
      await page.keyboard.press('Escape');
      await page.waitForFunction(() => !document.querySelector('.muse-persona-quick-menu'), null, { timeout: 3000 });
    }

    // 验证原生 <dialog> 快捷键窗口与 Escape 关闭
    await page.keyboard.press('Control+/');
    await page.waitForFunction(() => Boolean(document.querySelector('dialog.muse-shortcut-dialog[open]')), null, { timeout: 4000 });
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => !document.querySelector('dialog.muse-shortcut-dialog[open]'), null, { timeout: 4000 });

    // 验证草稿写入 sessionStorage 与斜杠菜单唤醒
    const composer = page.locator('.muse-composer-wrap textarea');
    await composer.fill('/switch');
    await page.waitForSelector('.muse-slash-menu', { timeout: 4000 });
    await composer.fill('测试草稿防丢');
    const draftSaved = await page.evaluate(() =>
      Object.keys(window.sessionStorage).some((k) => k.startsWith('erdai:chat-draft:v1:') && window.sessionStorage.getItem(k) === '测试草稿防丢'),
    );
    assert(draftSaved, 'expected chat draft to persist in sessionStorage');
    await composer.fill('');

    // 验证侧栏原地防误删二次确认胶囊（不直接触发删除）
    const navBtn = page.locator('button[aria-label="导航与历史对话"]');
    if (await navBtn.count()) {
      await navBtn.click();
      await page.waitForSelector('.assistant-session-sidebar', { timeout: 4000 });
      const delBtn = page.locator('.assistant-session-sidebar button[aria-label="删除对话"]').first();
      if (await delBtn.count()) {
        await delBtn.click();
        await page.waitForSelector('.session-delete-confirm-pill', { timeout: 3000 });
      }
      await navBtn.click();
    }

    await page.reload({ waitUntil: 'domcontentloaded' });
    await page.waitForFunction(
      () => document.body.innerText.includes('SSE 实时主动伴侣通道已在线验证'),
      null,
      { timeout: 10000 },
    );

    // 4.1 验证 /mcp Streamable HTTP Host (initialize -> tools/list >= 10 -> resources/list)
    const mcpCheck = await page.evaluate(async () => {
      const rpc = async (id, method, params = {}) => {
        const res = await fetch('/mcp', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          credentials: 'same-origin',
          body: JSON.stringify({ jsonrpc: '2.0', id, method, params }),
        });
        return { status: res.status, json: await res.json() };
      };
      const init = await rpc(1, 'initialize');
      const tools = await rpc(2, 'tools/list');
      const resources = await rpc(3, 'resources/list');
      return {
        initStatus: init.status,
        toolCount: tools.json?.result?.tools?.length || 0,
        resourceUris: (resources.json?.result?.resources || []).map((r) => r.uri),
      };
    });
    assert(mcpCheck.initStatus === 200, `expected /mcp initialize 200, got ${mcpCheck.initStatus}`);
    assert(mcpCheck.toolCount >= 10, `expected >= 10 MCP host tools, got ${mcpCheck.toolCount}`);
    assert(mcpCheck.resourceUris.includes('ui://erdai/companion-card'), `missing MCP app card resource: ${mcpCheck.resourceUris.join(',')}`);

    // 4.2 推送带 HTML 代码块的消息并打开交互沙箱画布预览
    await page.evaluate(async () => {
      await fetch('/api/v1/companion/events/publish', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({
          type: 'proactive_message',
          title: 'E2E 画布组件',
          text: '给你写好了一个微型计时器，点下面运行试试：\n```html\n<div id="demo-card" style="padding:16px;font-family:sans-serif"><h3>二呆沙箱画布 E2E</h3><p>运行状态正常</p></div>\n```',
        }),
      });
    });
    await page.waitForSelector('button[aria-label="在沙箱画布预览"]', { timeout: 8000 });
    await page.locator('button[aria-label="在沙箱画布预览"]').first().click();
    await page.waitForSelector('iframe.artifact-stage-iframe[sandbox="allow-scripts"]', { timeout: 8000 });
    await page.locator('button[aria-label="关闭画布"]').click().catch(() => {});

    // 4.3 PRD v1.7 收口回归：资料中心、项目 /mcp 撤销、并发与过期审批、无角色模式、积分停用与五视口溢出检查
    await checkPrdV17Closeout(page, baseUrl, opts.token);

    // 5. 移动端视口（390x844）无横向溢出检测
    await page.setViewportSize({ width: 390, height: 844 });
    await page.waitForTimeout(300);
    const overflow = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }));
    assert(
      overflow.scrollWidth <= overflow.innerWidth + 2,
      `mobile horizontal overflow detected: scrollWidth=${overflow.scrollWidth} > innerWidth=${overflow.innerWidth}`,
    );

    assert(serverErrors.length === 0, `HTTP 5xx detected:\n${serverErrors.join('\n')}`);
    assert(pageErrors.length === 0, `browser pageerror detected:\n${pageErrors.join('\n')}`);
    assert(
      consoleErrors.length === 0,
      `browser console.error detected:\n${consoleErrors.join('\n')}${failedResponses.length ? `\nfailedResponses:\n${failedResponses.join('\n')}` : ''}`,
    );

    console.log(JSON.stringify({
      ok: true,
      baseUrl,
      defaultTheme,
      mobileViewport: overflow,
      screenshotsCaptured: opts.captureScreenshots,
      consoleErrors: 0,
      pageErrors: 0,
      serverErrors: 0,
    }, null, 2));
  } finally {
    await browser.close();
  }
}

main().catch((err) => {
  console.error(err?.stack || err?.message || String(err));
  process.exit(1);
});

async function checkTranscription(page) {
  const panel = page.locator('.stt-settings');
  const scope = panel.getByLabel('适用范围');
  const service = panel.getByLabel('转写连接');
  const input = page.locator('.muse-composer-wrap textarea');
  const button = name => page.getByRole('button', {name, exact:true});
  async function open() {
    await button('设置').click();
    await button('模型与口吻').click();
    await panel.locator('summary').click();
    await service.waitFor({timeout:5000});
  }
  async function save(expected) {
    const response = page.waitForResponse(r=>r.url().includes('/voice/transcription-route') && r.request().method()==='PUT',{timeout:5000});
    await button('保存转写设置').click();
    const data = (await (await response).json()).data;
    assert(data?.effective.connection===expected, 'wrong saved transcription route');
    await panel.getByText(/已保存/).waitFor({timeout:4000});
  }
  async function configure(route, lang) {
    await service.selectOption('qa-stt-'+route,{timeout:5000});
    await panel.getByLabel('识别模型').fill('transcribe-'+route);
    await panel.getByLabel('语言代码').fill(lang);
    await save('qa-stt-'+route);
  }
  async function record(route) {
    await button('更多输入工具').click();
    await page.getByRole('menuitem',{name:/录音转写/}).click({timeout:4000});
    const stop = button('停止录音');
    await stop.waitFor({timeout:4000});
    await page.waitForTimeout(550);
    const response = page.waitForResponse(r=>r.url().endsWith('/voice/stt'),{timeout:6000});
    await stop.click();
    const result = (await (await response).json()).data;
    assert(result?.connection==='qa-stt-'+route, 'wrong audio route');
    await page.waitForFunction(text=>document.querySelector('.muse-composer-wrap textarea')?.value===text, 'SPEECH_'+route,{timeout:5000});
    await input.fill('');
  }
  async function switchTo(name) {
    await button('快速切换伴侣角色').click();
    const choices = page.locator('.muse-persona-quick-item[aria-checked=false]');
    const item = name ? choices.filter({hasText:name}).first() : choices.first();
    const target = await item.locator('strong').innerText({timeout:4000});
    await item.click();
    await page.locator('.muse-persona-quick-pill .muse-mini-name').filter({hasText:target}).waitFor({timeout:5000});
  }
  const first = await page.locator('.muse-persona-quick-pill .muse-mini-name').innerText({timeout:5000});
  await open();
  await configure('a','zh');
  await scope.selectOption('persona');
  await panel.getByText(/沿用默认设置.*transcribe-a/).waitFor({timeout:4000});
  await configure('b','en');
  for (const width of [1440,360,390]) {
    await page.setViewportSize({width,height:850});
    await panel.scrollIntoViewIfNeeded();
    assert(await panel.evaluate(el=>el.scrollWidth<=el.clientWidth+2 && el.getBoundingClientRect().right<=innerWidth+2),'transcription overflow '+width);
    if (process.env.NISOO_QA_DIR) await page.screenshot({path:path.join(process.env.NISOO_QA_DIR,`stt-${width}.png`)});
  }
  await page.setViewportSize({width:1440,height:900});
  await page.keyboard.press('Escape');
  await record('b');
  await button('更多输入工具').click();
  await page.getByRole('menuitem',{name:/录音转写/}).click();
  await button('停止录音').waitFor({timeout:4000});
  await page.waitForTimeout(450);
  await switchTo();
  await button('停止录音').waitFor({state:'hidden',timeout:4000});
  await record('a');
  await switchTo(first);
  await open();
  await scope.selectOption('persona');
  await service.selectOption('off');
  await save('off');
  await button('全部继承').click();
  await save('qa-stt-a');
  await page.keyboard.press('Escape');
  await record('a');
  await button('设置').click();
  await button('模型与口吻').click();
  const speech = page.locator('.tts-settings');
  await speech.locator('summary').click();
  await speech.getByLabel('朗读连接').selectOption('qa-stt-b');
  await speech.getByLabel('合成模型').fill('fixture-tts');
  await speech.getByLabel('音色 ID').fill('fixture-default');
  await button('保存朗读设置').click();
  await speech.getByText(/已保存/).waitFor({timeout:5000});
  await speech.getByLabel('适用范围').selectOption('persona');
  await speech.getByLabel('音色 ID').fill('fixture-role');
  await button('保存朗读设置').click();
  await speech.getByText(/已保存/).waitFor({timeout:5000});
  await speech.getByText(/fixture-tts.*fixture-role/).waitFor({timeout:5000});
  await speech.scrollIntoViewIfNeeded();
  if (process.env.NISOO_QA_DIR) await page.screenshot({path:path.join(process.env.NISOO_QA_DIR,'tts.png')});
  await page.keyboard.press('Escape');
  console.log('PASS fake microphone, role B / other A / restored A, desktop and mobile settings');
}

async function checkPrdV17Closeout(page, baseUrl, token) {
  const viewport = page.viewportSize();
  // 1. 资料中心三主栏切换 + 项目授权与 /mcp 撤销即时生效 (A30)
  await page.getByRole('button', { name: '资料', exact: true }).click();
  await page.getByRole('heading', { name: '资料与共享工作空间' }).waitFor({ timeout: 6000 });
  const clientInput = page.getByLabel('客户端标识');
  await clientInput.fill('e2e-ext-client');
  await page.getByRole('button', { name: '授权连接', exact: true }).click();
  await page.getByText('e2e-ext-client').first().waitFor({ timeout: 5000 });

  const mcpProjectCycle = await page.evaluate(async () => {
    const callTool = async (id, name, args) => {
      const res = await fetch('/mcp', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({ jsonrpc: '2.0', id, method: 'tools/call', params: { name, arguments: args } }),
      });
      return res.json();
    };
    const readOk = await callTool(101, 'project_context_read', { projectId: 'default', clientId: 'e2e-ext-client' });
    return { okIsError: Boolean(readOk?.result?.isError), text: readOk?.result?.content?.[0]?.text || '' };
  });
  assert(!mcpProjectCycle.okIsError && mcpProjectCycle.text.includes('rulesRevision'), `authorized /mcp project read failed: ${JSON.stringify(mcpProjectCycle)}`);

  await page.getByRole('button', { name: '撤销授权' }).first().click();
  await page.getByText('已撤销').first().waitFor({ timeout: 5000 });
  const mcpRevoked = await page.evaluate(async () => {
    const res = await fetch('/mcp', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'same-origin',
      body: JSON.stringify({ jsonrpc: '2.0', id: 102, method: 'tools/call', params: { name: 'project_context_read', arguments: { projectId: 'default', clientId: 'e2e-ext-client' } } }),
    });
    const j = await res.json();
    return Boolean(j?.result?.isError);
  });
  assert(mcpRevoked, 'revoked client was not immediately denied by /mcp project_context_read');

  // 2. 回到对话，验证无角色直聊切换与切回，以及结构化审批并发冲突 (S07) 与过期阻断 (S06)
  await page.getByRole('button', { name: '对话', exact: true }).click();
  await page.getByRole('button', { name: '快速切换伴侣角色' }).click();
  await page.getByRole('menuitemcheckbox', { name: '直接对话（无角色）' }).click();
  await page.locator('.muse-persona-quick-pill .muse-mini-name').filter({ hasText: '直接对话' }).waitFor({ timeout: 4000 });
  await page.getByRole('button', { name: '快速切换伴侣角色' }).click();
  await page.getByRole('menuitemcheckbox', { name: '切回角色陪伴' }).click();

  const headers = { 'Content-Type': 'application/json', 'X-Erdai-Admin-Token': token };
  const future = new Date(Date.now() + 600000).toISOString();
  const past = new Date(Date.now() - 60000).toISOString();
  const mk = async (eventId, expiresAt) => {
    const r = await fetch(`${baseUrl}/api/v1/execution-receipts`, {
      method: 'POST',
      headers,
      body: JSON.stringify({ source: 'e2e', eventId, seq: 1, kind: 'approval_card', state: 'pending', actionVersion: 1, expiresAt, payload: { target: 'notes/e2e.md' } }),
    });
    return (await r.json()).data;
  };
  const liveCard = await mk(`e2e-live-${Date.now()}`, future);
  const [r1, r2] = await Promise.all([
    fetch(`${baseUrl}/api/v1/approvals/decide`, { method: 'POST', headers, body: JSON.stringify({ id: liveCard.id, actionVersion: 1, decision: 'approve', actorDevice: 'desktop' }) }),
    fetch(`${baseUrl}/api/v1/approvals/decide`, { method: 'POST', headers, body: JSON.stringify({ id: liveCard.id, actionVersion: 1, decision: 'approve', actorDevice: 'mobile' }) }),
  ]);
  const expCard = await mk(`e2e-exp-${Date.now()}`, past);
  const rExp = await fetch(`${baseUrl}/api/v1/approvals/decide`, { method: 'POST', headers, body: JSON.stringify({ id: expCard.id, actionVersion: 1, decision: 'approve', actorDevice: 'desktop' }) });
  const approvalChecks = { raceStatuses: [r1.status, r2.status].sort(), expiredStatus: rExp.status };
  assert(approvalChecks.raceStatuses[0] === 200 && approvalChecks.raceStatuses[1] === 409, `expected 200+409 on concurrent approval, got ${JSON.stringify(approvalChecks)}`);
  assert(approvalChecks.expiredStatus === 409, `expected 409 on expired approval, got ${approvalChecks.expiredStatus}`);

  // 3. 能力清单四形态接口检查 (A42) + 声明式 ACP 清单与 A34 恢复能力降级 + Swarm P1 (A25/A26/A27)
  const capRes = await page.evaluate(async () => {
    const r = await fetch('/api/v1/system/capabilities', { credentials: 'same-origin' });
    return { status: r.status, body: await r.json() };
  });
  assert(capRes.status === 200 && Array.isArray(capRes.body?.data?.items) && capRes.body.data.items.length >= 5, 'system capabilities manifest incomplete');

  // 3.1 ACP 声明式清单登记与 A34 不可恢复降级检查
  const mList = await fetch(`${baseUrl}/api/v1/adapters/manifests`, { headers });
  const mListJson = await mList.json();
  const mIds = (mListJson?.data?.items || []).map((x) => x.id);
  for (const want of ['antigravity', 'workbuddy', 'claude', 'gemini']) {
    assert(mIds.includes(want), `missing builtin ACP adapter manifest: ${want}`);
  }
  const regResp = await fetch(`${baseUrl}/api/v1/adapters/manifests`, {
    method: 'POST',
    headers,
    body: JSON.stringify({
      id: 'e2e-no-resume-acp',
      displayName: 'E2E Single-Turn ACP',
      kind: 'cli',
      category: 'assistant',
      protocol: 'acp_stdio',
      binary: 'e2e-acp-cli',
      args: ['--acp'],
      capabilities: ['text_turn'],
      permissionLevel: 'local_scoped',
      versionRange: '>=1.0.0',
      readOnly: false,
    }),
  });
  assert(regResp.status === 201, `expected 201 registering custom ACP manifest, got ${regResp.status}`);
  const a34Resp = await fetch(`${baseUrl}/api/v1/chat/native-turn`, {
    method: 'POST',
    headers,
    body: JSON.stringify({ agent: 'e2e-no-resume-acp', question: 'resume check', threadId: 't-prev' }),
  });
  const a34Body = await a34Resp.text();
  assert(a34Resp.status === 409, `expected 409 resume_unsupported on A34 check, got ${a34Resp.status}: ${a34Body}`);

  // 3.2 Agent Swarm P1 (A25 预算预留/撤权部分草稿 + A26 单提交租约 + A27 单模型直办收拢)
  const postWork = async (payload) => {
    const r = await fetch(`${baseUrl}/api/v1/jobs/workspace`, { method: 'POST', headers, body: JSON.stringify(payload) });
    return { status: r.status, body: await r.json() };
  };
  const swId = `e2e-swarm-${Date.now()}`;
  let sw = (await postWork({ action: 'create', id: swId, revision: 0, project: 'E2E', goal: 'Swarm P1 E2E' })).body.data;
  sw = (await postWork({ action: 'swarm_evaluate', id: sw.id, revision: sw.revision, swarm: { authorizedScopes: ['s1', 's2'], capableSingleExecutor: true, requireIndependentReview: false } })).body.data;
  assert(sw.swarmMode === 'single' && (!sw.subtasks || sw.subtasks.length === 0), `A27 single-executor collapse failed: ${JSON.stringify(sw)}`);
  sw = (await postWork({ action: 'swarm_evaluate', id: sw.id, revision: sw.revision, swarm: { authorizedScopes: ['s1', 's2'], budgetLimitUsd: 0.5 } })).body.data;
  assert(sw.swarmMode === 'parallel_verify' && sw.subtasks?.length === 2, 'parallel_verify failed');
  sw = (await postWork({ action: 'subtask_start', id: sw.id, revision: sw.revision, swarm: { subtaskId: sw.subtasks[0].id, estimatedUsd: 0.4 } })).body.data;
  sw = (await postWork({ action: 'subtask_start', id: sw.id, revision: sw.revision, swarm: { subtaskId: sw.subtasks[1].id, estimatedUsd: 0.3 } })).body.data;
  assert(sw.subtasks[1].status === 'paused_budget', `A25 budget pause failed: ${sw.subtasks[1].status}`);
  sw = (await postWork({ action: 'subtask_settle', id: sw.id, revision: sw.revision, swarm: { subtaskId: sw.subtasks[0].id, actualUsd: 0.25, result: '分项1完成' } })).body.data;
  sw = (await postWork({ action: 'swarm_revoke_scope', id: sw.id, revision: sw.revision, swarm: { revokedScope: 's2' } })).body.data;
  assert(sw.subtasks[1].status === 'paused_permission', `A25 permission pause failed: ${sw.subtasks[1].status}`);
  sw = (await postWork({ action: 'accept_partial_draft', id: sw.id, revision: sw.revision })).body.data;
  assert(sw.result.includes('分项1完成') && sw.result.includes('缺项标记'), `A25 partial draft missing markers: ${sw.result}`);
  const subWin = await postWork({ action: 'swarm_submit_final', id: sw.id, revision: sw.revision, swarm: { submitter: 'exec-1', result: '最终核对结果' } });
  assert(subWin.status === 200, 'A26 first submit failed');
  const subLose = await postWork({ action: 'swarm_submit_final', id: sw.id, revision: subWin.body.data.revision, swarm: { submitter: 'exec-2', result: '冲突覆盖' } });
  assert(subLose.status === 409, `A26 duplicate submission should return 409, got ${subLose.status}`);

  // 3.3 验证收敛后的补充设置向导 (FirstLaunchSetupPage dialog) 打开并关闭保留草稿
  const composerBox = page.locator('.muse-composer-wrap textarea');
  await composerBox.fill('DRAFT_KEEP_V14');
  await page.getByRole('button', { name: '设置', exact: true }).click();
  await page.getByRole('button', { name: '模型与口吻', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: '连接模型', exact: true }).click();
  await page.getByRole('button', { name: '返回草稿', exact: true }).waitFor({ timeout: 5000 });
  await page.getByRole('button', { name: '返回草稿', exact: true }).click();
  assert((await composerBox.inputValue()) === 'DRAFT_KEEP_V14', 'converged setup wizard did not preserve chat draft');
  await composerBox.fill('');

  // 4. 五视口横向零溢出巡检
  for (const [w, h] of [[1440, 900], [1280, 720], [768, 1024], [390, 844], [360, 800]]) {
    await page.setViewportSize({ width: w, height: h });
    await page.waitForTimeout(150);
    const ov = await page.evaluate(() => ({ sw: document.documentElement.scrollWidth, iw: window.innerWidth }));
    assert(ov.sw <= ov.iw + 2, `overflow at ${w}x${h}: ${ov.sw} > ${ov.iw}`);
  }
  await page.setViewportSize(viewport);

  // 5. /control/points 积分停用页检查 (A14)
  await page.goto(`${baseUrl}/control/points`, { waitUntil: 'domcontentloaded', timeout: 15000 });
  await page.getByRole('heading', { name: '积分功能已停用' }).waitFor({ timeout: 8000 });
  await page.goto(`${baseUrl}/chat`, { waitUntil: 'domcontentloaded', timeout: 15000 });
  await page.waitForSelector('.muse-shell', { timeout: 10000 });
  console.log('PASS PRD v1.7 closeout (materials hub, /mcp grant/revoke, zero-role, concurrent/expired approval, capabilities, 5 viewports, points retired)');
}
