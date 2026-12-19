import { AlertTriangle, CheckCircle2, Download, Package, RotateCcw, ShieldCheck, Upload } from 'lucide-react';
import { useEffect, useRef, useState, type ChangeEvent } from 'react';
import { apiRequest, collectionItems, type JsonMap } from '../lib/api';
import { Button, InfoDialog } from './ui';

type PersonaChoice = {
  id: string;
  name?: string;
};

type ValidationPreview = {
  valid: boolean;
  sha256: string;
  authors?: string[];
  dependencies?: string[];
  detectedFormat: string;
  formatVersion: number;
  contentLicense?: string;
  secretFindings: string[];
  conflicts: Array<{ personaId: string; existingName: string; incomingName: string }>;
  warnings: string[];
  personas: Array<{
    id: string;
    name: string;
    description?: string;
    exists: boolean;
    worldbookCount: number;
    traitCount: number;
    sampleCount: number;
    hasVoice: boolean;
  }>;
  summary: Record<string, number>;
};

type ImportOutcome = {
  strategy: string;
  rollbackId: string;
  createdPersonaIds: string[];
  skippedPersonaIds: string[];
  imported: Record<string, number>;
};

export function NisooPackDialog({
  open,
  onOpenChange,
  personas: initialPersonas,
  defaultPersonaId = '',
  onChanged,
  embedded = false,
}: {
  embedded?: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  personas?: PersonaChoice[];
  defaultPersonaId?: string;
  onChanged?: () => Promise<void> | void;
}) {
  const [mode, setMode] = useState<'export' | 'import'>(embedded ? 'import' : 'export');
  const [personaList, setPersonaList] = useState<PersonaChoice[]>(initialPersonas || []);
  const [selectedExportId, setSelectedExportId] = useState<string>(defaultPersonaId || '*');
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');

  // Import states
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const [fileName, setFileName] = useState('');
  const [parsedPack, setParsedPack] = useState<unknown>(null);
  const [validation, setValidation] = useState<ValidationPreview | null>(null);
  const [strategy, setStrategy] = useState<'merge' | 'overwrite' | 'copy_as_new'>('merge');
  const [history, setHistory] = useState<{id:string; installed:string}[]>([]);
  const [lastImport, setLastImport] = useState<ImportOutcome | null>(null);

  useEffect(() => {
    if (initialPersonas && initialPersonas.length > 0) {
      setPersonaList(initialPersonas);
    }
  }, [initialPersonas]);

  useEffect(() => {
    if (!open) return;
    setError('');
    setNotice('');
    if (defaultPersonaId) {
      setSelectedExportId(defaultPersonaId);
    }
    if (!initialPersonas || initialPersonas.length === 0) {
      void apiRequest<JsonMap>('/api/v1/personas?namespace=default')
        .then((res) => {
          const items = collectionItems<JsonMap>(res).map((p) => ({
            id: String(p.id || ''),
            name: String(p.name || p.id || ''),
          })).filter((p) => p.id);
          setPersonaList(items);
        })
        .catch(() => {
          // fallback: allow exporting all personas
        });
    }
  }, [open, defaultPersonaId, initialPersonas]);

  const handleExport = async () => {
    if (busy) return;
    setBusy(true);
    setNotice('');
    setError('');
    try {
      const qs = selectedExportId && selectedExportId !== '*'
        ? `?personaId=${encodeURIComponent(selectedExportId)}`
        : '';
      const pack = await apiRequest<JsonMap>(`/api/v1/nisoo-pack/export${qs}`);
      const slug = selectedExportId && selectedExportId !== '*' ? selectedExportId : 'all';
      const blob = new Blob([JSON.stringify(pack, null, 2)], { type: 'application/json;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `nisoo-pack-${slug}-${new Date().toISOString().slice(0, 10)}.nisoo-pack.json`;
      a.click();
      URL.revokeObjectURL(url);
      const count = Array.isArray(pack.personas) ? pack.personas.length : 0;
      setNotice(`已导出 ${count} 位角色的 Nisoo Pack v1 迁移包（不含聊天记录与任何真实 API 密钥）。`);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '导出 Nisoo Pack 失败');
    } finally {
      setBusy(false);
    }
  };

  const handlePickImportFile = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) return;
    setBusy(true);
    setNotice('');
    setError('');
    setLastImport(null);
    try {
      if (file.size > 8 * 1024 * 1024) throw new Error('请选择不超过 8 MB 的角色包。');
      const text = await file.text();
      const parsed = JSON.parse(text);
      const res = await apiRequest<ValidationPreview>('/api/v1/nisoo-pack/validate', {
        method: 'POST',
        body: JSON.stringify(parsed),
      });
      setFileName(file.name);
      setParsedPack(parsed);
      setValidation(res);
      setStrategy('merge');
    } catch (cause) {
      setValidation(null);
      setParsedPack(null);
      setFileName('');
      setError(cause instanceof Error ? cause.message : '解析或校验角色包失败');
    } finally {
      setBusy(false);
    }
  };

  const handleConfirmImport = async () => {
    if (!parsedPack || !validation?.valid || busy) return;
    setBusy(true);
    setNotice('');
    setError('');
    try {
      const res = await apiRequest<ImportOutcome>('/api/v1/nisoo-pack/import', {
        method: 'POST',
        body: JSON.stringify({
          pack: parsedPack,
          previewDigest: validation.sha256,
          strategy,
          dryRun: false,
        }),
      });
      setLastImport(res);
      setParsedPack(null); setValidation(null); setFileName('');
      const impPersonas = Number(res.imported?.personas || 0);
      const impWb = Number(res.imported?.worldbook || 0);
      setNotice(
        res.rollbackId ? `已安装 ${impPersonas} 位角色、${impWb} 条世界书。` : '没有新增或修改内容。',
      );
      try { await onChanged?.(); } catch { setError('操作已保存，角色列表刷新失败，请重新打开工坊。'); }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '导入 Nisoo Pack 失败');
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    if (!open || mode !== 'import') return;
    const abort = new AbortController();
    setHistory([]);
    void apiRequest<{id:string; installed:string}[]>('/api/v1/nisoo-pack/history',{signal: abort.signal})
      .then(items=>{if(!abort.signal.aborted)setHistory(items);})
      .catch(()=>{if (!abort.signal.aborted)setError('无法读取安装记录');});
    return () => abort.abort();
  }, [open, mode, lastImport]);

  const handleRollback = async (id = lastImport?.rollbackId) => {
    if (!id || busy || !window.confirm('撤销这次安装及其关联内容？已发生后续修改时会停止。')) return;
    setBusy(true);
    setNotice('');
    setError('');
    try {
      await apiRequest('/api/v1/nisoo-pack/rollback', {
        method: 'POST',
        body: JSON.stringify({ rollbackId: id }),
      });
      setNotice(`已撤销本次安装，角色与关联内容已恢复。`);
      setHistory(items=>items.filter(v=>v.id!==id));
      setLastImport(null);
      try { await onChanged?.(); } catch { setError('操作已保存，角色列表刷新失败，请重新打开工坊。'); }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '回滚失败');
    } finally {
      setBusy(false);
    }
  };

  const panel = (
      <div style={{ display: 'grid', gap: 14, width: '100%' }}>
        <div className="row-actions" role="tablist" aria-label="Nisoo Pack 操作模式">
          <Button variant={mode === 'export' ? 'primary' : 'secondary'} icon={<Download size={14} />} onClick={() => setMode('export')}>
            导出角色包
          </Button>
          <Button variant={mode === 'import' ? 'primary' : 'secondary'} icon={<Upload size={14} />} onClick={() => setMode('import')}>
            安装角色包
          </Button>
        </div>

        {notice ? (
          <p className="module-notice" role="status" style={{ margin: 0 }}>
            <CheckCircle2 size={14} style={{ verticalAlign: '-2px', marginRight: 6 }} />
            {notice}
          </p>
        ) : null}
        {error ? (
          <p className="module-notice is-error" role="alert" style={{ margin: 0 }}>
            <AlertTriangle size={14} style={{ verticalAlign: '-2px', marginRight: 6 }} />
            {error}
          </p>
        ) : null}

        {mode === 'export' ? (
          <div className="ws-vertical-form">
            <label>
              <span>选择导出范围</span>
              <select value={selectedExportId} onChange={(e) => setSelectedExportId(e.target.value)}>
                <option value="*">全部角色（共 {personaList.length} 位）</option>
                {personaList.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name ? `${p.name} (${p.id})` : p.id}
                  </option>
                ))}
              </select>
            </label>
            <p className="module-inline-note" style={{ margin: 0 }}>
              <ShieldCheck size={13} style={{ verticalAlign: '-2px', marginRight: 5 }} />
              包含人设、外观、音色、样本、世界书和技能。分享前请核对授权和私人内容。
            </p>
            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
              {!embedded && <Button variant="ghost" disabled={busy} onClick={() => onOpenChange(false)}>关闭</Button>}
              <Button variant="primary" icon={<Package size={15} />} disabled={busy} onClick={() => void handleExport()}>
                {busy ? '正在打包…' : '导出 .nisoo-pack.json'}
              </Button>
            </div>
          </div>
        ) : (
          <div className="ws-vertical-form">
            {history.length>0 && <details><summary>最近安装 · {history.length} 次</summary>
              {history.map(h=><div className="bento-kv-row" key={h.id}>
                <span>{new Date(h.installed).toLocaleString()} · {h.id.slice(-6)}</span>
                <Button variant="ghost" disabled={busy} onClick={()=>void handleRollback(h.id)}>撤销安装</Button>
              </div>)}
            </details>}
            <input
              ref={fileInputRef}
              type="file"
              accept=".json,application/json"
              style={{ display: 'none' }}
              onChange={(e) => void handlePickImportFile(e)}
            />
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, flexWrap: 'wrap' }}>
              <span style={{ fontSize: 13, opacity: 0.85 }}>
                {fileName ? `已载入：${fileName}` : 'Nisoo Pack 或酒馆 CCv3 JSON'}
              </span>
              <Button variant="secondary" icon={<Upload size={14} />} disabled={busy} onClick={() => fileInputRef.current?.click()}>
                {busy ? '校验中…' : fileName ? '重新选择文件' : '选择角色包文件'}
              </Button>
            </div>

            {validation ? (
              <div className="ws-sim-result" style={{ display: 'grid', gap: 10 }}>
                <div className="pack-preview">
                  {validation.personas.map(p => <div key={p.id} className="pack-persona">
                    <strong title={p.id}>{p.name}</strong><span>{p.exists ? '已存在' : '新增'}</span>
                  </div>)}
                  <small>{validation.authors?.join('、') || '作者未提供'} · {validation.contentLicense === 'imported-third-party-ccv3' ? '第三方卡，许可待核实' : validation.contentLicense || '许可未声明'}</small>
                  <span>角色 {validation.summary.personas || 0} · 世界书 {validation.summary.worldbook || 0} · 音色 {validation.summary.voices || 0} · 技能 {validation.summary.skills || 0}</span>
                  <span>{validation.dependencies?.length ? `依赖 ${validation.dependencies.join('、')}` : '未声明外部依赖'}</span>
                  <span>{validation.secretFindings?.length ? `已拦截 ${validation.secretFindings.length} 处风险` : '未发现疑似密钥'} · {validation.conflicts.length ? `${validation.conflicts.length} 个角色 ID 冲突` : '无 ID 冲突'}</span>
                  <details open={!validation.valid || validation.warnings.some(w=>!w.startsWith('已自动从 '))}>
                    <summary>来源、校验摘要与提示</summary>
                    <p>{validation.detectedFormat} → Nisoo Pack v{validation.formatVersion}</p>
                    {validation.personas.map(p=><p key={p.id}>{p.name} · {p.id} · 特质 {p.traitCount} · 样本 {p.sampleCount}</p>)}
                    <code style={{overflowWrap:'anywhere'}}>SHA-256 · {validation.sha256}</code>
                    {validation.warnings.map((w,i)=><p key={i}>{w}</p>)}
                  </details>
                </div>

                {validation.valid && validation.conflicts.length > 0 ? (
                  <label>
                    <span>冲突处理策略</span>
                    <select value={strategy} onChange={(e) => setStrategy(e.target.value as 'merge' | 'overwrite' | 'copy_as_new')}>
                      <option value="merge">保留已有角色，补充新内容</option>
                      <option value="copy_as_new">新建角色副本</option>
                      <option value="overwrite">覆盖已有角色并保留回退记录</option>
                    </select>
                  </label>
                ) : null}
              </div>
            ) : null}

            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
              <div>
                {lastImport?.rollbackId ? (
                  <Button variant="secondary" icon={<RotateCcw size={14} />} disabled={busy} onClick={() => void handleRollback()}>
                    撤销本次安装
                  </Button>
                ) : null}
              </div>
              <div style={{ display: 'flex', gap: 8 }}>
                {!embedded && <Button variant="ghost" disabled={busy} onClick={() => onOpenChange(false)}>关闭</Button>}
                {validation && <Button
                  variant="primary"
                  icon={<Package size={15} />}
                  disabled={busy || !validation?.valid}
                  onClick={() => void handleConfirmImport()}
                >
                  {busy ? '安装中…' : '确认安装'}
                </Button>}
              </div>
            </div>
          </div>
        )}
      </div>
  );
  if (embedded) return <section className="workshop-packs" aria-label="角色包管理">{panel}</section>;
  return (
    <InfoDialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) onOpenChange(false);
      }}
      title="Nisoo Pack v1 角色包导入与导出"
      description="支持 Nisoo Pack 与酒馆 CCv3 JSON。先预览，再安装。"
      className="dialog-md"
    >
      {panel}
    </InfoDialog>
  );
}
