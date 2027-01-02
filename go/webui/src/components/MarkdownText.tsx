import { Check, Code2, Copy, Eye, Maximize2, Play } from 'lucide-react';
import { Fragment, memo, useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import type { ArtifactPreviewItem } from './chat/types';

const INLINE_PATTERN_SRC = '(`[^`\\n]+`|\\*\\*[^*\\n]+\\*\\*|\\[[^\\]\\n]+\\]\\(https?:\\/\\/[^\\s)]+\\)|https?:\\/\\/[^\\s<>()]+)';
const LINK_RE = /^\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)$/;
const FENCE_SPLIT_RE = /(```[a-zA-Z0-9_-]*\n[\s\S]*?```)/g;
const UL_RE = /^\s*[-*•]\s+(.*)$/;
const OL_RE = /^\s*(\d+)[.)]\s+(.*)$/;
const QUOTE_RE = /^\s*>\s?(.*)$/;
const HEADING_RE = /^\s*#{1,4}\s+(.*)$/;
const SVG_START_RE = /^\s*<svg[\s>]/i;

function isInlineInteractiveWidgetLang(lang: string): boolean {
  const n = lang.trim().toLowerCase();
  return n === 'nisoo-widget' || n === 'ui-widget' || n === 'html-widget' || n === 'widget';
}

function getInlineWidgetThemeVars(isDark: boolean): Record<string, string> {
  return isDark
    ? {
        '--w-bg': '#14171d',
        '--w-surface': '#1c2028',
        '--w-border': 'rgba(255,255,255,0.1)',
        '--w-text': '#f1f5f9',
        '--w-muted': '#94a3b8',
        '--w-accent': '#2563eb',
      }
    : {
        '--w-bg': '#ffffff',
        '--w-surface': '#f8f9fb',
        '--w-border': 'rgba(15,23,42,0.09)',
        '--w-text': '#0f172a',
        '--w-muted': '#64748b',
        '--w-accent': '#2563eb',
      };
}

const InlineInteractiveWidget = memo(function InlineInteractiveWidget({
  code,
  onPreviewArtifact,
}: {
  code: string;
  onPreviewArtifact?: (item: ArtifactPreviewItem) => void;
}) {
  const widgetId = useId();
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const [height, setHeight] = useState(140);
  const [showSource, setShowSource] = useState(false);
  const isDark =
    typeof document !== 'undefined' &&
    (document.documentElement.dataset.theme === 'dark' ||
      document.documentElement.classList.contains('dark') ||
      document.documentElement.getAttribute('data-ui-mode') === 'dark');

  const themeVars = useMemo(() => getInlineWidgetThemeVars(isDark), [isDark]);

  const postWidgetRender = () => {
    const win = iframeRef.current?.contentWindow;
    if (!win) return;
    win.postMessage(
      {
        type: 'nisoo-widget-render',
        id: widgetId,
        html: code,
        themeVars,
      },
      '*',
    );
  };

  useEffect(() => {
    const onMessage = (ev: MessageEvent) => {
      if (
        ev.source === iframeRef.current?.contentWindow &&
        ev.data?.type === 'nisoo-widget-resize' &&
        ev.data?.id === widgetId &&
        typeof ev.data?.height === 'number'
      ) {
        setHeight(ev.data.height);
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, [widgetId]);

  useEffect(() => {
    if (!showSource) {
      postWidgetRender();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [code, isDark, showSource]);

  return (
    <div className="nisoo-inline-widget-card" aria-label="实时交互组件">
      <div className="nisoo-inline-widget-bar">
        <span className="nisoo-inline-widget-badge">交互组件 · 沙箱运行</span>
        <div className="nisoo-inline-widget-ops">
          <button
            type="button"
            className="nisoo-inline-widget-btn"
            onClick={() => setShowSource((v) => !v)}
          >
            {showSource ? <Eye size={11} /> : <Code2 size={11} />}
            <span>{showSource ? '实时视图' : '源码'}</span>
          </button>
          {onPreviewArtifact ? (
            <button
              type="button"
              className="nisoo-inline-widget-btn"
              onClick={() =>
                onPreviewArtifact({
                  title: '交互式组件画布',
                  language: 'html',
                  code,
                })
              }
              title="在右侧画布展开"
            >
              <Maximize2 size={11} />
              <span>展开</span>
            </button>
          ) : null}
        </div>
      </div>
      {showSource ? (
        <pre className="nisoo-inline-widget-source"><code>{code}</code></pre>
      ) : (
        <iframe
          ref={iframeRef}
          title="实时交互组件"
          sandbox="allow-scripts"
          referrerPolicy="no-referrer"
          src="/widget-sandbox"
          onLoad={postWidgetRender}
          className="nisoo-inline-widget-frame"
          style={{ height: `${height}px` }}
        />
      )}
    </div>
  );
});

function detectArtifactLanguage(lang: string, code: string): ArtifactPreviewItem['language'] | null {
  const normalized = lang.trim().toLowerCase();
  if (normalized === 'html' || normalized === 'htm') return 'html';
  if (normalized === 'svg') return 'svg';
  if (normalized === 'mcp-app') return 'mcp-app';
  if ((normalized === 'xml' || normalized === '') && SVG_START_RE.test(code)) return 'svg';
  return null;
}

async function copyTextSafe(value: string): Promise<boolean> {
  if (!value) return false;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value);
      return true;
    }
  } catch {
    // Fallback for HTTP/LAN origins where Clipboard API is restricted.
  }
  try {
    const area = document.createElement('textarea');
    area.value = value;
    area.setAttribute('readonly', 'true');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    area.style.pointerEvents = 'none';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    area.remove();
    return ok;
  } catch {
    return false;
  }
}

function renderInline(text: string): ReactNode[] {
  const tokens: ReactNode[] = [];
  const pattern = new RegExp(INLINE_PATTERN_SRC, 'g');
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  let keyIdx = 0;

  while ((match = pattern.exec(text)) !== null) {
    if (match.index > lastIndex) {
      tokens.push(<Fragment key={`t-${keyIdx++}`}>{text.slice(lastIndex, match.index)}</Fragment>);
    }
    const token = match[0];
    if (token.startsWith('`') && token.endsWith('`')) {
      tokens.push(<code className="md-inline-code" key={`c-${keyIdx++}`}>{token.slice(1, -1)}</code>);
    } else if (token.startsWith('**') && token.endsWith('**')) {
      const inner = token.slice(2, -2);
      tokens.push(<strong key={`b-${keyIdx++}`}>{inner.includes('`') ? renderInline(inner) : inner}</strong>);
    } else if (token.startsWith('[')) {
      const linkMatch = LINK_RE.exec(token);
      if (linkMatch) {
        tokens.push(
          <a key={`a-${keyIdx++}`} href={linkMatch[2]} target="_blank" rel="noopener noreferrer">
            {linkMatch[1]}
          </a>,
        );
      } else {
        tokens.push(<Fragment key={`t-${keyIdx++}`}>{token}</Fragment>);
      }
    } else {
      tokens.push(
        <a key={`a-${keyIdx++}`} href={token} target="_blank" rel="noopener noreferrer">
          {token}
        </a>,
      );
    }
    lastIndex = match.index + token.length;
  }
  if (lastIndex < text.length) {
    tokens.push(<Fragment key={`t-${keyIdx++}`}>{text.slice(lastIndex)}</Fragment>);
  }
  return tokens;
}

const CodeBlock = memo(function CodeBlock({
  lang,
  code,
  onPreviewArtifact,
}: {
  lang: string;
  code: string;
  onPreviewArtifact?: (item: ArtifactPreviewItem) => void;
}) {
  const [copied, setCopied] = useState(false);
  const copyTimerRef = useRef<number | null>(null);
  const artifactLang = detectArtifactLanguage(lang, code);

  useEffect(() => () => {
    if (copyTimerRef.current !== null) {
      window.clearTimeout(copyTimerRef.current);
      copyTimerRef.current = null;
    }
  }, []);

  if (isInlineInteractiveWidgetLang(lang)) {
    return <InlineInteractiveWidget code={code} onPreviewArtifact={onPreviewArtifact} />;
  }

  return (
    <div className="md-code-block">
      <div className="md-code-head">
        <span>{lang || 'text'}</span>
        <div className="md-code-actions">
          {artifactLang && onPreviewArtifact ? (
            <button
              type="button"
              className="md-preview-btn"
              aria-label="在沙箱画布预览"
              onClick={() =>
                onPreviewArtifact({
                  title: artifactLang === 'svg' ? 'SVG 矢量画布' : '交互式 HTML 沙箱画布',
                  language: artifactLang,
                  code,
                })
              }
            >
              <Play size={11} /> 画布运行
            </button>
          ) : null}
          <button
            type="button"
            onClick={() => {
              void copyTextSafe(code).then((ok) => {
                if (!ok) return;
                setCopied(true);
                if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
                copyTimerRef.current = window.setTimeout(() => {
                  copyTimerRef.current = null;
                  setCopied(false);
                }, 1500);
              });
            }}
          >
            {copied ? <><Check size={12} /> 已复制</> : <><Copy size={12} /> 复制代码</>}
          </button>
        </div>
      </div>
      <pre><code>{code}</code></pre>
    </div>
  );
});

type ParsedSegment =
  | { kind: 'code'; key: string; lang: string; code: string }
  | { kind: 'nodes'; key: string; nodes: ReactNode[] };

function isMarkdownTableDivider(line: string): boolean {
  const trimmed = line.trim();
  if (!trimmed.includes('|') || !trimmed.includes('-')) return false;
  const stripped = trimmed.replace(/^\|/, '').replace(/\|$/, '');
  const cols = stripped.split('|').map((c) => c.trim());
  return cols.length >= 2 && cols.every((c) => /^:?-{2,}:?$/.test(c));
}

function splitMarkdownTableRow(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '');
  return trimmed.split('|').map((c) => c.trim());
}

function parseMarkdownSegments(text: string): ParsedSegment[] {
  const segments = text.split(FENCE_SPLIT_RE);
  return segments.map((segment, segIdx): ParsedSegment => {
    if (segment.startsWith('```') && segment.endsWith('```')) {
      const firstNewline = segment.indexOf('\n');
      const lang = firstNewline > 3 ? segment.slice(3, firstNewline).trim() : '';
      const code = firstNewline > 0 ? segment.slice(firstNewline + 1, -3) : segment.slice(3, -3);
      return { kind: 'code', key: `cb-${segIdx}`, lang, code };
    }
    const lines = segment.split('\n');
    const blocks: ReactNode[] = [];
    let listItems: string[] = [];
    let listOrdered = false;
    let listStart = 1;

    const flushList = (keySuffix: string) => {
      if (!listItems.length) return;
      if (listOrdered) {
        blocks.push(
          <ol className="md-list" start={listStart > 1 ? listStart : undefined} key={`list-${segIdx}-${keySuffix}`}>
            {listItems.map((item, idx) => <li key={idx}>{renderInline(item)}</li>)}
          </ol>,
        );
      } else {
        blocks.push(
          <ul className="md-list" key={`list-${segIdx}-${keySuffix}`}>
            {listItems.map((item, idx) => <li key={idx}>{renderInline(item)}</li>)}
          </ul>,
        );
      }
      listItems = [];
      listStart = 1;
    };

    for (let lineIdx = 0; lineIdx < lines.length; lineIdx++) {
      const line = lines[lineIdx];
      // Detect GFM pipe table: header row + divider row + 1+ body rows
      if (
        line.includes('|') &&
        lineIdx + 1 < lines.length &&
        isMarkdownTableDivider(lines[lineIdx + 1])
      ) {
        flushList(`${lineIdx}-table`);
        const headers = splitMarkdownTableRow(line);
        const rows: string[][] = [];
        let cursor = lineIdx + 2;
        while (cursor < lines.length && lines[cursor].trim().includes('|')) {
          rows.push(splitMarkdownTableRow(lines[cursor]));
          cursor++;
        }
        blocks.push(
          <div className="md-table-wrap" key={`tbl-${segIdx}-${lineIdx}`}>
            <table className="md-table">
              <thead>
                <tr>
                  {headers.map((h, ci) => (
                    <th key={ci}>{renderInline(h)}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {rows.map((row, ri) => (
                  <tr key={ri}>
                    {headers.map((_, ci) => (
                      <td key={ci}>{renderInline(row[ci] || '')}</td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>,
        );
        lineIdx = cursor - 1;
        continue;
      }

      const ulMatch = UL_RE.exec(line);
      const olMatch = OL_RE.exec(line);
      const quoteMatch = QUOTE_RE.exec(line);
      const headingMatch = HEADING_RE.exec(line);
      if (ulMatch) {
        if (listItems.length && listOrdered) flushList(`${lineIdx}-switch`);
        listOrdered = false;
        listItems.push(ulMatch[1]);
      } else if (olMatch) {
        const parsedNum = Number(olMatch[1]);
        if (listItems.length && !listOrdered) flushList(`${lineIdx}-switch`);
        if (listItems.length === 0) {
          listStart = Number.isFinite(parsedNum) && parsedNum > 0 ? parsedNum : 1;
        }
        listOrdered = true;
        listItems.push(olMatch[2]);
      } else {
        flushList(`${lineIdx}`);
        if (line.trim() === '') {
          if (lineIdx > 0 && lineIdx < lines.length - 1) {
            blocks.push(<div className="md-spacer" key={`sp-${segIdx}-${lineIdx}`} />);
          }
        } else if (quoteMatch) {
          blocks.push(<blockquote className="md-quote" key={`q-${segIdx}-${lineIdx}`}>{renderInline(quoteMatch[1])}</blockquote>);
        } else if (headingMatch) {
          blocks.push(<h4 className="md-heading" key={`h-${segIdx}-${lineIdx}`}>{renderInline(headingMatch[1])}</h4>);
        } else {
          blocks.push(<p key={`p-${segIdx}-${lineIdx}`}>{renderInline(line)}</p>);
        }
      }
    }
    flushList('end');
    return { kind: 'nodes', key: `seg-${segIdx}`, nodes: blocks };
  });
}

export const MarkdownText = memo(function MarkdownText({
  text,
  onPreviewArtifact,
}: {
  text: string;
  onPreviewArtifact?: (item: ArtifactPreviewItem) => void;
}) {
  const parsed = useMemo(() => parseMarkdownSegments(text), [text]);
  return (
    <div className="md-body">
      {parsed.map((seg) => (
        seg.kind === 'code'
          ? <CodeBlock key={seg.key} lang={seg.lang} code={seg.code} onPreviewArtifact={onPreviewArtifact} />
          : <Fragment key={seg.key}>{seg.nodes}</Fragment>
      ))}
    </div>
  );
});
