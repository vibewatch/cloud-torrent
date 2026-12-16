import { useCallback, useEffect, useState } from 'react';
import { SegmentedControl, SwitchField } from './controls.js';
import { t } from './i18n.js';
import { actionIcon } from './icons.js';
import { openPromptDialog } from './prompt-dialog.js';
import { qrCodeToSvg } from './qrcode.js';
import { getThemeMode, setThemeMode, type ThemeMode } from './theme.js';
import { EmptyState, SkeletonRows } from './ui-primitives.js';
import { activeProfileId, bytes, errorMessage, request, setActiveProfileId } from './utils.js';

type PanelFeedback = { text: string; error?: boolean } | null;

function renderPanelFeedback(msg: PanelFeedback) {
  if (!msg?.text) return null;
  return <p className={msg.error ? 'torrent-error' : 'muted'} role={msg.error ? 'alert' : 'status'}>{msg.text}</p>;
}

export type AdvancedSettingsDomain = 'storage' | 'ecosystem' | 'security';

interface StorageRootStats {
  name: string; path: string; kind: 'downloads' | 'media';
  totalBytes: number; freeBytes: number; usedBytes: number; usedPct: number; lowSpace: boolean;
}
interface CleanupCandidate {
  itemId: string; title: string; fileName: string; size: number; category: string; reason: string; updatedAt: number;
}
interface StorageOverview {
  roots: StorageRootStats[]; lowSpace: boolean; warningThresholdGiB: number;
  watchedOld: CleanupCandidate[]; unimportedDownloads: CleanupCandidate[];
}
interface UserProfile {
  id: string; name: string; avatar: string; role: 'admin' | 'viewer' | 'kid'; hasPin: boolean;
}
interface SyncConfig {
  traktClientId: string; traktConnected: boolean; doubanUserId: string; lastSyncAt: number;
}

export function SettingsDomainPanels({
  domain,
  instanceTitle = 'Cloud Torrent',
  onProfileChanged,
}: {
  domain: AdvancedSettingsDomain;
  instanceTitle?: string;
  onProfileChanged?: () => void;
}) {
  const [storage, setStorage] = useState<StorageOverview | null>(null);
  const [selectedCleanup, setSelectedCleanup] = useState<Set<string>>(new Set());
  const [storageMsg, setStorageMsg] = useState<PanelFeedback>(null);
  const [storageBusy, setStorageBusy] = useState(false);
  const [junkItems, setJunkItems] = useState<{ path: string; kind: string; size: number; reason: string }[]>([]);
  const [junkMsg, setJunkMsg] = useState<PanelFeedback>(null);
  const [junkBusy, setJunkBusy] = useState(false);
  const [enrichStatus, setEnrichStatus] = useState<{ running: boolean; total: number; processed: number; succeeded: number; lastItem?: string } | null>(null);

  const [themeMode, setLocalThemeMode] = useState<ThemeMode>(() => getThemeMode());
  const [lanUrl, setLanUrl] = useState(() => {
    try { return localStorage.getItem('ct.pairingLanUrl') || ''; } catch { return ''; }
  });
  const [desktopNotify, setDesktopNotify] = useState(() => {
    try { return localStorage.getItem('cloud-torrent:desktop-notify') === '1'; } catch { return false; }
  });
  const [pairMsg, setPairMsg] = useState<PanelFeedback>(null);
  const [bookmarkletMsg, setBookmarkletMsg] = useState<PanelFeedback>(null);
  const [syncCfg, setSyncCfg] = useState<SyncConfig | null>(null);
  const [traktId, setTraktId] = useState('');
  const [traktToken, setTraktToken] = useState('');
  const [doubanId, setDoubanId] = useState('');
  const [csvText, setCsvText] = useState('');
  const [syncMsg, setSyncMsg] = useState<PanelFeedback>(null);
  const [fleetNodes, setFleetNodes] = useState<{ id: string; name: string; baseUrl: string; online: boolean; version?: string; torrents: number; libraryCount?: number; freeBytes: number; error?: string }[]>([]);
  const [fleetName, setFleetName] = useState('');
  const [fleetUrl, setFleetUrl] = useState('');
  const [fleetUser, setFleetUser] = useState('');
  const [fleetPass, setFleetPass] = useState('');
  const [fleetMsg, setFleetMsg] = useState<PanelFeedback>(null);
  const [showAddFleet, setShowAddFleet] = useState(false);

  const [profiles, setProfiles] = useState<UserProfile[]>([]);
  const [currentProfile, setCurrentProfile] = useState<string>(activeProfileId());
  const [newProfileName, setNewProfileName] = useState('');
  const [newProfileRole, setNewProfileRole] = useState<'admin' | 'viewer' | 'kid'>('viewer');
  const [newProfilePin, setNewProfilePin] = useState('');
  const [profileMsg, setProfileMsg] = useState<PanelFeedback>(null);
  const [showAddProfile, setShowAddProfile] = useState(false);
  const [auditEvents, setAuditEvents] = useState<{ time: string; ip: string; profile: string; action: string }[]>([]);
  const [auditFilter, setAuditFilter] = useState('');
  const [auditMsg, setAuditMsg] = useState<PanelFeedback>(null);

  const loadStorage = useCallback(async () => {
    try {
      const res = await request('/api/storage/overview?days=30');
      setStorage(await res.json() as StorageOverview);
    } catch { /* ignore */ }
  }, []);

  const loadEcosystem = useCallback(async () => {
    try {
      const [sRes, fRes] = await Promise.all([
        request('/api/sync/config'),
        request('/api/fleet/overview'),
      ]);
      const sData = await sRes.json() as SyncConfig;
      setSyncCfg(sData);
      setTraktId(sData.traktClientId || '');
      setDoubanId(sData.doubanUserId || '');
      const fData = await fRes.json() as { nodes: typeof fleetNodes };
      setFleetNodes(fData.nodes || []);
    } catch { /* ignore */ }
  }, []);

  const loadSecurity = useCallback(async () => {
    try {
      const [pRes, aRes] = await Promise.all([
        request('/api/profiles'),
        request('/api/audit-log'),
      ]);
      const pData = await pRes.json() as { profiles: UserProfile[] };
      setProfiles(pData.profiles || []);
      setCurrentProfile(activeProfileId());
      const aData = await aRes.json() as { items: typeof auditEvents };
      setAuditEvents(aData.items || []);
    } catch { /* ignore */ }
  }, []);

  useEffect(() => {
    if (domain === 'storage') void loadStorage();
    else if (domain === 'ecosystem') void loadEcosystem();
    else if (domain === 'security') void loadSecurity();
  }, [domain, loadStorage, loadEcosystem, loadSecurity]);

  useEffect(() => {
    const syncTheme = () => setLocalThemeMode(getThemeMode());
    window.addEventListener('cloud-torrent:theme-change', syncTheme);
    return () => window.removeEventListener('cloud-torrent:theme-change', syncTheme);
  }, []);

  if (domain === 'storage') {
    const candidates = [...(storage?.watchedOld || []), ...(storage?.unimportedDownloads || [])];
    const toggleId = (id: string) => setSelectedCleanup(prev => { const n = new Set(prev); if (n.has(id)) n.delete(id); else n.add(id); return n; });

    const runCleanup = async () => {
      if (selectedCleanup.size === 0) return;
      setStorageBusy(true); setStorageMsg(null);
      try {
        const res = await request('/api/storage/cleanup', {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ confirm: true, itemIds: [...selectedCleanup] }),
        });
        const data = await res.json() as { deleted: string[]; freedBytes: number };
        setSelectedCleanup(new Set());
        setStorageMsg({ text: t`Deleted ${data.deleted.length} item(s), freed ${bytes(data.freedBytes)}.` });
        await loadStorage();
      } catch (err) { setStorageMsg({ text: errorMessage(err), error: true }); }
      finally { setStorageBusy(false); }
    };

    const scanJunk = async () => {
      setJunkBusy(true); setJunkMsg(null);
      try {
        const res = await request('/api/storage/junk-preview');
        const data = await res.json() as { items: typeof junkItems };
        setJunkItems(data.items || []);
        if (!(data.items || []).length) setJunkMsg({ text: t('No leftover samples, NFOs, or empty folders found.') });
      } catch (err) { setJunkMsg({ text: errorMessage(err), error: true }); }
      finally { setJunkBusy(false); }
    };

    const sweepJunk = async () => {
      if (junkItems.length === 0) return;
      setJunkBusy(true); setJunkMsg(null);
      try {
        const res = await request('/api/storage/junk-clean', {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ confirm: true, paths: junkItems.map(j => j.path) }),
        });
        const data = await res.json() as { deleted: string[]; freedBytes: number };
        setJunkItems([]);
        setJunkMsg({ text: t`Swept ${data.deleted.length} junk item(s), freed ${bytes(data.freedBytes)}.` });
        await loadStorage();
      } catch (err) { setJunkMsg({ text: errorMessage(err), error: true }); }
      finally { setJunkBusy(false); }
    };

    const reclaimableBytes = candidates.reduce((sum, item) => sum + (item.size || 0), 0);

    return <>
      <div className="settings-card">
        <div className="settings-card-header">
          <div>
            <h3>{t('Storage Guardian & cleanup')}</h3>
            <p className="muted">{t('Monitor real filesystem capacity across Downloads and Media roots, reclaim space from old watched files, and sweep post-import leftovers.')}</p>
          </div>
          <div className="settings-card-badges">
            {storage && <span className="status-pill" data-status={storage.lowSpace ? 'error' : 'complete'}>
              {storage.lowSpace ? t('Low disk space') : t('Healthy')}
            </span>}
            <button type="button" className="small secondary" disabled={storageBusy} onClick={() => void loadStorage()}>{t('Refresh')}</button>
          </div>
        </div>
        {!storage ? <SkeletonRows count={2} label={t('Loading settings…')} /> : <div className="storage-roots">
          {storage.roots.map(root => <div key={root.path} className={`storage-root-card${root.lowSpace ? ' low-space' : ''}`}>
            <div className="storage-root-head">
              <strong>{root.name}</strong>
              <span className="muted">{bytes(root.freeBytes)} {t('free')} / {bytes(root.totalBytes)}</span>
            </div>
            <progress max={100} value={Math.min(100, Math.round(root.usedPct))} />
            <div className="muted">{root.path} · {root.usedPct.toFixed(1)}%</div>
          </div>)}
        </div>}
        {renderPanelFeedback(storageMsg)}
      </div>

      <details className="settings-disclosure-card" open={candidates.length > 0 && storage?.lowSpace}>
        <summary>
          <div className="settings-disclosure-title">
            <strong>{t('Cleanup candidates')}</strong>
            <span className="muted">{t('Watched over 30 days or unimported staged files')}</span>
          </div>
          <span className="status-pill" data-status={candidates.length > 0 ? 'queued' : 'complete'}>
            {candidates.length > 0 ? `${candidates.length} · ${bytes(reclaimableBytes)}` : t('Clean')}
          </span>
        </summary>
        <div className="settings-disclosure-body">
          {candidates.length > 0 ? <div className="storage-cleanup-list">
            {candidates.slice(0, 20).map(item => <label key={item.itemId} className="cleanup-row">
              <input type="checkbox" checked={selectedCleanup.has(item.itemId)} onChange={() => toggleId(item.itemId)} />
              <span>{item.title} <span className="muted">({item.reason === 'watched_old' ? t('Watched') : t('Unimported')} · {bytes(item.size)})</span></span>
            </label>)}
            <div className="settings-inline-actions">
              <button type="button" className="small danger" disabled={storageBusy || selectedCleanup.size === 0} onClick={() => void runCleanup()}>
                {t`Delete selected (${selectedCleanup.size})`}
              </button>
            </div>
          </div> : <EmptyState compact icon="check" title={t('No old watched or unimported cleanup candidates found.')} />}
        </div>
      </details>

      <details className="settings-disclosure-card" open={junkItems.length > 0 || !!enrichStatus?.running}>
        <summary>
          <div className="settings-disclosure-title">
            <strong>{t('Post-import junk & subtitle enrichment')}</strong>
            <span className="muted">{t('Sweep leftover samples, NFO files, empty folders, or batch-fill Chinese subtitles')}</span>
          </div>
          <span className="status-pill" data-status={junkItems.length > 0 ? 'queued' : 'waiting'}>
            {junkItems.length > 0 ? `${junkItems.length}` : t('On demand')}
          </span>
        </summary>
        <div className="settings-disclosure-body">
          <div className="settings-inline-actions">
            <button type="button" className="small secondary" disabled={junkBusy} onClick={() => void scanJunk()}>{t('Scan post-import junk & empty folders')}</button>
            {junkItems.length > 0 && <button type="button" className="small danger" disabled={junkBusy} onClick={() => void sweepJunk()}>{t`Sweep junk (${junkItems.length})`}</button>}
            <button type="button" className="small secondary" onClick={async () => {
              try {
                const res = await request('/api/media-library/batch-enrich', { method: 'POST' });
                setEnrichStatus(await res.json() as typeof enrichStatus);
              } catch (err) { setJunkMsg({ text: errorMessage(err), error: true }); }
            }}>{t('Batch fill missing Chinese subtitles')}</button>
            {enrichStatus && <button type="button" className="small secondary" onClick={async () => {
              try { const res = await request('/api/media-library/batch-enrich'); setEnrichStatus(await res.json() as typeof enrichStatus); } catch { /* ignore */ }
            }}>{t('Refresh')}</button>}
          </div>
          {enrichStatus && <p className="muted" role="status">{enrichStatus.running ? '⏳ ' : '✓ '}{enrichStatus.processed}/{enrichStatus.total} ({enrichStatus.succeeded} saved){enrichStatus.lastItem ? ` · ${enrichStatus.lastItem}` : ''}</p>}
          {junkItems.length > 0 && <div className="storage-cleanup-list">
            {junkItems.slice(0, 20).map(j => <div key={j.path} className="muted">🧹 {j.path} ({j.reason === 'sample_clip' ? t('Sample clip') : j.reason === 'empty_dir' ? t('Empty folder') : j.reason === 'junk_sidecar' ? t('Junk file') : t(j.reason)} · {bytes(j.size)})</div>)}
          </div>}
          {renderPanelFeedback(junkMsg)}
        </div>
      </details>
    </>;
  }

  if (domain === 'ecosystem') {
    const params = new URLSearchParams({ url: location.origin, name: instanceTitle });
    if (lanUrl.trim()) params.set('lan', lanUrl.trim());
    const pairingUri = `cloudtorrent://connect?${params.toString()}`;
    let qrSvg = '';
    try { qrSvg = qrCodeToSvg(pairingUri); } catch { qrSvg = ''; }
    const bookmarkletCode = `javascript:(function(){var links=[...document.querySelectorAll('a[href]')].map(a=>a.href).filter(h=>/^(magnet:|ed2k:\\/\\/)/i.test(h));if(!links.length){alert('No magnet or eD2K links found on this page.');return;}var pick=prompt('Send to Cloud Torrent ('+links.length+' found):',links[0]);if(!pick)return;window.open('${location.origin}/?add='+encodeURIComponent(pick),'_blank');})();`;

    const saveSync = async () => {
      setSyncMsg(null);
      try {
        await request('/api/sync/config', {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ traktClientId: traktId.trim(), ...(traktToken.trim() ? { traktAccessToken: traktToken.trim() } : {}), doubanUserId: doubanId.trim() }),
        });
        setTraktToken(''); await loadEcosystem(); setSyncMsg({ text: t('Sync settings saved.') });
      } catch (err) { setSyncMsg({ text: errorMessage(err), error: true }); }
    };
    const pushTrakt = async () => {
      setSyncMsg(null);
      try { await request('/api/sync/trakt/push', { method: 'POST' }); setSyncMsg({ text: t('Watch history pushed to Trakt.') }); }
      catch (err) { setSyncMsg({ text: errorMessage(err), error: true }); }
    };
    const importCsv = async () => {
      if (!csvText.trim()) return;
      setSyncMsg(null);
      try {
        const res = await request('/api/sync/import/csv', { method: 'POST', headers: { 'Content-Type': 'text/csv; charset=utf-8' }, body: csvText });
        const data = await res.json() as { importedHistory: number; importedWatchlist: number };
        setCsvText(''); setSyncMsg({ text: t`Imported ${data.importedHistory} watched and ${data.importedWatchlist} watchlist item(s).` });
      } catch (err) { setSyncMsg({ text: errorMessage(err), error: true }); }
    };
    const addFleetNode = async () => {
      if (!fleetUrl.trim()) return;
      setFleetMsg(null);
      try {
        await request('/api/fleet/nodes', {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name: fleetName.trim(), baseUrl: fleetUrl.trim(), username: fleetUser.trim(), password: fleetPass }),
        });
        setFleetName(''); setFleetUrl(''); setFleetUser(''); setFleetPass('');
        await loadEcosystem(); setFleetMsg({ text: t('Fleet node saved.') });
      } catch (err) { setFleetMsg({ text: errorMessage(err), error: true }); }
    };

    const onlineFleet = fleetNodes.filter(n => n.online).length;
    const syncDirty = Boolean(
      traktId.trim() !== (syncCfg?.traktClientId || '') ||
      doubanId.trim() !== (syncCfg?.doubanUserId || '') ||
      traktToken.trim(),
    );
    const discardSync = () => {
      setTraktId(syncCfg?.traktClientId || '');
      setDoubanId(syncCfg?.doubanUserId || '');
      setTraktToken('');
      setSyncMsg(null);
    };

    const toggleDesktopNotify = async (checked: boolean) => {
      if (!checked) {
        setDesktopNotify(false);
        try { localStorage.removeItem('cloud-torrent:desktop-notify'); } catch { /* ignore */ }
        return;
      }
      if (typeof Notification !== 'function') {
        setPairMsg({ text: t('Desktop notifications are not supported in this browser.'), error: true });
        return;
      }
      const perm = Notification.permission === 'granted' ? 'granted' : await Notification.requestPermission();
      if (perm === 'granted') {
        setDesktopNotify(true);
        try { localStorage.setItem('cloud-torrent:desktop-notify', '1'); } catch { /* ignore */ }
        setPairMsg({ text: t('Desktop notifications enabled') });
      } else {
        setDesktopNotify(false);
        setPairMsg({ text: t('Notification permission was declined.'), error: true });
      }
    };

    return <>
      <div className="settings-card">
        <div className="settings-card-header">
          <div>
            <h3>{t('Appearance & browser notifications')}</h3>
            <p className="muted">{t('Choose Dark cinema, Light, or Follow system theme for this browser.')}</p>
          </div>
          <SegmentedControl
            label={t('Appearance')}
            value={themeMode}
            onChange={mode => { setThemeMode(mode); setLocalThemeMode(mode); }}
            choices={[
              { value: 'dark', label: t('Dark') },
              { value: 'light', label: t('Light') },
              { value: 'system', label: t('Auto') },
            ]}
          />
        </div>
        <div className="settings-checks">
          <SwitchField name="BrowserDesktopNotify" checked={desktopNotify} onChange={e => void toggleDesktopNotify(e.currentTarget.checked)}>
            {t('Browser desktop notification when background downloads complete')}
          </SwitchField>
        </div>
      </div>

      <details className="settings-disclosure-card" id="mobile-pairing-details" open>
        <summary>
          <div className="settings-disclosure-title">
            <strong>{t('Mobile app pairing (Android & iOS)')}</strong>
            <span className="muted">{t('QR code and zero-password pairing URI with optional home LAN fast path')}</span>
          </div>
          <span className="status-pill" data-status={lanUrl.trim() ? 'complete' : 'waiting'}>
            {lanUrl.trim() ? t('LAN + WAN') : t('Ready')}
          </span>
        </summary>
        <div className="settings-disclosure-body">
          <div className="pairing-qr-layout">
            <div id="mobile-pairing-qr" className="pairing-qr-box" aria-label={t('Mobile pairing QR code')} dangerouslySetInnerHTML={{ __html: qrSvg }} />
            <div className="pairing-qr-fields">
              <label htmlFor="mobile-pairing-lan">{t('Optional local LAN address (auto-fast path on home Wi-Fi)')}
                <input id="mobile-pairing-lan" value={lanUrl} placeholder="http://192.168.1.10:3000" onChange={e => {
                  const v = e.currentTarget.value;
                  setLanUrl(v);
                  try { localStorage.setItem('ct.pairingLanUrl', v.trim()); } catch { /* ignore */ }
                }} />
              </label>
              <div className="pairing-link-row">
                <input id="mobile-pairing-uri" className="readonly-input" readOnly value={pairingUri} aria-label={t('Mobile pairing link')} onFocus={e => e.currentTarget.select()} />
                <button id="mobile-pairing-copy" type="button" className="small secondary" onClick={async () => {
                  try { await navigator.clipboard.writeText(pairingUri); setPairMsg({ text: t('Mobile pairing link copied') }); }
                  catch { setPairMsg({ text: t('Could not copy to clipboard'), error: true }); }
                }}>{t('Copy pairing link')}</button>
              </div>
              {renderPanelFeedback(pairMsg)}
            </div>
          </div>
        </div>
      </details>

      <details className="settings-disclosure-card">
        <summary>
          <div className="settings-disclosure-title">
            <strong>{t('Trakt & Douban watch sync')}</strong>
            <span className="muted">{t('Sync watch history with Trakt or import/export Douban CSV lists')}</span>
          </div>
          <span className="status-pill" data-status={syncCfg?.traktConnected ? 'complete' : 'waiting'}>
            {syncCfg?.traktConnected ? t('Connected') : t('Optional')}
          </span>
        </summary>
        <div className="settings-disclosure-body">
          <div className="settings-grid">
            <label>{t('Trakt Client ID')}<input value={traktId} onChange={e => setTraktId(e.currentTarget.value)} placeholder="Trakt API Client ID" /></label>
            <label>{t('Trakt Access Token')}<input type="password" value={traktToken} onChange={e => setTraktToken(e.currentTarget.value)} placeholder={syncCfg?.traktConnected ? '••••••••' : 'OAuth Bearer Token'} /></label>
            <label>{t('Douban User ID (optional)')}<input value={doubanId} onChange={e => setDoubanId(e.currentTarget.value)} placeholder="12345678" /></label>
          </div>
          <div className="settings-inline-actions">
            <button type="button" className="small secondary" disabled={!syncCfg?.traktConnected} onClick={() => void pushTrakt()}>{t('Push history to Trakt')}</button>
            <a className="button small secondary" href="/api/sync/export/csv" download="cloud-torrent-watch-history.csv">{t('Export CSV')}</a>
          </div>
          <label className="csv-import-label">{t('Import Douban / Trakt CSV (Title, Year, Kind, Status)')}
            <textarea rows={3} value={csvText} onChange={e => setCsvText(e.currentTarget.value)} placeholder="Title,Year,Kind,Status&#10;Dune: Part Two,2024,movie,watched" />
          </label>
          <div className="settings-inline-actions">
            <button type="button" className="small secondary" disabled={!csvText.trim()} onClick={() => void importCsv()}>{t('Import CSV')}</button>
            {renderPanelFeedback(syncMsg)}
          </div>
        </div>
      </details>

      <details className="settings-disclosure-card">
        <summary>
          <div className="settings-disclosure-title">
            <strong>{t('Advanced device tools: Bookmarklet & Telegram Bot')}</strong>
            <span className="muted">{t('One-click magnet capture from any webpage plus Telegram remote commands')}</span>
          </div>
          <span className="status-pill" data-status="complete">{t('Zero-install')}</span>
        </summary>
        <div className="settings-disclosure-body">
          <p className="muted">{t('Copy the zero-install Bookmarklet below into a browser bookmark to send magnet/eD2K links from any webpage with one click. When Telegram notifications are enabled, your authorized chat also accepts /status, /find, /add and /import.')}</p>
          <div className="pairing-link-row">
            <input className="readonly-input" readOnly value={bookmarkletCode} onFocus={e => e.currentTarget.select()} aria-label={t('Browser Bookmarklet')} />
            <button type="button" className="small secondary" onClick={async () => {
              try { await navigator.clipboard.writeText(bookmarkletCode); setBookmarkletMsg({ text: t('Bookmarklet copied.') }); }
              catch { setBookmarkletMsg({ text: t('Could not copy to clipboard'), error: true }); }
            }}>{t('Copy Bookmarklet')}</button>
          </div>
          {renderPanelFeedback(bookmarkletMsg)}
        </div>
      </details>

      <details className="settings-disclosure-card">
        <summary>
          <div className="settings-disclosure-title">
            <strong>{t('Advanced device tools: Multi-node fleet federation')}</strong>
            <span className="muted">{t('Connect peer Cloud Torrent servers (e.g. overseas download node + home NAS) for unified status, cross-node streaming, and remote pulls.')}</span>
          </div>
          <span className="status-pill" data-status={onlineFleet > 0 ? 'complete' : 'waiting'}>
            {fleetNodes.length > 0 ? `${onlineFleet}/${fleetNodes.length} ${t('Healthy')}` : t('Single node')}
          </span>
        </summary>
        <div className="settings-disclosure-body">
          <div className="settings-inline-actions">
            <button type="button" className="small secondary" onClick={() => setShowAddFleet(v => !v)}>
              {showAddFleet ? t('Cancel') : `+ ${t('Add peer node')}`}
            </button>
            <button type="button" className="small secondary" onClick={() => void loadEcosystem()}>{t('Refresh')}</button>
          </div>
          {fleetNodes.length > 0 && <div className="storage-roots">
            {fleetNodes.map(n => <div key={n.id} className="storage-root-card">
              <div className="storage-root-head">
                <strong>{n.online ? '🟢' : '🔴'} {n.name}</strong>
                <button type="button" className="icon-button small secondary" aria-label={t('Delete')} onClick={async () => {
                  await request(`/api/fleet/nodes/${encodeURIComponent(n.id)}`, { method: 'DELETE' });
                  await loadEcosystem();
                }}>{actionIcon('close')}</button>
              </div>
              <div className="muted">{n.baseUrl}{n.version ? ` · v${n.version}` : ''}</div>
              <div className="muted">{n.online ? t`${n.torrents} transfers · ${n.libraryCount ?? 0} titles · ${bytes(n.freeBytes)} free` : (n.error ? t(n.error) : t('Offline'))}</div>
            </div>)}
          </div>}
          {showAddFleet && <div className="settings-inline-form">
            <div className="settings-grid">
              <label>{t('Node name')}<input value={fleetName} onChange={e => setFleetName(e.currentTarget.value)} placeholder="HKPXY / Home NAS" /></label>
              <label>{t('Node URL')}<input value={fleetUrl} onChange={e => setFleetUrl(e.currentTarget.value)} placeholder="https://hkpxy.example.com" /></label>
              <label>{t('Username (optional)')}<input value={fleetUser} onChange={e => setFleetUser(e.currentTarget.value)} /></label>
              <label>{t('Password (optional)')}<input type="password" value={fleetPass} onChange={e => setFleetPass(e.currentTarget.value)} /></label>
            </div>
            <div className="settings-inline-actions">
              <button type="button" className="small primary" disabled={!fleetUrl.trim()} onClick={async () => { await addFleetNode(); setShowAddFleet(false); }}>{t('Add peer node')}</button>
            </div>
          </div>}
          {renderPanelFeedback(fleetMsg)}
        </div>
      </details>

      {syncDirty && <div className="panel-actions settings-actions is-dirty">
        <p data-dirty="true" role="status" aria-live="polite">{t('Unsaved changes')}</p>
        <button type="button" onClick={discardSync}>{t('Discard changes')}</button>
        <button type="button" className="primary" onClick={() => void saveSync()}>{t('Save settings')}</button>
      </div>}
    </>;
  }

  const switchProfile = async (p: UserProfile) => {
    setProfileMsg(null);
    if (p.hasPin && p.id !== currentProfile) {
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
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ pin }),
        });
      } catch (err) { setProfileMsg({ text: errorMessage(err), error: true }); return; }
    } else {
      try {
        await request(`/api/profiles/${encodeURIComponent(p.id)}/verify`, {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ pin: '' }),
        });
      } catch (err) { setProfileMsg({ text: errorMessage(err), error: true }); return; }
    }
    setActiveProfileId(p.id);
    setCurrentProfile(p.id);
    setProfileMsg({ text: t`Switched profile to ${p.name}.` });
    onProfileChanged?.();
  };
  const createProfile = async () => {
    if (!newProfileName.trim()) return;
    setProfileMsg(null);
    try {
      await request('/api/profiles', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: newProfileName.trim(), role: newProfileRole, avatar: newProfileRole === 'kid' ? '🧸' : newProfileRole === 'admin' ? '🎬' : '🍿', pin: newProfilePin.trim() || undefined }),
      });
      setNewProfileName(''); setNewProfilePin('');
      await loadSecurity(); setProfileMsg({ text: t('Profile saved.') });
    } catch (err) { setProfileMsg({ text: errorMessage(err), error: true }); }
  };

  const filteredAudit = auditFilter
    ? auditEvents.filter(ev => ev.action.toLowerCase().includes(auditFilter.toLowerCase()) || ev.profile.toLowerCase().includes(auditFilter.toLowerCase()))
    : auditEvents;

  return <>
    <div className="settings-card">
      <div className="settings-card-header">
        <div>
          <h3>{t('Family profiles')}</h3>
          <p className="muted">{t('Each profile keeps its own Continue Watching, watch history and favorites. Viewer and Kid profiles cannot delete NAS files or edit settings.')}</p>
        </div>
        <div className="settings-card-badges">
          <span className="badge">{profiles.length}</span>
          <button type="button" className="small secondary" onClick={() => setShowAddProfile(v => !v)}>
            {showAddProfile ? t('Cancel') : `+ ${t('Add profile')}`}
          </button>
        </div>
      </div>
      <div className="profile-pills">
        {profiles.map(p => <div key={p.id} className={`profile-pill${p.id === currentProfile ? ' active' : ''}`}>
          <button type="button" className={`small ${p.id === currentProfile ? 'primary' : 'secondary'}`} onClick={() => void switchProfile(p)}>
            {p.avatar} {p.name} ({p.role === 'admin' ? t('Admin') : p.role === 'kid' ? t('Kid') : t('Viewer')}){p.hasPin ? ' 🔒' : ''}
          </button>
          {p.id !== 'default' && <button type="button" className="icon-button small secondary" aria-label={t('Delete')} onClick={async () => {
            await request(`/api/profiles/${encodeURIComponent(p.id)}`, { method: 'DELETE' });
            if (currentProfile === p.id) { setActiveProfileId('default'); setCurrentProfile('default'); onProfileChanged?.(); }
            await loadSecurity();
          }}>{actionIcon('close')}</button>}
        </div>)}
      </div>
      {showAddProfile && <div className="settings-inline-form">
        <div className="settings-grid">
          <label>{t('New profile name')}<input value={newProfileName} onChange={e => setNewProfileName(e.currentTarget.value)} placeholder={t('e.g. Kids, Guest')} /></label>
          <label>{t('Role')}
            <select value={newProfileRole} onChange={e => setNewProfileRole(e.currentTarget.value as 'admin' | 'viewer' | 'kid')}>
              <option value="viewer">{t('Viewer (watch only)')}</option>
              <option value="kid">{t('Kid (watch only)')}</option>
              <option value="admin">{t('Admin (full access)')}</option>
            </select>
          </label>
          <label>{t('Optional PIN')}<input type="password" inputMode="numeric" value={newProfilePin} onChange={e => setNewProfilePin(e.currentTarget.value)} placeholder="1234" /></label>
        </div>
        <div className="settings-inline-actions">
          <button type="button" className="small primary" disabled={!newProfileName.trim()} onClick={async () => { await createProfile(); setShowAddProfile(false); }}>{t('Add profile')}</button>
        </div>
      </div>}
      {renderPanelFeedback(profileMsg)}
    </div>

    <details className="settings-disclosure-card">
      <summary>
        <div className="settings-disclosure-title">
          <strong>{t('Security audit log & session')}</strong>
          <span className="muted">{t('Inspect administrative actions, sign-in attempts, and manage browser sessions')}</span>
        </div>
        <span className="badge">{auditEvents.length}</span>
      </summary>
      <div className="settings-disclosure-body">
        <div className="settings-inline-actions">
          <input type="search" autoComplete="off" value={auditFilter} onChange={e => setAuditFilter(e.currentTarget.value)} placeholder={t('Filter audit events…')} aria-label={t('Filter audit events')} />
          <button type="button" className="small secondary" onClick={() => void loadSecurity()}>{t('Refresh audit log')}</button>
          <button type="button" className="small danger" onClick={async () => {
            try { await request('/api/auth/logout', { method: 'POST' }); setAuditMsg({ text: t('Session cookie cleared.') }); location.assign('/login'); }
            catch (err) { setAuditMsg({ text: errorMessage(err), error: true }); }
          }}>{t('Sign out session')}</button>
          {renderPanelFeedback(auditMsg)}
        </div>
        {filteredAudit.length > 0 && <div className="storage-cleanup-list">
          {filteredAudit.slice(0, 25).map((ev, i) => <div key={`${ev.time}-${i}`} className="muted">{ev.time} · {ev.ip} · {ev.profile} · <strong>{ev.action}</strong></div>)}
        </div>}
      </div>
    </details>
  </>;
}
