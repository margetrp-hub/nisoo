import { CheckCircle2, FileUp, LoaderCircle, ShieldCheck, Sparkles, TriangleAlert } from 'lucide-react';
import { useMemo, useRef, useState, type ChangeEvent, type DragEvent } from 'react';
import {
  MEMORY_IMPORT_FORMAT_LABELS, detectMemoryImportFormat, importMemory, importMethodLabel,
  memoryImportErrorText, type MemoryImportFormat, type MemoryImportResult,
} from '../lib/onboarding';
import './onboarding.css';

const MAX_IMPORT_BYTES = 20 * 1024 * 1024;
type FormatChoice = 'auto' | MemoryImportFormat;

/* 把她已经认识你的事带进来：文件在本机读取、只发给本地 core 解析，
   不上传到任何第三方。引导里和记忆抽屉共用这一个入口组件。 */
export function MemoryImportPanel({ personaId, personaName, onImported }: {
  personaId?: string;
  personaName?: string;
  onImported?: (result: MemoryImportResult) => void;
}) {
  const name = personaName || '她';
  const [content, setContent] = useState('');
  const [fileName, setFileName] = useState('');
  const [pasteOpen, setPasteOpen] = useState(false);
  const [formatChoice, setFormatChoice] = useState<FormatChoice>('auto');
  const [dragOver, setDragOver] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<MemoryImportResult | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const detected = useMemo(
    () => (content.trim() ? detectMemoryImportFormat(content, fileName) : null),
    [content, fileName],
  );
  const effectiveFormat: MemoryImportFormat =
    formatChoice === 'auto' ? (detected?.format ?? 'text') : formatChoice;

  const loadFile = async (file: File) => {
    setError('');
    setResult(null);
    if (file.size > MAX_IMPORT_BYTES) {
      setError(`这份文件有 ${(file.size / 1024 / 1024).toFixed(1)}MB，超过了单次 20MB 的上限。先拆小一点，或者只带最近的对话。`);
      return;
    }
    try {
      const text = await file.text();
      if (!text.trim()) {
        setError('这份文件是空的，换一份导出文件试试。');
        return;
      }
      setContent(text);
      setFileName(file.name);
      setPasteOpen(false);
    } catch {
      setError('这份文件在本机没读出来，换一份试试。');
    }
  };
  const onFileInput = (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (file) void loadFile(file);
  };
  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragOver(false);
    const file = e.dataTransfer.files?.[0];
    if (file) void loadFile(file);
  };

  const submit = async () => {
    if (!content.trim() || busy) return;
    setBusy(true);
    setError('');
    setResult(null);
    try {
      const r = await importMemory({
        format: effectiveFormat,
        content,
        personaId: personaId || undefined,
      });
      setResult(r);
      onImported?.(r);
    } catch (cause) {
      setError(memoryImportErrorText(cause));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="ob-panel" aria-label="导入记忆">
      <div className="ob-panel-head">
        <strong>把{name}已经认识你的事带进来</strong>
        <p>
          在 ChatGPT / Claude / Gemini 里聊了那么久，不用从零认识。把导出文件给{name}，
          她读完就知道你的喜好和近况，第一句话就不是陌生人。
        </p>
      </div>
      <p className="ob-local-note">
        <ShieldCheck size={15} aria-hidden="true" />
        <span>
          文件只在这台设备上读取、只交给本地 core 解析，不上传到任何第三方；
          解析出的记忆也只存在本地，随时能看、能删、能带走。
        </span>
      </p>

      <input
        ref={fileInputRef}
        type="file"
        accept=".json,.txt,.md,.markdown,application/json,text/plain,text/markdown"
        style={{ display: 'none' }}
        onChange={onFileInput}
        aria-label="选择记忆导出文件"
      />
      <div
        className={`ob-dropzone${dragOver ? ' is-drag' : ''}`}
        role="button"
        tabIndex={0}
        aria-label="选择或拖入记忆导出文件"
        onClick={() => fileInputRef.current?.click()}
        onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); fileInputRef.current?.click(); } }}
        onDragOver={(e) => { e.preventDefault(); setDragOver(true); }}
        onDragLeave={() => setDragOver(false)}
        onDrop={onDrop}
      >
        {busy ? <LoaderCircle size={24} className="ob-spin" /> : <FileUp size={24} />}
        <strong>{fileName || '点击选择或拖入导出文件'}</strong>
        <span>
          {fileName
            ? '已在本机读好，还没发给任何地方。确认格式后点下方带进来。'
            : 'ChatGPT / Claude / Gemini 的导出文件（.json），或任何 .txt / .md 文本'}
        </span>
      </div>

      <div className="ob-row">
        <label className="ob-field">
          这份内容的格式
          <select
            value={formatChoice}
            onChange={(e) => setFormatChoice(e.target.value as FormatChoice)}
            aria-label="记忆导入格式"
          >
            <option value="auto">自动识别（推荐）</option>
            {(Object.keys(MEMORY_IMPORT_FORMAT_LABELS) as MemoryImportFormat[]).map((f) => (
              <option key={f} value={f}>{MEMORY_IMPORT_FORMAT_LABELS[f]}</option>
            ))}
          </select>
        </label>
        <button
          type="button"
          className="ob-ghost-btn"
          aria-expanded={pasteOpen}
          onClick={() => setPasteOpen(!pasteOpen)}
        >
          {pasteOpen ? '收起粘贴框' : '没有文件？粘贴文本'}
        </button>
      </div>

      {pasteOpen ? (
        <label className="ob-field">
          粘贴你想让{name}记住的内容
          <textarea
            value={fileName ? '' : content}
            rows={5}
            placeholder="例如：把和 ChatGPT 的一段对话、或写给自己的备忘粘贴到这里…"
            onChange={(e) => { setContent(e.target.value); setFileName(''); setResult(null); setError(''); }}
          />
        </label>
      ) : null}

      {detected ? (
        <p className="ob-detected" role="status">
          <em>{formatChoice === 'auto' ? `自动识别：${detected.label}` : `手动选择：${MEMORY_IMPORT_FORMAT_LABELS[effectiveFormat]}`}</em>
          <span>
            {formatChoice === 'auto'
              ? `${detected.reason}。认错了可以在上面手选。`
              : `自动识别本来会按「${detected.label}」处理（${detected.reason}）。`}
          </span>
        </p>
      ) : null}

      {error ? (
        <p className="ob-status is-err" role="alert">
          <TriangleAlert size={15} aria-hidden="true" /><span>{error}</span>
        </p>
      ) : null}

      {result ? (
        <div className="ob-result" aria-label="导入结果">
          <p className="ob-status is-ok" role="status">
            <CheckCircle2 size={15} aria-hidden="true" />
            <span>
              带进来了 {result.imported} 条记忆
              {result.skipped ? `，跳过 ${result.skipped} 条（重复或读不懂的）` : ''}
              {result.method ? ` · ${importMethodLabel(result.method)}` : ''}。
              这些都只存在本地，{name}已经认识你了。
            </span>
          </p>
          {result.greeting ? (
            <blockquote className="ob-greeting">
              <small>{name}的第一句话</small>
              {result.greeting}
            </blockquote>
          ) : null}
          {result.memories.length ? (
            <ul className="ob-memory-list" aria-label="她已经认识你的事">
              {result.memories.map((m, i) => (
                <li key={i}>
                  {m.title ? <strong>{m.title}</strong> : null}
                  {m.content}
                </li>
              ))}
            </ul>
          ) : (
            <p className="ob-muted">这次没有提炼出新的记忆条目——内容可能和她已经知道的重复了。</p>
          )}
        </div>
      ) : null}

      <div className="ob-actions">
        <button
          type="button"
          className="ob-primary-btn"
          disabled={busy || !content.trim()}
          onClick={() => void submit()}
        >
          {busy ? <LoaderCircle size={15} className="ob-spin" /> : <Sparkles size={15} />}
          {busy ? '她正在读…' : result ? '再带一份进来' : `让${name}读完认识我`}
        </button>
      </div>
    </div>
  );
}
