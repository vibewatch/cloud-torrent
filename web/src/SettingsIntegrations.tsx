import { useEffect, useState, type FormEvent } from 'react';
import { getBrowserMediaCapabilities, subscribeBrowserMediaCapabilities, type BrowserMediaCapabilities } from './codec-capabilities';
import { SwitchField } from './controls';
import { t } from './i18n';
import type { BuiltinIndexerStatus, CustomIndexer, IntegrationsState, KeyCredentialStatus } from './types';
import { errorMessage, request } from './utils';

export type SettingsTab = 'general' | 'providers' | 'indexers' | 'playback';

interface Props {
  tab: Exclude<SettingsTab, 'general'>;
  mediaAvailable: boolean;
  onNotice: (message: string) => void;
  onIndexersChanged?: () => void;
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

export function SettingsIntegrations({ tab, mediaAvailable, onNotice, onIndexersChanged }: Props) {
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

  const [mirrorDrafts, setMirrorDrafts] = useState<Record<string, string>>({});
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
      const mirrors: Record<string, string> = {};
      for (const item of parsed.builtinIndexers || []) {
        mirrors[item.id] = item.mirrorHost || '';
      }
      setMirrorDrafts(mirrors);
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
    const renderKeyCard = (
      id: 'tmdb' | 'omdb' | 'opensubtitles',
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
      return <div className="settings-card" key={id} data-provider-card={id}>
        <div className="settings-card-header">
          <div>
            <h3>{title}</h3>
            <p className="muted">{description}</p>
          </div>
          <span className="status-pill" data-status={status.configured ? 'complete' : 'waiting'}>{credentialBadge(status)}</span>
        </div>
        <div className="settings-grid">
          <label htmlFor={`integration-key-${id}`}>
            {t('API key')}
            <input
              id={`integration-key-${id}`}
              type="password"
              autoComplete="off"
              value={draft}
              placeholder={status.configured ? `${t('Keep existing key')} (${status.preview || '••••'})` : t('Paste API key')}
              onChange={event => setDraft(event.currentTarget.value)}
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
      </div>;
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
            return <div className="settings-indexer-row" key={item.id} data-builtin-indexer={item.id}>
              <div className="settings-indexer-main">
                <div className="settings-indexer-title">
                  <strong>{t(item.name)}</strong>
                  {(item.domains || []).map(domain => <span className="badge" key={domain}>{(DOMAIN_LABELS[domain] || (() => domain))()}</span>)}
                  <span className="status-pill" data-status={!item.enabled ? 'paused' : (item.status === 'unavailable' || item.status === 'down') ? 'error' : item.status === 'degraded' ? 'queued' : item.status === 'untested' ? 'waiting' : 'complete'}>
                    {!item.enabled ? t('Disabled') : `${t('Score')} ${item.effectiveScore ?? 100}${item.latencyMs ? ` · ${item.latencyMs}ms` : ''}`}
                  </span>
                </div>
                <div className="settings-indexer-controls">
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
                    className="small secondary"
                    disabled={busy || mirror.trim() === (item.mirrorHost || '')}
                    onClick={() => updateBuiltin(item, { mirrorHost: mirror })}>
                    {t('Save mirror')}
                  </button>}
                  <button
                    type="button"
                    className="small secondary"
                    disabled={busy}
                    onClick={() => { void runTest(key, { provider: 'builtin-indexer', id: item.id }); }}>
                    {t('Test')}
                  </button>
                  <button
                    type="button"
                    className="small secondary"
                    disabled={busy}
                    onClick={() => updateBuiltin(item, { enabled: !item.enabled })}>
                    {item.enabled ? t('Disable') : t('Enable')}
                  </button>
                </div>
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

        <form className="settings-custom-indexer-form" onSubmit={submitCustom}>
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

  return <div className="settings-card" data-settings-playback="true">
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
        name="autoFetchChineseSubs"
        checked={data.autoFetchChineseSubs}
        disabled={busyKey === 'playback'}
        onChange={event => { void savePatch('playback', { autoFetchChineseSubs: event.currentTarget.checked }, t('Subtitle automation saved.')); }}>
        {t('Automatically download Chinese subtitles when organizing media')}
      </SwitchField>
    </div>
    {feedback.playback?.text && <p className={feedback.playback.error ? 'torrent-error' : 'muted'}
      role={feedback.playback.error ? 'alert' : 'status'}>{feedback.playback.text}</p>}
  </div>;
}
