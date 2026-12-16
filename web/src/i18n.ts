import chinese from './zh-CN.js';

export const LANGUAGE_KEY = 'cloud-torrent.language';
export type Language = 'en' | 'zh-CN';
let current: Language = 'en';
if (typeof window !== 'undefined') {
  try {
    const saved = window.localStorage.getItem(LANGUAGE_KEY);
    current = saved === 'zh-CN' || !saved && window.navigator.language?.startsWith('zh') ? 'zh-CN' : 'en';
  } catch (error) {
    console.warn('Language preference could not be read:', error);
  }
}
export const language = () => current;

const dynamicZhPatterns: ReadonlyArray<[RegExp, (...args: string[]) => string]> = [
  [
    /^Downloads auto-paused: free disk space \(([^)]+)\) dropped below (\d+) GiB safety threshold\.?$/,
    (_m, free, threshold) => `已自动暂停下载：磁盘剩余空间（${free}）低于 ${threshold} GiB 安全阈值。`,
  ],
  [
    /^Media location "([^"]+)" is unavailable\. Downloads are retained until library import succeeds\.?$/,
    (_m, name) => `媒体库位置“${name}”暂不可用，已下载文件会保留直至成功入库。`,
  ],
  [
    /^Skipped providers without matching category support: (.+)$/,
    (_m, list) => `已跳过不支持当前分类的搜索源：${list}`,
  ],
  [
    /^(.+?) search is unavailable$/,
    (_m, provider) => `${provider} 搜索暂不可用`,
  ],
  [
    /^Cannot move active or incomplete transfer: (.+)$/,
    (_m, name) => `无法移动正在下载或未完成的任务：${name}`,
  ],
  [
    /^Destination already exists: (.+)$/,
    (_m, name) => `目标路径已存在：${name}`,
  ],
  [
    /^Target already exists: (.+)$/,
    (_m, name) => `目标文件已存在：${name}`,
  ],
  [
    /^Only admin profiles can (.+)$/,
    (_m, action) => `仅管理员成员可执行此操作（${action}）。`,
  ],
  [
    /^missing torrent (.+)$/i,
    (_m, hash) => `未找到对应下载任务（${hash}）。`,
  ],
];

function translateDynamicZh(text: string): string | null {
  for (const [pattern, format] of dynamicZhPatterns) {
    const match = text.match(pattern);
    if (match) return format(...match);
  }
  return null;
}

export function translateForLanguage(lang: Language, message: string | TemplateStringsArray, ...values: unknown[]): string {
  const template = typeof message === 'string' ? message :
    message.reduce((text, part, index) => text + part + (index < values.length ? `{${index}}` : ''), '');
  const dictionary: Record<string, string> = chinese;
  let translated = template;
  if (lang === 'zh-CN') {
    if (dictionary[template] !== undefined) {
      translated = dictionary[template];
    } else if (dictionary[template.trim()] !== undefined) {
      translated = template.replace(template.trim(), dictionary[template.trim()]);
    } else {
      const dynamic = translateDynamicZh(template.trim());
      if (dynamic !== null) translated = dynamic;
    }
  }
  return String(translated).replace(/\{(\d+)\}/g, (match, index) => index < values.length ? String(values[index]) : match);
}

export function t(message: string | TemplateStringsArray, ...values: unknown[]): string {
  return translateForLanguage(current, message, ...values);
}

export function initializeLanguage() {
  document.documentElement.lang = current;
}

export function changeLanguage(next: Language): void {
  if (next === current || !document.dispatchEvent(new Event('before-language-change', { cancelable: true }))) return;
  try {
    localStorage.setItem(LANGUAGE_KEY, next);
    location.reload();
  } catch (error) {
    document.dispatchEvent(new CustomEvent('player-notice', { detail: t('Language preference could not be saved.') }));
    console.error('Language preference could not be saved:', error);
  }
}
