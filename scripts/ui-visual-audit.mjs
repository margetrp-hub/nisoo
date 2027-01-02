import { spawn, execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

const REPO_ROOT = path.resolve(path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1')), '..');
const PLAYWRIGHT_CANDIDATES = [
  path.join(REPO_ROOT, '..', 'CraftUI', 'node_modules', 'playwright', 'index.mjs'),
  path.join(REPO_ROOT, '..', 'design-assets', 'node_modules', 'playwright', 'index.mjs'),
  path.join(REPO_ROOT, 'go', 'webui', 'node_modules', 'playwright', 'index.mjs'),
];
const CHROME_CANDIDATES = [
  'C:/Program Files (x86)/Google/Chrome/Application/chrome.exe',
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
];

const OUT_DIR = process.argv[2]
  ? path.resolve(process.argv[2])
  : path.join(os.tmpdir(), `nisoo-ui-audit-${Date.now()}`);

function findFirst(list) {
  return list.find((p) => fs.existsSync(p)) || '';
}

function buildTempRuntime(tempDir) {
  const outExe = path.join(tempDir, 'nisoo-runtime-audit.exe');
  console.log('Building fresh isolated nisoo-runtime with updated embedded WebUI...');
  execFileSync('go', ['build', '-trimpath', '-o', outExe, '.'], {
    cwd: path.join(REPO_ROOT, 'go'),
    env: { ...process.env, CGO_ENABLED: '0' },
    stdio: 'inherit',
  });
  return outExe;
}

async function launchIsolatedRuntime(exePath, dataDir) {
  const proc = spawn(exePath, ['--desktop', '--safe-mode', '--port', '0', '--data-dir', dataDir], {
    stdio: ['ignore', 'pipe', 'pipe'],
    env: { ...process.env, NISOO_NO_BROWSER: '1' },
  });

  const info = await new Promise((resolve, reject) => {
    let buf = '';
    const timer = setTimeout(() => reject(new Error(`Runtime boot timeout:\n${buf}`)), 25000);
    const onData = (chunk) => {
      buf += chunk.toString('utf8');
      for (const line of buf.split(/\r?\n/)) {
        const idx = line.indexOf('ERDAI_DESKTOP_READY:');
        if (idx >= 0) {
          try {
            const parsed = JSON.parse(line.slice(idx + 'ERDAI_DESKTOP_READY:'.length).trim());
            if (parsed.adminUrl || parsed.url) {
              clearTimeout(timer);
              resolve({ ...parsed, url: parsed.adminUrl || parsed.url });
              return;
            }
          } catch { /* wait */ }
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

async function inspectViewport(page, name) {
  const metrics = await page.evaluate(() => {
    const html = document.documentElement;
    const header = document.querySelector('.nisoo-u-header, .muse-floating-header');
    const headerRect = header ? header.getBoundingClientRect() : null;
    const overflowEls = [];
    if (header) {
      for (const btn of header.querySelectorAll('button, select')) {
        const r = btn.getBoundingClientRect();
        if (r.width > 0 && r.right > window.innerWidth + 1) {
          overflowEls.push({ label: btn.getAttribute('aria-label') || btn.textContent?.trim(), right: Math.round(r.right), vw: window.innerWidth });
        }
      }
    }
    const visibleText = document.body.innerText || '';
    const hasForegroundWorkshop = /创意工坊/.test(visibleText) && !document.querySelector('dialog[open]');
    const composerBar = document.querySelector('.nisoo-unified-composer-bar');
    const composerBarHeight = composerBar ? Math.round(composerBar.getBoundingClientRect().height) : 0;
    const sendBtn = document.querySelector('.nisoo-uc-send-btn');
    const sendRect = sendBtn ? sendBtn.getBoundingClientRect() : null;
    const centerPane = document.querySelector('.muse-center-pane');
    const centerRect = centerPane ? centerPane.getBoundingClientRect() : null;
    const sendBtnClipped = Boolean(
      sendRect && (sendRect.right > (centerRect ? centerRect.right : window.innerWidth) + 1 || sendRect.right > window.innerWidth + 1),
    );
    const isDarkActive =
      html.dataset.mode === 'dark' ||
      html.dataset.uiMode === 'dark' ||
      html.dataset.erdaiTheme === 'midnight' ||
      html.dataset.erdaiTheme === 'ohlao' ||
      html.classList.contains('dark');
    const floatingCollapsed = Boolean(document.querySelector('.nisoo-float-companion.is-collapsed'));
    const floatEl = document.querySelector('.nisoo-float-companion');
    const msgsEl = document.querySelector('.assistant-chat-messages');
    const floatRect = floatEl ? floatEl.getBoundingClientRect() : null;
    const msgsRect = msgsEl ? msgsEl.getBoundingClientRect() : null;
    const floatPos = floatEl ? getComputedStyle(floatEl).position : '';
    return {
      vw: window.innerWidth,
      vh: window.innerHeight,
      scrollWidth: html.scrollWidth,
      overflowX: html.scrollWidth > window.innerWidth + 1,
      headerRightOverflow: overflowEls,
      headerHeight: headerRect ? Math.round(headerRect.height) : 0,
      hasForegroundWorkshop,
      darkRailWidth: Math.round(document.querySelector('.nisoo-dark-rail')?.getBoundingClientRect().width || 0),
      sidebarWidth: Math.round(document.querySelector('.nisoo-u-session-col')?.getBoundingClientRect().width || 0),
      rightBoardWidth: Math.round(document.querySelector('.nisoo-right-board')?.getBoundingClientRect().width || 0),
      peekStripWidth: Math.round(document.querySelector('.nisoo-board-peek-strip')?.getBoundingClientRect().width || 0),
      floatingCompanionVisible: Boolean(
        floatEl && getComputedStyle(floatEl).display !== 'none',
      ),
      floatingPos: floatPos,
      floatingBottom: floatRect ? Math.round(floatRect.bottom) : 0,
      messagesTop: msgsRect ? Math.round(msgsRect.top) : 0,
      floatingCollapsed,
      hasUnifiedComposer: Boolean(document.querySelector('.nisoo-unified-composer')),
      composerBarHeight,
      sendBtnClipped,
      isDarkActive,
      userMsgCount: document.querySelectorAll('.assistant-msg-user').length,
      traceCount: document.querySelectorAll('.nisoo-trace-strip').length,
      inlineApprovalCount: document.querySelectorAll('.nisoo-inline-approval-card').length,
      boardApprovalCount: document.querySelectorAll('.nisoo-board-approval-card').length,
    };
  });
  await page.screenshot({ path: path.join(OUT_DIR, `${name}.png`) });
  return { name, ...metrics };
}

async function main() {
  fs.mkdirSync(OUT_DIR, { recursive: true });
  const tempDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nisoo-audit-run-'));
  const dataDir = path.join(tempDir, 'data');
  fs.mkdirSync(dataDir, { recursive: true });

  const pwPath = findFirst(PLAYWRIGHT_CANDIDATES);
  const chromePath = findFirst(CHROME_CANDIDATES);
  if (!pwPath || !chromePath) {
    throw new Error(`Missing Playwright (${pwPath}) or Chrome (${chromePath})`);
  }

  let proc = null;
  let browser = null;
  const consoleErrors = [];
  const report = { shots: [], interactions: {}, consoleErrors };

  try {
    const exePath = buildTempRuntime(tempDir);
    const booted = await launchIsolatedRuntime(exePath, dataDir);
    proc = booted.proc;
    const baseUrl = booted.info.url.replace(/\/$/, '');
    const bootUrl = booted.info.bootPath ? `${baseUrl}${booted.info.bootPath}` : `${baseUrl}/chat?desktop=1`;

    const { chromium } = await import(pathToFileURL(pwPath).href);
    browser = await chromium.launch({ executablePath: chromePath, headless: true });

    // --- DESKTOP 1240x800 ---
    const dCtx = await browser.newContext({ viewport: { width: 1240, height: 800 }, deviceScaleFactor: 2 });
    const page = await dCtx.newPage();
    await page.addInitScript(() => {
      window.go = {
        main: {
          App: {
            GetDesktopInfo: async () => ({
              desktop: true, miniMode: false, petMode: false, alwaysOnTop: false,
              mode: 'local', deploymentMode: 'desktop_standalone', version: '1.4.3',
              trayReady: true, hotkey: 'Alt+Space / Alt+Shift+S',
            }),
            GetCloseAction: async () => 'ask',
            SetCloseAction: async () => {},
            SetMaximizeButtonRect: async () => {},
            ShowWindowSystemMenu: async () => true,
            SyncWindowAppearance: async () => {},
            MinimiseWindow: async () => {},
            ToggleMaximiseWindow: async () => false,
            HideToTray: async () => {},
            CloseWindow: async () => {},
            QuitApp: async () => {},
            SetPetMode: async () => false,
            SetPetDisplayMode: async () => 'off',
            ToggleAlwaysOnTop: async () => false,
          },
        },
      };
    });
    page.on('console', (msg) => {
      if (msg.type() === 'error') consoleErrors.push(msg.text());
    });
    page.on('pageerror', (err) => consoleErrors.push(String(err)));

    await page.goto(bootUrl, { waitUntil: 'domcontentloaded', timeout: 20000 });
    await page.waitForTimeout(700);

    // Seed realistic sessions via real /api/v1/chat/sessions (PUT title/pinned) + dismiss FirstLaunch & splash cleanly
    await page.evaluate(async () => {
      window.localStorage.setItem('nisoo.firstLaunch.dismissed.v1', '1');
      window.sessionStorage.setItem('erdai:startup-played:v1', '1');
      const seeds = [
        { title: '日常陪伴', pinned: true },
        { title: '晨间简报解读', pinned: false },
        { title: 'nisoo 原型评审群', pinned: false },
        { title: '周报与简报一起弄', pinned: false },
      ];
      for (const item of seeds) {
        const res = await fetch('/api/v1/chat/sessions', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ personaId: 'aqi' }),
        }).catch(() => null);
        if (res && res.ok) {
          const envelope = await res.json().catch(() => null);
          const created = envelope?.data || envelope;
          if (created?.id) {
            await fetch(`/api/v1/chat/sessions/${encodeURIComponent(created.id)}`, {
              method: 'PUT',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({ title: item.title, pinned: item.pinned }),
            }).catch(() => {});
          }
        }
      }
    });

    const installRichPreviewRoutes = async (targetPage) => {
      const richSessionIdHolder = { id: '' };
      await targetPage.route('**/api/v1/chat/sessions/*', async (route) => {
        const req = route.request();
        if (req.method() !== 'GET') return route.continue();
        const resp = await route.fetch();
        const envelope = await resp.json().catch(() => null);
        const payload = envelope?.data || envelope;
        if (payload?.session?.title === '周报与简报一起弄') {
          richSessionIdHolder.id = payload.session.id;
          const now = Date.now();
          payload.messages = [
            {
              id: 'demo-u1',
              role: 'user',
              content: '把这周的资料整理成简报，周报也一起写了，发之前给我看。',
              createdAt: new Date(now - 240000).toISOString(),
            },
            {
              id: 'demo-a1',
              role: 'assistant',
              content: '好，我来安排。简报在并行整理，周报草稿 v3 已备好，发出前需要你批准这一处。',
              createdAt: new Date(now - 180000).toISOString(),
            },
            {
              id: 'demo-u2',
              role: 'user',
              content: '顺便盯一下竞品这周有没有大动作。',
              createdAt: new Date(now - 120000).toISOString(),
            },
            {
              id: 'demo-a2',
              role: 'assistant',
              content: '已并入「竞品动态盯梢」，每周一汇总，异常才上报，不打扰你。',
              createdAt: new Date(now - 60000).toISOString(),
            },
          ];
          const wrapped = envelope?.data ? { ...envelope, data: payload } : payload;
          return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(wrapped) });
        }
        return route.fulfill({ response: resp });
      });

      await targetPage.route('**/api/v1/execution-receipts**', async (route) => {
        const url = route.request().url();
        if (richSessionIdHolder.id && url.includes(encodeURIComponent(richSessionIdHolder.id))) {
          const nowIso = new Date().toISOString();
          const body = {
            data: {
              items: [
                {
                  id: 'rcpt-trace-1',
                  sessionId: richSessionIdHolder.id,
                  source: 'swarm',
                  eventId: 'evt-1',
                  seq: 1,
                  kind: 'command_receipt',
                  state: 'verified',
                  actionVersion: 1,
                  payload: {
                    afterMessageId: 'demo-a1',
                    agent: 'muse',
                    pipeline: 'Gemini 长读 → 豆包成稿 → Claude 评审',
                    tokens: '~8,420 tokens',
                    duration: '46s',
                    exitCode: 0,
                    output: '已完成 14 份文档归档并生成周报草稿 v3（已核验引用来源）。',
                  },
                  createdAt: nowIso,
                  updatedAt: nowIso,
                },
                {
                  id: 'rcpt-trace-2',
                  sessionId: richSessionIdHolder.id,
                  source: 'swarm',
                  eventId: 'evt-1b',
                  seq: 2,
                  kind: 'command_receipt',
                  state: 'completed',
                  actionVersion: 1,
                  payload: {
                    afterMessageId: 'demo-a2',
                    agent: 'muse',
                    pipeline: 'Muse 定时巡检 + 竞品动态盯梢',
                    exitCode: 0,
                    output: '已并入每周一 09:00 自动巡检任务。',
                  },
                  createdAt: nowIso,
                  updatedAt: nowIso,
                },
                {
                  id: 'rcpt-approve-1',
                  sessionId: richSessionIdHolder.id,
                  source: 'native-agent',
                  eventId: 'evt-2',
                  seq: 3,
                  kind: 'approval_card',
                  state: 'pending',
                  actionVersion: 1,
                  payload: {
                    target: '发送周报到团队群',
                    summary: '对外发送一律等你点头。也可以点右屏窄条，在待确认列表里批。',
                    scope: 'channel:team_group_send',
                  },
                  createdAt: nowIso,
                  updatedAt: nowIso,
                },
              ],
            },
          };
          return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
        }
        return route.continue();
      });
    };

    await installRichPreviewRoutes(page);

    await page.goto(`${baseUrl}/chat?desktop=1`, { waitUntil: 'domcontentloaded', timeout: 20000 });
    await page.waitForSelector('.muse-shell', { timeout: 20000 });
    const skipIntro = page.locator('button:has-text("跳过开场")').first();
    if (await skipIntro.isVisible({ timeout: 2500 }).catch(() => false)) {
      await skipIntro.click();
      await page.waitForTimeout(350);
    }
    await page.waitForSelector('.nisoo-unified-composer', { timeout: 10000 });
    // Open the seeded rich conversation session so Module 1 (bubbles + trace + inline amber approval) is rendered live
    const scrollChatToBottom = async (targetPage) => {
      await targetPage.evaluate(() => {
        const scroller = document.querySelector('.assistant-chat-messages');
        if (scroller) scroller.scrollTop = scroller.scrollHeight;
      });
      await targetPage.waitForTimeout(180);
    };

    const richSessBtn = page.locator('.nisoo-u-sess-btn:has-text("周报与简报一起弄")').first();
    if (await richSessBtn.isVisible({ timeout: 5000 }).catch(() => false)) {
      await richSessBtn.click();
      await page.waitForSelector('.nisoo-inline-approval-card', { timeout: 5000 }).catch(() => {});
    }
    await page.mouse.move(640, 240);
    await page.waitForTimeout(350);
    await scrollChatToBottom(page);

    // 1. Desktop Unified Default (rich chat stream + 2-line trace + inline amber approval + floating 阿栖 + right peek strip)
    report.shots.push(await inspectViewport(page, '01_desktop_unified_light'));

    // 1b. Open custom composer Model Popover to verify Module 2 custom popovers (no native <select>)
    const modelChipBtn = page.locator('.nisoo-uc-chip-btn[aria-label="切换当前执行模型"]').first();
    if (await modelChipBtn.isVisible().catch(() => false)) {
      await modelChipBtn.click();
      await page.waitForTimeout(250);
      report.shots.push(await inspectViewport(page, '01b_desktop_composer_popover'));
      await page.keyboard.press('Escape');
      await page.waitForTimeout(150);
    }

    // 1c. Module 4: Hover AI message -> click `旁聊` to open SideChatDrawer + switch left filter to `旁聊`
    const firstAiMsg = page.locator('.assistant-msg-assistant').first();
    if (await firstAiMsg.isVisible().catch(() => false)) {
      await firstAiMsg.hover();
      await page.waitForTimeout(150);
      const sideBtn = firstAiMsg.locator('button:has-text("旁聊")').first();
      if (await sideBtn.isVisible().catch(() => false)) {
        await sideBtn.click();
        await page.waitForTimeout(250);
      }
    }
    const sideTabBtn = page.locator('.nisoo-u-filter-seg button:has-text("旁聊")').first();
    if (await sideTabBtn.isVisible().catch(() => false)) {
      await sideTabBtn.click();
      await page.waitForTimeout(250);
    }
    report.shots.push(await inspectViewport(page, '01c_desktop_sidechat_tab'));
    await page.keyboard.press('Escape');
    const allTabBtn = page.locator('.nisoo-u-filter-seg button:has-text("全部会话")').first();
    if (await allTabBtn.isVisible().catch(() => false)) {
      await allTabBtn.click();
      await page.waitForTimeout(200);
    }

    // 2. Click right peek strip to expand 看板, then drag BOTH left (+64px) & right (+72px) resizers
    const peekBtn = page.locator('.nisoo-board-peek-strip').first();
    await peekBtn.click();
    await page.waitForTimeout(350);

    const leftBefore = await page.locator('.nisoo-u-session-col').evaluate((el) => Math.round(el.getBoundingClientRect().width));
    const leftHandle = page.locator('.ui-desktop-resizer[data-side="left"]').first();
    const lhBox = await leftHandle.boundingBox();
    if (lhBox) {
      await page.mouse.move(lhBox.x + lhBox.width / 2, lhBox.y + 120);
      await page.mouse.down();
      await page.mouse.move(lhBox.x + lhBox.width / 2 + 64, lhBox.y + 120, { steps: 6 });
      await page.mouse.up();
      await page.waitForTimeout(200);
    }
    const leftAfterDrag = await page.locator('.nisoo-u-session-col').evaluate((el) => Math.round(el.getBoundingClientRect().width));
    report.interactions.leftDragResize = { before: leftBefore, after: leftAfterDrag, delta: leftAfterDrag - leftBefore };

    const rightBefore = await page.locator('.nisoo-right-board').evaluate((el) => Math.round(el.getBoundingClientRect().width));
    const rightHandle = page.locator('.ui-desktop-resizer[data-side="right"]').first();
    const rhBox = await rightHandle.boundingBox();
    if (rhBox) {
      await page.mouse.move(rhBox.x + rhBox.width / 2, rhBox.y + 120);
      await page.mouse.down();
      await page.mouse.move(rhBox.x + rhBox.width / 2 - 72, rhBox.y + 120, { steps: 6 });
      await page.mouse.up();
      await page.waitForTimeout(200);
    }
    const rightAfterDrag = await page.locator('.nisoo-right-board').evaluate((el) => Math.round(el.getBoundingClientRect().width));
    report.interactions.rightDragResize = { before: rightBefore, after: rightAfterDrag, delta: rightAfterDrag - rightBefore };
    // Expand `看链路` vertical timeline inside the right board approval card
    const boardChainBtn = page.locator('.nisoo-right-board button:has-text("看链路")').first();
    if (await boardChainBtn.isVisible().catch(() => false)) {
      await boardChainBtn.click();
      await page.waitForTimeout(200);
    }
    await scrollChatToBottom(page);
    report.shots.push(await inspectViewport(page, '02_desktop_board_expanded'));

    // 3. Switch right panel to 伙伴 tab
    const personaTabBtn = page.locator('.nisoo-board-view-pills button:has-text("伙伴")').first();
    if (await personaTabBtn.isVisible().catch(() => false)) {
      await personaTabBtn.click();
      await page.waitForTimeout(300);
    }
    report.shots.push(await inspectViewport(page, '03_desktop_board_persona_tab'));
    const boardTabBtn = page.locator('.nisoo-board-view-pills button:has-text("看板")').first();
    if (await boardTabBtn.isVisible().catch(() => false)) {
      await boardTabBtn.click();
      await page.waitForTimeout(200);
    }

    // 4. Collapse Left Column + Right Board FIRST, then collapse Floating Companion Card for true focus state
    const railCollapseLeft = page.locator('.nisoo-dark-rail button[aria-label="收起会话栏"]').first();
    if (await railCollapseLeft.isVisible().catch(() => false)) {
      await railCollapseLeft.click();
    } else {
      await page.keyboard.press('Control+b');
    }
    const boardCollapseRight = page.locator('.nisoo-board-collapse-btn').first();
    if (await boardCollapseRight.isVisible().catch(() => false)) {
      await boardCollapseRight.click();
    } else {
      await page.keyboard.press('Control+Shift+B');
    }
    await page.waitForTimeout(300);
    const collapseFloat = page.locator('button[aria-label="收起形象挂件"]').first();
    if (await collapseFloat.isVisible().catch(() => false)) {
      await collapseFloat.click();
      await page.waitForTimeout(250);
    }
    report.shots.push(await inspectViewport(page, '04_desktop_collapsed_focus'));

    // 5. Re-expand Left + Right + Floating Card + Switch to Dark Mode
    const railExpandLeft = page.locator('.nisoo-dark-rail button[aria-label="展开会话栏"]').first();
    if (await railExpandLeft.isVisible().catch(() => false)) {
      await railExpandLeft.click();
    } else {
      await page.keyboard.press('Control+b');
    }
    const peekReopen = page.locator('.nisoo-board-peek-strip').first();
    if (await peekReopen.isVisible().catch(() => false)) {
      await peekReopen.click();
    }
    await page.waitForTimeout(250);
    const expandFloat = page.locator('.nisoo-float-collapsed-pill').first();
    if (await expandFloat.isVisible().catch(() => false)) {
      await expandFloat.click();
      await page.waitForTimeout(200);
    }
    const themeToggle = page.locator('button[aria-label="切换为暗色主题"]').first();
    await themeToggle.waitFor({ state: 'visible', timeout: 5000 });
    await themeToggle.click();
    await page.waitForTimeout(350);
    // Re-expand `看链路` timeline inside the right board so Dark Mode timeline is also visually verified
    const darkChainBtn = page.locator('.nisoo-right-board button:has-text("看链路")').first();
    if (await darkChainBtn.isVisible().catch(() => false)) {
      await darkChainBtn.click();
      await page.waitForTimeout(200);
    }
    await scrollChatToBottom(page);
    report.shots.push(await inspectViewport(page, '05_desktop_unified_dark'));

    // 6. Ctrl+K Command Palette
    await page.keyboard.press('Control+k');
    await page.waitForTimeout(250);
    report.shots.push(await inspectViewport(page, '06_desktop_command_palette'));
    await page.keyboard.press('Escape');
    await page.waitForTimeout(150);

    // 7. Settings Modal -> General + Avatar tab (verify Workshop tucked inside Settings)
    await page.keyboard.press('Control+,');
    await page.waitForTimeout(350);
    report.shots.push(await inspectViewport(page, '07_desktop_settings_general'));
    const avatarTab = page.locator('button:has-text("声音与陪伴")').first();
    if (await avatarTab.isVisible().catch(() => false)) {
      await avatarTab.click();
      await page.waitForTimeout(250);
    }
    report.shots.push(await inspectViewport(page, '08_desktop_settings_avatar'));
    await page.keyboard.press('Escape');
    await page.waitForTimeout(200);

    // 8b/8c/8d. Module 5 Secondary views via dark rail (Files / Goals / Memories) in Light Mode
    const backLightToggle = page.locator('button[aria-label="切换为浅色主题"]').first();
    if (await backLightToggle.isVisible().catch(() => false)) {
      await backLightToggle.click();
      await page.waitForTimeout(250);
    }
    const boardCloseForSub = page.locator('.nisoo-board-collapse-btn').first();
    if (await boardCloseForSub.isVisible().catch(() => false)) {
      await boardCloseForSub.click();
      await page.waitForTimeout(200);
    }
    const filesRailBtn = page.locator('.nisoo-dark-rail button[aria-label="资料"]').first();
    if (await filesRailBtn.isVisible().catch(() => false)) {
      await filesRailBtn.click();
      await page.waitForTimeout(350);
      report.shots.push(await inspectViewport(page, '08b_desktop_files_view'));
    }
    const goalsRailBtn = page.locator('.nisoo-dark-rail button[aria-label="事务"]').first();
    if (await goalsRailBtn.isVisible().catch(() => false)) {
      await goalsRailBtn.click();
      await page.waitForTimeout(350);
      report.shots.push(await inspectViewport(page, '08c_desktop_goals_view'));
    }
    const memRailBtn = page.locator('.nisoo-dark-rail button[aria-label="记忆与日记"]').first();
    if (await memRailBtn.isVisible().catch(() => false)) {
      await memRailBtn.click();
      await page.waitForTimeout(350);
      report.shots.push(await inspectViewport(page, '08d_desktop_memories_drawer'));
      await page.keyboard.press('Escape');
    }
    await dCtx.close();

    // --- MOBILE 390x844 ---
    const mCtx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2 });
    const mPage = await mCtx.newPage();
    mPage.on('pageerror', (err) => consoleErrors.push(String(err)));
    await installRichPreviewRoutes(mPage);
    await mPage.goto(bootUrl, { waitUntil: 'domcontentloaded', timeout: 20000 });
    await mPage.waitForTimeout(600);
    await mPage.evaluate(() => {
      window.localStorage.setItem('nisoo.firstLaunch.dismissed.v1', '1');
      window.sessionStorage.setItem('erdai:startup-played:v1', '1');
    });
    await mPage.goto(`${baseUrl}/chat`, { waitUntil: 'domcontentloaded', timeout: 20000 });
    await mPage.waitForSelector('.muse-shell', { timeout: 20000 });
    const mSkipIntro = mPage.locator('button:has-text("跳过开场")').first();
    if (await mSkipIntro.isVisible({ timeout: 2500 }).catch(() => false)) {
      await mSkipIntro.click();
      await mPage.waitForTimeout(350);
    }
    await mPage.waitForSelector('.nisoo-unified-composer', { timeout: 10000 });
    // Open the rich session from mobile drawer so 09_mobile_unified renders real Module 1 chat bubbles + approval card
    const mOpenBurger = mPage.locator('.muse-mobile-nav-trigger').first();
    if (await mOpenBurger.isVisible().catch(() => false)) {
      await mOpenBurger.click();
      await mPage.waitForTimeout(250);
      const mRichSess = mPage.locator('button:has-text("周报与简报一起弄")').first();
      if (await mRichSess.isVisible({ timeout: 2500 }).catch(() => false)) {
        await mRichSess.click();
        await mPage.waitForSelector('.nisoo-inline-approval-card', { timeout: 4000 }).catch(() => {});
      } else {
        await mPage.keyboard.press('Escape');
      }
    }
    await mPage.waitForTimeout(350);
    await scrollChatToBottom(mPage);

    report.shots.push(await inspectViewport(mPage, '09_mobile_unified'));

    // 9b. Module 6: Mobile unified parameter sheet popover
    const mParamsBtn = mPage.locator('.nisoo-uc-mobile-params-btn').first();
    if (await mParamsBtn.isVisible().catch(() => false)) {
      await mParamsBtn.click();
      await mPage.waitForTimeout(250);
      report.shots.push(await inspectViewport(mPage, '09b_mobile_composer_params'));
      await mPage.keyboard.press('Escape');
      await mPage.waitForTimeout(180);
    }

    // Mobile Family Drawer via header 看板 button
    const mBoardBtn = mPage.locator('.nisoo-mobile-board-btn').first();
    if (await mBoardBtn.isVisible().catch(() => false)) {
      await mBoardBtn.click();
      await mPage.waitForTimeout(350);
    }
    report.shots.push(await inspectViewport(mPage, '10_mobile_family_drawer'));
    await mPage.keyboard.press('Escape');
    await mPage.waitForTimeout(200);

    // Mobile Left Drawer (verify ZERO 创意工坊)
    const mBurger = mPage.locator('.muse-mobile-nav-trigger').first();
    if (await mBurger.isVisible().catch(() => false)) {
      await mBurger.click();
      await mPage.waitForTimeout(300);
    }
    report.shots.push(await inspectViewport(mPage, '11_mobile_nav_drawer'));
    await mCtx.close();

    fs.writeFileSync(path.join(OUT_DIR, 'audit-report.json'), JSON.stringify(report, null, 2), 'utf8');
    console.log(JSON.stringify(report, null, 2));

    const failures = [];
    for (const s of report.shots) {
      if (s.overflowX) failures.push(`${s.name}: horizontal overflow (${s.scrollWidth} > ${s.vw})`);
      if (s.headerRightOverflow?.length) failures.push(`${s.name}: header overflow ${JSON.stringify(s.headerRightOverflow)}`);
      if (s.hasForegroundWorkshop) failures.push(`${s.name}: leaked 创意工坊 into foreground`);
      if (s.sendBtnClipped) failures.push(`${s.name}: composer send button clipped off container/viewport`);
    }
    const focusShot = report.shots.find((s) => s.name === '04_desktop_collapsed_focus');
    if (focusShot && (focusShot.sidebarWidth !== 0 || focusShot.rightBoardWidth !== 0 || !focusShot.floatingCollapsed)) {
      failures.push(`04_desktop_collapsed_focus: expected all collapsed (sidebar=${focusShot.sidebarWidth}, right=${focusShot.rightBoardWidth}, floatCollapsed=${focusShot.floatingCollapsed})`);
    }
    const darkShot = report.shots.find((s) => s.name === '05_desktop_unified_dark');
    if (darkShot && !darkShot.isDarkActive) {
      failures.push('05_desktop_unified_dark: dark mode did NOT activate on root');
    }
    const defShot = report.shots.find((s) => s.name === '01_desktop_unified_light');
    if (defShot) {
      if (defShot.darkRailWidth < 40) failures.push(`01_desktop_unified_light: dark rail missing (${defShot.darkRailWidth})`);
      if (defShot.peekStripWidth < 26) failures.push(`01_desktop_unified_light: right peek strip missing (${defShot.peekStripWidth})`);
      if (!defShot.floatingCompanionVisible) failures.push('01_desktop_unified_light: floating companion card not visible');
      if (!defShot.hasUnifiedComposer) failures.push('01_desktop_unified_light: unified composer missing');
      if (defShot.userMsgCount < 1 || defShot.traceCount < 1 || defShot.inlineApprovalCount < 1) {
        failures.push(`01_desktop_unified_light: rich conversation missing (msgs=${defShot.userMsgCount}, trace=${defShot.traceCount}, inlineApproval=${defShot.inlineApprovalCount})`);
      }
    }
    const boardShot = report.shots.find((s) => s.name === '02_desktop_board_expanded');
    if (boardShot && boardShot.boardApprovalCount < 1) {
      failures.push(`02_desktop_board_expanded: right board missing synced approval card (count=${boardShot.boardApprovalCount})`);
    }
    const mobShot = report.shots.find((s) => s.name === '09_mobile_unified');
    if (mobShot && mobShot.composerBarHeight > 44) {
      failures.push(`09_mobile_unified: composer bar wrapped vertically (height=${mobShot.composerBarHeight})`);
    }
    if (report.interactions.leftDragResize.delta < 30) {
      failures.push(`leftDragResize failed: ${JSON.stringify(report.interactions.leftDragResize)}`);
    }
    if (report.interactions.rightDragResize.delta < 30) {
      failures.push(`rightDragResize failed: ${JSON.stringify(report.interactions.rightDragResize)}`);
    }
    if (failures.length) {
      console.error('AUDIT FAILURES:\n - ' + failures.join('\n - '));
      process.exitCode = 1;
    } else {
      console.log(`ALL 11 UNIFIED DESKTOP + MOBILE CHECKS PASSED! Screenshots saved to: ${OUT_DIR}`);
    }
  } finally {
    if (browser) await browser.close().catch(() => {});
    if (proc) {
      proc.kill();
      await new Promise((r) => setTimeout(r, 450));
    }
    try { fs.rmSync(tempDir, { recursive: true, force: true }); } catch { /* ignore windows file lock */ }
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
