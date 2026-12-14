import { useCallback, useEffect, useState } from 'react';
import { t } from './i18n.js';
import { activeProfileId, bytes, errorMessage, request, setActiveProfileId } from './utils.js';

interface StorageRootStats {
  name: string;
  path: string;
  kind: 'downloads' | 'media';
  totalBytes: number;
  freeBytes: number;
  usedBytes: number;
  usedPct: number;
  lowSpace: boolean;
}

interface CleanupCandidate {
  itemId: string;
  title: string;
  fileName: string;
  size: number;
  category: string;
  reason: string;
  updatedAt: number;
}

interface StorageOverview {
  roots: StorageRootStats[];
  lowSpace: boolean;
  warningThresholdGiB: number;
  autoImportCompleted: boolean;
  autoFetchSubtitles: boolean;
  watchedDays: number;
  watchedOld: CleanupCandidate[];
  unimportedDownloads: CleanupCandidate[];
}

interface UserProfile {
  id: string;
  name: string;
  avatar: string;
  role: 'admin' | 'viewer' | 'kid';
  hasPin: boolean;
}

interface SyncConfig {
  traktClientId: string;
  traktConnected: boolean;
  traktAutoScrobble: boolean;
  doubanUserId: string;
  lastSyncAt: number;
}

export function SettingsAdvancedPanels({ onProfileChanged }: { onProfileChanged?: () => void }) {
  const [storage, setStorage] = useState<StorageOverview | null>(null);
  const [selectedCleanup, setSelectedCleanup] = useState<Set<string>>(new Set());
  const [storageMsg, setStorageMsg] = useState('');
  const [storageBusy, setStorageBusy] = useState(false);

  const [profiles, setProfiles] = useState<UserProfile[]>([]);
  const [currentProfile, setCurrentProfile] = useState<string>(activeProfileId());
  const [newProfileName, setNewProfileName] = useState('');
  const [newProfileRole, setNewProfileRole] = useState<'admin' | 'viewer' | 'kid'>('viewer');
  const [newProfilePin, setNewProfilePin] = useState('');
  const [profileMsg, setProfileMsg] = useState('');

  const [syncCfg, setSyncCfg] = useState<SyncConfig | null>(null);
  const [traktId, setTraktId] = useState('');
  const [traktToken, setTraktToken] = useState('');
  const [doubanId, setDoubanId] = useState('');
  const [csvText, setCsvText] = useState('');
  const [syncMsg, setSyncMsg] = useState('');

  const loadStorage = useCallback(async () => {
    try {
      const res = await request('/api/storage/overview?days=30');
      const data = await res.json() as StorageOverview;
      setStorage(data);
    } catch { /* ignore when not ready */ }
  }, []);

  const loadProfiles = useCallback(async () => {
    try {
      const res = await request('/api/profiles');
      const data = await res.json() as { activeId: string; profiles: UserProfile[] };
      setProfiles(data.profiles || []);
      setCurrentProfile(activeProfileId());
    } catch { /* ignore */ }
  }, []);

  const loadSync = useCallback(async () => {
    try {
      const res = await request('/api/sync/config');
      const data = await res.json() as SyncConfig;
      setSyncCfg(data);
      setTraktId(data.traktClientId || '');
      setDoubanId(data.doubanUserId || '');
    } catch { /* ignore */ }
  }, []);

  useEffect(() => {
    void loadStorage();
    void loadProfiles();
    void loadSync();
  }, [loadStorage, loadProfiles, loadSync]);

  const toggleCleanupId = (id: string) => {
    setSelectedCleanup(prev => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id); else next.add(id);
      return next;
    });
  };

  const runCleanup = async () => {
    if (selectedCleanup.size === 0) return;
    setStorageBusy(true);
    setStorageMsg('');
    try {
      const res = await request('/api/storage/cleanup', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ confirm: true, itemIds: [...selectedCleanup] }),
      });
      const data = await res.json() as { deleted: string[]; freedBytes: number };
      setSelectedCleanup(new Set());
      setStorageMsg(t`Deleted ${data.deleted.length} item(s), freed ${bytes(data.freedBytes)}.`);
      await loadStorage();
    } catch (err) {
      setStorageMsg(errorMessage(err));
    } finally {
      setStorageBusy(false);
    }
  };

  const switchProfile = async (p: UserProfile) => {
    setProfileMsg('');
    if (p.hasPin && p.id !== currentProfile) {
      const pin = window.prompt(t('Enter profile PIN')) || '';
      if (!pin.trim()) return;
      try {
        await request(`/api/profiles/${encodeURIComponent(p.id)}/verify`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ pin: pin.trim() }),
        });
      } catch (err) {
        setProfileMsg(errorMessage(err));
        return;
      }
    }
    setActiveProfileId(p.id);
    setCurrentProfile(p.id);
    setProfileMsg(t`Switched profile to ${p.name}.`);
    onProfileChanged?.();
  };

  const createProfile = async () => {
    if (!newProfileName.trim()) return;
    setProfileMsg('');
    try {
      await request('/api/profiles', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          name: newProfileName.trim(),
          role: newProfileRole,
          avatar: newProfileRole === 'kid' ? '🧸' : newProfileRole === 'admin' ? '🎬' : '🍿',
          pin: newProfilePin.trim() || undefined,
        }),
      });
      setNewProfileName('');
      setNewProfilePin('');
      await loadProfiles();
      setProfileMsg(t('Profile saved.'));
    } catch (err) {
      setProfileMsg(errorMessage(err));
    }
  };

  const removeProfile = async (id: string) => {
    try {
      await request(`/api/profiles/${encodeURIComponent(id)}`, { method: 'DELETE' });
      if (currentProfile === id) {
        setActiveProfileId('default');
        setCurrentProfile('default');
        onProfileChanged?.();
      }
      await loadProfiles();
    } catch (err) {
      setProfileMsg(errorMessage(err));
    }
  };

  const saveSync = async () => {
    setSyncMsg('');
    try {
      await request('/api/sync/config', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          traktClientId: traktId.trim(),
          ...(traktToken.trim() ? { traktAccessToken: traktToken.trim() } : {}),
          doubanUserId: doubanId.trim(),
        }),
      });
      setTraktToken('');
      await loadSync();
      setSyncMsg(t('Sync settings saved.'));
    } catch (err) {
      setSyncMsg(errorMessage(err));
    }
  };

  const pushTrakt = async () => {
    setSyncMsg('');
    try {
      await request('/api/sync/trakt/push', { method: 'POST' });
      setSyncMsg(t('Watch history pushed to Trakt.'));
      await loadSync();
    } catch (err) {
      setSyncMsg(errorMessage(err));
    }
  };

  const importCsv = async () => {
    if (!csvText.trim()) return;
    setSyncMsg('');
    try {
      const res = await request('/api/sync/import/csv', {
        method: 'POST',
        headers: { 'Content-Type': 'text/csv; charset=utf-8' },
        body: csvText,
      });
      const data = await res.json() as { importedHistory: number; importedWatchlist: number };
      setCsvText('');
      setSyncMsg(t`Imported ${data.importedHistory} watched and ${data.importedWatchlist} watchlist item(s).`);
    } catch (err) {
      setSyncMsg(errorMessage(err));
    }
  };

  const candidates = [...(storage?.watchedOld || []), ...(storage?.unimportedDownloads || [])];

  return <>
    <details className="settings-advanced" id="storage-guardian-details">
      <summary>{t('Storage Guardian & cleanup')}{storage?.lowSpace ? ` · ${t('Low disk space')}` : ''}</summary>
      {storage && <div className="storage-guardian-body">
        <div className="storage-roots">
          {storage.roots.map(root => <div key={root.path} className={`storage-root-card${root.lowSpace ? ' low-space' : ''}`}>
            <div className="storage-root-head">
              <strong>{root.name}</strong>
              <span className="muted">{bytes(root.freeBytes)} {t('free')} / {bytes(root.totalBytes)}</span>
            </div>
            <progress max={100} value={Math.min(100, Math.round(root.usedPct))} />
            <div className="muted">{root.path} · {root.usedPct.toFixed(1)}%</div>
          </div>)}
        </div>
        {candidates.length > 0 ? <div className="storage-cleanup-list">
          <p className="muted">{t('Cleanup candidates (watched over 30 days or unimported staged files):')}</p>
          {candidates.slice(0, 20).map(item => <label key={item.itemId} className="cleanup-row">
            <input type="checkbox" checked={selectedCleanup.has(item.itemId)} onChange={() => toggleCleanupId(item.itemId)} />
            <span>{item.title} <span className="muted">({item.reason === 'watched_old' ? t('Watched') : t('Unimported')} · {bytes(item.size)})</span></span>
          </label>)}
          <div className="settings-inline-actions">
            <button type="button" className="small danger" disabled={storageBusy || selectedCleanup.size === 0} onClick={() => void runCleanup()}>
              {t`Delete selected (${selectedCleanup.size})`}
            </button>
            <button type="button" className="small secondary" disabled={storageBusy} onClick={() => void loadStorage()}>{t('Refresh')}</button>
          </div>
        </div> : <p className="muted">{t('No old watched or unimported cleanup candidates found.')}</p>}
        {storageMsg && <p className="muted" role="status">{storageMsg}</p>}
      </div>}
    </details>

    <details className="settings-advanced" id="family-profiles-details">
      <summary>{t('Family profiles')}</summary>
      <p className="muted">{t('Each profile keeps its own Continue Watching, watch history and favorites. Viewer and Kid profiles cannot delete NAS files or edit settings.')}</p>
      <div className="profile-pills">
        {profiles.map(p => <div key={p.id} className={`profile-pill${p.id === currentProfile ? ' active' : ''}`}>
          <button type="button" className={`small ${p.id === currentProfile ? 'primary' : 'secondary'}`} onClick={() => void switchProfile(p)}>
            {p.avatar} {p.name} ({p.role}){p.hasPin ? ' 🔒' : ''}
          </button>
          {p.id !== 'default' && <button type="button" className="small secondary" aria-label={t('Delete')} onClick={() => void removeProfile(p.id)}>×</button>}
        </div>)}
      </div>
      <div className="settings-grid">
        <label>
          {t('New profile name')}
          <input value={newProfileName} onChange={e => setNewProfileName(e.currentTarget.value)} placeholder={t('e.g. Kids, Guest')} />
        </label>
        <label>
          {t('Role')}
          <select value={newProfileRole} onChange={e => setNewProfileRole(e.currentTarget.value as 'admin' | 'viewer' | 'kid')}>
            <option value="viewer">{t('Viewer (watch only)')}</option>
            <option value="kid">{t('Kid (watch only)')}</option>
            <option value="admin">{t('Admin (full access)')}</option>
          </select>
        </label>
        <label>
          {t('Optional PIN')}
          <input type="password" inputMode="numeric" value={newProfilePin} onChange={e => setNewProfilePin(e.currentTarget.value)} placeholder="1234" />
        </label>
      </div>
      <div className="settings-inline-actions">
        <button type="button" className="small primary" disabled={!newProfileName.trim()} onClick={() => void createProfile()}>{t('Add profile')}</button>
        {profileMsg && <span className="muted" role="status">{profileMsg}</span>}
      </div>
    </details>

    <details className="settings-advanced" id="watch-sync-details">
      <summary>{t('Trakt & Douban watch sync')}</summary>
      <div className="settings-grid">
        <label>
          {t('Trakt Client ID')}
          <input value={traktId} onChange={e => setTraktId(e.currentTarget.value)} placeholder="Trakt API Client ID" />
        </label>
        <label>
          {t('Trakt Access Token')}
          <input type="password" value={traktToken} onChange={e => setTraktToken(e.currentTarget.value)} placeholder={syncCfg?.traktConnected ? '••••••••' : 'OAuth Bearer Token'} />
        </label>
        <label>
          {t('Douban User ID (optional)')}
          <input value={doubanId} onChange={e => setDoubanId(e.currentTarget.value)} placeholder="12345678" />
        </label>
      </div>
      <div className="settings-inline-actions">
        <button type="button" className="small primary" onClick={() => void saveSync()}>{t('Save sync config')}</button>
        <button type="button" className="small secondary" disabled={!syncCfg?.traktConnected} onClick={() => void pushTrakt()}>{t('Push history to Trakt')}</button>
        <a className="button small secondary" href="/api/sync/export/csv" download="cloud-torrent-watch-history.csv">{t('Export CSV')}</a>
      </div>
      <label className="csv-import-label">
        {t('Import Douban / Trakt CSV (Title, Year, Kind, Status)')}
        <textarea rows={3} value={csvText} onChange={e => setCsvText(e.currentTarget.value)} placeholder="Title,Year,Kind,Status&#10;Dune: Part Two,2024,movie,watched" />
      </label>
      <div className="settings-inline-actions">
        <button type="button" className="small secondary" disabled={!csvText.trim()} onClick={() => void importCsv()}>{t('Import CSV')}</button>
        {syncMsg && <span className="muted" role="status">{syncMsg}</span>}
      </div>
    </details>
  </>;
}
