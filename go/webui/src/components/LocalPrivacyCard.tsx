import { LoaderCircle, Lock, ShieldCheck, TriangleAlert } from 'lucide-react';
import { useEffect, useState } from 'react';
import {
  fetchPrivacyStatus, folderUploadLabel, folderUploadState, privacyRuleText,
  type PrivacyStatus,
} from '../lib/onboarding';
import './onboarding.css';

/* 本地私密状态卡：哪些文件夹留在本地、零不零上传、规则说人话。
   状态拉不到就明说查不到，不替后端假装零上传。
   variant=full 设置里展开看；compact 账本页折叠一行。 */
export function LocalPrivacyCard({ variant = 'full' }: { variant?: 'full' | 'compact' }) {
  const [status, setStatus] = useState<PrivacyStatus | null | undefined>(undefined);

  useEffect(() => {
    let alive = true;
    void fetchPrivacyStatus().then((s) => { if (alive) setStatus(s); });
    return () => { alive = false; };
  }, []);

  const body = status === undefined ? (
    <p className="ob-muted" role="status">
      <LoaderCircle size={14} className="ob-spin" /> 正在确认本地私密状态…
    </p>
  ) : status === null ? (
    <p className="ob-status is-err" role="status">
      <TriangleAlert size={15} aria-hidden="true" />
      <span>暂时查不到本地私密状态（本地 core 还没开通或没响应），这里就不替它保证零上传了。稍后再来看看。</span>
    </p>
  ) : (
    <>
      <p className="ob-muted">
        {status.memoryLocal === true
          ? '她的记忆只存在这台设备上，不进任何云端账号。'
          : status.memoryLocal === false
            ? '记忆目前不是纯本地存放，细节看下面的文件夹与规则。'
            : '记忆的存放方式本地 core 没有明说，下面是它声明的文件夹与规则。'}
      </p>
      {status.localFolders.length ? (
        <ul className="ob-privacy-folders" aria-label="本地文件夹">
          {status.localFolders.map((f) => (
            <li key={f.path}>
              <span className="ob-privacy-path">{f.path}</span>
              {f.purpose ? <span className="ob-privacy-purpose">{f.purpose}</span> : null}
              <span className={`ob-upload-badge is-${folderUploadState(f.upload)}`}>
                {folderUploadLabel(f.upload)}
              </span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="ob-muted">本地 core 没有列出本地文件夹。</p>
      )}
      {status.rules.length ? (
        <ul className="ob-rules" aria-label="私密规则">
          {status.rules.map((rule, i) => <li key={i}>{privacyRuleText(rule)}</li>)}
        </ul>
      ) : null}
    </>
  );

  if (variant === 'compact') {
    return (
      <details className="ob-panel ob-privacy-compact" aria-label="本地私密">
        <summary>
          <Lock size={14} aria-hidden="true" /> 本地私密：记忆与账本留在这台设备上，点开看文件夹与规则
        </summary>
        <div className="ob-privacy-body">{body}</div>
      </details>
    );
  }
  return (
    <div className="ob-panel" aria-label="本地私密">
      <div className="ob-panel-head">
        <strong><ShieldCheck size={15} aria-hidden="true" /> 本地私密</strong>
        <p>她住在这台设备上：记忆、成长账本和房间工作区都在本地文件夹里，换任何 Bot 都带得走。</p>
      </div>
      {body}
    </div>
  );
}
