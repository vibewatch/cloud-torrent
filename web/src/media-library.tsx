import { Fragment, useState, type ReactNode } from 'react';
import { language, t } from './i18n.js';
import { actionIcon } from './icons.js';
import { bytes, errorMessage, fileKind, request } from './utils.js';
import { renderInto, requiredElement } from './render.js';
import type { MediaImportPlan, MediaItem, MediaLocation, Release, WatchHistoryItem } from './types.js';
import { localizedRelease, loadChineseMetadata, loadChineseEpisode, metadataNotice } from './catalog-language.js';
import { PreviewGallery, type PreviewImage } from './PreviewGallery';
import { initializeActionMenus } from './ui-controls.js';
import { attachSearchHistory } from './search-history.js';
import { SkeletonRows } from './ui-primitives.js';
import type { SavedFilterView } from './SavedViewsBar.js';
import { MediaImportEditor, validNaming } from './MediaImportEditor';
import { MediaMetadataMatcher, type MetadataCandidate } from './MediaMetadataMatcher';

const POLL_INTERVAL = 3000;
interface LibraryPlayer {
  itemId: string | null;
  opener?: HTMLElement | null;
  autoplayRequested?: boolean;
  media?: { paused(): boolean };
  close(restoreFocus?: boolean): void;
  openItem(
    id: string,
    title: string,
    force: boolean,
    anchor?: HTMLElement,
    fileName?: string,
    mediaType?: 'audio' | 'video',
    groupPlaylist?: { itemIds: string[]; titles?: Record<string, string>; resumePosition?: number; onSelect: (nextItemId: string, autoplay: boolean) => void },
    resumePosition?: number,
    subtitleKey?: string,
    audioTrack?: number,
  ): Promise<void>;
  closeForDelete(key: string): Promise<void>;
}
interface PreviewResponse { status: string; error?: string; images: PreviewImage[] }
interface PreviewState extends PreviewResponse { frames: PreviewImage[]; signature: string }
interface LibraryItem extends Omit<MediaItem, 'catalog'> { catalog?: Partial<Release> }

function movieVersionKey(item: LibraryItem): string | null {
  if (item.storageState !== 'stored' || item.groupFolder) return null;
  const cat = item.libraryCategory || item.catalog?.kind;
  if (cat !== 'movie') return null;
  if (item.catalog?.id) return `mv:cat:${item.catalog.id}`;
  const baseTitle = (item.libraryTitle || item.organization?.title || '').trim().toLowerCase();
  const year = item.organization?.year || item.catalog?.year || 0;
  if (baseTitle && year > 1900) return `mv:ty:${baseTitle}:${year}`;
  return null;
}

export function mediaGroups(items: LibraryItem[]): { id: string; name: string; folder: boolean; multiVersion?: boolean; members: LibraryItem[] }[] {
  const groups = new Map<string, { id: string; name: string; folder: boolean; multiVersion?: boolean; members: LibraryItem[] }>();
  for (const item of items) {
    const mvKey = movieVersionKey(item);
    const id = mvKey || item.groupId || item.id;
    let group = groups.get(id);
    if (!group) {
      group = {
        id,
        name: item.groupFolder ? item.groupName || item.fileName : title(item),
        folder: !!item.groupFolder,
        multiVersion: !!mvKey,
        members: [],
      };
      groups.set(id, group);
    }
    group.members.push(item);
  }
  for (const group of groups.values()) {
    if (group.multiVersion) {
      group.multiVersion = group.members.length > 1;
      if (group.multiVersion) {
        group.members.sort((a, b) => (Number(b.size) || 0) - (Number(a.size) || 0));
      }
      continue;
    }
    if (!group.folder) continue;
    group.members.sort((a, b) => {
      const aDepth = (a.groupMemberName || a.fileName).split('/').length;
      const bDepth = (b.groupMemberName || b.fileName).split('/').length;
      if (aDepth !== bDepth) return aDepth - bDepth;
      const aEp = a.organization?.episode || a.catalog?.episode || 0;
      const bEp = b.organization?.episode || b.catalog?.episode || 0;
      if (aEp > 0 && bEp > 0) {
        const aSeason = a.organization?.season ?? a.catalog?.season ?? 0;
        const bSeason = b.organization?.season ?? b.catalog?.season ?? 0;
        return (aSeason - bSeason) || (aEp - bEp);
      }
      const aTrack = a.organization?.track || 0;
      const bTrack = b.organization?.track || 0;
      if (aTrack > 0 && bTrack > 0) {
        const aDisc = a.organization?.disc ?? 1;
        const bDisc = b.organization?.disc ?? 1;
        return (aDisc - bDisc) || (aTrack - bTrack);
      }
      return 0;
    });
  }
  return [...groups.values()];
}

function MediaShareCastTools({ itemId }: { itemId: string }) {
  const [mode, setMode] = useState<'none' | 'share' | 'cast'>('none');
  const [ttl, setTtl] = useState(86400);
  const [shareUrl, setShareUrl] = useState('');
  const [status, setStatus] = useState('');
  const [busy, setBusy] = useState(false);
  const [devices, setDevices] = useState<{ id: string; name: string; manufacturer?: string }[]>([]);
  const [activeCastId, setActiveCastId] = useState('');
  const [manualUrl, setManualUrl] = useState('');

  const createShare = async () => {
    setBusy(true); setStatus('');
    try {
      const res = await request('/api/media/share', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ itemId, ttlSeconds: ttl }),
      });
      const data = await res.json() as { sharePath: string };
      const full = `${location.origin}${data.sharePath}`;
      setShareUrl(full);
      try { await navigator.clipboard.writeText(full); setStatus(t('Share link copied to clipboard.')); } catch { setStatus(t('Share link created.')); }
    } catch (err) { setStatus(errorMessage(err)); }
    finally { setBusy(false); }
  };

  const scanCast = async () => {
    setBusy(true); setStatus('');
    try {
      const res = await request('/api/cast/devices');
      const data = await res.json() as { devices: { id: string; name: string; manufacturer?: string }[] };
      setDevices(data.devices || []);
      if (!(data.devices || []).length) setStatus(t('No DLNA TVs discovered on local network. You can add a device URL manually.'));
    } catch (err) { setStatus(errorMessage(err)); }
    finally { setBusy(false); }
  };

  const addManualCast = async () => {
    if (!manualUrl.trim()) return;
    setBusy(true); setStatus('');
    try {
      await request('/api/cast/devices', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ location: manualUrl.trim() }),
      });
      setManualUrl('');
      await scanCast();
    } catch (err) { setStatus(errorMessage(err)); }
    finally { setBusy(false); }
  };

  const playOnDevice = async (deviceId: string) => {
    setBusy(true); setStatus('');
    try {
      await request('/api/cast/play', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ deviceId, itemId, baseUrl: location.origin }),
      });
      setActiveCastId(deviceId);
      setStatus(t('Casting started on TV.'));
    } catch (err) { setStatus(errorMessage(err)); }
    finally { setBusy(false); }
  };

  const controlCast = async (action: 'play' | 'pause' | 'stop') => {
    if (!activeCastId) return;
    try {
      await request('/api/cast/control', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ deviceId: activeCastId, action }),
      });
      if (action === 'stop') setActiveCastId('');
    } catch (err) { setStatus(errorMessage(err)); }
  };

  return <div className="media-share-cast-wrap">
    <div className="media-share-cast-triggers">
      <button type="button" className="small secondary" onClick={() => setMode(mode === 'share' ? 'none' : 'share')}>{t('Share link')}</button>
      <button type="button" className="small secondary" onClick={() => {
        const next = mode === 'cast' ? 'none' : 'cast';
        setMode(next);
        if (next === 'cast') void scanCast();
      }}>{t('Cast to TV')}</button>
    </div>
    {mode === 'share' && <div className="media-share-cast-panel">
      <div className="settings-inline-actions">
        <select aria-label={t('Link expiry')} value={ttl} onChange={e => setTtl(Number(e.currentTarget.value))}>
          <option value={3600}>{t('1 hour')}</option>
          <option value={86400}>{t('24 hours')}</option>
          <option value={604800}>{t('7 days')}</option>
        </select>
        <button type="button" className="small primary" disabled={busy} onClick={() => void createShare()}>{t('Create guest link')}</button>
      </div>
      {shareUrl && <input className="readonly-input" readOnly value={shareUrl} onFocus={e => e.currentTarget.select()} />}
      {status && <p className="muted" role="status">{status}</p>}
    </div>}
    {mode === 'cast' && <div className="media-share-cast-panel">
      <div className="settings-inline-actions">
        <button type="button" className="small secondary" disabled={busy} onClick={() => void scanCast()}>{t('Scan DLNA TVs')}</button>
        {activeCastId && <>
          <button type="button" className="small secondary" onClick={() => void controlCast('play')}>{t('Play')}</button>
          <button type="button" className="small secondary" onClick={() => void controlCast('pause')}>{t('Pause')}</button>
          <button type="button" className="small danger" onClick={() => void controlCast('stop')}>{t('Stop')}</button>
        </>}
      </div>
      {devices.length > 0 && <div className="media-version-pills">
        {devices.map(d => <button key={d.id} type="button" className={`small ${d.id === activeCastId ? 'primary' : 'secondary'}`} disabled={busy}
          onClick={() => void playOnDevice(d.id)}>{d.name}{d.manufacturer ? ` (${d.manufacturer})` : ''}</button>)}
      </div>}
      <div className="settings-inline-actions">
        <input value={manualUrl} onChange={e => setManualUrl(e.currentTarget.value)} placeholder="http://192.168.1.x:49152/desc.xml" />
        <button type="button" className="small secondary" disabled={busy || !manualUrl.trim()} onClick={() => void addManualCast()}>{t('Add TV URL')}</button>
      </div>
      {status && <p className="muted" role="status">{status}</p>}
    </div>}
  </div>;
}

function MediaMembers({ group, selected, disabled, watchHistory }: {
  group: ReturnType<typeof mediaGroups>[number]; selected: string; disabled: boolean; watchHistory: WatchHistoryItem[];
}) {
  const [open, setOpen] = useState(group.members.length > 1 && group.members.length <= 3);
  const seasons = [...new Set(group.members.map(m => m.organization?.season ?? m.catalog?.season ?? 0).filter(s => s > 0))].sort((a, b) => a - b);
  const selectedSeason = group.members.find(m => m.id === selected)?.organization?.season ?? group.members.find(m => m.id === selected)?.catalog?.season ?? 0;
  const [seasonFilter, setSeasonFilter] = useState<number>(0);
  const [lastSelected, setLastSelected] = useState<string>(selected);
  if (selected !== lastSelected) {
    setLastSelected(selected);
    if (seasonFilter > 0 && selectedSeason > 0 && seasonFilter !== selectedSeason) {
      setSeasonFilter(selectedSeason);
    }
  }
  const effectiveSeason = seasonFilter > 0 && seasons.includes(seasonFilter) ? seasonFilter : 0;
  const visibleMembers = effectiveSeason > 0
    ? group.members.filter(m => (m.organization?.season ?? m.catalog?.season ?? 0) === effectiveSeason)
    : group.members;
  return <details className="media-group media-folder-files" open={open}
    onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{t('Files in this folder')} <span className="muted">{group.members.length}</span></summary>
    {seasons.length >= 2 && <div className="media-season-pills" role="group" aria-label={t('Season')}>
      <button type="button" className={`small${effectiveSeason === 0 ? ' active' : ''}`} aria-pressed={effectiveSeason === 0}
        onClick={() => setSeasonFilter(0)}>{t('All')}</button>
      {seasons.map(s => <button key={s} type="button" className={`small${effectiveSeason === s ? ' active' : ''}`}
        aria-pressed={effectiveSeason === s} data-active-season={s === selectedSeason ? '1' : undefined}
        onClick={() => setSeasonFilter(s)}>{t`Season ${s}`}</button>)}
    </div>}
    <div className="media-members">
      {visibleMembers.map(member => {
        const ws = mediaWatchSummary([member], watchHistory);
        const badge = mediaItemStatus(member, ws.state);
        const showProg = ws.progressPct > 0 && ws.progressPct < 100;
        return <div className="media-member" key={member.id}>
          <button type="button" data-media-action="select-member" data-media-target={member.id}
            aria-pressed={member.id === selected} disabled={disabled}>
            <span>{member.groupMemberName || member.fileName}</span>
            {showProg && <span className="media-member-progress" aria-hidden="true"><span style={{ width: `${ws.progressPct}%` }} /></span>}
          </button>
          <span className="media-status-badge" data-tone={badge.tone}>{badge.label}</span>
        </div>;
      })}
    </div>
  </details>;
}

function MediaDescription({ defaultOpen, children }: { defaultOpen: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(defaultOpen);
  return <details className="media-description" open={open} onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{t('Details')}</summary>
    {children}
  </details>;
}

function LibraryArtwork({ poster, preview, label, kind, badge, progressPct, favorite }: {
  poster?: string; preview?: string; label: string; kind?: string; badge: { label: string; tone: MediaStatusTone } | null; progressPct?: number; favorite?: boolean;
}) {
  const [failed, setFailed] = useState<string[]>([]);
  const source = [poster, preview].find(url => url && !failed.includes(url));
  const showProgress = typeof progressPct === 'number' && progressPct > 0 && progressPct < 100;
  return <span className={`media-list-poster${source && source !== poster ? ' media-list-preview' : ''}`}>
    {source ? <img key={source} src={source} alt="" loading="lazy"
      onError={() => setFailed(previous => [...previous, source])} /> :
      <span className="media-list-placeholder" aria-hidden="true"
        title={failed.length ? t('Preview unavailable') : undefined}>
        <span className="media-placeholder-title">{label}</span>
      </span>}
    {(badge || favorite || (!source && kind)) && <span className="media-card-badges">
      {badge && <span className="media-status-badge" data-tone={badge.tone}>{badge.label}</span>}
      {favorite && <span className="media-fav-badge" aria-label={t('Favorite')} title={t('Favorite')}>★</span>}
      {!source && kind && <span className="media-placeholder-kind" aria-hidden="true">{kind}</span>}
    </span>}
    {showProgress && <span className="media-card-progress" aria-hidden="true">
      <span style={{ width: `${progressPct}%` }} />
    </span>}
  </span>;
}

function MediaDetailHero({ showPoster, poster, children }: { showPoster: boolean; poster?: string; children: ReactNode }) {
  const [loaded, setLoaded] = useState<string>();
  const [failed, setFailed] = useState<string>();
  const visiblePoster = showPoster && poster && failed !== poster ? poster : undefined;
  return <div className={visiblePoster ? 'media-detail-hero has-backdrop' : undefined}>
    {visiblePoster && <span className="media-detail-backdrop" aria-hidden="true">
      <img key={`bg-${visiblePoster}`} src={visiblePoster} alt="" loading="eager" decoding="async" />
    </span>}
    {visiblePoster && <span className={`movie-poster media-detail-poster${loaded === visiblePoster ? ' is-loaded' : ' is-loading'}`} aria-hidden="true">
      <img key={visiblePoster} src={visiblePoster} alt="" loading="eager" decoding="async"
        onLoad={() => setLoaded(visiblePoster)} onError={() => setFailed(visiblePoster)} />
    </span>}
    {children}
  </div>;
}

export { title as mediaDisplayTitle };

function titleCompareKey(value?: string): string {
  return (value || '').normalize('NFKC').toLowerCase().replace(/[^\p{L}\p{N}]+/gu, '');
}

function title(item: LibraryItem): string {
  if (item.libraryTitle) {
    const libKey = titleCompareKey(item.libraryTitle);
    const catKey = titleCompareKey(item.catalog?.name);
    const origKey = titleCompareKey(item.catalog?.originalName);
    if (!catKey || (libKey !== catKey && (!origKey || libKey !== origKey))) return item.libraryTitle;
  }
  return localizedRelease(item.catalog)?.name || item.catalog?.name || item.libraryTitle || item.organization?.title || item.fileName || t('Untitled media');
}

function playbackTitle(item: LibraryItem, multiMember: boolean): string {
  const base = title(item);
  const episode = item.organization?.episode || item.catalog?.episode;
  const season = item.organization?.season ?? item.catalog?.season ?? 0;
  if (multiMember && (item.libraryCategory === 'series' || item.catalog?.kind === 'series') && episode && episode > 0) {
    const code = `S${String(season).padStart(2, '0')}E${String(episode).padStart(2, '0')}`;
    return base.includes(code) ? base : `${base} · ${code}`;
  }
  return base;
}

function cardFacts(item: LibraryItem): string {
  const values: string[] = [], catalog = item.catalog;
  const year = item.organization?.year || catalog?.year;
  const episode = item.organization?.episode || catalog?.episode;
  const season = item.organization?.season ?? catalog?.season ?? 0;
  if (mediaIsAudio(item)) {
    if (item.organization?.artist) values.push(item.organization.artist);
    if (item.organization?.album) values.push(item.organization.album);
    else if (item.groupFolder && item.groupName && item.groupName !== title(item)) values.push(item.groupName);
    if (year) values.push(String(year));
    return values.join(' · ');
  }
  if (year) values.push(String(year));
  if ((item.libraryCategory === 'series' || catalog?.kind === 'series') && episode && episode > 0) {
    values.push(`S${String(season).padStart(2, '0')}E${String(episode).padStart(2, '0')}`);
  }
  if (catalog?.rating && catalog.rating > 0) values.push(`★ ${catalog.rating.toFixed(1)}`);
  else if (!values.length && catalog?.runtime && catalog.runtime > 0) values.push(t`${catalog.runtime} min`);
  return values.join(' · ');
}

function facts(item: LibraryItem): string {
  const values: string[] = [], catalog = item.catalog;
  const year = item.organization?.year || catalog?.year;
  const episode = item.organization?.episode || catalog?.episode;
  const season = item.organization?.season ?? catalog?.season ?? 0;
  if (item.organization?.artist) values.push(item.organization.artist);
  if (item.organization?.album) values.push(item.organization.album);
  else if (mediaIsAudio(item) && item.groupFolder && item.groupName && item.groupName !== title(item)) values.push(item.groupName);
  if (year) values.push(String(year));
  if ((item.libraryCategory === 'series' || catalog?.kind === 'series') && episode && episode > 0) {
    values.push(`S${String(season).padStart(2, '0')}E${String(episode).padStart(2, '0')}`);
    const episodeTitle = item.organization?.episodeTitle || catalog?.episodeName;
    if (episodeTitle) values.push(episodeTitle);
  }
  if (catalog?.rating && catalog.rating > 0) values.push(`★ ${catalog.rating.toFixed(1)}`);
  if (catalog?.runtime && catalog.runtime > 0) values.push(t`${catalog.runtime} min`);
  return values.join(' · ');
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function validCatalog(value: unknown): value is Partial<Release> {
  return isRecord(value) && ['id', 'name', 'published', 'searchQuery'].every(key => value[key] == null || typeof value[key] === 'string') &&
    (value.kind == null || value.kind === 'movie' || value.kind === 'series') &&
    ['year', 'season', 'episode', 'runtime', 'rating'].every(key => value[key] == null || typeof value[key] === 'number') &&
    ['poster', 'summary', 'episodeName'].every(key => value[key] == null || typeof value[key] === 'string') &&
    ['genres', 'sources', 'director', 'stars'].every(key => value[key] == null ||
      Array.isArray(value[key]) && value[key].every((entry: unknown) => typeof entry === 'string'));
}

export function validItem(value: unknown): value is LibraryItem {
  return isRecord(value) &&
    (value.libraryCategory == null || typeof value.libraryCategory === 'string' && ['movie', 'series', 'music'].includes(value.libraryCategory)) &&
    (value.libraryTitle == null || typeof value.libraryTitle === 'string') &&
    (value.organization == null || validNaming(value.organization)) &&
    (value.mediaType == null || value.mediaType === 'audio' || value.mediaType === 'video') &&
    (value.storageState == null || typeof value.storageState === 'string' && ['staged', 'importing', 'stored', 'error'].includes(value.storageState)) &&
    (value.storageError == null || typeof value.storageError === 'string') &&
    (value.importBlocked == null || typeof value.importBlocked === 'boolean') &&
    (value.groupFolder == null || typeof value.groupFolder === 'boolean') &&
    (!value.groupFolder || typeof value.groupId === 'string' && !!value.groupId && typeof value.groupName === 'string' && !!value.groupName) &&
    ['groupId', 'groupName', 'groupMemberName'].every(key => value[key] == null || typeof value[key] === 'string') &&
    (value.importGroupCount == null || typeof value.importGroupCount === 'number' && Number.isSafeInteger(value.importGroupCount) && value.importGroupCount >= 0) &&
    ['locationId', 'location'].every(key => value[key] == null || typeof value[key] === 'string') &&
    (value.origin == null || typeof value.origin === 'string') &&
    (value.previewThumbnail == null || typeof value.previewThumbnail === 'string') &&
    ['id', 'fileName', 'contentState', 'previewState', 'deleteState'].every(key => typeof value[key] === 'string') &&
    ['size', 'previewCount'].every(key => value[key] == null || typeof value[key] === 'number') &&
    (value.catalog == null || validCatalog(value.catalog));
}

export function mediaIsAudio(item: LibraryItem): boolean {
  return item.mediaType ? item.mediaType === 'audio' : item.previewState === 'not-applicable' || fileKind(item.fileName) === 'audio';
}

export function mediaImportPending(item: LibraryItem): boolean {
  return item.storageState === 'importing' || item.storageState === 'error';
}

export type MediaStatusTone = 'new' | 'ready' | 'active' | 'watched' | 'warning' | 'danger' | 'neutral';
export type MediaWatchState = 'watching' | 'watched';

export function mediaWatchState(members: LibraryItem[], history: WatchHistoryItem[]): MediaWatchState | undefined {
  const byId = new Map<string, WatchHistoryItem>();
  for (const entry of history) if (entry.itemId && !byId.has(entry.itemId)) byId.set(entry.itemId, entry);
  const ready = members.filter(member => member.contentState === 'ready' && member.deleteState === 'active');
  const pool = ready.length ? ready : members;
  let watchedCount = 0;
  for (const member of pool) {
    const entry = byId.get(member.id);
    if (!entry) continue;
    if (!entry.completed && entry.position >= 5) return 'watching';
    if (entry.completed) watchedCount++;
  }
  if (watchedCount > 0) return watchedCount >= pool.length ? 'watched' : 'watching';
  return undefined;
}

export function mediaWatchSummary(members: LibraryItem[], history: WatchHistoryItem[]): {
  state?: MediaWatchState;
  progressPct: number;
  favorite: boolean;
} {
  const byId = new Map<string, WatchHistoryItem>();
  for (const entry of history) if (entry.itemId && !byId.has(entry.itemId)) byId.set(entry.itemId, entry);
  const ready = members.filter(member => member.contentState === 'ready' && member.deleteState === 'active');
  const pool = ready.length ? ready : members;
  let watchedCount = 0;
  let favorite = false;
  let activeProgressPct = 0;
  for (const member of pool) {
    const entry = byId.get(member.id);
    if (!entry) continue;
    if (entry.favorite) favorite = true;
    if (!entry.completed && entry.position >= 5) {
      if (entry.duration && entry.duration > 0) {
        const pct = Math.min(98, Math.max(3, Math.round((entry.position / entry.duration) * 100)));
        if (pct > activeProgressPct) activeProgressPct = pct;
      } else if (activeProgressPct === 0) {
        activeProgressPct = 12;
      }
    }
    if (entry.completed) watchedCount++;
  }
  const state = mediaWatchState(members, history);
  let progressPct = activeProgressPct;
  if (progressPct === 0 && watchedCount > 0 && watchedCount < pool.length) {
    progressPct = Math.min(98, Math.max(4, Math.round((watchedCount / pool.length) * 100)));
  }
  return { state, progressPct, favorite };
}

export function mediaNextUnwatched(members: LibraryItem[], history: WatchHistoryItem[]): LibraryItem | undefined {
  const ready = members.filter(member => member.contentState === 'ready' && member.deleteState === 'active');
  if (ready.length <= 1) return undefined;
  const byId = new Map<string, WatchHistoryItem>();
  for (const entry of history) if (entry.itemId && !byId.has(entry.itemId)) byId.set(entry.itemId, entry);
  // First, resume the most recently in-progress episode.
  let bestInProgress: { item: LibraryItem; updatedAt: number } | undefined;
  for (const member of ready) {
    const entry = byId.get(member.id);
    if (entry && !entry.completed && entry.position >= 5) {
      if (!bestInProgress || entry.updatedAt > bestInProgress.updatedAt) {
        bestInProgress = { item: member, updatedAt: entry.updatedAt };
      }
    }
  }
  if (bestInProgress) return bestInProgress.item;
  // Otherwise, find the first unwatched episode after the last watched episode (or first unwatched overall).
  let lastWatchedIdx = -1;
  for (let i = 0; i < ready.length; i++) {
    if (byId.get(ready[i].id)?.completed) lastWatchedIdx = i;
  }
  if (lastWatchedIdx < 0) return undefined;
  for (let i = lastWatchedIdx + 1; i < ready.length; i++) {
    if (!byId.get(ready[i].id)?.completed) return ready[i];
  }
  return ready.find(member => !byId.get(member.id)?.completed);
}

export function mediaEpisodeShortLabel(item: LibraryItem): string {
  const ep = item.organization?.episode || item.catalog?.episode;
  const season = item.organization?.season ?? item.catalog?.season ?? 0;
  if (ep && ep > 0) return `S${String(season).padStart(2, '0')}E${String(ep).padStart(2, '0')}`;
  return item.groupMemberName || item.fileName;
}

export function mediaItemStatus(item: LibraryItem, watchState?: MediaWatchState): { label: string; tone: MediaStatusTone } {
  if (item.contentState === 'missing') return { label: t('Missing'), tone: 'danger' };
  if (item.contentState !== 'ready') {
    return item.contentState === 'checking'
      ? { label: t('Checking'), tone: 'warning' }
      : { label: t('Downloading'), tone: 'active' };
  }
  if (item.storageState === 'error') return { label: t('Import failed'), tone: 'danger' };
  if (item.storageState === 'importing') return { label: t('Importing'), tone: 'active' };
  if (item.storageState === 'staged') return { label: t('Staged'), tone: 'warning' };
  if (!mediaIsAudio(item) && item.previewState !== 'ready') {
    if (item.previewState === 'error') return { label: t('No preview'), tone: 'danger' };
    if (item.previewState === 'running') return { label: t('Generating'), tone: 'active' };
    return { label: t('Queued'), tone: 'warning' };
  }
  if (watchState === 'watching') return { label: t('In progress'), tone: 'active' };
  if (watchState === 'watched') return { label: t('Watched'), tone: 'watched' };
  return { label: t('Ready'), tone: 'ready' };
}

export function mediaPosterStatus(members: LibraryItem[], watchState?: MediaWatchState): { label: string; tone: MediaStatusTone } | null {
  // Prioritize genuine playback availability and watch progress on posters; move preview generation/error to Details (#40).
  const playable = members.some(m => m.contentState === 'ready' && m.deleteState === 'active' && m.storageState !== 'error');
  if (!playable) {
    const first = members[0];
    if (!first) return null;
    if (first.contentState === 'missing') return { label: t('Missing'), tone: 'danger' };
    if (first.contentState !== 'ready') {
      return first.contentState === 'checking'
        ? { label: t('Checking'), tone: 'warning' }
        : { label: t('Downloading'), tone: 'active' };
    }
    if (first.storageState === 'error') return { label: t('Import failed'), tone: 'danger' };
    if (first.storageState === 'importing') return { label: t('Importing'), tone: 'active' };
    if (first.storageState === 'staged') return { label: t('Staged'), tone: 'warning' };
  }
  if (watchState === 'watching') return { label: t('In progress'), tone: 'active' };
  if (watchState === 'watched') return { label: t('Watched'), tone: 'watched' };
  // Omit the default Ready badge on stored playable posters to eliminate visual noise (#40).
  return null;
}

export function mediaStorageStatus(item: LibraryItem): string {
  switch (item.storageState) {
    case 'staged': return t('Staged');
    case 'importing': return t('Importing');
    case 'stored': return t('Stored');
    case 'error': return t('Import failed');
    default: return '';
  }
}

export function validMediaLocations(value: unknown): value is MediaLocation[] {
  return Array.isArray(value) && value.every(location => isRecord(location) &&
    typeof location.id === 'string' && !!location.id && typeof location.name === 'string' && !!location.name.trim()) &&
    new Set(value.map(location => location.id)).size === value.length;
}

function validPreviews(value: unknown): value is PreviewResponse {
  return isRecord(value) && typeof value.status === 'string' && (value.error == null || typeof value.error === 'string') &&
    Array.isArray(value.images) && value.images.every((image: unknown) => isRecord(image) &&
      typeof image.index === 'number' && Number.isInteger(image.index) && image.index >= 1 && image.index <= 12 && typeof image.url === 'string');
}

export class MediaLibraryView {
  inspection = false;
  inspectionId = '';
  inspectionFolder = false;
  inspectionStored = false;
  inspectionAnchor?: HTMLElement;
  detailOpen = false;
  galleryScroll = { top: 0, left: 0, windowY: 0 };
  items: LibraryItem[] = [];
  locations: MediaLocation[] = [];
  locationFilter = '';
  locationSignature = '';
  location = requiredElement<HTMLSelectElement>('media-location');
  genreFilter = '';
  genreSignature = '';
  genreSelect = requiredElement<HTMLSelectElement>('media-genre');
  yearFilter = '';
  yearSignature = '';
  yearSelect = requiredElement<HTMLSelectElement>('media-year');
  sortSelect = requiredElement<HTMLSelectElement>('media-sort');
  randomPickButton = requiredElement<HTMLButtonElement>('media-random-pick');
  sortMode: 'recent' | 'title' | 'rating' | 'year' | 'size' = 'recent';
  continueOnly = false;
  favoritesOnly = false;
  unwatchedOnly = false;
  hasSubOnly = false;
  missingSubOnly = false;
  runtimeFilter = '';
  query = '';
  searchInput = requiredElement<HTMLInputElement>('media-filter');
  filter = 'all';
  loadedFilter = 'all';
  selected = '';
  catalogSelection = '';
  armedDelete = '';
  armedGroupDelete = '';
  metadataMatchGroup = '';
  loading = false;
  loadError = '';
  retryFilter?: string;
  working = false;
  list = requiredElement('media-list');
  watchHistory: WatchHistoryItem[] = [];
  detail = requiredElement('media-detail');
  content = requiredElement('media-detail-content');
  previewContent = requiredElement('media-preview-content');
  status = requiredElement('media-status');
  loadController?: AbortController;
  previewController?: AbortController;
  previewLoading = '';
  mutationNeedsRefresh = false;
  listSignature = '';
  private lastLibraryResponse = '';
  private lastWatchHistoryResponse = '';
  private revealedSelection = '';
  private consecutiveSyncFailures = 0;
  private transientRetryTimer = 0;
  private pendingImports = new Map<string, Set<string>>();
  previews = new Map<string, PreviewState>();
  previewErrors = new Map<string, string>();
  actionMenus: ReturnType<typeof initializeActionMenus>;
  metadataUpdated = (): void => {
    if (this.working) return;
    if (this.query && !this.selectedItem()) this.localFiltersChanged();
    else this.render();
  };

  constructor(public player: LibraryPlayer, public notice: (message: string) => void, public report: (error: unknown) => void,
    public confirmEmptyParent: (response: Response) => Promise<void>) {
    this.actionMenus = initializeActionMenus(this.detail);
    this.searchInput.addEventListener('input', () => {
      if (this.working) return;
      this.query = this.searchInput.value.trim().toLowerCase();
      this.localFiltersChanged();
    });
    attachSearchHistory(this.searchInput, {
      storageKey: 'cloud-torrent:media-search-history:v1',
      recordOnCommit: true,
    });
    requiredElement('media-filter-clear').addEventListener('click', () => this.clearSearch());
    this.location.addEventListener('change', () => {
      if (this.working) return;
      this.locationFilter = this.location.value;
      this.localFiltersChanged();
    });
    this.genreSelect.addEventListener('change', () => {
      if (this.working) return;
      this.genreFilter = this.genreSelect.value;
      this.localFiltersChanged();
    });
    this.yearSelect.addEventListener('change', () => {
      if (this.working) return;
      this.yearFilter = this.yearSelect.value;
      this.localFiltersChanged();
    });
    try {
      const savedSort = localStorage.getItem('cloud-torrent:media-sort');
      if (savedSort && ['recent', 'title', 'rating', 'year', 'size'].includes(savedSort)) {
        this.sortMode = savedSort as typeof this.sortMode;
        this.sortSelect.value = savedSort;
      }
    } catch { /* ignore */ }
    this.sortSelect.addEventListener('change', () => {
      if (this.working) return;
      this.sortMode = (this.sortSelect.value || 'recent') as typeof this.sortMode;
      try { localStorage.setItem('cloud-torrent:media-sort', this.sortMode); } catch { /* ignore */ }
      this.render();
    });
    this.randomPickButton.addEventListener('click', () => {
      if (this.working) return;
      const groups = mediaGroups(this.visibleItems());
      if (!groups.length) return;
      const unwatched = groups.filter(g => mediaWatchState(g.members, this.watchHistory) !== 'watched');
      const pool = unwatched.length ? unwatched : groups;
      const chosen = pool[Math.floor(Math.random() * pool.length)];
      const pick = chosen.members[0];
      if (!pick) return;
      this.actionMenus.close();
      if (pick.id !== this.selected) this.closePlayer();
      this.selected = pick.id;
      this.detailOpen = true;
      this.catalogSelection = '';
      this.render();
      void this.loadPreviews();
    });
    requiredElement('media-filter-continue').addEventListener('click', () => {
      if (this.working) return;
      this.continueOnly = !this.continueOnly;
      this.localFiltersChanged();
    });
    requiredElement('media-filter-favorites').addEventListener('click', () => {
      if (this.working) return;
      this.favoritesOnly = !this.favoritesOnly;
      this.localFiltersChanged();
    });
    requiredElement('media-filter-unwatched').addEventListener('click', () => {
      if (this.working) return;
      this.unwatchedOnly = !this.unwatchedOnly;
      this.localFiltersChanged();
    });
    document.getElementById('media-more-filters')?.addEventListener('click', () => {
      const btn = document.getElementById('media-more-filters');
      const drawer = document.getElementById('media-filter-options');
      if (!btn || !drawer) return;
      const next = Boolean(drawer.hidden);
      drawer.hidden = !next;
      btn.setAttribute('aria-expanded', String(next));
      btn.classList.toggle('active', next);
      if (next && drawer.getBoundingClientRect().top < 120) {
        window.scrollTo({ top: 0, behavior: 'smooth' });
      }
    });
    document.getElementById('media-active-chips')?.addEventListener('click', event => {
      if (this.working) return;
      const chip = event.target instanceof Element ? event.target.closest<HTMLElement>('[data-clear-facet]') : null;
      if (!chip?.dataset.clearFacet) return;
      const facet = chip.dataset.clearFacet;
      if (facet === 'favorites') { this.favoritesOnly = false; this.localFiltersChanged(); }
      else if (facet === 'unwatched') { this.unwatchedOnly = false; this.localFiltersChanged(); }
      else if (facet === 'hasSub') { this.hasSubOnly = false; this.localFiltersChanged(); }
      else if (facet === 'missingSub') { this.missingSubOnly = false; void this.load(); }
      else if (facet === 'genre') { this.genreFilter = ''; this.localFiltersChanged(); }
      else if (facet === 'year') { this.yearFilter = ''; this.localFiltersChanged(); }
      else if (facet === 'runtime') { this.runtimeFilter = ''; this.localFiltersChanged(); }
      else if (facet === 'all') {
        const hadMissingSub = this.missingSubOnly;
        this.favoritesOnly = false;
        this.unwatchedOnly = false;
        this.hasSubOnly = false;
        this.missingSubOnly = false;
        this.genreFilter = '';
        this.yearFilter = '';
        this.runtimeFilter = '';
        if (hadMissingSub) void this.load();
        else this.localFiltersChanged();
      }
    });
    document.getElementById('media-filter-has-sub')?.addEventListener('click', () => {
      if (this.working) return;
      this.hasSubOnly = !this.hasSubOnly;
      if (this.hasSubOnly && this.missingSubOnly) {
        this.missingSubOnly = false;
        void this.load();
      } else {
        this.localFiltersChanged();
      }
    });
    document.getElementById('media-filter-missing-sub')?.addEventListener('click', () => {
      if (this.working) return;
      this.missingSubOnly = !this.missingSubOnly;
      if (this.missingSubOnly) this.hasSubOnly = false;
      this.actionMenus.close();
      this.closePlayer();
      this.detailOpen = false;
      void this.load();
    });
    document.getElementById('media-runtime')?.addEventListener('change', event => {
      if (this.working) return;
      this.runtimeFilter = (event.currentTarget as HTMLSelectElement).value;
      this.localFiltersChanged();
    });
    document.getElementById('media-batch-sub-btn')?.addEventListener('click', () => {
      if (this.working) return;
      void (async () => {
        try {
          const res = await request('/api/media-library/batch-enrich', { method: 'POST' });
          const data = await res.json() as { total?: number; processed?: number };
          this.notice(t`Batch subtitle fill started (${data.total ?? 0} queued).`);
        } catch (err) {
          this.report(err);
        }
      })();
    });
    for (const button of document.querySelectorAll<HTMLButtonElement>('[data-media-filter]')) {
      button.addEventListener('click', () => {
        if (this.filter === button.dataset.mediaFilter && !this.loadError && !this.catalogSelection) {
          if (!this.detailOpen) return;
          this.exitDetail();
          return;
        }
        this.actionMenus.close();
        this.closePlayer();
        this.closePreview();
        this.filter = button.dataset.mediaFilter || 'all';
        this.detailOpen = false;
        this.catalogSelection = '';
        this.armedDelete = '';
        this.armedGroupDelete = '';
        this.previewController?.abort();
        void this.load();
      });
    }
    requiredElement('media-retry').addEventListener('click', () => {
      if (this.retryFilter) this.filter = this.retryFilter;
      void this.load();
    });
    this.list.addEventListener('click', event => {
      const target = event.target instanceof Element ? event.target.closest<HTMLElement>('[data-media-id]') : null;
      if (!target || this.working) return;
      this.actionMenus.close();
      this.galleryScroll = { top: this.list.scrollTop, left: this.list.scrollLeft, windowY: window.scrollY };
      if (target.dataset.mediaId !== this.selected) this.closePlayer();
      this.selected = target.dataset.mediaId || '';
      this.detailOpen = true;
      if (this.catalogSelection) this.showStatus('');
      this.catalogSelection = '';
      this.armedDelete = '';
      this.armedGroupDelete = '';
      this.render();
      this.detail.scrollTo({ top: 0, left: 0, behavior: 'instant' });
      if (window.scrollY > 0) window.scrollTo({ top: 0, behavior: 'instant' });
      void this.loadPreviews();
    });
    this.detail.addEventListener('click', event => { void this.action(event); });
    document.addEventListener('before-language-change', event => {
      if (!this.pendingImports.size) return;
      event.preventDefault();
      this.notice(t('Wait for the import to finish before changing language.'));
    });
    window.setInterval(() => {
      if (!document.hidden && (!requiredElement('media-view').hidden || this.inspection)) void this.load(true);
    }, POLL_INTERVAL);
  }

  async load(background = false, afterMutation = false): Promise<void> {
    if (this.working && !afterMutation || background && (this.loading || this.retryFilter && this.retryFilter !== this.filter)) return;
    if (this.transientRetryTimer) {
      window.clearTimeout(this.transientRetryTimer);
      this.transientRetryTimer = 0;
    }
    this.loadController?.abort();
    const controller = new AbortController();
    this.loadController = controller;
    this.loading = true;
    let unchanged = false;
    if (!background) {
      requiredElement<HTMLButtonElement>('media-retry').disabled = true;
      this.list.setAttribute('aria-busy', 'true');
      this.showStatus(this.items.length || this.filter !== this.loadedFilter ? t('Loading your library…') : '');
      this.render();
    }
    try {
      const storageScope = this.inspection ? 'all' : 'stored';
      const subParam = !this.inspection && this.missingSubOnly ? '&missingChineseSub=1' : '';
      const response = await request(`/api/media-library?grouped=1&storage=${storageScope}${subParam}`, {
        cache: 'no-store',
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(12000)]),
      });
      const rawText = await response.text();
      if (controller.signal.aborted) return;
      const payloadKey = `${storageScope}\0${subParam}\0${rawText}`;
      const data: unknown = JSON.parse(rawText);
      if (!isRecord(data) || !Array.isArray(data.items) || !data.items.every(validItem) ||
        data.locations != null && !validMediaLocations(data.locations) ||
        data.warning != null && typeof data.warning !== 'string') throw new Error(t('Invalid media library response.'));
      unchanged = background && !afterMutation && payloadKey === this.lastLibraryResponse &&
        this.filter === this.loadedFilter && !this.loadError && !this.catalogSelection && !this.mutationNeedsRefresh;
      this.lastLibraryResponse = payloadKey;
      this.consecutiveSyncFailures = 0;
      if (this.transientRetryTimer) {
        window.clearTimeout(this.transientRetryTimer);
        this.transientRetryTimer = 0;
      }
      if (unchanged) {
        void this.loadWatchHistory();
        const selected = this.selectedItem();
        if (selected && !mediaIsAudio(selected) && selected.contentState === 'ready' &&
          (!this.previews.has(selected.id) || !['ready', 'error', 'not-applicable'].includes(selected.previewState))) {
          void this.loadPreviews();
        }
        return;
      }
      this.locations = data.locations ?? [];
      if (this.locations.length <= 1 || !this.locations.some(location => location.id === this.locationFilter)) this.locationFilter = '';
      const visible = this.visibleItems(data.items);
      if (this.catalogSelection) {
        this.selected = this.catalogSelection;
        if (data.items.some(item => item.id === this.catalogSelection)) this.catalogSelection = '';
      } else if (!this.detailOpen && !this.inspection) {
        this.selected = '';
      } else if (!visible.some(item => item.id === this.selected)) {
        const selectedIndex = this.items.findIndex(item => item.id === this.selected);
        const previousGroup = this.items[selectedIndex]?.groupId;
        const remaining = new Set(visible.map(item => item.id));
        const neighbor = this.filter === this.loadedFilter && selectedIndex >= 0 ?
          [...this.items.slice(selectedIndex + 1), ...this.items.slice(0, selectedIndex).reverse()]
            .find(item => remaining.has(item.id)) : undefined;
        this.selected = (previousGroup ? visible.find(item => item.groupId === previousGroup)?.id : undefined) || neighbor?.id || visible[0]?.id || '';
      }
      this.items = data.items;
      void this.loadWatchHistory();
      if (this.inspection && !this.inspectionStored && this.items.find(item => item.id === this.inspectionId)?.storageState === 'stored') {
        this.inspectionStored = true;
        document.dispatchEvent(new Event('file-media-imported'));
      }
      this.mutationNeedsRefresh = false;
      this.loadedFilter = this.filter;
      this.loadError = '';
      this.retryFilter = undefined;
      for (const id of this.previews.keys()) if (!this.items.some(item => item.id === id)) this.previews.delete(id);
      for (const id of this.previewErrors.keys()) if (!this.items.some(item => item.id === id)) this.previewErrors.delete(id);
      requiredElement('media-count').textContent = String(visible.length);
      const missingSelection = this.catalogSelection && !this.items.some(item => item.id === this.catalogSelection);
      this.showStatus(missingSelection ? t('This title is no longer available. Open Movies & TV to find another download.') :
        data.warning ? t(data.warning) : '', !!missingSelection || !!data.warning);
      this.render();
      if (this.selected) void this.loadPreviews();
    } catch (error) {
      if (!controller.signal.aborted) {
        if (background && !afterMutation && !this.loadError && !this.mutationNeedsRefresh && this.items.length > 0 && this.filter === this.loadedFilter && !this.catalogSelection && ++this.consecutiveSyncFailures < 2) {
          console.warn('[media-library] transient background sync failed, retrying:', errorMessage(error));
          this.transientRetryTimer = window.setTimeout(() => {
            this.transientRetryTimer = 0;
            if (!this.working && !this.loading && !document.hidden && (!requiredElement('media-view').hidden || this.inspection)) {
              void this.load(true);
            }
          }, 250);
        } else {
          this.loadError = errorMessage(error);
          this.retryFilter = this.filter;
          this.filter = this.loadedFilter;
          this.showStatus(t`Library unavailable: ${this.loadError}`, true);
        }
      }
    } finally {
      if (this.loadController === controller) {
        this.loading = false;
        if (!background) this.list.setAttribute('aria-busy', 'false');
        requiredElement<HTMLButtonElement>('media-retry').disabled = false;
        requiredElement('media-retry').hidden = !this.loadError;
        this.location.disabled = this.working;
        if (!unchanged) {
          this.location.dispatchEvent(new Event('custom-select-sync'));
          if (!this.visibleItems().length || this.loadError || this.catalogSelection) this.render();
        }
      }
    }
  }

  getFilterSnapshot(): { filters: Record<string, unknown>; sort: string } {
    return {
      filters: {
        category: this.filter,
        query: this.query,
        continueOnly: this.continueOnly,
        favoritesOnly: this.favoritesOnly,
        unwatchedOnly: this.unwatchedOnly,
        hasSubOnly: this.hasSubOnly,
        missingSubOnly: this.missingSubOnly,
        genre: this.genreFilter,
        year: this.yearFilter,
        runtime: this.runtimeFilter,
        location: this.locationFilter,
      },
      sort: this.sortMode,
    };
  }

  applySavedView(view: SavedFilterView): void {
    const f = view.filters || {};
    const nextCategory = typeof f.category === 'string' && ['all', 'movie', 'series', 'music'].includes(f.category) ? f.category : 'all';
    const nextMissingSub = Boolean(f.missingSubOnly);
    const needsReload = nextCategory !== this.filter || nextMissingSub !== this.missingSubOnly;
    this.filter = nextCategory;
    this.query = typeof f.query === 'string' ? f.query.trim().toLowerCase() : '';
    this.searchInput.value = this.query;
    this.continueOnly = Boolean(f.continueOnly);
    this.favoritesOnly = Boolean(f.favoritesOnly);
    this.unwatchedOnly = Boolean(f.unwatchedOnly);
    this.hasSubOnly = !nextMissingSub && Boolean(f.hasSubOnly);
    this.missingSubOnly = nextMissingSub;
    this.genreFilter = typeof f.genre === 'string' ? f.genre : '';
    this.yearFilter = typeof f.year === 'string' ? f.year : '';
    this.runtimeFilter = typeof f.runtime === 'string' ? f.runtime : '';
    this.locationFilter = typeof f.location === 'string' ? f.location : '';
    if (typeof view.sort === 'string' && ['recent', 'title', 'rating', 'year', 'size'].includes(view.sort)) {
      this.sortMode = view.sort as typeof this.sortMode;
    }
    this.detailOpen = false;
    if (needsReload) void this.load();
    else this.localFiltersChanged();
  }

  selectedItem(): LibraryItem | undefined {
    return this.visibleItems().find(item => item.id === this.selected);
  }

  visibleItems(items = this.items): LibraryItem[] {
    if (this.inspection) {
      const inspected = items.find(item => item.id === this.inspectionId);
      return inspected ? items.filter(item => (item.groupId || item.id) === (inspected.groupId || inspected.id)) : [];
    }
    if (items.some(item => item.storageState === 'staged' || item.locationId === 'downloads')) {
      items = items.filter(item => item.storageState !== 'staged' && item.locationId !== 'downloads');
    }
    if (this.filter && this.filter !== 'all') {
      items = items.filter(item =>
        (item.libraryCategory || (mediaIsAudio(item) ? 'music' : item.catalog?.kind === 'series' ? 'series' : 'movie')) === this.filter);
    }
    if (this.continueOnly) {
      const activeIds = new Set(this.watchHistory
        .filter(e => !e.completed && !e.dismissedContinue && e.position >= 5 && e.itemId)
        .map(e => e.itemId!));
      const activeGroups = new Set(items
        .filter(item => item.contentState === 'ready' && item.deleteState === 'active' && activeIds.has(item.id))
        .map(item => item.groupId || item.id));
      items = items.filter(item => activeGroups.has(item.groupId || item.id));
    }
    if (this.favoritesOnly) {
      const favIds = new Set(this.watchHistory.filter(e => e.favorite && e.itemId).map(e => e.itemId!));
      const favGroups = new Set(items.filter(item => favIds.has(item.id)).map(item => item.groupId || item.id));
      items = items.filter(item => favGroups.has(item.groupId || item.id));
    }
    if (this.unwatchedOnly) {
      const watchedIds = new Set(this.watchHistory.filter(e => e.completed && e.itemId).map(e => e.itemId!));
      items = items.filter(item => !watchedIds.has(item.id));
    }
    if (this.genreFilter) {
      const genreGroups = new Set(items.filter(item => (item.catalog?.genres || []).includes(this.genreFilter)).map(item => item.groupId || item.id));
      items = items.filter(item => genreGroups.has(item.groupId || item.id));
    }
    if (this.yearFilter) {
      const targetYear = Number(this.yearFilter);
      const yearGroups = new Set(items.filter(item => (item.organization?.year || item.catalog?.year) === targetYear).map(item => item.groupId || item.id));
      items = items.filter(item => yearGroups.has(item.groupId || item.id));
    }
    if (this.hasSubOnly) {
      // Strictly require verified Chinese subtitle availability (#44).
      const subGroups = new Set(items.filter(item => item.hasChineseSub === true).map(item => item.groupId || item.id));
      items = items.filter(item => subGroups.has(item.groupId || item.id));
    }
    if (this.runtimeFilter) {
      // Strictly require positive known runtime; never treat unknown runtime as a confirmed match (#44).
      const rtGroups = new Set(items.filter(item => {
        const rt = item.catalog?.runtime || 0;
        if (rt <= 0) return false;
        if (this.runtimeFilter === 'under120') return rt < 120;
        if (this.runtimeFilter === 'short') return rt < 90;
        if (this.runtimeFilter === 'long') return rt > 150;
        return true;
      }).map(item => item.groupId || item.id));
      items = items.filter(item => rtGroups.has(item.groupId || item.id));
    }
    if (!this.locationFilter && !this.query) return items;
    const matches = new Set(items.filter(item => (!this.locationFilter || item.locationId === this.locationFilter) &&
      (!this.query || [
        item.groupName, item.groupMemberName, item.fileName, item.libraryTitle,
        item.catalog?.name, localizedRelease(item.catalog)?.name,
        item.organization?.artist,
        ...(item.catalog?.stars || []),
        ...(item.catalog?.director || []),
        ...(item.catalog?.genres || []),
      ].some(name => name?.toLowerCase().includes(this.query)))).map(item => item.groupId || item.id));
    return items.filter(item => (!this.locationFilter || item.locationId === this.locationFilter) && matches.has(item.groupId || item.id));
  }

  private localFiltersChanged(): void {
    this.actionMenus.close();
    if (this.catalogSelection) this.showStatus('');
    this.catalogSelection = '';
    this.armedDelete = '';
    this.armedGroupDelete = '';
    const items = this.visibleItems();
    if (!items.some(item => item.id === this.selected)) {
      this.closePlayer();
      this.closePreview();
      this.previewController?.abort();
      this.selected = items[0]?.id || '';
    }
    this.render();
    if (this.selected) void this.loadPreviews();
  }

  private clearSearch(): void {
    if (this.working) return;
    this.searchInput.value = this.query = '';
    this.localFiltersChanged();
    this.searchInput.focus({ preventScroll: true });
  }

  selectItem(id: string): void {
    this.leaveInspection();
    this.actionMenus.close();
    this.closePlayer();
    this.closePreview();
    this.filter = 'all';
    this.continueOnly = false;
    this.locationFilter = '';
    this.searchInput.value = this.query = '';
    this.selected = id;
    this.detailOpen = true;
    this.revealedSelection = '';
    this.catalogSelection = id;
    this.armedDelete = '';
    this.armedGroupDelete = '';
    this.previewController?.abort();
  }

  async inspect(id: string, wholeFolder = false): Promise<void> {
    this.inspectionAnchor = document.activeElement instanceof HTMLElement ? document.activeElement : undefined;
    this.closePlayer();
    this.closePreview();
    this.actionMenus.close();
    this.inspection = true;
    this.inspectionId = id;
    this.inspectionFolder = wholeFolder;
    this.inspectionStored = false;
    this.filter = 'all';
    this.locationFilter = '';
    this.searchInput.value = this.query = '';
    this.detailOpen = true;
    this.selected = id;
    this.catalogSelection = id;
    const host = requiredElement('file-media-inspector');
    host.append(requiredElement('media-feedback'), this.detail);
    host.hidden = false;
    requiredElement('library-view').hidden = true;
    this.detail.hidden = false;
    await this.load();
    if (this.inspection && this.inspectionId === id &&
      (document.activeElement === this.inspectionAnchor || document.activeElement === document.body)) this.detail.focus({ preventScroll: true });
  }

  leaveInspection(): void {
    if (!this.inspection) return;
    this.closePlayer();
    this.closePreview();
    this.previewController?.abort();
    this.loadController?.abort();
    const root = requiredElement('media-view');
    const layout = root.querySelector('.media-review-layout')!;
    root.insertBefore(requiredElement('media-feedback'), layout);
    layout.append(this.detail);
    requiredElement('file-media-inspector').hidden = true;
    requiredElement('library-view').hidden = false;
    this.inspection = false;
    this.inspectionId = '';
    this.selected = '';
    this.detailOpen = false;
    this.metadataMatchGroup = '';
    renderInto(this.content, null);
    this.inspectionAnchor?.focus({ preventScroll: true });
    this.inspectionAnchor = undefined;
  }

  closePlayer(): void {
    if (this.player.itemId) {
      this.player.close(false);
      void this.loadWatchHistory();
    }
  }

  private async loadWatchHistory(): Promise<void> {
    if (this.inspection) return;
    try {
      const resp = await request('/api/watch-history', { cache: 'no-store', signal: AbortSignal.timeout(6000) });
      const text = await resp.text();
      if (!text.trim().startsWith('{')) return;
      if (text === this.lastWatchHistoryResponse) return;
      const parsed = JSON.parse(text) as { items?: WatchHistoryItem[] };
      if (!Array.isArray(parsed.items)) return;
      this.lastWatchHistoryResponse = text;
      this.watchHistory = parsed.items.filter(entry =>
        entry && typeof entry.key === 'string' && typeof entry.position === 'number' && (entry.completed || entry.favorite || entry.position >= 5));
      if (!this.working) this.render();
    } catch {
      // Optional cross-device watch history never blocks library browsing.
    }
  }

  private continueGroupRecency(pool: LibraryItem[]): Map<string, number> {
    const entryById = new Map<string, WatchHistoryItem>();
    for (const entry of this.watchHistory) {
      if (!entry.completed && !entry.dismissedContinue && entry.position >= 5 && entry.itemId && !entryById.has(entry.itemId)) {
        entryById.set(entry.itemId, entry);
      }
    }
    const recency = new Map<string, number>();
    for (const item of pool) {
      if (item.contentState !== 'ready' || item.deleteState !== 'active') continue;
      const entry = entryById.get(item.id);
      if (!entry) continue;
      const groupKey = item.groupId || item.id;
      const ts = typeof entry.updatedAt === 'number' ? entry.updatedAt : 0;
      const prev = recency.get(groupKey);
      if (prev === undefined || ts > prev) recency.set(groupKey, ts);
    }
    return recency;
  }

  private async playMember(item: LibraryItem, autoplay: boolean, anchor?: HTMLElement | null, resumePosition?: number): Promise<void> {
    const group = mediaGroups(this.items).find(candidate => candidate.members.some(member => member.id === item.id));
    const readyMembers = (group?.members || [item]).filter(member => member.contentState === 'ready' && member.deleteState === 'active');
    const multiMember = !!group && group.members.length > 1;
    const savedWatch = this.watchHistory.find(entry => entry.itemId === item.id);
    const savedServerResume = resumePosition ?? (!savedWatch?.completed ? savedWatch?.position : undefined);
    const titles: Record<string, string> = {};
    for (const member of readyMembers) titles[member.id] = playbackTitle(member, multiMember);
    try {
      await this.player.openItem(
        item.id,
        playbackTitle(item, multiMember),
        autoplay,
        anchor || undefined,
        item.fileName,
        mediaIsAudio(item) ? 'audio' : 'video',
        readyMembers.length > 1 ? {
          itemIds: readyMembers.map(member => member.id),
          titles,
          resumePosition: savedServerResume,
          onSelect: (nextItemId, nextAutoplay) => {
            const next = this.items.find(member => member.id === nextItemId && member.contentState === 'ready' && member.deleteState === 'active');
            if (!next) return;
            this.selected = next.id;
            this.armedGroupDelete = '';
            this.armedDelete = '';
            this.closePreview();
            this.previewController?.abort();
            void this.playMember(next, nextAutoplay, this.player.opener);
            void this.loadPreviews();
          },
        } : undefined,
        savedServerResume,
        savedWatch?.subtitleKey,
        savedWatch?.audioTrack,
      );
    } catch (error) {
      this.report(error);
    }
  }

  private importRequestPending(item: LibraryItem): boolean {
    if (!this.pendingImports.size) return false;
    const groupId = item.groupId || item.id;
    const members = this.items.filter(member => (member.groupId || member.id) === groupId);
    return [...this.pendingImports].some(([pendingGroup, ids]) =>
      pendingGroup === groupId || ids.has(item.id) || members.some(member => ids.has(member.id)));
  }

  private async importFiles(item: LibraryItem, plan: MediaImportPlan): Promise<void> {
    const groupId = item.groupId || item.id;
    if (this.importRequestPending(item) || this.working || this.loadError || this.mutationNeedsRefresh) {
      throw new Error(t('Another import or deletion is using this folder. Wait for it to finish, then retry the import.'));
    }
    this.pendingImports.set(groupId, new Set([item.id, ...plan.files.map(file => file.id)]));
    this.armedDelete = '';
    this.armedGroupDelete = '';
    this.renderDetail();
    const signal = AbortSignal.timeout(60000);
    try {
      await request(`/api/media-library/${encodeURIComponent(item.id)}/import`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ scope: plan.scope, naming: plan.naming, token: plan.token }), signal,
      });
      this.notice(t('Library import requested.'));
      document.dispatchEvent(new Event('file-media-imported'));
    } catch (error) {
      if (signal.aborted) this.report(new Error(t('The request timed out. Refreshing the library to check its result.')));
      else if (!this.inspection || this.selected !== item.id || this.selectedItem()?.storageState !== 'staged') this.report(error);
      throw error;
    } finally {
      this.pendingImports.delete(groupId);
      this.mutationNeedsRefresh = true;
      await this.load(false, true);
      this.renderDetail();
    }
  }

  syncPlayback(): void {
    const playing = this.player.itemId === this.selected && !!this.selected;
    requiredElement('media-player-slot').hidden = !playing;
    const selected = this.selectedItem();
    this.previewContent.hidden = playing || !!selected && mediaIsAudio(selected);
    this.detail.classList.toggle('playing', playing);
  }

  private showStatus(message: string, error = false): void {
    this.status.textContent = message;
    this.status.hidden = !message;
    this.status.setAttribute('role', error ? 'alert' : 'status');
  }

  closePreview(): void {
    this.detail.querySelector<HTMLDialogElement>('.preview-viewer[open]')?.close();
  }

  render(): void {
    const switching = this.filter !== this.loadedFilter;
    this.searchInput.disabled = this.working || switching;
    requiredElement<HTMLButtonElement>('media-filter-clear').disabled = this.working || switching;
    requiredElement('media-filter-clear').hidden = !this.query;
    const locationField = requiredElement('media-location-field');
    if (this.locations.length <= 1 && locationField.contains(document.activeElement)) {
      document.querySelector<HTMLButtonElement>(`[data-media-filter="${this.filter}"]`)?.focus();
    }
    locationField.hidden = this.locations.length <= 1;
    const locationSignature = JSON.stringify(this.locations);
    if (locationSignature !== this.locationSignature) {
      renderInto(this.location, <>
        <option value="">{t('All locations')}</option>
        {this.locations.map(location => <option key={location.id} value={location.id}>{location.id === 'downloads' ? t('Download folder') : location.name}</option>)}
      </>);
      this.locationSignature = locationSignature;
    }
    this.location.value = this.locationFilter;
    this.location.disabled = this.working || switching;
    this.location.dispatchEvent(new Event('custom-select-sync'));
    const storedForFacets = this.items.filter(item => item.storageState !== 'staged' && item.locationId !== 'downloads');
    const continueRecency = this.continueGroupRecency(storedForFacets);
    const continueCount = continueRecency.size;
    if (this.continueOnly && continueCount === 0 && !this.loading) this.continueOnly = false;
    const continueButton = requiredElement<HTMLButtonElement>('media-filter-continue');
    continueButton.hidden = this.inspection || (continueCount === 0 && !this.continueOnly);
    continueButton.disabled = this.working || switching;
    continueButton.classList.toggle('active', this.continueOnly);
    continueButton.setAttribute('aria-pressed', String(this.continueOnly));
    requiredElement('media-filter-continue-count').textContent = continueCount > 0 ? String(continueCount) : '';
    const allGenres = [...new Set(storedForFacets.flatMap(item => item.catalog?.genres || []))].sort((a, b) => a.localeCompare(b));
    const allYears = [...new Set(storedForFacets.map(item => item.organization?.year || item.catalog?.year).filter((y): y is number => typeof y === 'number' && y > 1800))].sort((a, b) => b - a);
    if (this.genreFilter && !allGenres.includes(this.genreFilter)) this.genreFilter = '';
    if (this.yearFilter && !allYears.includes(Number(this.yearFilter))) this.yearFilter = '';
    const favButton = requiredElement<HTMLButtonElement>('media-filter-favorites');
    favButton.disabled = this.working || switching;
    favButton.classList.toggle('active', this.favoritesOnly);
    favButton.setAttribute('aria-pressed', String(this.favoritesOnly));
    const unwatchedButton = requiredElement<HTMLButtonElement>('media-filter-unwatched');
    unwatchedButton.disabled = this.working || switching;
    unwatchedButton.classList.toggle('active', this.unwatchedOnly);
    unwatchedButton.setAttribute('aria-pressed', String(this.unwatchedOnly));
    const hasSubBtn = document.getElementById('media-filter-has-sub') as HTMLButtonElement | null;
    if (hasSubBtn) {
      hasSubBtn.disabled = this.working || switching;
      hasSubBtn.classList.toggle('active', this.hasSubOnly);
      hasSubBtn.setAttribute('aria-pressed', String(this.hasSubOnly));
    }
    const missingSubBtn = document.getElementById('media-filter-missing-sub') as HTMLButtonElement | null;
    if (missingSubBtn) {
      missingSubBtn.disabled = this.working || switching;
      missingSubBtn.classList.toggle('active', this.missingSubOnly);
      missingSubBtn.setAttribute('aria-pressed', String(this.missingSubOnly));
    }
    const runtimeSelect = document.getElementById('media-runtime') as HTMLSelectElement | null;
    if (runtimeSelect) {
      runtimeSelect.value = this.runtimeFilter;
      runtimeSelect.disabled = this.working || switching;
      runtimeSelect.dispatchEvent(new Event('custom-select-sync'));
    }
    const batchSubBtn = document.getElementById('media-batch-sub-btn') as HTMLButtonElement | null;
    if (batchSubBtn) {
      batchSubBtn.hidden = this.inspection || !this.missingSubOnly || storedForFacets.length === 0;
      batchSubBtn.disabled = this.working || switching;
    }
    const activeFacetChips: { key: string; label: string }[] = [];
    if (this.favoritesOnly) activeFacetChips.push({ key: 'favorites', label: `★ ${t('Favorites')}` });
    if (this.unwatchedOnly) activeFacetChips.push({ key: 'unwatched', label: t('Unwatched') });
    if (this.hasSubOnly) activeFacetChips.push({ key: 'hasSub', label: t('Has Chinese subtitles') });
    if (this.missingSubOnly) activeFacetChips.push({ key: 'missingSub', label: t('Missing Chinese subtitles') });
    if (this.genreFilter) activeFacetChips.push({ key: 'genre', label: `${t('Genre')}: ${t(this.genreFilter)}` });
    if (this.yearFilter) activeFacetChips.push({ key: 'year', label: `${t('Year')}: ${this.yearFilter}` });
    if (this.runtimeFilter) {
      const rtLabel = this.runtimeFilter === 'under120' ? t('Under 2 hours') : this.runtimeFilter === 'short' ? t('Under 90 minutes') : t('Over 150 minutes');
      activeFacetChips.push({ key: 'runtime', label: `${t('Runtime')}: ${rtLabel}` });
    }
    const filterBadge = document.getElementById('media-filter-badge');
    if (filterBadge) {
      filterBadge.hidden = activeFacetChips.length === 0;
      filterBadge.textContent = activeFacetChips.length > 0 ? String(activeFacetChips.length) : '';
    }
    const chipsHost = document.getElementById('media-active-chips');
    if (chipsHost) {
      const showChips = !this.inspection && !this.detailOpen && activeFacetChips.length > 0;
      chipsHost.hidden = !showChips;
      if (showChips) {
        renderInto(chipsHost, <>
          {activeFacetChips.map(chip => <button key={chip.key} type="button" className="small media-active-chip" data-clear-facet={chip.key}>
            <span>{chip.label}</span>
            <span aria-hidden="true">×</span>
          </button>)}
          <button type="button" className="text-button small" data-clear-facet="all">{t('Reset filters')}</button>
        </>);
      }
    }
    const genreField = requiredElement('media-genre-field');
    genreField.hidden = allGenres.length <= 1;
    const gSig = JSON.stringify([language(), allGenres]);
    if (gSig !== this.genreSignature) {
      renderInto(this.genreSelect, <>
        <option value="">{t('All genres')}</option>
        {allGenres.map(g => <option key={g} value={g}>{t(g)}</option>)}
      </>);
      this.genreSignature = gSig;
    }
    this.genreSelect.value = this.genreFilter;
    this.genreSelect.disabled = this.working || switching;
    this.genreSelect.dispatchEvent(new Event('custom-select-sync'));
    const yearField = requiredElement('media-year-field');
    yearField.hidden = allYears.length <= 1;
    const ySig = JSON.stringify(allYears);
    if (ySig !== this.yearSignature) {
      renderInto(this.yearSelect, <>
        <option value="">{t('All years')}</option>
        {allYears.map(y => <option key={y} value={String(y)}>{String(y)}</option>)}
      </>);
      this.yearSignature = ySig;
    }
    this.yearSelect.value = this.yearFilter;
    this.yearSelect.disabled = this.working || switching;
    this.yearSelect.dispatchEvent(new Event('custom-select-sync'));
    this.list.hidden = switching;
    this.detail.hidden = switching;
    const visible = this.visibleItems();
    const groups = mediaGroups(visible);
    if (this.continueOnly) {
      groups.sort((a, b) => (continueRecency.get(b.id) ?? 0) - (continueRecency.get(a.id) ?? 0));
    } else if (this.sortMode === 'title') {
      groups.sort((a, b) => title(a.members[0]).localeCompare(title(b.members[0]), undefined, { numeric: true }));
    } else if (this.sortMode === 'rating') {
      groups.sort((a, b) => (b.members[0].catalog?.rating ?? 0) - (a.members[0].catalog?.rating ?? 0));
    } else if (this.sortMode === 'year') {
      groups.sort((a, b) => (b.members[0].organization?.year || b.members[0].catalog?.year || 0) - (a.members[0].organization?.year || a.members[0].catalog?.year || 0));
    } else if (this.sortMode === 'size') {
      const groupSize = (g: typeof groups[number]) => g.members.reduce((sum, m) => sum + (m.size || 0), 0);
      groups.sort((a, b) => groupSize(b) - groupSize(a));
    }
    this.sortSelect.value = this.sortMode;
    this.sortSelect.disabled = this.working || switching;
    this.sortSelect.dispatchEvent(new Event('custom-select-sync'));
    this.randomPickButton.disabled = this.working || switching || groups.length < 2;
    this.list.hidden = switching || this.inspection || this.detailOpen && !!this.selected;
    this.detail.hidden = switching || !this.inspection && !this.detailOpen && groups.length > 0;
    requiredElement('media-view').classList.toggle('showing-detail', this.detailOpen && !!this.selected);
    requiredElement('media-count').textContent = switching ? '—' : String(groups.length);
    for (const button of document.querySelectorAll<HTMLButtonElement>('[data-media-filter]')) {
      const active = button.dataset.mediaFilter === this.filter;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
    }
    const rows = groups.map(group => {
      const original = group.members.find(member => member.id === this.selected) || group.members[0];
      const item = { ...original, catalog: localizedRelease(original.catalog) };
      const single = group.members.length === 1;
      const isSeries = item.libraryCategory === 'series' || item.catalog?.kind === 'series';
      const isAudio = mediaIsAudio(item);
      const countLabel = isSeries ? t('{0} episodes', group.members.length) :
        isAudio ? t('{0} tracks', group.members.length) : t('{0} media files', group.members.length);
      const year = item.organization?.year || item.catalog?.year;
      const watchSummary = mediaWatchSummary(group.members, this.watchHistory);
      const badge = mediaPosterStatus(group.members, watchSummary.state);
      const folderMatchesCatalog = !isAudio && group.folder && !!original.catalog?.name &&
        (titleCompareKey(group.name) === titleCompareKey(original.catalog.name) ||
          (!!original.catalog.originalName && titleCompareKey(group.name) === titleCompareKey(original.catalog.originalName)));
      const rowTitle = single ? title(original) :
        (group.folder ? (folderMatchesCatalog ? (item.catalog?.name || group.name) : group.name) : title(original));
      return {
        key: group.id, active: group.members.some(member => member.id === this.selected),
        id: item.id, title: rowTitle,
        kind: isAudio ? t('Music') : isSeries ? t('TV Series') : t('Movies'),
        description: single ? cardFacts(item) : [isAudio ? item.organization?.artist || '' : '', year ? String(year) : '', countLabel].filter(Boolean).join(' · '),
        poster: item.catalog?.poster,
        preview: isAudio ? undefined : item.previewThumbnail,
        badge,
        progressPct: watchSummary.progressPct,
        favorite: watchSummary.favorite,
      };
    });
    const signature = JSON.stringify([this.selected, this.working, rows]);
    if (signature !== this.listSignature) {
      renderInto(this.list, rows.map(row => <button type="button" className={`media-list-card${row.active ? ' active' : ''}`}
        data-media-id={row.id} data-key={row.key} key={row.key} disabled={this.working}
        aria-pressed={row.active} aria-controls="media-detail">
        <LibraryArtwork poster={row.poster} preview={row.preview} label={row.title} kind={row.kind} badge={row.badge} progressPct={row.progressPct} favorite={row.favorite} />
        <span className="media-list-copy">
          <strong>{row.title}</strong>
          {row.description && <small>{row.description}</small>}
        </span>
      </button>));
      this.listSignature = signature;
    }
    if (!this.inspection) loadChineseMetadata(groups.map(group => group.members[0]?.catalog), this.metadataUpdated);
    this.renderDetail();
    this.revealSelection();
  }

  private revealSelection(): void {
    if (this.selected === this.revealedSelection || !this.list.getClientRects().length) return;
    const card = this.list.querySelector<HTMLElement>('.media-list-card.active');
    if (!card) return;
    const bounds = this.list.getBoundingClientRect(), selected = card.getBoundingClientRect();
    const top = bounds.top + this.list.clientTop, left = bounds.left + this.list.clientLeft;
    this.list.scrollBy({
      top: Math.min(0, selected.top - top) || Math.max(0, selected.bottom - top - this.list.clientHeight),
      left: Math.min(0, selected.left - left) || Math.max(0, selected.right - left - this.list.clientWidth),
      behavior: 'instant',
    });
    this.revealedSelection = this.selected;
  }

  renderDetail(): void {
    const selected = this.selectedItem();
    const selectedTitle = selected ? title(selected) : '';
    if (this.player.itemId && (this.player.itemId !== selected?.id || selected.contentState !== 'ready' || selected.deleteState !== 'active')) this.closePlayer();
    this.syncPlayback();
    const item = selected ? { ...selected, catalog: localizedRelease(selected.catalog, true) } : undefined;
    if (selected && (this.detailOpen || this.inspection)) loadChineseMetadata([selected.catalog], this.metadataUpdated, false, true);
    if (selected) loadChineseEpisode(selected.catalog, this.metadataUpdated);
    if (!item) {
      renderInto(this.previewContent, null);
      if (this.loading || this.loadError) {
        renderInto(this.content, <div className="media-detail-empty" role={this.loading ? 'status' : undefined}>
          {this.loading && <SkeletonRows count={3} label={t('Loading your library…')} />}
          <h3>{this.loading ? t('Loading your library…') : t('Could not load media')}</h3>
          {!this.loading && <p>{t('Retry to load your media. Nothing has been changed.')}</p>}
          <button type="button" className="text-button" data-media-action={this.inspection || this.detailOpen ? 'back' : 'files'} disabled={this.working}>
            {this.inspection ? t('Back to files') : this.detailOpen ? t('Back to media library') : t('Open Downloads')}
          </button>
        </div>);
        return;
      }
      renderInto(this.content, <div className="media-detail-empty">
        <span className="empty-state-icon" aria-hidden="true">{actionIcon('library')}</span>
        <h3>{this.catalogSelection ? t('Title unavailable') : this.query ? t('No matching media') : this.locationFilter ? t('No media in this location') : this.filter === 'pending' ? t('Nothing to review') : t('No media here yet')}</h3>
        <p>{this.query ? t('Try another name, change the view or location, or clear the search.') : t('Import completed audio and video from Downloads to build your media library.')}</p>
        <button type="button" className="primary" data-media-action={this.inspection || this.catalogSelection ? 'back' : this.query ? 'clear-search' : 'files'} disabled={this.working}>{this.inspection ? t('Back to files') : this.catalogSelection ? t('Back to media library') : this.query ? t('Clear filter') : t('Open Downloads')}</button>
      </div>);
      return;
    }
    const unavailable = item.deleteState !== 'active' || this.working;
    const pendingImport = this.importRequestPending(item);
    const cannotMutate = unavailable || !!this.loadError || this.mutationNeedsRefresh || pendingImport;
    const genres = (item.catalog?.genres || []).map(name => t(name)).join(' · ');
    const previews = this.previews.get(item.id);
    const playing = this.player.itemId === item.id;
    const audio = mediaIsAudio(item);
    const storageStatus = mediaStorageStatus(item);
    const importing = mediaImportPending(item);
    const canImport = !!item.storageState && item.storageState !== 'stored';
    const group = mediaGroups(this.items).find(group => group.members.some(member => member.id === item.id));
    const folder = !!group?.folder;
    const multiMember = !!group && group.members.length > 1;
    const groupPending = !!group?.members.some(mediaImportPending);
    const groupBlocked = !!group?.members.some(member => member.importBlocked || member.deleteState !== 'active');
    const groupUnready = canImport && !!group?.members.some(member => member.contentState !== 'ready');
    const groupDeleteArmed = this.armedGroupDelete === group?.id;
    const fileDeleteBlocked = cannotMutate || importing || groupPending;
    const folderDeleteBlocked = cannotMutate || groupPending || groupBlocked;
    const detailBadge = mediaItemStatus({ ...item, storageState: 'stored' }, mediaWatchState([item], this.watchHistory));
    const showDetailBadge = !(item.storageState === 'stored' && detailBadge.tone === 'ready');
    const rawLocationLabel = item.location && !(item.locationId === 'downloads' && item.storageState === 'staged') ?
      (item.locationId === 'downloads' ? t('Download folder') : item.location) : '';
    const locationLabel = (this.inspection || this.locations.length > 1) ? rawLocationLabel : '';
    const chineseNotice = metadataNotice(item.catalog, () => {
      loadChineseMetadata([item.catalog], this.metadataUpdated, true, true);
      loadChineseEpisode(item.catalog, this.metadataUpdated, true);
    });
    const hasCatalogDetails = !!(genres || item.catalog?.summary || item.catalog?.stars?.length || item.catalog?.director?.length || chineseNotice);
    const metadataGroupKey = group?.id || item.id;
    const metadataMatcherOpen = !audio && item.contentState === 'ready' && this.metadataMatchGroup === metadataGroupKey;
    const showDetailPoster = this.detailOpen && !this.inspection && !playing && !!item.catalog?.poster;
    const secondaryPlay = playing || (this.inspection && item.storageState === 'staged');
    const storageDetailsBlock = <div className="media-storage-details">
      <div className="media-storage-overview">
        {storageStatus && <p className="media-storage-state" data-state={item.storageState} role="status">{storageStatus}</p>}
        {showDetailBadge && <span className="media-status-badge" data-tone={detailBadge.tone}>{detailBadge.label}</span>}
        {locationLabel && <span className="muted">{locationLabel}</span>}
      </div>
      {(folder ? groupBlocked && !groupPending : item.importBlocked) && <p className="inline-alert warning">
        {t('Another import or deletion is using this folder. Wait for it to finish, then retry the import.')}
      </p>}
      {folder && groupUnready && <p className="inline-alert warning">{t('Some files are unavailable. Remove unavailable entries or wait for their files before importing this folder.')}</p>}
      {item.contentState === 'missing' && !(folder && groupUnready) && <p className="inline-alert warning">{t('File unavailable')}</p>}
      {item.storageError && <p className="torrent-error" role="alert">{item.storageError}</p>}
      <details className="media-file-details" key={`storage:${item.id}`}>
        <summary>{t('File & storage details')}</summary>
        <dl>
          <dt>{t('File')}</dt><dd>{item.groupMemberName || item.fileName}</dd>
          {folder && <><dt>{t('Folder')}</dt><dd>{group?.name}</dd></>}
          <dt>{t('Type')}</dt><dd>{audio ? t('Audio') : t('Video')}</dd>
          {!!(item.size && item.size > 0) && <><dt>{t('Size')}</dt><dd>{bytes(item.size)}</dd></>}
          {item.contentState === 'ready' && item.storageState === 'stored' && <>
            <dt>{t('Playlist (.m3u)')}</dt>
            <dd><a href={`/api/media-library/${encodeURIComponent(item.id)}/playlist.m3u?scope=${multiMember ? 'series' : 'item'}`}>{multiMember ? t('Playlist (.m3u)') : t('External player (.m3u)')}</a></dd>
          </>}
        </dl>
        <p id="media-storage-description" className="muted">
        {item.importBlocked ? t('Another import or deletion is using this folder. Wait for it to finish, then retry the import.') :
          item.storageState === 'stored' ? t('Stored media is managed here. New imports start in Downloads.') :
          importing ? t('Import requested. Files remain available while they are moved to the library.') :
          t('Only a confirmed import moves and renames media. Other files stay in downloads.')}
        </p>
        {canImport && <p id="media-storage-move-help" className="muted">{t('After the move succeeds, associated seeding stops and completed torrent records are removed. Only empty download folders are pruned.')}</p>}
      </details>
    </div>;
    renderInto(this.content, <Fragment key={group?.id || item.id}>
      <button type="button" className="icon-button secondary media-detail-back" data-media-action="back"
        aria-label={this.inspection ? t('Back to files') : t('Back to media library')}
        title={this.inspection ? t('Back to files') : t('Back to media library')}>{actionIcon('back')}</button>
      <MediaDetailHero showPoster={showDetailPoster} poster={item.catalog?.poster}>
        <div className="media-detail-overview">
          <header className="media-detail-header">
            <div>
              <p className="eyebrow sr-only">{audio ? t('Audio') : item.libraryCategory === 'series' || item.catalog?.kind === 'series' ? t('TV SERIES') : item.libraryCategory === 'movie' || item.catalog?.kind === 'movie' ? t('MOVIE') : t('VIDEO')}</p>
              <h2>{selectedTitle}</h2>
              <p className="media-detail-facts">{facts(item)}</p>
            </div>
            <div className="media-command-bar">
              <div className="media-detail-actions">
                <button type="button" className={secondaryPlay ? 'secondary' : 'primary'} data-media-action="play"
                  aria-label={playing ? audio ? t('Close player') : t('Back to previews') : t('Play')} aria-expanded={playing} aria-controls="media-player-slot"
                  disabled={unavailable || item.contentState !== 'ready'}>{actionIcon(playing ? (audio ? 'close' : 'browse') : 'play')}{playing ? audio ? t('Close player') : t('Previews') : t('Play')}</button>
                {!this.inspection && !audio && multiMember && group && (() => {
                  const nextEpisode = mediaNextUnwatched(group.members, this.watchHistory);
                  if (!nextEpisode || nextEpisode.id === item.id) return null;
                  const epLabel = mediaEpisodeShortLabel(nextEpisode);
                  return <button type="button" className="secondary" data-media-action="play-next-unwatched" data-media-target={nextEpisode.id}
                    disabled={unavailable} title={t`Continue ${epLabel}`}>{actionIcon('play')}{t`Next: ${epLabel}`}</button>;
                })()}
                {!this.inspection && item.storageState === 'stored' && (() => {
                  const wh = this.watchHistory.find(e => e.itemId === item.id);
                  const isFav = !!wh?.favorite;
                  const isWatched = !!wh?.completed;
                  return <>
                    <button type="button" className={`icon-button secondary${isFav ? ' active' : ''}`} data-media-action="toggle-favorite"
                      aria-pressed={isFav} aria-label={isFav ? t('Remove from favorites') : t('Add to favorites')} title={isFav ? t('Remove from favorites') : t('Add to favorites')}
                      disabled={unavailable}>{actionIcon('star')}</button>
                    <button type="button" className={`icon-button secondary${isWatched ? ' active' : ''}`} data-media-action="toggle-watched"
                      aria-pressed={isWatched} aria-label={isWatched ? t('Mark unwatched') : t('Mark watched')} title={isWatched ? t('Mark unwatched') : t('Mark watched')}
                      disabled={unavailable}>{actionIcon('check')}</button>
                  </>;
                })()}
              </div>
              <div className="file-actions">
                <button id="media-actions-toggle" type="button" className="file-actions-toggle"
                  aria-label={t('Media actions')} aria-haspopup="menu" aria-expanded="false" popoverTarget="media-actions-menu" disabled={this.working}>⋯</button>
                <div id="media-actions-menu" className="file-action-list" popover="auto" role="menu" aria-label={t('Media actions')}>
                  {!this.inspection && item.storageState !== 'staged' && this.watchHistory.some(e =>
                    !e.completed && !e.dismissedContinue && e.position >= 5 &&
                    (e.itemId === item.id || (group?.members.some(m => m.id === e.itemId) ?? false))) && (
                    <button type="button" role="menuitem" data-media-action="dismiss-continue">{t('Remove from Continue watching')}</button>
                  )}
                  <button type="button" className="danger" role="menuitem" data-media-action="request-delete"
                    disabled={fileDeleteBlocked}>{folder ? t('Delete selected file') : t('Delete files')}</button>
                  {folder && <button type="button" className="danger" role="menuitem" data-media-action="request-delete-group"
                    disabled={folderDeleteBlocked}>{t('Delete entire folder')}</button>}
                </div>
              </div>
            </div>
          </header>
          {multiMember && group?.multiVersion && <div className="media-version-pills" role="group" aria-label={t('Versions')}>
            <span className="muted">{t('Version')}:</span>
            {group.members.map(ver => <button key={ver.id} type="button" className={`small${ver.id === item.id ? ' primary' : ' secondary'}`}
              data-media-action="select-member" data-media-target={ver.id} aria-pressed={ver.id === item.id} disabled={this.working}>
              {ver.organization?.resolution || ver.fileName} · {bytes(ver.size)}
            </button>)}
          </div>}
          {!this.inspection && item.storageState === 'stored' && <MediaShareCastTools itemId={item.id} />}
          {multiMember && !group?.multiVersion && <p className="media-selected-file"><span>{t('Selected file')}</span>
            <strong title={item.groupMemberName || item.fileName}>{item.groupMemberName || item.fileName}</strong></p>}
          {(groupDeleteArmed || this.armedDelete === item.id) && <section className="media-delete-confirmation" aria-label={t('Confirm deletion')}>
            <p className="inline-alert warning">
              <strong>{groupDeleteArmed ? group?.name : item.groupMemberName || item.fileName}</strong>{' '}
              {groupDeleteArmed ? t('Permanently delete this entire folder, including all media, subtitles, images and documents? Linked download tasks will also be removed. This cannot be undone.') :
                folder ? t('Permanently delete this file? Other media in this folder will stay. Linked download tasks will also be removed. This cannot be undone.') :
                  t('Permanently delete this media and its associated files? Linked download tasks will also be removed. This cannot be undone.')}
            </p>
            <div className="media-confirm-actions">
              <button type="button" className="danger" data-media-action={groupDeleteArmed ? 'delete-group' : 'delete'}
                disabled={groupDeleteArmed ? folderDeleteBlocked : fileDeleteBlocked}>
                {groupDeleteArmed ? t('Delete folder permanently') : t('Delete permanently')}
              </button>
              <button type="button" data-media-action={groupDeleteArmed ? 'cancel-group-delete' : 'cancel-delete'} disabled={this.working}>{t('Cancel')}</button>
            </div>
          </section>}
          {this.inspection && storageDetailsBlock}
          {this.inspection && item.storageState === 'staged' && item.contentState === 'ready' && !item.importBlocked && !importing &&
            <MediaImportEditor key={`import:${item.id}`} item={item} audio={audio} folderScope={this.inspectionFolder} disabled={cannotMutate}
              onImport={plan => this.importFiles(item, plan)} />}
          {this.inspection && item.storageState === 'stored' && <p className="inline-alert success">
            {t('Import complete. This media is now in your library.')} {' '}
            <button type="button" className="text-button" data-media-action="open-stored">{t('Open media library')}</button>
          </p>}
          {folder && group && <MediaMembers group={group} selected={item.id} disabled={this.working} watchHistory={this.watchHistory} />}
          {metadataMatcherOpen &&
            <MediaMetadataMatcher key={`matcher:${metadataGroupKey}`} item={item} multiMember={multiMember} disabled={cannotMutate || importing}
              onApply={candidate => this.applyMetadata(item, group, candidate)}
              onAutoMatch={() => this.applyMetadata(item, group)}
              onClose={() => { this.metadataMatchGroup = ''; this.renderDetail(); }} />}
          {!audio && item.contentState === 'ready' && !hasCatalogDetails && !metadataMatcherOpen &&
            <div className="media-metadata-empty">
              <span className="muted">{t('No movie or TV details matched yet.')}</span>
              <button type="button" className="row-action-icon" data-media-action="open-metadata-match" disabled={cannotMutate || importing}
                aria-label={t('Match metadata')} title={t('Match metadata')}>
                {actionIcon('search')}
              </button>
            </div>}
          {hasCatalogDetails &&
            <MediaDescription key={`description:${item.id}:${this.inspection ? 'inspect' : 'stored'}:${multiMember ? 'multi' : 'single'}`}
              defaultOpen={!this.inspection && !multiMember}>
              {genres && <p className="media-detail-genres">{genres}</p>}
              {item.catalog?.kind === 'series' && item.catalog.localizedSummary && <h3>{t('Series introduction')}</h3>}
              {item.catalog?.localizedEpisodeSummary && <h3>{t('Episode introduction')}</h3>}
              {item.catalog?.summary && <p className="media-detail-summary">{item.catalog.summary}</p>}
              {!!item.catalog?.stars?.length && <p className="media-detail-credits"><strong>{t('Starring ')}</strong>
                {item.catalog.stars.map((person, idx) => <Fragment key={person}>{idx > 0 ? ', ' : ''}<button type="button" className="text-button media-credit-link" data-media-action="filter-person" data-person={person}>{person}</button></Fragment>)}
              </p>}
              {!!item.catalog?.director?.length && <p className="media-detail-credits">
                <strong>{item.catalog.kind === 'series' ? t('Creator ') : t('Director ')}</strong>
                {item.catalog.director.map((person, idx) => <Fragment key={person}>{idx > 0 ? ', ' : ''}<button type="button" className="text-button media-credit-link" data-media-action="filter-person" data-person={person}>{person}</button></Fragment>)}
              </p>}
              {chineseNotice}
              {!audio && item.contentState === 'ready' && !metadataMatcherOpen && <p className="media-metadata-actions">
                <button type="button" className="row-action-icon" data-media-action="open-metadata-match" disabled={cannotMutate || importing}
                  aria-label={t('Change or refresh metadata')} title={t('Change or refresh metadata')}>
                  {actionIcon('retry')}
                </button>
              </p>}
            </MediaDescription>}
          {!this.inspection && storageDetailsBlock}
        </div>
      </MediaDetailHero>
    </Fragment>);
    renderInto(this.previewContent, audio ? null : <Fragment key={item.id}>
      <div className="preview-heading">
        <h3>{t('Video snapshots')}</h3>
        <span data-preview-status="" data-signature={previews ? JSON.stringify([previews.status, previews.error, previews.images.length]) : undefined}>
          {this.previewStatus(item, previews)}
        </span>
      </div>
      <PreviewGallery frames={previews?.frames || []} title={selectedTitle} itemId={item.id} disabled={unavailable} />
    </Fragment>);
    this.actionMenus.position();
  }

  private previewStatus(item: LibraryItem, previews?: PreviewResponse): ReactNode {
    const error = this.previewErrors.get(item.id);
    if (error) return <span className="preview-error" role="alert">
      <span className="media-status-badge" data-tone="danger">{t('No preview')}</span>{' '}
      <span>{error}</span>{' '}
      <button type="button" className="text-button" data-media-action="reload-previews" disabled={this.working}>{t('Retry')}</button>
    </span>;
    if (!previews) {
      return <span className="media-status-badge" data-tone={item.contentState === 'ready' ? 'active' : 'warning'}>
        {item.contentState === 'ready' ? t('Loading…') : t('Queued')}
      </span>;
    }
    const tone: MediaStatusTone = previews.status === 'ready' ? 'ready' :
      previews.status === 'error' ? 'danger' :
      previews.status === 'running' ? 'active' : 'warning';
    const label = previews.status === 'ready' ? t('12 of 12 ready') :
      previews.status === 'error' ? t('No preview') : t`${previews.images.length} of 12 ready`;
    return <>
      <span className="media-status-badge" data-tone={tone}>{label}</span>
      {previews.status === 'error' && <>{' '}<button type="button" className="text-button" data-media-action="retry"
        disabled={item.deleteState !== 'active' || this.working || !!this.loadError || this.mutationNeedsRefresh}>{t('Retry')}</button></>}
    </>;
  }

  async loadPreviews(force = false): Promise<void> {
    const item = this.selectedItem();
    if (!item || mediaIsAudio(item) || item.contentState !== 'ready') {
      this.previewController?.abort();
      return;
    }
    if (!force && this.previewLoading === item.id && !this.previewController?.signal.aborted) return;
    this.previewController?.abort();
    const controller = new AbortController();
    this.previewController = controller;
    this.previewLoading = item.id;
    try {
      const response = await request(`/api/media-library/${encodeURIComponent(item.id)}/previews`, {
        cache: 'no-store', signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
      });
      const data: unknown = await response.json();
      const current = this.selectedItem();
      if (controller.signal.aborted || !current || item.id !== current.id || mediaIsAudio(current)) return;
      if (!validPreviews(data)) throw new Error(t('Invalid media library response.'));
      const recovered = this.previewErrors.delete(item.id), previous = this.previews.get(item.id);
      const signature = JSON.stringify(data);
      if (!recovered && previous?.signature === signature) return;
      const frames = new Map((previous?.frames || []).map(image => [image.index, image]));
      for (const image of data.images) if (!frames.has(image.index)) frames.set(image.index, image);
      this.previews.set(item.id, { ...data, frames: [...frames.values()], signature });
      this.renderDetail();
    } catch (error) {
      if (!controller.signal.aborted && item.id === this.selected) {
        this.previewErrors.set(item.id, errorMessage(error));
        this.renderDetail();
      }
    } finally {
      if (this.previewController === controller) this.previewLoading = '';
    }
  }

  private exitDetail(focusCard = false): void {
    const id = this.selected;
    const group = mediaGroups(this.items).find(candidate => candidate.members.some(member => member.id === id));
    this.actionMenus.close();
    this.closePlayer();
    this.closePreview();
    this.selected = '';
    this.catalogSelection = '';
    this.detailOpen = false;
    this.armedDelete = '';
    this.armedGroupDelete = '';
    this.metadataMatchGroup = '';
    this.showStatus('');
    this.render();
    this.list.scrollTo({ top: this.galleryScroll.top, left: this.galleryScroll.left, behavior: 'instant' });
    if (this.galleryScroll.windowY > 0) window.scrollTo({ top: this.galleryScroll.windowY, behavior: 'instant' });
    if (focusCard) {
      const card = this.list.querySelector<HTMLButtonElement>(`[data-key="${CSS.escape(group?.id || id)}"]`) ||
        this.list.querySelector<HTMLButtonElement>('.media-list-card');
      card?.focus({ preventScroll: true });
    }
  }

  async action(event: MouseEvent): Promise<void> {
    const control = event.target instanceof Element ? event.target.closest<HTMLButtonElement>('[data-media-action]') : null;
    if (!control || control.disabled || this.working) return;
    const action = control.dataset.mediaAction;
    if (action === 'back') {
      if (this.inspection) this.leaveInspection();
      else this.exitDetail(true);
      return;
    }
    if (action === 'files') {
      document.querySelector<HTMLElement>('[data-view="library"]')?.click();
      return;
    }
    if (action === 'open-stored') {
      const id = this.selected;
      this.selectItem(id);
      document.querySelector<HTMLElement>('[data-view="media"]')?.click();
      return;
    }
    if (action === 'clear-search') {
      this.clearSearch();
      return;
    }
    if (action === 'reload-previews') {
      control.disabled = true;
      try { await this.loadPreviews(true); }
      finally { if (control.isConnected) control.disabled = false; }
      return;
    }
    if (action === 'browse') {
      document.querySelector<HTMLElement>('[data-view="movies"]')?.click();
      return;
    }
    if (action === 'play-next-unwatched') {
      const target = this.items.find(member => member.id === control.dataset.mediaTarget && member.contentState === 'ready' && member.deleteState === 'active');
      if (target) {
        this.selected = target.id;
        this.armedDelete = '';
        this.armedGroupDelete = '';
        this.closePreview();
        this.previewController?.abort();
        this.render();
        void this.playMember(target, true, control);
        void this.loadPreviews();
      }
      return;
    }
    if (action === 'select-member') {
      const target = this.items.find(member => member.id === control.dataset.mediaTarget);
      if (!target) return;
      this.actionMenus.close();
      const wasPlaying = !!this.player.itemId;
      const resumeAutoplay = wasPlaying && (!this.player.media?.paused() || !!this.player.autoplayRequested);
      if (target.id !== this.selected) {
        if (!wasPlaying || target.contentState !== 'ready' || target.deleteState !== 'active') this.closePlayer();
        this.closePreview();
        this.previewController?.abort();
      }
      this.selected = target.id;
      this.armedGroupDelete = '';
      this.armedDelete = '';
      if (wasPlaying && target.id !== this.player.itemId && target.contentState === 'ready' && target.deleteState === 'active') {
        void this.playMember(target, resumeAutoplay, control);
      } else {
        this.render();
      }
      void this.loadPreviews();
      this.detail.querySelector<HTMLButtonElement>(`[data-media-action="select-member"][data-media-target="${CSS.escape(target.id)}"]`)?.focus({ preventScroll: true });
      return;
    }
    const item = this.selectedItem();
    if (!item) return;
    const group = mediaGroups(this.items).find(group => group.members.some(member => member.id === item.id));
    if (action === 'play') {
      if (this.player.itemId === item.id) this.player.close();
      else {
        this.closePreview();
        await this.playMember(item, true, control);
      }
      return;
    }
    if (action === 'filter-person') {
      const person = (control.dataset.person || '').trim();
      if (!person) return;
      this.closePlayer();
      this.closePreview();
      this.filter = 'all';
      this.continueOnly = false;
      this.genreFilter = '';
      this.yearFilter = '';
      this.searchInput.value = person;
      this.query = person.toLowerCase();
      this.detailOpen = false;
      this.localFiltersChanged();
      return;
    }
    if (action === 'dismiss-continue') {
      this.actionMenus.close();
      const memberIds = new Set((group?.members || [item]).map(m => m.id));
      const targets = this.watchHistory.filter(e => !e.completed && !e.dismissedContinue && e.position >= 5 && e.itemId && memberIds.has(e.itemId));
      for (const entry of targets) {
        entry.dismissedContinue = true;
        void request('/api/watch-history', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ key: entry.key, itemId: entry.itemId, title: entry.title, dismissedContinue: true }),
          signal: AbortSignal.timeout(8000),
        }).catch(() => {});
      }
      this.render();
      this.notice(t('Removed from Continue watching.'));
      return;
    }
    if (action === 'toggle-favorite' || action === 'toggle-watched') {
      const key = `item:${item.id}`;
      const existing = this.watchHistory.find(e => e.itemId === item.id || e.key === key);
      const nextFav = action === 'toggle-favorite' ? !existing?.favorite : !!existing?.favorite;
      const nextWatched = action === 'toggle-watched' ? !existing?.completed : !!existing?.completed;
      const payload: Record<string, unknown> = {
        key,
        itemId: item.id,
        title: title(item),
      };
      if (action === 'toggle-favorite') payload.favorite = nextFav;
      if (action === 'toggle-watched') {
        payload.completed = nextWatched;
        if (nextWatched) payload.dismissedContinue = true;
      }
      try {
        const resp = await request('/api/watch-history', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
          signal: AbortSignal.timeout(8000),
        });
        const updated = await resp.json() as WatchHistoryItem;
        const idx = this.watchHistory.findIndex(e => e.key === updated.key || e.itemId === item.id);
        if (idx >= 0) this.watchHistory[idx] = updated;
        else this.watchHistory.unshift(updated);
        this.render();
        this.notice(action === 'toggle-favorite'
          ? (nextFav ? t('Added to favorites.') : t('Removed from favorites.'))
          : (nextWatched ? t('Marked as watched.') : t('Marked as unwatched.')));
      } catch (err) {
        this.report(err);
      }
      return;
    }
    if (action === 'open-metadata-match') {
      this.metadataMatchGroup = group?.id || item.id;
      this.renderDetail();
      this.detail.querySelector<HTMLInputElement>('.media-metadata-query input')?.focus({ preventScroll: true });
      return;
    }
    if (action === 'cancel-delete' || action === 'cancel-group-delete') {
      this.armedGroupDelete = '';
      this.armedDelete = '';
      this.renderDetail();
      const target = this.detail.querySelector<HTMLButtonElement>('#media-actions-toggle');
      (target && !target.disabled ? target : this.list.querySelector<HTMLButtonElement>('.media-list-card.active'))?.focus({ preventScroll: true });
      return;
    }
    if (this.loadError || this.mutationNeedsRefresh || this.importRequestPending(item) || item.deleteState !== 'active') return;
    if (action === 'request-delete-group' || action === 'delete-group') {
      if (!group?.folder || group.members.some(member => mediaImportPending(member) || member.importBlocked || member.deleteState !== 'active')) return;
    }
    if ((action === 'request-delete' || action === 'delete') && mediaImportPending(item)) return;
    if ((action === 'request-delete' || action === 'delete') && group?.members.some(mediaImportPending)) return;
    if (action === 'request-delete' || action === 'request-delete-group') {
      this.armedDelete = action === 'request-delete' ? item.id : '';
      this.armedGroupDelete = action === 'request-delete-group' ? group?.id || '' : '';
      this.renderDetail();
      this.detail.querySelector<HTMLButtonElement>(`[data-media-action="${action === 'request-delete' ? 'cancel-delete' : 'cancel-group-delete'}"]`)?.focus({ preventScroll: true });
      return;
    }
    if (action === 'delete' && this.armedDelete !== item.id || action === 'delete-group' && this.armedGroupDelete !== group?.id) return;
    if (!['retry', 'delete', 'delete-group'].includes(action || '')) return;
    const restoreFocus = document.activeElement === control;
    this.working = true;
    this.mutationNeedsRefresh = true;
    if (this.transientRetryTimer) {
      window.clearTimeout(this.transientRetryTimer);
      this.transientRetryTimer = 0;
    }
    this.loadController?.abort();
    this.previewController?.abort();
    const filters = [...document.querySelectorAll<HTMLButtonElement>('[data-media-filter]')];
    const disabled = filters.map(control => control.disabled);
    filters.forEach(control => { control.disabled = true; });
    this.render();
    const signal = AbortSignal.timeout(60000);
    try {
      if (action === 'retry') {
        await request(`/api/media-library/${encodeURIComponent(item.id)}/previews`, { method: 'POST', signal });
        this.notice(t('Preview generation restarted.'));
      } else if (action === 'delete' || action === 'delete-group') {
        await this.player.closeForDelete(`item:${item.id}`);
        const scope = action === 'delete-group' ? '?scope=group' : item.groupId ? '?scope=file' : '';
        const response = await request(`/api/media-library/${encodeURIComponent(item.id)}/delete${scope}`, { method: 'DELETE', signal });
        this.armedDelete = '';
        this.armedGroupDelete = '';
        this.notice(response.status === 202 ? t('Removed from your library. Disk cleanup will continue in the background.') :
          t('Media and associated download files deleted.'));
        await this.confirmEmptyParent(response);
      }
    } catch (error) {
      this.report(signal.aborted && error === signal.reason ? new Error(t('The request timed out. Refreshing the library to check its result.')) : error);
    } finally {
      await this.load(false, true);
      this.working = false;
      filters.forEach((control, index) => { if (control.isConnected) control.disabled = disabled[index]; });
      this.render();
      if (restoreFocus && !requiredElement('media-view').hidden &&
        (document.activeElement === document.body || document.activeElement === control)) {
        const target = control.isConnected && !control.disabled ? control :
          this.detail.querySelector<HTMLButtonElement>('#media-actions-toggle:not(:disabled)') ??
          document.querySelector<HTMLButtonElement>(`[data-media-filter="${this.filter}"]:not(:disabled)`);
        target?.focus({ preventScroll: true });
      }
    }
  }

  private async applyMetadata(item: LibraryItem, group: { id: string; members: LibraryItem[] } | undefined, candidate?: MetadataCandidate): Promise<void> {
    const scope: 'group' | 'item' = group && group.members.length > 1 ? 'group' : 'item';
    const body = candidate
      ? { id: candidate.id, kind: candidate.kind, scope }
      : { refresh: true, scope };
    const response = await request(`/api/media-library/${encodeURIComponent(item.id)}/metadata`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(45000),
    });
    await response.json();
    this.metadataMatchGroup = '';
    await this.load(false, true);
    const refreshed = this.items.filter(member => scope === 'group' && group ? group.members.some(other => other.id === member.id) : member.id === item.id);
    const catalogs = refreshed.flatMap(member => member.catalog ? [member.catalog] : []);
    if (catalogs.length) {
      loadChineseMetadata(catalogs, this.metadataUpdated, true, true);
      for (const catalog of catalogs) loadChineseEpisode(catalog, this.metadataUpdated, true);
    }
    this.notice(t('Movie & TV metadata updated.'));
  }
}

