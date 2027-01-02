import { UiButton, useToast } from '@ai-design-system/react';
import { UiCraftCard } from '@ai-design-system/react/core';
import { Grid3X3, LoaderCircle, RefreshCw, Sparkles, Trash2, Upload, Wand2 } from 'lucide-react';
import { memo, useCallback, useEffect, useRef, useState, type ChangeEvent } from 'react';
import { apiRequest, resolveMediaUrl } from '../../lib/api';
import {
  EXPRESSION_EMOTIONS,
  EXPRESSION_EMOTION_LABELS,
  type ExpressionEmotion,
} from '../chat/voiceSentenceEmotion';

export const EXPRESSIONS_UPDATED_EVENT = 'nisoo:expressions-updated';

type ExpressionPackResponse = {
  personaId: string;
  items: Record<string, string>;
  count: number;
  total: number;
};

type CropBox = { x: number; y: number; size: number };

export const ExpressionPackStudio = memo(function ExpressionPackStudio({
  personaId,
  personaName,
  onUpdated,
}: {
  personaId: string;
  personaName?: string;
  onUpdated?: (items: Record<string, string>) => void;
}) {
  const toast = useToast();
  const [items, setItems] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [busyEmotion, setBusyEmotion] = useState('');
  const [batchBusy, setBatchBusy] = useState(false);
  const [previewEmotion, setPreviewEmotion] = useState<ExpressionEmotion>('neutral');
  const [targetEmotion, setTargetEmotion] = useState<ExpressionEmotion>('neutral');
  const [visualHint, setVisualHint] = useState('');
  const [error, setError] = useState('');

  // Interactive coordinate-grid cropper state (inspired by faces.py grid + crop)
  const [sourceDataUri, setSourceDataUri] = useState('');
  const [sourceDims, setSourceDims] = useState<{ w: number; h: number }>({ w: 0, h: 0 });
  const [cropBox, setCropBox] = useState<CropBox>({ x: 0, y: 0, size: 512 });
  const [showGrid, setShowGrid] = useState(true);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const loadedImageRef = useRef<HTMLImageElement | null>(null);

  const emitUpdated = useCallback(
    (nextItems: Record<string, string>) => {
      setItems(nextItems);
      onUpdated?.(nextItems);
      if (typeof window !== 'undefined') {
        window.dispatchEvent(
          new CustomEvent(EXPRESSIONS_UPDATED_EVENT, {
            detail: { personaId, items: nextItems },
          }),
        );
      }
    },
    [onUpdated, personaId],
  );

  const loadPack = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const res = await apiRequest<ExpressionPackResponse>(
        `/api/v1/companion/expressions?personaId=${encodeURIComponent(personaId || 'aqi')}`,
      );
      setItems(res.items || {});
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载表情包失败');
    } finally {
      setLoading(false);
    }
  }, [personaId]);

  useEffect(() => {
    void loadPack();
  }, [loadPack]);

  // Draw coordinate grid + crop square preview whenever source or box changes.
  useEffect(() => {
    const canvas = canvasRef.current;
    const img = loadedImageRef.current;
    if (!canvas || !img || !sourceDims.w || !sourceDims.h) return;
    const maxPreview = 320;
    const ratio = Math.min(maxPreview / sourceDims.w, maxPreview / sourceDims.h, 1);
    const cw = Math.max(120, Math.round(sourceDims.w * ratio));
    const ch = Math.max(120, Math.round(sourceDims.h * ratio));
    canvas.width = cw;
    canvas.height = ch;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    ctx.clearRect(0, 0, cw, ch);
    ctx.drawImage(img, 0, 0, cw, ch);

    if (showGrid) {
      const stepPx = Math.max(16, Math.round(Math.min(sourceDims.w, sourceDims.h) / 16));
      ctx.font = '10px sans-serif';
      for (let x = 0; x < sourceDims.w; x += stepPx) {
        const px = x * ratio;
        const major = x % (stepPx * 4) === 0;
        ctx.strokeStyle = major ? 'rgba(239,68,68,0.65)' : 'rgba(239,68,68,0.22)';
        ctx.lineWidth = major ? 1.5 : 0.75;
        ctx.beginPath();
        ctx.moveTo(px, 0);
        ctx.lineTo(px, ch);
        ctx.stroke();
        if (major) {
          ctx.fillStyle = 'rgba(239,68,68,0.9)';
          ctx.fillText(String(x), px + 2, 10);
        }
      }
      for (let y = 0; y < sourceDims.h; y += stepPx) {
        const py = y * ratio;
        const major = y % (stepPx * 4) === 0;
        ctx.strokeStyle = major ? 'rgba(59,130,246,0.65)' : 'rgba(59,130,246,0.22)';
        ctx.lineWidth = major ? 1.5 : 0.75;
        ctx.beginPath();
        ctx.moveTo(0, py);
        ctx.lineTo(cw, py);
        ctx.stroke();
        if (major) {
          ctx.fillStyle = 'rgba(59,130,246,0.9)';
          ctx.fillText(String(y), 2, py + 10);
        }
      }
    }

    // Highlight active square crop box
    ctx.strokeStyle = '#10b981';
    ctx.lineWidth = 2;
    ctx.strokeRect(
      cropBox.x * ratio,
      cropBox.y * ratio,
      cropBox.size * ratio,
      cropBox.size * ratio,
    );
  }, [cropBox, showGrid, sourceDataUri, sourceDims]);

  const handlePickReferenceFile = (ev: ChangeEvent<HTMLInputElement>) => {
    const file = ev.target.files?.[0];
    ev.target.value = '';
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      const uri = typeof reader.result === 'string' ? reader.result : '';
      if (!uri) return;
      const img = new Image();
      img.onload = () => {
        loadedImageRef.current = img;
        const w = img.naturalWidth || 512;
        const h = img.naturalHeight || 512;
        const side = Math.min(w, h);
        const defSize = Math.round(side * 0.72);
        setSourceDims({ w, h });
        setCropBox({
          x: Math.max(0, Math.round((w - defSize) / 2)),
          y: Math.max(0, Math.round((h - defSize) * 0.25)),
          size: defSize,
        });
        setSourceDataUri(uri);
      };
      img.src = uri;
    };
    reader.readAsDataURL(file);
  };

  const handleUploadCropped = async (emotion: ExpressionEmotion) => {
    if (!sourceDataUri || busyEmotion || batchBusy) return;
    setBusyEmotion(emotion);
    setError('');
    try {
      const res = await apiRequest<ExpressionPackResponse>('/api/v1/companion/expressions/upload', {
        method: 'POST',
        body: JSON.stringify({
          personaId: personaId || 'aqi',
          emotion,
          dataUri: sourceDataUri,
          box: cropBox,
        }),
      });
      emitUpdated(res.items || {});
      setPreviewEmotion(emotion);
      toast.notify({
        tone: 'success',
        title: `已裁切保存「${EXPRESSION_EMOTION_LABELS[emotion]}」表情`,
        description: '512×512 统一机位头像已生效，通话与舞台即时无闪烁切换。',
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : '裁切上传失败');
    } finally {
      setBusyEmotion('');
    }
  };

  const handleGenerateOne = async (emotion: ExpressionEmotion) => {
    if (busyEmotion || batchBusy) return;
    setBusyEmotion(emotion);
    setError('');
    try {
      const res = await apiRequest<ExpressionPackResponse>('/api/v1/companion/expressions/generate', {
        method: 'POST',
        body: JSON.stringify({
          personaId: personaId || 'aqi',
          emotion,
          visualDescription: visualHint.trim() || undefined,
          baseDataUri: emotion === 'neutral' && sourceDataUri ? sourceDataUri : undefined,
          box: sourceDataUri && sourceDims.w > 0 ? cropBox : undefined,
        }),
      });
      emitUpdated(res.items || {});
      setPreviewEmotion(emotion);
      toast.notify({
        tone: 'success',
        title: `已生成「${EXPRESSION_EMOTION_LABELS[emotion]}」表情`,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : `生成 ${EXPRESSION_EMOTION_LABELS[emotion]} 失败`);
    } finally {
      setBusyEmotion('');
    }
  };

  const handleGenerateRemaining = async () => {
    if (busyEmotion || batchBusy) return;
    const missing = EXPRESSION_EMOTIONS.filter((e) => !items[e]);
    if (!missing.length) {
      toast.notify({ tone: 'info', title: '10 套标准表情已全部就绪' });
      return;
    }
    setBatchBusy(true);
    setError('');
    let currentItems = { ...items };
    try {
      for (const emotion of missing) {
        setBusyEmotion(emotion);
        const res = await apiRequest<ExpressionPackResponse>('/api/v1/companion/expressions/generate', {
          method: 'POST',
          body: JSON.stringify({
            personaId: personaId || 'aqi',
            emotion,
            visualDescription: visualHint.trim() || undefined,
            baseDataUri: emotion === 'neutral' && sourceDataUri ? sourceDataUri : undefined,
          }),
        });
        currentItems = res.items || currentItems;
        emitUpdated(currentItems);
        setPreviewEmotion(emotion);
      }
      toast.notify({
        tone: 'success',
        title: '10 表情套图已全部补齐',
        description: '角色通话与对话舞台将按每句情绪自动无闪烁切换表情。',
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : '批量生成中断，已完成部分已保留');
    } finally {
      setBusyEmotion('');
      setBatchBusy(false);
    }
  };

  const handleDeleteOne = async (emotion?: ExpressionEmotion) => {
    if (busyEmotion || batchBusy) return;
    setError('');
    try {
      const qs = new URLSearchParams({ personaId: personaId || 'aqi' });
      if (emotion) qs.set('emotion', emotion);
      const res = await apiRequest<ExpressionPackResponse>(
        `/api/v1/companion/expressions?${qs.toString()}`,
        { method: 'DELETE' },
      );
      emitUpdated(res.items || {});
    } catch (err) {
      setError(err instanceof Error ? err.message : '移除表情失败');
    }
  };

  const readyCount = EXPRESSION_EMOTIONS.filter((e) => Boolean(items[e])).length;
  const maxBoxSize = Math.max(64, Math.min(sourceDims.w || 512, sourceDims.h || 512));

  return (
    <div className="nisoo-lookbook-pane">
      <UiCraftCard surface="porcelain" feel="fluid" className="nisoo-hub-card">
        <div className="nisoo-lookbook-head">
          <div>
            <h3>
              <Sparkles size={15} />
              <span>{personaName || personaId} · 一图十表情工坊 ({readyCount}/10)</span>
            </h3>
            <small>先锁定基准平静脸（neutral），其余 9 种表情严格保持同机位与五官一致；通话和朗读时逐句无闪烁交叉淡入。</small>
          </div>
          <div className="nisoo-lookbook-head-right">
            <UiButton
              type="button"
              size="sm"
              variant="secondary"
              disabled={batchBusy || Boolean(busyEmotion)}
              onClick={() => void handleGenerateOne('neutral')}
            >
              <Wand2 size={13} /> {items.neutral ? '重绘基准图' : '生成基准 neutral'}
            </UiButton>
            <UiButton
              type="button"
              size="sm"
              variant="primary"
              disabled={batchBusy || Boolean(busyEmotion) || readyCount === 10}
              onClick={() => void handleGenerateRemaining()}
            >
              {batchBusy ? <LoaderCircle size={13} className="nisoo-spin" /> : <Sparkles size={13} />}
              <span>{batchBusy ? `生成中 (${EXPRESSION_EMOTION_LABELS[busyEmotion as ExpressionEmotion] || ''})…` : '一键补齐剩余'}</span>
            </UiButton>
          </div>
        </div>

        <div className="nisoo-inline-form">
          <input
            type="text"
            value={visualHint}
            onChange={(e) => setVisualHint(e.target.value)}
            placeholder="可选外观锚点（如：银白双马尾、蓝色瞳孔、黑色针织衫，留空则沿用角色设定）"
            style={{ flex: '1 1 280px' }}
          />
          <input
            ref={fileInputRef}
            type="file"
            accept="image/png,image/jpeg,image/webp"
            hidden
            onChange={handlePickReferenceFile}
          />
          <UiButton type="button" size="sm" variant="secondary" onClick={() => fileInputRef.current?.click()}>
            <Upload size={13} /> 上传参考图 / 网格精裁
          </UiButton>
          {readyCount > 0 ? (
            <UiButton
              type="button"
              size="sm"
              variant="ghost"
              disabled={batchBusy || Boolean(busyEmotion)}
              onClick={() => void handleDeleteOne()}
            >
              <Trash2 size={13} /> 清空全部
            </UiButton>
          ) : null}
        </div>

        {error ? <div className="nisoo-settings-alert is-err">{error}</div> : null}

        {/* Coordinate grid cropper panel */}
        {sourceDataUri ? (
          <div className="nisoo-grant-row" style={{ alignItems: 'flex-start' }}>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              <canvas
                ref={canvasRef}
                aria-label="坐标网格裁剪预览"
                style={{ borderRadius: 'var(--ui-radius-md, 10px)', border: '1px solid var(--line)', maxWidth: '100%' }}
              />
              <small>
                原图 {sourceDims.w}×{sourceDims.h} · 绿框 {cropBox.x},{cropBox.y} ({cropBox.size}px)
              </small>
            </div>
            <div style={{ flex: '1 1 220px', display: 'grid', gap: 8 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                <strong>坐标网格精裁 (512×512)</strong>
                <button
                  type="button"
                  className="nisoo-soft-pill-sm"
                  onClick={() => setShowGrid((v) => !v)}
                >
                  <Grid3X3 size={12} /> {showGrid ? '隐藏刻度线' : '显示刻度线'}
                </button>
              </div>
              <label style={{ display: 'grid', gap: 3, fontSize: 12 }}>
                <span>水平起点 X: {cropBox.x}px</span>
                <input
                  type="range"
                  min={0}
                  max={Math.max(0, sourceDims.w - cropBox.size)}
                  value={cropBox.x}
                  onChange={(e) => setCropBox((b) => ({ ...b, x: Number(e.target.value) }))}
                />
              </label>
              <label style={{ display: 'grid', gap: 3, fontSize: 12 }}>
                <span>垂直起点 Y: {cropBox.y}px</span>
                <input
                  type="range"
                  min={0}
                  max={Math.max(0, sourceDims.h - cropBox.size)}
                  value={cropBox.y}
                  onChange={(e) => setCropBox((b) => ({ ...b, y: Number(e.target.value) }))}
                />
              </label>
              <label style={{ display: 'grid', gap: 3, fontSize: 12 }}>
                <span>正方形边长 Size: {cropBox.size}px</span>
                <input
                  type="range"
                  min={64}
                  max={maxBoxSize}
                  value={cropBox.size}
                  onChange={(e) => {
                    const nextSize = Number(e.target.value);
                    setCropBox((b) => ({
                      x: Math.min(b.x, Math.max(0, sourceDims.w - nextSize)),
                      y: Math.min(b.y, Math.max(0, sourceDims.h - nextSize)),
                      size: nextSize,
                    }));
                  }}
                />
              </label>
              <div className="nisoo-inline-form">
                <select
                  aria-label="选择写入的表情槽位"
                  value={targetEmotion}
                  onChange={(e) => setTargetEmotion(e.target.value as ExpressionEmotion)}
                >
                  {EXPRESSION_EMOTIONS.map((e) => (
                    <option key={e} value={e}>
                      {EXPRESSION_EMOTION_LABELS[e]} ({e})
                    </option>
                  ))}
                </select>
                <UiButton
                  type="button"
                  size="sm"
                  variant="primary"
                  disabled={Boolean(busyEmotion) || batchBusy}
                  onClick={() => void handleUploadCropped(targetEmotion)}
                >
                  裁切并保存至该表情
                </UiButton>
              </div>
            </div>
          </div>
        ) : null}

        {/* Zero-flicker live crossfade preview strip */}
        {readyCount > 0 ? (
          <div className="nisoo-grant-row" style={{ alignItems: 'center' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
              <div style={{ width: 68, height: 68, borderRadius: '50%', overflow: 'hidden', border: '1px solid var(--line)', flexShrink: 0 }}>
                <div className="nisoo-expression-stack">
                  {EXPRESSION_EMOTIONS.map((e) =>
                    items[e] ? (
                      <img
                        key={e}
                        src={resolveMediaUrl(items[e])}
                        alt={EXPRESSION_EMOTION_LABELS[e]}
                        className={`nisoo-expression-layer${previewEmotion === e ? ' is-shown' : ''}`}
                      />
                    ) : null,
                  )}
                </div>
              </div>
              <div style={{ display: 'grid', gap: 4 }}>
                <strong>无闪烁叠层试切：{EXPRESSION_EMOTION_LABELS[previewEmotion]}</strong>
                <div className="nisoo-scene-pills">
                  {EXPRESSION_EMOTIONS.filter((e) => Boolean(items[e])).map((e) => (
                    <button
                      key={e}
                      type="button"
                      className={`nisoo-scene-pill${previewEmotion === e ? ' is-active' : ''}`}
                      onClick={() => setPreviewEmotion(e)}
                    >
                      {EXPRESSION_EMOTION_LABELS[e]}
                    </button>
                  ))}
                </div>
              </div>
            </div>
          </div>
        ) : null}
      </UiCraftCard>

      {/* 10-expression contact sheet */}
      {loading ? (
        <div className="nisoo-gallery-empty">
          <LoaderCircle size={20} className="nisoo-spin" />
          <span>正在加载表情套图…</span>
        </div>
      ) : (
        <div className="nisoo-expr-sheet-grid" role="list" aria-label="10 表情总表">
          {EXPRESSION_EMOTIONS.map((emotion) => {
            const url = items[emotion];
            const isBusy = busyEmotion === emotion;
            return (
              <div
                key={emotion}
                role="listitem"
                className={`nisoo-expr-cell${previewEmotion === emotion ? ' is-active' : ''}`}
                onClick={() => url && setPreviewEmotion(emotion)}
              >
                <div className="nisoo-expr-thumb">
                  {url ? (
                    <img src={resolveMediaUrl(url)} alt={`${personaName || personaId} ${EXPRESSION_EMOTION_LABELS[emotion]}`} />
                  ) : (
                    <div
                      style={{
                        width: '100%',
                        height: '100%',
                        display: 'grid',
                        placeItems: 'center',
                        fontSize: 12,
                        color: 'var(--muted)',
                      }}
                    >
                      待生成
                    </div>
                  )}
                </div>
                <div className="nisoo-expr-cell-foot">
                  <strong>{EXPRESSION_EMOTION_LABELS[emotion]}</strong>
                  <span style={{ display: 'inline-flex', gap: 4 }}>
                    <button
                      type="button"
                      className="nisoo-sb-micro-btn"
                      disabled={Boolean(busyEmotion) || batchBusy}
                      onClick={(ev) => {
                        ev.stopPropagation();
                        void handleGenerateOne(emotion);
                      }}
                      title={`AI 生成/重绘「${EXPRESSION_EMOTION_LABELS[emotion]}」`}
                      aria-label={`生成 ${EXPRESSION_EMOTION_LABELS[emotion]} 表情`}
                    >
                      {isBusy ? <LoaderCircle size={11} className="nisoo-spin" /> : <RefreshCw size={11} />}
                    </button>
                    {url ? (
                      <button
                        type="button"
                        className="nisoo-sb-micro-btn"
                        disabled={Boolean(busyEmotion) || batchBusy}
                        onClick={(ev) => {
                          ev.stopPropagation();
                          void handleDeleteOne(emotion);
                        }}
                        title={`移除「${EXPRESSION_EMOTION_LABELS[emotion]}」`}
                        aria-label={`移除 ${EXPRESSION_EMOTION_LABELS[emotion]} 表情`}
                      >
                        <Trash2 size={11} />
                      </button>
                    ) : null}
                  </span>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
});
