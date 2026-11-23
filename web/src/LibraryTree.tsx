import { t, language } from './i18n';
import { actionIcon, fileIcon } from './icons';
import { bytes, fileURL, fileKind, isMedia } from './utils';
import type { LibraryFile } from './types';
import type { LibraryStore } from './library-store';

interface Props {
  path: string;
  query: string;
  paginated: boolean;
  library: LibraryStore;
  items: (path: string) => LibraryFile[];
  ready: (path: string, fallback: boolean) => boolean;
  selecting: boolean;
  selected: Set<string>;
  busy: (data: { action?: string; path?: string }) => boolean;
}
export function LibraryTree(props: Props) {
  const { library, paginated, selecting, selected, ready, busy } = props;
  function folder(path: string, depth = 0) {
    const page = library.page(path), query = depth === 0 ? props.query : '';
    const items = props.items(path).filter(file => !query || file.Name.toLowerCase().includes(query));
    return <>
      {items.map(file => {
        const itemPath = file.Path ?? `${path}/${file.Name}`.replace(/^\//, '');
        const isReady = ready(itemPath, file.Ready !== false), expanded = library.expanded.has(itemPath);
        const menuID = `file-menu-${encodeURIComponent(itemPath)}`;
        const fileType = file.Directory ? 'folder' : fileKind(itemPath);
        const kind = file.Directory ? t('Folder') : t(fileType.replace(/^./, character => character.toUpperCase()));
        const size = file.Directory ? '—' : bytes(file.Size);
        const date = Date.parse(file.Modified || '');
        const playable = !file.Directory && isMedia(itemPath);
        const review = file.Review;
        const importReady = isReady && !!review && review.Decision !== 'kept' && review.State === 'ready';
        const reviewLabel = !isReady ? '' :
          review?.Decision === 'kept' ? t('Kept') :
          fileType === 'audio' ? '' :
          review?.State === 'error' ? t('Preview failed') :
          review && review.State !== 'ready' ? t('Previews not ready') : '';
        const action = selecting ? 'file-select' : file.Directory ? 'folder-expand' : review && isReady ? 'file-review' : playable && isReady ? 'play' : 'file-details';
        const quickFolderInspect = importReady && file.Directory && !selecting && !!review;
        return <div key={itemPath} className="library-entry" data-key={itemPath}>
          <div className={`row library-row${file.Directory ? ' library-folder-row' : ''}`} style={{ '--tree-depth': depth } as React.CSSProperties}>
            <button type="button" className={`library-file-target${file.Directory ? ' library-folder-toggle' : ''}`}
              disabled={busy({ action, path: itemPath })}
              aria-label={file.Directory && !selecting ? file.Name : `${selecting ? t('Select') : review && isReady ? t('Inspect') : playable && isReady ? t('Play') : t('Details for')} ${file.Name}`}
              aria-pressed={selecting ? selected.has(itemPath) : undefined}
              aria-expanded={file.Directory && !selecting ? expanded : undefined}
              data-action={action} data-id={review?.ID} data-key="target" data-path={itemPath} data-ready={String(isReady)}>
              <span className="library-name">
                <span className="tree-chevron" aria-hidden="true">{file.Directory ? expanded ? '▾' : '▸' : ''}</span>
                {selecting && <span className="file-selection-mark" aria-hidden="true">{selected.has(itemPath) ? '✓' : '○'}</span>}
                <span className="row-icon library-file-icon" aria-hidden="true">{fileIcon(itemPath, file.Directory, expanded)}
                  {action === 'play' && <span className="library-play-indicator">{actionIcon('play')}</span>}
                </span>
                <span className="row-main"><span className="row-title-line"><span className="row-title" title={file.Name}>{file.Name}</span>{importReady && !quickFolderInspect && <span className="badge library-import-badge">{t('Ready to import')}</span>}</span>
                  <span className="row-meta library-compact-meta">{file.Directory ? kind : `${kind} · ${bytes(file.Size)}`}</span>
                  {!isReady && <span className="not-ready library-readiness">{t('Downloading or verifying')}</span>}
                  {reviewLabel && <span className="library-readiness muted">{reviewLabel}</span>}
                </span>
              </span>
              <span className="library-column library-modified">{Number.isFinite(date) ? new Date(date).toLocaleDateString(language()) : '—'}</span>
              <span className="library-column library-kind">{kind}</span><span className="library-column library-size">{size}</span>
            </button>
            {quickFolderInspect && <button type="button" className="small library-import-action" data-action="folder-review"
              data-id={review.ID} data-folder="true" aria-label={`${t('Inspect media')}: ${file.Name}`}>{t('Ready to import')}</button>}
            {!selecting && <div className="file-actions" data-key="actions">
              <button type="button" className="file-actions-toggle" aria-label={t`Actions for ${file.Name}`} aria-haspopup="menu" popoverTarget={menuID}>⋯</button>
              <div id={menuID} className="file-action-list" popover="auto" role="menu" aria-label={t`Actions for ${file.Name}`}>
                {file.Directory && <button type="button" className="small secondary" role="menuitem" data-action="folder-toggle" data-path={itemPath} disabled={busy({ action: 'folder-toggle', path: itemPath })}>{t('Open folder')}</button>}
                {playable && isReady && action !== 'play' && <button type="button" className="small secondary" role="menuitem" data-action="play" data-path={itemPath} data-ready={String(isReady)} disabled={busy({ action: 'play', path: itemPath })}>{t('Play')}</button>}
                <button type="button" className="small secondary" role="menuitem" data-action="file-details" data-path={itemPath} disabled={busy({ action: 'file-details', path: itemPath })}>{t('Details')}</button>
                {review && <button type="button" className="small secondary" role="menuitem" data-action="file-review" data-id={review.ID} data-folder={String(file.Directory)}>{t('Inspect media')}</button>}
                {!isReady ? <span className="not-ready row-action-status" title={t('Available after downloading and verification finish.')} data-key="status:download">{file.Directory ? t('ZIP not ready') : t('Download not ready')}</span> :
                  <a className="button small" role="menuitem" href={`${fileURL(itemPath)}?save=1`}>{file.Directory ? t('Save ZIP to device') : t('Save to device')}</a>}
                <button type="button" className="small danger" role="menuitem" data-action="download-delete" data-path={itemPath} data-directory={String(!!file.Directory)} disabled={busy({ action: 'download-delete', path: itemPath })}>{t('Delete')}</button>
              </div>
            </div>}
          </div>
          {file.Directory && expanded && <div className="library-children" role="group" aria-label={file.Name} data-key="children">{folder(itemPath, depth + 1)}</div>}
        </div>;
      })}
      {paginated && page.loading && <p className="library-node-status" role="status">{t('Loading files…')}</p>}
      {paginated && page.error ? <>
        <p className="library-node-status torrent-error" role="alert">{page.error}</p>
        <button type="button" className="small secondary library-node-more" data-action="folder-retry" data-path={path} disabled={busy({ action: 'folder-retry', path })}>{t('Retry')}</button>
      </> : paginated && page.nextCursor && <button type="button" className="small secondary library-node-more" data-action="library-more" data-path={path} disabled={busy({ action: 'library-more', path })}>{t('Load more')}</button>}
      {depth > 0 && !(paginated && (page.loading || page.error || !page.loaded)) && !props.items(path).length && <p className="library-node-status">{t('Empty folder')}</p>}
    </>;
  }
  return folder(props.path);
}
