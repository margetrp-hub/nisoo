import { ChevronDown, ChevronRight, LoaderCircle, Terminal } from 'lucide-react';
import { memo, useEffect, useState } from 'react';
import type { ChatToolStep } from './types';

export const HarnessToolTimeline = memo(function HarnessToolTimeline({
  steps,
}: {
  steps: ReadonlyArray<ChatToolStep>;
}) {
  const hasRunning = steps.some((s) => s.status === 'running');
  const [open, setOpen] = useState(hasRunning);
  const [expandedStepId, setExpandedStepId] = useState('');

  useEffect(() => {
    if (hasRunning) setOpen(true);
  }, [hasRunning]);

  const totalMs = steps.reduce((acc, s) => acc + (s.durationMs || 0), 0);
  const errCount = steps.filter((s) => s.status === 'error').length;
  const activeStep = steps.find((s) => s.status === 'running') || steps[steps.length - 1];

  return (
    <div className={`nisoo-harness-timeline${hasRunning ? ' is-running' : ''}`} aria-label="Harness 执行过程">
      <button
        type="button"
        className="nisoo-ht-head"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        <span className="nisoo-ht-head-left">
          {hasRunning ? (
            <LoaderCircle size={13} className="nisoo-ht-ico spin" aria-hidden="true" />
          ) : (
            <Terminal size={13} className="nisoo-ht-ico" aria-hidden="true" />
          )}
          <span className="nisoo-ht-title">
            {hasRunning
              ? `${activeStep?.label || '执行中'}${activeStep?.summary ? ` · ${activeStep.summary}` : ''}`
              : `已执行 ${steps.length} 步操作${errCount > 0 ? `（${errCount} 项异常）` : ''}`}
          </span>
        </span>
        <span className="nisoo-ht-head-right">
          {totalMs > 0 ? (
            <span className="nisoo-ht-dur tabular-nums">
              {totalMs >= 1000 ? `${(totalMs / 1000).toFixed(1)}s` : `${totalMs}ms`}
            </span>
          ) : null}
          {open ? <ChevronDown size={13} aria-hidden="true" /> : <ChevronRight size={13} aria-hidden="true" />}
        </span>
      </button>

      {open ? (
        <ul className="nisoo-ht-list">
          {steps.map((st) => {
            const isRun = st.status === 'running';
            const isErr = st.status === 'error';
            const hasOut = Boolean(st.output && st.output.trim());
            const isOutOpen = expandedStepId === st.id;
            return (
              <li key={st.id} className={`nisoo-ht-row is-${isRun ? 'running' : isErr ? 'error' : 'done'}`}>
                <button
                  type="button"
                  className="nisoo-ht-row-btn"
                  disabled={!hasOut}
                  onClick={() => hasOut && setExpandedStepId((cur) => (cur === st.id ? '' : st.id))}
                >
                  <span className={`nisoo-ht-dot is-${isRun ? 'running' : isErr ? 'error' : 'done'}`} aria-hidden="true" />
                  <span className="nisoo-ht-step-label">{st.label}</span>
                  {st.summary ? <code className="nisoo-ht-step-cmd">{st.summary}</code> : null}
                  {typeof st.durationMs === 'number' && !isRun ? (
                    <span className="nisoo-ht-step-ms tabular-nums">
                      {st.durationMs >= 1000 ? `${(st.durationMs / 1000).toFixed(1)}s` : `${st.durationMs}ms`}
                    </span>
                  ) : null}
                </button>
                {hasOut && isOutOpen ? (
                  <pre className="nisoo-ht-output"><code>{st.output}</code></pre>
                ) : null}
              </li>
            );
          })}
        </ul>
      ) : null}
    </div>
  );
});
