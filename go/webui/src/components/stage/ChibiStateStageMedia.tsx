import { useEffect, useRef, useState, type CSSProperties, type RefObject } from 'react';
import { isVideoMediaURL } from './avatarPackApi';

function readGlobalPageHidden(): boolean {
  if (typeof document === 'undefined') return false;
  if (document.hidden) return true;
  const root = document.documentElement;
  return (
    root.getAttribute('data-page-hidden') === 'true' ||
    root.classList.contains('erdai-tray-hidden')
  );
}

/**
 * 统一监听页面后台（document.hidden）、@perf-webui 的 html[data-page-hidden="true"]、
 * 桌面端托盘隐藏事件及元素自身视口可见性，用于自动 pause() 视频/定时器/WebGL 循环。
 */
export function useStageVisibilityPaused(
  targetRef: RefObject<HTMLElement | null>,
  externalPaused = false,
): boolean {
  const [globalHidden, setGlobalHidden] = useState<boolean>(() => readGlobalPageHidden());
  const [trayHidden, setTrayHidden] = useState(false);
  const [inViewport, setInViewport] = useState(true);

  useEffect(() => {
    if (typeof window === 'undefined' || typeof document === 'undefined') return;

    const syncGlobal = () => {
      setGlobalHidden(readGlobalPageHidden());
    };
    const onPageHide = () => setGlobalHidden(true);
    const onPageShow = () => syncGlobal();
    const onDesktopVisibility = (ev: Event) => {
      const detail = (ev as CustomEvent<{ hidden?: boolean; visible?: boolean }>).detail;
      if (detail && typeof detail.hidden === 'boolean') {
        setTrayHidden(detail.hidden);
      } else if (detail && typeof detail.visible === 'boolean') {
        setTrayHidden(!detail.visible);
      } else {
        syncGlobal();
      }
    };

    document.addEventListener('visibilitychange', syncGlobal);
    window.addEventListener('pagehide', onPageHide);
    window.addEventListener('pageshow', onPageShow);
    window.addEventListener('erdai:desktop-visibility', onDesktopVisibility);
    window.addEventListener('erdai:window-visibility', onDesktopVisibility);

    const observer =
      typeof MutationObserver !== 'undefined'
        ? new MutationObserver(syncGlobal)
        : null;
    observer?.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['data-page-hidden', 'class'],
    });

    return () => {
      document.removeEventListener('visibilitychange', syncGlobal);
      window.removeEventListener('pagehide', onPageHide);
      window.removeEventListener('pageshow', onPageShow);
      window.removeEventListener('erdai:desktop-visibility', onDesktopVisibility);
      window.removeEventListener('erdai:window-visibility', onDesktopVisibility);
      observer?.disconnect();
    };
  }, []);

  useEffect(() => {
    const el = targetRef.current;
    if (!el || typeof IntersectionObserver === 'undefined') return;
    const io = new IntersectionObserver(
      (entries) => {
        const entry = entries[0];
        if (entry) {
          setInViewport(entry.isIntersecting);
        }
      },
      { threshold: 0.01 },
    );
    io.observe(el);
    return () => io.disconnect();
  }, [targetRef]);

  return externalPaused || globalHidden || trayHidden || !inViewport;
}

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && Boolean(window.matchMedia?.('(prefers-reduced-motion: reduce)').matches);
}

function MediaElementSlot({
  url,
  forceVideo = false,
  visible,
  paused,
  className,
  alt,
  transitionMs,
  isExiting,
  onReady,
  onError,
}: {
  url: string;
  forceVideo?: boolean;
  visible: boolean;
  paused: boolean;
  className: string;
  alt: string;
  transitionMs: number;
  isExiting?: boolean;
  onReady?: () => void;
  onError?: () => void;
}) {
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const isVideo = Boolean(forceVideo) || isVideoMediaURL(url);

  useEffect(() => {
    const el = videoRef.current;
    if (!el || !isVideo) return;
    if (paused) {
      if (!el.paused) {
        el.pause();
      }
      return;
    }
    if (el.paused) {
      void el.play().catch(() => {});
    }
  }, [paused, isVideo, url]);

  const style: CSSProperties = {
    opacity: visible ? 1 : 0,
    transform: visible ? 'scale(1)' : isExiting ? 'scale(0.99)' : 'scale(1.018)',
    transition:
      transitionMs > 0
        ? `opacity ${transitionMs}ms cubic-bezier(0.22, 1, 0.36, 1), transform ${transitionMs + 20}ms cubic-bezier(0.22, 1, 0.36, 1)`
        : 'none',
    willChange: visible && !isExiting ? 'auto' : 'opacity, transform',
    pointerEvents: 'none',
  };

  if (isVideo) {
    return (
      <video
        ref={videoRef}
        src={url}
        className={className}
        style={style}
        autoPlay={!paused}
        loop
        muted
        playsInline
        preload="auto"
        onLoadedData={onReady}
        onCanPlay={onReady}
        onError={onError}
      />
    );
  }

  return (
    <img
      src={url}
      alt={alt}
      className={className}
      style={style}
      draggable={false}
      decoding="async"
      onLoad={onReady}
      onError={onError}
    />
  );
}

/**
 * Q 版 / 多态角色动画双缓冲渲染器：
 * - 状态切换时保留退出层，待新状态首帧解码就绪后再交叉淡入淡出（无黑屏闪烁）；
 * - 切后台 / 不可见 / 托盘隐藏时自动 pause()，恢复可见时无缝续播；
 * - 任一媒体报错时透传 onMediaError 供上层沿回退链切换或回退静态/矢量伴侣。
 */
export function ChibiStateStageMedia({
  url,
  forceVideo = false,
  paused,
  mediaClassName = 'erdai-state-media',
  alt = '伴侣动态形象',
  onMediaError,
}: {
  url: string;
  forceVideo?: boolean;
  paused: boolean;
  mediaClassName?: string;
  alt?: string;
  onMediaError?: (failedUrl: string) => void;
}) {
  const [activeMedia, setActiveMedia] = useState<{ url: string; forceVideo: boolean }>(() => ({
    url,
    forceVideo: Boolean(forceVideo),
  }));
  const [exitingMedia, setExitingMedia] = useState<{ url: string; forceVideo: boolean } | null>(null);
  const [incomingReady, setIncomingReady] = useState(true);

  const reducedMotion = prefersReducedMotion();
  const transitionMs = reducedMotion ? 0 : 240;

  useEffect(() => {
    const nextForceVideo = Boolean(forceVideo);
    if (!url) {
      setActiveMedia({ url: '', forceVideo: false });
      setExitingMedia(null);
      setIncomingReady(true);
      return;
    }
    if (url === activeMedia.url && nextForceVideo === activeMedia.forceVideo) return;

    if (activeMedia.url) {
      setExitingMedia(activeMedia);
      setIncomingReady(false);
    } else {
      setIncomingReady(true);
    }
    setActiveMedia({ url, forceVideo: nextForceVideo });
  }, [url, forceVideo, activeMedia]);

  // 兜底定时器：若新视频在 360ms 内未回调 loadeddata，仍执行平滑显隐防止卡死在旧帧
  useEffect(() => {
    if (incomingReady || !activeMedia.url) return;
    const timer = window.setTimeout(() => {
      setIncomingReady(true);
    }, 360);
    return () => window.clearTimeout(timer);
  }, [incomingReady, activeMedia.url]);

  // 退出层在交叉淡出结束后卸载释放解码器资源
  useEffect(() => {
    if (!exitingMedia?.url || !incomingReady) return;
    const timer = window.setTimeout(() => {
      setExitingMedia(null);
    }, transitionMs + 40);
    return () => window.clearTimeout(timer);
  }, [exitingMedia, incomingReady, transitionMs]);

  return (
    <div className="erdai-state-media-stack">
      {exitingMedia?.url && exitingMedia.url !== activeMedia.url ? (
        <MediaElementSlot
          key={`exit:${exitingMedia.url}`}
          url={exitingMedia.url}
          forceVideo={exitingMedia.forceVideo}
          visible={!incomingReady}
          paused={paused || reducedMotion || incomingReady}
          className={`${mediaClassName}${!incomingReady ? ' is-visible' : ''}`}
          alt={alt}
          transitionMs={transitionMs}
          isExiting
        />
      ) : null}

      {activeMedia.url ? (
        <MediaElementSlot
          key={`active:${activeMedia.url}`}
          url={activeMedia.url}
          forceVideo={activeMedia.forceVideo}
          visible={incomingReady}
          paused={paused || reducedMotion}
          className={`${mediaClassName}${incomingReady ? ' is-visible' : ''}`}
          alt={alt}
          transitionMs={transitionMs}
          onReady={() => setIncomingReady(true)}
          onError={() => {
            setIncomingReady(true);
            onMediaError?.(activeMedia.url);
          }}
        />
      ) : null}
    </div>
  );
}
