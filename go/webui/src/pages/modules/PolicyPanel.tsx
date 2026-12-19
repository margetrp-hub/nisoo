import { Pencil } from 'lucide-react';
import { Button, Panel, PanelHeading } from '../../components/ui';
import { fieldSpec, humanValue } from '../../lib/settings-schema';
import { asRecord, type Accent } from './shared';

export function PolicyPanel({
  title,
  description,
  value,
  endpointPath,
  accent = 'cyan',
  compact = false,
  maxFields = 6,
  onEdit,
}: {
  title: string;
  description?: string;
  value: unknown;
  endpointPath: string;
  accent?: Accent;
  compact?: boolean;
  maxFields?: number;
  onEdit: (title: string, value: unknown, path: string, method?: 'PUT' | 'POST') => void;
}) {
  const entries = Object.entries(asRecord(value))
    .filter(([key]) => !fieldSpec(endpointPath, key).readOnly)
    .sort(([a], [b]) => Number(Boolean(fieldSpec(endpointPath, a).advanced)) - Number(Boolean(fieldSpec(endpointPath, b).advanced)));
  const visible = entries.slice(0, maxFields);
  return (
    <Panel accent={accent} className={compact ? 'ws-policy-compact' : ''}>
      <PanelHeading
        title={title}
        description={description}
        action={<Button variant="ghost" icon={<Pencil size={14} />} onClick={() => onEdit(title, value, endpointPath, 'PUT')}>编辑</Button>}
      />
      <div className={`policy-preview${compact ? ' is-compact' : ''}`}>
        {visible.map(([key, entry]) => (
          <div key={key}><span>{fieldSpec(endpointPath, key).label}</span><strong>{humanValue(endpointPath, key, entry)}</strong></div>
        ))}
        {!visible.length ? <span className="muted">尚未配置策略字段</span> : null}
      </div>
      {entries.length > maxFields ? (
        <p className="ws-policy-more">共 {entries.length} 项配置，点击右上角「编辑」调整全部参数</p>
      ) : null}
    </Panel>
  );
}
