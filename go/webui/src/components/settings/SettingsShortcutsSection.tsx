import { UiPopconfirm, UiShortcutKey } from '@ai-design-system/react';
import { Check, RotateCcw } from 'lucide-react';
import { memo, useEffect, useState } from 'react';
import { getDesktopInfo, isMacOSDesktop, setDesktopHotkeys } from '../../lib/desktopBridge';

const FOCUS_HOTKEY_PRESETS = ['Alt+Space', 'Ctrl+Alt+Space', 'Ctrl+Shift+Space', 'Alt+N'] as const;
const SHOT_HOTKEY_PRESETS = ['Alt+Shift+S', 'Ctrl+Alt+S', 'Ctrl+Shift+A', 'Alt+Shift+A'] as const;

function splitShortcutKeys(raw: string, isMac: boolean): string[] {
  return raw
    .split('+')
    .map((p) => p.trim())
    .filter(Boolean)
    .map((p) => {
      const up = p.toUpperCase();
      if (up === 'ALT' || up === 'OPTION') return isMac ? '⌥' : 'Alt';
      if (up === 'SHIFT') return isMac ? '⇧' : 'Shift';
      if (up === 'CTRL' || up === 'CONTROL') return isMac ? '⌃' : 'Ctrl';
      if (up === 'SUPER' || up === 'CMD' || up === 'META') return isMac ? '⌘' : 'Win';
      return p;
    });
}

export const SettingsShortcutsSection = memo(function SettingsShortcutsSection({
  desktopMode,
}: {
  desktopMode?: boolean;
}) {
  const isMac = isMacOSDesktop();
  const modKey = isMac ? '⌘' : 'Ctrl';
  const altKey = isMac ? '⌥' : 'Alt';
  const shiftKey = isMac ? '⇧' : 'Shift';

  const [focusHotkey, setFocusHotkey] = useState('Alt+Space');
  const [shotHotkey, setShotHotkey] = useState('Alt+Shift+S');
  const [focusOk, setFocusOk] = useState(true);
  const [shotOk, setShotOk] = useState(true);
  const [saving, setSaving] = useState(false);
  const [msg, setMsg] = useState('');
  const [err, setErr] = useState('');

  useEffect(() => {
    if (!desktopMode) return;
    let alive = true;
    void getDesktopInfo().then((info) => {
      if (!alive || !info) return;
      if (info.hotkeyFocus) setFocusHotkey(info.hotkeyFocus);
      if (info.hotkeyScreenshot) setShotHotkey(info.hotkeyScreenshot);
      if (typeof info.hotkeyFocusOk === 'boolean') setFocusOk(info.hotkeyFocusOk);
      if (typeof info.hotkeyScreenshotOk === 'boolean') setShotOk(info.hotkeyScreenshotOk);
    }).catch(() => {});
    return () => { alive = false; };
  }, [desktopMode]);

  const applyHotkeys = async (nextFocus: string, nextShot: string) => {
    if (saving) return;
    setSaving(true);
    setMsg('');
    setErr('');
    try {
      const info = await setDesktopHotkeys(nextFocus, nextShot);
      setFocusHotkey(info.hotkeyFocus || nextFocus);
      setShotHotkey(info.hotkeyScreenshot || nextShot);
      setFocusOk(info.hotkeyFocusOk ?? true);
      setShotOk(info.hotkeyScreenshotOk ?? true);
      setMsg('全局热键已更新并立即生效。');
    } catch (cause) {
      setErr(cause instanceof Error ? cause.message : '更新全局热键失败');
    } finally {
      setSaving(false);
    }
  };

  return (
                <div className="nisoo-settings-stack">
                  <div className="nisoo-settings-group-label">工作台</div>
                  <div className="nisoo-settings-card">
                    <div className="nisoo-settings-card-row">
                      <span>打开全局搜索与快捷命令</span>
                      <UiShortcutKey keys={[modKey, 'K']} />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <span>折叠 / 展开左侧会话栏</span>
                      <UiShortcutKey keys={[modKey, 'B']} />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <span>折叠 / 展开右侧任务看板</span>
                      <UiShortcutKey keys={[modKey, shiftKey, 'B']} />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <span>打开 / 返回设置中心</span>
                      <UiShortcutKey keys={[modKey, ',']} />
                    </div>
                  </div>

                  <div className="nisoo-settings-group-label">对话</div>
                  <div className="nisoo-settings-card">
                    <div className="nisoo-settings-card-row">
                      <span>开启新对话</span>
                      <UiShortcutKey keys={[altKey, 'N']} />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <span>唤醒斜杠指令</span>
                      <UiShortcutKey keys={['/']} />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <span>对话内搜索关键词</span>
                      <UiShortcutKey keys={[modKey, shiftKey, 'F']} />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <span>空输入框回编上一句</span>
                      <UiShortcutKey keys={['↑']} />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <span>发送消息（Shift+Enter 换行）</span>
                      <UiShortcutKey keys={['Enter']} />
                    </div>
                  </div>

                  {desktopMode ? (
                    <>
                      <div className="nisoo-settings-group-label" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                        <span>全局热键（可自定义）</span>
                        <UiPopconfirm
                          title="恢复默认全局热键？"
                          description="将重置为 Alt+Space 与 Alt+Shift+S。"
                          confirmLabel="恢复默认"
                          cancelLabel="取消"
                          disabled={saving}
                          onConfirm={() => void applyHotkeys('Alt+Space', 'Alt+Shift+S')}
                          trigger={
                            <button type="button" className="nisoo-settings-adv-link" disabled={saving}>
                              <RotateCcw size={12} /> 恢复默认
                            </button>
                          }
                        />
                      </div>
                      <div className="nisoo-settings-card">
                        <div className="nisoo-settings-card-row">
                          <div>
                            <strong>呼出迷你窗</strong>
                            <small>{focusOk ? '已生效 · 如与系统软件冲突可直接换键' : '当前热键被其他软件占用，建议换键'}</small>
                          </div>
                          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                            <select
                              aria-label="选择呼出迷你窗热键"
                              className="nisoo-native-select"
                              value={focusHotkey}
                              disabled={saving}
                              onChange={(e) => setFocusHotkey(e.target.value)}
                            >
                              {!FOCUS_HOTKEY_PRESETS.includes(focusHotkey as typeof FOCUS_HOTKEY_PRESETS[number]) ? (
                                <option value={focusHotkey}>{focusHotkey}</option>
                              ) : null}
                              {FOCUS_HOTKEY_PRESETS.map((preset) => (
                                <option key={preset} value={preset}>{preset}</option>
                              ))}
                            </select>
                            <UiShortcutKey keys={splitShortcutKeys(focusHotkey, isMac)} />
                          </div>
                        </div>
                        <span className="nisoo-settings-divider" />
                        <div className="nisoo-settings-card-row">
                          <div>
                            <strong>全局截屏直问</strong>
                            <small>{shotOk ? '已生效 · 随时框选桌面直接发问' : '当前热键被其他软件占用，建议换键'}</small>
                          </div>
                          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                            <select
                              aria-label="选择全局截屏热键"
                              className="nisoo-native-select"
                              value={shotHotkey}
                              disabled={saving}
                              onChange={(e) => setShotHotkey(e.target.value)}
                            >
                              {!SHOT_HOTKEY_PRESETS.includes(shotHotkey as typeof SHOT_HOTKEY_PRESETS[number]) ? (
                                <option value={shotHotkey}>{shotHotkey}</option>
                              ) : null}
                              {SHOT_HOTKEY_PRESETS.map((preset) => (
                                <option key={preset} value={preset}>{preset}</option>
                              ))}
                            </select>
                            <UiShortcutKey keys={splitShortcutKeys(shotHotkey, isMac)} />
                          </div>
                        </div>
                        <span className="nisoo-settings-divider" />
                        <div className="nisoo-settings-card-row">
                          <small style={{ color: err ? 'var(--ui-danger, var(--danger))' : 'var(--muted)' }}>
                            {err || msg || '修改后点击应用，热键将实时生效并持久化到本地配置'}
                          </small>
                          <button
                            type="button"
                            className="nisoo-primary-pill-sm"
                            disabled={saving}
                            onClick={() => void applyHotkeys(focusHotkey, shotHotkey)}
                          >
                            <Check size={12.5} /> {saving ? '应用中…' : '应用热键'}
                          </button>
                        </div>
                      </div>
                    </>
                  ) : null}
                </div>
  );
});
