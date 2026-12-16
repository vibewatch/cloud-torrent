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
interface AuthStatusInfo {
  authEnabled: boolean;
  authenticated: boolean;
  oidcEnabled?: boolean;
  oidcProviderName?: string;
  proxyAuthEnabled?: boolean;
  proxyLogoutUrl?: string;
  user?: { userId: string; username: string; displayName?: string; role: string; authMethod?: string };
}
interface AuthUserRecord {
  id: string; username: string; email?: string; displayName?: string;
  role: 'admin' | 'member' | 'viewer' | 'kid';
  status: 'active' | 'invited';
  invitePending?: boolean;
  disabled?: boolean;
}
interface AuthTokenItem {
  id: string; kind: string; name: string; prefix: string; username: string;
  role: string; scopes: string[]; createdAt: number; lastUsedAt?: number; lastIp?: string;
}
interface AuthSessionItem {
  jti: string; username: string; role: string; authMethod: string; ip?: string; createdAt: number;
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
  const [oneTimePairUri, setOneTimePairUri] = useState('');
  const [oneTimePairExp, setOneTimePairExp] = useState(0);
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
  const [fleetToken, setFleetToken] = useState('');
  const [fleetMsg, setFleetMsg] = useState<PanelFeedback>(null);
  const [showAddFleet, setShowAddFleet] = useState(false);

  const [authStatus, setAuthStatus] = useState<AuthStatusInfo | null>(null);
  const [authUsers, setAuthUsers] = useState<AuthUserRecord[]>([]);
  const [inviteEmail, setInviteEmail] = useState('');
  const [inviteRole, setInviteRole] = useState<'admin' | 'member' | 'viewer' | 'kid'>('viewer');
  const [inviteLink, setInviteLink] = useState('');
  const [inviteMsg, setInviteMsg] = useState<PanelFeedback>(null);
  const [authTokens, setAuthTokens] = useState<AuthTokenItem[]>([]);
  const [authSessions, setAuthSessions] = useState<AuthSessionItem[]>([]);
  const [currentSessionJti, setCurrentSessionJti] = useState('');
  const [newTokenName, setNewTokenName] = useState('');
  const [newTokenKind, setNewTokenKind] = useState<'api' | 'fleet' | 'metrics'>('api');
  const [createdTokenSecret, setCreatedTokenSecret] = useState('');
  const [tokenMsg, setTokenMsg] = useState<PanelFeedback>(null);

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
      const [statusRes, pRes, tokRes, sessRes] = await Promise.all([
        request('/api/auth/status'),
        request('/api/profiles'),
        request('/api/auth/tokens'),
        request('/api/auth/sessions'),
      ]);
      const stData = await statusRes.json() as AuthStatusInfo;
      setAuthStatus(stData);
      const pData = await pRes.json() as { profiles: UserProfile[] };
      setProfiles(pData.profiles || []);
      setCurrentProfile(activeProfileId());
      const tokData = await tokRes.json() as { items: AuthTokenItem[] };
      setAuthTokens(tokData.items || []);
      const sessData = await sessRes.json() as { items: AuthSessionItem[]; currentJti?: string };
      setAuthSessions(sessData.items || []);
      setCurrentSessionJti(sessData.currentJti || '');

      const isAdmin = !stData.authEnabled || stData.user?.role === 'admin';
      if (isAdmin) {
        const [uRes, aRes] = await Promise.all([
          request('/api/auth/users'),
          request('/api/audit-log'),
        ]);
        const uData = await uRes.json() as { items: AuthUserRecord[] };
        setAuthUsers(uData.items || []);
        const aData = await aRes.json() as { items: typeof auditEvents };
        setAuditEvents(aData.items || []);
      } else {
        setAuthUsers([]);
        setAuditEvents([]);
      }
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
    const basePairingUri = `cloudtorrent://connect?${params.toString()}`;
    const hasLiveCode = Boolean(oneTimePairUri && oneTimePairExp > Math.floor(Date.now() / 1000));
    const pairingUri = hasLiveCode ? oneTimePairUri : basePairingUri;
    let qrSvg = '';
    try { qrSvg = qrCodeToSvg(pairingUri); } catch { qrSvg = ''; }
    const generateOneTimePairing = async () => {
      setPairMsg(null);
      try {
        const res = await request('/api/auth/device/pair', {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ lanUrl: lanUrl.trim() }),
        });
        const data = await res.json() as { pairingUri: string; expiresAt: number };
        setOneTimePairUri(data.pairingUri);
        setOneTimePairExp(data.expiresAt);
        setPairMsg({ text: t('One-time 60s pairing QR ready. Scan on your phone to sign in without typing a password.') });
      } catch (err) { setPairMsg({ text: errorMessage(err), error: true }); }
    };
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
          body: JSON.stringify({
            name: fleetName.trim(),
            baseUrl: fleetUrl.trim(),
            bearerToken: fleetToken.trim(),
            username: fleetUser.trim(),
            password: fleetPass,
          }),
        });
        setFleetName(''); setFleetUrl(''); setFleetUser(''); setFleetPass(''); setFleetToken('');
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
                <button id="mobile-pairing-code" type="button" className="small primary" onClick={() => void generateOneTimePairing()}>
                  {hasLiveCode ? t('Refresh 60s code') : t('60s token QR')}
                </button>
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
              <label>{t('Service token (recommended)')}<input type="password" value={fleetToken} onChange={e => setFleetToken(e.currentTarget.value)} placeholder="ct_node_..." /></label>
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

  const isAdmin = !authStatus?.authEnabled || authStatus?.user?.role === 'admin';
  const roleLabel = (role: string) => (
    role === 'admin' ? t('Admin') : role === 'member' ? t('Member') : role === 'kid' ? t('Kid') : t('Viewer')
  );

  const sendInvite = async () => {
    const email = inviteEmail.trim();
    if (!email) return;
    setInviteMsg(null);
    setInviteLink('');
    try {
      const res = await request('/api/auth/invites', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email, role: inviteRole }),
      });
      const data = await res.json() as { inviteUrl: string };
      setInviteEmail('');
      setInviteLink(data.inviteUrl || '');
      await loadSecurity();
      setInviteMsg({ text: t('Invite created. Share the link below or let them sign in with a matching social email.') });
    } catch (err) { setInviteMsg({ text: errorMessage(err), error: true }); }
  };

  const createScopedToken = async () => {
    const name = newTokenName.trim();
    if (!name) return;
    setTokenMsg(null);
    setCreatedTokenSecret('');
    try {
      const res = await request('/api/auth/tokens', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name, kind: newTokenKind }),
      });
      const data = await res.json() as { token: string };
      setNewTokenName('');
      setCreatedTokenSecret(data.token || '');
      await loadSecurity();
      setTokenMsg({ text: t('Token created. Copy it now — it will not be shown again.') });
    } catch (err) { setTokenMsg({ text: errorMessage(err), error: true }); }
  };

  return <>
    {isAdmin && <div className="settings-card">
      <div className="settings-card-header">
        <div>
          <h3>{t('Users & email invites')}</h3>
          <p className="muted">{t('Invite family or friends by email. They can sign in via matching Social/OIDC email or activate with a password using the one-time link.')}</p>
        </div>
        <div className="settings-card-badges">
          {authStatus?.oidcEnabled && <span className="status-pill" data-status="complete">{authStatus.oidcProviderName || 'OIDC'}</span>}
          {authStatus?.proxyAuthEnabled && <span className="status-pill" data-status="complete">{t('Proxy SSO')}</span>}
          <span className="badge">{authUsers.length}</span>
        </div>
      </div>
      <div className="settings-inline-actions">
        <input type="email" autoComplete="off" value={inviteEmail} onChange={e => setInviteEmail(e.currentTarget.value)} placeholder="friend@example.com" aria-label={t('Invite email')} />
        <select value={inviteRole} onChange={e => setInviteRole(e.currentTarget.value as 'admin' | 'member' | 'viewer' | 'kid')} aria-label={t('Role')}>
          <option value="viewer">{t('Viewer (watch only)')}</option>
          <option value="member">{t('Member (can add downloads & share)')}</option>
          <option value="kid">{t('Kid (watch only)')}</option>
          <option value="admin">{t('Admin (full access)')}</option>
        </select>
        <button type="button" className="small primary" disabled={!inviteEmail.trim()} onClick={() => void sendInvite()}>{t('Create invite')}</button>
      </div>
      {inviteLink && <div className="pairing-link-row">
        <input className="readonly-input" readOnly value={inviteLink} onFocus={e => e.currentTarget.select()} aria-label={t('Invite link')} />
        <button type="button" className="small secondary" onClick={async () => {
          try { await navigator.clipboard.writeText(inviteLink); setInviteMsg({ text: t('Invite link copied.') }); }
          catch { setInviteMsg({ text: t('Could not copy to clipboard'), error: true }); }
        }}>{t('Copy invite link')}</button>
      </div>}
      {authUsers.length > 0 && <div className="profile-pills">
        {authUsers.map(u => <div key={u.id} className="profile-pill">
          <span className="small">
            <strong>{u.displayName || u.username}</strong>
            {u.email && u.email !== u.displayName ? ` (${u.email})` : ''} · {roleLabel(u.role)}
            {u.status === 'invited' ? ` · ${t('Invited')}` : ''}
            {u.disabled ? ` · ${t('Disabled')}` : ''}
          </span>
          <button type="button" className="icon-button small secondary" aria-label={t('Delete')} onClick={async () => {
            try {
              await request(`/api/auth/users/${encodeURIComponent(u.id)}`, { method: 'DELETE' });
              await loadSecurity();
            } catch (err) { setInviteMsg({ text: errorMessage(err), error: true }); }
          }}>{actionIcon('close')}</button>
        </div>)}
      </div>}
      {renderPanelFeedback(inviteMsg)}
    </div>}

    <details className="settings-disclosure-card">
      <summary>
        <div className="settings-disclosure-title">
          <strong>{t('Paired devices, API tokens & sessions')}</strong>
          <span className="muted">{t('Manage mobile Bearer tokens, Fleet/Metrics service tokens, and active browser sessions')}</span>
        </div>
        <span className="badge">{authTokens.length + authSessions.length}</span>
      </summary>
      <div className="settings-disclosure-body">
        <div className="settings-inline-actions">
          <input value={newTokenName} onChange={e => setNewTokenName(e.currentTarget.value)} placeholder={t('Token name (e.g. HKPXY Fleet, Prometheus)')} aria-label={t('Token name')} />
          <select value={newTokenKind} onChange={e => setNewTokenKind(e.currentTarget.value as 'api' | 'fleet' | 'metrics')} aria-label={t('Token type')}>
            <option value="api">{t('API (read-only)')}</option>
            {isAdmin && <option value="fleet">{t('Fleet node')}</option>}
            {isAdmin && <option value="metrics">{t('Prometheus metrics')}</option>}
          </select>
          <button type="button" className="small primary" disabled={!newTokenName.trim()} onClick={() => void createScopedToken()}>{t('Create token')}</button>
        </div>
        {createdTokenSecret && <div className="pairing-link-row">
          <input className="readonly-input" readOnly value={createdTokenSecret} onFocus={e => e.currentTarget.select()} aria-label={t('Generated token')} />
          <button type="button" className="small secondary" onClick={async () => {
            try { await navigator.clipboard.writeText(createdTokenSecret); setTokenMsg({ text: t('Token copied.') }); }
            catch { setTokenMsg({ text: t('Could not copy to clipboard'), error: true }); }
          }}>{t('Copy')}</button>
        </div>}
        {renderPanelFeedback(tokenMsg)}
        {authTokens.length > 0 && <div className="storage-cleanup-list">
          {authTokens.map(tok => <div key={tok.id} className="profile-pill">
            <span className="muted"><strong>{tok.name}</strong> ({tok.kind}) · {tok.prefix}… · {roleLabel(tok.role)}{tok.lastIp ? ` · ${tok.lastIp}` : ''}</span>
            <button type="button" className="icon-button small secondary" aria-label={t('Revoke')} onClick={async () => {
              try { await request(`/api/auth/tokens/${encodeURIComponent(tok.id)}`, { method: 'DELETE' }); await loadSecurity(); }
              catch (err) { setTokenMsg({ text: errorMessage(err), error: true }); }
            }}>{actionIcon('close')}</button>
          </div>)}
        </div>}
        {authSessions.length > 0 && <div className="storage-cleanup-list">
          {authSessions.map(sess => <div key={sess.jti} className="profile-pill">
            <span className="muted"><strong>{sess.username}</strong> ({roleLabel(sess.role)}) · {sess.authMethod}{sess.ip ? ` · ${sess.ip}` : ''}{sess.jti === currentSessionJti ? ` · ${t('Current')}` : ''}</span>
            <button type="button" className="icon-button small secondary" aria-label={t('Revoke')} onClick={async () => {
              try { await request(`/api/auth/sessions/${encodeURIComponent(sess.jti)}`, { method: 'DELETE' }); await loadSecurity(); }
              catch (err) { setTokenMsg({ text: errorMessage(err), error: true }); }
            }}>{actionIcon('close')}</button>
          </div>)}
        </div>}
      </div>
    </details>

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
            try {
              const res = await request('/api/auth/logout', { method: 'POST' });
              const data = await res.json().catch(() => ({})) as { logoutUrl?: string };
              setAuditMsg({ text: t('Session cookie cleared.') });
              location.assign(data.logoutUrl || '/login');
            } catch (err) { setAuditMsg({ text: errorMessage(err), error: true }); }
          }}>{t('Sign out session')}</button>
          {isAdmin && <button type="button" className="small danger" onClick={async () => {
            try {
              await request('/api/auth/logout-all', { method: 'POST' });
              setAuditMsg({ text: t('All sessions signed out.') });
              location.assign('/login');
            } catch (err) { setAuditMsg({ text: errorMessage(err), error: true }); }
          }}>{t('Sign out all')}</button>}
          {renderPanelFeedback(auditMsg)}
        </div>
        {filteredAudit.length > 0 && <div className="storage-cleanup-list">
          {filteredAudit.slice(0, 25).map((ev, i) => <div key={`${ev.time}-${i}`} className="muted">{ev.time} · {ev.ip} · {ev.profile} · <strong>{ev.action}</strong></div>)}
        </div>}
      </div>
    </details>
  </>;
}
