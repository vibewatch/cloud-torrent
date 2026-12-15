export type ThemeMode = 'dark' | 'light' | 'system';

const THEME_STORAGE_KEY = 'cloud-torrent.theme';
let mediaQuery: MediaQueryList | null = null;
let listenersBound = false;

export function getThemeMode(): ThemeMode {
  try {
    const saved = localStorage.getItem(THEME_STORAGE_KEY);
    if (saved === 'light' || saved === 'dark' || saved === 'system') return saved;
  } catch { /* ignore storage restrictions */ }
  return 'dark';
}

export function resolveTheme(mode: ThemeMode = getThemeMode()): 'dark' | 'light' {
  if (mode === 'light') return 'light';
  if (mode === 'dark') return 'dark';
  try {
    return window.matchMedia?.('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  } catch {
    return 'dark';
  }
}

export function applyTheme(mode: ThemeMode = getThemeMode()): 'dark' | 'light' {
  const effective = resolveTheme(mode);
  if (typeof document !== 'undefined') {
    document.documentElement.dataset.theme = effective;
    document.documentElement.dataset.themeMode = mode;
  }
  return effective;
}

export function setThemeMode(mode: ThemeMode): 'dark' | 'light' {
  try {
    localStorage.setItem(THEME_STORAGE_KEY, mode);
  } catch { /* ignore storage restrictions */ }
  const effective = applyTheme(mode);
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent('cloud-torrent:theme-change', { detail: { mode, effective } }));
  }
  return effective;
}

export function initializeTheme(): void {
  applyTheme(getThemeMode());
  if (listenersBound || typeof window === 'undefined' || !window.matchMedia) return;
  listenersBound = true;
  mediaQuery = window.matchMedia('(prefers-color-scheme: light)');
  const onChange = () => {
    if (getThemeMode() === 'system') applyTheme('system');
  };
  if (typeof mediaQuery.addEventListener === 'function') {
    mediaQuery.addEventListener('change', onChange);
  }
}
