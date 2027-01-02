import { UiBadge, UiPopconfirm, UiSkeleton, useToast } from '@ai-design-system/react';
import { UiCraftCard, UiRollingNumber } from '@ai-design-system/react/core';
import { Check, Eye, RefreshCw, Shirt, Sparkles, Trash2 } from 'lucide-react';
import { memo, useCallback, useEffect, useState, type CSSProperties } from 'react';
import { apiRequest, resolveMediaUrl } from '../../lib/api';

export type PersonaLookbookItem = {
  id: string;
  personaId: string;
  title: string;
  category: string;
  outfitSummary: string;
  imageUrl: string;
  prompt?: string;
  isCurrentWearing: boolean;
  anchorVerified: boolean;
  createdAt: string;
};

const LOOKBOOK_CATEGORIES = ['全部', '日常', '居家', '职场', '礼服', '季节', '主题'] as const;

export const PersonaLookbookPanel = memo(function PersonaLookbookPanel({
  personaId,
  personaName,
  sessionId,
}: {
  personaId: string;
  personaName?: string;
  sessionId?: string;
}) {
  const toast = useToast();
  const [items, setItems] = useState<PersonaLookbookItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [category, setCategory] = useState<string>('全部');
  const [busyId, setBusyId] = useState('');
  const [openPromptId, setOpenPromptId] = useState('');

  const loadLookbook = useCallback(async () => {
    setLoading(true);
    try {
      const q = new URLSearchParams({ limit: '80' });
      if (personaId) q.set('personaId', personaId);
      if (category && category !== '全部') q.set('category', category);
      const res = await apiRequest<{ items?: PersonaLookbookItem[] }>(
        `/api/v1/companion/lookbook?${q.toString()}`,
      );
      setItems(Array.isArray(res?.items) ? res.items : []);
    } catch {
      setItems([]);
    } finally {
      setLoading(false);
    }
  }, [personaId, category]);

  useEffect(() => {
    void loadLookbook();
  }, [loadLookbook]);

  const handleSetCurrent = async (item: PersonaLookbookItem) => {
    setBusyId(item.id);
    try {
      await apiRequest(`/api/v1/companion/lookbook/${encodeURIComponent(item.id)}`, {
        method: 'PATCH',
        body: JSON.stringify({
          isCurrentWearing: true,
          sessionId: sessionId || '',
        }),
      });
      toast.notify({
        title: `已设为「${personaName || item.personaId}」当前穿搭`,
        description: '已同步至本会话的场景连续性状态卡',
        tone: 'success',
        duration: 2400,
      });
      await loadLookbook();
    } catch (err) {
      toast.notify({
        title: '设置当前穿搭失败',
        description: err instanceof Error ? err.message : '请稍后重试',
        tone: 'danger',
      });
    } finally {
      setBusyId('');
    }
  };

  const handleDelete = async (item: PersonaLookbookItem) => {
    setBusyId(item.id);
    try {
      await apiRequest(`/api/v1/companion/lookbook/${encodeURIComponent(item.id)}`, {
        method: 'DELETE',
      });
      setItems((prev) => prev.filter((it) => it.id !== item.id));
      toast.notify({ title: '已从穿搭图鉴移除', tone: 'info', duration: 2000 });
    } catch (err) {
      toast.notify({
        title: '移除失败',
        description: err instanceof Error ? err.message : '请稍后重试',
        tone: 'danger',
      });
    } finally {
      setBusyId('');
    }
  };

  return (
    <div className="nisoo-lookbook-pane">
      <div className="nisoo-lookbook-head">
        <div className="nisoo-lookbook-filters" role="group" aria-label="穿搭分类筛选">
          {LOOKBOOK_CATEGORIES.map((cat) => (
            <button
              key={cat}
              type="button"
              className={`nisoo-gallery-filter-chip${category === cat ? ' is-active' : ''}`}
              onClick={() => setCategory(cat)}
            >
              {cat}
            </button>
          ))}
        </div>
        <div className="nisoo-lookbook-head-right">
          <span className="nisoo-lookbook-count tabular-nums">
            共 <UiRollingNumber value={items.length} /> 套
          </span>
          <button
            type="button"
            className="nisoo-soft-pill-sm"
            onClick={() => void loadLookbook()}
            disabled={loading}
          >
            <RefreshCw size={12.5} className={loading ? 'nisoo-spin' : ''} /> 刷新
          </button>
        </div>
      </div>

      {loading ? (
        <UiSkeleton lines={5} />
      ) : items.length === 0 ? (
        <UiCraftCard surface="porcelain" className="nisoo-lookbook-empty">
          <Shirt size={24} />
          <strong>还没有收录「{personaName || '当前角色'}」的穿搭图鉴</strong>
          <p>
            在对话中生成满意的角色照片后，点击图片下方的「收录穿搭」，即可自动按分类归档并一键同步到场景连续性状态卡。
          </p>
        </UiCraftCard>
      ) : (
        <div className="nisoo-lookbook-grid">
          {items.map((item, idx) => {
            const imgSrc = resolveMediaUrl(item.imageUrl);
            const showPrompt = openPromptId === item.id;
            return (
              <UiCraftCard
                key={item.id}
                surface="porcelain"
                className="nisoo-lookbook-card"
                style={{ '--stagger': Math.min(idx, 8) } as CSSProperties}
              >
                <div className="nisoo-lookbook-media ui-media-thumb">
                  <img src={imgSrc} alt={item.title} loading="lazy" decoding="async" />
                  <div className="nisoo-lookbook-media-badges">
                    <UiBadge tone="neutral">{item.category}</UiBadge>
                    {item.isCurrentWearing ? <UiBadge tone="accent">当前穿着</UiBadge> : null}
                  </div>
                </div>
                <div className="nisoo-lookbook-info">
                  <strong>{item.title}</strong>
                  {item.outfitSummary ? <p>{item.outfitSummary}</p> : null}
                  <div className="nisoo-lookbook-actions">
                    {!item.isCurrentWearing ? (
                      <button
                        type="button"
                        className="nisoo-primary-pill-sm"
                        disabled={busyId === item.id}
                        onClick={() => void handleSetCurrent(item)}
                      >
                        <Sparkles size={12} /> 设为当前穿着
                      </button>
                    ) : (
                      <span className="nisoo-lookbook-wearing-tag">
                        <Check size={12} /> 场景同步中
                      </span>
                    )}
                    {item.prompt ? (
                      <button
                        type="button"
                        className="nisoo-soft-pill-sm"
                        onClick={() => setOpenPromptId(showPrompt ? '' : item.id)}
                      >
                        <Eye size={12} /> {showPrompt ? '收起' : '提示词'}
                      </button>
                    ) : null}
                    <UiPopconfirm
                      tone="danger"
                      title={`移除穿搭「${item.title}」？`}
                      description="移除后不可恢复，定妆照将从穿搭图鉴中永久删除。"
                      confirmLabel="确认移除"
                      cancelLabel="取消"
                      disabled={busyId === item.id}
                      onConfirm={() => void handleDelete(item)}
                      trigger={
                        <button
                          type="button"
                          className="nisoo-soft-pill-sm"
                          disabled={busyId === item.id}
                          aria-label={`移除 ${item.title}`}
                        >
                          <Trash2 size={12} />
                        </button>
                      }
                    />
                  </div>
                  {showPrompt && item.prompt ? (
                    <pre className="nisoo-lookbook-prompt">{item.prompt}</pre>
                  ) : null}
                </div>
              </UiCraftCard>
            );
          })}
        </div>
      )}
    </div>
  );
});
