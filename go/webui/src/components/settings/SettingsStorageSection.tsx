import { UiPopconfirm } from '@ai-design-system/react';
import { Download, FileText, FolderOpen, HardDriveDownload, RotateCcw, ShieldCheck, Trash2, Upload } from 'lucide-react';
import { memo, useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest } from '../../lib/api';
import { exportDesktopDiagnostics, openDesktopDataDir, openDesktopLogsDir } from '../../lib/desktopBridge';
import {
  formatDeploymentModeLabel,
  type ProSyncStatusInfo,
  type ProSyncValidationPreview,
} from './settingsCatalog';

type SQLiteBackupItem = {
  filename: string;
  kind: 'auto' | 'manual' | 'pre-restore' | 'pre-migration' | string;
  sizeBytes: number;
  createdAt: string;
};

function formatBackupSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 KB';
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(bytes / 1024))} KB`;
}

function backupKindLabel(kind: string): string {
  switch (kind) {
    case 'auto':
      return '每日自动';
    case 'manual':
      return '手动快照';
    case 'pre-restore':
      return '恢复前安全';
    default:
      return '升级前快照';
  }
}

export const SettingsStorageSection = memo(function SettingsStorageSection({
  desktopMode,
  proStatus,
  onExportMarkdown,
  onFeedback,
}: {
  desktopMode: boolean;
  proStatus: ProSyncStatusInfo | null;
  onExportMarkdown: () => void;
  onFeedback: (msg: string, isErr?: boolean) => void;
}) {
  const proSyncFileInputRef = useRef<HTMLInputElement | null>(null);
  const [proExporting, setProExporting] = useState(false);
  const [proValidating, setProValidating] = useState(false);
  const [proImporting, setProImporting] = useState(false);
  const [proPendingBundle, setProPendingBundle] = useState<Record<string, unknown> | null>(null);
  const [proValidation, setProValidation] = useState<ProSyncValidationPreview | null>(null);
  const [backups, setBackups] = useState<SQLiteBackupItem[]>([]);
  const [pendingRestore, setPendingRestore] = useState(false);
  const [backupBusy, setBackupBusy] = useState(false);
  const [diagExporting, setDiagExporting] = useState(false);

  const loadBackups = useCallback(async () => {
    try {
      const res = await apiRequest<{ items?: SQLiteBackupItem[]; pendingRestore?: boolean }>('/api/v1/system/backups');
      setBackups(Array.isArray(res?.items) ? res.items : []);
      setPendingRestore(Boolean(res?.pendingRestore));
    } catch {
      // ignore if unsupported
    }
  }, []);

  useEffect(() => {
    void loadBackups();
  }, [loadBackups]);

  const handleCreateBackup = async () => {
    if (backupBusy) return;
    setBackupBusy(true);
    try {
      const created = await apiRequest<SQLiteBackupItem>('/api/v1/system/backups', { method: 'POST' });
      onFeedback(`已生成完整 SQLite 快照：${created.filename}`, false);
      await loadBackups();
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '创建快照失败', true);
    } finally {
      setBackupBusy(false);
    }
  };

  const handleRestoreBackup = async (filename: string) => {
    if (backupBusy) return;
    setBackupBusy(true);
    try {
      const res = await apiRequest<{ safetySnapshot?: string }>('/api/v1/system/backups/restore', {
        method: 'POST',
        body: JSON.stringify({ filename, confirm: true }),
      });
      setPendingRestore(true);
      onFeedback(
        `已准备恢复「${filename}」并保存当前安全快照（${res?.safetySnapshot || '已存档'}），重启 Nisoo 后立即生效。`,
        false,
      );
      await loadBackups();
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '准备恢复备份失败', true);
    } finally {
      setBackupBusy(false);
    }
  };

  const handleDeleteBackup = async (filename: string) => {
    if (backupBusy) return;
    setBackupBusy(true);
    try {
      await apiRequest(`/api/v1/system/backups/${encodeURIComponent(filename)}`, { method: 'DELETE' });
      onFeedback(`已删除快照：${filename}`, false);
      await loadBackups();
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '删除快照失败', true);
    } finally {
      setBackupBusy(false);
    }
  };

  const handleExportDiagnostics = async () => {
    if (diagExporting) return;
    setDiagExporting(true);
    try {
      const savedPath = await exportDesktopDiagnostics();
      onFeedback(`已导出脱敏诊断包：${savedPath}`, false);
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '导出诊断包失败', true);
    } finally {
      setDiagExporting(false);
    }
  };

  const handleExportProBundle = async () => {
    setProExporting(true);
    try {
      const bundle = await apiRequest<Record<string, unknown>>('/api/v1/pro-sync/export');
      const jsonText = JSON.stringify(bundle, null, 2);
      const blob = new Blob([jsonText], { type: 'application/json;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      const day = new Date().toISOString().slice(0, 10).replace(/-/g, '');
      a.href = url;
      a.download = `nisoo-sync-${day}.json`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      onFeedback('已导出脱敏配置同步包（零密钥）。', false);
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '导出脱敏配置包失败', true);
    } finally {
      setProExporting(false);
    }
  };

  const handleValidateProBundleFile = async (files: FileList | null) => {
    const file = files?.[0];
    if (!file || proValidating) return;
    setProValidating(true);
    setProPendingBundle(null);
    setProValidation(null);
    try {
      const text = await file.text();
      const parsed = JSON.parse(text) as Record<string, unknown>;
      const payload = (parsed && typeof parsed === 'object' && !('contractVersion' in parsed) && 'data' in parsed
        ? parsed.data
        : parsed) as Record<string, unknown>;
      const validation = await apiRequest<ProSyncValidationPreview>('/api/v1/pro-sync/validate', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      setProValidation(validation);
      if (validation.valid) {
        setProPendingBundle(payload);
        onFeedback('脱敏安全扫描通过，请确认导入。', false);
      } else {
        onFeedback(
          validation.secretFindings?.length
            ? `安全门禁拦截到疑似明文密钥字段：${validation.secretFindings.join(', ')}`
            : (validation.warnings?.join('；') || '配置包校验未通过'),
          true,
        );
      }
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '解析或校验配置包失败', true);
    } finally {
      setProValidating(false);
    }
  };

  const handleConfirmProImport = async () => {
    if (!proPendingBundle || proImporting) return;
    setProImporting(true);
    try {
      const res = await apiRequest<{ ok?: boolean; imported?: Record<string, number> }>('/api/v1/pro-sync/import', {
        method: 'POST',
        body: JSON.stringify({ bundle: proPendingBundle }),
      });
      const count = Object.values(res.imported || {}).reduce((sum, n) => sum + (Number(n) || 0), 0);
      setProPendingBundle(null);
      setProValidation(null);
      onFeedback(`配置同步完成，共同步 ${count} 项记录。`, false);
    } catch (err) {
      onFeedback(err instanceof Error ? err.message : '导入配置包失败', true);
    } finally {
      setProImporting(false);
    }
  };

  return (
    <div className="nisoo-settings-stack">
      {desktopMode ? (
        <>
          <div className="nisoo-settings-group-label">目录与诊断</div>
          <div className="nisoo-settings-card">
            <div className="nisoo-settings-card-row">
              <div>
                <strong>本地数据目录</strong>
                <small>查看数据库、记忆、2.5D 形象与自动快照目录</small>
              </div>
              <button type="button" className="nisoo-soft-pill-sm" onClick={() => void openDesktopDataDir()}>
                <FolderOpen size={13} /> 打开目录
              </button>
            </div>
            <span className="nisoo-settings-divider" />
            <div className="nisoo-settings-card-row">
              <div>
                <strong>运行日志与脱敏诊断包</strong>
                <small>自动保留近 7 天壳层日志，导出报告不含任何密钥</small>
              </div>
              <div className="nisoo-inline-btn-pair">
                <button type="button" className="nisoo-soft-pill-sm" onClick={() => void openDesktopLogsDir()}>
                  <FolderOpen size={13} /> 日志目录
                </button>
                <button
                  type="button"
                  className="nisoo-soft-pill-sm"
                  disabled={diagExporting}
                  onClick={() => void handleExportDiagnostics()}
                >
                  <FileText size={13} /> {diagExporting ? '导出中…' : '导出诊断包'}
                </button>
              </div>
            </div>
          </div>
        </>
      ) : null}

      <div className="nisoo-settings-group-label">本地快照</div>
      <div className="nisoo-settings-card">
        <div className="nisoo-settings-card-row">
          <div>
            <strong>SQLite 每日自动滚动备份</strong>
            <small>
              {pendingRestore
                ? '已暂存待恢复快照，重启 Nisoo 后自动完成无锁替换'
                : '每日自动在线热备并保留最近 5 份完整快照，恢复前自动留底'}
            </small>
          </div>
          <button
            type="button"
            className="nisoo-soft-pill-sm"
            disabled={backupBusy}
            onClick={() => void handleCreateBackup()}
          >
            <HardDriveDownload size={13} /> {backupBusy ? '处理中…' : '立即快照'}
          </button>
        </div>
        {backups.length > 0 ? (
          <>
            <span className="nisoo-settings-divider" />
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              {backups.slice(0, 6).map((bk) => (
                <div key={bk.filename} className="nisoo-settings-card-row">
                  <div style={{ minWidth: 0 }}>
                    <strong style={{ fontSize: 12.5 }}>{bk.filename}</strong>
                    <small className="tabular-nums">
                      {backupKindLabel(bk.kind)} · {formatBackupSize(bk.sizeBytes)} · {bk.createdAt.slice(0, 16).replace('T', ' ')}
                    </small>
                  </div>
                  <div className="nisoo-inline-btn-pair">
                    <UiPopconfirm
                      tone="danger"
                      title="恢复此数据库快照？"
                      description="当前库会先自动保存安全回滚副本，重启 Nisoo 后生效。"
                      confirmLabel="确认恢复"
                      cancelLabel="取消"
                      disabled={backupBusy}
                      onConfirm={() => void handleRestoreBackup(bk.filename)}
                      trigger={
                        <button type="button" className="nisoo-soft-pill-sm" disabled={backupBusy}>
                          <RotateCcw size={12} /> 恢复
                        </button>
                      }
                    />
                    <UiPopconfirm
                      tone="danger"
                      title="删除这条快照？"
                      description="删除后该本地备份文件无法找回。"
                      confirmLabel="删除"
                      cancelLabel="取消"
                      disabled={backupBusy}
                      onConfirm={() => void handleDeleteBackup(bk.filename)}
                      trigger={
                        <button type="button" className="nisoo-soft-pill-sm" disabled={backupBusy} aria-label={`删除 ${bk.filename}`}>
                          <Trash2 size={12} />
                        </button>
                      }
                    />
                  </div>
                </div>
              ))}
            </div>
          </>
        ) : null}
      </div>

      <div className="nisoo-settings-group-label">备份</div>
      <div className="nisoo-settings-card">
        <div className="nisoo-settings-card-row">
          <div>
            <strong>同步模式 · {formatDeploymentModeLabel(proStatus?.deploymentMode)}</strong>
            <small>导出包自动剥离所有明文密钥，安全用于跨设备迁移</small>
          </div>
          <span className="nisoo-pill-badge is-ok">
            <ShieldCheck size={11} /> 不含密钥
          </span>
        </div>
        <span className="nisoo-settings-divider" />
        <input
          ref={proSyncFileInputRef}
          type="file"
          accept=".json,application/json"
          hidden
          onChange={(e) => {
            void handleValidateProBundleFile(e.target.files);
            e.target.value = '';
          }}
        />
        <div className="nisoo-settings-card-row">
          <div>
            <strong>配置迁移包</strong>
            <small>含记忆、人设与非密模型策略，导入前自动安全扫描</small>
          </div>
          <div className="nisoo-inline-btn-pair">
            <button
              type="button"
              className="nisoo-soft-pill-sm"
              disabled={proExporting}
              onClick={() => void handleExportProBundle()}
            >
              <Download size={13} /> {proExporting ? '导出中…' : '导出同步包'}
            </button>
            <button
              type="button"
              className="nisoo-primary-pill-sm"
              disabled={proValidating}
              onClick={() => proSyncFileInputRef.current?.click()}
            >
              <Upload size={13} /> {proValidating ? '校验中…' : '校验并导入'}
            </button>
          </div>
        </div>
        {proValidation ? (
          <>
            <span className="nisoo-settings-divider" />
            <div style={{ display: 'grid', gap: 6, fontSize: 12, color: 'var(--muted)' }}>
              <div>
                校验结果：{proValidation.valid ? '通过' : '未通过'}
                {proValidation.missingCredentialRefs?.length
                  ? ` · 待补充凭据键：${proValidation.missingCredentialRefs.join(', ')}`
                  : ' · 所需凭据已就绪'}
              </div>
              {proPendingBundle && proValidation.valid ? (
                <div>
                  <UiPopconfirm
                    tone="warning"
                    title="确认合并配置迁移包？"
                    description="将把同步包中的记忆、人设与非密策略合并入当前数据库。"
                    confirmLabel="确认合并"
                    cancelLabel="取消"
                    disabled={proImporting}
                    onConfirm={() => void handleConfirmProImport()}
                    trigger={
                      <button
                        type="button"
                        className="nisoo-primary-pill-sm"
                        disabled={proImporting}
                      >
                        {proImporting ? '导入中…' : '确认合并'}
                      </button>
                    }
                  />
                </div>
              ) : null}
            </div>
          </>
        ) : null}
      </div>

      <div className="nisoo-settings-group-label">导出</div>
      <div className="nisoo-settings-card">
        <div className="nisoo-settings-card-row">
          <div>
            <strong>当前对话记录</strong>
            <small>导出为标准 Markdown 文档以便归档到知识库</small>
          </div>
          <button type="button" className="nisoo-soft-pill-sm" onClick={onExportMarkdown}>
            导出 Markdown
          </button>
        </div>
      </div>
    </div>
  );
});
