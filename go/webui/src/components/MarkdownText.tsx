import { Check, Copy, Play } from 'lucide-react';
import { Fragment, memo, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { ArtifactPreviewItem } from './chat/types';

const INLINE_PATTERN_SRC = '(`[^`\\n]+`|\\*\\*[^*\\n]+\\*\\*|\\[[^\\]\\n]+\\]\\(https?:\\/\\/[^\\s)]+\\)|https?:\\/\\/[^\\s<>()]+)';
const LINK_RE = /^\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)$/;
const FENCE_SPLIT_RE = /(```[a-zA-Z0-9_-]*\n[\s\S]*?```)/g;
const UL_RE = /^\s*[-*•]\s+(.*)$/;
const OL_RE = /^\s*\d+[.)]\s+(.*)$/;
const QUOTE_RE = /^\s*>\s?(.*)$/;
const HEADING_RE = /^\s*#{1,4}\s+(.*)$/;
const SVG_START_RE = /^\s*<svg[\s>]/i;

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
      tokens.push(<strong key={`b-${keyIdx++}`}>{token.slice(2, -2)}</strong>);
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

    const flushList = (keySuffix: string) => {
      if (!listItems.length) return;
      const Tag = listOrdered ? 'ol' : 'ul';
      blocks.push(
        <Tag className="md-list" key={`list-${segIdx}-${keySuffix}`}>
          {listItems.map((item, idx) => <li key={idx}>{renderInline(item)}</li>)}
        </Tag>,
      );
      listItems = [];
    };

    lines.forEach((line, lineIdx) => {
      const ulMatch = UL_RE.exec(line);
      const olMatch = OL_RE.exec(line);
      const quoteMatch = QUOTE_RE.exec(line);
      const headingMatch = HEADING_RE.exec(line);
      if (ulMatch) {
        if (listItems.length && listOrdered) flushList(`${lineIdx}-switch`);
        listOrdered = false;
        listItems.push(ulMatch[1]);
      } else if (olMatch) {
        if (listItems.length && !listOrdered) flushList(`${lineIdx}-switch`);
        listOrdered = true;
        listItems.push(olMatch[1]);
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
    });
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
