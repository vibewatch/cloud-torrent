import { t } from './i18n.js';
import { actionIcon } from './icons.js';
import { renderInto } from './render.js';

export const SEARCH_HISTORY_LIMIT = 8;

export interface SearchHistoryStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

function defaultStorage(): SearchHistoryStorage | null {
  try {
    return typeof localStorage !== 'undefined' ? localStorage : null;
  } catch {
    return null;
  }
}

export function loadSearchHistory(key: string, storage: SearchHistoryStorage | null = defaultStorage()): string[] {
  if (!storage) return [];
  try {
    const raw = storage.getItem(key);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const item of parsed) {
      if (typeof item !== 'string') continue;
      const clean = item.trim();
      if (clean.length < 2 || clean.length > 200) continue;
      const fold = clean.toLowerCase();
      if (seen.has(fold)) continue;
      seen.add(fold);
      out.push(clean);
      if (out.length >= SEARCH_HISTORY_LIMIT) break;
    }
    return out;
  } catch {
    return [];
  }
}

export function saveSearchHistory(key: string, items: string[], storage: SearchHistoryStorage | null = defaultStorage()): string[] {
  const next = items.slice(0, SEARCH_HISTORY_LIMIT);
  if (storage) {
    try {
      if (next.length) storage.setItem(key, JSON.stringify(next));
      else storage.removeItem(key);
    } catch { /* ignore storage quota or privacy-mode errors */ }
  }
  return next;
}

export function recordSearchHistory(key: string, query: string, storage: SearchHistoryStorage | null = defaultStorage()): string[] {
  const clean = query.trim();
  const current = loadSearchHistory(key, storage);
  if (clean.length < 2 || clean.length > 200) return current;
  const fold = clean.toLowerCase();
  const next = [clean, ...current.filter(item => item.toLowerCase() !== fold)].slice(0, SEARCH_HISTORY_LIMIT);
  return saveSearchHistory(key, next, storage);
}

export function removeSearchHistoryItem(key: string, term: string, storage: SearchHistoryStorage | null = defaultStorage()): string[] {
  const fold = term.trim().toLowerCase();
  const next = loadSearchHistory(key, storage).filter(item => item.toLowerCase() !== fold);
  return saveSearchHistory(key, next, storage);
}

export function clearSearchHistory(key: string, storage: SearchHistoryStorage | null = defaultStorage()): string[] {
  return saveSearchHistory(key, [], storage);
}

export function filterSearchHistory(items: readonly string[], rawQuery: string): string[] {
  const query = rawQuery.trim().toLowerCase();
  if (!query) return [...items];
  const prefix: string[] = [];
  const contains: string[] = [];
  for (const item of items) {
    const fold = item.toLowerCase();
    if (fold === query) continue;
    if (fold.startsWith(query)) prefix.push(item);
    else if (fold.includes(query)) contains.push(item);
  }
  return [...prefix, ...contains];
}

function renderHighlightedTerm(term: string, rawQuery: string) {
  const query = rawQuery.trim();
  if (!query) return term;
  const index = term.toLowerCase().indexOf(query.toLowerCase());
  if (index < 0) return term;
  return (
    <>
      {term.slice(0, index)}
      <mark className="search-history-match">{term.slice(index, index + query.length)}</mark>
      {term.slice(index + query.length)}
    </>
  );
}

export interface SearchHistoryOptions {
  storageKey: string;
  recordOnCommit?: boolean;
  onSelect?: (term: string) => void;
  onChange?: (items: string[]) => void;
}

export interface SearchHistoryHandle {
  items(): string[];
  record(query: string): string[];
  remove(term: string): string[];
  clear(): string[];
  refresh(): void;
  close(): void;
}

let activeDropdown: SearchHistoryDropdown | null = null;
let menuCounter = 0;

class SearchHistoryDropdown implements SearchHistoryHandle {
  private readonly input: HTMLInputElement;
  private readonly storageKey: string;
  private readonly recordOnCommit: boolean;
  private readonly onSelect?: (term: string) => void;
  private readonly onChange?: (items: string[]) => void;
  private readonly menu: HTMLDivElement;
  private readonly menuId: string;
  private entries: string[] = [];
  private filtered: string[] = [];
  private activeIndex = -1;
  private isOpen = false;
  private settleTimer: ReturnType<typeof setTimeout> | undefined;

  constructor(input: HTMLInputElement, options: SearchHistoryOptions) {
    this.input = input;
    this.storageKey = options.storageKey;
    this.recordOnCommit = Boolean(options.recordOnCommit);
    this.onSelect = options.onSelect;
    this.onChange = options.onChange;
    this.menuId = `${input.id || `search-field-${++menuCounter}`}-history-menu`;

    this.input.setAttribute('autocomplete', 'off');
    this.input.setAttribute('aria-autocomplete', 'list');
    this.input.setAttribute('aria-haspopup', 'listbox');
    this.input.setAttribute('aria-expanded', 'false');
    this.input.setAttribute('aria-controls', this.menuId);

    this.menu = document.createElement('div');
    this.menu.id = this.menuId;
    this.menu.className = 'search-history-menu';
    this.menu.setAttribute('role', 'listbox');
    this.menu.setAttribute('aria-label', t('Recent searches'));
    this.menu.hidden = true;
    document.body.appendChild(this.menu);

    this.entries = loadSearchHistory(this.storageKey);
    this.bindEvents();
  }

  items(): string[] {
    return [...this.entries];
  }

  record(query: string): string[] {
    this.entries = recordSearchHistory(this.storageKey, query);
    this.onChange?.(this.items());
    if (this.isOpen) this.updateOpenMenu();
    return this.items();
  }

  remove(term: string): string[] {
    this.entries = removeSearchHistoryItem(this.storageKey, term);
    this.onChange?.(this.items());
    if (this.isOpen) this.updateOpenMenu();
    return this.items();
  }

  clear(): string[] {
    this.entries = clearSearchHistory(this.storageKey);
    this.onChange?.([]);
    this.close();
    return [];
  }

  refresh(): void {
    this.entries = loadSearchHistory(this.storageKey);
    if (this.isOpen) this.updateOpenMenu();
  }

  close(): void {
    if (!this.isOpen) return;
    this.isOpen = false;
    this.activeIndex = -1;
    this.menu.hidden = true;
    this.input.setAttribute('aria-expanded', 'false');
    this.input.removeAttribute('aria-activedescendant');
    if (activeDropdown === this) activeDropdown = null;
  }

  private open(): void {
    if (this.input.disabled || this.input.readOnly) return;
    this.entries = loadSearchHistory(this.storageKey);
    this.filtered = filterSearchHistory(this.entries, this.input.value);
    if (!this.filtered.length) {
      this.close();
      return;
    }
    if (activeDropdown && activeDropdown !== this) activeDropdown.close();
    activeDropdown = this;
    this.isOpen = true;
    this.activeIndex = -1;
    this.input.setAttribute('aria-expanded', 'true');
    this.renderMenu();
    this.menu.hidden = false;
    this.position();
  }

  private updateOpenMenu(): void {
    this.filtered = filterSearchHistory(this.entries, this.input.value);
    if (!this.filtered.length) {
      this.close();
      return;
    }
    if (this.activeIndex >= this.filtered.length) this.activeIndex = this.filtered.length - 1;
    this.renderMenu();
    this.position();
  }

  private position(): void {
    if (!this.isOpen) return;
    const bounds = this.input.getBoundingClientRect();
    const viewport = window.visualViewport;
    const vpLeft = (viewport?.offsetLeft || 0) + 8;
    const vpTop = (viewport?.offsetTop || 0) + 8;
    const vpWidth = (viewport?.width || document.documentElement.clientWidth) - 16;
    const vpHeight = (viewport?.height || innerHeight) - 16;
    if (bounds.width <= 0 || bounds.height <= 0 || bounds.bottom < vpTop || bounds.top > vpTop + vpHeight) {
      this.close();
      return;
    }
    const gap = 6;
    const maxWidth = Math.max(0, vpWidth);
    const width = Math.min(maxWidth, Math.max(bounds.width, 220));
    this.menu.style.width = `${width}px`;
    const above = Math.max(0, bounds.top - gap - vpTop);
    const below = Math.max(0, vpTop + vpHeight - (bounds.bottom + gap));
    const maxHeight = Math.min(320, Math.max(above, below));
    const desired = Math.min(320, this.menu.scrollHeight + this.menu.offsetHeight - this.menu.clientHeight);
    const openUp = below < desired && above > below;
    this.menu.style.maxHeight = `${Math.min(maxHeight, openUp ? above : below)}px`;
    const height = this.menu.offsetHeight;
    const x = Math.max(vpLeft, Math.min(bounds.left, vpLeft + vpWidth - width));
    const y = openUp ? Math.max(vpTop, bounds.top - height - gap) : Math.min(vpTop + vpHeight - height, bounds.bottom + gap);
    this.menu.style.left = `${x}px`;
    this.menu.style.top = `${y}px`;
    this.menu.dataset.placement = openUp ? 'top' : 'bottom';
  }

  private select(term: string): void {
    clearTimeout(this.settleTimer);
    this.input.value = term;
    this.entries = recordSearchHistory(this.storageKey, term);
    this.onChange?.(this.items());
    this.close();
    if (this.onSelect) {
      this.onSelect(term);
    } else {
      this.input.dispatchEvent(new Event('input', { bubbles: true }));
    }
  }

  private scheduleCommitRecord(): void {
    if (!this.recordOnCommit) return;
    clearTimeout(this.settleTimer);
    const value = this.input.value.trim();
    if (value.length < 2) return;
    this.settleTimer = setTimeout(() => {
      if (this.input.value.trim() === value) this.record(value);
    }, 1400);
  }

  private renderMenu(): void {
    const query = this.input.value;
    this.menu.setAttribute('aria-label', t('Recent searches'));
    if (this.activeIndex >= 0 && this.activeIndex < this.filtered.length) {
      this.input.setAttribute('aria-activedescendant', `${this.menuId}-opt-${this.activeIndex}`);
    } else {
      this.input.removeAttribute('aria-activedescendant');
    }
    renderInto(this.menu, (
      <>
        <div className="search-history-menu-head">
          <span className="search-history-menu-title">{t('Recent searches')}</span>
          <button
            type="button"
            className="text-button search-history-clear"
            data-history-clear="1"
            aria-label={t('Clear recent searches')}
          >
            {t('Clear')}
          </button>
        </div>
        <div className="search-history-menu-list">
          {this.filtered.map((term, index) => {
            const active = index === this.activeIndex;
            return (
              <div
                key={term}
                id={`${this.menuId}-opt-${index}`}
                className={active ? 'search-history-option active' : 'search-history-option'}
                role="option"
                aria-selected={active ? 'true' : 'false'}
                data-history-index={String(index)}
                data-history-value={term}
              >
                <span className="search-history-option-icon" aria-hidden="true">{actionIcon('clock')}</span>
                <span className="search-history-option-text">{renderHighlightedTerm(term, query)}</span>
                <button
                  type="button"
                  className="icon-button small secondary search-history-remove"
                  tabIndex={-1}
                  data-history-remove={term}
                  aria-label={t('Remove “{0}” from recent searches', term)}
                  title={t('Remove')}
                >
                  {actionIcon('close')}
                </button>
              </div>
            );
          })}
        </div>
      </>
    ));
  }

  private bindEvents(): void {
    this.input.addEventListener('focus', () => this.open());
    this.input.addEventListener('click', () => {
      if (!this.isOpen) this.open();
    });
    this.input.addEventListener('input', () => {
      this.scheduleCommitRecord();
      if (document.activeElement === this.input) {
        if (this.isOpen) this.updateOpenMenu();
        else this.open();
      }
    });
    this.input.addEventListener('blur', () => {
      if (this.recordOnCommit && this.input.value.trim().length >= 2) {
        clearTimeout(this.settleTimer);
        this.record(this.input.value);
      }
      this.close();
    });
    this.input.addEventListener('keydown', event => {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        if (!this.isOpen) {
          this.open();
          if (!this.isOpen) return;
        }
        event.preventDefault();
        const count = this.filtered.length;
        if (!count) return;
        this.activeIndex = event.key === 'ArrowDown'
          ? (this.activeIndex + 1) % count
          : (this.activeIndex <= 0 ? count - 1 : this.activeIndex - 1);
        this.renderMenu();
        this.menu.querySelector<HTMLElement>(`#${CSS.escape(`${this.menuId}-opt-${this.activeIndex}`)}`)?.scrollIntoView({ block: 'nearest' });
        return;
      }
      if (event.key === 'Enter') {
        if (this.isOpen && this.activeIndex >= 0 && this.activeIndex < this.filtered.length) {
          event.preventDefault();
          this.select(this.filtered[this.activeIndex]);
          return;
        }
        if (this.recordOnCommit && this.input.value.trim().length >= 2) {
          clearTimeout(this.settleTimer);
          this.record(this.input.value);
        }
        this.close();
        return;
      }
      if (event.key === 'Escape' && this.isOpen) {
        event.preventDefault();
        event.stopPropagation();
        this.close();
        return;
      }
      if (event.key === 'Tab') {
        this.close();
      }
    });

    this.menu.addEventListener('mousedown', event => {
      event.preventDefault();
    });
    this.menu.addEventListener('mousemove', event => {
      const option = (event.target as Element | null)?.closest<HTMLElement>('[data-history-index]');
      if (!option) return;
      const idx = Number(option.dataset.historyIndex);
      if (Number.isInteger(idx) && idx !== this.activeIndex && idx >= 0 && idx < this.filtered.length) {
        this.activeIndex = idx;
        this.renderMenu();
      }
    });
    this.menu.addEventListener('click', event => {
      const target = event.target as Element | null;
      const clearBtn = target?.closest<HTMLElement>('[data-history-clear]');
      if (clearBtn) {
        this.clear();
        return;
      }
      const removeBtn = target?.closest<HTMLElement>('[data-history-remove]');
      if (removeBtn?.dataset.historyRemove) {
        this.remove(removeBtn.dataset.historyRemove);
        return;
      }
      const option = target?.closest<HTMLElement>('[data-history-value]');
      if (option?.dataset.historyValue) {
        this.select(option.dataset.historyValue);
      }
    });

    document.addEventListener('mousedown', event => {
      if (!this.isOpen) return;
      const target = event.target as Node | null;
      if (target && (target === this.input || this.menu.contains(target))) return;
      this.close();
    });

    const reposition = () => { if (this.isOpen) this.position(); };
    window.addEventListener('resize', reposition);
    document.addEventListener('scroll', reposition, { capture: true, passive: true });
    window.visualViewport?.addEventListener('resize', reposition);
    window.visualViewport?.addEventListener('scroll', reposition);
  }
}

export function attachSearchHistory(input: HTMLInputElement, options: SearchHistoryOptions): SearchHistoryHandle {
  return new SearchHistoryDropdown(input, options);
}
