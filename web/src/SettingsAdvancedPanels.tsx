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

  const [batchPreview, setBatchPreview] = useState<{
    ready: { itemId: string; title: string; target: string; size: number; token: string }[];
    skipped: { itemId: string; fileName: string; reason: string }[];
  } | null>(null);
  const [batchFetchSubs, setBatchFetchSubs] = useState(true);
  const [batchMsg, setBatchMsg] = useState('');
  const [batchBusy, setBatchBusy] = useState(false);

  const [filmListText, setFilmListText] = useState('');
  const [filmQuality, setFilmQuality] = useState('1080p');
  const [filmCodec, setFilmCodec] = useState('x265');
  const [filmMaxGiB, setFilmMaxGiB] = useState('3');
  const [filmPreferYts, setFilmPreferYts] = useState(true);
  const [filmResults, setFilmResults] = useState<{
    title: string; year: number; owned: boolean;
    match?: { name: string; magnet: string; size: number; seeders: number; provider: string; isYts: boolean };
  }[]>([]);
  const [filmSelected, setFilmSelected] = useState<Set<number>>(new Set());
  const [filmMsg, setFilmMsg] = useState('');
  const [filmBusy, setFilmBusy] = useState(false);

  const [fleetNodes, setFleetNodes] = useState<{ id: string; name: string; baseUrl: string; online: boolean; version?: string; torrents: number; freeBytes: number; error?: string }[]>([]);
  const [fleetName, setFleetName] = useState('');
  const [fleetUrl, setFleetUrl] = useState('');
  const [fleetUser, setFleetUser] = useState('');
  const [fleetPass, setFleetPass] = useState('');
  const [fleetMsg, setFleetMsg] = useState('');

  const [auditEvents, setAuditEvents] = useState<{ time: string; ip: string; profile: string; action: string }[]>([]);
  const [auditMsg, setAuditMsg] = useState('');

  const [junkItems, setJunkItems] = useState<{ path: string; kind: string; size: number; reason: string }[]>([]);
  const [junkMsg, setJunkMsg] = useState('');
  const [junkBusy, setJunkBusy] = useState(false);

  const [transferHistory, setTransferHistory] = useState<{ id: string; name: string; size: number; outcome: string; detail?: string; finishedAt: number }[]>([]);
  const [historyFilter, setHistoryFilter] = useState('');

  const [enrichStatus, setEnrichStatus] = useState<{ running: boolean; total: number; processed: number; succeeded: number; lastItem?: string } | null>(null);
  const [bookmarkletMsg, setBookmarkletMsg] = useState('');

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

  const loadBatchPreview = async () => {
    setBatchBusy(true); setBatchMsg('');
    try {
      const res = await request('/api/media-library/batch-import/preview');
      const data = await res.json() as typeof batchPreview;
      setBatchPreview(data);
    } catch (err) { setBatchMsg(errorMessage(err)); }
    finally { setBatchBusy(false); }
  };

  const confirmBatchImport = async () => {
    if (!batchPreview || batchPreview.ready.length === 0) return;
    setBatchBusy(true); setBatchMsg('');
    try {
      const res = await request('/api/media-library/batch-import/confirm', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          items: batchPreview.ready.map(r => ({ itemId: r.itemId, token: r.token })),
          fetchSubtitles: batchFetchSubs,
        }),
      });
      const data = await res.json() as { imported: string[] };
      setBatchMsg(t`Batch import queued ${data.imported.length} item(s).`);
      setBatchPreview(null);
      onProfileChanged?.();
    } catch (err) { setBatchMsg(errorMessage(err)); }
    finally { setBatchBusy(false); }
  };

  const searchFilmList = async () => {
    if (!filmListText.trim()) return;
    setFilmBusy(true); setFilmMsg('');
    try {
      const res = await request('/api/batch-list/search', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          text: filmListText,
          rules: {
            quality: filmQuality,
            codec: filmCodec,
            maxSizeGiB: Number(filmMaxGiB) || 3.0,
            preferYts: filmPreferYts,
            excludeForeignDubs: true,
          },
        }),
      });
      const data = await res.json() as { results: typeof filmResults };
      const rows = data.results || [];
      setFilmResults(rows);
      const sel = new Set<number>();
      rows.forEach((r, idx) => { if (!r.owned && r.match) sel.add(idx); });
      setFilmSelected(sel);
      setFilmMsg(t`Matched ${sel.size} of ${rows.length} film(s).`);
    } catch (err) { setFilmMsg(errorMessage(err)); }
    finally { setFilmBusy(false); }
  };

  const enqueueFilmList = async () => {
    const items = [...filmSelected].map(idx => filmResults[idx]?.match).filter(Boolean).map(m => ({ magnet: m!.magnet, size: m!.size }));
    if (items.length === 0) return;
    setFilmBusy(true); setFilmMsg('');
    try {
      const res = await request('/api/batch-list/enqueue', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ items }),
      });
      const data = await res.json() as { queued: number; deferred: number };
      setFilmMsg(t`Queued ${data.queued} film(s), deferred ${data.deferred} due to disk cap.`);
    } catch (err) { setFilmMsg(errorMessage(err)); }
    finally { setFilmBusy(false); }
  };

  const loadFleet = async () => {
    setFleetMsg('');
    try {
      const res = await request('/api/fleet/overview');
      const data = await res.json() as { nodes: typeof fleetNodes };
      setFleetNodes(data.nodes || []);
    } catch (err) { setFleetMsg(errorMessage(err)); }
  };

  const addFleetNode = async () => {
    if (!fleetUrl.trim()) return;
    setFleetMsg('');
    try {
      await request('/api/fleet/nodes', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: fleetName.trim(), baseUrl: fleetUrl.trim(), username: fleetUser.trim(), password: fleetPass }),
      });
      setFleetName(''); setFleetUrl(''); setFleetUser(''); setFleetPass('');
      await loadFleet();
      setFleetMsg(t('Fleet node saved.'));
    } catch (err) { setFleetMsg(errorMessage(err)); }
  };

  const removeFleetNode = async (id: string) => {
    try {
      await request(`/api/fleet/nodes/${encodeURIComponent(id)}`, { method: 'DELETE' });
      await loadFleet();
    } catch (err) { setFleetMsg(errorMessage(err)); }
  };

  const loadAudit = async () => {
    setAuditMsg('');
    try {
      const res = await request('/api/audit-log');
      const data = await res.json() as { items: typeof auditEvents };
      setAuditEvents(data.items || []);
    } catch (err) { setAuditMsg(errorMessage(err)); }
  };

  const scanJunk = async () => {
    setJunkBusy(true); setJunkMsg('');
    try {
      const res = await request('/api/storage/junk-preview');
      const data = await res.json() as { items: typeof junkItems; totalBytes: number };
      setJunkItems(data.items || []);
      if (!(data.items || []).length) setJunkMsg(t('No leftover samples, NFOs, or empty folders found.'));
    } catch (err) { setJunkMsg(errorMessage(err)); }
    finally { setJunkBusy(false); }
  };

  const sweepJunk = async () => {
    if (junkItems.length === 0) return;
    setJunkBusy(true); setJunkMsg('');
    try {
      const res = await request('/api/storage/junk-clean', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ confirm: true, paths: junkItems.map(j => j.path) }),
      });
      const data = await res.json() as { deleted: string[]; freedBytes: number };
      setJunkItems([]);
      setJunkMsg(t`Swept ${data.deleted.length} junk item(s), freed ${bytes(data.freedBytes)}.`);
      await loadStorage();
    } catch (err) { setJunkMsg(errorMessage(err)); }
    finally { setJunkBusy(false); }
  };

  const loadTransferHistory = async (outcome = historyFilter) => {
    try {
      const q = outcome ? `?outcome=${encodeURIComponent(outcome)}` : '';
      const res = await request(`/api/transfer-history${q}`);
      const data = await res.json() as { items: typeof transferHistory };
      setTransferHistory(data.items || []);
    } catch { /* ignore */ }
  };

  const triggerBatchEnrich = async () => {
    try {
      const res = await request('/api/media-library/batch-enrich', { method: 'POST' });
      const data = await res.json() as typeof enrichStatus;
      setEnrichStatus(data);
    } catch (err) { setBatchMsg(errorMessage(err)); }
  };

  const refreshBatchEnrich = async () => {
    try {
      const res = await request('/api/media-library/batch-enrich');
      const data = await res.json() as typeof enrichStatus;
      setEnrichStatus(data);
    } catch { /* ignore */ }
  };

  const bookmarkletCode = `javascript:(function(){var links=[...document.querySelectorAll('a[href]')].map(a=>a.href).filter(h=>/^(magnet:|ed2k:\\/\\/)/i.test(h));if(!links.length){alert('No magnet or eD2K links found on this page.');return;}var pick=prompt('Send to Cloud Torrent ('+links.length+' found):',links[0]);if(!pick)return;fetch('${location.origin}/api/url',{method:'POST',credentials:'include',body:pick}).then(r=>alert(r.ok?'Queued in Cloud Torrent!':'Failed: HTTP '+r.status)).catch(e=>alert(e));})();`;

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
        <div className="settings-inline-actions">
          <button type="button" className="small secondary" disabled={junkBusy} onClick={() => void scanJunk()}>{t('Scan post-import junk & empty folders')}</button>
          {junkItems.length > 0 && (
            <button type="button" className="small danger" disabled={junkBusy} onClick={() => void sweepJunk()}>
              {t`Sweep junk (${junkItems.length})`}
            </button>
          )}
        </div>
        {junkItems.length > 0 && <div className="storage-cleanup-list">
          {junkItems.slice(0, 20).map(j => <div key={j.path} className="muted">🧹 {j.path} ({j.reason} · {bytes(j.size)})</div>)}
        </div>}
        {junkMsg && <p className="muted" role="status">{junkMsg}</p>}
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

    <details className="settings-advanced" id="batch-import-details">
      <summary>{t('One-click batch canonical media import')}</summary>
      <p className="muted">{t('Scan all completed staged videos in Downloads, preview canonical Movies/TV paths, skip conflicts, and import them in one click.')}</p>
      <div className="settings-inline-actions">
        <button type="button" className="small secondary" disabled={batchBusy} onClick={() => void loadBatchPreview()}>{t('Scan staged videos')}</button>
        <label className="cleanup-row">
          <input type="checkbox" checked={batchFetchSubs} onChange={e => setBatchFetchSubs(e.currentTarget.checked)} />
          <span>{t('Auto-fetch Chinese subtitles')}</span>
        </label>
        {batchPreview && batchPreview.ready.length > 0 && (
          <button type="button" className="small primary" disabled={batchBusy} onClick={() => void confirmBatchImport()}>
            {t`Import all ready (${batchPreview.ready.length})`}
          </button>
        )}
      </div>
      {batchPreview && <div className="storage-cleanup-list">
        {batchPreview.ready.slice(0, 30).map(r => <div key={r.itemId} className="muted">✓ {r.title} → {r.target} ({bytes(r.size)})</div>)}
        {batchPreview.skipped.slice(0, 10).map(sk => <div key={sk.itemId} className="muted">✗ {sk.fileName}: {sk.reason}</div>)}
      </div>}
      {batchMsg && <p className="muted" role="status">{batchMsg}</p>}
      <div className="settings-inline-actions">
        <button type="button" className="small secondary" onClick={() => void triggerBatchEnrich()}>{t('Batch fill missing Chinese subtitles')}</button>
        {enrichStatus && <button type="button" className="small secondary" onClick={() => void refreshBatchEnrich()}>{t('Refresh')}</button>}
        {enrichStatus && <span className="muted" role="status">{enrichStatus.running ? '⏳ ' : '✓ '}{enrichStatus.processed}/{enrichStatus.total} ({enrichStatus.succeeded} saved){enrichStatus.lastItem ? ` · ${enrichStatus.lastItem}` : ''}</span>}
      </div>
    </details>

    <details className="settings-advanced" id="transfer-history-details" onToggle={e => { if (e.currentTarget.open) void loadTransferHistory(); }}>
      <summary>{t('Transfer history ledger')}</summary>
      <div className="settings-inline-actions">
        <select aria-label={t('Filter outcome')} value={historyFilter} onChange={e => { const v = e.currentTarget.value; setHistoryFilter(v); void loadTransferHistory(v); }}>
          <option value="">{t('All')}</option>
          <option value="completed">{t('Completed')}</option>
          <option value="replaced">{t('Source swapped')}</option>
          <option value="failed">{t('Failed')}</option>
        </select>
        <button type="button" className="small secondary" onClick={() => void loadTransferHistory()}>{t('Refresh')}</button>
        {transferHistory.length > 0 && <button type="button" className="small danger" onClick={async () => {
          await request('/api/transfer-history', { method: 'DELETE' });
          setTransferHistory([]);
        }}>{t('Clear')}</button>}
      </div>
      {transferHistory.length > 0 ? <div className="storage-cleanup-list">
        {transferHistory.slice(0, 30).map(h => <div key={h.id} className="muted">
          [{h.outcome}] <strong>{h.name}</strong> · {bytes(h.size)}{h.detail ? ` · ${h.detail}` : ''}
        </div>)}
      </div> : <p className="muted">{t('No transfer history recorded yet.')}</p>}
    </details>

    <details className="settings-advanced" id="remote-tools-details">
      <summary>{t('Browser Bookmarklet & Telegram Bot commands')}</summary>
      <p className="muted">{t('Copy the zero-install Bookmarklet below into a browser bookmark to send magnet/eD2K links from any webpage with one click. When Telegram notifications are enabled, your authorized chat also accepts /status, /find, /add and /import.')}</p>
      <div className="pairing-link-row">
        <input className="readonly-input" readOnly value={bookmarkletCode} onFocus={e => e.currentTarget.select()} aria-label={t('Browser Bookmarklet')} />
        <button type="button" className="small secondary" onClick={async () => {
          try { await navigator.clipboard.writeText(bookmarkletCode); setBookmarkletMsg(t('Bookmarklet copied.')); }
          catch { setBookmarkletMsg(t('Could not copy to clipboard')); }
        }}>{t('Copy Bookmarklet')}</button>
      </div>
      {bookmarkletMsg && <p className="muted" role="status">{bookmarkletMsg}</p>}
    </details>

    <details className="settings-advanced" id="batch-list-importer-details">
      <summary>{t('Batch film list importer (FILMS.txt)')}</summary>
      <p className="muted">{t('Paste a list of films (one "Title (Year)" per line) to automatically match and queue torrents using your strict quality/codec/size rules.')}</p>
      <div className="settings-grid">
        <label>
          {t('Quality')}
          <select value={filmQuality} onChange={e => setFilmQuality(e.currentTarget.value)}>
            <option value="1080p">1080p</option>
            <option value="2160p">2160p (4K)</option>
            <option value="720p">720p</option>
            <option value="any">{t('Any')}</option>
          </select>
        </label>
        <label>
          {t('Video codec')}
          <select value={filmCodec} onChange={e => setFilmCodec(e.currentTarget.value)}>
            <option value="x265">x265 / HEVC</option>
            <option value="x264">x264 / H.264</option>
            <option value="any">{t('Any')}</option>
          </select>
        </label>
        <label>
          {t('Max file size (GiB)')}
          <input type="number" min="0.5" max="50" step="0.5" value={filmMaxGiB} onChange={e => setFilmMaxGiB(e.currentTarget.value)} />
        </label>
      </div>
      <label className="cleanup-row">
        <input type="checkbox" checked={filmPreferYts} onChange={e => setFilmPreferYts(e.currentTarget.checked)} />
        <span>{t('Prefer YTS releases when available')}</span>
      </label>
      <label className="csv-import-label">
        {t('Film list (Title (Year), up to 50 per batch)')}
        <textarea rows={4} value={filmListText} onChange={e => setFilmListText(e.currentTarget.value)} placeholder="Minari (2020)&#10;Drive My Car (2021)&#10;Anora (2024)" />
      </label>
      <div className="settings-inline-actions">
        <button type="button" className="small primary" disabled={filmBusy || !filmListText.trim()} onClick={() => void searchFilmList()}>{t('Search list')}</button>
        {filmSelected.size > 0 && (
          <button type="button" className="small secondary" disabled={filmBusy} onClick={() => void enqueueFilmList()}>
            {t`Queue selected (${filmSelected.size})`}
          </button>
        )}
        {filmMsg && <span className="muted" role="status">{filmMsg}</span>}
      </div>
      {filmResults.length > 0 && <div className="storage-cleanup-list">
        {filmResults.map((row, idx) => <label key={`${row.title}:${row.year}`} className="cleanup-row">
          <input type="checkbox" disabled={row.owned || !row.match} checked={filmSelected.has(idx)} onChange={() => {
            setFilmSelected(prev => {
              const next = new Set(prev);
              if (next.has(idx)) next.delete(idx); else next.add(idx);
              return next;
            });
          }} />
          <span>{row.title} ({row.year}) — <span className="muted">{row.owned ? t('Already in library') : row.match ? `[${row.match.provider}] ${bytes(row.match.size)} · S:${row.match.seeders} · ${row.match.name}` : t('No matching source found')}</span></span>
        </label>)}
      </div>}
    </details>

    <details className="settings-advanced" id="fleet-federation-details" onToggle={e => { if (e.currentTarget.open) void loadFleet(); }}>
      <summary>{t('Multi-node fleet federation')}</summary>
      <p className="muted">{t('Connect peer Cloud Torrent servers (e.g. overseas download node + home NAS) for unified status, cross-node streaming, and remote pulls.')}</p>
      {fleetNodes.length > 0 && <div className="storage-roots">
        {fleetNodes.map(n => <div key={n.id} className="storage-root-card">
          <div className="storage-root-head">
            <strong>{n.online ? '🟢' : '🔴'} {n.name}</strong>
            <button type="button" className="small secondary" onClick={() => void removeFleetNode(n.id)}>×</button>
          </div>
          <div className="muted">{n.baseUrl} {n.version ? `· v${n.version}` : ''}</div>
          <div className="muted">{n.online ? `${n.torrents} transfers · ${bytes(n.freeBytes)} free` : (n.error || 'Offline')}</div>
        </div>)}
      </div>}
      <div className="settings-grid">
        <label>{t('Node name')}<input value={fleetName} onChange={e => setFleetName(e.currentTarget.value)} placeholder="HKPXY / Home NAS" /></label>
        <label>{t('Node URL')}<input value={fleetUrl} onChange={e => setFleetUrl(e.currentTarget.value)} placeholder="https://hkpxy.example.com" /></label>
        <label>{t('Username (optional)')}<input value={fleetUser} onChange={e => setFleetUser(e.currentTarget.value)} /></label>
        <label>{t('Password (optional)')}<input type="password" value={fleetPass} onChange={e => setFleetPass(e.currentTarget.value)} /></label>
      </div>
      <div className="settings-inline-actions">
        <button type="button" className="small primary" disabled={!fleetUrl.trim()} onClick={() => void addFleetNode()}>{t('Add peer node')}</button>
        <button type="button" className="small secondary" onClick={() => void loadFleet()}>{t('Refresh')}</button>
        {fleetMsg && <span className="muted" role="status">{fleetMsg}</span>}
      </div>
    </details>

    <details className="settings-advanced" id="security-audit-details" onToggle={e => { if (e.currentTarget.open) void loadAudit(); }}>
      <summary>{t('Security audit log & session')}</summary>
      <div className="settings-inline-actions">
        <button type="button" className="small secondary" onClick={() => void loadAudit()}>{t('Refresh audit log')}</button>
        <button type="button" className="small secondary" onClick={async () => {
          try { await request('/api/auth/logout', { method: 'POST' }); setAuditMsg(t('Session cookie cleared.')); location.assign('/login'); }
          catch (err) { setAuditMsg(errorMessage(err)); }
        }}>{t('Sign out session')}</button>
        {auditMsg && <span className="muted" role="status">{auditMsg}</span>}
      </div>
      {auditEvents.length > 0 && <div className="storage-cleanup-list">
        {auditEvents.slice(0, 20).map((ev, i) => <div key={`${ev.time}-${i}`} className="muted">{ev.time} · {ev.ip} · {ev.profile} · <strong>{ev.action}</strong></div>)}
      </div>}
    </details>
  </>;
}
