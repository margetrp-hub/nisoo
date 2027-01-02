import { Check, ChevronDown } from 'lucide-react';
import { useEffect, useId, useMemo, useRef, useState } from 'react';

export type NisooSelectOption = {
  value: string;
  label: string;
  group?: string;
  disabled?: boolean;
};

export type NisooSelectProps = {
  value: string;
  options: ReadonlyArray<NisooSelectOption>;
  onChange: (value: string) => void;
  ariaLabel?: string;
  disabled?: boolean;
  className?: string;
  size?: 'sm' | 'md';
  align?: 'start' | 'end';
  placeholder?: string;
};

/**
 * Craft UI token-native custom select that renders its popover locally inside
 * a positioned wrapper so it always layers cleanly above native `<dialog>` top-layers
 * (Settings / Gallery) without falling back to unstyled OS `<option>` menus.
 */
export function NisooSelect({
  value,
  options,
  onChange,
  ariaLabel,
  disabled = false,
  className = '',
  size = 'md',
  align = 'start',
  placeholder = '请选择',
}: NisooSelectProps) {
  const [open, setOpen] = useState(false);
  const [placement, setPlacement] = useState<'bottom' | 'top'>('bottom');
  const [highlighted, setHighlighted] = useState(-1);
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const listId = useId();

  const selectedIndex = useMemo(
    () => options.findIndex((opt) => opt.value === value),
    [options, value],
  );
  const selected = selectedIndex >= 0 ? options[selectedIndex] : undefined;

  const openMenu = () => {
    if (disabled) return;
    if (triggerRef.current && typeof window !== 'undefined') {
      const rect = triggerRef.current.getBoundingClientRect();
      const spaceBelow = window.innerHeight - rect.bottom;
      setPlacement(spaceBelow < 210 && rect.top > spaceBelow ? 'top' : 'bottom');
    }
    const startIdx =
      selectedIndex >= 0 && !options[selectedIndex]?.disabled
        ? selectedIndex
        : options.findIndex((opt) => !opt.disabled);
    setHighlighted(startIdx);
    setOpen(true);
  };

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (ev: PointerEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(ev.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        ev.preventDefault();
        ev.stopPropagation();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    document.addEventListener('pointerdown', onPointerDown, true);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open]);

  const commit = (nextValue: string) => {
    setOpen(false);
    if (nextValue !== value) onChange(nextValue);
    triggerRef.current?.focus();
  };

  const step = (delta: number) => {
    const enabled = options
      .map((opt, idx) => (opt.disabled ? -1 : idx))
      .filter((idx) => idx >= 0);
    if (!enabled.length) return;
    const cur = enabled.indexOf(highlighted);
    const nextPos =
      cur < 0
        ? delta > 0
          ? 0
          : enabled.length - 1
        : (cur + delta + enabled.length) % enabled.length;
    setHighlighted(enabled[nextPos]);
  };

  const handleKeyDown = (ev: React.KeyboardEvent<HTMLButtonElement>) => {
    if (disabled) return;
    if (ev.key === 'ArrowDown') {
      ev.preventDefault();
      if (!open) openMenu();
      else step(1);
    } else if (ev.key === 'ArrowUp') {
      ev.preventDefault();
      if (!open) openMenu();
      else step(-1);
    } else if (ev.key === 'Enter' || ev.key === ' ') {
      ev.preventDefault();
      if (!open) {
        openMenu();
      } else if (highlighted >= 0 && options[highlighted] && !options[highlighted].disabled) {
        commit(options[highlighted].value);
      }
    } else if (ev.key === 'Tab' && open) {
      setOpen(false);
    }
  };

  return (
    <div
      ref={wrapRef}
      className={`nisoo-select is-${size}${open ? ' is-open' : ''}${className ? ` ${className}` : ''}`}
      data-open={open ? 'true' : undefined}
    >
      <button
        ref={triggerRef}
        type="button"
        role="combobox"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        aria-label={ariaLabel}
        disabled={disabled}
        className="nisoo-select-trigger"
        onClick={() => (open ? setOpen(false) : openMenu())}
        onKeyDown={handleKeyDown}
      >
        <span className="nisoo-select-value">
          {selected ? selected.label : placeholder}
        </span>
        <ChevronDown size={14} className="nisoo-select-chevron" aria-hidden="true" />
      </button>

      {open ? (
        <div
          id={listId}
          role="listbox"
          aria-label={ariaLabel || placeholder}
          className={`nisoo-select-menu is-align-${align} is-place-${placement}`}
        >
          {options.map((opt, idx) => {
            const prevGroup = idx > 0 ? options[idx - 1].group : undefined;
            const showGroupHeader = Boolean(opt.group && opt.group !== prevGroup);
            const isSelected = opt.value === value;
            const isHighlighted = idx === highlighted;
            return (
              <div key={`${opt.group || ''}:${opt.value}`} className="nisoo-select-entry">
                {showGroupHeader ? (
                  <div className="nisoo-select-group-label" aria-hidden="true">
                    {opt.group}
                  </div>
                ) : null}
                <button
                  type="button"
                  role="option"
                  aria-selected={isSelected}
                  disabled={opt.disabled}
                  className={`nisoo-select-option${isSelected ? ' is-selected' : ''}${isHighlighted ? ' is-highlighted' : ''}`}
                  onMouseEnter={() => setHighlighted(idx)}
                  onClick={() => {
                    if (!opt.disabled) commit(opt.value);
                  }}
                >
                  <span className="nisoo-select-option-label">{opt.label}</span>
                  {isSelected ? <Check size={13} className="nisoo-select-check" aria-hidden="true" /> : null}
                </button>
              </div>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}
