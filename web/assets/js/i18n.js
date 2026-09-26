import chinese from './zh-CN.js';

export const LANGUAGE_KEY = 'cloud-torrent.language';
let current = 'en';
if (typeof window !== 'undefined') {
  try {
    const saved = window.localStorage.getItem(LANGUAGE_KEY);
    current = saved === 'zh-CN' || !saved && window.navigator.language?.startsWith('zh') ? 'zh-CN' : 'en';
  } catch (error) {
    console.warn('Language preference could not be read:', error);
  }
}
export const language = () => current;

export function t(message, ...values) {
  const template = Array.isArray(message) ?
    message.reduce((text, part, index) => text + part + (index < values.length ? `{${index}}` : ''), '') : message;
  const translated = current === 'zh-CN' ? chinese[template] ?? template : template;
  return String(translated).replace(/\{(\d+)\}/g, (match, index) => index < values.length ? String(values[index]) : match);
}

export function initializeLanguage() {
  document.documentElement.lang = current;
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (node.parentElement?.closest('script, style')) continue;
    const text = node.nodeValue, trimmed = text.trim();
    if (Object.hasOwn(chinese, trimmed)) node.nodeValue = text.replace(trimmed, t(trimmed));
  }
  for (const element of document.querySelectorAll('[aria-label], [title], [placeholder], optgroup[label]')) {
    for (const attribute of ['aria-label', 'title', 'placeholder', 'label']) {
      if (element.hasAttribute(attribute)) element.setAttribute(attribute, t(element.getAttribute(attribute)));
    }
  }
  const control = document.getElementById('language-select');
  control.value = current;
  control.addEventListener('change', () => {
    if (!document.dispatchEvent(new Event('before-language-change', { cancelable: true }))) {
      control.value = current;
      control.dispatchEvent(new Event('custom-select-sync'));
      return;
    }
    try {
      localStorage.setItem(LANGUAGE_KEY, control.value);
      location.reload();
    } catch (error) {
      control.value = current;
      control.dispatchEvent(new Event('custom-select-sync'));
      document.dispatchEvent(new CustomEvent('player-notice', { detail: t('Language preference could not be saved.') }));
      console.error('Language preference could not be saved:', error);
    }
  });
}
