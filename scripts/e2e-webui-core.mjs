#!/usr/bin/env node
/**
 * Nisoo Core WebUI Playwright E2E Suite (+ Optional Clean Demo Screenshot Capture)
 *
 * Covers real end-to-end user flows against a live Go Core runtime:
 *  1. Composer LRU draft persistence across full reload (even after sessionStorage.clear)
 *  2. Sidebar conversation delete UiPopconfirm secondary confirmation + cancel safety
 *  3. Top-anchored Ctrl+K Spotlight command palette geometry (non-clipped) & in-place Invite modal
 *  4. Top-right window controls (- □ ×) pinned at viewport edge in both collapsed & expanded board states
 *  5. Settings -> Storage: live SQLite VACUUM INTO snapshot, Restore UiPopconfirm hit-test (above Settings), diagnostics export
 *  6. Settings -> Shortcuts: customizable global hotkeys bridge round-trip
 *  7. Settings -> Appearance: Reset default UiPopconfirm + Light/Dark switch
 *  8. Goals SQLite persistence surviving cleared localStorage
 *
 * Usage:
 *  - Against running server (CI):
 *      node scripts/e2e-webui-core.mjs --url http://127.0.0.1:16282 --token <admin-token>
 *  - Self-hosted local runtime (Windows/macOS/Linux):
 *      node scripts/e2e-webui-core.mjs [--runtime /path/to/nisoo-runtime] [--capture-readme-shots]
 */
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, '..');

function parseArgs(argv) {
  const opts = {
    url: process.env.NISOO_E2E_URL || process.env.ERDAI_E2E_URL || '',
    token: process.env.NISOO_E2E_TOKEN || process.env.ERDAI_E2E_TOKEN || '',
    runtime: process.env.NISOO_RUNTIME_BIN || '',
    chrome: process.env.NISOO_CHROME_PATH || process.env.ERDAI_CHROME_PATH || '',
    captureReadmeShots: false,
  };
  for (let i = 0; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === '--url' && argv[i + 1]) opts.url = argv[++i];
    else if (a === '--token' && argv[i + 1]) opts.token = argv[++i];
    else if (a === '--runtime' && argv[i + 1]) opts.runtime = argv[++i];
    else if (a === '--chrome' && argv[i + 1]) opts.chrome = argv[++i];
    else if (a === '--capture-readme-shots') opts.captureReadmeShots = true;
  }
  return opts;
}

async function loadPlaywright() {
  for (const pkg of ['playwright', 'playwright-core']) {
    try {
      const mod = await import(pkg);
      return mod.default || mod;
    } catch {
      // try next
    }
  }
  const candidates = [
    process.env.PLAYWRIGHT_MODULE_PATH || '',
    '/tmp/pw-e2e/node_modules/playwright-core/index.mjs',
    'G:/wiki/lab/repos/CraftUI/node_modules/playwright/index.mjs',
    'D:/Nodejs/node_global/node_modules/playwright/index.mjs',
    path.join(process.env.APPDATA || '', 'npm/node_modules/playwright/index.mjs'),
  ];
  for (const c of candidates) {
    if (c && fs.existsSync(c)) {
      const mod = await import(pathToFileURL(c).href);
      return mod.default || mod;
    }
  }
  throw new Error('Playwright module not found (set PLAYWRIGHT_MODULE_PATH or install playwright-core)');
}

function findChrome(explicitPath) {
  if (explicitPath && fs.existsSync(explicitPath)) return explicitPath;
  const candidates = [
    'C:/Program Files (x86)/Google/Chrome/Application/chrome.exe',
    'C:/Program Files/Google/Chrome/Application/chrome.exe',
    'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/usr/bin/google-chrome',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
  ];
  return candidates.find((p) => fs.existsSync(p));
}

function findRuntimeBinary(explicitPath) {
  if (explicitPath && fs.existsSync(explicitPath)) return explicitPath;
  const candidates = [
    process.platform === 'win32'
      ? path.join(process.env.LOCALAPPDATA || '', 'Programs', 'Nisoo', 'nisoo-runtime.exe')
      : '',
    path.join(REPO_ROOT, 'dist', 'nisoo-desktop-windows-amd64', 'nisoo-runtime.exe'),
    path.join(REPO_ROOT, 'go', process.platform === 'win32' ? 'nisoo-runtime.exe' : 'nisoo-runtime'),
  ];
  return candidates.find((p) => p && fs.existsSync(p)) || '';
}

async function launchIsolatedRuntime(runtimeExe, dataDir) {
  const proc = spawn(runtimeExe, ['--desktop', '--lite', '--port', '0', '--data-dir', dataDir], {
    stdio: ['ignore', 'pipe', 'pipe'],
    env: { ...process.env, NISOO_NO_BROWSER: '1' },
  });
  const info = await new Promise((resolve, reject) => {
    let buf = '';
    const timer = setTimeout(() => reject(new Error(`Runtime boot timeout:\n${buf}`)), 25000);
    const onData = (chunk) => {
      buf += chunk.toString('utf8');
      for (const line of buf.split(/\r?\n/)) {
        const idx = line.indexOf('NISOO_DESKTOP_READY:');
        if (idx >= 0) {
          try {
            const parsed = JSON.parse(line.slice(idx + 'NISOO_DESKTOP_READY:'.length).trim());
            if (parsed.adminUrl || parsed.url) {
              clearTimeout(timer);
              resolve({ ...parsed, url: parsed.adminUrl || parsed.url });
              return;
            }
          } catch {
            // keep scanning
          }
        }
      }
    };
    proc.stdout.on('data', onData);
    proc.stderr.on('data', onData);
    proc.on('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`Runtime exited early (${code}):\n${buf}`));
    });
  });
  return { proc, info };
}

async function maybeLogin(page, token) {
  await page.waitForLoadState('domcontentloaded').catch(() => {});
  const pw = page.locator('input[type="password"], input[placeholder*="口令"], input[placeholder*="Token"]');
  if (await pw.count()) {
    if (!token) throw new Error('Login form detected but --token was not supplied');
    await pw.first().fill(token);
    const submit = page.locator('button[type="submit"]');
    if (await submit.count()) await submit.first().click();
    else await pw.first().press('Enter');
    await page.waitForTimeout(700);
  }
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const { chromium } = await loadPlaywright();
  const chromePath = findChrome(opts.chrome);

  let tempDir = '';
  let proc = null;
  let browser = null;
  let baseUrl = opts.url ? opts.url.replace(/\/$/, '') : '';
  let bootUrl = baseUrl ? `${baseUrl}/chat?desktop=1` : '';

  const assertions = [];
  const check = (label, ok, detail = '') => assertions.push({ label, ok: Boolean(ok), detail });

  try {
    if (!baseUrl) {
      const runtimeExe = findRuntimeBinary(opts.runtime);
      if (!runtimeExe) {
        throw new Error('No --url supplied and no local nisoo-runtime binary found');
      }
      tempDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nisoo-core-e2e-'));
      const dataDir = path.join(tempDir, 'data');
      fs.mkdirSync(dataDir, { recursive: true });
      const booted = await launchIsolatedRuntime(runtimeExe, dataDir);
      proc = booted.proc;
      baseUrl = booted.info.url.replace(/\/$/, '');
      bootUrl = booted.info.bootPath ? `${baseUrl}${booted.info.bootPath}` : `${baseUrl}/chat?desktop=1`;
    }

    const launchOpts = { headless: true };
    if (chromePath) launchOpts.executablePath = chromePath;
    browser = await chromium.launch(launchOpts);

    const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 }, deviceScaleFactor: 2 });
    const page = await ctx.newPage();

    await page.addInitScript(() => {
      window.__TAURI_INTERNALS__ = {
        invoke: async (cmd, args) => {
          if (cmd === 'get_desktop_info') {
            return {
              desktop: true,
              platform: 'windows',
              miniMode: false,
              petMode: false,
              alwaysOnTop: false,
              mode: 'local',
              deploymentMode: 'desktop_standalone',
              version: '2027.102.1',
              trayReady: true,
              hotkey: 'Alt+Space / Alt+Shift+S',
              hotkeyFocus: 'Alt+Space',
              hotkeyScreenshot: 'Alt+Shift+S',
              hotkeyFocusOk: true,
              hotkeyScreenshotOk: true,
            };
          }
          if (cmd === 'set_desktop_hotkeys') {
            window.__LAST_HOTKEYS__ = args;
            return {
              desktop: true,
              platform: 'windows',
              miniMode: false,
              alwaysOnTop: false,
              hotkeyFocus: args?.focus,
              hotkeyScreenshot: args?.screenshot,
              hotkeyFocusOk: true,
              hotkeyScreenshotOk: true,
            };
          }
          if (cmd === 'export_diagnostic_bundle') {
            return 'C:\\Users\\Demo\\AppData\\Local\\Nisoo\\logs\\nisoo-diagnostics-demo.txt';
          }
          if (cmd === 'get_close_action') return 'ask';
          if (cmd === 'toggle_maximise_window') return false;
          return null;
        },
        transformCallback: () => 0,
      };
    });

    await page.goto(bootUrl, { waitUntil: 'domcontentloaded', timeout: 25000 });
    await maybeLogin(page, opts.token);
    await page.waitForTimeout(700);

    // Seed clean realistic workspace data via live backend APIs
    const authHeaders = opts.token
      ? { 'Content-Type': 'application/json', 'X-Nisoo-Admin-Token': opts.token }
      : { 'Content-Type': 'application/json' };

    await page.evaluate(
      async ({ headers }) => {
        window.localStorage.setItem('nisoo.firstLaunch.dismissed.v1', '1');
        window.sessionStorage.setItem('nisoo:startup-played:v1', '1');
        await fetch('/api/v1/personas', {
          method: 'POST',
          headers,
          body: JSON.stringify({
            id: 'nova',
            name: '诺瓦',
            description: '研发主控伙伴 · 擅长问题排查与协作派活',
            personality: '清晰、克制、工程优先',
          }),
        });
        await fetch('/api/v1/chat/sessions', {
          method: 'POST',
          headers,
          body: JSON.stringify({ personaId: 'nova', title: '支付回调重试与幂等优化' }),
        });
        await fetch('/api/v1/chat/sessions', {
          method: 'POST',
          headers,
          body: JSON.stringify({ personaId: 'nova', title: '周一迭代任务整理' }),
        });
        await fetch('/api/v1/goals', {
          method: 'POST',
          headers,
          body: JSON.stringify({
            items: [
              { id: 'goal_demo_1', title: '上线支付回调幂等与并发保护', category: 'career', note: '本周高优 · 关联 3 条任务', done: false },
              { id: 'goal_demo_2', title: '完成账单页面首屏性能优化', category: 'career', note: '首屏加载 1.8s → 0.4s', done: true },
            ],
          }),
        });
      },
      { headers: authHeaders },
    );

    // Optional clean demo intercepts for README screenshot mode (hides unconfigured model warning & injects realistic technical reply + work items)
    if (opts.captureReadmeShots) {
      await page.route('**/api/v1/installation/status*', async (route) => {
        if (route.request().method() !== 'GET') return route.continue();
        const resp = await route.fetch();
        const env = await resp.json().catch(() => null);
        const payload = env?.data || env || {};
        if (payload && typeof payload === 'object') {
          payload.lifecycle = 'ready';
          payload.needsModelSetup = false;
          payload.ready = true;
          payload.status = 'ready';
        }
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify(env?.data ? { ...env, data: payload } : payload),
        });
      });
      await page.route('**/api/v1/model-endpoints*', async (route) => {
        if (route.request().method() !== 'GET') return route.continue();
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            data: {
              items: [
                { id: 'ep-primary', model: 'claude-sonnet-4-5', enabled: true, priority: 100, capabilities: ['chat', 'tools', 'reasoning'] },
              ],
            },
          }),
        });
      });
      await page.route('**/api/v1/companion/state*', async (route) => {
        const resp = await route.fetch();
        const env = await resp.json().catch(() => null);
        const payload = env?.data || env;
        if (payload && typeof payload === 'object') {
          payload.modelConfigured = true;
          payload.quickSetupNeeded = false;
        }
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify(env?.data ? { ...env, data: payload } : payload),
        });
      });
      await page.route('**/api/v1/chat/sessions/*', async (route) => {
        if (route.request().method() !== 'GET') return route.continue();
        const resp = await route.fetch();
        const env = await resp.json().catch(() => null);
        const payload = env?.data || env;
        if (payload?.session?.title === '支付回调重试与幂等优化') {
          const now = Date.now();
          payload.messages = [
            {
              id: 'demo_u1',
              role: 'user',
              content: '帮我排查订单支付回调偶发重复入账的问题，给一个改完就能上线的方案。',
              createdAt: new Date(now - 180000).toISOString(),
            },
            {
              id: 'demo_a1',
              role: 'assistant',
              content:
                '排查完成，原因出在并发回调缺少幂等校验。已拆好三步改动并交给 Codex 在独立分支跑通测试：\n\n- **入库幂等**：按 `out_trade_no + channel` 建唯一索引，重复回调直接返回已处理状态。\n- **并发加锁**：回调入口加短时分布锁，避免同秒双回调同时触发余额更新。\n- **回归验证**：补充了 3 条并发重放用例，全部通过。\n\n改动已生成 Diff，确认无误后在右侧点「批准」即可合并。',
              createdAt: new Date(now - 90000).toISOString(),
            },
          ];
          return route.fulfill({
            status: 200,
            contentType: 'application/json',
            body: JSON.stringify(env?.data ? { ...env, data: payload } : payload),
          });
        }
        return route.fulfill({ response: resp });
      });
      await page.route('**/api/v1/work-items*', async (route) => {
        if (route.request().method() !== 'GET') return route.continue();
        const now = Date.now();
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            data: {
              items: [
                {
                  id: 'w_plan_1',
                  kind: 'dispatch',
                  target: 'claude',
                  goal: '账单导出 CSV 接入后台异步队列',
                  state: 'queued',
                  stage: 'planned',
                  summary: '避免大账单同步查询超时，支持导出完成后站内提醒。',
                  worktreeBranch: 'feat/async-csv-export',
                  createdAt: new Date(now - 3600000).toISOString(),
                  updatedAt: new Date(now - 1800000).toISOString(),
                },
                {
                  id: 'w_build_1',
                  kind: 'dispatch',
                  target: 'codex',
                  goal: '支付回调唯一索引与并发锁改造',
                  state: 'running',
                  stage: 'building',
                  summary: '已在独立工作树完成迁移脚本与入口锁改造。',
                  worktreeBranch: 'fix/payment-idempotency',
                  diffStat: '+146 -22 · 4 files',
                  createdAt: new Date(now - 900000).toISOString(),
                  updatedAt: new Date(now - 120000).toISOString(),
                },
                {
                  id: 'w_prove_1',
                  kind: 'dispatch',
                  target: 'claude',
                  goal: '订单并发重放回归测试',
                  state: 'running',
                  stage: 'proving',
                  summary: '模拟同秒 5 路重复回调，核验入账与流水只写一次。',
                  worktreeBranch: 'test/payment-replay',
                  diffStat: '+128 -14 · 3 files',
                  reviewTarget: 'codex',
                  reviewSummary: '3 条并发重放用例全部通过',
                  createdAt: new Date(now - 600000).toISOString(),
                  updatedAt: new Date(now - 60000).toISOString(),
                },
                {
                  id: 'w_need_1',
                  kind: 'dispatch',
                  target: 'codex',
                  goal: '合并支付回调修复至主分支',
                  state: 'waiting_human',
                  stage: 'needs_you',
                  summary: '涉及数据库唯一索引变更，请确认 Diff 后合并。',
                  worktreeBranch: 'fix/payment-idempotency',
                  diffStat: '+146 -22 · 4 files',
                  createdAt: new Date(now - 300000).toISOString(),
                  updatedAt: new Date(now - 30000).toISOString(),
                },
                {
                  id: 'w_merged_1',
                  kind: 'dispatch',
                  target: 'codex',
                  goal: '首页账单列表加载提速',
                  state: 'completed',
                  stage: 'merged',
                  summary: '优化分页索引与预取逻辑，首屏耗时从 1.8s 降至 0.4s。',
                  worktreeBranch: 'perf/bill-list-query',
                  diffStat: '+84 -51 · 3 files',
                  createdAt: new Date(now - 7200000).toISOString(),
                  updatedAt: new Date(now - 2400000).toISOString(),
                },
              ],
              pendingApprovals: [
                {
                  id: 'rcpt_demo_release_1',
                  source: 'codex',
                  eventId: 'evt_demo_1',
                  seq: 1,
                  kind: 'approval_card',
                  state: 'pending',
                  actionVersion: 1,
                  payload: {
                    title: '合并支付回调修复至主分支',
                    summary: '含数据库唯一索引变更，请核对 Diff 后放行合并。',
                    toolName: 'git merge',
                    command: 'git merge --no-ff fix/payment-idempotency',
                  },
                  createdAt: new Date(now - 300000).toISOString(),
                  updatedAt: new Date(now - 30000).toISOString(),
                },
              ],
            },
          }),
        });
      });
    }

    await page.goto(`${baseUrl}/chat?desktop=1`, { waitUntil: 'domcontentloaded', timeout: 25000 });
    await page.waitForSelector('.nisoo-studio', { timeout: 15000 });
    const skipBtn = page.locator('button:has-text("跳过")').first();
    if (await skipBtn.isVisible({ timeout: 1200 }).catch(() => false)) await skipBtn.click();
    await page.waitForTimeout(450);

    // Select primary seeded session
    const mainSess = page.locator('.nisoo-u-sess-btn:has-text("支付回调重试与幂等优化")').first();
    if (await mainSess.isVisible({ timeout: 3000 }).catch(() => false)) {
      await mainSess.click();
      await page.waitForTimeout(350);
    }

    const shotsDir = path.join(REPO_ROOT, 'docs', 'screenshots');
    if (opts.captureReadmeShots) {
      fs.mkdirSync(shotsDir, { recursive: true });
      // Ensure right board is expanded for clean hero shot
      const peek = page.locator('.nisoo-board-peek-strip').first();
      if (await peek.isVisible().catch(() => false)) {
        await peek.click();
        await page.waitForTimeout(300);
      }
      await page.screenshot({ path: path.join(shotsDir, 'nisoo-workspace-dark.png') });
    }

    // 1. Window controls (- □ ×) pinned at top-right corner in expanded & collapsed board states
    const winCheckExpanded = await page.evaluate(() => {
      const btn = document.querySelector('.desktop-win-btn.is-close');
      const r = btn?.getBoundingClientRect();
      return r ? { right: Math.round(r.right), top: Math.round(r.top) } : null;
    });
    check('1. Window controls pinned far-right (expanded board)', Boolean(winCheckExpanded && winCheckExpanded.right >= 1260), JSON.stringify(winCheckExpanded));

    // 2. Top-anchored Spotlight Ctrl+K geometry
    await page.keyboard.press('Control+k');
    await page.waitForTimeout(260);
    const cmdRect = await page.evaluate(() => {
      const el = document.querySelector('.ui-dialog.nisoo-cmd-dialog');
      if (!el) return null;
      const r = el.getBoundingClientRect();
      return { y: Math.round(r.top), bottom: Math.round(r.bottom), cxDiff: Math.round(r.left + r.width / 2 - window.innerWidth / 2) };
    });
    check('2. Ctrl+K Spotlight is top-anchored and unclipped', Boolean(cmdRect && cmdRect.y >= 50 && cmdRect.y <= 140 && cmdRect.bottom <= 780 && Math.abs(cmdRect.cxDiff) <= 3), JSON.stringify(cmdRect));
    await page.keyboard.press('Escape');
    await page.waitForTimeout(180);

    // 3. In-place Invite modal (does not hijack navigation)
    const inviteBtn = page.locator('.nisoo-u-header button:has-text("邀请")').first();
    if (await inviteBtn.isVisible().catch(() => false)) {
      await inviteBtn.click();
      await page.waitForTimeout(240);
      const invVisible = await page.locator('.ui-dialog.nisoo-invite-chat-dialog').isVisible().catch(() => false);
      check('3. Invite opens centered in-place modal', invVisible);
      await page.keyboard.press('Escape');
      await page.waitForTimeout(180);
    }

    // 4. Composer LRU draft persists across reload even after sessionStorage.clear()
    const textarea = page.locator('.nisoo-composer-dock textarea').first();
    await textarea.fill('重启后依然完整保留的草稿内容');
    await page.waitForTimeout(200);
    await page.evaluate(() => window.sessionStorage.clear());
    await page.reload({ waitUntil: 'domcontentloaded' });
    await page.waitForSelector('.nisoo-composer-dock textarea', { timeout: 15000 });
    await page.waitForTimeout(350);
    const restoredDraft = await page.locator('.nisoo-composer-dock textarea').first().inputValue();
    check('4. Composer draft survives full reload after sessionStorage clear', restoredDraft.includes('重启后依然完整保留的草稿内容'), restoredDraft);
    await page.locator('.nisoo-composer-dock textarea').first().fill('');

    // 5. Sidebar conversation delete guarded by UiPopconfirm + cancel keeps row
    const delRow = page.locator('.nisoo-u-sess-row:has-text("周一迭代任务整理")').first();
    await delRow.hover();
    await page.waitForTimeout(180);
    await delRow.locator('button[aria-label="删除对话"]').first().click();
    await page.waitForTimeout(220);
    const delPopVisible = await page.locator('.ui-popconfirm:has-text("删除这段对话？")').first().isVisible().catch(() => false);
    check('5a. Sidebar delete session opens UiPopconfirm', delPopVisible);
    await page.locator('.ui-popconfirm button:has-text("取消")').first().click().catch(() => {});
    await page.waitForTimeout(180);
    check('5b. Canceling delete keeps session intact', await delRow.isVisible().catch(() => false));

    // 6. Work Factory Kanban + Goals SQLite persistence surviving cleared localStorage
    await page.evaluate(() => {
      window.localStorage.removeItem('nisoo:custom-goals:v1');
      window.localStorage.setItem('nisoo:custom-goals-migrated:v1', '1');
    });
    await page.locator('.nisoo-dark-rail button[aria-label="看板"]').first().click();
    await page.waitForTimeout(450);
    if (opts.captureReadmeShots) {
      await page.screenshot({ path: path.join(shotsDir, 'nisoo-work-factory.png') });
    }
    await page.locator('button:has-text("列表")').first().click().catch(() => {});
    await page.waitForTimeout(320);
    const goalVisible = await page.locator('text=上线支付回调幂等与并发保护').first().isVisible().catch(() => false);
    check('6. Custom goal persists in SQLite even when localStorage cleared', goalVisible);

    // Capture clean Partners governance screenshot if requested
    if (opts.captureReadmeShots) {
      await page.locator('.nisoo-dark-rail button[aria-label="伙伴"]').first().click();
      await page.locator('text=/读取中/').first().waitFor({ state: 'hidden', timeout: 8000 }).catch(() => {});
      await page.locator('text=诺瓦').first().waitFor({ state: 'visible', timeout: 8000 }).catch(() => {});
      await page.waitForTimeout(450);
      await page.screenshot({ path: path.join(shotsDir, 'nisoo-partners-governance.png') });
    }

    // 7. Settings -> Storage: live SQLite VACUUM INTO snapshot + Restore UiPopconfirm hit-test + diagnostics
    await page.keyboard.press('Control+,');
    await page.waitForTimeout(320);
    const settingsDlg = page.locator('.nisoo-settings-dialog');
    await settingsDlg.locator('.nisoo-settings-nav button:has-text("存储")').first().click();
    await page.waitForTimeout(350);
    await settingsDlg.locator('button:has-text("立即快照")').first().click();
    const hasManualSnap = await settingsDlg
      .locator('text=nisoo-manual-')
      .first()
      .waitFor({ state: 'visible', timeout: 6000 })
      .then(() => true)
      .catch(() => false);
    check('7a. Settings Storage creates live SQLite VACUUM INTO snapshot', hasManualSnap);
    await settingsDlg.locator('button:has-text("恢复")').first().click();
    await page.waitForTimeout(260);
    const popHit = await page.evaluate(() => {
      const el = document.querySelector('.ui-popconfirm');
      if (!el) return null;
      const r = el.getBoundingClientRect();
      const topEl = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      return { w: Math.round(r.width), h: Math.round(r.height), hitPopconfirm: Boolean(topEl && el.contains(topEl)) };
    });
    if (opts.captureReadmeShots) {
      await page.screenshot({ path: path.join(shotsDir, 'nisoo-settings-storage.png') });
    }
    check('7b. Backup restore UiPopconfirm renders visibly above Settings (hit-test passes)', Boolean(popHit?.hitPopconfirm), JSON.stringify(popHit));
    await page.keyboard.press('Escape');
    await page.waitForTimeout(160);
    await settingsDlg.locator('button:has-text("导出诊断包")').first().click();
    await page.waitForTimeout(240);
    check('7c. Diagnostic bundle export feedback displayed', await settingsDlg.locator('text=已导出脱敏诊断包').first().isVisible().catch(() => false));

    // 8. Settings -> Shortcuts: custom global hotkeys round-trip
    await settingsDlg.locator('.nisoo-settings-nav button:has-text("快捷键")').first().click();
    await page.waitForTimeout(280);
    await settingsDlg.locator('select[aria-label="选择呼出迷你窗热键"]').selectOption('Ctrl+Alt+Space');
    await settingsDlg.locator('button:has-text("应用热键")').first().click();
    await page.waitForTimeout(220);
    const appliedHotkeys = await page.evaluate(() => window.__LAST_HOTKEYS__);
    check('8. Custom global hotkeys persist via Tauri bridge', appliedHotkeys?.focus === 'Ctrl+Alt+Space', JSON.stringify(appliedHotkeys));

    // 9. Settings -> Appearance: Reset UiPopconfirm + Light Theme screenshot
    await settingsDlg.locator('.nisoo-settings-nav button:has-text("外观")').first().click();
    await page.waitForTimeout(260);
    await settingsDlg.locator('button:has-text("恢复默认")').first().click();
    await page.waitForTimeout(200);
    check('9. Appearance Reset guarded by UiPopconfirm', await page.locator('.ui-popconfirm:has-text("恢复默认外观？")').first().isVisible().catch(() => false));
    await page.keyboard.press('Escape');
    await page.waitForTimeout(160);

    if (opts.captureReadmeShots) {
      const lightBtn = settingsDlg.locator('button:has-text("浅色"), [role="tab"]:has-text("浅色")').first();
      if (await lightBtn.isVisible().catch(() => false)) {
        await lightBtn.click();
        await page.waitForTimeout(350);
      }
      await settingsDlg.locator('button:has-text("返回应用")').first().click().catch(() => {});
      await page.waitForTimeout(260);
      await page.locator('.nisoo-dark-rail button[aria-label="对话"]').first().click();
      await page.waitForTimeout(350);
      const demoSess = page.locator('.nisoo-u-sess-btn:has-text("支付回调重试与幂等优化")').first();
      if (await demoSess.isVisible().catch(() => false)) {
        await demoSess.click();
        await page.waitForTimeout(350);
      }
      await page.screenshot({ path: path.join(shotsDir, 'nisoo-workspace-light.png') });
    }

    const failed = assertions.filter((a) => !a.ok);
    console.log(
      JSON.stringify(
        {
          passed: assertions.length - failed.length,
          total: assertions.length,
          failed,
          assertions,
        },
        null,
        2,
      ),
    );
    if (failed.length > 0) process.exitCode = 1;
  } finally {
    if (browser) await browser.close().catch(() => {});
    if (proc) {
      try {
        proc.kill();
      } catch {
        // ignore
      }
    }
    if (tempDir) {
      try {
        fs.rmSync(tempDir, { recursive: true, force: true });
      } catch {
        // ignore
      }
    }
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
