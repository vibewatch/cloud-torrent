import { t } from './i18n.js';
import { bytes, request } from './utils.js';
import { element, reconcile } from './dom.js';
import { localizedRelease, loadChineseMetadata, loadChineseEpisode, metadataNotice } from './catalog-language.js';

const POLL_INTERVAL = 3000;

function title(item) {
  return localizedRelease(item.catalog)?.name || item.fileName || t('Untitled media');
}

function facts(item) {
  const values = [];
  if (item.catalog?.year) values.push(String(item.catalog.year));
  if (item.catalog?.kind === 'series' && item.catalog.episode > 0) {
    values.push(`S${String(item.catalog.season || 0).padStart(2, '0')}E${String(item.catalog.episode).padStart(2, '0')}`);
    if (item.catalog.episodeName) values.push(item.catalog.episodeName);
  }
  if (item.catalog?.rating > 0) values.push(`★ ${item.catalog.rating.toFixed(1)}`);
  if (item.catalog?.runtime > 0) values.push(t`${item.catalog.runtime} min`);
  if (item.size > 0) values.push(bytes(item.size));
  return values.join(' · ');
}

export class MediaLibraryView {
  constructor(player, notice, report) {
    this.player = player;
    this.notice = notice;
    this.report = report;
    this.items = [];
    this.filter = 'pending';
    this.selected = '';
    this.armedDelete = '';
    this.loading = false;
    this.working = false;
    this.list = document.getElementById('media-list');
    this.detail = document.getElementById('media-detail');
    this.status = document.getElementById('media-status');
    this.metadataUpdated = () => { this.detailSignature = ''; if (!this.working) this.render(); };
    for (const button of document.querySelectorAll('[data-media-filter]')) {
      button.addEventListener('click', () => {
        this.filter = button.dataset.mediaFilter;
        this.selected = '';
        this.armedDelete = '';
        this.load();
      });
    }
    this.list.addEventListener('click', event => {
      const target = event.target.closest('[data-media-id]');
      if (!target || this.working) return;
      this.selected = target.dataset.mediaId;
      this.armedDelete = '';
      this.render();
      this.loadPreviews();
    });
    this.detail.addEventListener('click', event => this.action(event));
    window.setInterval(() => {
      if (!document.hidden && !document.getElementById('media-view').hidden) this.load(true);
    }, POLL_INTERVAL);
  }

  async load(background = false) {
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
      const data = await response.json();
      if (controller.signal.aborted) return;
      if (!Array.isArray(data.items)) throw new Error(t('Invalid media library response.'));
      this.items = data.items;
      if (!this.items.some(item => item.id === this.selected)) this.selected = this.items[0]?.id || '';
      this.status.textContent = this.items.length ?
        t`${this.items.length} ${this.items.length === 1 ? 'title' : 'titles'} · previews appear as they are generated` :
        this.filter === 'pending' ? t('Nothing is waiting for review.') : t('No titles in this view.');
      this.render();
      if (this.selected) this.loadPreviews();
    } catch (error) {
      if (!controller.signal.aborted) this.status.textContent = t`Library unavailable: ${error.message}`;
    } finally {
      if (this.loadController === controller) this.loading = false;
    }
  }

  selectedItem() {
    return this.items.find(item => item.id === this.selected);
  }

  render() {
    for (const button of document.querySelectorAll('[data-media-filter]')) {
      const active = button.dataset.mediaFilter === this.filter;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
    }
    const list = document.createDocumentFragment();
    for (const original of this.items) {
      const item = { ...original, catalog: localizedRelease(original.catalog) };
      const poster = item.catalog?.poster ?
        element('img', { src: item.catalog.poster, alt: '', loading: 'lazy' }) :
        element('span', { class: 'media-list-placeholder', 'aria-hidden': 'true' }, '▶');
      list.append(element('button', {
        type: 'button', class: `media-list-card${item.id === this.selected ? ' active' : ''}`,
        'data-media-id': item.id, 'data-key': item.id,
      }, element('span', { class: 'media-list-poster' }, poster),
      element('span', { class: 'media-list-copy' },
        element('strong', {}, title(item)),
        element('small', {}, facts(item) || item.contentState),
        element('span', { class: `media-state ${item.previewState}` },
          item.contentState !== 'ready' ? t('Downloading') :
            item.previewState === 'ready' ? t('12 previews ready') :
              item.previewState === 'error' ? t('Preview failed') : t`${item.previewCount || 0}/12 previews`))));
    }
    reconcile(this.list, list);
    loadChineseMetadata(this.items.map(item => item.catalog), this.metadataUpdated);
    this.renderDetail();
  }

  renderDetail() {
    const selected = this.selectedItem();
    const item = selected ? { ...selected, catalog: localizedRelease(selected.catalog, true) } : selected;
    if (selected) loadChineseEpisode(selected.catalog, this.metadataUpdated);
    const signature = JSON.stringify([item?.id, item?.catalog, item?.contentState, item?.deleteState,
      item?.decision, item?.size, item?.fileName, this.filter, this.armedDelete]);
    if (signature === this.detailSignature) return;
    this.detailSignature = signature;
    if (!item) {
      this.detail.replaceChildren(element('div', { class: 'media-detail-empty' },
        element('span', { 'aria-hidden': 'true' }, '◫'),
        element('h3', {}, this.filter === 'pending' ? t('You are all caught up') : t('No titles here yet')),
        element('p', {}, this.filter === 'pending' ?
          t('Choose something from Browse. After it downloads, twelve preview moments appear here for review.') :
          t('Titles will appear here after you review them.')),
        element('button', { type: 'button', class: 'primary', 'data-media-action': 'browse' }, t('Browse titles'))));
      return;
    }
    const actions = element('div', { class: 'media-detail-actions' });
    const unavailable = item.deleteState !== 'active';
    actions.append(element('button', {
      type: 'button', class: 'primary', 'data-media-action': 'play',
      disabled: unavailable || item.contentState !== 'ready',
    }, t('▶ Play')));
    actions.append(element('button', {
      type: 'button', class: item.decision === 'kept' ? 'kept' : 'secondary',
      'data-media-action': 'keep',
      disabled: unavailable,
    }, item.decision === 'kept' ? t('✓ Kept') : t('Keep')));
    actions.append(element('button', {
      type: 'button', class: this.armedDelete === item.id ? 'danger armed' : 'danger',
      'data-media-action': 'delete',
      disabled: unavailable,
    }, this.armedDelete === item.id ? t('Delete permanently') : t('Delete')));
    if (this.armedDelete === item.id) {
      actions.append(element('button', { type: 'button', 'data-media-action': 'cancel-delete' }, t('Cancel')));
    }
    let frames = this.detail.querySelector('.preview-grid');
    const previewStatus = frames?.dataset.itemId === item.id ? this.detail.querySelector('[data-preview-status]') : null;
    if (!frames || frames.dataset.itemId !== item.id) {
      frames = element('div', { class: 'preview-grid', 'data-item-id': item.id, 'aria-label': t('Twelve media previews') });
      for (let index = 1; index <= 12; index++) {
        frames.append(element('div', { class: 'preview-frame', 'data-preview-index': index },
          element('span', {}, String(index).padStart(2, '0'))));
      }
    }
    const genres = (item.catalog?.genres || []).map(name => t(name)).join(' · ');
    this.detail.replaceChildren(...[
      element('header', { class: 'media-detail-header' },
        element('div', {},
          element('p', { class: 'eyebrow' }, item.catalog?.kind === 'series' ? t('TV SERIES') : t('MOVIE')),
          element('h2', {}, title(item)),
          element('p', { class: 'media-detail-facts' }, facts(item)),
          genres ? element('p', { class: 'media-detail-genres' }, genres) : null),
        actions),
      item.catalog?.kind === 'series' && item.catalog.localizedSummary ? element('h3', {}, t('Series introduction')) : null,
      item.catalog?.localizedEpisodeSummary ? element('h3', {}, t('Episode introduction')) : null,
      element('p', { class: 'media-detail-summary' }, item.catalog?.summary || t('No introduction is available yet.')),
      ...[metadataNotice(item.catalog, () => {
        loadChineseMetadata([item.catalog], this.metadataUpdated, true, true);
        loadChineseEpisode(item.catalog, this.metadataUpdated, true);
      })].filter(Boolean),
      item.catalog?.stars?.length ? element('p', { class: 'media-detail-credits' },
        element('strong', {}, t('Starring ')), item.catalog.stars.join(', ')) : null,
      item.catalog?.director?.length ? element('p', { class: 'media-detail-credits' },
        element('strong', {}, item.catalog.kind === 'series' ? t('Creator ') : t('Director ')),
        item.catalog.director.join(', ')) : null,
      this.armedDelete === item.id ? element('p', { class: 'inline-alert warning' },
        t('Permanently delete this download and all files in its download folder? This cannot be undone. Other kept titles are protected.')) : null,
      element('div', { class: 'preview-heading' },
        element('h3', {}, t('Preview moments')),
        previewStatus || element('span', { 'data-preview-status': '' }, item.contentState === 'ready' ? t('Loading…') : t('Available after completion'))),
      frames,
    ].filter(Boolean));
  }

  async loadPreviews() {
    const item = this.selectedItem();
    if (!item || item.contentState !== 'ready') return;
    this.previewController?.abort();
    const controller = new AbortController();
    this.previewController = controller;
    try {
      const response = await request(`/api/media-library/${encodeURIComponent(item.id)}/previews`, {
        cache: 'no-store', signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
      });
      const data = await response.json();
      if (controller.signal.aborted || item.id !== this.selected) return;
      const status = this.detail.querySelector('[data-preview-status]');
      const signature = JSON.stringify([data.status, data.error, data.images?.length]);
      if (status && status.dataset.signature !== signature) {
        status.dataset.signature = signature;
        status.textContent = data.status === 'ready' ? t('12 of 12 ready') :
          data.status === 'error' ? data.error || t('Preview generation failed') :
            t`${data.images?.length || 0} of 12 ready`;
        if (data.status === 'error') {
          status.append(' ', element('button', {
            type: 'button', class: 'text-button', 'data-media-action': 'retry',
            disabled: item.deleteState !== 'active',
          }, t('Retry')));
        }
      }
      for (const image of data.images || []) {
        const frame = this.detail.querySelector(`[data-preview-index="${image.index}"]`);
        if (frame && !frame.querySelector('img')) frame.replaceChildren(element('img', {
          src: image.url, alt: t`Preview ${image.index} from ${title(item)}`, loading: 'lazy',
        }));
      }
    } catch (error) {
      if (!controller.signal.aborted && item.id === this.selected) this.report(error);
    }
  }

  async action(event) {
    const control = event.target.closest('[data-media-action]');
    if (!control || control.disabled || this.working) return;
    const action = control.dataset.mediaAction;
    if (action === 'browse') {
      document.querySelector('[data-view="movies"]').click();
      return;
    }
    const item = this.selectedItem();
    if (!item) return;
    if (action === 'cancel-delete' || action === 'delete' && this.armedDelete !== item.id) {
      this.armedDelete = action === 'cancel-delete' ? '' : item.id;
      this.renderDetail();
      this.loadPreviews();
      this.detail.querySelector(`[data-media-action="${action === 'cancel-delete' ? 'delete' : 'cancel-delete'}"]`)?.focus();
      return;
    }
    this.working = true;
    this.loadController?.abort();
    this.previewController?.abort();
    const controls = [...document.querySelectorAll('[data-media-action], [data-media-id], [data-media-filter]')];
    const disabled = controls.map(control => control.disabled);
    controls.forEach(control => { control.disabled = true; });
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
      controls.forEach((control, index) => { if (control.isConnected) control.disabled = disabled[index]; });
      await this.load();
    }
  }
}
