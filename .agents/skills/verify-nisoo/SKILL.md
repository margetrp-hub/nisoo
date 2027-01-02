---
name: verify-nisoo
description: Launch an isolated Nisoo runtime and run the 13-screen Desktop (1240x800) + Mobile (390x844) Playwright visual, drag-resize, collapse, and overflow regression gate without touching %LOCALAPPDATA%\Nisoo.
---

# Verify Nisoo UI (Zero-Blind-Packaging Gate)

Run before committing UI changes or building a Windows MSI installer:

1. Rebuild WebUI and desktop embedded assets:
   ```powershell
   Set-Location G:\wiki\lab\repos\nisoo\go\webui
   npm run build:desktop
   node --test tests/*.test.mjs
   ```
2. Check CSS ratchet (`delta <= 0` for `directColors`, `important`, `backdrop`):
   ```powershell
   node tests/css-ratchet.mjs HEAD~1 HEAD
   ```
3. Run the isolated 13-screen Desktop + Mobile Playwright visual & interaction audit (never touches `%LOCALAPPDATA%\Nisoo`):
   ```powershell
   Set-Location G:\wiki\lab\repos\nisoo
   node scripts/ui-visual-audit.mjs <output-dir>
   ```
   Verifies:
   - `0` horizontal overflow on Desktop `1240x800` and Mobile `390x844`
   - `0` header / `— □ ×` window control clipping
   - `0` foreground `创意工坊` leaks
   - Left & right `UiPaneResizer` pointer drag (`delta >= 30px`) + `Ctrl+B` / `Ctrl+Shift+B` full collapse (`0px`)
   - `UiAutonomySwitch` (`审批 | 自动 | 专注`) docked inside Work Composer (not left sidebar)
   - `UiSidePanelOverview` popover, `Ctrl+K` command palette, Settings `声音与陪伴` workshop entry, and Mobile `UiFamilyDrawer`
4. Inspect the captured screenshots visually before running `powershell -File scripts/build-desktop.ps1 -Installer`.
