import { useEffect, useRef, useState, type FormEvent } from 'react';
import { SegmentedControl } from './controls.js';
import { t } from './i18n.js';
import type { MediaItem, Release } from './types.js';
import { errorMessage, request } from './utils.js';

export interface MetadataCandidate {
  id: string;
  name: string;
  year?: number;
  kind: 'movie' | 'series';
  summary?: string;
  genres?: string[];
  director?: string[];
  stars?: string[];
  rating?: number;
  runtime?: number;
  poster?: string;
  source?: string;
}

export function validMetadataCandidate(value: unknown): value is MetadataCandidate {
  if (typeof value !== 'object' || value === null) return false;
  const candidate = value as Record<string, unknown>;
  return typeof candidate.id === 'string' && candidate.id.length > 0 &&
    typeof candidate.name === 'string' && candidate.name.length > 0 &&
    (candidate.kind === 'movie' || candidate.kind === 'series') &&
    (candidate.year == null || typeof candidate.year === 'number' && Number.isFinite(candidate.year)) &&
    (candidate.rating == null || typeof candidate.rating === 'number' && Number.isFinite(candidate.rating)) &&
    (candidate.runtime == null || typeof candidate.runtime === 'number' && Number.isFinite(candidate.runtime)) &&
    ['summary', 'poster', 'source'].every(key => candidate[key] == null || typeof candidate[key] === 'string') &&
    ['genres', 'director', 'stars'].every(key => candidate[key] == null ||
      Array.isArray(candidate[key]) && candidate[key].every((entry: unknown) => typeof entry === 'string'));
}

export function validMetadataSearchResponse(value: unknown): value is { candidates: MetadataCandidate[] } {
  if (typeof value !== 'object' || value === null) return false;
  const record = value as Record<string, unknown>;
  return Array.isArray(record.candidates) && record.candidates.every(validMetadataCandidate);
}

export function cleanReleaseTitleHint(raw: string): string {
  const base = raw.split('/').pop() || raw;
  const stem = base.replace(/\.[^.]+$/, '');
  const normalized = stem.replace(/^(?:(?:\[[^\]]+\]|【[^】]+】)\s*)+/, '').replace(/[._]+/g, ' ').replace(/\s+/g, ' ').trim();
  const stripped = normalized
    .replace(/\s+(?:S\d{1,2}E\d{1,3}|S\d{1,2}|(?:19|20)\d{2}(?!\s+(?:19|20)\d{2}\b)|2160p|1080p|720p|480p|4K|UHD|WEB[- ]?DL|WEBRip|BluRay|BDRip|BRRip|HDRip|DVDRip|HDTV|REMUX|HEVC|H\s?26[45]|x26[45]|AV1|10bit|HDR10\+?|HDR|DV|DoVi|Atmos|TrueHD|DDP?\d(?:\s\d)?|AAC\d?(?:\s\d)?|DTS(?:-HD)?|FLAC)\b.*$/i, '')
    .trim();
  return stripped || normalized || stem.trim();
}

function defaultSearchQuery(item: Omit<MediaItem, 'catalog'> & { catalog?: Partial<Release> }): string {
  return (item.catalog?.name || item.organization?.title || item.libraryTitle || cleanReleaseTitleHint(item.fileName)).trim();
}

function CandidateThumb({ poster }: { poster?: string }) {
  const [failed, setFailed] = useState(false);
  if (!poster || failed) return <span className="media-metadata-thumb media-metadata-thumb-empty" aria-hidden="true" />;
  return <img className="media-metadata-thumb" src={poster} alt="" loading="lazy" decoding="async" onError={() => setFailed(true)} />;
}

export function MediaMetadataMatcher({
  item,
  multiMember,
  disabled,
  onApply,
  onAutoMatch,
  onClose,
}: {
  item: Omit<MediaItem, 'catalog'> & { catalog?: Partial<Release> };
  multiMember: boolean;
  disabled: boolean;
  onApply: (candidate: MetadataCandidate) => Promise<void>;
  onAutoMatch: () => Promise<void>;
  onClose: () => void;
}) {
  const initialKind: 'movie' | 'series' = item.catalog?.kind === 'series' || item.libraryCategory === 'series' || item.organization?.category === 'series' ? 'series' : 'movie';
  const [query, setQuery] = useState(() => defaultSearchQuery(item));
  const [kind, setKind] = useState<'movie' | 'series'>(initialKind);
  const [candidates, setCandidates] = useState<MetadataCandidate[]>([]);
  const [searched, setSearched] = useState(false);
  const [searching, setSearching] = useState(false);
  const [applyingId, setApplyingId] = useState('');
  const [autoMatching, setAutoMatching] = useState(false);
  const [error, setError] = useState('');
  const controller = useRef<AbortController | undefined>(undefined);

  useEffect(() => () => controller.current?.abort(), []);
  useEffect(() => {
    const beforeLanguageChange = (event: Event) => {
      if (event.defaultPrevented || (!searching && !applyingId && !autoMatching)) return;
      event.preventDefault();
      document.dispatchEvent(new CustomEvent('player-notice', { detail: t('Wait for metadata matching to finish before changing language.') }));
    };
    document.addEventListener('before-language-change', beforeLanguageChange);
    return () => document.removeEventListener('before-language-change', beforeLanguageChange);
  }, [searching, applyingId, autoMatching]);

  async function runSearch(searchQuery: string, searchKind: 'movie' | 'series') {
    const trimmed = searchQuery.trim();
    if (!trimmed) return;
    controller.current?.abort();
    const current = new AbortController();
    controller.current = current;
    setSearching(true);
    setError('');
    try {
      const explicitYearMatch = !/^tt\d{6,10}$/i.test(trimmed) ? trimmed.match(/^(.+?)\s+\(?((?:19|20)\d{2})\)?$/) : null;
      const effectiveQuery = explicitYearMatch ? explicitYearMatch[1].trim() : trimmed;
      const params = new URLSearchParams({ q: effectiveQuery, kind: searchKind });
      const explicitYear = explicitYearMatch ? Number(explicitYearMatch[2]) : 0;
      const fallbackYear = (!/^tt\d{6,10}$/i.test(trimmed) && searchKind === initialKind && trimmed === defaultSearchQuery(item))
        ? (item.organization?.year || item.catalog?.year || 0)
        : 0;
      const year = explicitYear || fallbackYear;
      if (year && year >= 1888 && year <= 2200) params.set('year', String(year));
      const response = await request(`/api/media-library/${encodeURIComponent(item.id)}/metadata?${params}`, {
        signal: AbortSignal.any([current.signal, AbortSignal.timeout(22000)]),
      });
      const data: unknown = await response.json();
      if (!validMetadataSearchResponse(data)) throw new Error(t('Invalid metadata search response.'));
      if (!current.signal.aborted) {
        setCandidates(data.candidates);
        setSearched(true);
      }
    } catch (err) {
      if (!current.signal.aborted) setError(errorMessage(err));
    } finally {
      if (!current.signal.aborted && controller.current === current) setSearching(false);
    }
  }

  useEffect(() => {
    if (query) void runSearch(query, kind);
  }, []);

  function submit(event: FormEvent) {
    event.preventDefault();
    if (disabled || applyingId || autoMatching) return;
    void runSearch(query, kind);
  }

  async function chooseCandidate(candidate: MetadataCandidate) {
    if (disabled || applyingId || autoMatching) return;
    controller.current?.abort();
    setApplyingId(`${candidate.kind}:${candidate.id}`);
    setError('');
    try {
      await onApply(candidate);
    } catch (err) {
      setError(errorMessage(err));
      setApplyingId('');
    }
  }

  async function runAutoMatch() {
    if (disabled || applyingId || autoMatching) return;
    controller.current?.abort();
    setAutoMatching(true);
    setError('');
    try {
      await onAutoMatch();
    } catch (err) {
      setError(errorMessage(err));
      setAutoMatching(false);
    }
  }

  const busy = disabled || !!applyingId || autoMatching;
  return <section className="media-metadata-matcher" aria-labelledby="media-metadata-matcher-title">
    <div className="media-import-header">
      <h3 id="media-metadata-matcher-title">{t('Match movie & TV metadata')}</h3>
      <p className="muted">{multiMember ?
        t('Search by title or IMDb ID (tt...) to fill posters, synopses, cast, directors and episode titles across this series.') :
        t('Search by title or IMDb ID (tt...) to fill posters, synopses, cast, directors and ratings.')}</p>
    </div>
    <form onSubmit={submit}>
      <fieldset disabled={busy}>
        <legend className="sr-only">{t('Metadata search')}</legend>
        <div className="media-metadata-search-row">
          <label className="media-metadata-query">
            <span>{t('Title or IMDb ID')}</span>
            <input type="search" autoComplete="off" value={query} maxLength={160} placeholder={t('Title or tt1234567')}
              onChange={event => { setQuery(event.target.value); setError(''); }} />
          </label>
          <SegmentedControl label={t('Release type')} value={kind}
            choices={[{ value: 'movie', label: t('Movies') }, { value: 'series', label: t('TV Series') }]}
            onChange={next => {
              const nextKind = next === 'series' ? 'series' : 'movie';
              setKind(nextKind);
              if (query.trim()) void runSearch(query, nextKind);
            }} />
        </div>
        <div className="media-import-form-actions">
          <button type="submit" className="primary" disabled={busy || searching || !query.trim()}>
            {searching ? t('Searching…') : t('Search metadata')}
          </button>
          <button type="button" className="secondary" onClick={() => { void runAutoMatch(); }} disabled={busy || searching}>
            {autoMatching ? t('Matching…') : t('Auto-match metadata')}
          </button>
          <button type="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        </div>
      </fieldset>
    </form>
    {error && <p className="torrent-error" role="alert">{error}</p>}
    {!searching && searched && candidates.length === 0 && !error &&
      <p className="muted media-metadata-empty-results">{t('No matching titles found. Try the original English/Chinese title or an IMDb ID such as tt29567915.')}</p>}
    {candidates.length > 0 && <ul className="media-metadata-candidates" aria-label={t('Metadata matches')}>
      {candidates.map(candidate => {
        const key = `${candidate.kind}:${candidate.id}`;
        const currentBase = item.catalog?.id?.split(':')[0];
        const isCurrent = currentBase === candidate.id && item.catalog?.kind === candidate.kind;
        const metaParts = [
          candidate.year ? String(candidate.year) : '',
          candidate.kind === 'series' ? t('TV Series') : t('Movies'),
          candidate.rating && candidate.rating > 0 ? `★ ${candidate.rating.toFixed(1)}` : '',
          candidate.runtime && candidate.runtime > 0 ? t`${candidate.runtime} min` : '',
          candidate.source || '',
        ].filter(Boolean).join(' · ');
        const credits = [...(candidate.director || []), ...(candidate.stars || [])].slice(0, 4).join(', ');
        return <li key={key} className="media-metadata-candidate">
          <CandidateThumb poster={candidate.poster} />
          <div className="media-metadata-candidate-body">
            <strong>{candidate.name}</strong>
            <span className="muted">{metaParts}</span>
            {credits && <span className="muted">{credits}</span>}
            {candidate.summary && <p className="media-metadata-snippet">{candidate.summary}</p>}
          </div>
          <button type="button" className={isCurrent ? 'secondary' : 'primary'} disabled={busy}
            onClick={() => { void chooseCandidate(candidate); }}>
            {applyingId === key ? t('Applying…') : isCurrent ? t('Refresh match') : t('Apply match')}
          </button>
        </li>;
      })}
    </ul>}
  </section>;
}
