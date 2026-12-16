import { useCallback, useEffect, useRef, useState } from 'react';
import { t } from './i18n.js';
import { actionIcon } from './icons.js';
import { openPromptDialog } from './prompt-dialog.js';
import { getThemeMode, setThemeMode, type ThemeMode } from './theme.js';
import { activeProfileId, errorMessage, request, setActiveProfileId } from './utils.js';

interface UserProfile {
  id: string;
  name: string;
  avatar: string;
  role: 'admin' | 'viewer' | 'kid';
  hasPin: boolean;
}

export function ProfileSwitcherPopover({ onProfileChanged }: { onProfileChanged: () => void }) {
  const [profiles, setProfiles] = useState<UserProfile[]>([]);
  const [currentId, setCurrentId] = useState<string>(activeProfileId());
  const [themeMode, setLocalTheme] = useState<ThemeMode>(() => getThemeMode());
  const [msg, setMsg] = useState('');

  const load = useCallback(async () => {
    try {
      const res = await request('/api/profiles');
      const data = await res.json() as { profiles: UserProfile[] };
      const list = data.profiles || [];
      setProfiles(list);
      const active = activeProfileId();
      setCurrentId(active);
      const found = list.find(p => p.id === active);
      const badge = document.getElementById('profile-switcher-avatar');
      if (badge && found) badge.textContent = found.avatar || '🎬';
    } catch { /* ignore */ }
  }, []);

  useEffect(() => {
    void load();
    const pop = document.getElementById('profile-switcher-menu');
    if (!pop) return;
    const onToggle = (ev: Event) => {
      if ((ev as ToggleEvent).newState === 'open') {
        setLocalTheme(getThemeMode());
        void load();
      }
    };
    const onThemeChange = () => setLocalTheme(getThemeMode());
    pop.addEventListener('toggle', onToggle);
    window.addEventListener('cloud-torrent:theme-change', onThemeChange);
    return () => {
      pop.removeEventListener('toggle', onToggle);
      window.removeEventListener('cloud-torrent:theme-change', onThemeChange);
    };
  }, [load]);

  const selectProfile = async (p: UserProfile) => {
    setMsg('');
    if (p.hasPin && p.id !== currentId) {
      const pop = document.getElementById('profile-switcher-menu') as (HTMLElement & { hidePopover?: () => void }) | null;
      pop?.hidePopover?.();
      const pin = (await openPromptDialog({
        title: t('Enter profile PIN'),
        message: t`Enter PIN for ${p.name}`,
        placeholder: '••••',
        inputType: 'password',
        inputMode: 'numeric',
        confirmLabel: t('Unlock'),
        requiredMessage: t('Enter the profile PIN.'),
      }))?.trim() || '';
      if (!pin) return;
      try {
        await request(`/api/profiles/${encodeURIComponent(p.id)}/verify`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ pin }),
        });
      } catch (err) {
        setMsg(errorMessage(err));
        return;
      }
    } else {
      try {
        await request(`/api/profiles/${encodeURIComponent(p.id)}/verify`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ pin: '' }),
        });
      } catch (err) {
        setMsg(errorMessage(err));
        return;
      }
    }
    setActiveProfileId(p.id);
    setCurrentId(p.id);
    const badge = document.getElementById('profile-switcher-avatar');
    if (badge) badge.textContent = p.avatar || '🎬';
    const pop = document.getElementById('profile-switcher-menu') as (HTMLElement & { hidePopover?: () => void }) | null;
    pop?.hidePopover?.();
    onProfileChanged();
  };

  const applyThemeChoice = (next: ThemeMode) => {
    setThemeMode(next);
    setLocalTheme(next);
  };

  return <div className="profile-popover-body">
    <div className="profile-popover-title">{t('Switch family profile')}</div>
    {profiles.map(p => <button key={p.id} type="button" className={`profile-popover-item${p.id === currentId ? ' active' : ''}`}
      onClick={() => void selectProfile(p)}>
      <span>{p.avatar} {p.name}</span>
      <span className="muted">{p.role}{p.hasPin ? ' 🔒' : ''}</span>
    </button>)}
    <div className="profile-popover-footer">
      <div className="profile-popover-title">{t('Appearance')}</div>
      <div className="theme-mode-switch" role="group" aria-label={t('Appearance')}>
        <button type="button" className={`small ${themeMode === 'dark' ? 'primary' : 'secondary'}`} aria-pressed={themeMode === 'dark'} onClick={() => applyThemeChoice('dark')}>{actionIcon('moon')}{t('Dark')}</button>
        <button type="button" className={`small ${themeMode === 'light' ? 'primary' : 'secondary'}`} aria-pressed={themeMode === 'light'} onClick={() => applyThemeChoice('light')}>{actionIcon('sun')}{t('Light')}</button>
        <button type="button" className={`small ${themeMode === 'system' ? 'primary' : 'secondary'}`} aria-pressed={themeMode === 'system'} onClick={() => applyThemeChoice('system')}>{t('Auto')}</button>
      </div>
      <button type="button" className="small secondary" onClick={async () => {
        try { await request('/api/auth/logout', { method: 'POST' }); location.assign('/login'); } catch { /* ignore */ }
      }}>{t('Sign out session')}</button>
    </div>
    {msg && <p className="torrent-error" role="alert">{msg}</p>}
  </div>;
}

export interface PaletteLibraryEntry {
  id: string;
  title: string;
  year?: number;
  category?: string;
}

interface PaletteProps {
  open: boolean;
  onClose: () => void;
  getLibraryEntries: () => PaletteLibraryEntry[];
  onOpenLibraryItem: (id: string) => void;
  onNavigateView: (view: string) => void;
  onOpenSettingsSection: (tab: string) => void;
  onRunGlobalSearch: (query: string) => void;
}

export function CommandPalette({
  open,
  onClose,
  getLibraryEntries,
  onOpenLibraryItem,
  onNavigateView,
  onOpenSettingsSection,
  onRunGlobalSearch,
}: PaletteProps) {
  const [query, setQuery] = useState('');
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (open) {
      setQuery('');
      setTimeout(() => inputRef.current?.focus(), 20);
    }
  }, [open]);

  if (!open) return null;

  const q = query.trim().toLowerCase();
  const views = [
    { id: 'media', label: t('Media library') },
    { id: 'movies', label: t('Movies & TV') },
    { id: 'discover', label: t('Resource search') },
    { id: 'library', label: t('Downloads') },
    { id: 'settings', label: t('Settings') },
  ].filter(v => !q || v.label.toLowerCase().includes(q));

  const settingSections = [
    { id: 'general', label: t('Storage & downloads') },
    { id: 'storage', label: t('Disk guardian & cleanup') },
    { id: 'playback', label: t('Playback & automation') },
    { id: 'providers', label: t('API keys & metadata') },
    { id: 'indexers', label: t('Torrent indexers') },
    { id: 'ecosystem', label: t('Devices, sync & fleet') },
    { id: 'security', label: t('Profiles, security & system') },
  ].filter(s => !q || s.label.toLowerCase().includes(q));

  const mediaHits = getLibraryEntries()
    .filter(it => !q || it.title.toLowerCase().includes(q))
    .slice(0, 6);

  return <div className="cmdk-backdrop" role="dialog" aria-modal="true" aria-label={t('Quick command palette')}
    onClick={e => { if (e.target === e.currentTarget) onClose(); }}
    onKeyDown={e => { if (e.key === 'Escape') onClose(); }}>
    <div className="cmdk-panel">
      <input
        ref={inputRef}
        className="cmdk-input"
        type="search"
        autoComplete="off"
        value={query}
        onChange={e => setQuery(e.currentTarget.value)}
        placeholder={t('Jump to movie, view, setting, or search resources…')}
        onKeyDown={e => {
          if (e.key === 'Enter' && query.trim()) {
            if (mediaHits.length > 0 && q) {
              onOpenLibraryItem(mediaHits[0].id);
            } else {
              onRunGlobalSearch(query.trim());
            }
            onClose();
          }
        }}
      />
      <div className="cmdk-results">
        {q && <button type="button" className="cmdk-item" onClick={() => { onRunGlobalSearch(query.trim()); onClose(); }}>
          <span>🔍 {t`Search BitTorrent & eD2K for "${query.trim()}"`}</span>
        </button>}
        {mediaHits.length > 0 && <>
          <div className="cmdk-group">{t('Media library')}</div>
          {mediaHits.map(m => <button key={m.id} type="button" className="cmdk-item" onClick={() => { onOpenLibraryItem(m.id); onClose(); }}>
            <span>🎬 {m.title}</span>
            {m.year ? <span className="muted">{m.year}</span> : null}
          </button>)}
        </>}
        {views.length > 0 && <>
          <div className="cmdk-group">{t('Views')}</div>
          {views.map(v => <button key={v.id} type="button" className="cmdk-item" onClick={() => { onNavigateView(v.id); onClose(); }}>
            <span>{v.label}</span>
          </button>)}
        </>}
        {settingSections.length > 0 && <>
          <div className="cmdk-group">{t('Settings')}</div>
          {settingSections.map(s => <button key={s.id} type="button" className="cmdk-item" onClick={() => { onOpenSettingsSection(s.id); onClose(); }}>
            <span>⚙️ {s.label}</span>
          </button>)}
        </>}
      </div>
      <div className="cmdk-footer" aria-hidden="true">
        <span><kbd>/</kbd> {t('Focus search')}</span>
        <span><kbd>Ctrl+K</kbd> {t('Quick jump')}</span>
        <span><kbd>Esc</kbd> {t('Close / exit selection')}</span>
      </div>
    </div>
  </div>;
}
