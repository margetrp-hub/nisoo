import { type ToastApi, type ToastOptions } from '@ai-design-system/react';
import { UiCraftCard } from '@ai-design-system/react/core';
import type { KineticFeel, KineticSurface } from '@ai-design-system/effects';
import { X } from 'lucide-react';
import { useEffect, useId, useRef, type ReactNode } from 'react';
import { createPortal } from 'react-dom';

type UndoEntry = {
  id: string;
  undo: () => void;
  cancel: () => void;
};

const undoStack: UndoEntry[] = [];

function removeUndoEntry(id: string) {
  const idx = undoStack.findIndex((entry) => entry.id === id);
  if (idx >= 0) undoStack.splice(idx, 1);
}

export function hasPendingUndo(): boolean {
  return undoStack.length > 0;
}

export function triggerLatestUndo(): boolean {
  const latest = undoStack[undoStack.length - 1];
  if (!latest) return false;
  latest.undo();
  return true;
}

export function pushUndoableToast(
  toast: ToastApi,
  options: {
    title: string;
    description?: string;
    tone?: ToastOptions['tone'];
    duration?: number;
    undoLabel?: string;
    onUndo: () => void;
    onCommit?: () => Promise<unknown> | void;
    onCommitError?: (error: unknown) => void;
  },
): { cancel: () => void; undo: () => void } {
  const duration = options.duration ?? 5500;
  let settled = false;
  let commitTimer: number | undefined;
  let toastId = '';
  const entryId = `undo-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;

  const cleanup = () => {
    if (commitTimer !== undefined) {
      window.clearTimeout(commitTimer);
      commitTimer = undefined;
    }
    removeUndoEntry(entryId);
  };

  const runUndo = () => {
    if (settled) return;
    settled = true;
    cleanup();
    if (toastId) toast.dismiss(toastId);
    options.onUndo();
  };

  const cancel = () => {
    if (settled) return;
    settled = true;
    cleanup();
    if (toastId) toast.dismiss(toastId);
  };

  undoStack.push({ id: entryId, undo: runUndo, cancel });

  toastId = toast.notify({
    title: options.title,
    description: options.description,
    tone: options.tone ?? 'neutral',
    duration,
    action: {
      label: options.undoLabel ?? '撤销',
      onClick: runUndo,
    },
  });

  commitTimer = window.setTimeout(() => {
    if (settled) return;
    settled = true;
    cleanup();
    if (options.onCommit) {
      Promise.resolve()
        .then(() => options.onCommit?.())
        .catch((err) => {
          options.onCommitError?.(err);
        });
    }
  }, duration);

  return { cancel, undo: runUndo };
}

export function isEditableKeyboardTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  if (target.isContentEditable) return true;
  return Boolean(target.closest('[contenteditable="true"], [contenteditable=""], [role="textbox"]'));
}

export function useGlobalUndoShortcut() {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.isComposing || event.keyCode === 229) return;
      if (!(event.metaKey || event.ctrlKey) || event.shiftKey || event.altKey) return;
      if (event.key.toLowerCase() !== 'z') return;
      if (isEditableKeyboardTarget(event.target)) return;
      if (!undoStack.length) return;
      event.preventDefault();
      triggerLatestUndo();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);
}

let openDialogs = 0;
let originalBodyOverflow = '';

type ButtonProps = React.ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: 'primary' | 'secondary' | 'ghost';
  icon?: ReactNode;
};

export function Button({ variant = 'secondary', icon, children, className = '', ...props }: ButtonProps) {
  return (
    // data-variant is the design-system contract: vendor glass/hover rules
    // key off it, and without it primary buttons get hover-painted
    // transparent (white label on white card).
    <button data-variant={variant} className={`ui-button ui-button-${variant}${variant === 'ghost' && children ? ' ui-button-text' : ''} ${className}`.trim()} {...props}>
      {icon}
      {children}
    </button>
  );
}

export function StatusDot({ tone = 'ok' }: { tone?: 'ok' | 'warn' | 'bad' | 'idle' }) {
  return <span className={`status-dot status-dot-${tone}`} aria-hidden="true" />;
}

export function Panel({
  children,
  className = '',
  accent = 'cyan',
  surface = 'porcelain',
  feel = 'fluid',
}: {
  children: ReactNode;
  className?: string;
  accent?: 'cyan' | 'rose' | 'amber' | 'violet' | 'green';
  surface?: KineticSurface;
  feel?: KineticFeel;
}) {
  return (
    <UiCraftCard
      surface={surface}
      feel={feel}
      className={className}
      innerClassName={`ui-panel ui-panel-${accent}`}
    >
      {children}
    </UiCraftCard>
  );
}

export function PanelHeading({
  title,
  description,
  action,
}: {
  eyebrow?: string;
  title: string;
  description?: string;
  action?: ReactNode;
}) {
  return (
    <header className="panel-heading">
      <div>
        <h2>{title}</h2>
        {description ? <p>{description}</p> : null}
      </div>
      {action ? <div className="panel-heading-action">{action}</div> : null}
    </header>
  );
}

export function InfoDialog({
  open,
  onOpenChange,
  title,
  description,
  children,
  className = '',
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  children: ReactNode;
  className?: string;
}) {
  const titleId = useId();
  const descriptionId = useId();
  const dialogRef = useRef<HTMLElement>(null);
  const onChangeRef = useRef(onOpenChange);
  onChangeRef.current = onOpenChange;
  useEffect(() => {
    if (!open) return undefined;
    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (openDialogs++ === 0) {
      originalBodyOverflow = document.body.style.overflow;
      document.body.style.overflow = 'hidden';
    }
    const focusable = () => [...(dialogRef.current?.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), a[href], summary, [tabindex="0"]') || [])].filter((item) => item.getClientRects().length > 0);
    const initialFocus = requestAnimationFrame(() => (focusable()[0] || dialogRef.current)?.focus());
    const handleKeyDown = (event: KeyboardEvent) => {
      const dialogs = document.querySelectorAll('[role="dialog"]');
      if (dialogs[dialogs.length - 1] !== dialogRef.current) return;
      if (event.key === 'Escape') { event.preventDefault(); onChangeRef.current(false); }
      if (event.key !== 'Tab') return;
      const targets = focusable();
      const first = targets[0];
      const last = targets[targets.length - 1];
      if (!first) { event.preventDefault(); dialogRef.current?.focus(); return; }
      if (event.shiftKey && (document.activeElement === first || !dialogRef.current?.contains(document.activeElement))) { event.preventDefault(); last.focus(); }
      else if (!event.shiftKey && (document.activeElement === last || !dialogRef.current?.contains(document.activeElement))) { event.preventDefault(); first.focus(); }
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      cancelAnimationFrame(initialFocus);
      document.removeEventListener('keydown', handleKeyDown);
      if (--openDialogs === 0) document.body.style.overflow = originalBodyOverflow;
      if (previousFocus?.isConnected) previousFocus.focus();
    };
  }, [open]);

  if (!open) return null;
  return createPortal(
    <div className="dialog-layer">
      <div className="dialog-overlay" onMouseDown={() => onOpenChange(false)} />
      <section
        ref={dialogRef}
        tabIndex={-1}
        className={`dialog-content ${className}`.trim()}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={description ? descriptionId : undefined}
      >
        <div className="dialog-header">
          <div>
            <h2 id={titleId}>{title}</h2>
            {description ? <p id={descriptionId}>{description}</p> : null}
          </div>
          <Button variant="ghost" icon={<X size={16} />} aria-label="关闭" onClick={() => onOpenChange(false)} />
        </div>
        <div className="dialog-body">{children}</div>
      </section>
    </div>,
    document.body,
  );
}
