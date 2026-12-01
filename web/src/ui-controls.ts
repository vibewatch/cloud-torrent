import { t } from './i18n.js';
import { element } from './dom.js';

const selectInstances = new WeakMap<HTMLSelectElement, CustomSelect>();
const liveSelects = new Set<CustomSelect>();
let openSelect: CustomSelect | null = null;

export function positionPopover(panel: HTMLElement, anchor: Element, {
  align = 'end', prefer = 'above', maxHeight = 420, maxWidth = Infinity,
}: { align?: 'start' | 'center' | 'end'; prefer?: 'above' | 'below'; maxHeight?: number; maxWidth?: number } = {}): void {
  const gap = 8, bounds = anchor.getBoundingClientRect(), viewport = window.visualViewport;
  const left = (viewport?.offsetLeft || 0) + gap, top = (viewport?.offsetTop || 0) + gap;
  const right = left + (viewport?.width || document.documentElement.clientWidth) - gap * 2;
  const bottom = top + (viewport?.height || innerHeight) - gap * 2;
  panel.style.width = 'max-content';
  panel.style.minWidth = '0';
  panel.style.maxWidth = `${Math.max(0, Math.min(maxWidth, right - left))}px`;
  const above = Math.max(0, Math.min(bottom, bounds.top - gap) - top);
  const below = Math.max(0, bottom - Math.max(top, bounds.bottom + gap));
  const desired = Math.min(maxHeight, panel.scrollHeight + panel.offsetHeight - panel.clientHeight);
  const up = prefer === 'above' ?
    above >= desired || below < desired && above >= below :
    below < desired && (above >= desired || above > below);
  panel.style.maxHeight = `${Math.min(maxHeight, up ? above : below)}px`;
  const width = panel.offsetWidth, height = panel.offsetHeight;
  panel.dataset.placement = up ? 'top' : 'bottom';
  const x = align === 'start' ? bounds.left : align === 'center' ? bounds.left + (bounds.width - width) / 2 : bounds.right - width;
  const y = up ? bounds.top - height - gap : bounds.bottom + gap;
  panel.style.left = `${Math.max(left, Math.min(x, right - width))}px`;
  panel.style.top = `${Math.max(top, Math.min(y, bottom - height))}px`;
}

export function initializeActionMenus(container: HTMLElement): { close(): void; position(): void } {
  const menus = () => container.querySelectorAll<HTMLElement>('.file-action-list:popover-open');
  const close = () => { for (const menu of menus()) menu.hidePopover(); };
  const position = () => {
    for (const menu of menus()) {
      if (menu.previousElementSibling instanceof HTMLElement) positionPopover(menu, menu.previousElementSibling);
    }
  };
  container.addEventListener('toggle', event => {
    if (!(event.target instanceof HTMLElement) || !event.target.matches('.file-action-list')) return;
    const anchor = event.target.previousElementSibling;
    if (anchor instanceof HTMLElement) anchor.setAttribute('aria-expanded', String(event.newState === 'open'));
    if (event.newState !== 'open') return;
    position();
    event.target.querySelector<HTMLElement>('[role="menuitem"]:not(:disabled)')?.focus({ preventScroll: true });
  }, true);
  container.addEventListener('keydown', event => {
    if (!(event.target instanceof Element)) return;
    const menu = event.target.closest<HTMLElement>('.file-action-list');
    if (!menu) return;
    const controls = [...menu.querySelectorAll<HTMLElement>('[role="menuitem"]:not(:disabled)')];
    const index = controls.findIndex(control => control === document.activeElement);
    if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
      event.preventDefault();
      const next = event.key === 'Home' ? 0 : event.key === 'End' ? controls.length - 1 :
        (index + (event.key === 'ArrowDown' ? 1 : -1) + controls.length) % controls.length;
      controls[next]?.focus();
    } else if (event.key === 'Escape' || event.key === 'Tab') {
      if (event.key === 'Escape') event.preventDefault();
      menu.hidePopover();
      if (menu.previousElementSibling instanceof HTMLElement) menu.previousElementSibling.focus({ preventScroll: true });
    }
  });
  container.addEventListener('click', event => {
    if (event.target instanceof Element && event.target.closest('.file-action-list [role="menuitem"]')) close();
  });
  window.addEventListener('resize', position);
  document.addEventListener('scroll', position, { capture: true, passive: true });
  window.visualViewport?.addEventListener('resize', position);
  window.visualViewport?.addEventListener('scroll', position);
  return { close, position };
}

function selectLabel(select: HTMLSelectElement): string {
  const ariaLabel = select.getAttribute('aria-label');
  if (ariaLabel) return ariaLabel;
  const label = select.labels?.[0];
  if (!label) return t('Select');
  const copy = label.cloneNode(true);
  if (!(copy instanceof Element)) return t('Select');
  for (const control of copy.querySelectorAll('select, input, button')) control.remove();
  return copy.textContent?.trim() || t('Select');
}

function optionDisabled(option: HTMLOptionElement): boolean {
  return option.disabled || option.parentElement instanceof HTMLOptGroupElement && option.parentElement.disabled;
}

function enabledOptions(select: HTMLSelectElement): HTMLOptionElement[] {
  return [...select.options].filter(option => !optionDisabled(option) && !option.hidden);
}

class CustomSelect {
  readonly select: HTMLSelectElement;
  readonly label: string;
  readonly id: string;
  readonly wrapper: HTMLElement;
  readonly button: HTMLButtonElement;
  readonly value: HTMLSpanElement;
  readonly list: HTMLDivElement;
  readonly resizeObserver: ResizeObserver;
  readonly observer: MutationObserver;
  private readonly ownsWrapper: boolean;
  private readonly syncListener = (): void => this.sync();
  private readonly focusListener = (): void => this.button.focus({ preventScroll: true });
  private readonly clickListener = (event: MouseEvent): void => {
    event.preventDefault();
    if (this.button.disabled) return;
    this.focusListener();
    this.toggle();
  };
  active = 0;
  private activeOption?: HTMLOptionElement;
  query = '';
  queryTimer: ReturnType<typeof setTimeout> | undefined;

  constructor(select: HTMLSelectElement) {
    this.select = select;
    this.label = selectLabel(select);
    this.id = `custom-${select.id || Math.random().toString(36).slice(2)}`;
    const host = select.parentElement;
    this.ownsWrapper = !host?.classList.contains('custom-select');
    this.wrapper = !this.ownsWrapper && host ? host : element('span', { class: 'custom-select' });
    this.value = element('span', { class: 'custom-select-value' });
    this.button = element('button', {
      type: 'button', class: 'custom-select-button', role: 'combobox',
      'aria-haspopup': 'listbox', 'aria-expanded': 'false', 'aria-controls': `${this.id}-list`,
    }, this.value, element('span', { class: 'custom-select-chevron', 'aria-hidden': 'true' }));
    this.list = element('div', {
      id: `${this.id}-list`, class: `custom-select-list${select.closest('.player-panel') ? ' dark' : ''}`,
      role: 'listbox',
    });
    this.list.popover = 'manual';
    this.list.hidden = true;
    // Never move a React-owned select; use its stable shell or an owned sibling.
    if (this.ownsWrapper) select.after(this.wrapper);
    this.wrapper.append(this.button);
    document.body.append(this.list);
    select.classList.add('custom-select-native');
    select.tabIndex = -1;
    select.setAttribute('aria-hidden', 'true');
    this.button.addEventListener('click', event => { event.preventDefault(); this.toggle(); });
    this.button.addEventListener('keydown', event => this.keydown(event));
    this.list.addEventListener('pointerdown', event => event.preventDefault());
    this.list.addEventListener('click', event => {
      const option = event.target instanceof Element ?
        event.target.closest<HTMLElement>('[role="option"]:not([aria-disabled="true"])') : null;
      if (option) this.choose(Number(option.dataset.index));
    });
    select.addEventListener('change', this.syncListener);
    select.addEventListener('custom-select-sync', this.syncListener);
    select.addEventListener('focus', this.focusListener);
    select.addEventListener('click', this.clickListener);
    this.resizeObserver = new ResizeObserver(() => { if (openSelect === this) this.position(); });
    this.resizeObserver.observe(this.button);
    this.resizeObserver.observe(this.list);
    this.observer = new MutationObserver(this.syncListener);
    this.observer.observe(select, {
      childList: true, subtree: true, attributes: true,
      attributeFilter: ['disabled', 'label', 'selected', 'hidden'],
    });
    const fieldset = select.closest('fieldset');
    if (fieldset) this.observer.observe(fieldset, { attributes: true, attributeFilter: ['disabled'] });
    liveSelects.add(this);
    this.sync();
  }

  destroy(): void {
    this.close();
    clearTimeout(this.queryTimer);
    this.resizeObserver.disconnect();
    this.observer.disconnect();
    this.select.removeEventListener('change', this.syncListener);
    this.select.removeEventListener('custom-select-sync', this.syncListener);
    this.select.removeEventListener('focus', this.focusListener);
    this.select.removeEventListener('click', this.clickListener);
    this.button.remove();
    if (this.ownsWrapper) this.wrapper.remove();
    this.list.remove();
    liveSelects.delete(this);
    selectInstances.delete(this.select);
  }

  restoreBoundary(): void {
    if (this.ownsWrapper && this.wrapper.previousElementSibling !== this.select) this.select.after(this.wrapper);
    if (this.button.parentElement !== this.wrapper) this.wrapper.append(this.button);
  }

  sync(): void {
    const selected = this.select.selectedOptions[0] || this.select.options[0];
    const disabled = this.select.matches(':disabled');
    this.value.textContent = selected?.textContent || '';
    this.button.disabled = disabled;
    this.button.setAttribute('aria-label', `${this.label}: ${this.value.textContent}`);
    const describedBy = this.select.getAttribute('aria-describedby');
    if (describedBy) this.button.setAttribute('aria-describedby', describedBy);
    else this.button.removeAttribute('aria-describedby');
    this.renderOptions(openSelect === this);
    if (disabled && openSelect === this) this.close();
    else if (openSelect === this) this.position();
  }

  renderOptions(preserveActive = false): void {
    const active = preserveActive && this.activeOption?.isConnected && !optionDisabled(this.activeOption) && !this.activeOption.hidden ?
      [...this.select.options].indexOf(this.activeOption) : -1;
    const fragment = document.createDocumentFragment();
    let group: string | undefined;
    [...this.select.options].forEach((option, index) => {
      const groupLabel = option.parentElement instanceof HTMLOptGroupElement ? option.parentElement.label : '';
      if (groupLabel !== group) {
        group = groupLabel;
        if (group) fragment.append(element('div', { class: 'custom-select-group' }, group));
      }
      const choice = element('div', {
        id: `${this.id}-option-${index}`, class: 'custom-select-option', role: 'option',
        'aria-selected': String(option.selected), 'aria-disabled': String(optionDisabled(option)),
        'data-index': String(index),
      }, option.textContent || '');
      if (option.hidden) choice.hidden = true;
      fragment.append(choice);
    });
    this.list.replaceChildren(fragment);
    const selected = this.list.querySelector<HTMLElement>(`[data-index="${this.select.selectedIndex}"]:not([aria-disabled="true"]):not([hidden])`);
    const firstEnabled = this.list.querySelector<HTMLElement>('[role="option"]:not([aria-disabled="true"]):not([hidden])');
    this.active = active >= 0 ? active : Number((selected || firstEnabled)?.dataset.index ?? 0);
    this.highlight();
  }

  position(): void {
    if (!this.button.isConnected || !this.button.getClientRects().length) { this.close(); return; }
    const inPlayer = Boolean(this.select.closest('.player-panel'));
    positionPopover(this.list, this.button, inPlayer ?
      { align: 'center', prefer: 'above', maxHeight: 280 } :
      { align: 'start', prefer: 'below', maxHeight: 320 });
  }

  open(): void {
    if (this.button.disabled) return;
    openSelect?.close();
    openSelect = this;
    this.renderOptions();
    const host = this.select.closest('[popover], dialog[open]') || document.fullscreenElement || document.body;
    if (this.list.parentElement !== host) host.append(this.list);
    this.list.hidden = false;
    this.list.showPopover();
    this.button.setAttribute('aria-expanded', 'true');
    this.position();
    this.highlight(true);
  }

  close(): void {
    if (this.list.matches(':popover-open')) this.list.hidePopover();
    this.list.hidden = true;
    this.button.setAttribute('aria-expanded', 'false');
    this.button.removeAttribute('aria-activedescendant');
    if (openSelect === this) openSelect = null;
  }

  toggle(): void { if (openSelect === this) this.close(); else this.open(); }

  highlight(scroll = false): void {
    const choices = [...this.list.querySelectorAll<HTMLElement>('[role="option"]')];
    choices.forEach((choice, index) => choice.classList.toggle('active', index === this.active));
    if (openSelect !== this) { this.button.removeAttribute('aria-activedescendant'); return; }
    const active = choices[this.active];
    if (!active || active.getAttribute('aria-disabled') === 'true' || active.hidden) {
      this.activeOption = undefined;
      this.button.removeAttribute('aria-activedescendant');
      return;
    }
    this.activeOption = this.select.options[this.active];
    this.button.setAttribute('aria-activedescendant', active.id);
    if (scroll) active.scrollIntoView({ block: 'nearest' });
  }

  move(direction: number): void {
    const choices = [...this.list.querySelectorAll<HTMLElement>('[role="option"]')];
    let index = this.active;
    for (let count = 0; count < choices.length; count++) {
      index = (index + direction + choices.length) % choices.length;
      const choice = choices[index];
      if (!choice.hidden && choice.getAttribute('aria-disabled') !== 'true') {
        this.active = index; this.highlight(true); return;
      }
    }
  }

  choose(index: number): void {
    const option = this.select.options[index];
    if (!option || optionDisabled(option) || option.hidden) return;
    const changed = this.select.selectedIndex !== index;
    this.select.selectedIndex = index;
    this.sync();
    this.close();
    this.button.focus({ preventScroll: true });
    if (changed) {
      this.select.dispatchEvent(new Event('input', { bubbles: true }));
      this.select.dispatchEvent(new Event('change', { bubbles: true }));
    }
  }

  keydown(event: KeyboardEvent): void {
    if (event.key === 'Escape') {
      if (openSelect === this) { event.preventDefault(); event.stopPropagation(); this.close(); }
      return;
    }
    if (event.key === 'Tab') { this.close(); return; }
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      if (openSelect !== this) this.open(); else this.move(event.key === 'ArrowDown' ? 1 : -1);
      return;
    }
    if (openSelect === this && (event.key === 'Home' || event.key === 'End')) {
      event.preventDefault();
      const available = enabledOptions(this.select);
      const option = event.key === 'Home' ? available[0] : available.at(-1);
      if (option) { this.active = [...this.select.options].indexOf(option); this.highlight(true); }
      return;
    }
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      if (openSelect === this) this.choose(this.active); else this.open();
      return;
    }
    if (event.key.length === 1 && !event.ctrlKey && !event.metaKey && !event.altKey) {
      this.query = `${this.query}${event.key}`.toLowerCase();
      clearTimeout(this.queryTimer);
      this.queryTimer = setTimeout(() => { this.query = ''; }, 600);
      const match = [...this.select.options].findIndex(option => !optionDisabled(option) && !option.hidden &&
        (option.textContent || '').trim().toLowerCase().startsWith(this.query));
      if (match >= 0) {
        if (openSelect !== this) this.open();
        this.active = match;
        this.highlight(true);
      }
    }
  }
}

let tooltip: HTMLDivElement;
let tooltipTarget: HTMLElement | null = null;
let tooltipTimer: ReturnType<typeof setTimeout> | undefined;

function prepareTooltip(target: HTMLElement): void {
  const title = target.getAttribute('title');
  if (title == null) return;
  target.removeAttribute('title');
  if (!title.trim()) {
    target.removeAttribute('data-tooltip');
    if (target === tooltipTarget) hideTooltip();
    return;
  }
  target.dataset.tooltip = title;
  if (target === tooltipTarget) tooltip.textContent = title;
  if (!target.getAttribute('aria-label') && !target.textContent?.trim() &&
      (target.matches('button, a, input') || target.getAttribute('role') === 'button')) {
    target.setAttribute('aria-label', title);
  }
}

function prepareTree(root: Node): void {
  if (!(root instanceof Element)) return;
  if (root instanceof HTMLSelectElement && !selectInstances.has(root)) selectInstances.set(root, new CustomSelect(root));
  if (root instanceof HTMLElement && root.hasAttribute('title')) prepareTooltip(root);
  for (const select of root.querySelectorAll('select')) {
    if (!selectInstances.has(select)) selectInstances.set(select, new CustomSelect(select));
  }
  for (const target of root.querySelectorAll<HTMLElement>('[title]')) prepareTooltip(target);
}

function positionTooltip(): void {
  if (!tooltipTarget || tooltip.hidden) return;
  const bounds = tooltipTarget.getBoundingClientRect(), tip = tooltip.getBoundingClientRect();
  const top = bounds.top >= tip.height + 12 ? bounds.top - tip.height - 8 : bounds.bottom + 8;
  tooltip.style.top = `${Math.max(6, Math.min(top, innerHeight - tip.height - 6))}px`;
  tooltip.style.left = `${Math.max(6, Math.min(bounds.left + bounds.width / 2 - tip.width / 2, innerWidth - tip.width - 6))}px`;
}

function showTooltip(target: HTMLElement, delay: number): void {
  clearTimeout(tooltipTimer);
  tooltipTimer = setTimeout(() => {
    if (!target.isConnected || !target.dataset.tooltip) return;
    if (tooltipTarget && tooltipTarget !== target) hideTooltip();
    tooltipTarget = target;
    const host = target.closest('dialog[open]') || (document.fullscreenElement?.contains(target) ? document.fullscreenElement : document.body);
    if (tooltip.parentElement !== host) host.append(tooltip);
    tooltip.textContent = target.dataset.tooltip;
    tooltip.hidden = false;
    const describedBy = new Set((target.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean));
    describedBy.add(tooltip.id);
    target.setAttribute('aria-describedby', [...describedBy].join(' '));
    positionTooltip();
  }, delay);
}

function hideTooltip(target = tooltipTarget): void {
  clearTimeout(tooltipTimer);
  if (target) {
    const ids = (target.getAttribute('aria-describedby') || '').split(/\s+/).filter(id => id && id !== tooltip.id);
    if (ids.length) target.setAttribute('aria-describedby', ids.join(' ')); else target.removeAttribute('aria-describedby');
  }
  tooltip.hidden = true;
  tooltipTarget = null;
}

export function enhanceUIControls(): void {
  tooltip = element('div', { id: 'custom-tooltip', class: 'custom-tooltip', role: 'tooltip' });
  tooltip.hidden = true;
  document.body.append(tooltip);
  prepareTree(document.documentElement);
  new MutationObserver(mutations => {
    for (const mutation of mutations) {
      if (mutation.type === 'attributes' && mutation.target instanceof HTMLElement) prepareTooltip(mutation.target);
      for (const node of mutation.addedNodes) prepareTree(node);
      for (const node of mutation.removedNodes) {
        if (tooltipTarget && (node === tooltipTarget || node.contains(tooltipTarget))) hideTooltip();
      }
    }
    for (const instance of liveSelects) {
      if (!instance.select.isConnected) instance.destroy();
      else instance.restoreBoundary();
    }
  }).observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ['title'] });
  document.addEventListener('pointerover', event => {
    const target = event.target instanceof Element ? event.target.closest<HTMLElement>('[data-tooltip]') : null;
    if (target) showTooltip(target, 350);
  });
  document.addEventListener('pointerout', event => {
    if (tooltipTarget && (!(event.relatedTarget instanceof Node) || !tooltipTarget.contains(event.relatedTarget))) hideTooltip();
    else if (!tooltipTarget) clearTimeout(tooltipTimer);
  });
  document.addEventListener('focusin', event => {
    if (openSelect && event.target instanceof Node && !openSelect.wrapper.contains(event.target) && !openSelect.list.contains(event.target)) openSelect.close();
    const target = event.target instanceof Element ? event.target.closest<HTMLElement>('[data-tooltip]') : null;
    if (target) showTooltip(target, 120);
  });
  document.addEventListener('focusout', event => {
    if (tooltipTarget && (!(event.relatedTarget instanceof Node) || !tooltipTarget.contains(event.relatedTarget))) hideTooltip();
    else clearTimeout(tooltipTimer);
  });
  document.addEventListener('pointerdown', () => hideTooltip());
  document.addEventListener('keydown', event => { if (event.key === 'Escape') hideTooltip(); });
  document.addEventListener('pointerdown', event => {
    if (openSelect && event.target instanceof Node && !openSelect.wrapper.contains(event.target) && !openSelect.list.contains(event.target)) openSelect.close();
  });
  addEventListener('resize', () => { openSelect?.position(); positionTooltip(); });
  addEventListener('scroll', () => { openSelect?.position(); hideTooltip(); }, true);
  window.visualViewport?.addEventListener('resize', () => { openSelect?.position(); hideTooltip(); });
  window.visualViewport?.addEventListener('scroll', () => { openSelect?.position(); hideTooltip(); });
  document.addEventListener('fullscreenchange', () => { openSelect?.close(); hideTooltip(); });
  document.addEventListener('toggle', event => {
    if (event instanceof ToggleEvent && event.newState === 'closed' && openSelect &&
      event.target instanceof Node && event.target.contains(openSelect.select)) openSelect.close();
  }, true);
  document.addEventListener('cancel', event => {
    if (openSelect && event.target instanceof HTMLDialogElement && event.target.contains(openSelect.select)) {
      event.preventDefault();
      openSelect.close();
    }
  }, true);
  document.addEventListener('close', event => {
    if (openSelect && event.target instanceof HTMLDialogElement && event.target.contains(openSelect.select)) openSelect.close();
  }, true);
}
