import { t } from './i18n';
import { actionIcon, type ActionIcon } from './icons';
import { bytes, clamp, etaLabel, fileComplete, isMedia, torrentStatus, torrentStatusCode } from './utils';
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
function Action({ label, icon, action, hash, path, disabled, ready, primary = false }: {
  label: string; icon: ActionIcon; action: string; hash?: string; path?: string;
  disabled: boolean; ready?: boolean; primary?: boolean;
}) {
  return <button type="button" className={`row-action-icon ${icon === 'delete' ? 'danger' : primary ? 'primary' : ''}`}
    title={ready === false ? t('Available after downloading and verification finish.') : label}
    aria-label={label} disabled={disabled} data-action={action} data-key={`action:${action}`}
    data-hash={hash} data-path={path} data-ready={ready == null ? undefined : String(ready)}>{actionIcon(icon)}</button>;
}
export function Transfers({ torrents, config, expanded, selections, files, fileStates, busy, onSelection }: Props) {
  return <>{torrents.map(([key, torrent]) => {
    const hash = torrent.InfoHash || key;
    const fileState = fileStates.get(hash), torrentFiles = files(hash, torrent);
    const selection = selections.get(hash) ?? new Set<string>();
    const selectedTarget = Number(torrent.SelectedSize) > 0 && Number(torrent.SelectedSize) < Number(torrent.Size);
    const unknownSize = !torrent.Loaded || ['metadata', 'review-metadata'].includes(torrent.Status || '');
    const progress = unknownSize || (torrent.Status === 'waiting' && !torrent.SelectedSize) ? 0 : selectedTarget ?
      clamp(Number(torrent.SelectedDownloaded) / Number(torrent.SelectedSize) * 100) : clamp(torrent.Percent);
    const status = torrentStatusCode(torrent, config);
    const complete = ['complete', 'selected-complete', 'seeding'].includes(status);
    const retryable = !!torrent.Error || torrent.Status === 'error';
    const fileCount = torrent.FileCount ?? torrent.Files?.length ?? torrentFiles.length;
    const selectedSize = torrentFiles.reduce((size, file) => size + (selection.has(file.Path) ? Number(file.Size) || 0 : 0), 0);
    const smallButton = (label: string, action: string, style = 'small secondary', disabled = false) =>
      <button type="button" className={style} data-action={action} data-hash={hash} disabled={disabled || busy({ hash, action })}>{label}</button>;
    return <article key={hash} data-key={hash}>
      <div className="row">
        <div className="row-icon" data-status={status} aria-hidden="true">{complete ? '✓' : status === 'error' ? '!' : status === 'paused' ? 'Ⅱ' : status === 'downloading' ? '↓' : '…'}</div>
        <div className="row-main">
          <span className="row-title">{torrent.Name || hash}</span>
          <div className="row-meta">
            <span className="status-pill" data-status={status}>{torrentStatus(torrent, config)}</span>
            <span>{unknownSize ? t('Size unknown') : `${bytes(selectedTarget ? torrent.SelectedDownloaded : torrent.Downloaded)} / ${bytes(selectedTarget ? torrent.SelectedSize : torrent.Size)}${selectedTarget ? t(' selected') : ''}`}</span>
            {!unknownSize && <span>{progress.toFixed(1)}%</span>}
            <span>↓ {bytes(torrent.DownloadRate)}/s</span>
            {torrent.UploadRate != null && <span>↑ {bytes(torrent.UploadRate)}/s</span>}
            {torrent.Uploaded != null && <span>{t`${bytes(torrent.Uploaded)} uploaded`}</span>}
            {(torrent.ActivePeers != null || torrent.TotalPeers != null) && <span>{t`${torrent.ActivePeers ?? '—'} / ${torrent.TotalPeers ?? '—'} peers`}</span>}
            {(['downloading', 'waiting', 'metadata', 'queued'].includes(torrent.Status || '') || (!torrent.Status && torrent.Started && progress < 100)) && <span>{etaLabel(torrent.ETASeconds)}</span>}
          </div>
          <progress max={100} value={progress} aria-label={t`${torrent.Name || t('Torrent')} progress`} />
          {torrent.Error && <p className="torrent-error" role="alert" data-key="torrent-error">{torrent.Error}</p>}
        </div>
        <div className="row-actions">
          {torrent.Review ? fileState?.error && <Action label={t('Retry file list')} icon="retry" action="review-open" hash={hash} primary disabled={busy({ hash })} /> :
            <Action label={retryable ? t('Retry') : torrent.Started ? t('Pause') : t('Resume')} icon={retryable ? 'retry' : torrent.Started ? 'pause' : 'resume'} action="torrent-toggle" hash={hash} primary disabled={busy({ hash })} />}
          <Action label={torrent.Review ? t('Cancel review') : t('Remove')} icon="delete" action="torrent-delete" hash={hash} disabled={busy({ hash })} />
        </div>
      </div>
      <details className="torrent-files" open={expanded.has(hash)}>
        <summary>{!torrent.Loaded ? t('Getting file list…') : t`${fileCount} file${fileCount === 1 ? '' : 's'}`}</summary>
        {expanded.has(hash) && fileState?.loading && !fileState.loaded && !fileState.error && <p className="muted" role="status" data-key="files-loading">{t('Loading files…')}</p>}
        {expanded.has(hash) && fileState?.error && <p className="torrent-error" role="alert" data-key="files-error">{fileState.error}</p>}
        {torrent.Review && torrentFiles.length > 0 && <div className="review-actions" data-key="review-actions" aria-busy={busy({ hash })}>
          <span className="muted">{t`${selection.size} of ${torrentFiles.length} selected · ${bytes(selectedSize)}`}</span>
          <div className="review-selection-actions">{smallButton(t('Select all'), 'review-all')}{smallButton(t('Clear'), 'review-none')}</div>
          <div className="review-submit-actions">{smallButton(t('Cancel review'), 'torrent-delete')}{smallButton(t('Download selected'), 'review-confirm', 'small primary', selection.size === 0)}</div>
        </div>}
        {(expanded.has(hash) ? torrentFiles : []).map(file => <div key={file.Path} className="torrent-file" data-key={`file:${file.Path}`}>
          {torrent.Review ? <label className="torrent-file-select">
            <input type="checkbox" className="review-file-checkbox" data-hash={hash} data-path={file.Path} disabled={busy({ hash })}
              checked={selection.has(file.Path)} onChange={event => onSelection(hash, file.Path, event.target.checked)} />
            <span>{file.Path}</span>
          </label> : <span>{file.Path}</span>}
          <div><span className="muted">{clamp(file.Percent).toFixed(0)}% · {bytes(file.Size)}</span>
            {!torrent.Review && <button type="button" className="small" data-action="file-toggle" data-hash={hash} data-path={file.Path} disabled={busy({ hash })}>{file.Started ? t('Stop') : t('Start')}</button>}
            {isMedia(file.Path) && <Action label={fileComplete(file) ? t('Play') : t('Not ready')} icon="play" action="play" path={file.Path} ready={fileComplete(file)} disabled={!fileComplete(file) || busy({ action: 'play', path: file.Path })} />}
          </div>
        </div>)}
      </details>
    </article>;
  })}</>;
}
