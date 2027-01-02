import { UiPopconfirm, UiTabs } from '@ai-design-system/react';
import {
  Bot,
  Check,
  CheckCircle2,
  ChevronRight,
  Clock,
  Crown,
  Home,
  Pencil,
  RotateCcw,
  Sparkles,
  Terminal,
  UserMinus,
  Users,
  X,
  Zap,
} from 'lucide-react';
import { memo } from 'react';
import { NisooSelect, type NisooSelectOption } from '../NisooSelect';
import { PartnerAvatar, partnerPresenceState } from '../PartnerAvatar';
import {
  MEMORY_OPTIONS,
  PERM_OPTIONS,
  statusCopy,
  toolShortLabel,
  type DetailTab,
  type PartnerCardView,
} from './partnersTypes';

export type PartnerDetailAsideProps = {
  selectedPartner: PartnerCardView;
  selectedEntityKind: 'role' | 'agent' | 'bot';
  selectedIsRole: boolean;
  effectiveDetailTab: DetailTab;
  setDetailTab: (tab: DetailTab) => void;
  onClose: () => void;
  busyId: string;
  activeSessionId?: string;
  engineSelectOptions: NisooSelectOption[];
  handleUpdateGovernance: (
    partnerId: string,
    patch: { memoryScope?: string; permissionLevel?: string; preferredEngine?: string; homesteadResident?: boolean },
  ) => Promise<void>;
  runPartnerAction: (id: string, action: 'promote' | 'archive' | 'restore' | 'set-primary', okMsg: string) => Promise<void>;
  onOpenAppearance: (personaId: string) => void;
  onOpenHomestead: (personaId: string) => void;
  onChatWithPartner: (personaId: string) => void;
  onStartParallelSession?: (partner: PartnerCardView) => void;
  onOpenPartnerSession?: (sessionId: string) => void;
  onOpenGoals?: () => void;
};

export const PartnerDetailAside = memo(function PartnerDetailAside({
  selectedPartner,
  selectedEntityKind,
  selectedIsRole,
  effectiveDetailTab,
  setDetailTab,
  onClose,
  busyId,
  activeSessionId,
  engineSelectOptions,
  handleUpdateGovernance,
  runPartnerAction,
  onOpenAppearance,
  onOpenHomestead,
  onChatWithPartner,
  onStartParallelSession,
  onOpenPartnerSession,
  onOpenGoals,
}: PartnerDetailAsideProps) {
  const setSelectedId = (_: string) => onClose();

  return (
        <aside className="nisoo-partner-detail" aria-label={`${selectedPartner.name} 详情`}>
          <div className="nisoo-partner-detail-top">
            <span className="nisoo-partner-detail-kicker">
              {selectedEntityKind === 'agent' ? (
                <><Terminal size={13} /> 执行 Agent</>
              ) : selectedEntityKind === 'bot' ? (
                <><Bot size={13} /> 外部 BOT</>
              ) : (
                <><Users size={13} /> 本地角色</>
              )}
            </span>
            <button
              type="button"
              className="nisoo-icon-circle-sm"
              aria-label="收起详情"
              onClick={() => setSelectedId('')}
            >
              <X size={14} />
            </button>
          </div>

          <div className="nisoo-partner-detail-hero">
            <div className="nisoo-partner-hero-av-wrap">
              <PartnerAvatar
                id={selectedPartner.id}
                name={selectedIsRole ? selectedPartner.name : toolShortLabel(selectedPartner)}
                platform={selectedPartner.preferredEngine || selectedPartner.sourceKind || selectedEntityKind}
                account={selectedPartner.id}
                avatarDataUri={selectedPartner.avatarDataUri || undefined}
                presence={partnerPresenceState(selectedPartner)}
                size={76}
              />
              <button
                type="button"
                className="nisoo-partner-hero-edit"
                onClick={() => onOpenAppearance(selectedPartner.id)}
                title={selectedIsRole ? '更换头像 / 2.5D 外观' : '更换头像'}
                aria-label={selectedIsRole ? '更换头像 / 2.5D 外观' : '更换头像'}
              >
                <Pencil size={12.5} />
              </button>
            </div>
            <h2>{selectedPartner.name}</h2>
            <div className="nisoo-partner-hero-status">
              <span className={`nisoo-partner-zap${statusCopy(selectedPartner).ok ? ' is-ok' : ''}`} aria-hidden="true">
                <Zap size={10} strokeWidth={2.6} />
              </span>
              <span>{statusCopy(selectedPartner).label}</span>
            </div>
          </div>

          <UiTabs
            className="nisoo-partner-detail-tabs"
            variant="segment"
            size="sm"
            block
            hidePanels
            label="详情面板"
            value={effectiveDetailTab}
            onValueChange={(next) => setDetailTab(next as DetailTab)}
            items={
              selectedIsRole
                ? [
                    { value: 'work', label: '会话' },
                    { value: 'governance', label: '治理' },
                    { value: 'profile', label: '外观' },
                    { value: 'actions', label: '管理' },
                  ]
                : [
                    { value: 'work', label: '并行会话' },
                    { value: 'governance', label: '治理与权限' },
                  ]
            }
          />

          <div className="nisoo-partner-detail-body">
            {effectiveDetailTab === 'governance' ? (
              <div className="nisoo-partner-gov-stack">
                <div className="nisoo-partner-gov-field">
                  <span className="nisoo-partner-gov-label">记忆范围</span>
                  <UiTabs
                    variant="segment"
                    size="sm"
                    block
                    hidePanels
                    label="记忆范围"
                    value={selectedPartner.memoryScope || 'all'}
                    onValueChange={(next) => {
                      if (next === (selectedPartner.memoryScope || 'all')) return;
                      void handleUpdateGovernance(selectedPartner.id, { memoryScope: next });
                    }}
                    items={MEMORY_OPTIONS.map((opt) => ({
                      value: opt.id,
                      label: opt.label,
                      disabled: busyId === selectedPartner.id,
                    }))}
                  />
                </div>

                <div className="nisoo-partner-gov-field">
                  <span className="nisoo-partner-gov-label">执行权限</span>
                  <UiTabs
                    variant="segment"
                    size="sm"
                    block
                    hidePanels
                    label="执行权限"
                    value={selectedPartner.permissionLevel || 'approve'}
                    onValueChange={(next) => {
                      if (next === (selectedPartner.permissionLevel || 'approve')) return;
                      void handleUpdateGovernance(selectedPartner.id, { permissionLevel: next });
                    }}
                    items={PERM_OPTIONS.map((opt) => ({
                      value: opt.id,
                      label: opt.label,
                      disabled: busyId === selectedPartner.id,
                    }))}
                  />
                </div>

                <div className="nisoo-partner-gov-field">
                  <span className="nisoo-partner-gov-label">{selectedIsRole ? '指派模型 / 外部代理' : '绑定引擎'}</span>
                  <NisooSelect
                    ariaLabel={`${selectedPartner.name} 指派模型或外部代理`}
                    disabled={busyId === selectedPartner.id}
                    value={selectedPartner.preferredEngine || ''}
                    onChange={(next) => void handleUpdateGovernance(selectedPartner.id, { preferredEngine: next })}
                    options={engineSelectOptions}
                  />
                </div>

                {selectedIsRole && !selectedPartner.isPrimary && selectedPartner.lifecycleTier !== 'archived' ? (
                  <div className="nisoo-partner-gov-row">
                    <span className="nisoo-partner-gov-label">入住家园</span>
                    <button
                      type="button"
                      role="switch"
                      aria-label="入住家园"
                      aria-checked={selectedPartner.homesteadResident}
                      disabled={busyId === selectedPartner.id}
                      className={`nisoo-tp-toggle${selectedPartner.homesteadResident ? ' is-on' : ''}`}
                      onClick={() =>
                        void handleUpdateGovernance(selectedPartner.id, {
                          homesteadResident: !selectedPartner.homesteadResident,
                        })
                      }
                    >
                      <span />
                    </button>
                  </div>
                ) : null}

                {!selectedIsRole ? (
                  <div style={{ paddingTop: 6, borderTop: '1px solid var(--nu-col-border)' }}>
                    {selectedPartner.lifecycleTier === 'archived' ? (
                      <button
                        type="button"
                        className="nisoo-soft-pill-sm"
                        disabled={busyId === selectedPartner.id}
                        onClick={() => void runPartnerAction(selectedPartner.id, 'restore', `已恢复「${selectedPartner.name}」`)}
                      >
                        <RotateCcw size={13} /> 恢复接入
                      </button>
                    ) : (
                      <UiPopconfirm
                        tone="danger"
                        title={`停用并移除「${selectedPartner.name}」？`}
                        description="停用后不再出现在前台列表中，可随时重新恢复接入。"
                        confirmLabel="停用移除"
                        cancelLabel="取消"
                        disabled={busyId === selectedPartner.id}
                        onConfirm={() => void runPartnerAction(selectedPartner.id, 'archive', `已停用「${selectedPartner.name}」`)}
                        trigger={
                          <button
                            type="button"
                            className="nisoo-soft-pill-sm"
                            disabled={busyId === selectedPartner.id}
                          >
                            <UserMinus size={13} /> 停用移除
                          </button>
                        }
                      />
                    )}
                  </div>
                ) : null}
              </div>
            ) : null}

            {effectiveDetailTab === 'work' ? (
              <div className="nisoo-partner-work-feed">
                <div className="nisoo-partner-feed-head">
                  <span>并行会话（{selectedPartner.threads?.length || 0}）</span>
                  {onStartParallelSession && selectedPartner.lifecycleTier !== 'archived' ? (
                    <button
                      type="button"
                      className="nisoo-tp-discover-link"
                      onClick={() => onStartParallelSession(selectedPartner)}
                    >
                      + 并行新活
                    </button>
                  ) : null}
                </div>
                {!selectedPartner.threads || selectedPartner.threads.length === 0 ? (
                  <div className="nisoo-partner-feed-empty">暂无进行中会话 · 可直接 @ 点名或点右上角开并行新活</div>
                ) : (
                  <ul className="nisoo-partner-thread-list">
                    {selectedPartner.threads.map((th) => (
                      <li key={th.sessionId}>
                        <button
                          type="button"
                          className={`nisoo-partner-thread-btn${th.sessionId === activeSessionId ? ' is-active' : ''}`}
                          onClick={() => onOpenPartnerSession?.(th.sessionId)}
                        >
                          <div className="nisoo-partner-thread-copy">
                            <strong>{th.title || (th.isEphemeral ? '临时活' : '新对话')}</strong>
                            <div className="nisoo-partner-thread-meta tabular-nums">
                              <span>{th.isEphemeral ? '临时活' : (th.projectName || '日常对话')}</span>
                              {th.engineId ? <span>· {th.engineId}</span> : null}
                              {th.messageCount > 0 ? <span>· {th.messageCount} 条</span> : null}
                            </div>
                          </div>
                          <ChevronRight size={13} aria-hidden="true" />
                        </button>
                      </li>
                    ))}
                  </ul>
                )}

                {selectedPartner.recentWork.length > 0 ? (
                  <>
                    <div className="nisoo-partner-feed-head" style={{ marginTop: 14 }}>
                      <span>后台任务（{selectedPartner.recentWork.length}）</span>
                      {onOpenGoals ? (
                        <button type="button" className="nisoo-tp-discover-link" onClick={onOpenGoals}>
                          全部
                        </button>
                      ) : null}
                    </div>
                    <ul className="nisoo-partner-work-list">
                      {selectedPartner.recentWork.map((w) => {
                        const done = w.state === 'completed';
                        return (
                          <li key={w.id} className="nisoo-partner-work-item">
                            <span className={`nisoo-partner-work-ico${done ? ' is-done' : ''}`} aria-hidden="true">
                              {done ? <CheckCircle2 size={14} /> : <Clock size={14} />}
                            </span>
                            <div className="nisoo-partner-work-copy">
                              <strong>{w.title}</strong>
                              <small>{done ? '已完成' : w.state === 'waiting_human' ? '待确认' : '进行中'}</small>
                            </div>
                          </li>
                        );
                      })}
                    </ul>
                  </>
                ) : null}
              </div>
            ) : null}

            {selectedIsRole && effectiveDetailTab === 'profile' ? (
              <div className="nisoo-partner-info-rows">
                {selectedPartner.description ? (
                  <div className="nisoo-partner-info-row">
                    <strong>定位</strong>
                    <small>{selectedPartner.description}</small>
                  </div>
                ) : null}
                <div className="nisoo-partner-detail-btns">
                  <button
                    type="button"
                    className="nisoo-soft-pill-sm"
                    onClick={() => onOpenAppearance(selectedPartner.id)}
                  >
                    <Sparkles size={13} /> 2.5D 外观
                  </button>
                  {selectedPartner.homesteadResident ? (
                    <button
                      type="button"
                      className="nisoo-soft-pill-sm"
                      onClick={() => onOpenHomestead(selectedPartner.id)}
                    >
                      <Home size={13} /> 去家园
                    </button>
                  ) : null}
                </div>
              </div>
            ) : null}

            {selectedIsRole && effectiveDetailTab === 'actions' ? (
              <div className="nisoo-partner-action-stack">
                {selectedPartner.lifecycleTier === 'session' ? (
                  <button
                    type="button"
                    className="nisoo-soft-pill-sm"
                    disabled={busyId === selectedPartner.id}
                    onClick={() => void runPartnerAction(selectedPartner.id, 'promote', `「${selectedPartner.name}」已入住家园`)}
                  >
                    <Check size={13} /> 留作常驻（入住家园）
                  </button>
                ) : null}
                {selectedPartner.lifecycleTier === 'promoted' && !selectedPartner.isPrimary ? (
                  <button
                    type="button"
                    className="nisoo-soft-pill-sm"
                    disabled={busyId === selectedPartner.id}
                    onClick={() => void runPartnerAction(selectedPartner.id, 'set-primary', `「${selectedPartner.name}」已设为主控`)}
                  >
                    <Crown size={13} /> 设为主控
                  </button>
                ) : null}
                {selectedPartner.lifecycleTier === 'archived' ? (
                  <button
                    type="button"
                    className="nisoo-soft-pill-sm"
                    disabled={busyId === selectedPartner.id}
                    onClick={() => void runPartnerAction(selectedPartner.id, 'restore', `已请回「${selectedPartner.name}」`)}
                  >
                    <RotateCcw size={13} /> 请回
                  </button>
                ) : !selectedPartner.isPrimary ? (
                  <UiPopconfirm
                    tone="danger"
                    title={`送走归档「${selectedPartner.name}」？`}
                    description="历史聊天记录与长期记忆会保留，随时可从归档请回。"
                    confirmLabel="送走归档"
                    cancelLabel="取消"
                    disabled={busyId === selectedPartner.id}
                    onConfirm={() => void runPartnerAction(selectedPartner.id, 'archive', `已送走「${selectedPartner.name}」`)}
                    trigger={
                      <button
                        type="button"
                        className="nisoo-soft-pill-sm"
                        disabled={busyId === selectedPartner.id}
                      >
                        <UserMinus size={13} /> 送走归档
                      </button>
                    }
                  />
                ) : (
                  <small className="nisoo-partner-feed-empty">默认主控不可送走</small>
                )}
              </div>
            ) : null}
          </div>

          {selectedPartner.lifecycleTier !== 'archived' ? (
            <div className="nisoo-partner-detail-foot">
              <button
                type="button"
                className="nisoo-rich-card-cta"
                onClick={() =>
                  selectedIsRole || !onStartParallelSession
                    ? onChatWithPartner(selectedPartner.id)
                    : onStartParallelSession(selectedPartner)
                }
              >
                {selectedIsRole ? `跟 ${selectedPartner.name} 对话` : `+ 给 ${selectedPartner.name} 开并行新活`}
              </button>
            </div>
          ) : null}
        </aside>
  );
});
