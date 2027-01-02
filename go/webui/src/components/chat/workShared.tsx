import type { AssistantTurn } from './AssistantQuestions';

export const workAPI = '/api/v1/jobs/workspace';
export const workHolders = { manual: '本人', codex: 'Codex', dsh: 'DSH' };
export type WorkHolder = keyof typeof workHolders;
export type WorkPlanRecord = {
  root: string;
  path: string;
  revision: number;
  expires: string;
  sha256: string;
  state: string;
};

const planStates: Record<string, string> = {
  proposed: '待批准',
  unknown: '待核实',
  verified: '写入已核实',
  occupied: '目标已存在，未覆盖',
  failed: '写入失败',
  expired: '批准已过期',
  rejected: '已拒绝',
  unverified: '已结束核对，结果未知',
};

export type WorkSubtask = {
  id: string;
  title: string;
  holder: string;
  dependsOn?: string[];
  inputRevision: number;
  targetPath?: string;
  authorizedScopes?: string[];
  estimatedUsd?: number;
  reservedUsd?: number;
  spentUsd?: number;
  missingSource?: string;
  status:
    | 'pending'
    | 'running'
    | 'done'
    | 'failed'
    | 'cancelled'
    | 'paused_budget'
    | 'paused_permission'
    | 'unknown_manual';
  result?: string;
  updatedAt?: string;
};

export type Work = {
  codex?: AssistantTurn[];
  dsh?: AssistantTurn[];
  plan?: WorkPlanRecord;
  receipts?: WorkPlanRecord[];
  id: string;
  revision: number;
  project: string;
  goal: string;
  status: string;
  updated: string;
  result?: string;
  next?: string;
  rule?: string;
  ruleConfirmed: boolean;
  holder: WorkHolder;
  stewardPersonaId?: string;
  subtasks?: WorkSubtask[];
  swarmMode?: 'single' | 'parallel_verify' | 'sequential_relay' | 'independent_review';
  swarmReason?: string;
  taskBudgetLimitUsd?: number;
  taskBudgetReservedUsd?: number;
  taskBudgetSpentUsd?: number;
  missingSources?: string[];
  submitLeaseHolder?: string;
  offer?: { target: WorkHolder; expires: string; includeResult: boolean };
  files?: { path: string; sha256: string; checked: string }[];
};

export type WorkProps = {
  workSeed?: { text: string; source: string };
  onConsumeSeed: () => void;
  onReference: (text: string, id: string) => void;
  openWorkId?: string;
  onTrack?: (id: string) => void;
};

const primary = 'nisoo-goal-btn-primary';
const ghost = 'nisoo-goal-btn-ghost';

export function WorkPlan({
  item: v,
  blocked,
  act,
}: {
  item: Work;
  blocked: boolean;
  act: (action: string) => Promise<void>;
}) {
  return (
    v.plan && (
      <div className="work-inset" aria-label="本地写入计划与回执">
        <strong>
          {planStates[v.plan.state]} · 本机个人空间 · v{v.plan.revision}
        </strong>
        <details>
          <summary>个人空间 / notes · 路径与校验摘要</summary>
          <small>
            {v.plan.root}/{v.plan.path}
            <br />
            SHA-256 · {v.plan.sha256}
          </small>
        </details>
        {v.plan.state === 'proposed' && (
          <>
            <p>
              新建私人笔记，同名文件不会被覆盖。批准截止 {new Date(v.plan.expires).toLocaleTimeString()}。
            </p>
            <p>
              成果　{v.result}
              <br />
              下一步　{v.next || '无'}
            </p>
            <div className="work-row">
              <button className={ghost} onClick={() => void act('reject')}>
                拒绝写入
              </button>
              <button
                className={primary}
                disabled={blocked || Date.parse(v.plan.expires) <= Date.now()}
                onClick={() => void act('approve')}
              >
                批准本次写入
              </button>
            </div>
          </>
        )}
        {v.plan.state === 'unknown' && (
          <div className="work-row">
            <small>尚未确认文件内容。核对只会读取该文件。</small>
            <button className={primary} onClick={() => void act('reconcile')}>
              核对结果
            </button>
            <button className={ghost} onClick={() => void act('abandon')}>
              保留未知状态并结束核对
            </button>
          </div>
        )}
      </div>
    )
  );
}
