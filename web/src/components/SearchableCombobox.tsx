import React, { useEffect, useId, useMemo, useRef, useState } from 'react';
import { Check, ChevronDown, Loader2, Search, X } from 'lucide-react';
import { filterComboboxOptions } from '../core/skuCatalog';
import type { ComboboxOption } from '../core/skuCatalog';

export type { ComboboxOption };

export interface SearchableComboboxProps {
  id?: string;
  value: string;
  /** Display label for the currently selected value (useful in remote-search mode when the item may not be in the current page of options). */
  selectedLabel?: string;
  options: ComboboxOption[];
  onChange: (value: string, option: ComboboxOption | null) => void;
  /** When supplied, search is delegated to the caller (e.g. server-side search over 10,000+ SKUs). */
  onSearchChange?: (query: string) => void;
  /** Optional total count of matching options (displayed as a helpful truncation footer in remote mode). */
  totalCount?: number;
  loading?: boolean;
  placeholder?: string;
  searchPlaceholder?: string;
  emptyText?: string;
  loadingText?: string;
  moreHintText?: (shown: number, total: number) => string;
  clearable?: boolean;
  disabled?: boolean;
  required?: boolean;
  ariaLabel?: string;
  className?: string;
  inputClassName?: string;
  maxLocalItems?: number;
  /** Optional compact styling variant for toolbar filters or dense strips. */
  size?: 'sm' | 'md';
}

/**
 * Unified single-box searchable select (Combobox):
 * - Click / focus opens the dropdown list immediately so users can browse & pick manually.
 * - Typing in the exact same box live-filters the dropdown list (local or server-side).
 * - Full keyboard navigation (ArrowUp / ArrowDown / Enter / Escape) and WCAG ARIA semantics.
 */
export function SearchableCombobox({
  id,
  value,
  selectedLabel,
  options,
  onChange,
  onSearchChange,
  totalCount,
  loading = false,
  placeholder = 'Select or search…',
  emptyText = 'No matching options',
  loadingText = 'Searching…',
  moreHintText,
  clearable = false,
  disabled = false,
  required = false,
  ariaLabel,
  className = '',
  inputClassName = '',
  maxLocalItems = 80,
  size = 'md',
}: SearchableComboboxProps) {
  const autoId = useId();
  const inputId = id ?? `combo-${autoId}`;
  const listboxId = `${inputId}-listbox`;

  const containerRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLUListElement>(null);

  const [open, setOpen] = useState(false);
  const [hasTyped, setHasTyped] = useState(false);
  const [inputText, setInputText] = useState('');
  const [activeIndex, setActiveIndex] = useState(-1);

  const selectedOption = useMemo(
    () => options.find((opt) => opt.value === value) ?? null,
    [options, value]
  );

  const resolvedSelectedLabel = selectedOption?.label ?? selectedLabel ?? '';

  // Sync displayed input text whenever the dropdown is closed or external selection changes
  useEffect(() => {
    if (!open) {
      setInputText(resolvedSelectedLabel);
      setHasTyped(false);
    }
  }, [open, resolvedSelectedLabel]);

  const visibleOptions = useMemo(() => {
    if (onSearchChange) {
      // Remote mode: backend already filtered the options
      return options;
    }
    const query = hasTyped ? inputText : '';
    return filterComboboxOptions(options, query, maxLocalItems);
  }, [options, onSearchChange, hasTyped, inputText, maxLocalItems]);

  // Keep activeIndex valid when visibleOptions change
  useEffect(() => {
    if (!open) {
      setActiveIndex(-1);
      return;
    }
    if (visibleOptions.length === 0) {
      setActiveIndex(-1);
      return;
    }
    const selectedIdx = visibleOptions.findIndex((o) => o.value === value && !o.disabled);
    setActiveIndex(selectedIdx >= 0 ? selectedIdx : 0);
  }, [open, visibleOptions, value]);

  // Close when clicking outside
  useEffect(() => {
    if (!open) return;
    const handlePointerDown = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
        setHasTyped(false);
        setInputText(resolvedSelectedLabel);
        if (onSearchChange && hasTyped) {
          onSearchChange('');
        }
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    return () => document.removeEventListener('mousedown', handlePointerDown);
  }, [open, resolvedSelectedLabel, onSearchChange, hasTyped]);

  // Scroll highlighted option into view during keyboard navigation
  useEffect(() => {
    if (!open || activeIndex < 0 || !listRef.current) return;
    const el = listRef.current.children[activeIndex] as HTMLElement | undefined;
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ block: 'nearest' });
    }
  }, [activeIndex, open]);

  const openDropdown = () => {
    if (disabled) return;
    if (!open) {
      setOpen(true);
      setHasTyped(false);
      setInputText(resolvedSelectedLabel);
      if (onSearchChange) {
        onSearchChange('');
      }
      // Select current label text on focus so typing immediately replaces it cleanly
      requestAnimationFrame(() => {
        if (inputRef.current && resolvedSelectedLabel) {
          inputRef.current.select();
        }
      });
    }
  };

  const closeDropdown = () => {
    setOpen(false);
    setHasTyped(false);
    setInputText(resolvedSelectedLabel);
    if (onSearchChange && hasTyped) {
      onSearchChange('');
    }
  };

  const commitOption = (opt: ComboboxOption) => {
    if (opt.disabled) return;
    onChange(opt.value, opt);
    setOpen(false);
    setHasTyped(false);
    setInputText(opt.label);
    if (onSearchChange) {
      onSearchChange('');
    }
  };

  const handleInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const next = e.target.value;
    setInputText(next);
    setHasTyped(true);
    if (!open) setOpen(true);
    if (onSearchChange) {
      onSearchChange(next);
    }
    if (!next && clearable && value) {
      onChange('', null);
    }
  };

  const handleClear = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    if (hasTyped && inputText) {
      setInputText('');
      setHasTyped(false);
      if (onSearchChange) onSearchChange('');
      if (clearable && value) onChange('', null);
      inputRef.current?.focus();
      return;
    }
    if (clearable) {
      onChange('', null);
      setInputText('');
      setHasTyped(false);
      if (onSearchChange) onSearchChange('');
      inputRef.current?.focus();
    }
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (disabled) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (!open) {
        openDropdown();
        return;
      }
      if (visibleOptions.length === 0) return;
      setActiveIndex((prev) => (prev + 1) % visibleOptions.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (!open) {
        openDropdown();
        return;
      }
      if (visibleOptions.length === 0) return;
      setActiveIndex((prev) => (prev <= 0 ? visibleOptions.length - 1 : prev - 1));
    } else if (e.key === 'Enter') {
      if (open) {
        e.preventDefault();
        const target = visibleOptions[activeIndex] ?? visibleOptions[0];
        if (target && !target.disabled) {
          commitOption(target);
        }
      }
    } else if (e.key === 'Escape') {
      if (open) {
        e.preventDefault();
        closeDropdown();
      }
    } else if (e.key === 'Tab') {
      if (open) {
        closeDropdown();
      }
    }
  };

  const showClear = !disabled && ((hasTyped && inputText.length > 0) || (clearable && Boolean(value)));
  const effectiveTotal = totalCount ?? (onSearchChange ? options.length : options.length);
  const showMoreFooter =
    !loading &&
    visibleOptions.length > 0 &&
    effectiveTotal > visibleOptions.length &&
    Boolean(moreHintText);

  const heightCls = size === 'sm' ? 'py-1.5 text-xs' : 'py-2 text-sm';

  return (
    <div ref={containerRef} className={`relative ${className}`}>
      <div className="relative flex items-center">
        <Search
          aria-hidden="true"
          className={`pointer-events-none absolute left-3 shrink-0 text-slate-400 ${
            size === 'sm' ? 'h-3.5 w-3.5' : 'h-4 w-4'
          }`}
        />
        <input
          ref={inputRef}
          id={inputId}
          type="text"
          role="combobox"
          autoComplete="off"
          spellCheck={false}
          disabled={disabled}
          required={required && !value}
          aria-label={ariaLabel}
          aria-expanded={open}
          aria-controls={listboxId}
          aria-autocomplete="list"
          aria-activedescendant={
            open && activeIndex >= 0 ? `${listboxId}-opt-${activeIndex}` : undefined
          }
          value={open ? inputText : resolvedSelectedLabel}
          placeholder={placeholder}
          onFocus={openDropdown}
          onClick={openDropdown}
          onChange={handleInputChange}
          onKeyDown={handleKeyDown}
          className={`block w-full rounded-lg border border-slate-300 bg-white pl-9 pr-14 text-slate-900 placeholder:text-slate-400 transition-colors focus:border-blue-600 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100 dark:placeholder:text-slate-500 ${heightCls} ${inputClassName}`}
        />
        <div className="absolute right-1.5 flex items-center gap-0.5">
          {loading && <Loader2 className="h-3.5 w-3.5 animate-spin text-blue-600 dark:text-blue-400" />}
          {showClear && (
            <button
              type="button"
              tabIndex={-1}
              aria-label="Clear selection"
              onMouseDown={(e) => e.preventDefault()}
              onClick={handleClear}
              className="rounded p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
          <button
            type="button"
            tabIndex={-1}
            disabled={disabled}
            aria-label={open ? 'Close options' : 'Open options'}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => {
              if (open) {
                closeDropdown();
              } else {
                inputRef.current?.focus();
                openDropdown();
              }
            }}
            className="rounded p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
          >
            <ChevronDown
              className={`h-3.5 w-3.5 transition-transform duration-150 ${open ? 'rotate-180' : ''}`}
            />
          </button>
        </div>
      </div>

      {open && (
        <div className="absolute left-0 right-0 z-50 mt-1 overflow-hidden rounded-lg border border-slate-200 bg-white shadow-lg dark:border-slate-700 dark:bg-slate-900">
          {loading && visibleOptions.length === 0 ? (
            <div className="flex items-center justify-center gap-2 px-3 py-5 text-xs text-slate-500 dark:text-slate-400">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              <span>{loadingText}</span>
            </div>
          ) : visibleOptions.length === 0 ? (
            <div className="px-3.5 py-5 text-center text-xs text-slate-500 dark:text-slate-400">
              {emptyText}
            </div>
          ) : (
            <ul
              ref={listRef}
              id={listboxId}
              role="listbox"
              className="max-h-64 overflow-y-auto py-1"
            >
              {visibleOptions.map((opt, idx) => {
                const isSelected = opt.value === value;
                const isHighlighted = idx === activeIndex;
                return (
                  <li
                    key={opt.value}
                    id={`${listboxId}-opt-${idx}`}
                    role="option"
                    aria-selected={isSelected}
                    aria-disabled={opt.disabled}
                    onMouseEnter={() => setActiveIndex(idx)}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      commitOption(opt);
                    }}
                    className={`flex cursor-pointer items-start justify-between gap-2 px-3 py-2 text-xs transition-colors ${
                      opt.disabled
                        ? 'cursor-not-allowed opacity-45'
                        : isHighlighted
                          ? 'bg-blue-50 text-blue-950 dark:bg-blue-950/60 dark:text-blue-100'
                          : isSelected
                            ? 'bg-slate-50 text-slate-900 dark:bg-slate-800/60 dark:text-slate-100'
                            : 'text-slate-800 hover:bg-slate-50 dark:text-slate-200 dark:hover:bg-slate-800/40'
                    }`}
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="truncate font-medium">{opt.label}</span>
                        {opt.badge && (
                          <span className="shrink-0 font-mono text-[11px] text-slate-500 dark:text-slate-400">
                            {opt.badge}
                          </span>
                        )}
                      </div>
                      {opt.sublabel && (
                        <div className="mt-0.5 truncate text-[11px] text-slate-500 dark:text-slate-400">
                          {opt.sublabel}
                        </div>
                      )}
                    </div>
                    {isSelected && (
                      <Check className="mt-0.5 h-3.5 w-3.5 shrink-0 text-blue-600 dark:text-blue-400" />
                    )}
                  </li>
                );
              })}
            </ul>
          )}

          {showMoreFooter && moreHintText && (
            <div className="border-t border-slate-100 bg-slate-50/80 px-3 py-1.5 text-[11px] text-slate-500 dark:border-slate-800 dark:bg-slate-950/60 dark:text-slate-400">
              {moreHintText(visibleOptions.length, effectiveTotal)}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
