import { useEffect, useRef, useState, type FormEvent } from 'react';
import { t } from './i18n';
import { errorMessage, request } from './utils';
import type { MediaImportPlan, MediaItem, MediaOrganization, Release } from './types';

type TextNamingField = 'title' | 'episodeTitle' | 'resolution' | 'source' | 'codec' | 'audio' | 'artist' | 'album';
type NumberNamingField = 'year' | 'season' | 'episode' | 'track' | 'disc';
export function validNaming(value: unknown): value is MediaOrganization {
  if (typeof value !== 'object' || value === null) return false;
  const naming = value as Record<string, unknown>;
  return typeof naming.category === 'string' && ['movie', 'series', 'music'].includes(naming.category) && typeof naming.title === 'string' &&
    ['year', 'season', 'episode', 'track', 'disc'].every(key => naming[key] == null ||
      typeof naming[key] === 'number' && Number.isSafeInteger(naming[key])) &&
    ['episodeTitle', 'resolution', 'source', 'codec', 'audio', 'artist', 'album'].every(key => naming[key] == null || typeof naming[key] === 'string');
}

export function validPlan(value: unknown): value is MediaImportPlan {
  if (typeof value !== 'object' || value === null) return false;
  const plan = value as Record<string, unknown>;
  return validNaming(plan.naming) && typeof plan.scope === 'string' && ['file', 'parent', 'folder'].includes(plan.scope) &&
    typeof plan.destination === 'string' && typeof plan.token === 'string' && /^[a-f0-9]{64}$/.test(plan.token) &&
    Array.isArray(plan.files) && plan.files.length > 0 &&
    (plan.subtitles == null || Array.isArray(plan.subtitles)) &&
    (plan.skipped == null || Array.isArray(plan.skipped) && plan.skipped.every(file =>
      typeof file === 'object' && file !== null && typeof file.source === 'string' && typeof file.reason === 'string')) &&
    [...plan.files, ...(Array.isArray(plan.subtitles) ? plan.subtitles : [])].every(file =>
      typeof file === 'object' && file !== null && ['id', 'source', 'target', 'category'].every(key => typeof file[key] === 'string'));
}

export function MediaImportEditor({ item, audio, folderScope, disabled, onImport }: {
  item: Omit<MediaItem, 'catalog'> & { catalog?: Partial<Release> }; audio: boolean; folderScope: boolean; disabled: boolean;
  onImport: (plan: MediaImportPlan) => Promise<void>;
}) {
  const [naming, setNaming] = useState<MediaOrganization>(item.organization || {
    category: audio ? 'music' : item.catalog?.kind === 'series' ? 'series' : 'movie',
    title: item.catalog?.name || item.fileName.replace(/\.[^.]+$/, ''),
    year: item.catalog?.year || 0, season: item.catalog?.season || 0, episode: item.catalog?.episode || 0,
  });
  const [scope, setScope] = useState<MediaImportPlan['scope']>(folderScope ? 'folder' : 'file');
  const [plan, setPlan] = useState<MediaImportPlan>();
  const [error, setError] = useState('');
  const [loadingTags, setLoadingTags] = useState(audio);
  const [previewing, setPreviewing] = useState(false);
  const [importing, setImporting] = useState(false);
  const [dirty, setDirty] = useState(false);
  const controller = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => controller.current?.abort(), []);
  useEffect(() => {
    const beforeLanguageChange = (event: Event) => {
      if (event.defaultPrevented || (!importing && !previewing && !loadingTags && !dirty && !plan)) return;
      event.preventDefault();
      document.dispatchEvent(new CustomEvent('player-notice', { detail: t('Finish or leave media inspection before changing language.') }));
    };
    document.addEventListener('before-language-change', beforeLanguageChange);
    return () => document.removeEventListener('before-language-change', beforeLanguageChange);
  }, [importing, previewing, loadingTags, dirty, plan]);
  useEffect(() => {
    if (!audio) return;
    const tagController = new AbortController();
    setLoadingTags(true);
    request(`/api/media-library/${encodeURIComponent(item.id)}/import?suggest=1`, {
      signal: AbortSignal.any([tagController.signal, AbortSignal.timeout(35000)]),
    }).then(response => response.json()).then((value: unknown) => {
      if (!validNaming(value)) throw new Error(t('Invalid import plan.'));
      if (!tagController.signal.aborted) setNaming(value);
    }).catch(error => {
      if (!tagController.signal.aborted) setError(t('Music tags could not be read. Check the names before importing.') + ' ' + errorMessage(error));
    }).finally(() => { if (!tagController.signal.aborted) setLoadingTags(false); });
    return () => tagController.abort();
  }, [item.id, audio]);

  function change<K extends keyof MediaOrganization>(key: K, value: MediaOrganization[K]) {
    controller.current?.abort();
    setPreviewing(false);
    setDirty(true);
    setNaming(previous => ({ ...previous, [key]: value }));
    setPlan(undefined);
    setError('');
  }
  async function preview(event: FormEvent) {
    event.preventDefault();
    if (previewing || importing || loadingTags || disabled) return;
    controller.current?.abort();
    const current = new AbortController();
    controller.current = current;
    setPreviewing(true);
    setError('');
    setPlan(undefined);
    try {
      const query = new URLSearchParams({ scope });
      for (const [key, value] of Object.entries(naming)) if (value != null && value !== '') query.set(key, String(value));
      const response = await request(`/api/media-library/${encodeURIComponent(item.id)}/import?${query}`, {
        signal: AbortSignal.any([current.signal, AbortSignal.timeout(35000)]),
      });
      const value: unknown = await response.json();
      if (!validPlan(value)) throw new Error(t('Invalid import plan.'));
      if (!current.signal.aborted) setPlan(value);
    } catch (error) {
      if (!current.signal.aborted) setError(errorMessage(error));
    } finally {
      if (!current.signal.aborted && controller.current === current) setPreviewing(false);
    }
  }
  async function importFiles() {
    if (!plan || importing || loadingTags || previewing || disabled) return;
    controller.current?.abort();
    const current = new AbortController();
    controller.current = current;
    setImporting(true);
    setError('');
    try {
      await onImport(plan);
    } catch (error) {
      if (!current.signal.aborted) { setError(errorMessage(error)); setPlan(undefined); }
    } finally { if (!current.signal.aborted) setImporting(false); }
  }
  const textField = (label: string, key: TextNamingField, required = false, wide = false) => <label className={wide ? 'media-import-field-wide' : undefined}>
    {label}<input value={String(naming[key] || '')} maxLength={100} required={required}
      onChange={event => change(key, event.target.value)} />
  </label>;
  const numberField = (label: string, key: NumberNamingField, min: number, max: number, required = false) => <label>
    {label}<input type="number" value={key === 'season' ? naming[key] ?? 0 : naming[key] || ''} min={min} max={max} step={1} required={required}
      onChange={event => change(key, event.target.value === '' ? 0 : Number(event.target.value))} />
  </label>;
  const techSummary = [naming.resolution, naming.source, naming.codec, naming.audio].filter(Boolean).join(' · ');
  const locked = importing || loadingTags || disabled;
  return <section className="media-import-editor" aria-labelledby="media-import-title">
    <div className="media-import-header">
      <h3 id="media-import-title">{t('Organize & import')}</h3>
      <p className="muted">{audio ? t('Music is organized by artist and album, with track numbers when available.') :
        t('Video filenames use dots, include the movie year or SxxExx, and omit the release group.')}</p>
    </div>
    <form onSubmit={event => { void preview(event); }}>
      <fieldset disabled={locked || previewing}>
        <legend className="sr-only">{t('Import naming')}</legend>
        <div className="media-import-fields">
          <label>{t('Category')}<select value={naming.category} disabled={audio} onChange={event => {
            const value = event.target.value;
            if (value === 'movie' || value === 'series' || value === 'music') change('category', value);
          }}>
            {audio ? <option value="music">{t('Music')}</option> : <>
              <option value="movie">{t('Movies')}</option><option value="series">{t('TV Series')}</option>
            </>}
          </select></label>
          {textField(t('Title'), 'title', true, true)}
          {naming.category !== 'music' && numberField(t('Release year'), 'year', 1888, 2200, naming.category === 'movie')}
          {naming.category === 'series' && <>
            {numberField(t('Season'), 'season', 0, 99, true)}
            {numberField(t('Episode'), 'episode', 1, 999, true)}
            {textField(t('Episode title'), 'episodeTitle', false, true)}
          </>}
          {naming.category === 'music' && <>
            {textField(t('Artist'), 'artist', true)}{textField(t('Album'), 'album', true, true)}
            {numberField(t('Track number'), 'track', 1, 999)}{numberField(t('Disc number'), 'disc', 1, 99)}
          </>}
          <label className="media-import-field-wide">{t('Files to import')}<select value={scope} onChange={event => {
            const value = event.target.value;
            if (value === 'file' || value === 'parent' || value === 'folder') {
              controller.current?.abort();
              setPreviewing(false);
              setDirty(true);
              setScope(value);
              setPlan(undefined);
              setError('');
            }
          }}>
            <option value="file">{t('Selected file and matching subtitles')}</option>
            <option value="parent">{t('Eligible media in the containing folder')}</option>
            {folderScope && <option value="folder">{t('Eligible media in the whole download folder')}</option>}
          </select></label>
        </div>
        {naming.category !== 'music' && <details className="media-import-tags">
          <summary><span>{t('Technical tags')}</span><span className="muted">{techSummary || t('None detected')}</span></summary>
          <div className="media-import-fields">
            {textField(t('Resolution'), 'resolution')}{textField(t('Source'), 'source')}{textField(t('Codec'), 'codec')}
            {textField(t('Audio format'), 'audio')}
          </div>
        </details>}
        <div className="media-import-form-actions">
          <button type="submit" className={plan ? 'secondary' : 'primary'}>{previewing || loadingTags ? t('Loading…') : t('Preview destination names')}</button>
        </div>
      </fieldset>
    </form>
    {error && <p className="inline-alert error" role="alert">{error}</p>}
    {plan && <div className="media-import-plan">
      <p><strong>{t('Destination')}</strong> <span>{plan.destination}</span></p>
      {!!plan.subtitles?.length && <p className="muted">{t('Matching subtitles are included. Shared copies stay in downloads while another media file still uses them.')}</p>}
      <ul>{[...plan.files, ...(plan.subtitles || [])].map(file => <li key={`${file.id}:${file.source}`}><span>{file.source}</span><span aria-hidden="true">→</span><strong>{file.target}</strong></li>)}</ul>
      {!!plan.skipped?.length && <div className="media-import-skipped">
        <h4>{t('Left in downloads')}</h4>
        <ul>{plan.skipped.map(file => <li key={file.source}><span>{file.source}</span><span>{t(file.reason)}</span></li>)}</ul>
      </div>}
      <button type="button" className="primary" onClick={() => { void importFiles(); }} disabled={locked || previewing}>{importing ? t('Importing…') : t('Confirm import')}</button>
    </div>}
  </section>;
}
