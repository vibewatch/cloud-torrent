import { t } from './i18n.js';

export interface PromptDialogOptions {
  title: string;
  message?: string;
  placeholder?: string;
  defaultValue?: string;
  inputType?: 'text' | 'password';
  inputMode?: 'text' | 'numeric';
  confirmLabel?: string;
  requiredMessage?: string;
  trigger?: HTMLElement | null;
}

let activeResolver: ((value: string | null) => void) | null = null;
let initialized = false;
let currentRequiredMessage = '';
let lastTrigger: HTMLElement | null = null;

function elements() {
  const dialog = document.getElementById('prompt-dialog') as HTMLDialogElement | null;
  const form = document.getElementById('prompt-form') as HTMLFormElement | null;
  const title = document.getElementById('prompt-title');
  const message = document.getElementById('prompt-message');
  const input = document.getElementById('prompt-input') as HTMLInputElement | null;
  const error = document.getElementById('prompt-error');
  const cancel = document.getElementById('prompt-cancel') as HTMLButtonElement | null;
  const submit = document.getElementById('prompt-submit') as HTMLButtonElement | null;
  return { dialog, form, title, message, input, error, cancel, submit };
}

function finish(value: string | null) {
  const { dialog, input, error } = elements();
  if (dialog?.open) dialog.close();
  if (input) input.value = '';
  if (error) {
    error.textContent = '';
    error.hidden = true;
  }
  const resolve = activeResolver;
  activeResolver = null;
  const trigger = lastTrigger;
  lastTrigger = null;
  if (trigger?.isConnected) trigger.focus({ preventScroll: true });
  resolve?.(value);
}

function ensureBound() {
  if (initialized) return;
  const { dialog, form, input, error, cancel } = elements();
  if (!dialog || !form || !input || !cancel) return;
  initialized = true;

  cancel.addEventListener('click', () => finish(null));
  dialog.addEventListener('cancel', ev => {
    ev.preventDefault();
    finish(null);
  });
  dialog.addEventListener('click', ev => {
    if (ev.target === dialog) finish(null);
  });
  input.addEventListener('input', () => {
    if (error && !error.hidden) {
      error.textContent = '';
      error.hidden = true;
    }
  });
  form.addEventListener('submit', ev => {
    ev.preventDefault();
    const trimmed = input.value.trim();
    if (!trimmed) {
      if (error) {
        error.textContent = currentRequiredMessage || t('Please enter a value.');
        error.hidden = false;
      }
      input.focus();
      return;
    }
    finish(trimmed);
  });
}

export function openPromptDialog(options: PromptDialogOptions): Promise<string | null> {
  ensureBound();
  const { dialog, title, message, input, error, submit } = elements();
  if (!dialog || !title || !message || !input || !submit) {
    return Promise.resolve(null);
  }
  if (activeResolver) finish(null);

  lastTrigger = options.trigger ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null);
  currentRequiredMessage = options.requiredMessage || t('Please enter a value.');
  title.textContent = options.title;
  message.textContent = options.message || '';
  message.hidden = !options.message;
  input.type = options.inputType || 'text';
  input.inputMode = options.inputMode || 'text';
  input.placeholder = options.placeholder || '';
  input.value = options.defaultValue || '';
  input.autocomplete = options.inputType === 'password' ? 'one-time-code' : 'off';
  submit.textContent = options.confirmLabel || t('Confirm');
  if (error) {
    error.textContent = '';
    error.hidden = true;
  }

  return new Promise<string | null>(resolve => {
    activeResolver = resolve;
    if (!dialog.open) dialog.showModal();
    input.focus();
    if (input.value) input.select();
  });
}
