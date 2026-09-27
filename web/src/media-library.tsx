import { Fragment, type ReactNode } from 'react';
import { t } from './i18n.js';
import { bytes, errorMessage, request } from './utils.js';
import { renderInto, requiredElement } from './render.js';
import type { MediaItem, Release } from './types.js';
import { localizedRelease, loadChineseMetadata, loadChineseEpisode, metadataNotice } from './catalog-language.js';

const POLL_INTERVAL = 3000;
interface LibraryPlayer {
  openItem(id: string, title: string, force: boolean, anchor?: HTMLElement): Promise<void>;
  closeForDelete(key: string): Promise<void>;
}
interface PreviewImage { index: number; url: string }
interface PreviewResponse { status: string; error?: string; images: PreviewImage[] }
interface PreviewState extends PreviewResponse { frames: PreviewImage[] }
interface LibraryItem extends Omit<MediaItem, 'catalog'> { catalog?: Partial<Release> }

function title(item: LibraryItem): string {
  return localizedRelease(item.catalog)?.name || item.fileName || t('Untitled media');
}

function facts(item: LibraryItem): string {
  const values: string[] = [], catalog = item.catalog;
  if (catalog?.year) values.push(String(catalog.year));
  if (catalog?.kind === 'series' && catalog.episode && catalog.episode > 0) {
    values.push(`S${String(catalog.season || 0).padStart(2, '0')}E${String(catalog.episode).padStart(2, '0')}`);
    if (catalog.episodeName) values.push(catalog.episodeName);
  }
  if (catalog?.rating && catalog.rating > 0) values.push(`★ ${catalog.rating.toFixed(1)}`);
  if (catalog?.runtime && catalog.runtime > 0) values.push(t`${catalog.runtime} min`);
  if (item.size && item.size > 0) values.push(bytes(item.size));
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

function validItem(value: unknown): value is LibraryItem {
  return isRecord(value) &&
    (value.origin == null || typeof value.origin === 'string') &&
    ['id', 'fileName', 'contentState', 'previewState', 'decision', 'deleteState'].every(key => typeof value[key] === 'string') &&
    ['size', 'previewCount'].every(key => value[key] == null || typeof value[key] === 'number') &&
    (value.catalog == null || validCatalog(value.catalog));
}

function validPreviews(value: unknown): value is PreviewResponse {
  return isRecord(value) && typeof value.status === 'string' && (value.error == null || typeof value.error === 'string') &&
    Array.isArray(value.images) && value.images.every((image: unknown) => isRecord(image) &&
      typeof image.index === 'number' && Number.isInteger(image.index) && image.index >= 1 && image.index <= 12 && typeof image.url === 'string');
}

export class MediaLibraryView {
  items: LibraryItem[] = [];
  filter = 'pending';
  selected = '';
  armedDelete = '';
  loading = false;
  working = false;
  list = requiredElement('media-list');
  detail = requiredElement('media-detail');
  status = requiredElement('media-status');
  loadController?: AbortController;
  previewController?: AbortController;
  previews = new Map<string, PreviewState>();
  metadataUpdated = (): void => { if (!this.working) this.render(); };

  constructor(public player: LibraryPlayer, public notice: (message: string) => void, public report: (error: unknown) => void) {
    for (const button of document.querySelectorAll<HTMLButtonElement>('[data-media-filter]')) {
      button.addEventListener('click', () => {
        this.filter = button.dataset.mediaFilter || 'pending';
        this.selected = '';
        this.armedDelete = '';
        void this.load();
      });
    }
    this.list.addEventListener('click', event => {
      const target = event.target instanceof Element ? event.target.closest<HTMLElement>('[data-media-id]') : null;
      if (!target || this.working) return;
      this.selected = target.dataset.mediaId || '';
      this.armedDelete = '';
      this.render();
      void this.loadPreviews();
    });
    this.detail.addEventListener('click', event => { void this.action(event); });
    window.setInterval(() => {
      if (!document.hidden && !requiredElement('media-view').hidden) void this.load(true);
    }, POLL_INTERVAL);
  }

  async load(background = false): Promise<void> {
    if (this.working || background && this.loading) return;
    this.loadController?.abort();
    const controller = new AbortController();
    this.loadController = controller;
    this.loading = true;
    if (!background) this.status.textContent = t('Loading your library…');
    try {
      const response = await request(`/api/media-library?decision=${encodeURIComponent(this.filter)}`, {
        cache: 'no-store',
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(12000)]),
      });
      const data: unknown = await response.json();
      if (controller.signal.aborted) return;
      if (!isRecord(data) || !Array.isArray(data.items) || !data.items.every(validItem) ||
        data.warning != null && typeof data.warning !== 'string') throw new Error(t('Invalid media library response.'));
      this.items = data.items;
      if (!this.items.some(item => item.id === this.selected)) this.selected = this.items[0]?.id || '';
      for (const id of this.previews.keys()) if (!this.items.some(item => item.id === id)) this.previews.delete(id);
      this.status.textContent = this.items.length ?
        t`${this.items.length} ${this.items.length === 1 ? 'title' : 'titles'} · previews appear as they are generated` :
        this.filter === 'pending' ? t('Nothing is waiting for review.') : t('No titles in this view.');
      if (data.warning) this.status.textContent += ` ${t(data.warning)}`;
      this.status.setAttribute('role', data.warning ? 'alert' : 'status');
      this.render();
      if (this.selected) void this.loadPreviews();
    } catch (error) {
      if (!controller.signal.aborted) this.status.textContent = t`Library unavailable: ${errorMessage(error)}`;
    } finally {
      if (this.loadController === controller) this.loading = false;
    }
  }

  selectedItem(): LibraryItem | undefined {
    return this.items.find(item => item.id === this.selected);
  }

  render(): void {
    for (const button of document.querySelectorAll<HTMLButtonElement>('[data-media-filter]')) {
      const active = button.dataset.mediaFilter === this.filter;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
    }
    renderInto(this.list, this.items.map(original => {
      const item = { ...original, catalog: localizedRelease(original.catalog) };
      const description = facts(item);
      return <button type="button" className={`media-list-card${item.id === this.selected ? ' active' : ''}`}
        data-media-id={item.id} data-key={item.id} key={item.id} disabled={this.working}>
        <span className="media-list-poster">{item.catalog?.poster ?
          <img src={item.catalog.poster} alt="" loading="lazy" /> :
          <span className="media-list-placeholder" aria-hidden="true">▶</span>}</span>
        <span className="media-list-copy">
          <strong>{title(item)}</strong>
          {description && <small>{description}</small>}
          <span className={`media-state ${item.previewState}`}>{item.contentState === 'missing' ? t('File unavailable') :
            item.contentState !== 'ready' ? item.contentState === 'checking' ? t('Checking file readiness') : t('Downloading or verifying') :
            item.previewState === 'ready' ? t('12 previews ready') :
              item.previewState === 'error' ? t('Preview failed') : t`Review not ready · ${item.previewCount || 0}/12 previews`}</span>
        </span>
      </button>;
    }));
    loadChineseMetadata(this.items.map(item => item.catalog), this.metadataUpdated);
    this.renderDetail();
  }

  renderDetail(): void {
    const selected = this.selectedItem();
    const item = selected ? { ...selected, catalog: localizedRelease(selected.catalog, true) } : undefined;
    if (selected) loadChineseEpisode(selected.catalog, this.metadataUpdated);
    if (!item) {
      renderInto(this.detail, <div className="media-detail-empty">
        <span aria-hidden="true">◫</span>
        <h3>{this.filter === 'pending' ? t('You are all caught up') : t('No titles here yet')}</h3>
        <p>{this.filter === 'pending' ?
          t('Videos in Library appear here automatically with twelve preview moments.') :
          t('Titles will appear here after you review them.')}</p>
        <button type="button" className="primary" data-media-action="browse" disabled={this.working}>{t('Browse titles')}</button>
      </div>);
      return;
    }
    const unavailable = item.deleteState !== 'active' || this.working;
    const genres = (item.catalog?.genres || []).map(name => t(name)).join(' · ');
    const previews = this.previews.get(item.id);
    renderInto(this.detail, <Fragment key={item.id}>
      <header className="media-detail-header">
        <div>
          <p className="eyebrow">{item.catalog?.kind === 'series' ? t('TV SERIES') : item.catalog?.kind === 'movie' ? t('MOVIE') : t('VIDEO')}</p>
          <h2>{title(item)}</h2>
          <p className="media-detail-facts">{facts(item)}</p>
          {genres && <p className="media-detail-genres">{genres}</p>}
        </div>
        <div className="media-detail-actions">
          <button type="button" className="primary" data-media-action="play"
            disabled={unavailable || item.contentState !== 'ready'}>{t('▶ Play')}</button>
          <button type="button" className={item.decision === 'kept' ? 'kept' : 'secondary'} data-media-action="keep"
            disabled={unavailable}>{item.decision === 'kept' ? t('✓ Kept') : t('Keep')}</button>
          <button type="button" className={this.armedDelete === item.id ? 'danger armed' : 'danger'} data-media-action="delete"
            disabled={unavailable}>{this.armedDelete === item.id ? t('Delete permanently') : t('Delete')}</button>
          {this.armedDelete === item.id && <button type="button" data-media-action="cancel-delete" disabled={this.working}>{t('Cancel')}</button>}
        </div>
      </header>
      {item.catalog?.kind === 'series' && item.catalog.localizedSummary && <h3>{t('Series introduction')}</h3>}
      {item.catalog?.localizedEpisodeSummary && <h3>{t('Episode introduction')}</h3>}
      {item.catalog?.id && <p className="media-detail-summary">{item.catalog.summary || t('No introduction is available yet.')}</p>}
      {metadataNotice(item.catalog, () => {
        loadChineseMetadata([item.catalog], this.metadataUpdated, true, true);
        loadChineseEpisode(item.catalog, this.metadataUpdated, true);
      })}
      {!!item.catalog?.stars?.length && <p className="media-detail-credits"><strong>{t('Starring ')}</strong>{item.catalog.stars.join(', ')}</p>}
      {!!item.catalog?.director?.length && <p className="media-detail-credits">
        <strong>{item.catalog.kind === 'series' ? t('Creator ') : t('Director ')}</strong>{item.catalog.director.join(', ')}
      </p>}
      {this.armedDelete === item.id && <p className="inline-alert warning">
        {item.origin === 'library' ? t('Permanently delete this video file? Other files in this folder will be kept.') :
          t('Permanently delete this download and all files in its download folder? This cannot be undone. Other kept titles are protected.')}
      </p>}
      <div className="preview-heading">
        <h3>{t('Preview moments')}</h3>
        <span data-preview-status="" data-signature={previews ? JSON.stringify([previews.status, previews.error, previews.images.length]) : undefined}>
          {this.previewStatus(item, previews)}
        </span>
      </div>
      <div className="preview-grid" data-item-id={item.id} aria-label={t('Twelve media previews')}>
        {Array.from({ length: 12 }, (_, index) => {
          const number = index + 1, image = previews?.frames.find(image => image.index === number);
          return <div className="preview-frame" data-preview-index={number} key={number}>
            {image ? <img src={image.url} alt={t`Preview ${number} from ${title(item)}`} loading="lazy" /> :
              <span>{String(number).padStart(2, '0')}</span>}
          </div>;
        })}
      </div>
    </Fragment>);
  }

  private previewStatus(item: LibraryItem, previews?: PreviewResponse): ReactNode {
    if (!previews) return item.contentState === 'ready' ? t('Loading…') : t('Available after completion');
    return <>
      {previews.status === 'ready' ? t('12 of 12 ready') :
        previews.status === 'error' ? previews.error || t('Preview generation failed') : t`${previews.images.length} of 12 ready`}
      {previews.status === 'error' && <>{' '}<button type="button" className="text-button" data-media-action="retry"
        disabled={item.deleteState !== 'active' || this.working}>{t('Retry')}</button></>}
    </>;
  }

  async loadPreviews(): Promise<void> {
    const item = this.selectedItem();
    if (!item || item.contentState !== 'ready') return;
    this.previewController?.abort();
    const controller = new AbortController();
    this.previewController = controller;
    try {
      const response = await request(`/api/media-library/${encodeURIComponent(item.id)}/previews`, {
        cache: 'no-store', signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
      });
      const data: unknown = await response.json();
      if (controller.signal.aborted || item.id !== this.selected) return;
      if (!validPreviews(data)) throw new Error(t('Invalid media library response.'));
      const frames = new Map((this.previews.get(item.id)?.frames || []).map(image => [image.index, image]));
      for (const image of data.images) if (!frames.has(image.index)) frames.set(image.index, image);
      this.previews.set(item.id, { ...data, frames: [...frames.values()] });
      this.renderDetail();
    } catch (error) {
      if (!controller.signal.aborted && item.id === this.selected) this.report(error);
    }
  }

  async action(event: MouseEvent): Promise<void> {
    const control = event.target instanceof Element ? event.target.closest<HTMLButtonElement>('[data-media-action]') : null;
    if (!control || control.disabled || this.working) return;
    const action = control.dataset.mediaAction;
    if (action === 'browse') {
      document.querySelector<HTMLElement>('[data-view="movies"]')?.click();
      return;
    }
    const item = this.selectedItem();
    if (!item) return;
    if (action === 'cancel-delete' || action === 'delete' && this.armedDelete !== item.id) {
      this.armedDelete = action === 'cancel-delete' ? '' : item.id;
      this.renderDetail();
      void this.loadPreviews();
      this.detail.querySelector<HTMLElement>(`[data-media-action="${action === 'cancel-delete' ? 'delete' : 'cancel-delete'}"]`)?.focus();
      return;
    }
    this.working = true;
    this.loadController?.abort();
    this.previewController?.abort();
    const filters = [...document.querySelectorAll<HTMLButtonElement>('[data-media-filter]')];
    const disabled = filters.map(control => control.disabled);
    filters.forEach(control => { control.disabled = true; });
    this.render();
    try {
      if (action === 'play') {
        await this.player.openItem(item.id, title(item), true, control);
      } else if (action === 'keep') {
        const decision = item.decision === 'kept' ? 'undecided' : 'kept';
        await request(`/api/media-library/${encodeURIComponent(item.id)}/decision`, {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ decision }),
        });
        item.decision = decision;
        this.notice(decision === 'kept' ? t('Kept in your library.') : t('Moved back to review.'));
      } else if (action === 'retry') {
        await request(`/api/media-library/${encodeURIComponent(item.id)}/previews`, { method: 'POST' });
        this.notice(t('Preview generation restarted.'));
      } else if (action === 'delete') {
        await this.player.closeForDelete(`item:${item.id}`);
        const response = await request(`/api/media-library/${encodeURIComponent(item.id)}/delete`, { method: 'DELETE' });
        this.armedDelete = '';
        this.notice(response.status === 202 ? t('Removed from your library. Disk cleanup will continue in the background.') :
          t('Media and its owned download files were deleted.'));
      }
    } catch (error) {
      this.report(error);
    } finally {
      this.working = false;
      filters.forEach((control, index) => { if (control.isConnected) control.disabled = disabled[index]; });
      this.render();
      await this.load();
    }
  }
}
