import type { CSSProperties } from 'react';
import { t, language } from './i18n';
import { actionIcon, fileIcon } from './icons';
import { TransferAction, TransferFileRow } from './Transfers';
import { awaitingArchive, bytes, canSeedTransfer, clamp, downloadFinished, etaLabel, fileComplete, fileKind, fileURL, isMedia, protocolBadgeLabel, torrentAttentionReason, torrentDownloadedBytes, torrentProgressPercent, torrentStatus, torrentStatusCode, torrentTargetBytes } from './utils';
import type { Configuration, LibraryFile, Torrent, TorrentFile } from './types';
import type { LibraryStore } from './library-store';

export interface UnifiedEntry {
  key: string;
  file?: LibraryFile;
  hash?: string;
  torrent?: Torrent;
}

export interface ActiveFileInfo {
  hash: string;
  torrent: Torrent;
  file: TorrentFile;
}

interface Props {
  path: string;
  query: string;
  sort?: string;
  paginated: boolean;
  library: LibraryStore;
  config?: Configuration;
  rootEntries?: UnifiedEntry[];
  items: (path: string) => LibraryFile[];
  ready: (path: string, fallback: boolean) => boolean;
  activeFile?: (path: string) => ActiveFileInfo | undefined;
  unmatchedTorrentFiles?: (path: string, diskPaths: Set<string>) => ActiveFileInfo[];
  expandedTransfers?: Set<string>;
  selections?: Map<string, Set<string>>;
  torrentFiles?: (hash: string, torrent: Torrent) => TorrentFile[];
  fileStates?: Map<string, { error: string; loading: boolean; loaded: boolean }>;
  selecting: boolean;
  selected: Set<string>;
  selectedTransfers?: Set<string>;
  queuePositions?: Map<string, number>;
  busy: (data: { action?: string; hash?: string; path?: string }) => boolean;
  onSelection?: (hash: string, path: string, selected: boolean) => void;
}

const emptyExpanded = new Set<string>();
const emptySelections = new Map<string, Set<string>>();
const emptyFileStates = new Map<string, { error: string; loading: boolean; loaded: boolean }>();
const noopSelection = () => {};
const naturalNameCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

function transferMetrics(torrent: Torrent) {
  const finished = downloadFinished(torrent);
  const selectedTarget = Number(torrent.SelectedSize) > 0 && Number(torrent.SelectedSize) < Number(torrent.Size);
  const targetBytes = torrentTargetBytes(torrent);
  const downloadedBytes = torrentDownloadedBytes(torrent);
  const unknownSize = !torrent.Loaded || ['metadata', 'review-metadata'].includes(torrent.Status || '') || (!finished && targetBytes <= 0);
  const progress = unknownSize || (torrent.Status === 'waiting' && !torrent.SelectedSize) ? 0 : torrentProgressPercent(torrent);
  return { finished, selectedTarget, targetBytes, downloadedBytes, unknownSize, progress };
}

function inferredTransferKind(torrent: Torrent, tFiles: TorrentFile[]) {
  const fileCount = torrent.FileCount ?? torrent.Files?.length ?? tFiles.length;
  if (!torrent.Loaded) {
    return { isDir: false, iconPath: 'download.torrent', kindLabel: t('Torrent') };
  }
  const firstPath = tFiles[0]?.Path || torrent.RootPath || torrent.Name || '';
  const isDir = fileCount > 1 || firstPath.includes('/');
  if (isDir) {
    return { isDir: true, iconPath: firstPath || torrent.Name || 'folder', kindLabel: t('Folder') };
  }
  const fileType = fileKind(firstPath);
  const kindLabel = t(fileType.replace(/^./, ch => ch.toUpperCase()));
  return { isDir: false, iconPath: firstPath || 'file.bin', kindLabel };
}

export function LibraryTree(props: Props) {
  const {
    library, paginated, selecting, selected, ready, busy,
    selectedTransfers = emptyExpanded,
    config = {},
    expandedTransfers = emptyExpanded,
    selections = emptySelections,
    fileStates = emptyFileStates,
    onSelection = noopSelection,
  } = props;
  const getTorrentFiles = props.torrentFiles ?? ((_hash: string, torrent: Torrent) => torrent.Files ?? []);

  const queuePositions = props.queuePositions ?? (() => {
    const map = new Map<string, number>();
    const queued = (props.rootEntries ?? [])
      .filter(e => e.hash && e.torrent && torrentStatusCode(e.torrent, config) === 'queued')
      .sort((a, b) => ((Number(a.torrent?.QueueOrder) || Number.MAX_SAFE_INTEGER) - (Number(b.torrent?.QueueOrder) || Number.MAX_SAFE_INTEGER)) || (a.hash! < b.hash! ? -1 : 1));
    queued.forEach((entry, idx) => map.set(entry.hash!, idx + 1));
    return map;
  })();

  function renderTorrentFilesSection(hash: string, torrent: Torrent, archiveOnly: boolean) {
    const fileState = fileStates.get(hash), tFiles = getTorrentFiles(hash, torrent);
    const selection = selections.get(hash) ?? emptyExpanded;
    const fileCount = torrent.FileCount ?? torrent.Files?.length ?? tFiles.length;
    const selectedSize = tFiles.reduce((size, file) => size + (selection.has(file.Path) ? Number(file.Size) || 0 : 0), 0);
    const isExpanded = expandedTransfers.has(hash);
    const smallButton = (label: string, action: string, style = 'small secondary', disabled = false) =>
      <button type="button" className={style} data-action={action} data-hash={hash} disabled={disabled || busy({ hash, action })}>{label}</button>;
    return <details className="torrent-files" data-hash={hash} open={isExpanded}>
      <summary>{!torrent.Loaded ? t('Getting file list…') : t`${fileCount} file${fileCount === 1 ? '' : 's'}`}</summary>
      {isExpanded && fileState?.loading && !fileState.loaded && !fileState.error && <p className="muted" role="status" data-key="files-loading">{t('Loading files…')}</p>}
      {isExpanded && fileState?.error && <p className="torrent-error" role="alert" data-key="files-error">{fileState.error}</p>}
      {torrent.Review && tFiles.length > 0 && <div className="review-actions" data-key="review-actions" aria-busy={busy({ hash })}>
        <span className="muted">{t`${selection.size} of ${tFiles.length} selected · ${bytes(selectedSize)}`}</span>
        <div className="review-selection-actions">{smallButton(t('Select all'), 'review-all')}{smallButton(t('Clear'), 'review-none')}</div>
        <div className="review-submit-actions">{smallButton(t('Cancel download'), 'torrent-delete')}{smallButton(t('Download selected'), 'review-confirm', 'small primary', selection.size === 0)}</div>
      </div>}
      {(isExpanded ? tFiles : []).map(file => <TransferFileRow key={file.Path} hash={hash}
        path={file.Path} size={file.Size} percent={file.Percent} started={file.Started} ready={fileComplete(file)}
        review={!!torrent.Review} archiveOnly={archiveOnly} selected={selection.has(file.Path)} disabled={busy({ hash })}
        playDisabled={busy({ action: 'play', path: file.Path }) || busy({ action: 'stream', path: file.Path })} onSelection={onSelection} />)}
    </details>;
  }

  function renderTransferMeta(
    torrent: Torrent,
    metrics: ReturnType<typeof transferMetrics>,
    status: string,
    queuePos: number | undefined,
    finishedSummary?: string,
  ) {
    const { finished, selectedTarget, targetBytes, downloadedBytes, unknownSize, progress } = metrics;
    const archiveOnly = awaitingArchive(torrent);
    const isHTTP = torrent.Protocol === 'http';
    const canSeed = canSeedTransfer(torrent, config);
    const protoBadge = protocolBadgeLabel(torrent.Protocol);
    const isQueued = !finished && status === 'queued' && Number(torrent.DownloadRate) <= 0;

    if (finished) {
      return <span className="row-meta library-transfer-meta">
        <span>{finishedSummary || (Number(targetBytes) > 0 ? `${bytes(targetBytes)}${selectedTarget ? t(' selected') : ''}` : t('Size unknown'))}</span>
        <span className="library-transfer-tech">
          {protoBadge && <span className="badge" data-protocol={torrent.Protocol}>{protoBadge}</span>}
          {Number(torrent.UploadRate) > 0 && <span>↑ {bytes(torrent.UploadRate)}/s</span>}
          {Number(torrent.Uploaded) > 0 && <span>{t`${bytes(torrent.Uploaded)} uploaded`}</span>}
          {!isHTTP && (torrent.ActivePeers != null || torrent.TotalPeers != null) && !!torrent.Started && canSeed &&
            <span>{t`${torrent.ActivePeers ?? '—'} / ${torrent.TotalPeers ?? '—'} peers`}</span>}
        </span>
      </span>;
    }

    if (isQueued) {
      return <span className="row-meta library-transfer-meta">
        {queuePos ? <span>{t`Queue #${queuePos}`}</span> : null}
        {progress > 0 && !unknownSize && <span>{`${bytes(downloadedBytes)} / ${bytes(targetBytes)}${selectedTarget ? t(' selected') : ''} · ${progress.toFixed(1)}%`}</span>}
        {progress === 0 && !unknownSize && Number(targetBytes) > 0 && <span className="library-compact-meta-inline">{bytes(targetBytes)}</span>}
        {unknownSize && <span>{t('Size unknown')}</span>}
        {protoBadge && <span className="library-transfer-tech"><span className="badge" data-protocol={torrent.Protocol}>{protoBadge}</span></span>}
      </span>;
    }

    const showEta = !archiveOnly && (['downloading', 'waiting', 'metadata'].includes(torrent.Status || '') ||
      (!torrent.Status && torrent.Started && progress < 100));
    return <span className="row-meta library-transfer-meta">
      <span>{unknownSize ? (Number(downloadedBytes) > 0 ? bytes(downloadedBytes) : t('Size unknown')) :
        `${bytes(downloadedBytes)} / ${bytes(targetBytes)}${selectedTarget ? t(' selected') : ''} · ${progress.toFixed(1)}%`}</span>
      {(status === 'downloading' || Number(torrent.DownloadRate) > 0) && <span>↓ {bytes(torrent.DownloadRate)}/s</span>}
      {showEta && <span>{etaLabel(torrent.ETASeconds)}</span>}
      <span className="library-transfer-tech">
        {protoBadge && <span className="badge" data-protocol={torrent.Protocol}>{protoBadge}</span>}
        {Number(torrent.UploadRate) > 0 && <span>↑ {bytes(torrent.UploadRate)}/s</span>}
        {Number(torrent.Uploaded) > 0 && <span>{t`${bytes(torrent.Uploaded)} uploaded`}</span>}
        {!isHTTP && (torrent.ActivePeers != null || torrent.TotalPeers != null) &&
          <span>{t`${torrent.ActivePeers ?? '—'} / ${torrent.TotalPeers ?? '—'} peers`}</span>}
      </span>
    </span>;
  }

  function renderTransferBanners(hash: string, torrent: Torrent, archiveOnly: boolean, finished: boolean) {
    const attention = torrentAttentionReason(torrent);
    const isReplacedBackup = !finished && torrent.PausedReason === 'replaced';
    const hasErr = Boolean(torrent.Error && !attention);
    const hasArchiveErr = Boolean(archiveOnly && torrent.ArchiveError && torrent.ArchiveError !== torrent.Error);
    if (!attention && !isReplacedBackup && !hasErr && !hasArchiveErr) return null;
    return <div className="library-fused-errors">
      {attention && <div className="transfer-attention-bar" role="status">
        <span>{attention.reason}</span>
        <button type="button" className="small secondary" data-action={attention.action} data-hash={hash} disabled={busy({ hash })}>{attention.actionLabel}</button>
      </div>}
      {isReplacedBackup && <div className="transfer-attention-bar" role="status">
        <span>{t('Original task preserved after source swap')}</span>
        <button type="button" className="small secondary" data-action="torrent-rollback-source" data-hash={hash} disabled={busy({ hash })}>{t('Restore original')}</button>
      </div>}
      {hasErr && <p className="torrent-error" role="alert" data-key="torrent-error">{torrent.Error}</p>}
      {hasArchiveErr && <p className="torrent-error" role="alert" data-key="archive-error">{torrent.ArchiveError}</p>}
    </div>;
  }

  function renderTransferActions(
    hash: string,
    torrent: Torrent,
    status: string,
    finished: boolean,
    archiveOnly: boolean,
    streamPath?: string,
  ) {
    const fileState = fileStates.get(hash);
    const retryable = !!torrent.Error || torrent.Status === 'error';
    const canSeed = canSeedTransfer(torrent, config);
    const showToggle = !archiveOnly && (!finished || canSeed || retryable);
    const attention = torrentAttentionReason(torrent);
    const isQueued = !finished && status === 'queued' && Number(torrent.DownloadRate) <= 0;
    const canPrioritize = !finished && !archiveOnly && !torrent.Review && !(torrent.Active && torrent.QueueOrder === 1);
    const cancelLabel = finished ? (canSeed ? t('Stop seeding') : t('Remove download task')) : t('Cancel download');

    return <div className="row-actions library-transfer-actions">
      {streamPath && !finished && !archiveOnly && !torrent.Review && torrent.Started &&
        <TransferAction label={t('Stream now')} icon="play" action="stream" path={streamPath} disabled={busy({ action: 'stream', path: streamPath })} />}
      {canPrioritize && <TransferAction label={t('Prioritize')} icon="priority" action="torrent-prioritize" hash={hash} primary={isQueued && !attention} disabled={busy({ hash })} />}
      {!archiveOnly && (torrent.Review ? fileState?.error && <TransferAction label={t('Retry file list')} icon="retry" action="review-open" hash={hash} primary disabled={busy({ hash })} /> :
        showToggle && <TransferAction label={retryable ? t('Retry') : torrent.Started ? t('Pause') : t('Resume')} icon={retryable ? 'retry' : torrent.Started ? 'pause' : 'resume'} action="torrent-toggle" hash={hash} primary={!finished && !attention && !isQueued} disabled={busy({ hash })} />)}
      <TransferAction label={cancelLabel} icon="delete" action="torrent-delete" hash={hash} disabled={busy({ hash })} />
    </div>;
  }

  function renderTransferEntry(hash: string, torrent: Torrent) {
    const fileState = fileStates.get(hash), tFiles = getTorrentFiles(hash, torrent);
    const metrics = transferMetrics(torrent);
    const { finished, targetBytes, downloadedBytes, unknownSize, progress } = metrics;
    const status = torrentStatusCode(torrent, config);
    const archiveOnly = awaitingArchive(torrent);
    const attention = torrentAttentionReason(torrent);
    const isReplacedBackup = !finished && torrent.PausedReason === 'replaced';
    const isQueued = !finished && status === 'queued' && Number(torrent.DownloadRate) <= 0;
    const showProgress = !finished && (!isQueued || progress > 0);
    const fileCount = torrent.FileCount ?? torrent.Files?.length ?? tFiles.length;
    const transferSelected = selectedTransfers.has(hash);
    const visual = inferredTransferKind(torrent, tFiles);
    const sizeText = !unknownSize && Number(targetBytes) > 0 ? bytes(targetBytes) : '—';
    const title = torrent.Name || hash;
    const statusLabel = torrent.PausedReason === 'disk' ? t('Disk paused') : isReplacedBackup ? t('Backup paused') : torrentStatus(torrent, config);

    return <article key={`transfer:${hash}`} data-key={hash} data-hash={hash} data-transfer-hash={hash}
      className={`library-entry library-transfer-entry${finished ? ' transfer-finished' : ''}${attention ? ' needs-attention' : ''}${isQueued ? ' is-queued' : ''}${selecting && transferSelected ? ' is-selected' : ''}`}>
      <div className="row library-row library-transfer-row" style={{ '--tree-depth': 0 } as CSSProperties}>
        <div className="library-name-cell">
          {selecting ? <button type="button" className="library-file-target" data-action="transfer-select" data-hash={hash} aria-pressed={transferSelected} aria-label={`${t('Select')} ${title}`}>
            <span className="library-name">
              <span className="tree-chevron" aria-hidden="true" />
              <span className="file-selection-mark" aria-hidden="true">{transferSelected ? '✓' : '○'}</span>
              <span className="row-icon library-file-icon" aria-hidden="true">{fileIcon(visual.iconPath, visual.isDir, expandedTransfers.has(hash))}</span>
              <span className="row-main">
                <span className="row-title-line">
                  <span className="row-title" title={title}>{title}</span>
                  <span className="status-pill" data-status={status}>{statusLabel}</span>
                </span>
                {renderTransferMeta(torrent, metrics, status, queuePositions.get(hash))}
              </span>
            </span>
          </button> : <div className="library-file-target library-transfer-target">
            <span className="library-name">
              <span className="tree-chevron" aria-hidden="true" />
              <span className="row-icon library-file-icon" aria-hidden="true">{fileIcon(visual.iconPath, visual.isDir, expandedTransfers.has(hash))}</span>
              <span className="row-main">
                <span className="row-title-line">
                  <span className="row-title" title={title}>{title}</span>
                  <span className="status-pill" data-status={status}>{statusLabel}</span>
                </span>
                {renderTransferMeta(torrent, metrics, status, queuePositions.get(hash))}
              </span>
            </span>
          </div>}
          {!selecting && renderTransferActions(hash, torrent, status, finished, archiveOnly)}
        </div>
        <span className="library-column library-modified">—</span>
        <span className="library-column library-kind">{visual.kindLabel}</span>
        <span className="library-column library-size">{sizeText}</span>
        <div className="file-actions library-actions-spacer" aria-hidden="true" />
      </div>
      {showProgress && <progress className="library-row-progress library-fused-progress" max={100} value={unknownSize && Number(downloadedBytes) > 0 ? undefined : progress} aria-label={t`${torrent.Name || t('Torrent')} progress`} />}
      {renderTransferBanners(hash, torrent, archiveOnly, finished)}
      {(torrent.Review || !torrent.Loaded || fileCount > 0 || !!fileState?.error) && renderTorrentFilesSection(hash, torrent, archiveOnly)}
    </article>;
  }

  function renderFileEntry(file: LibraryFile, parentPath: string, depth: number, fusedHash?: string, fusedTorrent?: Torrent) {
    const itemPath = file.Path ?? `${parentPath}/${file.Name}`.replace(/^\//, '');
    const finished = fusedTorrent ? downloadFinished(fusedTorrent) : false;
    const isReady = (!fusedTorrent || finished || !!file.Directory) && ready(itemPath, file.Ready !== false && !file.Incomplete);
    const expanded = library.expanded.has(itemPath);
    const menuID = `file-menu-${encodeURIComponent(itemPath)}`;
    const fileType = file.Directory ? 'folder' : fileKind(itemPath);
    const kind = file.Directory ? t('Folder') : t(fileType.replace(/^./, character => character.toUpperCase()));
    const date = Date.parse(file.Modified || '');
    const playable = !file.Directory && isMedia(itemPath);
    const review = file.Incomplete ? undefined : file.Review;
    const childTransfer = !fusedTorrent ? props.activeFile?.(itemPath) : undefined;
    const parentUnfinished = !!(fusedTorrent ? !finished : childTransfer && !downloadFinished(childTransfer.torrent));
    const importReady = isReady && !parentUnfinished && !!review && review.State === 'ready';
    const status = fusedTorrent ? torrentStatusCode(fusedTorrent, config) : '';
    const archiveOnly = fusedTorrent ? awaitingArchive(fusedTorrent) : false;
    const fusedMetrics = fusedTorrent ? transferMetrics(fusedTorrent) : null;
    const targetBytes = fusedMetrics?.targetBytes;
    const downloadedBytes = fusedMetrics?.downloadedBytes;
    const unknownSize = fusedMetrics?.unknownSize ?? false;
    const progress = fusedMetrics?.progress ?? 0;
    const fileState = fusedHash ? fileStates.get(fusedHash) : undefined;
    const fusedCanSeed = canSeedTransfer(fusedTorrent, config);
    const attention = fusedTorrent ? torrentAttentionReason(fusedTorrent) : null;
    const isReplacedBackup = !!fusedTorrent && !finished && fusedTorrent.PausedReason === 'replaced';
    const isQueued = !!fusedTorrent && !finished && status === 'queued' && Number(fusedTorrent.DownloadRate) <= 0;
    const showFusedProgress = !!fusedTorrent && !finished && (!isQueued || progress > 0);
    const displayBytes = fusedTorrent && !finished && !unknownSize && Number(targetBytes) > 0 ? Number(targetBytes) :
      Number(file.Size) > 0 ? Number(file.Size) :
      fusedTorrent && !unknownSize && Number(targetBytes) > 0 ? Number(targetBytes) : 0;
    const size = displayBytes > 0 ? bytes(displayBytes) : (file.Directory ? '—' : bytes(file.Size));
    const statusLabel = fusedTorrent ? (fusedTorrent.PausedReason === 'disk' ? t('Disk paused') : isReplacedBackup ? t('Backup paused') : torrentStatus(fusedTorrent, config)) : '';

    const reviewLabel = !isReady || parentUnfinished ? '' :
      fileType === 'audio' ? '' :
      review?.State === 'error' ? t('Preview failed') :
      review && review.State !== 'ready' ? t('Previews not ready') : '';
    const preferDirectPlay = parentUnfinished && playable && isReady;
    const action = selecting ? 'file-select' : file.Directory ? 'folder-expand' : review && isReady && !preferDirectPlay ? 'file-review' : playable && isReady ? 'play' : 'file-details';
    const quickFolderInspect = importReady && file.Directory && !selecting && !!review;
    const incompleteHint = file.Incomplete ? (file.Directory ? t('Contains incomplete files from a cancelled download') : t('Cancelled before completion')) : '';
    const isRowSelected = selected.has(itemPath) || (!!fusedHash && selectedTransfers.has(fusedHash));
    const singleFileStreamPath = !file.Directory && playable && fusedTorrent && !finished ? itemPath : undefined;

    return <div key={itemPath} className={`library-entry${fusedTorrent ? ' library-fused-entry' : ''}${finished ? ' transfer-finished' : ''}${attention ? ' needs-attention' : ''}${isQueued ? ' is-queued' : ''}${selecting && isRowSelected ? ' is-selected' : ''}`} data-key={itemPath} data-file-path={itemPath} data-hash={fusedHash} data-transfer-hash={fusedHash} data-completed={String(isReady && !parentUnfinished && !file.Incomplete)}>
      <div className={`row library-row${file.Directory ? ' library-folder-row' : ''}${fusedTorrent ? ' library-fused-row' : ''}`} style={{ '--tree-depth': depth } as CSSProperties}>
        <div className="library-name-cell">
          <button type="button" className={`library-file-target${file.Directory ? ' library-folder-toggle' : ''}`}
            disabled={busy({ action, path: itemPath })}
            aria-label={file.Directory && !selecting ? file.Name : `${selecting ? t('Select') : action === 'file-review' ? t('Inspect') : action === 'play' ? t('Play') : t('Details for')} ${file.Name}`}
            aria-pressed={selecting ? isRowSelected : undefined}
            aria-expanded={file.Directory && !selecting ? expanded : undefined}
            data-action={action} data-id={review?.ID} data-key="target" data-path={itemPath} data-hash={fusedHash} data-ready={String(isReady)}>
            <span className="library-name">
              <span className="tree-chevron" aria-hidden="true">{file.Directory ? expanded ? '▾' : '▸' : ''}</span>
              {selecting && <span className="file-selection-mark" aria-hidden="true">{isRowSelected ? '✓' : '○'}</span>}
              <span className="row-icon library-file-icon" aria-hidden="true">{fileIcon(itemPath, file.Directory, expanded)}
                {action === 'play' && <span className="library-play-indicator">{actionIcon('play')}</span>}
              </span>
              <span className="row-main">
                <span className="row-title-line">
                  <span className="row-title" title={file.Name}>{file.Name}</span>
                  {fusedTorrent && <span className="status-pill" data-status={status}>{statusLabel}</span>}
                  {!fusedTorrent && file.Incomplete && <span className="status-pill" data-status="incomplete">{t('Incomplete')}</span>}
                  {importReady && !quickFolderInspect && <span className="badge library-import-badge">{t('Ready to import')}</span>}
                </span>
                {fusedTorrent && fusedTorrent.Name && fusedTorrent.Name !== file.Name &&
                  <span className="library-transfer-subtitle muted">{fusedTorrent.Name}</span>}
                {fusedTorrent && fusedMetrics ? renderTransferMeta(
                  fusedTorrent,
                  fusedMetrics,
                  status,
                  fusedHash ? queuePositions.get(fusedHash) : undefined,
                  file.Directory ? (displayBytes > 0 ? `${kind} · ${bytes(displayBytes)}` : kind) : `${kind} · ${bytes(file.Size)}`,
                ) : <span className="row-meta library-compact-meta">{file.Directory ? (displayBytes > 0 ? `${kind} · ${bytes(displayBytes)}` : kind) : `${kind} · ${bytes(file.Size)}`}{childTransfer && !isReady ? ` · ${clamp(childTransfer.file.Percent).toFixed(0)}%` : ''}</span>}
                {!fusedTorrent && !isReady && <span className="not-ready library-readiness">{incompleteHint || (childTransfer ? `${t('Downloading or verifying')} · ${clamp(childTransfer.file.Percent).toFixed(0)}%` : t('Downloading or verifying'))}</span>}
                {reviewLabel && <span className="library-readiness muted">{reviewLabel}</span>}
              </span>
            </span>
          </button>
          {quickFolderInspect && <button type="button" className="small library-import-action" data-action="folder-review"
            data-id={review.ID} data-folder="true" aria-label={`${t('Inspect media')}: ${file.Name}`}>{t('Ready to import')}</button>}
          {!selecting && childTransfer && !childTransfer.torrent.Review && !awaitingArchive(childTransfer.torrent) && !fileComplete(childTransfer.file) &&
            <div className="row-actions library-file-inline-actions">
              {playable && childTransfer.file.Started !== false &&
                <TransferAction label={t('Stream now')} icon="play" action="stream" path={itemPath} primary disabled={busy({ action: 'stream', path: itemPath })} />}
              <TransferAction label={childTransfer.file.Started ? t('Stop') : t('Start')} icon={childTransfer.file.Started ? 'pause' : 'resume'} action="file-toggle" hash={childTransfer.hash} path={itemPath} disabled={busy({ hash: childTransfer.hash })} />
            </div>}
          {!selecting && fusedTorrent && fusedHash && renderTransferActions(fusedHash, fusedTorrent, status, finished, archiveOnly, singleFileStreamPath)}
        </div>
        <span className="library-column library-modified">{Number.isFinite(date) ? new Date(date).toLocaleDateString(language()) : '—'}</span>
        <span className="library-column library-kind">{kind}</span>
        <span className="library-column library-size">{size}</span>
        {!selecting ? <div className="file-actions" data-key="actions">
          <button type="button" className="file-actions-toggle" aria-label={t`Actions for ${file.Name}`} aria-haspopup="menu" popoverTarget={menuID}>⋯</button>
          <div id={menuID} className="file-action-list" popover="auto" role="menu" aria-label={t`Actions for ${file.Name}`}>
            {file.Directory && <button type="button" className="small secondary" role="menuitem" data-action="folder-toggle" data-path={itemPath} disabled={busy({ action: 'folder-toggle', path: itemPath })}>{t('Open folder')}</button>}
            {playable && isReady && action !== 'play' && <button type="button" className="small secondary" role="menuitem" data-action="play" data-path={itemPath} data-ready={String(isReady)} disabled={busy({ action: 'play', path: itemPath })}>{t('Play')}</button>}
            <button type="button" className="small secondary" role="menuitem" data-action="file-details" data-path={itemPath} disabled={busy({ action: 'file-details', path: itemPath })}>{t('Details')}</button>
            {review && <button type="button" className="small secondary" role="menuitem" data-action="file-review" data-id={review.ID} data-folder={String(file.Directory)}>{t('Inspect media')}</button>}
            {fusedTorrent && fusedHash && finished && <button type="button" className="small secondary" role="menuitem" data-action="torrent-delete" data-hash={fusedHash} disabled={busy({ hash: fusedHash })}>{fusedCanSeed ? t('Stop seeding') : t('Remove download task')}</button>}
            {fusedHash && <button type="button" className="small secondary" role="menuitem" data-action="copy-hash" data-hash={fusedHash}>{t('Copy infohash')}</button>}
            {!isReady ? <span className="not-ready row-action-status" title={t('Available after downloading and verification finish.')} data-key="status:download">{file.Directory ? t('ZIP not ready') : t('Download not ready')}</span> :
              <a className="button small" role="menuitem" href={`${fileURL(itemPath)}?save=1`}>{file.Directory ? t('Save ZIP to device') : t('Save to device')}</a>}
            <button type="button" className="small danger" role="menuitem" data-action="download-delete" data-path={itemPath} data-directory={String(!!file.Directory)} disabled={busy({ action: 'download-delete', path: itemPath })}>{t('Delete')}</button>
          </div>
        </div> : <div className="file-actions library-actions-spacer" aria-hidden="true" />}
      </div>
      {showFusedProgress && <progress className="library-row-progress library-fused-progress" max={100} value={unknownSize && Number(downloadedBytes) > 0 ? undefined : progress} aria-label={t`${fusedTorrent.Name || file.Name} progress`} />}
      {fusedTorrent && fusedHash && renderTransferBanners(fusedHash, fusedTorrent, archiveOnly, finished)}
      {fusedTorrent && fusedHash && fusedTorrent.Review && renderTorrentFilesSection(fusedHash, fusedTorrent, archiveOnly)}
      {file.Directory && expanded && <div className="library-children" role="group" aria-label={file.Name} data-key="children">
        {fusedHash && fileState?.error && <>
          <p className="library-node-status torrent-error" role="alert">{fileState.error}</p>
          <button type="button" className="small secondary library-node-more" data-action="files-retry" data-hash={fusedHash} disabled={busy({ hash: fusedHash })}>{t('Retry')}</button>
        </>}
        {folder(itemPath, depth + 1)}
      </div>}
    </div>;
  }

  function renderPendingChildEntry(info: ActiveFileInfo, parentPath: string, depth: number) {
    const filePath = info.file.Path;
    const displayName = parentPath && filePath.startsWith(`${parentPath}/`) ? filePath.slice(parentPath.length + 1) : filePath;
    const fileType = fileKind(filePath);
    const kind = t(fileType.replace(/^./, character => character.toUpperCase()));
    const sizeText = Number(info.file.Size) > 0 ? bytes(info.file.Size) : '—';
    const progressText = `${clamp(info.file.Percent).toFixed(0)}%`;
    const readiness = info.file.Started === false ? t('Paused') : `${t('Waiting to download')} · ${progressText}`;
    const showToggle = !selecting && !info.torrent.Review && !awaitingArchive(info.torrent) && !fileComplete(info.file);
    return <div key={`pending:${info.hash}:${filePath}`} className="library-entry library-pending-child" data-key={filePath}>
      <div className="row library-row" style={{ '--tree-depth': depth } as CSSProperties}>
        <div className="library-name-cell">
          <div className="library-file-target library-pending-target">
            <span className="library-name">
              <span className="tree-chevron" aria-hidden="true" />
              <span className="row-icon library-file-icon" aria-hidden="true">{fileIcon(filePath, false)}</span>
              <span className="row-main">
                <span className="row-title-line">
                  <span className="row-title" title={displayName}>{displayName}</span>
                </span>
                <span className="row-meta library-compact-meta">{kind}{Number(info.file.Size) > 0 ? ` · ${sizeText}` : ''} · {info.file.Started === false ? t('Paused') : progressText}</span>
                <span className="not-ready library-readiness">{readiness}</span>
              </span>
            </span>
          </div>
          {showToggle && <div className="row-actions library-file-inline-actions">
            {isMedia(filePath) && info.file.Started !== false &&
              <TransferAction label={t('Stream now')} icon="play" action="stream" path={filePath} primary disabled={busy({ action: 'stream', path: filePath })} />}
            <TransferAction label={info.file.Started ? t('Stop') : t('Start')} icon={info.file.Started ? 'pause' : 'resume'} action="file-toggle" hash={info.hash} path={filePath} disabled={busy({ hash: info.hash })} />
          </div>}
        </div>
        <span className="library-column library-modified">—</span>
        <span className="library-column library-kind">{kind}</span>
        <span className="library-column library-size">{sizeText}</span>
        <div className="file-actions library-actions-spacer" aria-hidden="true" />
      </div>
    </div>;
  }

  function folder(path: string, depth = 0) {
    const page = library.page(path), query = depth === 0 ? props.query : '';
    if (depth === 0 && !path && props.rootEntries) {
      return <>
        {props.rootEntries.map(entry => entry.file ?
          renderFileEntry(entry.file, '', 0, entry.hash, entry.torrent) :
          entry.torrent && entry.hash ? renderTransferEntry(entry.hash, entry.torrent) : null)}
        {paginated && page.loading && (!page.refreshing || page.loadingMore) && <p className="library-node-status" role="status">{t('Loading files…')}</p>}
        {paginated && page.error ? <>
          <p className="library-node-status torrent-error" role="alert">{page.error}</p>
          <button type="button" className="small secondary library-node-more" data-action="folder-retry" data-path={path} disabled={busy({ action: 'folder-retry', path })}>{t('Retry')}</button>
        </> : paginated && page.nextCursor && <button type="button" className="small secondary library-node-more" data-action="library-more" data-path={path} disabled={busy({ action: 'library-more', path })}>{t('Load more')}</button>}
      </>;
    }
    const rawItems = props.items(path);
    const items = rawItems.filter(file => !query || file.Name.toLowerCase().includes(query));
    const diskPaths = new Set(rawItems.map(file => file.Path ?? `${path}/${file.Name}`.replace(/^\//, '')));
    const unmatched = (props.unmatchedTorrentFiles?.(path, diskPaths) ?? [])
      .filter(info => !query || info.file.Path.toLowerCase().includes(query));
    const order = props.sort || 'name';
    const mergedChildren = unmatched.length === 0 ? null : [
      ...items.map(file => ({
        kind: 'disk' as const,
        name: file.Name,
        dir: !!file.Directory,
        size: Number(file.Size) || 0,
        modified: Date.parse(file.Modified || '') || 0,
        file,
      })),
      ...unmatched.map(info => ({
        kind: 'pending' as const,
        name: path && info.file.Path.startsWith(`${path}/`) ? info.file.Path.slice(path.length + 1) : info.file.Path,
        dir: false,
        size: Number(info.file.Size) || 0,
        modified: 0,
        info,
      })),
    ].sort((a, b) => {
      if (a.dir !== b.dir) return a.dir ? -1 : 1;
      if (order === 'size' && a.size !== b.size) return b.size - a.size;
      if (order === 'newest' && a.modified !== b.modified) return b.modified - a.modified;
      const cmp = naturalNameCollator.compare(a.name, b.name);
      return cmp !== 0 ? cmp : (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
    });
    return <>
      {mergedChildren ? mergedChildren.map(entry => entry.kind === 'disk' ?
        renderFileEntry(entry.file, path, depth) :
        renderPendingChildEntry(entry.info, path, depth)) :
        items.map(file => renderFileEntry(file, path, depth))}
      {paginated && page.loading && (!page.refreshing || page.loadingMore) && <p className="library-node-status" role="status">{t('Loading files…')}</p>}
      {paginated && page.error ? <>
        <p className="library-node-status torrent-error" role="alert">{page.error}</p>
        <button type="button" className="small secondary library-node-more" data-action="folder-retry" data-path={path} disabled={busy({ action: 'folder-retry', path })}>{t('Retry')}</button>
      </> : paginated && page.nextCursor && <button type="button" className="small secondary library-node-more" data-action="library-more" data-path={path} disabled={busy({ action: 'library-more', path })}>{t('Load more')}</button>}
      {depth > 0 && !(paginated && ((page.loading && !page.refreshing) || page.error || (!page.loaded && !page.refreshing))) && !rawItems.length && !unmatched.length && <p className="library-node-status">{t('Empty folder')}</p>}
    </>;
  }
  return folder(props.path);
}
