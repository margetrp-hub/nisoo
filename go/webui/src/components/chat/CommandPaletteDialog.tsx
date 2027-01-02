import { UiButton, UiDialog, UiEmptyState, UiShortcutKey } from '@ai-design-system/react';
import { X } from 'lucide-react';
import { memo, type RefObject } from 'react';
import { isMacOSDesktop } from '../../lib/desktopBridge';
import type { ChatCommandEntry } from './chatPageHelpers';

export const ShortcutsHintDialog = memo(function ShortcutsHintDialog({
  shortcutsDialogRef,
  shortcutsOpen,
  setShortcutsOpen,
  desktopMode,
}: {
  shortcutsDialogRef: RefObject<HTMLDialogElement | null>;
  shortcutsOpen: boolean;
  setShortcutsOpen: (open: boolean) => void;
  desktopMode: boolean;
}) {
  const isMac = isMacOSDesktop();
  const modKey = isMac ? '⌘' : 'Ctrl';
  const altKey = isMac ? '⌥' : 'Alt';
  const shiftKey = isMac ? '⇧' : 'Shift';

  return (
      <dialog
        ref={shortcutsDialogRef}
        className="nisoo-shortcut-dialog"
        aria-label="键盘快捷键"
      >
        {shortcutsOpen ? (
          <div className="nisoo-shortcut-card" tabIndex={-1}>
            <div className="nisoo-shortcut-head">
              <strong>键盘快捷键</strong>
              <button
                type="button"
                className="nisoo-dialog-close-btn"
                onClick={() => setShortcutsOpen(false)}
                aria-label="关闭快捷键"
              >
                <X size={15} />
              </button>
            </div>
            <div className="nisoo-shortcut-list">
              <div className="nisoo-shortcut-group-title">工作台</div>
              <div><span>打开快捷命令 / 切伙伴</span><UiShortcutKey keys={[modKey, 'K']} /></div>
              <div><span>折叠 / 展开左侧栏</span><UiShortcutKey keys={[modKey, 'B']} /></div>
              <div><span>折叠 / 展开右侧面板</span><UiShortcutKey keys={[modKey, shiftKey, 'B']} /></div>
              <div><span>打开设置中心</span><UiShortcutKey keys={[modKey, ',']} /></div>
              <div><span>打开快捷键说明</span><UiShortcutKey keys={[modKey, '/']} /></div>

              <div className="nisoo-shortcut-group-title">对话</div>
              <div><span>新建对话</span><UiShortcutKey keys={[altKey, 'N']} /></div>
              <div><span>聚焦会话搜索（输入框内唤起斜杠指令）</span><UiShortcutKey keys={['/']} /></div>
              <div><span>对话内查找关键词</span><UiShortcutKey keys={[modKey, shiftKey, 'F']} /></div>
              <div><span>空输入框回编上一句</span><UiShortcutKey keys={['↑']} /></div>
              <div><span>发送消息 / Shift+Enter 换行</span><UiShortcutKey keys={['Enter']} /></div>

              {desktopMode ? (
                <>
                  <div className="nisoo-shortcut-group-title">桌面热键</div>
                  <div><span>全局呼出迷你窗</span><UiShortcutKey keys={[altKey, 'Space']} /></div>
                  <div><span>全局截屏直问</span><UiShortcutKey keys={[altKey, shiftKey, 'S']} /></div>
                </>
              ) : null}
            </div>
          </div>
        ) : null}
      </dialog>
  );
});

export const CommandPaletteDialog = memo(function CommandPaletteDialog({
  commandOpen,
  setCommandOpen,
  commandInputRef,
  commandQuery,
  setCommandQuery,
  commandIndex,
  setCommandIndex,
  filteredCommands,
  commandSuggestions,
  handleCommandSelect,
}: {
  commandOpen: boolean;
  setCommandOpen: (open: boolean) => void;
  commandInputRef: RefObject<HTMLInputElement | null>;
  commandQuery: string;
  setCommandQuery: (q: string) => void;
  commandIndex: number;
  setCommandIndex: (updater: number | ((prev: number) => number)) => void;
  filteredCommands: readonly ChatCommandEntry[];
  commandSuggestions: readonly ChatCommandEntry[];
  handleCommandSelect: (id: string) => void;
}) {
  return (
      <UiDialog
        open={commandOpen}
        onOpenChange={setCommandOpen}
        className="nisoo-cmd-dialog"
        title="快捷命令"
        description=""
      >
        <div className="nisoo-cmd-body">
          <input
            ref={commandInputRef}
            type="search"
            className="ui-input nisoo-cmd-input"
            aria-label="搜索命令"
            placeholder="搜索命令、工作区或设置…"
            value={commandQuery}
            onChange={(ev) => setCommandQuery(ev.target.value)}
            onKeyDown={(ev) => {
              if (ev.nativeEvent.isComposing || ev.keyCode === 229) return;
              if (ev.key === 'Escape' && commandQuery) {
                ev.preventDefault();
                ev.stopPropagation();
                setCommandQuery('');
                return;
              }
              if (!filteredCommands.length) return;
              if (ev.key === 'ArrowDown') {
                ev.preventDefault();
                setCommandIndex((prev) => (prev + 1) % filteredCommands.length);
              } else if (ev.key === 'ArrowUp') {
                ev.preventDefault();
                setCommandIndex((prev) => (prev - 1 + filteredCommands.length) % filteredCommands.length);
              } else if (ev.key === 'Enter') {
                ev.preventDefault();
                const picked = filteredCommands[commandIndex] || filteredCommands[0];
                if (picked) handleCommandSelect(picked.id);
              }
            }}
          />
          {filteredCommands.length ? (
            <div
              className="ui-command-list ui-desktop-command-list"
              role="listbox"
              aria-label="命令结果"
            >
              {filteredCommands.map((entry, idx) => {
                const prevGroup = idx > 0 ? filteredCommands[idx - 1].group : '';
                return (
                  <div key={entry.id}>
                    {entry.group !== prevGroup ? (
                      <div
                        aria-hidden="true"
                        style={{
                          fontSize: 11,
                          fontWeight: 600,
                          color: 'var(--ui-muted)',
                          padding: '8px 10px 4px',
                          letterSpacing: '0.02em',
                        }}
                      >
                        {entry.group}
                      </div>
                    ) : null}
                    <button
                      type="button"
                      role="option"
                      aria-selected={commandIndex === idx}
                      data-highlighted={commandIndex === idx || undefined}
                      className="ui-menu-item"
                      onMouseEnter={() => setCommandIndex(idx)}
                      onClick={() => handleCommandSelect(entry.id)}
                    >
                      <span>{entry.label}</span>
                      {entry.shortcut ? (
                        <UiShortcutKey keys={entry.shortcut} className="ui-desktop-kbd-group" />
                      ) : null}
                    </button>
                  </div>
                );
              })}
            </div>
          ) : (
            <UiEmptyState
              illustration="search"
              title={`没有匹配“${commandQuery}”的命令`}
              description="可直接执行下方推荐操作或清空筛选。"
            >
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, justifyContent: 'center' }}>
                {commandSuggestions.map((entry) => (
                  <UiButton
                    key={`cmd-sug-${entry.id}`}
                    size="sm"
                    variant="outline"
                    onClick={() => handleCommandSelect(entry.id)}
                  >
                    {entry.label}
                  </UiButton>
                ))}
                <UiButton
                  size="sm"
                  variant="primary"
                  onClick={() => {
                    setCommandQuery('');
                    commandInputRef.current?.focus();
                  }}
                >
                  清空筛选
                </UiButton>
              </div>
            </UiEmptyState>
          )}
          <div className="nisoo-cmd-footer" aria-hidden="true">
            <span><kbd>↑↓</kbd> 选择</span>
            <span><kbd>Enter</kbd> 执行</span>
            <span><kbd>Esc</kbd> 关闭</span>
          </div>
        </div>
      </UiDialog>
  );
});
