import { UiBadge, useToast } from '@ai-design-system/react';
import {
  ChevronDown,
  ChevronRight,
  Compass,
  RotateCcw,
  Save,
  Shield,
  Shirt,
  SlidersHorizontal,
} from 'lucide-react';
import { memo, useCallback, useEffect, useState } from 'react';
import { apiRequest, collectionItems, type JsonMap } from '../../lib/api';

export type CompanionDirectorState = {
  sessionKey: string;
  personaId?: string;
  voiceMode: '' | 'voice' | 'text';
  imageMode: '' | 'auto' | 'paused';
  imageChannel: 'unified_api' | 'unified_comfyui' | 'by_scene';
  sceneChannelMap?: Record<string, string>;
  location: string;
  timeOfDay: string;
  characterMood: string;
  currentOutfit: string;
  pendingPromise: string;
  recentBeat: string;
  activeIsolatedSkills: string[];
  lastImagePrompt?: string;
  lastImageUrl?: string;
  updatedAt?: string;
};

type IsolatedSkillOption = {
  id: string;
  name: string;
  description: string;
  isolateMemory: boolean;
};

const CHANNEL_OPTIONS: ReadonlyArray<{
  id: CompanionDirectorState['imageChannel'];
  label: string;
}> = [
  { id: 'unified_api', label: '统一 API' },
  { id: 'unified_comfyui', label: 'ComfyUI' },
  { id: 'by_scene', label: '分场景' },
];

export const SceneContinuityCard = memo(function SceneContinuityCard({
  sessionId,
  personaId,
  refreshKey = 0,
}: {
  sessionId?: string;
  personaId: string;
  refreshKey?: number;
}) {
  const toast = useToast();
  const [state, setState] = useState<CompanionDirectorState | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [saving, setSaving] = useState(false);
  const [isolatedSkills, setIsolatedSkills] = useState<IsolatedSkillOption[]>([]);
  const [draftLocation, setDraftLocation] = useState('');
  const [draftTime, setDraftTime] = useState('');
  const [draftOutfit, setDraftOutfit] = useState('');
  const [draftPromise, setDraftPromise] = useState('');

  const loadState = useCallback(async () => {
    try {
      const q = new URLSearchParams();
      if (sessionId) q.set('sessionId', sessionId);
      if (personaId) q.set('personaId', personaId);
      const data = await apiRequest<CompanionDirectorState>(
        `/api/v1/companion/director-state?${q.toString()}`,
      );
      setState(data);
      setDraftLocation(data.location || '');
      setDraftTime(data.timeOfDay || '');
      setDraftOutfit(data.currentOutfit || '');
      setDraftPromise(data.pendingPromise || '');
    } catch {
      // Non-blocking inspector widget
    }
  }, [sessionId, personaId]);

  const loadIsolatedSkills = useCallback(async () => {
    try {
      const raw = await apiRequest<unknown>('/api/v1/skills');
      const items = collectionItems<JsonMap>(raw);
      const filtered: IsolatedSkillOption[] = [];
      for (const item of items) {
        const isolated =
          Boolean(item.sessionIsolated) ||
          (item.includeInPrompt === false && item.source === 'file');
        if (!isolated || item.enabled === false) continue;
        const id = String(item.id || '').trim();
        if (!id) continue;
        filtered.push({
          id,
          name: String(item.name || id).trim(),
          description: String(item.description || '').trim(),
          isolateMemory: item.isolateMemory !== false,
        });
      }
      setIsolatedSkills(filtered);
    } catch {
      setIsolatedSkills([]);
    }
  }, []);

  useEffect(() => {
    void loadState();
    void loadIsolatedSkills();
  }, [loadState, loadIsolatedSkills, refreshKey]);

  const patchDirector = useCallback(
    async (patch: Record<string, unknown>, successMsg: string) => {
      setSaving(true);
      try {
        const updated = await apiRequest<CompanionDirectorState>(
          '/api/v1/companion/director-state',
          {
            method: 'PUT',
            body: JSON.stringify({
              sessionId: sessionId || '',
              personaId,
              ...patch,
            }),
          },
        );
        setState(updated);
        setDraftLocation(updated.location || '');
        setDraftTime(updated.timeOfDay || '');
        setDraftOutfit(updated.currentOutfit || '');
        setDraftPromise(updated.pendingPromise || '');
        toast.notify({ title: successMsg, tone: 'success', duration: 2200 });
      } catch (err) {
        toast.notify({
          title: '保存场景状态失败',
          description: err instanceof Error ? err.message : '请稍后再试',
          tone: 'danger',
        });
      } finally {
        setSaving(false);
      }
    },
    [sessionId, personaId, toast],
  );

  const handleSaveCard = () => {
    void patchDirector(
      {
        location: draftLocation,
        timeOfDay: draftTime,
        currentOutfit: draftOutfit,
        pendingPromise: draftPromise,
      },
      '场景连续性状态卡已更新',
    );
  };

  const handleResetCard = () => {
    void patchDirector({ resetScene: true }, '已重置当前场景状态卡');
  };

  const handleToggleSkill = (skillId: string) => {
    const cur = state?.activeIsolatedSkills || [];
    const slug = skillId.replace(/^file:/i, '');
    const exists = cur.some(
      (s) => s.toLowerCase() === skillId.toLowerCase() || s.toLowerCase() === slug.toLowerCase(),
    );
    const next = exists
      ? cur.filter(
          (s) => s.toLowerCase() !== skillId.toLowerCase() && s.toLowerCase() !== slug.toLowerCase(),
        )
      : [...cur, slug];
    void patchDirector(
      { activeIsolatedSkills: next },
      exists ? `已关闭本会话隔离技能` : `已仅在本会话启用隔离技能`,
    );
  };

  const hasScene = Boolean(
    state?.location || state?.timeOfDay || state?.currentOutfit || state?.pendingPromise,
  );
  const currentChannel = state?.imageChannel || 'unified_api';
  const isImagePaused = state?.imageMode === 'paused';

  return (
    <section className="nisoo-scene-card" aria-label="场景与画风">
      <button
        type="button"
        className="nisoo-scene-card-head"
        onClick={() => setExpanded((v) => !v)}
        aria-expanded={expanded}
      >
        <span className="nisoo-scene-card-title">
          <Compass size={14} />
          <strong>场景与画风</strong>
        </span>
        <span className="nisoo-scene-card-badges">
          {hasScene ? <UiBadge variant="dot" tone="accent">已续接</UiBadge> : null}
          {isImagePaused ? <UiBadge variant="dot" tone="warning">暂不出图</UiBadge> : null}
          {expanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
        </span>
      </button>

      {!expanded && hasScene ? (
        <div className="nisoo-scene-summary">
          {state?.location ? <span>地点：{state.location}</span> : null}
          {state?.currentOutfit ? (
            <span>
              <Shirt size={11} /> {state.currentOutfit}
            </span>
          ) : null}
          {state?.pendingPromise ? <span>约定：{state.pendingPromise}</span> : null}
        </div>
      ) : null}

      {expanded ? (
        <div className="nisoo-scene-body">
          <div className="nisoo-scene-grid">
            <label>
              <span>当前地点</span>
              <input
                type="text"
                value={draftLocation}
                onChange={(e) => setDraftLocation(e.target.value)}
                placeholder="例：傍晚窗边书房 / 海边咖啡馆"
              />
            </label>
            <label>
              <span>场景时间</span>
              <input
                type="text"
                value={draftTime}
                onChange={(e) => setDraftTime(e.target.value)}
                placeholder="例：雨后黄昏 / 次日早晨"
              />
            </label>
            <label className="is-full">
              <span>当前衣着与配饰</span>
              <input
                type="text"
                value={draftOutfit}
                onChange={(e) => setDraftOutfit(e.target.value)}
                placeholder="例：雾灰针织马甲配白衬衫、暖色发夹"
              />
            </label>
            <label className="is-full">
              <span>未完成约定（主动关怀优先续接）</span>
              <input
                type="text"
                value={draftPromise}
                onChange={(e) => setDraftPromise(e.target.value)}
                placeholder="例：九点一起看电影 / 明早一起喝手冲"
              />
            </label>
          </div>

          <div className="nisoo-scene-ops">
            <button
              type="button"
              className="nisoo-soft-pill-sm"
              disabled={saving}
              onClick={handleResetCard}
            >
              <RotateCcw size={12} /> 重置
            </button>
            <button
              type="button"
              className="nisoo-primary-pill-sm"
              disabled={saving}
              onClick={handleSaveCard}
            >
              <Save size={12} /> {saving ? '保存中…' : '保存状态卡'}
            </button>
          </div>

          <div className="nisoo-scene-control-row">
            <span className="nisoo-scene-sub-label">
              <SlidersHorizontal size={12} /> 生图通道
            </span>
            <div className="nisoo-scene-pills">
              {CHANNEL_OPTIONS.map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  disabled={saving}
                  className={`nisoo-scene-pill${currentChannel === opt.id ? ' is-active' : ''}`}
                  onClick={() => void patchDirector({ imageChannel: opt.id }, `生图通道已切至「${opt.label}」`)}
                >
                  {opt.label}
                </button>
              ))}
              <button
                type="button"
                disabled={saving}
                className={`nisoo-scene-pill${isImagePaused ? ' is-active' : ''}`}
                onClick={() =>
                  void patchDirector(
                    { imageMode: isImagePaused ? 'auto' : 'paused' },
                    isImagePaused ? '已恢复会话出图' : '已暂停本会话自动出图',
                  )
                }
              >
                {isImagePaused ? '恢复出图' : '暂停出图'}
              </button>
            </div>
          </div>

          {isolatedSkills.length > 0 ? (
            <div className="nisoo-scene-control-row">
              <span className="nisoo-scene-sub-label">
                <Shield size={12} /> 本会话隔离技能（不污染长期记忆）
              </span>
              <div className="nisoo-scene-pills">
                {isolatedSkills.map((sk) => {
                  const slug = sk.id.replace(/^file:/i, '');
                  const active = (state?.activeIsolatedSkills || []).some(
                    (s) => s.toLowerCase() === sk.id.toLowerCase() || s.toLowerCase() === slug.toLowerCase(),
                  );
                  return (
                    <button
                      key={sk.id}
                      type="button"
                      disabled={saving}
                      title={sk.description || sk.name}
                      className={`nisoo-scene-pill${active ? ' is-active' : ''}`}
                      onClick={() => handleToggleSkill(sk.id)}
                    >
                      {sk.name}
                    </button>
                  );
                })}
              </div>
            </div>
          ) : null}
        </div>
      ) : null}
    </section>
  );
});
