import { useToast } from '@ai-design-system/react';
import {
  ArrowLeft,
  ArrowRight,
  Check,
  Copy,
  Download,
  Palette,
  Phone,
  User,
  UserCheck,
  X,
} from 'lucide-react';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import {
  AVATAR_STATE_SLOTS,
  applyAvatarMedia,
  isVideoMediaURL,
} from '../stage/avatarPackApi';
import { useStageVisibilityPaused } from '../stage/ChibiStateStageMedia';
import type { PersonaVisualCardData } from './usePersonaVisualCard';

type ShareMediaItem = {
  url: string;
  isVideo: boolean;
  label: string;
};

export const AvatarShareModal = memo(function AvatarShareModal({
  open,
  onOpenChange,
  personaId,
  personaName,
  personaDescription,
  activeStyleName,
  voiceName,
  visualCard,
  focusMediaUrl,
  onStartCall,
  onOpenWardrobe,
  onAvatarApplied,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  personaId: string;
  personaName: string;
  personaDescription?: string;
  activeStyleName?: string;
  voiceName?: string;
  visualCard: PersonaVisualCardData;
  focusMediaUrl?: string;
  onStartCall?: () => void;
  onOpenWardrobe?: () => void;
  onAvatarApplied?: () => void;
}) {
  const toast = useToast();
  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const onOpenChangeRef = useRef(onOpenChange);
  onOpenChangeRef.current = onOpenChange;
  const [activeIndex, setActiveIndex] = useState(0);
  const [applying, setApplying] = useState(false);
  const [videoFailed, setVideoFailed] = useState(false);
  const videoPaused = useStageVisibilityPaused(stageRef, !open, open);

  const mediaItems = useMemo<ShareMediaItem[]>(() => {
    const collected: ShareMediaItem[] = [];
    const seen = new Set<string>();
    const pushItem = (url: string | undefined, isVideo: boolean, label: string) => {
      const clean = (url || '').trim();
      if (!clean || seen.has(clean)) return;
      seen.add(clean);
      collected.push({ url: clean, isVideo, label });
    };

    const states = visualCard.pack?.states || {};
    for (const slotDef of AVATAR_STATE_SLOTS) {
      const url = states[slotDef.slot];
      if (url) {
        pushItem(url, isVideoMediaURL(url), slotDef.label);
      }
    }
    for (const [slot, url] of Object.entries(states)) {
      if (slot === 'startup' || slot === 'wallpaper' || !url) continue;
      pushItem(url, isVideoMediaURL(url), slot === 'idle' ? '当前待机形象' : slot);
    }

    for (const ref of visualCard.videoReferences) {
      if (ref.contentUrl) {
        pushItem(ref.contentUrl, true, ref.label || ref.originalName || '动态视频');
      }
    }

    for (const ref of visualCard.galleryImages) {
      if (ref.contentUrl) {
        pushItem(
          ref.contentUrl,
          isVideoMediaURL(ref.contentUrl),
          ref.label || ref.originalName || '形象参考图',
        );
      }
    }

    if (visualCard.primaryImageUrl) {
      pushItem(
        visualCard.primaryImageUrl,
        isVideoMediaURL(visualCard.primaryImageUrl),
        '当前陪伴形象',
      );
    }

    const focus = (focusMediaUrl || '').trim();
    if (focus) {
      const existingIdx = collected.findIndex((item) => item.url === focus);
      if (existingIdx >= 0) {
        const [picked] = collected.splice(existingIdx, 1);
        collected.unshift(picked);
      } else {
        collected.unshift({
          url: focus,
          isVideo: isVideoMediaURL(focus),
          label: '新换造型',
        });
      }
    }

    return collected;
  }, [
    focusMediaUrl,
    visualCard.galleryImages,
    visualCard.pack?.states,
    visualCard.primaryImageUrl,
    visualCard.videoReferences,
  ]);

  useEffect(() => {
    if (open) {
      setActiveIndex(0);
      setVideoFailed(false);
    }
  }, [focusMediaUrl, open, personaId]);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      if (!dialog.open) dialog.showModal();
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open]);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    const onClose = () => onOpenChangeRef.current(false);
    dialog.addEventListener('close', onClose);
    let outsideDown = false;
    const isOutside = (ev: PointerEvent) => {
      const box = dialog.firstElementChild;
      if (!box) return false;
      const r = box.getBoundingClientRect();
      return ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom;
    };
    const onDown = (ev: PointerEvent) => {
      outsideDown = isOutside(ev);
    };
    const onUp = (ev: PointerEvent) => {
      if (outsideDown && isOutside(ev) && dialog.open) dialog.close();
      outsideDown = false;
    };
    dialog.addEventListener('pointerdown', onDown);
    dialog.addEventListener('pointerup', onUp);
    return () => {
      dialog.removeEventListener('close', onClose);
      dialog.removeEventListener('pointerdown', onDown);
      dialog.removeEventListener('pointerup', onUp);
    };
  }, []);

  const safeIndex = mediaItems.length > 0 ? Math.min(activeIndex, mediaItems.length - 1) : 0;
  const currentItem = mediaItems[safeIndex];

  useEffect(() => {
    setVideoFailed(false);
  }, [currentItem?.url]);

  useEffect(() => {
    const video = videoRef.current;
    if (!video) return;
    if (videoPaused) {
      video.pause();
    } else {
      void video.play().catch(() => {});
    }
  }, [videoPaused, currentItem?.url]);

  const handleStep = (delta: number) => {
    if (mediaItems.length <= 1) return;
    setActiveIndex((cur) => (cur + delta + mediaItems.length) % mediaItems.length);
  };

  const handleCopyCard = async () => {
    const desc = personaDescription ? `\n简介：${personaDescription}` : '';
    const voice = voiceName ? `\n语音音色：${voiceName}` : '';
    const styleLine = activeStyleName ? `\n说话风格：${activeStyleName}` : '';
    const lookLine = currentItem?.label ? `\n当前造型：${currentItem.label}` : '';
    const cardText = `Nisoo 形象名片 · ${personaName}${lookLine}${desc}${voice}${styleLine}`;
    if (navigator.clipboard?.writeText) {
      try {
        await navigator.clipboard.writeText(cardText);
        toast.notify({
          tone: 'success',
          title: '已复制虚拟形象名片',
          description: `「${personaName}」的形象名片已复制到剪贴板。`,
        });
        return;
      } catch {
        // fall through
      }
    }
    toast.notify({
      tone: 'info',
      title: '角色名片已生成',
      description: `当前角色：${personaName}（可在工坊导出完整皮肤包）`,
    });
  };

  const handleSaveMedia = () => {
    if (!currentItem?.url) {
      toast.notify({ tone: 'warning', title: '暂无可保存的形象媒体' });
      return;
    }
    const cleanUrl = currentItem.url.split('?')[0];
    const extMatch = cleanUrl.match(/\.(png|jpg|jpeg|webp|gif|mp4|webm)$/i);
    const ext = extMatch ? extMatch[1].toLowerCase() : currentItem.isVideo ? 'mp4' : 'png';
    const safeName = (personaName || personaId || 'companion').replace(/[\\/:*?"<>|]/g, '_');
    const a = document.createElement('a');
    a.href = currentItem.url;
    a.download = `${safeName}-${safeIndex + 1}.${ext}`;
    a.rel = 'noopener';
    document.body.appendChild(a);
    a.click();
    a.remove();
    toast.notify({
      tone: 'success',
      title: currentItem.isVideo ? '已触发造型视频下载' : '已触发造型图片保存',
    });
  };

  const handleSetIdleAvatar = async () => {
    if (!currentItem?.url || applying) return;
    if (visualCard.pack?.states?.idle === currentItem.url) {
      toast.notify({
        tone: 'info',
        title: '已是当前日常陪伴形象',
        description: `「${currentItem.label}」目前正在作为默认待机形象使用。`,
      });
      return;
    }
    setApplying(true);
    try {
      await applyAvatarMedia({
        personaId,
        mediaUrl: currentItem.url,
        slot: 'idle',
        label: currentItem.label,
      });
      onAvatarApplied?.();
      toast.notify({
        tone: 'success',
        title: '已设为当前头像',
        description: `「${personaName}」已换上新造型并同步到右侧形象卡。`,
      });
    } catch (err) {
      toast.notify({
        tone: 'danger',
        title: '设为当前头像失败',
        description: err instanceof Error ? err.message : '请稍后重试或到形象工坊上传',
      });
    } finally {
      setApplying(false);
    }
  };

  const isAlreadyIdle = Boolean(currentItem?.url && visualCard.pack?.states?.idle === currentItem.url);

  return (
    <dialog
      ref={dialogRef}
      className="nisoo-share-dialog"
      aria-label="分享我的虚拟形象"
      onKeyDown={(e) => {
        if (e.key === 'ArrowLeft') {
          e.preventDefault();
          handleStep(-1);
        } else if (e.key === 'ArrowRight') {
          e.preventDefault();
          handleStep(1);
        }
      }}
    >
      {open ? (
      <div className="nisoo-share-card">
        <header className="nisoo-share-head">
          <h2>分享我的虚拟形象</h2>
          <button
            type="button"
            className="nisoo-icon-circle-sm"
            onClick={() => onOpenChange(false)}
            aria-label="关闭分享弹窗"
            autoFocus
          >
            <X size={16} />
          </button>
        </header>

        <div className="nisoo-share-stage-wrap">
          <div ref={stageRef} className="nisoo-share-stage">
            {currentItem ? (
              currentItem.isVideo && !videoFailed ? (
                <video
                  ref={videoRef}
                  key={currentItem.url}
                  src={currentItem.url}
                  className="nisoo-share-media"
                  autoPlay={!videoPaused}
                  loop
                  muted
                  playsInline
                  onError={() => setVideoFailed(true)}
                />
              ) : (
                <img
                  key={currentItem.url}
                  src={currentItem.url}
                  alt={`${personaName} - ${currentItem.label}`}
                  className="nisoo-share-media"
                  draggable={false}
                />
              )
            ) : (
              <div className="nisoo-share-empty">
                <User size={24} />
                <span>{(personaName || '伙').slice(0, 1)}</span>
                <small>暂无可展示的形象照片</small>
              </div>
            )}

            {currentItem?.label ? (
              <span className="nisoo-share-badge">{currentItem.label}</span>
            ) : null}

            {mediaItems.length > 1 ? (
              <>
                <button
                  type="button"
                  className="nisoo-share-nav-btn is-prev"
                  onClick={() => handleStep(-1)}
                  aria-label="上一个造型"
                  title="上一个造型"
                >
                  <ArrowLeft size={16} />
                </button>
                <button
                  type="button"
                  className="nisoo-share-nav-btn is-next"
                  onClick={() => handleStep(1)}
                  aria-label="下一个造型"
                  title="下一个造型"
                >
                  <ArrowRight size={16} />
                </button>
              </>
            ) : null}
          </div>

          {mediaItems.length > 1 ? (
            <div className="nisoo-share-dots" role="tablist" aria-label="选择造型预览">
              {mediaItems.map((item, idx) => (
                <button
                  key={`${item.url}-${idx}`}
                  type="button"
                  role="tab"
                  aria-selected={idx === safeIndex}
                  aria-label={`切换到 ${item.label}`}
                  className={`nisoo-share-dot${idx === safeIndex ? ' is-active' : ''}`}
                  onClick={() => setActiveIndex(idx)}
                />
              ))}
            </div>
          ) : null}
        </div>

        <p className="nisoo-share-hint">
          保存或分享当前造型，也可以随时设为日常陪伴形象
        </p>

        <div className="nisoo-share-actions" role="group" aria-label="虚拟形象快捷操作">
          <button
            type="button"
            className="nisoo-share-action-item"
            onClick={() => void handleCopyCard()}
          >
            <span className="nisoo-share-action-circle">
              <Copy size={17} strokeWidth={1.9} />
            </span>
            <span>复制名片</span>
          </button>

          <button
            type="button"
            className="nisoo-share-action-item"
            disabled={!currentItem?.url}
            onClick={handleSaveMedia}
          >
            <span className="nisoo-share-action-circle">
              <Download size={17} strokeWidth={1.9} />
            </span>
            <span>保存图片</span>
          </button>

          <button
            type="button"
            className={`nisoo-share-action-item${isAlreadyIdle ? ' is-active' : ''}`}
            disabled={!currentItem?.url || applying}
            onClick={() => void handleSetIdleAvatar()}
          >
            <span className="nisoo-share-action-circle">
              {isAlreadyIdle ? <Check size={17} strokeWidth={2.2} /> : <UserCheck size={17} strokeWidth={1.9} />}
            </span>
            <span>{applying ? '设置中…' : isAlreadyIdle ? '当前头像' : '设为当前头像'}</span>
          </button>

          <button
            type="button"
            className="nisoo-share-action-item"
            onClick={() => {
              onOpenChange(false);
              onStartCall?.();
            }}
          >
            <span className="nisoo-share-action-circle">
              <Phone size={17} strokeWidth={1.9} />
            </span>
            <span>语音通话</span>
          </button>

          <button
            type="button"
            className="nisoo-share-action-item"
            onClick={() => {
              onOpenChange(false);
              onOpenWardrobe?.();
            }}
          >
            <span className="nisoo-share-action-circle">
              <Palette size={17} strokeWidth={1.9} />
            </span>
            <span>形象工坊</span>
          </button>
        </div>
      </div>
      ) : null}
    </dialog>
  );
});
