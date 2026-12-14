import { memo } from 'react';
import { t } from './i18n';
import { actionIcon, type ActionIcon } from './icons';
import { awaitingArchive, bytes, canSeedTransfer, clamp, downloadFinished, etaLabel, fileComplete, isMedia, protocolBadgeLabel, torrentStatus, torrentStatusCode } from './utils';
import type { Configuration, Torrent, TorrentFile } from './types';

interface Props {
  torrents: [string, Torrent][];
  config: Configuration;
  expanded: Set<string>;
  selections: Map<string, Set<string>>;
  files: (hash: string, torrent: Torrent) => TorrentFile[];
  fileStates: Map<string, { error: string; loading: boolean; loaded: boolean }>;
  busy: (data: { action?: string; hash?: string; path?: string }) => boolean;
  onSelection: (hash: string, path: string, selected: boolean) => void;
}
export function TransferAction({ label, icon, action, hash, path, disabled, ready, primary = false }: {
  label: string; icon: ActionIcon; action: string; hash?: string; path?: string;
  disabled: boolean; ready?: boolean; primary?: boolean;
}) {
  return <button type="button" className={`row-action-icon ${icon === 'delete' ? 'danger' : primary ? 'primary' : ''}`}
    title={ready === false ? t('Available after downloading and verification finish.') : label}
    aria-label={label} disabled={disabled} data-action={action} data-key={`action:${action}`}
    data-hash={hash} data-path={path} data-ready={ready == null ? undefined : String(ready)}>{actionIcon(icon)}</button>;
}
export const TransferFileRow = memo(function TransferFileRow({ hash, path, size, percent, started, ready, review, archiveOnly, selected, disabled, playDisabled, onSelection }: {
  hash: string; path: string; size: number; percent?: number; started?: boolean;
  ready: boolean; review: boolean; archiveOnly: boolean; selected: boolean; disabled: boolean; playDisabled: boolean;
  onSelection: Props['onSelection'];
}) {
  return <div className="torrent-file" data-key={`file:${path}`}>
    {review ? <label className="torrent-file-select">
      <input type="checkbox" className="review-file-checkbox" data-hash={hash} data-path={path} disabled={disabled}
        checked={selected} onChange={event => onSelection(hash, path, event.target.checked)} />
      <span>{path}</span>
    </label> : <span>{path}</span>}
    <div><span className="muted">{!ready && Number(size) <= 0 ? t('Size unknown') : `${clamp(percent).toFixed(0)}% · ${bytes(size)}`}</span>
      {!review && !archiveOnly && !ready && <TransferAction label={started ? t('Stop') : t('Start')} icon={started ? 'pause' : 'resume'} action="file-toggle" hash={hash} path={path} disabled={disabled} />}
      {!review && !archiveOnly && !ready && isMedia(path) && started !== false &&
        <TransferAction label={t('Stream now')} icon="play" action="stream" path={path} primary disabled={playDisabled} />}
      {isMedia(path) && (ready || review || archiveOnly || started === false) &&
        <TransferAction label={ready ? t('Play') : t('Not ready')} icon="play" action="play" path={path} ready={ready} disabled={!ready || playDisabled} />}
    </div>
  </div>;
});

export function Transfers({ torrents, config, expanded, selections, files, fileStates, busy, onSelection }: Props) {
  return <>{torrents.map(([key, torrent]) => {
    const hash = torrent.InfoHash || key;
    const fileState = fileStates.get(hash), torrentFiles = files(hash, torrent);
    const selection = selections.get(hash) ?? new Set<string>();
    const selectedTarget = Number(torrent.SelectedSize) > 0 && Number(torrent.SelectedSize) < Number(torrent.Size);
    const finished = downloadFinished(torrent);
    const targetBytes = selectedTarget ? torrent.SelectedSize : torrent.Size;
    const downloadedBytes = selectedTarget ? torrent.SelectedDownloaded : torrent.Downloaded;
    const unknownSize = !torrent.Loaded || ['metadata', 'review-metadata'].includes(torrent.Status || '') || (!finished && Number(targetBytes) <= 0);
    const progress = unknownSize || (torrent.Status === 'waiting' && !torrent.SelectedSize) ? 0 : selectedTarget ?
      clamp(Number(torrent.SelectedDownloaded) / Number(torrent.SelectedSize) * 100) : clamp(torrent.Percent);
    const status = torrentStatusCode(torrent, config);
    const archiveOnly = awaitingArchive(torrent);
    const complete = finished || ['complete', 'selected-complete', 'seeding'].includes(status);
    const retryable = !!torrent.Error || torrent.Status === 'error';
    const fileCount = torrent.FileCount ?? torrent.Files?.length ?? torrentFiles.length;
    const selectedSize = torrentFiles.reduce((size, file) => size + (selection.has(file.Path) ? Number(file.Size) || 0 : 0), 0);
    const isHTTP = torrent.Protocol === 'http';
    const canSeed = canSeedTransfer(torrent, config);
    const protoBadge = protocolBadgeLabel(torrent.Protocol);
    const showToggle = !archiveOnly && (!finished || canSeed || retryable);
    const smallButton = (label: string, action: string, style = 'small secondary', disabled = false) =>
      <button type="button" className={style} data-action={action} data-hash={hash} disabled={disabled || busy({ hash, action })}>{label}</button>;
    return <article key={hash} data-key={hash} className={finished ? 'transfer-finished' : undefined}>
      <div className="row">
        <div className="row-icon" data-status={status} aria-hidden="true">{complete ? '✓' : status === 'error' || status === 'archive-error' ? '!' : status === 'paused' ? 'Ⅱ' : status === 'downloading' ? '↓' : '…'}</div>
        <div className="row-main">
          <span className="row-title">{torrent.Name || hash}</span>
          <div className="row-meta">
            <span className="status-pill" data-status={status}>{torrentStatus(torrent, config)}</span>
            {protoBadge && <span className="badge" data-protocol={torrent.Protocol}>{protoBadge}</span>}
            <span>{unknownSize ? (Number(downloadedBytes) > 0 ? bytes(downloadedBytes) : t('Size unknown')) : finished && Number(targetBytes) > 0 ?
              `${bytes(targetBytes)}${selectedTarget ? t(' selected') : ''}` :
              `${bytes(downloadedBytes)} / ${bytes(targetBytes)}${selectedTarget ? t(' selected') : ''}`}</span>
            {!unknownSize && !finished && <span>{progress.toFixed(1)}%</span>}
            {((!finished && status === 'downloading') || Number(torrent.DownloadRate) > 0) && <span>↓ {bytes(torrent.DownloadRate)}/s</span>}
            {Number(torrent.UploadRate) > 0 && <span>↑ {bytes(torrent.UploadRate)}/s</span>}
            {Number(torrent.Uploaded) > 0 && <span>{t`${bytes(torrent.Uploaded)} uploaded`}</span>}
            {!isHTTP && (torrent.ActivePeers != null || torrent.TotalPeers != null) && (!finished || (!!torrent.Started && canSeed)) && <span>{t`${torrent.ActivePeers ?? '—'} / ${torrent.TotalPeers ?? '—'} peers`}</span>}
            {!archiveOnly && !finished && (['downloading', 'waiting', 'metadata', 'queued'].includes(torrent.Status || '') || (!torrent.Status && torrent.Started && progress < 100)) && <span>{etaLabel(torrent.ETASeconds)}</span>}
          </div>
          {!finished && <progress max={100} value={unknownSize && Number(downloadedBytes) > 0 ? undefined : progress} aria-label={t`${torrent.Name || t('Torrent')} progress`} />}
          {torrent.Error && <p className="torrent-error" role="alert" data-key="torrent-error">{torrent.Error}</p>}
          {archiveOnly && torrent.ArchiveError && torrent.ArchiveError !== torrent.Error &&
            <p className="torrent-error" role="alert" data-key="archive-error">{torrent.ArchiveError}</p>}
        </div>
        <div className="row-actions">
          {!finished && !archiveOnly && !torrent.Review && torrent.Loaded && torrent.Started &&
            <TransferAction label={t('Stream now')} icon="play" action="torrent-stream" hash={hash} primary disabled={busy({ hash })} />}
          {!finished && !archiveOnly && !torrent.Review && (retryable || status === 'metadata' || (torrent.StallCount ?? 0) > 0) &&
            <TransferAction label={t('Swap source')} icon="retry" action="torrent-replace-source" hash={hash} disabled={busy({ hash })} />}
          {finished && !archiveOnly && <TransferAction label={t('Open in File manager')} icon="folder" action="torrent-open-files" hash={hash} primary disabled={busy({ hash })} />}
          {!archiveOnly && (torrent.Review ? fileState?.error && <TransferAction label={t('Retry file list')} icon="retry" action="review-open" hash={hash} primary disabled={busy({ hash })} /> :
            showToggle && <TransferAction label={retryable ? t('Retry') : torrent.Started ? t('Pause') : t('Resume')} icon={retryable ? 'retry' : torrent.Started ? 'pause' : 'resume'} action="torrent-toggle" hash={hash} primary={!finished} disabled={busy({ hash })} />)}
          <TransferAction label={torrent.Review || !finished ? t('Cancel download') : canSeed ? t('Stop seeding') : t('Remove download task')} icon="delete" action="torrent-delete" hash={hash} disabled={busy({ hash })} />
        </div>
      </div>
      <details className="torrent-files" data-hash={hash} open={expanded.has(hash)}>
        <summary>{!torrent.Loaded ? t('Getting file list…') : t`${fileCount} file${fileCount === 1 ? '' : 's'}`}</summary>
        {expanded.has(hash) && fileState?.loading && !fileState.loaded && !fileState.error && <p className="muted" role="status" data-key="files-loading">{t('Loading files…')}</p>}
        {expanded.has(hash) && fileState?.error && <p className="torrent-error" role="alert" data-key="files-error">{fileState.error}</p>}
        {torrent.Review && torrentFiles.length > 0 && <div className="review-actions" data-key="review-actions" aria-busy={busy({ hash })}>
          <span className="muted">{t`${selection.size} of ${torrentFiles.length} selected · ${bytes(selectedSize)}`}</span>
          <div className="review-selection-actions">{smallButton(t('Select all'), 'review-all')}{smallButton(t('Clear'), 'review-none')}</div>
          <div className="review-submit-actions">{smallButton(t('Cancel download'), 'torrent-delete')}{smallButton(t('Download selected'), 'review-confirm', 'small primary', selection.size === 0)}</div>
        </div>}
        {(expanded.has(hash) ? torrentFiles : []).map(file => <TransferFileRow key={file.Path} hash={hash}
          path={file.Path} size={file.Size} percent={file.Percent} started={file.Started} ready={fileComplete(file)}
          review={!!torrent.Review} archiveOnly={archiveOnly} selected={selection.has(file.Path)} disabled={busy({ hash })}
          playDisabled={busy({ action: 'play', path: file.Path }) || busy({ action: 'stream', path: file.Path })} onSelection={onSelection} />)}
      </details>
    </article>;
  })}</>;
}
