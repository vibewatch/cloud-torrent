import { useEffect, useState, type FormEvent } from 'react';
import { getBrowserMediaCapabilities, subscribeBrowserMediaCapabilities, type BrowserMediaCapabilities } from './codec-capabilities';
import { SwitchField } from './controls';
import { t } from './i18n';
import type {
  BuiltinIndexerStatus,
  CustomIndexer,
  IntegrationsState,
  KeyCredentialStatus,
  SubscriptionRule,
} from './types';
import { errorMessage, request } from './utils';

export type SettingsTab = 'general' | 'storage' | 'providers' | 'indexers' | 'playback' | 'ecosystem' | 'security';

interface Props {
  tab: Exclude<SettingsTab, 'general'>;
  refreshSeq?: number;
  mediaAvailable: boolean;
  onNotice: (message: string) => void;
  onIndexersChanged?: () => void;
  onSubscriptionsChanged?: () => void;
}

const DOMAIN_LABELS: Record<string, () => string> = {
  video: () => t('Film & TV'),
  archive: () => t('Books & Archives'),
  games: () => t('Games'),
  anime: () => t('Anime'),
  software: () => t('Software & OS'),
};

function credentialBadge(status: KeyCredentialStatus): string {
  if (!status.configured) return t('Public fallback');
  if (status.source === 'env') return `${t('Environment key')} · ${status.preview || '••••'}`;
  return `${t('Saved key')} · ${status.preview || '••••'}`;
}

export function SettingsIntegrations({ tab, refreshSeq = 0, mediaAvailable, onNotice, onIndexersChanged, onSubscriptionsChanged }: Props) {
  const [data, setData] = useState<IntegrationsState | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [busyKey, setBusyKey] = useState('');
  const [feedback, setFeedback] = useState<Record<string, { text: string; error: boolean }>>({});
  const [browserCaps, setBrowserCaps] = useState<BrowserMediaCapabilities>(() => getBrowserMediaCapabilities());

  useEffect(() => subscribeBrowserMediaCapabilities(setBrowserCaps), []);

  const [tmdbDraft, setTmdbDraft] = useState('');
  const [omdbDraft, setOmdbDraft] = useState('');
  const [osKeyDraft, setOsKeyDraft] = useState('');
  const [osUaDraft, setOsUaDraft] = useState('');
  const [assrtDraft, setAssrtDraft] = useState('');
  const [proxyDraft, setProxyDraft] = useState('');

  // Scheduled rate limit drafts
  const [schedEnabled, setSchedEnabled] = useState(false);
  const [schedStart, setSchedStart] = useState('23:00');
  const [schedEnd, setSchedEnd] = useState('07:00');
  const [schedDays, setSchedDays] = useState<number[]>([]);
  const [schedDownKiB, setSchedDownKiB] = useState('0');
  const [schedUpKiB, setSchedUpKiB] = useState('0');

  // Notification drafts
  const [notifEnabled, setNotifEnabled] = useState(false);
  const [notifWebhookUrl, setNotifWebhookUrl] = useState('');
  const [notifWebhookSecret, setNotifWebhookSecret] = useState('');
  const [notifTelegramToken, setNotifTelegramToken] = useState('');
  const [notifTelegramChat, setNotifTelegramChat] = useState('');
  const [notifBarkUrl, setNotifBarkUrl] = useState('');
  const [notifFeishuUrl, setNotifFeishuUrl] = useState('');
  const [notifWecomUrl, setNotifWecomUrl] = useState('');
  const [notifOnDownload, setNotifOnDownload] = useState(true);
  const [notifOnImport, setNotifOnImport] = useState(true);
  const [notifOnWatchlist, setNotifOnWatchlist] = useState(true);
  const [notifOnLowDisk, setNotifOnLowDisk] = useState(true);
  const [notifLowDiskGb, setNotifLowDiskGb] = useState('10');

  // Subscriptions state & drafts
  const [subscriptions, setSubscriptions] = useState<SubscriptionRule[]>([]);
  const [editingSubId, setEditingSubId] = useState('');
  const [subName, setSubName] = useState('');
  const [subKind, setSubKind] = useState<'rss' | 'search'>('rss');
  const [subUrl, setSubUrl] = useState('');
  const [subQuery, setSubQuery] = useState('');
  const [subProtocol, setSubProtocol] = useState<'all' | 'bt' | 'p2p'>('all');
  const [subInclude, setSubInclude] = useState('');
  const [subExclude, setSubExclude] = useState('');
  const [subMinQuality, setSubMinQuality] = useState('');
  const [subInterval, setSubInterval] = useState('30');
  const [subAutoDownload, setSubAutoDownload] = useState(true);
  const [subPreferZh, setSubPreferZh] = useState(false);

  const [mirrorDrafts, setMirrorDrafts] = useState<Record<string, string>>({});
  const [expandedBuiltin, setExpandedBuiltin] = useState<Record<string, boolean>>({});
  const [customName, setCustomName] = useState('');
  const [customKind, setCustomKind] = useState<'html' | 'rss' | 'torznab'>('html');
  const [customUrl, setCustomUrl] = useState('');
  const [customApiKey, setCustomApiKey] = useState('');
  const [customCookie, setCustomCookie] = useState('');

  const load = async (externalSignal?: AbortSignal) => {
    setLoading(true);
    setError('');
    try {
      const timeoutSignal = AbortSignal.timeout(10000);
      const signal = externalSignal ? AbortSignal.any([externalSignal, timeoutSignal]) : timeoutSignal;
      const resp = await request('/api/integrations', { cache: 'no-store', signal });
      if (externalSignal?.aborted) return;
      const parsed = await resp.json() as IntegrationsState;
      if (externalSignal?.aborted) return;
      setData(parsed);
      setOsUaDraft(parsed.openSubtitlesUserAgent || '');
      if (parsed.rateSchedule) {
        setSchedEnabled(!!parsed.rateSchedule.enabled);
        setSchedStart(parsed.rateSchedule.startTime || '23:00');
        setSchedEnd(parsed.rateSchedule.endTime || '07:00');
        setSchedDays(Array.isArray(parsed.rateSchedule.daysOfWeek) ? parsed.rateSchedule.daysOfWeek : []);
        setSchedDownKiB(String(Math.round((parsed.rateSchedule.downloadRateLimit || 0) / 1024)));
        setSchedUpKiB(String(Math.round((parsed.rateSchedule.uploadRateLimit || 0) / 1024)));
      }
      if (parsed.notifications) {
        setNotifEnabled(!!parsed.notifications.enabled);
        setNotifTelegramChat(parsed.notifications.telegramChatId || '');
        setNotifOnDownload(!!parsed.notifications.onDownloadDone);
        setNotifOnImport(!!parsed.notifications.onImportDone);
        setNotifOnWatchlist(!!parsed.notifications.onWatchlistMatch);
        setNotifOnLowDisk(!!parsed.notifications.onLowDisk);
        setNotifLowDiskGb(String(parsed.notifications.lowDiskThresholdGb || 10));
      }
      const mirrors: Record<string, string> = {};
      for (const item of parsed.builtinIndexers || []) {
        mirrors[item.id] = item.mirrorHost || '';
      }
      setMirrorDrafts(mirrors);
      try {
        const subResp = await request('/api/subscriptions', { cache: 'no-store', signal });
        if (!externalSignal?.aborted) {
          const subJson = await subResp.json() as { items?: SubscriptionRule[] };
          if (Array.isArray(subJson.items)) setSubscriptions(subJson.items);
        }
      } catch { /* subscriptions panel degrades silently */ }
    } catch (err) {
      if (externalSignal?.aborted) return;
      setError(errorMessage(err));
    } finally {
      if (!externalSignal?.aborted) setLoading(false);
    }
  };

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, []);

  useEffect(() => {
    setFeedback({});
  }, [tab]);

  useEffect(() => {
    if (tab !== 'playback' || loading || !data) return;
    const controller = new AbortController();
    void request('/api/subscriptions', {
      cache: 'no-store',
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
    }).then(resp => resp.json() as Promise<{ items?: SubscriptionRule[] }>).then(parsed => {
      if (!controller.signal.aborted && Array.isArray(parsed.items)) setSubscriptions(parsed.items);
    }).catch(() => {});
    return () => controller.abort();
  }, [tab, refreshSeq]);

  const clearFeedback = (key: string) => {
    setFeedback(prev => prev[key]?.text ? { ...prev, [key]: { text: '', error: false } } : prev);
  };

  const savePatch = async (key: string, payload: Record<string, unknown>, successMsg?: string) => {
    setBusyKey(key);
    setFeedback(prev => ({ ...prev, [key]: { text: '', error: false } }));
    try {
      const resp = await request('/api/integrations', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
        signal: AbortSignal.timeout(12000),
      });
      const updated = await resp.json() as IntegrationsState;
      setData(updated);
      if ('indexerOverrides' in payload) {
        const mirrors: Record<string, string> = {};
        for (const item of updated.builtinIndexers || []) {
          mirrors[item.id] = item.mirrorHost || '';
        }
        setMirrorDrafts(mirrors);
      }
      if ('indexerOverrides' in payload || 'upsertCustomIndexer' in payload || 'deleteCustomIndexerId' in payload) {
        onIndexersChanged?.();
      }
      if (successMsg) {
        setFeedback(prev => ({ ...prev, [key]: { text: successMsg, error: false } }));
        onNotice(successMsg);
      }
      return true;
    } catch (err) {
      setFeedback(prev => ({ ...prev, [key]: { text: errorMessage(err), error: true } }));
      return false;
    } finally {
      setBusyKey('');
    }
  };

  const runTest = async (key: string, payload: Record<string, unknown>) => {
    setBusyKey(`test:${key}`);
    setFeedback(prev => ({ ...prev, [key]: { text: t('Testing connection…'), error: false } }));
    try {
      const resp = await request('/api/integrations/test', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
        signal: AbortSignal.timeout(20000),
      });
      const result = await resp.json() as { detail?: string };
      setFeedback(prev => ({ ...prev, [key]: { text: result.detail || t('Connection verified.'), error: false } }));
      if (payload.provider === 'builtin-indexer') {
        try {
          const refreshed = await request('/api/integrations', { cache: 'no-store', signal: AbortSignal.timeout(8000) });
          setData(await refreshed.json() as IntegrationsState);
          onIndexersChanged?.();
        } catch { /* keep current view if background refresh fails */ }
      }
    } catch (err) {
      setFeedback(prev => ({ ...prev, [key]: { text: errorMessage(err), error: true } }));
      if (payload.provider === 'builtin-indexer') {
        try {
          const refreshed = await request('/api/integrations', { cache: 'no-store', signal: AbortSignal.timeout(8000) });
          setData(await refreshed.json() as IntegrationsState);
          onIndexersChanged?.();
        } catch { /* keep current view if background refresh fails */ }
      }
    } finally {
      setBusyKey('');
    }
  };

  if (loading && !data) {
    return <div className="settings-card"><p className="muted" role="status">{t('Loading settings…')}</p></div>;
  }
  if (error && !data) {
    return <div className="settings-card">
      <p className="torrent-error" role="alert">{error}</p>
      <div><button type="button" className="small secondary" onClick={() => { void load(); }}>{t('Retry')}</button></div>
    </div>;
  }
  if (!data) return null;

  if (tab === 'providers') {
    const providersDirty = Boolean(
      tmdbDraft.trim() || omdbDraft.trim() || osKeyDraft.trim() || assrtDraft.trim() || proxyDraft.trim() ||
      osUaDraft !== (data.openSubtitlesUserAgent || ''),
    );
    const discardProviders = () => {
      setTmdbDraft(''); setOmdbDraft(''); setOsKeyDraft(''); setAssrtDraft(''); setProxyDraft('');
      setOsUaDraft(data.openSubtitlesUserAgent || '');
      setFeedback({});
    };
    const saveAllProviders = async () => {
      const payload: Record<string, unknown> = {};
      if (tmdbDraft.trim()) payload.tmdbApiKey = tmdbDraft.trim();
      if (omdbDraft.trim()) payload.omdbApiKey = omdbDraft.trim();
      if (osKeyDraft.trim()) payload.openSubtitlesApiKey = osKeyDraft.trim();
      if (osUaDraft !== (data.openSubtitlesUserAgent || '')) payload.openSubtitlesUserAgent = osUaDraft.trim();
      if (assrtDraft.trim()) payload.assrtApiToken = assrtDraft.trim();
      if (proxyDraft.trim()) payload.outboundProxy = proxyDraft.trim();
      if (!Object.keys(payload).length) return;
      if (await savePatch('providers:all', payload, t('Provider settings saved.'))) {
        setTmdbDraft(''); setOmdbDraft(''); setOsKeyDraft(''); setAssrtDraft(''); setProxyDraft('');
      }
    };
    const renderKeyCard = (
      id: 'tmdb' | 'omdb' | 'opensubtitles' | 'assrt',
      title: string,
      description: string,
      status: KeyCredentialStatus,
      draft: string,
      setDraft: (value: string) => void,
      saveField: string,
      clearField: string,
      extra?: React.ReactNode,
    ) => {
      const msg = feedback[id];
      const busy = busyKey === id || busyKey === `test:${id}`;
      return <details className="settings-disclosure-card" key={id} data-provider-card={id} open={id === 'tmdb' || Boolean(msg?.text)}>
        <summary>
          <div className="settings-disclosure-title">
            <strong>{title}</strong>
            <span className="muted">{description}</span>
          </div>
          <span className="status-pill" data-status={status.configured ? 'complete' : 'waiting'}>{credentialBadge(status)}</span>
        </summary>
        <div className="settings-disclosure-body">
        <div className="settings-grid">
          <label htmlFor={`integration-key-${id}`}>
            {t('API key')}
            <input
              id={`integration-key-${id}`}
              type="password"
              autoComplete="off"
              value={draft}
              placeholder={status.configured ? `${t('Keep existing key')} (${status.preview || '••••'})` : t('Paste API key')}
              onChange={event => { setDraft(event.currentTarget.value); clearFeedback(id); }}
            />
          </label>
          {extra}
        </div>
        <div className="settings-inline-actions">
          <button
            type="button"
            className="small primary"
            disabled={busy || (!draft.trim() && (id !== 'opensubtitles' || osUaDraft === data.openSubtitlesUserAgent))}
            onClick={async () => {
              const payload: Record<string, unknown> = {};
              if (draft.trim()) payload[saveField] = draft.trim();
              if (id === 'opensubtitles') payload.openSubtitlesUserAgent = osUaDraft.trim();
              if (await savePatch(id, payload, t('API key saved.'))) setDraft('');
            }}>
            {t('Save key')}
          </button>
          <button
            type="button"
            className="small secondary"
            disabled={busy || (!draft.trim() && !status.configured)}
            onClick={() => {
              void runTest(id, {
                provider: id,
                apiKey: draft.trim() || undefined,
                userAgent: id === 'opensubtitles' ? osUaDraft.trim() || undefined : undefined,
              });
            }}>
            {t('Test key')}
          </button>
          {status.source === 'saved' && <button
            type="button"
            className="small secondary"
            disabled={busy}
            onClick={() => { void savePatch(id, { [clearField]: true }, t('Saved API key cleared.')); }}>
            {t('Clear')}
          </button>}
          {msg?.text && <span className={msg.error ? 'torrent-error' : 'muted'} role={msg.error ? 'alert' : 'status'}>{msg.text}</span>}
        </div>
        </div>
      </details>;
    };

    return <>
      {renderKeyCard(
        'tmdb',
        'TMDB (The Movie Database)',
        t('Enriches Movies & TV posters, Chinese/English synopses, cast, directors and episode titles.'),
        data.tmdb,
        tmdbDraft,
        setTmdbDraft,
        'tmdbApiKey',
        'clearTmdbApiKey',
      )}
      {renderKeyCard(
        'omdb',
        'OMDb (IMDb ratings & metadata)',
        t('Provides IMDb ratings, runtimes and fallback English plot summaries for new releases.'),
        data.omdb,
        omdbDraft,
        setOmdbDraft,
        'omdbApiKey',
        'clearOmdbApiKey',
      )}
      {renderKeyCard(
        'opensubtitles',
        'OpenSubtitles REST API v1',
        t('Searches exact video-hash and IMDb-matched Chinese & English subtitles right inside the player.'),
        data.openSubtitles,
        osKeyDraft,
        setOsKeyDraft,
        'openSubtitlesApiKey',
        'clearOpenSubtitlesApiKey',
        <label htmlFor="integration-opensubtitles-ua">
          {t('User-Agent')}
          <input
            id="integration-opensubtitles-ua"
            value={osUaDraft}
            placeholder="CloudTorrent v1.0"
            onChange={event => setOsUaDraft(event.currentTarget.value)}
          />
        </label>,
      )}
      {renderKeyCard(
        'assrt',
        'ASSRT (Chinese Subtitles)',
        t('Searches Chinese SRT/ASS subtitles by title alongside built-in zero-key Shooter file-hash lookup.'),
        data.assrt || { configured: false, source: 'none' },
        assrtDraft,
        setAssrtDraft,
        'assrtApiToken',
        'clearAssrtApiToken',
      )}
      {(() => {
        const proxyStatus = data.outboundProxy || { configured: false, source: 'none' };
        const busy = busyKey === 'proxy' || busyKey === 'test:proxy';
        const msg = feedback.proxy;
        return <details className="settings-disclosure-card" data-integration-provider="proxy" open={proxyStatus.configured || Boolean(msg?.text)}>
          <summary>
            <div className="settings-disclosure-title">
              <strong>{t('Outbound network proxy')}</strong>
              <span className="muted">{t('Optional HTTP, HTTPS, or SOCKS5 proxy for TMDB, Wikidata, movie posters, online subtitles, RSS feeds, and search indexers.')}</span>
            </div>
            <span className="status-pill" data-status={proxyStatus.configured ? 'complete' : 'waiting'}>
              {proxyStatus.configured ? `${proxyStatus.source === 'env' ? t('Environment proxy') : t('Saved proxy')} · ${proxyStatus.preview || '••••'}` : t('Direct connection')}
            </span>
          </summary>
          <div className="settings-disclosure-body">
          <div className="settings-grid">
            <label htmlFor="integration-outbound-proxy">
              {t('Proxy URL')}
              <input
                id="integration-outbound-proxy"
                autoComplete="off"
                value={proxyDraft}
                placeholder={proxyStatus.configured ? t('Enter new proxy URL to replace saved value') : 'socks5h://127.0.0.1:1080 or http://127.0.0.1:7890'}
                onChange={event => { setProxyDraft(event.currentTarget.value); clearFeedback('proxy'); }}
              />
            </label>
          </div>
          <div className="settings-inline-actions">
            <button type="button" className="small primary" disabled={busy || !proxyDraft.trim()}
              onClick={async () => {
                const ok = await savePatch('proxy', { outboundProxy: proxyDraft.trim() }, t('Outbound proxy saved.'));
                if (ok) setProxyDraft('');
              }}>
              {t('Save')}
            </button>
            <button type="button" className="small secondary" disabled={busy || (!proxyDraft.trim() && !proxyStatus.configured)}
              onClick={() => { void runTest('proxy', { provider: 'proxy', url: proxyDraft.trim() || undefined }); }}>
              {t('Test')}
            </button>
            {proxyStatus.source === 'saved' && <button type="button" className="small secondary" disabled={busy}
              onClick={() => { void savePatch('proxy', { clearOutboundProxy: true }, t('Outbound proxy cleared.')); }}>
              {t('Clear')}
            </button>}
            {msg?.text && <span className={msg.error ? 'torrent-error' : 'muted'} role={msg.error ? 'alert' : 'status'}>{msg.text}</span>}
          </div>
          </div>
        </details>;
      })()}
      {(providersDirty || busyKey === 'providers:all') && <div className={`panel-actions settings-actions${providersDirty ? ' is-dirty' : ''}`}>
        <p data-dirty={String(providersDirty)} role="status" aria-live="polite">
          {busyKey === 'providers:all' ? t('Saving…') : t('Unsaved changes')}
        </p>
        <button type="button" disabled={busyKey === 'providers:all'} onClick={discardProviders}>{t('Discard changes')}</button>
        <button type="button" className="primary" disabled={busyKey === 'providers:all'} onClick={() => void saveAllProviders()}>{t('Save settings')}</button>
      </div>}
    </>;
  }

  if (tab === 'indexers') {
    const updateBuiltin = (item: BuiltinIndexerStatus, patch: { enabled?: boolean; mirrorHost?: string; weightBoost?: number }) => {
      void savePatch(`builtin:${item.id}`, {
        indexerOverrides: {
          [item.id]: {
            enabled: patch.enabled ?? item.enabled,
            mirrorHost: (patch.mirrorHost ?? mirrorDrafts[item.id] ?? item.mirrorHost ?? '').trim(),
            weightBoost: patch.weightBoost ?? (item.weightBoost || 1),
          },
        },
      }, t('Indexer updated.'));
    };

    const submitCustom = async (event: FormEvent) => {
      event.preventDefault();
      if (!customName.trim() || !customUrl.trim()) return;
      const ok = await savePatch('custom:add', {
        upsertCustomIndexer: {
          name: customName.trim(),
          kind: customKind,
          url: customUrl.trim(),
          apiKey: customApiKey.trim() || undefined,
          cookie: customCookie.trim() || undefined,
          enabled: true,
        },
      }, t('Custom indexer added.'));
      if (ok) {
        setCustomName('');
        setCustomUrl('');
        setCustomApiKey('');
        setCustomCookie('');
      }
    };

    const toggleCustom = (item: CustomIndexer) => {
      void savePatch(`custom:${item.id}`, {
        upsertCustomIndexer: {
          id: item.id,
          name: item.name,
          kind: item.kind,
          url: item.url,
          categories: item.categories,
          enabled: !item.enabled,
        },
      });
    };

    const deleteCustom = (item: CustomIndexer) => {
      void savePatch(`custom:${item.id}`, { deleteCustomIndexerId: item.id }, t('Custom indexer removed.'));
    };

    return <>
      <div className="settings-card">
        <h3>{t('Built-in public indexers')}</h3>
        <p className="muted">{t('Built-in multi-mirror indexers rank healthy servers automatically without requiring Jackett. Set custom mirror hostnames or priority weights per site.')}</p>
        <div className="settings-indexer-list">
          {data.builtinIndexers.map(item => {
            const key = `builtin:${item.id}`;
            const busy = busyKey === key || busyKey === `test:${key}`;
            const mirror = mirrorDrafts[item.id] ?? item.mirrorHost ?? '';
            const hasMirrors = (item.defaultMirrors?.length ?? 0) > 0 || !!item.mirrorHost;
            const msg = feedback[key];
            const isOpen = !!expandedBuiltin[item.id];
            return <div className="settings-indexer-row" key={item.id} data-builtin-indexer={item.id}>
              <div className="settings-indexer-main">
                <div className="settings-indexer-summary">
                  <div className="settings-indexer-title">
                    <strong>{t(item.name)}</strong>
                    {(item.domains || []).map(domain => <span className="badge" key={domain}>{(DOMAIN_LABELS[domain] || (() => domain))()}</span>)}
                    <span className="status-pill" data-status={!item.enabled ? 'paused' : (item.status === 'unavailable' || item.status === 'down') ? 'error' : item.status === 'degraded' ? 'queued' : item.status === 'untested' ? 'waiting' : 'complete'}>
                      {!item.enabled ? t('Disabled') : `${t('Score')} ${item.effectiveScore ?? 100}${item.latencyMs ? ` · ${item.latencyMs}ms` : ''}`}
                    </span>
                  </div>
                  <div className="settings-inline-actions">
                    <button type="button" className="small secondary" disabled={busy}
                      onClick={() => { void runTest(key, { provider: 'builtin-indexer', id: item.id }); }}>
                      {t('Test')}
                    </button>
                    <button type="button" className="small secondary" disabled={busy}
                      onClick={() => updateBuiltin(item, { enabled: !item.enabled })}>
                      {item.enabled ? t('Disable') : t('Enable')}
                    </button>
                    <button type="button" className="small secondary" aria-expanded={isOpen}
                      onClick={() => setExpandedBuiltin(prev => ({ ...prev, [item.id]: !prev[item.id] }))}>
                      {isOpen ? t('Done') : t('Configure')}
                    </button>
                  </div>
                </div>
                {isOpen && <div className="settings-indexer-controls settings-inline-form">
                  {hasMirrors && <label className="settings-inline-field">
                    <span>{t('Mirror host')}</span>
                    <input
                      value={mirror}
                      placeholder={item.defaultMirrors?.[0] || item.preferredHost || 'example.org'}
                      aria-label={`${item.name} ${t('Mirror host')}`}
                      onChange={event => setMirrorDrafts(prev => ({ ...prev, [item.id]: event.currentTarget.value }))}
                    />
                  </label>}
                  <label className="settings-inline-field">
                    <span>{t('Priority weight')}</span>
                    <select
                      value={String(item.weightBoost || 1)}
                      aria-label={`${item.name} ${t('Priority weight')}`}
                      disabled={busy}
                      onChange={event => updateBuiltin(item, { weightBoost: Number(event.currentTarget.value) || 1 })}>
                      <option value="0.5">0.5×</option>
                      <option value="1">1.0× ({t('Default')})</option>
                      <option value="1.5">1.5×</option>
                      <option value="2">2.0×</option>
                      <option value="3">3.0×</option>
                    </select>
                  </label>
                  {hasMirrors && <button
                    type="button"
                    className="small primary"
                    disabled={busy || mirror.trim() === (item.mirrorHost || '')}
                    onClick={() => updateBuiltin(item, { mirrorHost: mirror })}>
                    {t('Save mirror')}
                  </button>}
                </div>}
                {msg?.text && <p className={msg.error ? 'torrent-error' : 'muted'} role={msg.error ? 'alert' : 'status'}>{msg.text}</p>}
              </div>
            </div>;
          })}
        </div>
      </div>

      <div className="settings-card">
        <h3>{t('Custom indexers (HTML magnet / RSS / Torznab)')}</h3>
        <p className="muted">{t('Add any public magnet site, private tracker passkey RSS feed, or Torznab endpoint directly. Include {q} in the URL to pass the search query.')}</p>
        {data.customIndexers.length > 0 && <div className="settings-indexer-list">
          {data.customIndexers.map(item => {
            const key = `custom:${item.id}`;
            const busy = busyKey === key || busyKey === `test:${key}`;
            const msg = feedback[key];
            return <div className="settings-indexer-row" key={item.id} data-custom-indexer={item.id}>
              <div className="settings-indexer-main">
                <div className="settings-indexer-title">
                  <strong>{item.name}</strong>
                  <span className="badge">{item.kind.toUpperCase()}</span>
                  {item.hasCookie && <span className="badge">{t('Cookie')} {item.cookiePreview}</span>}
                  {item.hasApiKey && <span className="badge">{t('API key')} {item.apiKeyPreview}</span>}
                </div>
                <p className="muted settings-indexer-url">{item.url}</p>
                <div className="settings-inline-actions">
                  <button type="button" className="small secondary" disabled={busy}
                    onClick={() => { void runTest(key, { provider: 'custom-indexer', id: item.id, kind: item.kind, url: item.url }); }}>
                    {t('Test')}
                  </button>
                  <button type="button" className="small secondary" disabled={busy} onClick={() => toggleCustom(item)}>
                    {item.enabled ? t('Disable') : t('Enable')}
                  </button>
                  <button type="button" className="small danger" disabled={busy} onClick={() => deleteCustom(item)}>
                    {t('Remove')}
                  </button>
                  {msg?.text && <span className={msg.error ? 'torrent-error' : 'muted'} role={msg.error ? 'alert' : 'status'}>{msg.text}</span>}
                </div>
              </div>
            </div>;
          })}
        </div>}

        <form className="settings-custom-indexer-form" onSubmit={submitCustom} onInput={() => clearFeedback('custom:add')} onChange={() => clearFeedback('custom:add')}>
          <div className="settings-grid">
            <label htmlFor="custom-indexer-name">
              {t('Indexer name')}
              <input id="custom-indexer-name" required value={customName} placeholder="BT Hub / My PT RSS"
                onChange={event => setCustomName(event.currentTarget.value)} />
            </label>
            <label htmlFor="custom-indexer-kind">
              {t('Protocol')}
              <select id="custom-indexer-kind" value={customKind}
                onChange={event => setCustomKind(event.currentTarget.value as 'html' | 'rss' | 'torznab')}>
                <option value="html">{t('HTML magnet scraper (Jackett-free)')}</option>
                <option value="rss">{t('RSS / Private Tracker Passkey feed')}</option>
                <option value="torznab">{t('Torznab API')}</option>
              </select>
            </label>
            <label htmlFor="custom-indexer-url">
              {t('Search or feed URL')}
              <input id="custom-indexer-url" type="url" required value={customUrl}
                placeholder="https://example.org/search?q={q}"
                onChange={event => setCustomUrl(event.currentTarget.value)} />
            </label>
            <label htmlFor="custom-indexer-auth">
              {customKind === 'torznab' ? t('Torznab API key (optional)') : t('Cookie header for private trackers (optional)')}
              {customKind === 'torznab' ? (
                <input id="custom-indexer-auth" type="password" autoComplete="off" value={customApiKey}
                  placeholder={t('Optional API key')} onChange={event => setCustomApiKey(event.currentTarget.value)} />
              ) : (
                <input id="custom-indexer-auth" type="password" autoComplete="off" value={customCookie}
                  placeholder="uid=...; pass=..." onChange={event => setCustomCookie(event.currentTarget.value)} />
              )}
            </label>
          </div>
          <div className="settings-inline-actions">
            <button type="submit" className="small primary" disabled={busyKey === 'custom:add' || !customName.trim() || !customUrl.trim()}>
              {t('Add custom indexer')}
            </button>
            <button type="button" className="small secondary" disabled={busyKey === 'test:custom:add' || !customUrl.trim()}
              onClick={() => {
                void runTest('custom:add', {
                  provider: 'custom-indexer',
                  name: customName.trim() || 'Test',
                  kind: customKind,
                  url: customUrl.trim(),
                  apiKey: customApiKey.trim() || undefined,
                  cookie: customCookie.trim() || undefined,
                });
              }}>
              {t('Test URL')}
            </button>
            {feedback['custom:add']?.text && <span className={feedback['custom:add'].error ? 'torrent-error' : 'muted'}
              role={feedback['custom:add'].error ? 'alert' : 'status'}>{feedback['custom:add'].text}</span>}
          </div>
        </form>
      </div>
    </>;
  }

  const directReady = browserCaps.hevc10.supported || browserCaps.hevc8.supported
    ? t('4K & HDR ready')
    : t('HD ready');
  const fallbackReady = !mediaAvailable
    ? t('Unavailable')
    : data.hardwareEncoder ? t('Hardware accelerated') : t('Automatic');
  const enhanceReady = browserCaps.webgpu || browserCaps.webgl2
    ? t('Cinema picture & spatial sound')
    : t('Standard');

  const weekdayNames = [t('Sun'), t('Mon'), t('Tue'), t('Wed'), t('Thu'), t('Fri'), t('Sat')];
  const toggleSchedDay = (day: number) => {
    setSchedDays(prev => prev.includes(day) ? prev.filter(d => d !== day) : [...prev, day].sort((a, b) => a - b));
  };

  const saveRateSchedule = async (event: FormEvent) => {
    event.preventDefault();
    const downBytes = Math.max(0, Math.round((Number(schedDownKiB) || 0) * 1024));
    const upBytes = Math.max(0, Math.round((Number(schedUpKiB) || 0) * 1024));
    await savePatch('rateSchedule', {
      rateSchedule: {
        enabled: schedEnabled,
        startTime: schedStart.trim(),
        endTime: schedEnd.trim(),
        daysOfWeek: schedDays,
        downloadRateLimit: downBytes,
        uploadRateLimit: upBytes,
      },
    }, t('Speed schedule saved.'));
  };

  const saveNotifications = async (event: FormEvent) => {
    event.preventDefault();
    const patch: Record<string, unknown> = {
      enabled: notifEnabled,
      telegramChatId: notifTelegramChat.trim(),
      onDownloadDone: notifOnDownload,
      onImportDone: notifOnImport,
      onWatchlistMatch: notifOnWatchlist,
      onLowDisk: notifOnLowDisk,
      lowDiskThresholdGb: Math.max(1, Math.round(Number(notifLowDiskGb) || 10)),
    };
    if (notifWebhookUrl.trim()) patch.webhookUrl = notifWebhookUrl.trim();
    if (notifWebhookSecret.trim()) patch.webhookSecret = notifWebhookSecret.trim();
    if (notifTelegramToken.trim()) patch.telegramBotToken = notifTelegramToken.trim();
    if (notifBarkUrl.trim()) patch.barkUrl = notifBarkUrl.trim();
    if (notifFeishuUrl.trim()) patch.feishuWebhookUrl = notifFeishuUrl.trim();
    if (notifWecomUrl.trim()) patch.wecomWebhookUrl = notifWecomUrl.trim();
    const ok = await savePatch('notifications', { notifications: patch }, t('Notification settings saved.'));
    if (ok) {
      setNotifWebhookUrl('');
      setNotifWebhookSecret('');
      setNotifTelegramToken('');
      setNotifBarkUrl('');
      setNotifFeishuUrl('');
      setNotifWecomUrl('');
    }
  };

  const sendTestNotification = async () => {
    setBusyKey('test:notifications');
    setFeedback(prev => ({ ...prev, notifications: { text: t('Sending test notification…'), error: false } }));
    try {
      const resp = await request('/api/integrations/notifications/test', {
        method: 'POST',
        signal: AbortSignal.timeout(20000),
      });
      const result = await resp.json() as { ok?: boolean; results?: { channel: string; ok: boolean; error?: string }[] };
      const summary = (result.results || []).map(r => `${r.channel}: ${r.ok ? 'OK' : (r.error || 'failed')}`).join(' · ');
      setFeedback(prev => ({ ...prev, notifications: { text: summary || t('Test notification sent.'), error: !result.ok } }));
    } catch (err) {
      setFeedback(prev => ({ ...prev, notifications: { text: errorMessage(err), error: true } }));
    } finally {
      setBusyKey('');
    }
  };

  const refreshSubscriptions = async () => {
    const resp = await request('/api/subscriptions', { cache: 'no-store', signal: AbortSignal.timeout(10000) });
    const parsed = await resp.json() as { items?: SubscriptionRule[] };
    if (Array.isArray(parsed.items)) setSubscriptions(parsed.items);
  };

  const resetSubscriptionDraft = () => {
    setEditingSubId('');
    setSubName('');
    setSubKind('rss');
    setSubUrl('');
    setSubQuery('');
    setSubProtocol('all');
    setSubInclude('');
    setSubExclude('');
    setSubMinQuality('');
    setSubInterval('30');
    setSubAutoDownload(true);
    setSubPreferZh(false);
  };

  const keywordsText = (value?: string | string[]) => Array.isArray(value) ? value.join(', ') : (value || '');

  const startEditSubscription = (rule: SubscriptionRule) => {
    clearFeedback('subscriptions');
    setEditingSubId(rule.id);
    setSubName(rule.name);
    setSubKind(rule.kind);
    setSubUrl(rule.feedUrl || rule.url || '');
    setSubQuery(rule.query || '');
    setSubProtocol((rule.protocol as 'all' | 'bt' | 'p2p') || 'all');
    setSubInclude(keywordsText(rule.includeKeywords));
    setSubExclude(keywordsText(rule.excludeKeywords));
    setSubMinQuality(!rule.minQuality || rule.minQuality === 'any' ? '' : rule.minQuality);
    setSubInterval(String(rule.intervalMinutes || 30));
    setSubAutoDownload(rule.autoDownload !== false);
    setSubPreferZh(Boolean(rule.preferChineseSub));
  };

  const createSubscription = async (event: FormEvent) => {
    event.preventDefault();
    if (!subName.trim()) return;
    if (subKind === 'rss' && !subUrl.trim()) return;
    if (subKind === 'search' && !subQuery.trim()) return;
    const isEditing = Boolean(editingSubId);
    const existingRule = isEditing ? subscriptions.find(item => item.id === editingSubId) : undefined;
    setBusyKey('sub:add');
    setFeedback(prev => ({ ...prev, subscriptions: { text: '', error: false } }));
    try {
      const normalizeKeywords = (raw: string) => raw.split(/[,，]/).map(s => s.trim()).filter(Boolean).join(', ');
      await request('/api/subscriptions', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          id: isEditing ? editingSubId : undefined,
          name: subName.trim(),
          kind: subKind,
          feedUrl: subKind === 'rss' ? subUrl.trim() : undefined,
          query: subKind === 'search' ? subQuery.trim() : undefined,
          protocol: subKind === 'search' ? subProtocol : undefined,
          includeKeywords: normalizeKeywords(subInclude),
          excludeKeywords: normalizeKeywords(subExclude),
          minQuality: subMinQuality || 'any',
          preferChineseSub: subPreferZh,
          intervalMinutes: Math.max(15, Number(subInterval) || 30),
          enabled: existingRule ? existingRule.enabled : true,
          autoDownload: subAutoDownload,
        }),
        signal: AbortSignal.timeout(12000),
      });
      await refreshSubscriptions();
      onSubscriptionsChanged?.();
      resetSubscriptionDraft();
      const message = isEditing ? t('Subscription updated.') : t('Subscription added.');
      setFeedback(prev => ({ ...prev, subscriptions: { text: message, error: false } }));
      onNotice(message);
    } catch (err) {
      setFeedback(prev => ({ ...prev, subscriptions: { text: errorMessage(err), error: true } }));
    } finally {
      setBusyKey('');
    }
  };

  const toggleSubscription = async (rule: SubscriptionRule) => {
    setBusyKey(`sub:${rule.id}`);
    try {
      await request('/api/subscriptions', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ...rule, enabled: !rule.enabled }),
        signal: AbortSignal.timeout(10000),
      });
      await refreshSubscriptions();
      onSubscriptionsChanged?.();
    } catch (err) {
      setFeedback(prev => ({ ...prev, subscriptions: { text: errorMessage(err), error: true } }));
    } finally {
      setBusyKey('');
    }
  };

  const runSubscriptionNow = async (rule?: SubscriptionRule) => {
    setBusyKey(rule ? `sub:run:${rule.id}` : 'sub:run:all');
    setFeedback(prev => ({ ...prev, subscriptions: { text: t('Checking subscriptions…'), error: false } }));
    try {
      const resp = await request('/api/subscriptions/run', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(rule ? { id: rule.id } : {}),
        signal: AbortSignal.timeout(30000),
      });
      const res = await resp.json() as { matched?: number; added?: number; checked?: number };
      await refreshSubscriptions();
      const msg = t`Checked ${res.checked || 0} rules · ${res.matched || 0} matched · ${res.added || 0} added.`;
      setFeedback(prev => ({ ...prev, subscriptions: { text: msg, error: false } }));
      onNotice(msg);
    } catch (err) {
      setFeedback(prev => ({ ...prev, subscriptions: { text: errorMessage(err), error: true } }));
    } finally {
      setBusyKey('');
    }
  };

  const deleteSubscription = async (rule: SubscriptionRule) => {
    setBusyKey(`sub:${rule.id}`);
    try {
      await request(`/api/subscriptions?id=${encodeURIComponent(rule.id)}`, {
        method: 'DELETE',
        signal: AbortSignal.timeout(10000),
      });
      if (editingSubId === rule.id) resetSubscriptionDraft();
      await refreshSubscriptions();
      onSubscriptionsChanged?.();
      onNotice(t('Subscription removed.'));
    } catch (err) {
      setFeedback(prev => ({ ...prev, subscriptions: { text: errorMessage(err), error: true } }));
    } finally {
      setBusyKey('');
    }
  };

  const notifStatus = data.notifications;
  const runtimeSchedule = data.rateLimitRuntime;
  const savedSched = data.rateSchedule;
  const schedDirty = Boolean(
    schedEnabled !== Boolean(savedSched?.enabled) ||
    schedStart !== (savedSched?.startTime || '23:00') ||
    schedEnd !== (savedSched?.endTime || '07:00') ||
    schedDownKiB !== String(Math.round((savedSched?.downloadRateLimit || 0) / 1024)) ||
    schedUpKiB !== String(Math.round((savedSched?.uploadRateLimit || 0) / 1024)) ||
    JSON.stringify(schedDays) !== JSON.stringify(Array.isArray(savedSched?.daysOfWeek) ? savedSched.daysOfWeek : []),
  );
  const notifDirty = Boolean(
    notifEnabled !== Boolean(notifStatus?.enabled) ||
    notifTelegramChat !== (notifStatus?.telegramChatId || '') ||
    notifOnDownload !== Boolean(notifStatus?.onDownloadDone) ||
    notifOnImport !== Boolean(notifStatus?.onImportDone) ||
    notifOnWatchlist !== Boolean(notifStatus?.onWatchlistMatch) ||
    notifOnLowDisk !== Boolean(notifStatus?.onLowDisk) ||
    notifLowDiskGb !== String(notifStatus?.lowDiskThresholdGb || 10) ||
    notifWebhookUrl.trim() || notifWebhookSecret.trim() || notifTelegramToken.trim() ||
    notifBarkUrl.trim() || notifFeishuUrl.trim() || notifWecomUrl.trim(),
  );
  const playbackDirty = schedDirty || notifDirty;
  const discardPlayback = () => {
    if (savedSched) {
      setSchedEnabled(!!savedSched.enabled);
      setSchedStart(savedSched.startTime || '23:00');
      setSchedEnd(savedSched.endTime || '07:00');
      setSchedDays(Array.isArray(savedSched.daysOfWeek) ? savedSched.daysOfWeek : []);
      setSchedDownKiB(String(Math.round((savedSched.downloadRateLimit || 0) / 1024)));
      setSchedUpKiB(String(Math.round((savedSched.uploadRateLimit || 0) / 1024)));
    }
    if (notifStatus) {
      setNotifEnabled(!!notifStatus.enabled);
      setNotifTelegramChat(notifStatus.telegramChatId || '');
      setNotifOnDownload(!!notifStatus.onDownloadDone);
      setNotifOnImport(!!notifStatus.onImportDone);
      setNotifOnWatchlist(!!notifStatus.onWatchlistMatch);
      setNotifOnLowDisk(!!notifStatus.onLowDisk);
      setNotifLowDiskGb(String(notifStatus.lowDiskThresholdGb || 10));
    }
    setNotifWebhookUrl(''); setNotifWebhookSecret(''); setNotifTelegramToken('');
    setNotifBarkUrl(''); setNotifFeishuUrl(''); setNotifWecomUrl('');
  };
  const saveAllPlayback = async () => {
    const patch: Record<string, unknown> = {};
    if (schedDirty) {
      patch.rateSchedule = {
        enabled: schedEnabled,
        startTime: schedStart.trim(),
        endTime: schedEnd.trim(),
        daysOfWeek: schedDays,
        downloadRateLimit: Math.max(0, Math.round((Number(schedDownKiB) || 0) * 1024)),
        uploadRateLimit: Math.max(0, Math.round((Number(schedUpKiB) || 0) * 1024)),
      };
    }
    if (notifDirty) {
      const nPatch: Record<string, unknown> = {
        enabled: notifEnabled,
        telegramChatId: notifTelegramChat.trim(),
        onDownloadDone: notifOnDownload,
        onImportDone: notifOnImport,
        onWatchlistMatch: notifOnWatchlist,
        onLowDisk: notifOnLowDisk,
        lowDiskThresholdGb: Math.max(1, Math.round(Number(notifLowDiskGb) || 10)),
      };
      if (notifWebhookUrl.trim()) nPatch.webhookUrl = notifWebhookUrl.trim();
      if (notifWebhookSecret.trim()) nPatch.webhookSecret = notifWebhookSecret.trim();
      if (notifTelegramToken.trim()) nPatch.telegramBotToken = notifTelegramToken.trim();
      if (notifBarkUrl.trim()) nPatch.barkUrl = notifBarkUrl.trim();
      if (notifFeishuUrl.trim()) nPatch.feishuWebhookUrl = notifFeishuUrl.trim();
      if (notifWecomUrl.trim()) nPatch.wecomWebhookUrl = notifWecomUrl.trim();
      patch.notifications = nPatch;
    }
    if (!Object.keys(patch).length) return;
    if (await savePatch('playback:all', patch, t('Playback & automation settings saved.'))) {
      setNotifWebhookUrl(''); setNotifWebhookSecret(''); setNotifTelegramToken('');
      setNotifBarkUrl(''); setNotifFeishuUrl(''); setNotifWecomUrl('');
    }
  };

  return <>
    <div className="settings-card" data-settings-playback="true">
      <h3>{t('Playback & library automation')}</h3>
      <p className="muted">{t('Videos play in original quality automatically and convert in the background only when needed.')}</p>
      <dl className="settings-capabilities">
        <div><dt>{t('Original playback')}</dt><dd>{directReady}</dd></div>
        <div><dt>{t('Compatible fallback')}</dt><dd>{fallbackReady}</dd></div>
        <div><dt>{t('Enhancements')}</dt><dd>{enhanceReady}</dd></div>
      </dl>
      <div className="settings-checks">
        <SwitchField
          name="preferDirectStream"
          checked={data.preferDirectStream}
          disabled={busyKey === 'playback'}
          onChange={event => { void savePatch('playback', { preferDirectStream: event.currentTarget.checked }, t('Playback preference saved.')); }}>
          {t('Play original video quality without re-encoding whenever supported')}
        </SwitchField>
        <SwitchField
          name="preferHardwareAccel"
          checked={data.preferHardwareAccel}
          disabled={busyKey === 'playback'}
          onChange={event => { void savePatch('playback', { preferHardwareAccel: event.currentTarget.checked }, t('Hardware acceleration preference saved.')); }}>
          {t('Use server hardware acceleration when converting video')}
        </SwitchField>
        <SwitchField
          name="autoImportCatalog"
          checked={data.autoImportCatalog}
          disabled={busyKey === 'playback'}
          onChange={event => { void savePatch('playback', { autoImportCatalog: event.currentTarget.checked }, t('Automation setting saved.')); }}>
          {t('Automatically import verified Movies & TV downloads into the Media Library')}
        </SwitchField>
        <SwitchField
          name="autoImportAllMedia"
          checked={!!data.autoImportAllMedia}
          disabled={busyKey === 'playback'}
          onChange={event => { void savePatch('playback', { autoImportAllMedia: event.currentTarget.checked }, t('Automation setting saved.')); }}>
          {t('Also auto-import verified videos added outside Movies & TV')}
        </SwitchField>
        <SwitchField
          name="autoFetchChineseSubs"
          checked={data.autoFetchChineseSubs}
          disabled={busyKey === 'playback'}
          onChange={event => { void savePatch('playback', { autoFetchChineseSubs: event.currentTarget.checked }, t('Subtitle automation saved.')); }}>
          {t('Automatically download Chinese subtitles when organizing media')}
        </SwitchField>
      </div>
      {feedback.playback?.text && <p className={feedback.playback.error ? 'torrent-error' : 'muted'}
        role={feedback.playback.error ? 'alert' : 'status'}>{feedback.playback.text}</p>}
    </div>

    <details className="settings-disclosure-card" data-settings-rate-schedule="true" open={schedEnabled || Boolean(feedback.rateSchedule?.text)}>
      <summary>
        <div className="settings-disclosure-title">
          <strong>{t('Scheduled speed limits')}</strong>
          <span className="muted">{t('Apply temporary download and upload speed limits during a daily or overnight time window without changing your base limits.')}</span>
        </div>
        <span className="status-pill" data-status={runtimeSchedule?.active ? 'complete' : runtimeSchedule?.scheduled ? 'queued' : 'waiting'}>
          {runtimeSchedule?.active ? `${t('Active')} (${runtimeSchedule.window})` : runtimeSchedule?.scheduled ? `${t('Scheduled')} (${runtimeSchedule.window})` : t('Off')}
        </span>
      </summary>
      <form className="settings-disclosure-body" onSubmit={saveRateSchedule} onInput={() => clearFeedback('rateSchedule')} onChange={() => clearFeedback('rateSchedule')}>
        <div className="settings-checks">
          <SwitchField name="rateScheduleEnabled" checked={schedEnabled} onChange={event => setSchedEnabled(event.currentTarget.checked)}>
            {t('Enable scheduled speed window')}
          </SwitchField>
        </div>
        <div className="settings-grid">
          <label htmlFor="rate-schedule-start">
            {t('Start time')}
            <input id="rate-schedule-start" type="time" value={schedStart} onChange={event => setSchedStart(event.currentTarget.value)} required />
          </label>
          <label htmlFor="rate-schedule-end">
            {t('End time')}
            <input id="rate-schedule-end" type="time" value={schedEnd} onChange={event => setSchedEnd(event.currentTarget.value)} required />
          </label>
          <label htmlFor="rate-schedule-down">
            {t('Scheduled download limit (KiB/s)')}
            <input id="rate-schedule-down" type="number" min="0" max="1073741824" value={schedDownKiB} onChange={event => setSchedDownKiB(event.currentTarget.value)} />
          </label>
          <label htmlFor="rate-schedule-up">
            {t('Scheduled upload limit (KiB/s)')}
            <input id="rate-schedule-up" type="number" min="0" max="1073741824" value={schedUpKiB} onChange={event => setSchedUpKiB(event.currentTarget.value)} />
          </label>
        </div>
        <div className="settings-day-pills" role="group" aria-label={t('Active days')}>
          {weekdayNames.map((label, dayIdx) => {
            const active = schedDays.includes(dayIdx);
            return <button key={dayIdx} type="button" className={`small${active ? ' active' : ' secondary'}`} aria-pressed={active} onClick={() => toggleSchedDay(dayIdx)}>{label}</button>;
          })}
          <span className="muted">{schedDays.length === 0 ? t('Every day') : ''}</span>
        </div>
        <div className="settings-inline-actions">
          <button type="submit" className="small primary" disabled={busyKey === 'rateSchedule'}>{t('Save schedule')}</button>
          {feedback.rateSchedule?.text && <span className={feedback.rateSchedule.error ? 'torrent-error' : 'muted'} role={feedback.rateSchedule.error ? 'alert' : 'status'}>{feedback.rateSchedule.text}</span>}
        </div>
      </form>
    </details>

    <details className="settings-disclosure-card" data-settings-notifications="true" open={notifEnabled || Boolean(feedback.notifications?.text)}>
      <summary>
        <div className="settings-disclosure-title">
          <strong>{t('Notifications')}</strong>
          <span className="muted">{t('Push alerts to Webhook, Telegram, Bark, Feishu or WeCom when downloads finish, media imports, rules match, or disk space runs low.')}</span>
        </div>
        <span className="status-pill" data-status={notifStatus?.enabled ? 'complete' : 'waiting'}>
          {notifStatus?.enabled ? t('Enabled') : t('Disabled')}
        </span>
      </summary>
      <form className="settings-disclosure-body" onSubmit={saveNotifications} onInput={() => clearFeedback('notifications')} onChange={() => clearFeedback('notifications')}>
        <div className="settings-checks">
          <SwitchField name="notificationsEnabled" checked={notifEnabled} onChange={event => setNotifEnabled(event.currentTarget.checked)}>
            {t('Enable push notifications')}
          </SwitchField>
        </div>
        <div className="settings-grid">
          <label htmlFor="notif-webhook-url">
            {t('Webhook URL')}
            <input id="notif-webhook-url" type="password" autoComplete="off" value={notifWebhookUrl}
              placeholder={notifStatus?.webhookUrl?.configured ? `${t('Saved')} (${notifStatus.webhookUrl.preview || '••••'})` : 'https://example.org/hook'}
              onChange={event => setNotifWebhookUrl(event.currentTarget.value)} />
          </label>
          <label htmlFor="notif-webhook-secret">
            {t('Webhook HMAC secret (optional)')}
            <input id="notif-webhook-secret" type="password" autoComplete="off" value={notifWebhookSecret}
              placeholder={notifStatus?.webhookSecret?.configured ? `${t('Saved')} (${notifStatus.webhookSecret.preview || '••••'})` : t('Optional signing secret')}
              onChange={event => setNotifWebhookSecret(event.currentTarget.value)} />
          </label>
          <label htmlFor="notif-telegram-token">
            {t('Telegram Bot Token')}
            <input id="notif-telegram-token" type="password" autoComplete="off" value={notifTelegramToken}
              placeholder={notifStatus?.telegramBotToken?.configured ? `${t('Saved')} (${notifStatus.telegramBotToken.preview || '••••'})` : '123456:ABC-DEF...'}
              onChange={event => setNotifTelegramToken(event.currentTarget.value)} />
          </label>
          <label htmlFor="notif-telegram-chat">
            {t('Telegram Chat ID')}
            <input id="notif-telegram-chat" value={notifTelegramChat} placeholder="-1001234567890"
              onChange={event => setNotifTelegramChat(event.currentTarget.value)} />
          </label>
          <label htmlFor="notif-bark-url">
            {t('Bark Push URL')}
            <input id="notif-bark-url" type="password" autoComplete="off" value={notifBarkUrl}
              placeholder={notifStatus?.barkUrl?.configured ? `${t('Saved')} (${notifStatus.barkUrl.preview || '••••'})` : 'https://api.day.app/YOUR_KEY'}
              onChange={event => setNotifBarkUrl(event.currentTarget.value)} />
          </label>
          <label htmlFor="notif-feishu-url">
            {t('Feishu / Lark Webhook URL')}
            <input id="notif-feishu-url" type="password" autoComplete="off" value={notifFeishuUrl}
              placeholder={notifStatus?.feishuWebhookUrl?.configured ? `${t('Saved')} (${notifStatus.feishuWebhookUrl.preview || '••••'})` : 'https://open.feishu.cn/open-apis/bot/v2/hook/...'}
              onChange={event => setNotifFeishuUrl(event.currentTarget.value)} />
          </label>
          <label htmlFor="notif-wecom-url">
            {t('WeCom Webhook URL')}
            <input id="notif-wecom-url" type="password" autoComplete="off" value={notifWecomUrl}
              placeholder={notifStatus?.wecomWebhookUrl?.configured ? `${t('Saved')} (${notifStatus.wecomWebhookUrl.preview || '••••'})` : 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...'}
              onChange={event => setNotifWecomUrl(event.currentTarget.value)} />
          </label>
          <label htmlFor="notif-low-disk-gb">
            {t('Low disk threshold (GB)')}
            <input id="notif-low-disk-gb" type="number" min="1" max="10000" value={notifLowDiskGb}
              onChange={event => setNotifLowDiskGb(event.currentTarget.value)} />
          </label>
        </div>
        <div className="settings-checks">
          <SwitchField name="notifOnDownload" checked={notifOnDownload} onChange={event => setNotifOnDownload(event.currentTarget.checked)}>{t('Download completed')}</SwitchField>
          <SwitchField name="notifOnImport" checked={notifOnImport} onChange={event => setNotifOnImport(event.currentTarget.checked)}>{t('Media imported to library')}</SwitchField>
          <SwitchField name="notifOnWatchlist" checked={notifOnWatchlist} onChange={event => setNotifOnWatchlist(event.currentTarget.checked)}>{t('Watchlist & subscription matches')}</SwitchField>
          <SwitchField name="notifOnLowDisk" checked={notifOnLowDisk} onChange={event => setNotifOnLowDisk(event.currentTarget.checked)}>{t('Low disk space alert')}</SwitchField>
        </div>
        <div className="settings-inline-actions">
          <button type="submit" className="small primary" disabled={busyKey === 'notifications'}>{t('Save notifications')}</button>
          <button type="button" className="small secondary" disabled={busyKey === 'test:notifications'} onClick={() => { void sendTestNotification(); }}>{t('Send test')}</button>
          {feedback.notifications?.text && <span className={feedback.notifications.error ? 'torrent-error' : 'muted'} role={feedback.notifications.error ? 'alert' : 'status'}>{feedback.notifications.text}</span>}
        </div>
      </form>
    </details>

    <div className="settings-card" data-settings-subscriptions="true">
      <div className="settings-card-header">
        <div>
          <h3>{t('RSS & search subscriptions')}</h3>
          <p className="muted">{t('Automatically monitor RSS/Atom feeds or saved BT/eD2K/KAD searches and download matching releases.')}</p>
        </div>
        <button type="button" className="small secondary" disabled={busyKey === 'sub:run:all' || subscriptions.length === 0}
          onClick={() => { void runSubscriptionNow(); }}>{t('Check all now')}</button>
      </div>

      {subscriptions.length > 0 && <div className="settings-indexer-list">
        {subscriptions.map(rule => {
          const busy = busyKey === `sub:${rule.id}` || busyKey === `sub:run:${rule.id}`;
          return <div className="settings-indexer-row" key={rule.id} data-subscription-id={rule.id}>
            <div className="settings-indexer-main">
              <div className="settings-indexer-title">
                <strong>{rule.name}</strong>
                <span className="badge">{rule.kind === 'rss' ? 'RSS' : t('Search')}</span>
                <span className="badge">{t`Every ${rule.intervalMinutes}m`}</span>
                {rule.minQuality && <span className="badge">{rule.minQuality}</span>}
                {rule.preferChineseSub && <span className="badge">{t('Chinese sub')}</span>}
                <span className="status-pill" data-status={!rule.enabled ? 'paused' : rule.lastError ? 'error' : 'complete'}>
                  {!rule.enabled ? t('Disabled') : t`${rule.lastMatchCount ?? rule.matchCount ?? 0} matched`}
                </span>
              </div>
              <p className="muted settings-indexer-url">{rule.kind === 'rss' ? (rule.feedUrl || rule.url || '') : `${rule.query} (${rule.protocol || 'all'})`}</p>
              {(rule.lastMatchTitle || rule.lastMatchedName) && <p className="muted">{t`Latest match: ${rule.lastMatchTitle || rule.lastMatchedName}`}</p>}
              {rule.lastError && <p className="torrent-error" role="alert">{rule.lastError}</p>}
              <div className="settings-inline-actions">
                <button type="button" className="small secondary" disabled={busy} onClick={() => { void runSubscriptionNow(rule); }}>{t('Run now')}</button>
                <button type="button" className="small secondary" disabled={busy} onClick={() => startEditSubscription(rule)}>{t('Edit')}</button>
                <button type="button" className="small secondary" disabled={busy} onClick={() => { void toggleSubscription(rule); }}>{rule.enabled ? t('Disable') : t('Enable')}</button>
                <button type="button" className="small danger" disabled={busy} onClick={() => { void deleteSubscription(rule); }}>{t('Remove')}</button>
              </div>
            </div>
          </div>;
        })}
      </div>}

      <form className="settings-custom-indexer-form" onSubmit={createSubscription} onInput={() => clearFeedback('subscriptions')} onChange={() => clearFeedback('subscriptions')}>
        <div className="settings-grid">
          <label htmlFor="sub-name">
            {t('Rule name')}
            <input id="sub-name" required value={subName} placeholder={t('e.g. 4K Sci-Fi RSS or Weekly Anime')}
              onChange={event => setSubName(event.currentTarget.value)} />
          </label>
          <label htmlFor="sub-kind">
            {t('Source type')}
            <select id="sub-kind" value={subKind} onChange={event => setSubKind(event.currentTarget.value as 'rss' | 'search')}>
              <option value="rss">{t('RSS / Atom feed')}</option>
              <option value="search">{t('Saved resource search')}</option>
            </select>
          </label>
          {subKind === 'rss' ? (
            <label htmlFor="sub-url">
              {t('Feed URL')}
              <input id="sub-url" type="url" required value={subUrl} placeholder="https://example.org/rss.xml"
                onChange={event => setSubUrl(event.currentTarget.value)} />
            </label>
          ) : (
            <>
              <label htmlFor="sub-query">
                {t('Search query')}
                <input id="sub-query" required value={subQuery} placeholder={t('Title or keywords')}
                  onChange={event => setSubQuery(event.currentTarget.value)} />
              </label>
              <label htmlFor="sub-protocol">
                {t('Network protocol')}
                <select id="sub-protocol" value={subProtocol} onChange={event => setSubProtocol(event.currentTarget.value as 'all' | 'bt' | 'p2p')}>
                  <option value="all">{t('All networks')}</option>
                  <option value="bt">{t('BT / Magnet')}</option>
                  <option value="p2p">{t('eD2K / KAD')}</option>
                </select>
              </label>
            </>
          )}
          <label htmlFor="sub-include">
            {t('Include keywords (comma-separated)')}
            <input id="sub-include" value={subInclude} placeholder="1080p, WEB-DL"
              onChange={event => setSubInclude(event.currentTarget.value)} />
          </label>
          <label htmlFor="sub-exclude">
            {t('Exclude keywords')}
            <input id="sub-exclude" value={subExclude} placeholder="CAM, TS"
              onChange={event => setSubExclude(event.currentTarget.value)} />
          </label>
          <label htmlFor="sub-quality">
            {t('Minimum quality')}
            <select id="sub-quality" value={subMinQuality} onChange={event => setSubMinQuality(event.currentTarget.value)}>
              <option value="">{t('Any quality')}</option>
              <option value="720p">720p+</option>
              <option value="1080p">1080p+</option>
              <option value="2160p">2160p / 4K</option>
            </select>
          </label>
          <label htmlFor="sub-interval">
            {t('Check interval (minutes)')}
            <input id="sub-interval" type="number" min="15" max="1440" value={subInterval}
              onChange={event => setSubInterval(event.currentTarget.value)} />
          </label>
        </div>
        <div className="settings-checks">
          <SwitchField name="subAutoDownload" checked={subAutoDownload} onChange={event => setSubAutoDownload(event.currentTarget.checked)}>
            {t('Automatically add matched links to Downloads')}
          </SwitchField>
          <SwitchField name="subPreferZh" checked={subPreferZh} onChange={event => setSubPreferZh(event.currentTarget.checked)}>
            {t('Prefer releases with Chinese subtitles')}
          </SwitchField>
        </div>
        <div className="settings-inline-actions">
          <button type="submit" className="small primary" disabled={busyKey === 'sub:add' || !subName.trim()}>{editingSubId ? t('Save rule') : t('Add subscription')}</button>
          {editingSubId && <button type="button" className="small secondary" onClick={resetSubscriptionDraft}>{t('Cancel')}</button>}
          {feedback.subscriptions?.text && <span className={feedback.subscriptions.error ? 'torrent-error' : 'muted'} role={feedback.subscriptions.error ? 'alert' : 'status'}>{feedback.subscriptions.text}</span>}
        </div>
      </form>
    </div>
    {(playbackDirty || busyKey === 'playback:all') && <div className={`panel-actions settings-actions${playbackDirty ? ' is-dirty' : ''}`}>
      <p data-dirty={String(playbackDirty)} role="status" aria-live="polite">
        {busyKey === 'playback:all' ? t('Saving…') : t('Unsaved changes')}
      </p>
      <button type="button" disabled={busyKey === 'playback:all'} onClick={discardPlayback}>{t('Discard changes')}</button>
      <button type="button" className="primary" disabled={busyKey === 'playback:all'} onClick={() => void saveAllPlayback()}>{t('Save settings')}</button>
    </div>}
  </>;
}
