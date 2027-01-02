import { UiDrawer, UiTabs, type DrawerPager } from '@ai-design-system/react';
import { Download, Maximize2, Minimize2, RotateCw } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ArtifactPreviewItem } from './chat/types';
import { Button } from './ui';

function buildSandboxedDocument(item: ArtifactPreviewItem): string {
  const raw = (item.code || '').trim();
  if (item.language === 'svg' || (/^<svg[\s>]/i.test(raw) && !/<html/i.test(raw))) {
    return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<style>
  html, body { margin: 0; width: 100%; height: 100%; display: grid; place-items: center; background: #0f172a; color: #f8fafc; overflow: auto; }
  svg { max-width: 96%; max-height: 96%; }
</style>
</head>
<body>${raw}</body>
</html>`;
  }
  if (/<!doctype|<html/i.test(raw)) {
    return raw;
  }
  return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<style>
  body { margin: 0; padding: 16px; font-family: system-ui, -apple-system, sans-serif; color: #0f172a; background: #ffffff; }
</style>
</head>
<body>${raw}</body>
</html>`;
}

export function ArtifactStageDrawer({
  item,
  open = true,
  onClose,
  pager,
  onPrev,
  onNext,
}: {
  item: ArtifactPreviewItem;
  open?: boolean;
  onClose: () => void;
  pager?: DrawerPager;
  onPrev?: () => void;
  onNext?: () => void;
}) {
  const [viewMode, setViewMode] = useState<'preview' | 'code'>('preview');
  const [wideMode, setWideMode] = useState(false);
  const [reloadSeed, setReloadSeed] = useState(0);
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const renderedRef = useRef(false);

  const srcDoc = useMemo(() => buildSandboxedDocument(item), [item]);
  const frameKey = `${item.language}:${item.code.length}:${reloadSeed}`;

  const postToSandbox = useCallback(() => {
    const win = iframeRef.current?.contentWindow;
    if (!win || renderedRef.current) return;
    renderedRef.current = true;
    win.postMessage({ type: 'nisoo-artifact-render', html: srcDoc }, '*');
  }, [srcDoc]);

  useEffect(() => {
    renderedRef.current = false;
  }, [frameKey, viewMode]);

  useEffect(() => {
    const onMessage = (ev: MessageEvent) => {
      if (ev.source === iframeRef.current?.contentWindow && ev.data?.type === 'nisoo-sandbox-ready') {
        postToSandbox();
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, [postToSandbox]);

  const handleDownload = () => {
    const ext = item.language === 'svg' ? 'svg' : 'html';
    const mime = item.language === 'svg' ? 'image/svg+xml;charset=utf-8' : 'text/html;charset=utf-8';
    const blob = new Blob([item.language === 'svg' ? item.code : srcDoc], { type: mime });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `nisoo-artifact-${Date.now()}.${ext}`;
    a.click();
    URL.revokeObjectURL(url);
  };

  return (
    <UiDrawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      side="right"
      title={item.title || '交互式沙箱画布'}
      description={`隔离沙箱运行 (${item.language.toUpperCase()} · allow-scripts · 无同源权限)`}
      pager={pager}
      onPrev={onPrev}
      onNext={onNext}
      className={`artifact-stage-drawer${wideMode ? ' is-wide' : ''}`}
    >
      <div className="artifact-stage-toolbar">
        <UiTabs
          variant="segment"
          size="sm"
          hidePanels
          label="画布视图模式"
          value={viewMode}
          onValueChange={(next) => setViewMode(next as 'preview' | 'code')}
          items={[
            { value: 'preview', label: '预览' },
            { value: 'code', label: '源码' },
          ]}
        />
        <div className="artifact-stage-actions">
          <Button
            type="button"
            variant="ghost"
            icon={<RotateCw size={13} />}
            onClick={() => setReloadSeed((v) => v + 1)}
            title="重置运行画布"
            aria-label="刷新画布"
          />
          <Button
            type="button"
            variant="ghost"
            icon={wideMode ? <Minimize2 size={13} /> : <Maximize2 size={13} />}
            onClick={() => setWideMode((v) => !v)}
            title={wideMode ? '恢复常规宽度' : '加宽画布'}
            aria-label="切换画布宽度"
          />
          <Button
            type="button"
            variant="ghost"
            icon={<Download size={13} />}
            onClick={handleDownload}
            title="下载离线单文件"
            aria-label="下载画布源码"
          />
        </div>
      </div>

      <div className="artifact-stage-body">
        {viewMode === 'preview' ? (
          <iframe
            ref={iframeRef}
            key={frameKey}
            title={item.title || 'Nisoo 交互画布'}
            className="artifact-stage-iframe"
            sandbox="allow-scripts"
            referrerPolicy="no-referrer"
            src="/artifact-sandbox"
            onLoad={postToSandbox}
          />
        ) : (
          <pre className="artifact-stage-code"><code>{item.code}</code></pre>
        )}
      </div>
    </UiDrawer>
  );
}
