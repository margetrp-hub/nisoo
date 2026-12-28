import { createRovingTabindex, trackDualSpringIndicator } from '@ai-design-system/effects';
import { UiTooltip } from '@ai-design-system/react';
import { Bell, FolderOpen, History, MessageCircle, PanelLeftOpen, PawPrint, Plus, Search, Settings, Sparkles, Users } from 'lucide-react';
import { memo, useEffect, useRef } from 'react';
import { NisooBrandMark } from '../NisooBrandMark';
export type MuseWorkspaceTab = 'chat' | 'homestead' | 'presence' | 'space' | 'goals' | 'partners';

/**
 * IA 定版（2026-12-24 §六）窄栏骨架：搜索置顶全局用；上区「她的世界」
 * （对话 + 资料），下区「事的世界」（事务 = 目标 + 定时）；伙伴/设置/
 * 桌面宠物收左下。家园/沉浸/通话是聊天形态切换，只在聊天顶栏出现，
 * 不进窄栏。一功能一入口：与展开侧栏互为折叠/展开两态，不同时出现。
 */
export const MuseIconRail = memo(function MuseIconRail({
  workspaceTab,
  sessionsDrawerOpen,
  searchOpen,
  pendingApprovalCount = 0,
  desktopMode = false,
  sending = false,
  onSelectChat,
  onHistory,
  onSelectSpace,
  onToggleSearch,
  onSelectGoals,
  onSelectPartners,
  onPersonas,
  onCreateNewSession,
  onTogglePetMode,
  onOpenSettings,
  onExpandSidebar,
}: {
  workspaceTab: MuseWorkspaceTab;
  sessionsDrawerOpen: boolean;
  searchOpen: boolean;
  pendingApprovalCount?: number;
  desktopMode?: boolean;
  sending?: boolean;
  onHistory: () => void;
  onPersonas?: () => void;
  onSelectChat: () => void;
  onSelectHomestead?: () => void;
  onSelectSpace?: () => void;
  onToggleSearch: () => void;
  onSelectGoals?: () => void;
  onSelectPartners?: () => void;
  onCreateNewSession: () => void;
  onTogglePetMode?: () => void;
  onOpenSettings: () => void;
  onExpandSidebar?: () => void;
}) {
  const railGroupRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const host = railGroupRef.current;
    if (!host) return;
    const stopSpring = trackDualSpringIndicator(host, { selector: '.is-active' });
    const roving = createRovingTabindex(host, { itemSelector: 'button', orientation: 'vertical' });
    return () => {
      stopSpring();
      roving.destroy();
    };
  }, [workspaceTab, sessionsDrawerOpen, searchOpen]);

  return (
    <nav className="muse-icon-rail" aria-label="主功能导航">
      <div className="muse-rail-brand" aria-label="Nisoo">
        <NisooBrandMark size={26} title="Nisoo" />
        <strong>Nisoo</strong>
      </div>
      {onExpandSidebar ? (
        <UiTooltip text="展开工作区侧栏" side="right">
          <button
            type="button"
            className="muse-rail-btn"
            onClick={onExpandSidebar}
            aria-label="展开工作区侧栏"
          >
            <PanelLeftOpen size={17} strokeWidth={1.85} />
          </button>
        </UiTooltip>
      ) : null}
      <div className="muse-rail-group" ref={railGroupRef}>
        {/* 搜索置顶：全局用，不属于任一世界 */}
        <UiTooltip text="在当前对话中搜索 (Ctrl+Shift+F)" side="right">
          <button
            type="button"
            className={`muse-rail-btn${searchOpen ? ' is-active' : ''}`}
            onClick={onToggleSearch}
            aria-label="搜索消息"
            aria-pressed={searchOpen}
          >
            <span className="nisoo-ic nisoo-ic-search"><Search size={18} strokeWidth={1.85} /></span><span>搜索消息</span>
          </button>
        </UiTooltip>

        {/* 上区 · 她的世界：对话 + 资料 */}
        <div className="nisoo-nav-zone-label" aria-hidden="true">她的世界</div>
        <div className="muse-rail-chat-row">
          <UiTooltip text="回到对话" side="right">
            <button
              type="button"
              className={`muse-rail-btn muse-rail-chat-main${workspaceTab === 'chat' ? ' is-active' : ''}`}
              onClick={onSelectChat}
              aria-label="对话"
              aria-pressed={workspaceTab === 'chat'}
            >
              <span className="nisoo-ic nisoo-ic-chat"><MessageCircle size={18} strokeWidth={1.85} /></span><span>对话</span>
            </button>
          </UiTooltip>
          <UiTooltip text="开启新对话 (Alt+N)" side="right">
            <button
              type="button"
              className="muse-rail-new-btn"
              onClick={onCreateNewSession}
              disabled={sending}
              aria-label="开启新对话"
            >
              <Plus size={16} strokeWidth={2} />
            </button>
          </UiTooltip>
        </div>

        <UiTooltip text="资料、项目规则与共享空间" side="right">
          <button
            type="button"
            className={`muse-rail-btn${workspaceTab === 'space' ? ' is-active' : ''}`}
            onClick={() => onSelectSpace?.()}
            aria-label="资料"
            aria-pressed={workspaceTab === 'space'}
          >
            <span className="nisoo-ic nisoo-ic-folder"><FolderOpen size={18} strokeWidth={1.85} /></span><span>资料</span>
          </button>
        </UiTooltip>

        {/* 下区 · 事的世界：事务（目标 + 定时 + 待确认） */}
        <div className="nisoo-nav-zone-label" aria-hidden="true">事的世界</div>
        <UiTooltip text="事务与提醒" side="right">
          <button
            type="button"
            className={`muse-rail-btn${workspaceTab === 'goals' ? ' is-active' : ''}`}
            onClick={() => {
              if (onSelectGoals) {
                onSelectGoals();
              }
            }}
            aria-label="事务与提醒"
            aria-pressed={workspaceTab === 'goals'}
          >
            <span className="nisoo-ic nisoo-ic-bell"><Bell size={18} strokeWidth={1.85} /></span><span>事务</span>
            {pendingApprovalCount > 0 ? (
              <span className="muse-rail-dot is-warn" aria-hidden="true" />
            ) : null}
          </button>
        </UiTooltip>

        <div className="muse-rail-divider" />
        <button type="button" className={`muse-rail-btn${sessionsDrawerOpen ? ' is-active' : ''}`} onClick={onHistory} aria-label="历史对话" title="历史对话" aria-expanded={sessionsDrawerOpen}>
          <span className="nisoo-ic nisoo-ic-history"><History size={18} strokeWidth={1.85} /></span><span>历史对话</span>
        </button>
      </div>

      {/* 左下收纳：工坊直达（折叠态与展开侧栏头像菜单同入口）/ 伙伴 / 设置 / 桌面宠物 */}
      <div className="muse-rail-group muse-rail-bottom">
        {onPersonas ? (
          <UiTooltip text="创意工坊：角色、装扮、动效与家居" side="right">
            <button
              type="button"
              className="muse-rail-btn"
              onClick={onPersonas}
              aria-label="创意工坊"
            >
              <span className="nisoo-ic nisoo-ic-workshop"><Sparkles size={18} strokeWidth={1.85} /></span><span>创意工坊</span>
            </button>
          </UiTooltip>
        ) : null}

        <UiTooltip text="伙伴：她带着帮手干活，账本也在这" side="right">
          <button
            type="button"
            className={`muse-rail-btn${workspaceTab === 'partners' ? ' is-active' : ''}`}
            onClick={() => onSelectPartners?.()}
            aria-label="伙伴"
            aria-pressed={workspaceTab === 'partners'}
          >
            <span className="nisoo-ic nisoo-ic-partners"><Users size={18} strokeWidth={1.85} /></span><span>伙伴</span>
          </button>
        </UiTooltip>

        {desktopMode && onTogglePetMode ? (
          <button
            type="button"
            className="muse-rail-btn"
            onClick={onTogglePetMode}
            title="收起为右下角桌面宠物"
            aria-label="切换桌面宠物"
          >
            <span className="nisoo-ic nisoo-ic-pet"><PawPrint size={18} strokeWidth={1.85} /></span><span>桌面宠物</span>
          </button>
        ) : null}

        <button type="button" className="muse-rail-btn" onClick={onOpenSettings} title="设置 (Ctrl+,)" aria-label="设置">
          <span className="nisoo-ic nisoo-ic-gear"><Settings size={18} strokeWidth={1.85} /></span><span>设置</span>
        </button>
      </div>
    </nav>
  );
});
