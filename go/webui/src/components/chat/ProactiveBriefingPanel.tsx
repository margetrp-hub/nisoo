import { RefreshCw } from 'lucide-react';
import { memo, useCallback, useEffect, useState, type CSSProperties } from 'react';
import { apiRequest } from '../../lib/api';

export type ProactiveActionItem = {
  id: string;
  label: string;
  hint?: string;
  prompt: string;
  kind: 'primary' | 'action' | 'watch' | string;
  badge?: string;
};

export type ProactiveBriefingSnapshot = {
  greeting: string;
  summaryLine: string;
  personaId: string;
  personaName: string;
  pendingApprovals: number;
  runningWorks: number;
  recentDoneWorks: number;
  upcomingReminders: number;
  activeWatchdogs: number;
  enabledMcpCount: number;
  readyHarnesses: string[];
  sshHosts: string[];
  actions: ProactiveActionItem[];
  generatedAt: string;
};

export const ProactiveBriefingPanel = memo(function ProactiveBriefingPanel({
  personaId,
  onTriggerAction,
  onOpenBoard,
}: {
  personaId?: string;
  onTriggerAction: (prompt: string) => void;
  onOpenBoard?: () => void;
}) {
  const [briefing, setBriefing] = useState<ProactiveBriefingSnapshot | null>(null);
  const [patrolling, setPatrolling] = useState(false);

  const loadBriefing = useCallback(
    async (signal?: AbortSignal) => {
      const qs = personaId ? `?personaId=${encodeURIComponent(personaId)}` : '';
      try {
        const res = await apiRequest<ProactiveBriefingSnapshot>(`/api/v1/companion/proactive/briefing${qs}`, {
          signal,
        });
        if (!signal?.aborted && res && Array.isArray(res.actions)) {
          setBriefing(res);
        }
      } catch {
        // Ignore transient offline errors
      }
    },
    [personaId],
  );

  useEffect(() => {
    const ctrl = new AbortController();
    void loadBriefing(ctrl.signal);
    return () => ctrl.abort();
  }, [loadBriefing]);

  const handleManualPatrol = async () => {
    if (patrolling) return;
    setPatrolling(true);
    try {
      const res = await apiRequest<ProactiveBriefingSnapshot>('/api/v1/companion/proactive/patrol', {
        method: 'POST',
        body: JSON.stringify({ personaId: personaId || '' }),
      });
      if (res && Array.isArray(res.actions)) {
        setBriefing(res);
      }
    } catch {
      await loadBriefing();
    } finally {
      setPatrolling(false);
    }
  };

  if (!briefing) return null;

  return (
    <section className="nisoo-proactive-briefing" aria-label="伙伴主动简报">
      <div className="nisoo-pb-head">
        <span className="nisoo-pb-pulse" aria-hidden="true" />
        <div className="nisoo-pb-head-copy">
          <strong>{briefing.greeting}</strong>
          <p className="nisoo-pb-summary">{briefing.summaryLine}</p>
        </div>
        <button
          type="button"
          className="nisoo-pb-refresh-btn"
          disabled={patrolling}
          onClick={() => void handleManualPatrol()}
          title="立刻重新扫描本机环境与待办状态"
          aria-label="重新扫描状态"
        >
          <RefreshCw size={12.5} className={patrolling ? 'spin' : undefined} aria-hidden="true" />
          <span>{patrolling ? '巡检中…' : '扫一眼'}</span>
        </button>
      </div>

      <div className="nisoo-pb-stats">
        {briefing.sshHosts.length > 0 ? (
          <span className="nisoo-pb-chip is-accent">SSH 主机 · {briefing.sshHosts.length}</span>
        ) : null}
        {briefing.readyHarnesses.length > 0 ? (
          <span className="nisoo-pb-chip is-ok">本机工具 · {briefing.readyHarnesses.slice(0, 3).join(' / ')}</span>
        ) : null}
        {onOpenBoard && briefing.pendingApprovals > 0 ? (
          <button type="button" className="nisoo-pb-chip is-warn is-clickable" onClick={onOpenBoard}>
            待拍板 · {briefing.pendingApprovals}
          </button>
        ) : (
          <span className={`nisoo-pb-chip${briefing.pendingApprovals > 0 ? ' is-warn' : ''}`}>
            待拍板 · {briefing.pendingApprovals}
          </span>
        )}
        <span className="nisoo-pb-chip">后台值守 · {briefing.activeWatchdogs}</span>
      </div>

      {briefing.actions.length > 0 ? (
        <div className="nisoo-pb-actions" aria-label="主动一键动作">
          {briefing.actions.map((act, idx) => (
            <button
              key={act.id}
              type="button"
              className={`nisoo-pb-action-card${act.kind === 'primary' ? ' is-primary' : ''}`}
              style={{ '--stagger': idx } as CSSProperties}
              onClick={() => onTriggerAction(act.prompt)}
            >
              <span className="nisoo-pb-action-top">
                <strong>{act.label}</strong>
                {act.badge ? <span className="nisoo-pb-action-badge">{act.badge}</span> : null}
              </span>
              {act.hint ? <small>{act.hint}</small> : null}
            </button>
          ))}
        </div>
      ) : null}
    </section>
  );
});
