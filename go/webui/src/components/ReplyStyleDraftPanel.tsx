import { Check, LoaderCircle, Palette, Plus, Trash2, Wand2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { apiRequest } from '../lib/api';

export type ReplyStyleItem = {
  id: string;
  name: string;
  tagline?: string;
  bestFor?: string;
  prompt: string;
  exampleReply?: string;
  active?: boolean;
  custom?: boolean;
  warmth?: number;
  brevity?: number;
  catchphrases?: string[];
};

export function ReplyStyleDraftPanel({
  activeStyleId,
  onStyleChanged,
  onClose,
}: {
  activeStyleId: string;
  onStyleChanged?: (styleId: string) => void;
  onClose: () => void;
}) {
  const [presets, setPresets] = useState<ReplyStyleItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [tab, setTab] = useState<'gallery' | 'create' | 'extract'>('gallery');
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [customName, setCustomName] = useState('');
  const [customTagline, setCustomTagline] = useState('');
  const [customPrompt, setCustomPrompt] = useState('');
  const [warmth, setWarmth] = useState(72);
  const [brevity, setBrevity] = useState(68);
  const [catchphrasesText, setCatchphrasesText] = useState('');
  const [extractName, setExtractName] = useState('');
  const [samplesText, setSamplesText] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const loadPresets = async (signal?: AbortSignal) => {
    setLoading(true);
    setError('');
    try {
      const res = await apiRequest<{ presets?: ReplyStyleItem[] }>('/api/v1/runtime/style-presets', { signal });
      if (!signal?.aborted) setPresets(Array.isArray(res.presets) ? res.presets : []);
    } catch (err) {
      if (!signal?.aborted) setError(err instanceof Error ? err.message : '读取说话风格列表失败');
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  };

  useEffect(() => {
    const controller = new AbortController();
    void loadPresets(controller.signal);
    return () => controller.abort();
  }, []);

  const handleApply = async (id: string) => {
    setSubmitting(true);
    setError('');
    setNotice('');
    try {
      await apiRequest('/api/v1/runtime/style-presets/apply', {
        method: 'POST',
        body: JSON.stringify({ presetId: id }),
      });
      await loadPresets();
      onStyleChanged?.(id);
      setNotice('已切换常驻说话风格');
    } catch (err) {
      setError(err instanceof Error ? err.message : '切换失败');
    } finally {
      setSubmitting(false);
    }
  };

  const handleCreateCustom = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!customName.trim() || !customPrompt.trim()) {
      setError('请填写风格名称与核心说话要求');
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      const catchphrases = catchphrasesText
        .split(/[,，、\s]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      const saved = await apiRequest<ReplyStyleItem>('/api/v1/reply-styles/custom', {
        method: 'POST',
        body: JSON.stringify({
          name: customName.trim(),
          tagline: customTagline.trim(),
          prompt: customPrompt.trim(),
          warmth,
          brevity,
          catchphrases,
        }),
      });
      await apiRequest('/api/v1/runtime/style-presets/apply', {
        method: 'POST',
        body: JSON.stringify({ presetId: saved.id }),
      });
      setCustomName('');
      setCustomTagline('');
      setCustomPrompt('');
      setCatchphrasesText('');
      await loadPresets();
      onStyleChanged?.(saved.id);
      setNotice(`已保存并应用自定义风格「${saved.name}」`);
      setTab('gallery');
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存自定义风格失败');
    } finally {
      setSubmitting(false);
    }
  };

  const handleExtract = async (e: React.FormEvent) => {
    e.preventDefault();
    const lines = samplesText
      .split('\n')
      .map((s) => s.trim())
      .filter(Boolean);
    if (!lines.length) {
      setError('请粘贴至少 1~3 句你喜欢的聊天示范');
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      const extracted = await apiRequest<ReplyStyleItem>('/api/v1/reply-styles/extract', {
        method: 'POST',
        body: JSON.stringify({
          name: extractName.trim() || '我的专属语感',
          samples: lines,
          save: true,
          apply: true,
        }),
      });
      setExtractName('');
      setSamplesText('');
      await loadPresets();
      onStyleChanged?.(extracted.id);
      setNotice(`已从示范提炼并启用「${extracted.name}」`);
      setTab('gallery');
    } catch (err) {
      setError(err instanceof Error ? err.message : '提炼风格失败');
    } finally {
      setSubmitting(false);
    }
  };

  const handleDeleteCustom = async (id: string) => {
    setSubmitting(true);
    setError('');
    try {
      await apiRequest(`/api/v1/reply-styles/custom/${encodeURIComponent(id)}`, { method: 'DELETE' });
      await loadPresets();
      setNotice('已删除自定义风格');
    } catch (err) {
      setError(err instanceof Error ? err.message : '删除失败');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="nisoo-vault-form" aria-label="口吻草稿编辑器">
      <div className="nisoo-settings-card-row">
        <div className="nisoo-inline-btn-pair">
          <button type="button" className={tab === 'gallery' ? 'nisoo-primary-pill-sm' : 'nisoo-soft-pill-sm'} onClick={() => setTab('gallery')}>
            <Palette size={13} /> 风格库 ({presets.length})
          </button>
          <button type="button" className={tab === 'extract' ? 'nisoo-primary-pill-sm' : 'nisoo-soft-pill-sm'} onClick={() => setTab('extract')}>
            <Wand2 size={13} /> 范例萃取
          </button>
          <button type="button" className={tab === 'create' ? 'nisoo-primary-pill-sm' : 'nisoo-soft-pill-sm'} onClick={() => setTab('create')}>
            <Plus size={13} /> 手动定制
          </button>
        </div>
        <button type="button" className="nisoo-soft-pill-sm" onClick={onClose}>
          收起（保留原风格）
        </button>
      </div>

      {error ? <p className="nisoo-settings-alert is-error" role="alert">{error}</p> : null}
      {notice ? <p className="nisoo-settings-alert is-ok">{notice}</p> : null}

      {tab === 'gallery' ? (
        <div className="nisoo-settings-stack">
          {loading && !presets.length ? (
            <p className="nisoo-muted-hint"><LoaderCircle size={13} className="spin" /> 正在加载风格库…</p>
          ) : (
            presets.map((preset) => {
              const isCurrent = preset.active || preset.id === activeStyleId;
              return (
                <div key={preset.id} className="nisoo-settings-list-row">
                  <div>
                    <strong>{preset.name}{preset.custom ? ' · 自定义' : ''}</strong>
                    <small>{preset.tagline || preset.exampleReply || ''}</small>
                  </div>
                  <div className="nisoo-inline-btn-pair">
                    <button
                      type="button"
                      className={isCurrent ? 'nisoo-primary-pill-sm' : 'nisoo-soft-pill-sm'}
                      disabled={submitting}
                      onClick={() => void handleApply(preset.id)}
                    >
                      {isCurrent ? <><Check size={12} /> 使用中</> : '启用'}
                    </button>
                    {preset.custom ? (
                      <button
                        type="button"
                        className="nisoo-soft-pill-sm"
                        disabled={submitting}
                        aria-label="删除自定义风格"
                        onClick={() => void handleDeleteCustom(preset.id)}
                      >
                        <Trash2 size={12} />
                      </button>
                    ) : null}
                  </div>
                </div>
              );
            })
          )}
        </div>
      ) : null}

      {tab === 'extract' ? (
        <form className="nisoo-vault-form" onSubmit={(e) => void handleExtract(e)}>
          <label>
            <span>风格名称</span>
            <input type="text" value={extractName} onChange={(e) => setExtractName(e.target.value)} placeholder="如：深夜温柔学姐 / 干练搭子" />
          </label>
          <label>
            <span>贴入 2~6 句喜欢的示范（每行一句）</span>
            <textarea rows={4} value={samplesText} onChange={(e) => setSamplesText(e.target.value)} placeholder="每行粘贴一句示例对话" />
          </label>
          <div className="nisoo-inline-btn-pair">
            <button type="submit" className="nisoo-primary-pill-sm" disabled={submitting}>
              {submitting ? '提炼中…' : '提炼并启用'}
            </button>
            <button type="button" className="nisoo-soft-pill-sm" onClick={onClose}>取消</button>
          </div>
        </form>
      ) : null}

      {tab === 'create' ? (
        <form className="nisoo-vault-form" onSubmit={(e) => void handleCreateCustom(e)}>
          <label>
            <span>风格名称</span>
            <input type="text" value={customName} onChange={(e) => setCustomName(e.target.value)} placeholder="如：干练产品搭档" required />
          </label>
          <label>
            <span>一句话定位</span>
            <input type="text" value={customTagline} onChange={(e) => setCustomTagline(e.target.value)} placeholder="简短描述这个口吻" />
          </label>
          <label>
            <span>情绪温度 ({warmth}%)</span>
            <input type="range" min={10} max={100} value={warmth} onChange={(e) => setWarmth(Number(e.target.value))} />
          </label>
          <label>
            <span>短句节奏 ({brevity}%)</span>
            <input type="range" min={10} max={100} value={brevity} onChange={(e) => setBrevity(Number(e.target.value))} />
          </label>
          <label>
            <span>常用语气词 / 口癖</span>
            <input type="text" value={catchphrasesText} onChange={(e) => setCatchphrasesText(e.target.value)} placeholder="空格或逗号分隔" />
          </label>
          <label>
            <span>核心说话规则提示词</span>
            <textarea rows={3} value={customPrompt} onChange={(e) => setCustomPrompt(e.target.value)} required placeholder="描述说话节奏、称呼与边界" />
          </label>
          <div className="nisoo-inline-btn-pair">
            <button type="submit" className="nisoo-primary-pill-sm" disabled={submitting}>保存并启用</button>
            <button type="button" className="nisoo-soft-pill-sm" onClick={onClose}>取消</button>
          </div>
        </form>
      ) : null}
    </div>
  );
}
