import { t } from './i18n';
import type { SelectHTMLAttributes } from 'react';
import { LanguageSwitch, SwitchField } from './controls';
import { actionIcon, brandMark } from './icons';
import { Diagnostics } from './Diagnostics';

function Select(props: SelectHTMLAttributes<HTMLSelectElement>) {
  return <span className="custom-select"><select {...props} /></span>;
}

export function AppShell() {
  return <>
  <div id="startup-error" />
  <a className="skip-link" href="#main">{t("Skip to content")}</a>
  <header className="app-header">
    <div className="header-inner">
      <div className="brand">
        <a className="brand-mark-link" href="/" tabIndex={-1} aria-hidden="true">
          <span className="brand-mark">{brandMark()}</span>
        </a>
        <a id="instance-title" className="instance-title" href="/" aria-label={t("Cloud Torrent home")}>{t("Cloud Torrent")}</a>
      </div>
      <nav className="main-nav" aria-label={t("Main navigation")}>
        <button className="nav active" data-view="movies" aria-current="page" aria-label={t("Movies & TV")}><span className="nav-icon">{actionIcon('browse')}</span><span className="nav-label">{t("Movies & TV")}</span><span className="nav-label-compact" aria-hidden="true">{t("Discover")}</span></button>
        <button className="nav" data-view="discover" aria-label={t("Resource search")}><span className="nav-icon">{actionIcon('search')}</span><span className="nav-label">{t("Resource search")}</span><span className="nav-label-compact" aria-hidden="true">{t("Search")}</span></button>
        <button className="nav" data-view="library" aria-label={t("Downloads")}><span className="nav-icon">{actionIcon('download')}</span><span className="nav-label">{t("Downloads")}</span><span className="nav-label-compact" aria-hidden="true">{t("Downloads")}</span><span id="nav-download-badge" className="nav-badge" aria-hidden="true" hidden>0</span></button>
        <button className="nav" data-view="media" aria-label={t("Media library")}><span className="nav-icon">{actionIcon('library')}</span><span className="nav-label">{t("Media library")}</span><span className="nav-label-compact" aria-hidden="true">{t("Library")}</span></button>
      </nav>
      <div className="header-actions">
        <button id="cmdk-trigger" type="button" className="icon-button cmdk-trigger-desktop" aria-label={t("Quick command palette")} title={t("Quick command palette (Ctrl+K)")}>{actionIcon('search')}</button>
        <button id="profile-switcher-btn" type="button" className="icon-button profile-trigger" popoverTarget="profile-switcher-menu"
          aria-label={t("Switch family profile")} title={t("Switch family profile")} aria-haspopup="menu">
          <span id="profile-switcher-avatar" aria-hidden="true">🎬</span>
        </button>
        <button id="instance-status-toggle" type="button" className="icon-button status-trigger" popoverTarget="instance-status"
          aria-label={t("Server status")} title={t("Server status")} aria-expanded="false" aria-controls="instance-status">
          <span id="instance-status-dot" className="status-dot" aria-hidden="true" />
          {actionIcon('activity')}
        </button>
        <LanguageSwitch />
        <button id="settings-button" className="icon-button" aria-label={t("Settings")} aria-controls="settings-dialog" title={t("Settings")}>{actionIcon('preferences')}</button>
      </div>
    </div>
  </header>
  <div id="profile-switcher-menu" className="profile-switcher-popover" popover="auto" role="menu" aria-label={t("Switch family profile")} />
  <div id="command-palette-root" />
  <section id="instance-status" className="instance-status-panel" popover="auto" aria-labelledby="instance-status-title">
    <div className="instance-status-heading">
      <h2 id="instance-status-title">{t("Server status")}</h2>
      <button id="instance-status-close" type="button" className="icon-button" aria-label={t("Close server status")} title={t("Close")}>{actionIcon('close')}</button>
    </div>
    <div className="instance-connection">
      <span id="connection" className="connection" role="status">{t("Connecting…")}</span>
      <button id="retry" className="small" hidden>{t("Retry")}</button>
      <span id="rate-cap" className="badge" hidden>{t("Speed limited")}</span>
      <button id="instance-network-refresh" type="button" className="small secondary">{t("Refresh network")}</button>
    </div>
    <dl>
      <dt>{t("Version")}</dt><dd id="version">{t("Cloud Torrent")}</dd>
      <dt>{t("Runtime environment")}</dt><dd id="system-details"></dd>
      <dt>{t("CPU")}</dt><dd id="stat-cpu">—</dd>
      <dt>{t("Memory")}</dt><dd id="stat-memory">—</dd>
      <dt>{t("Download speed")}</dt><dd id="instance-download-speed">—</dd>
      <dt>{t("Active downloads")}</dt><dd id="instance-active-downloads">—</dd>
      <dt>{t("Free space")}</dt><dd id="instance-free-space">—</dd>
      <dt>{t("BT DHT")}</dt><dd id="instance-p2p-bt">—</dd>
      <dt>{t("KAD network")}</dt><dd id="instance-p2p-kad">—</dd>
      <dt>{t("eD2K servers")}</dt><dd id="instance-p2p-ed2k">—</dd>
      <dt>{t("Speed schedule")}</dt><dd id="instance-rate-schedule">—</dd>
    </dl>
  </section>

  <main id="main" tabIndex={-1} aria-labelledby="page-title">
    <h1 id="page-title" className="sr-only">{t("Movies & TV")}</h1>
    <div id="notice" role="status" aria-atomic="true" className="notice" hidden><span></span><button type="button" className="icon-button small secondary" aria-label={t("Dismiss notification")} title={t("Close")}>{actionIcon('close')}</button></div>
    <div id="health-warning" role="status" className="inline-alert warning" hidden></div>

    <dialog id="confirm-dialog" className="confirm-dialog" aria-labelledby="confirm-title" aria-describedby="confirm-message">
      <h2 id="confirm-title">{t("Confirm action")}</h2>
      <p id="confirm-message"></p>
      <p id="confirm-error" className="dialog-error" role="alert" hidden></p>
      <div className="confirm-actions"><button id="confirm-cancel" type="button" autoFocus>{t("Cancel")}</button><button id="confirm-secondary" className="secondary" type="button" hidden>{t("Keep incomplete files")}</button><button id="confirm-delete" className="danger" type="button">{t("Delete")}</button></div>
    </dialog>

    <dialog id="prompt-dialog" className="confirm-dialog prompt-dialog" aria-labelledby="prompt-title">
      <form id="prompt-form">
        <h2 id="prompt-title"></h2>
        <p id="prompt-message" className="muted" hidden></p>
        <input id="prompt-input" type="text" maxLength={200} />
        <p id="prompt-error" className="torrent-error" role="alert" hidden></p>
        <div className="panel-actions">
          <button id="prompt-cancel" type="button" className="secondary">{t("Cancel")}</button>
          <button id="prompt-submit" type="submit" className="primary">{t("Confirm")}</button>
        </div>
      </form>
    </dialog>

    <section id="settings-dialog" className="inline-panel panel settings-panel settings-page" aria-labelledby="settings-title" hidden>
      <div className="panel-heading settings-page-heading">
        <div>
          <h2 id="settings-title">{t("Settings")}</h2>
          <p>{t("Storage, API keys, torrent indexers, playback and automation.")}</p>
        </div>
        <button type="button" className="text-button" data-close aria-label={t("Back from settings")}><span aria-hidden="true">←</span>{t("Back")}</button>
      </div>
      <details id="settings-overview-strip" className="settings-overview-disclosure" aria-label={t("Server overview")}>
        <summary className="settings-overview-summary">
          <span className="settings-overview-summary-label">{t("Server overview")}</span>
          <span id="settings-kpi-summary" className="muted">—</span>
        </summary>
        <div className="settings-overview-strip">
          <div><span>{t("Status")}</span><strong id="settings-kpi-status">—</strong></div>
          <div><span>{t("Free space")}</span><strong id="settings-kpi-disk">—</strong></div>
          <div><span>{t("Active downloads")}</span><strong id="settings-kpi-active">—</strong></div>
          <div><span>{t("Speed cap")}</span><strong id="settings-kpi-limit">—</strong></div>
        </div>
      </details>
      <div className="settings-layout">
        <aside className="settings-sidebar" aria-label={t("Settings navigation")}>
          <label className="settings-search-box">
            <span className="sr-only">{t("Search settings")}</span>
            <input id="settings-search" type="search" placeholder={t("Search settings…")} />
          </label>
          <div id="settings-tabs" className="settings-tabs" role="tablist" aria-label={t("Settings sections")}>
            <div className="settings-nav-group-label">{t("Downloads & storage")}</div>
            <button id="settings-tab-general" type="button" role="tab" className="small active" data-settings-tab="general" data-keywords="storage downloads folder limit speed concurrency port encryption seeding" aria-selected="true" tabIndex={0} aria-controls="settings-panel-general">{t("Storage & downloads")}</button>
            <button id="settings-tab-storage" type="button" role="tab" className="small" data-settings-tab="storage" data-keywords="disk guardian cleanup space junk sample empty folder subtitle enrich" aria-selected="false" tabIndex={-1} aria-controls="settings-integrations-root">{t("Disk guardian & cleanup")}</button>
            <div className="settings-nav-group-label">{t("Media & automation")}</div>
            <button id="settings-tab-playback" type="button" role="tab" className="small" data-settings-tab="playback" data-keywords="playback transcode gpu hardware hdr automation subscriptions notifications telegram schedule rate limit" aria-selected="false" tabIndex={-1} aria-controls="settings-integrations-root">{t("Playback & automation")}</button>
            <button id="settings-tab-providers" type="button" role="tab" className="small" data-settings-tab="providers" data-keywords="api key tmdb omdb opensubtitles metadata proxy socks5" aria-selected="false" tabIndex={-1} aria-controls="settings-integrations-root">{t("API keys & metadata")}</button>
            <button id="settings-tab-indexers" type="button" role="tab" className="small" data-settings-tab="indexers" data-keywords="torrent indexer mirror rss torznab ed2k tracker" aria-selected="false" tabIndex={-1} aria-controls="settings-integrations-root">{t("Torrent indexers")}</button>
            <div className="settings-nav-group-label">{t("Devices & access")}</div>
            <button id="settings-tab-ecosystem" type="button" role="tab" className="small" data-settings-tab="ecosystem" data-keywords="mobile qr pairing lan bookmarklet telegram trakt douban csv sync fleet node" aria-selected="false" tabIndex={-1} aria-controls="settings-integrations-root">{t("Devices, sync & fleet")}</button>
            <button id="settings-tab-security" type="button" role="tab" className="small" data-settings-tab="security" data-keywords="family profile pin admin viewer kid audit log logout session" aria-selected="false" tabIndex={-1} aria-controls="settings-integrations-root">{t("Profiles, security & system")}</button>
          </div>
        </aside>
        <div className="settings-content">
      <div id="settings-panel-general" role="tabpanel" aria-labelledby="settings-tab-general">
        <form id="settings-form">
          <div className="settings-card">
            <h3>{t("Storage & media library")}</h3>
            <p className="muted">{t("Use separate absolute folders for configuration, downloads and media.")}</p>
            <div className="settings-grid">
              <label htmlFor="config-directory">{t("Server download folder")}<input id="config-directory" name="DownloadDirectory" required /></label>
              <label htmlFor="config-storage-directory"><span>{t("Configuration folder")}</span><small aria-hidden="true">{t(" · read-only")}</small><input id="config-storage-directory" className="readonly-input" readOnly aria-describedby="config-storage-help" /></label>
            </div>
            <p id="config-storage-help" className="muted">{t("The configuration folder is set at startup with --config-path. Changing a storage path does not move existing files.")}</p>
            <h3 id="media-storage-title">{t("Library folders")}</h3>
            <p id="media-storage-help" className="muted">{t("Destination folders for organized Movies, TV Series and Music imports.")}</p>
            <div id="media-directory-settings" role="group" aria-labelledby="media-storage-title" aria-describedby="media-storage-help media-storage-safety" />
            <p id="media-storage-safety" className="muted">{t("Use non-overlapping absolute paths outside configuration and downloads. Removing a location does not delete files.")}</p>
          </div>
          <div className="settings-card">
            <h3>{t("Downloads & queue")}</h3>
            <div className="settings-grid">
              <label htmlFor="config-download-limit"><span>{t("Download limit (KiB/s)")}</span><small aria-hidden="true">{t(" · 0 is unlimited")}</small><input id="config-download-limit" name="DownloadRateLimit" type="number" min="0" max="1073741824" step="any" required /></label>
              <label htmlFor="config-upload-limit"><span>{t("Upload limit (KiB/s)")}</span><small aria-hidden="true">{t(" · 0 is unlimited")}</small><input id="config-upload-limit" name="UploadRateLimit" type="number" min="0" max="1073741824" step="any" required /></label>
              <label htmlFor="config-active-limit"><span>{t("Maximum simultaneous downloads")}</span><small aria-hidden="true">{t(" · 0 is unlimited")}</small><input id="config-active-limit" name="MaxActiveDownloads" type="number" min="0" max="10000" step="1" required /></label>
              <label htmlFor="config-retention"><span>{t("Retain completed torrent records (hours)")}</span><small aria-hidden="true">{t(" · 0 completes automatically unless seeding")}</small><input id="config-retention" name="CompletedRetentionHours" type="number" min="0" max="87600" step="1" required /></label>
            </div>
            <p id="rate-help" className="muted">{t("Limits affect BitTorrent traffic only. Completed download tasks finish automatically while keeping files unless retention or seeding is enabled.")}</p>
            <div className="settings-checks">
              <SwitchField name="AutoStart">{t("Start new torrents automatically")}</SwitchField>
              <SwitchField name="EnableUpload">{t("Upload to peers")}</SwitchField>
              <SwitchField name="EnableSeeding">{t("Keep seeding completed torrents")}</SwitchField>
            </div>
          </div>
          <details className="settings-disclosure-card">
            <summary>
              <div className="settings-disclosure-title">
                <strong>{t("Automation, seeding & disk protection")}</strong>
                <span className="muted">{t("Auto-import, Chinese subtitles, dead-source swap, disk low-water circuit breaker & seeding")}</span>
              </div>
              <span className="badge">{t("3 options")}</span>
            </summary>
            <div className="settings-disclosure-body">
              <div className="settings-grid">
                <label htmlFor="config-disk-warn"><span>{t("Low disk space warning (GiB)")}</span><small aria-hidden="true">{t(" · default 10 GiB")}</small><input id="config-disk-warn" name="DiskLowWarningGiB" type="number" min="0" max="100000" step="1" /></label>
                <label htmlFor="config-disk-pause"><span>{t("Auto-pause downloads below free space (GiB)")}</span><small aria-hidden="true">{t(" · 0 disables")}</small><input id="config-disk-pause" name="DiskAutoPauseGiB" type="number" min="0" max="100000" step="1" /></label>
              </div>
              <div className="settings-checks">
                <SwitchField name="AutoImportCompleted">{t("Auto-import completed downloads with high-confidence names")}</SwitchField>
                <SwitchField name="AutoFetchSubtitles">{t("Auto-fetch Chinese subtitles after auto-import")}</SwitchField>
                <SwitchField name="AutoReplaceStalled">{t("Auto-swap dead or stalled torrents with healthier sources")}</SwitchField>
              </div>
            </div>
          </details>
          <details className="settings-disclosure-card settings-advanced">
            <summary>
              <div className="settings-disclosure-title">
                <strong>{t("Advanced connection settings")}</strong>
                <span className="muted">{t("Incoming P2P port and peer transport encryption")}</span>
              </div>
            </summary>
            <div className="settings-disclosure-body">
              <div className="settings-grid">
                <label htmlFor="config-port">{t("Incoming port")}<input id="config-port" name="IncomingPort" type="number" min="1" max="65535" required /></label>
              </div>
              <div className="settings-checks"><SwitchField name="DisableEncryption">{t("Disable peer encryption")}</SwitchField></div>
              <p className="muted">{t("Keep the defaults unless your network requires a change. Disabling encryption reduces privacy.")}</p>
            </div>
          </details>
          <div className="panel-actions settings-actions" hidden>
            <p id="settings-save-status" role="status" aria-live="polite"></p>
            <button type="button" data-close>{t("Discard changes")}</button><button className="primary" type="submit">{t("Save settings")}</button>
          </div>
        </form>
        <Diagnostics />
        <details className="metadata-credits">
          <summary>{t("Metadata credits")}</summary>
          <a href="https://www.themoviedb.org" target="_blank" rel="noopener noreferrer"><img src="/tmdb-logo.svg" width={74} height={53} alt="TMDB" /></a>
          <p>{t("This product uses the TMDB API but is not endorsed or certified by TMDB.")}</p>
          <p>{t("Chinese metadata uses TMDB, verified Bangumi subjects, Wikidata and Chinese Wikipedia. Availability varies by title.")}</p>
        </details>
      </div>
      <div id="settings-integrations-root" role="tabpanel" hidden />
        </div>
      </div>
    </section>

    <section id="add-dialog" className="quick-add" aria-label={t("Add a torrent")} hidden>
      <form id="add-form" className="quick-add-form">
        <label className="sr-only" htmlFor="torrent-source">{t("Magnet link or HTTP(S) torrent URL")}</label>
        <input id="torrent-source" placeholder={t("Magnet, eD2K, or HTTP(S) download link")} required />
        <button id="add-submit" className="primary" type="submit">{t("Add torrent")}</button>
        <label className="button upload-button">{t("Choose .torrent files")}<input id="torrent-upload" className="sr-only" type="file" accept=".torrent,application/x-bittorrent" multiple /></label>
        <label className="add-review-option"><input id="add-review" type="checkbox" aria-label={t("Choose files first")} />{t(" Select files before downloading")}</label>
        <div id="downloads-workbench-root" className="quick-add-tools-slot" />
      </form>
    </section>

    <div id="library-workspace" className="library-workspace" hidden>
      <section id="player-dialog" className="inline-panel player-panel" aria-labelledby="player-title" hidden>
        <div className="panel-heading player-heading">
          <div className="player-title-stack">
            <h2 id="player-title"></h2>
            <div id="player-badges" className="player-badges player-video-only" hidden></div>
          </div>
          <div className="player-heading-actions">
            <button id="player-quick-pip" className="player-overlay-button player-video-only player-quick-desktop" type="button" aria-label={t("Picture in Picture")} title={t("Picture in Picture")} hidden>{actionIcon('pip')}</button>
            <button id="player-close" className="player-overlay-button" type="button" aria-label={t("Close player")} title={t("Close player")}>{actionIcon('close')}</button>
          </div>
        </div>
        <div id="video-host" />
        <canvas id="player-ambilight" className="player-ambilight player-video-only" aria-hidden="true" hidden></canvas>
        <canvas id="player-bitmap-captions" className="player-bitmap-captions player-video-only" aria-hidden="true" hidden></canvas>
        <div id="player-secondary-captions" className="player-secondary-captions player-video-only" aria-live="off" hidden></div>
        <div id="player-action-feedback" className="player-action-feedback player-video-only" aria-hidden="true" hidden></div>
        <div id="player-hud" className="player-hud player-video-only" aria-hidden="true" hidden></div>
        <div id="player-nerd-stats" className="player-nerd-stats player-video-only" role="status" aria-label={t("Playback info")} hidden>
          <div className="player-nerd-stats-head">
            <strong>{t("Playback info")}</strong>
            <button id="player-nerd-stats-close" type="button" className="icon-button small" aria-label={t("Close")} title={t("Close")}>{actionIcon('close')}</button>
          </div>
          <dl id="player-nerd-stats-body"></dl>
        </div>
        <button id="player-skip-chapter" type="button" className="player-skip-chapter player-video-only" hidden></button>
        <div id="player-up-next" className="player-up-next player-video-only" role="region" aria-label={t("Up next")} hidden>
          <div className="player-up-next-copy">
            <span id="player-up-next-kicker" className="player-up-next-kicker">{t("Up next")}</span>
            <strong id="player-up-next-title"></strong>
            <div className="player-up-next-bar" aria-hidden="true"><span id="player-up-next-fill"></span></div>
          </div>
          <div className="player-up-next-actions">
            <button id="player-up-next-play" type="button" className="small primary">{actionIcon('play')}{t("Play next")}</button>
            <button id="player-up-next-dismiss" type="button" className="icon-button small secondary" aria-label={t("Dismiss")} title={t("Close")}>{actionIcon('close')}</button>
          </div>
        </div>
        <p id="player-status" role="status"></p>
        <button id="player-prev" className="player-tool-button player-transport-button" type="button" aria-label={t("Previous file")} title={t("Previous file")} hidden>{actionIcon('prevTrack')}</button>
        <button id="player-next" className="player-tool-button player-transport-button" type="button" aria-label={t("Next file")} title={t("Next file")} hidden>{actionIcon('nextTrack')}</button>
        <div id="player-tools" className="player-tools" role="group" aria-label={t("Playback controls")}>
          <div id="player-tracks" className="player-track-controls">
            <div id="player-audio-option" className="player-track-option" title={t("Audio track")}>
              <label className="sr-only" htmlFor="player-audio">{t("Audio")}</label>{actionIcon('audioTrack')}
              <Select id="player-audio" aria-label={t("Audio track")}><option value="">{t("Original audio")}</option></Select>
            </div>
            <div id="player-subtitle-option" className="player-track-option" title={t("Subtitles")}>
              <label className="sr-only" htmlFor="player-subtitle">{t("Subtitles")}</label>{actionIcon('captions')}
              <Select id="player-subtitle" aria-label={t("Subtitles")}><option value="">{t("Off")}</option></Select>
            </div>
          </div>
          <button id="player-studio-toggle" className="player-tool-button" type="button" aria-label={t("Playback settings")} title={t("Playback settings")} aria-expanded="false" aria-controls="player-studio">{actionIcon('studio')}</button>
        </div>
        <p id="player-keyboard-help" className="sr-only">{t("Space: play or pause. Arrow keys: seek or adjust volume. Comma and period step frames while paused. Bracket keys shift subtitle timing. F: fullscreen. Escape: close.")}</p>
        <div id="player-studio" className="player-shortcuts player-studio" role="region" aria-label={t("Playback settings")} tabIndex={-1} hidden>
          <div className="player-studio-chrome">
            <div className="player-shortcuts-heading">
              <h3>{t("Playback settings")}</h3>
              <div className="player-studio-header-actions">
                <button id="player-quick-skip-intro" type="button" className="icon-button player-studio-icon-btn player-video-only" aria-label={t("Skip intro (+85s)")} title={t("Skip intro (+85s)")} hidden>{actionIcon('skipForward')}</button>
                <button id="player-quick-airplay" type="button" className="icon-button player-studio-icon-btn player-video-only" aria-label={t("AirPlay")} title={t("AirPlay")} hidden>{actionIcon('airplay')}</button>
                <button id="player-compatible" type="button" className="icon-button player-studio-icon-btn" aria-label={t("Compatible playback")} title={t("Switch to compatible mode if picture or sound is missing")}>{actionIcon('compatible')}</button>
                <button id="player-quick-screenshot" type="button" className="icon-button player-studio-icon-btn player-video-only" aria-label={t("Capture frame")} title={t("Capture frame")}>{actionIcon('camera')}</button>
                <button id="player-stats-toggle" type="button" className="icon-button player-studio-icon-btn player-video-only" aria-label={t("Playback info")} title={t("Playback info (Shift+D)")} aria-pressed="false">{actionIcon('activity')}</button>
                <a id="player-download" className="button icon-button player-studio-icon-btn" download aria-label={t("Save original to device")} title={t("Save original to device")}>{actionIcon('download')}</a>
                <button id="player-shortcuts-toggle" type="button" className="icon-button player-studio-icon-btn" aria-label={t("Keyboard shortcuts")} title={t("Keyboard shortcuts (?)")} aria-expanded="false" aria-controls="player-shortcuts">{actionIcon('help')}</button>
                <button id="player-studio-close" type="button" className="icon-button player-studio-icon-btn" aria-label={t("Close")} title={t("Close")}>{actionIcon('close')}</button>
              </div>
            </div>
            <div className="player-studio-tabs" role="tablist" aria-label={t("Studio sections")}>
              <button id="player-studio-tab-stream" type="button" role="tab" className="small active player-video-only" data-studio-tab="stream" aria-selected="true">{actionIcon('picture')}<span>{t("Picture")}</span></button>
              <button id="player-studio-tab-audio" type="button" role="tab" className="small" data-studio-tab="audio" aria-selected="false">{actionIcon('audio')}<span>{t("Sound")}</span></button>
              <button id="player-studio-tab-subtitles" type="button" role="tab" className="small player-video-only" data-studio-tab="subtitles" aria-selected="false">{actionIcon('captions')}<span>{t("Subtitles")}</span></button>
              <button id="player-studio-tab-chapters" type="button" role="tab" className="small player-video-only" data-studio-tab="chapters" aria-selected="false">{actionIcon('bookmark')}<span>{t("Chapters")}</span></button>
            </div>
          </div>
          <div className="player-studio-body">
          <div id="player-studio-panel-stream" className="player-studio-panel">
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Video quality")}</span>
              <div id="player-quality-group" className="player-pill-group" role="group" aria-label={t("Video quality")}>
                <button type="button" className="small active" data-quality="0" aria-pressed="true">{t("Original")}</button>
                <button type="button" className="small" data-quality="1080" aria-pressed="false">{t("1080p HD")}</button>
                <button type="button" className="small" data-quality="720" aria-pressed="false">{t("720p")}</button>
                <button type="button" className="small" data-quality="480" aria-pressed="false">{t("480p Saver")}</button>
              </div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Picture style")}</span>
              <div id="player-picture-group" className="player-pill-group" role="group" aria-label={t("Picture style")}>
                <button type="button" className="small active" data-picture="standard" aria-pressed="true">{t("Standard")}</button>
                <button type="button" className="small" data-picture="warm" aria-pressed="false">{t("Cinema warm")}</button>
                <button type="button" className="small" data-picture="vivid" aria-pressed="false">{t("Vivid")}</button>
                <button type="button" className="small" data-picture="night" aria-pressed="false">{t("Night comfort")}</button>
              </div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Aspect & framing")}</span>
              <div id="player-aspect-group" className="player-pill-group" role="group" aria-label={t("Aspect & framing")}>
                <button type="button" className="small active" data-aspect="contain" aria-pressed="true">{t("Fit")}</button>
                <button type="button" className="small" data-aspect="cover" aria-pressed="false">{t("Fill crop")}</button>
                <button type="button" className="small" data-aspect="16:9" aria-pressed="false">16:9</button>
                <button type="button" className="small" data-aspect="21:9" aria-pressed="false">21:9</button>
                <button type="button" className="small" data-aspect="4:3" aria-pressed="false">4:3</button>
              </div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("After playback")}</span>
              <div id="player-end-mode-group" className="player-pill-group" role="group" aria-label={t("After playback")}>
                <button type="button" className="small active" data-end-mode="next" aria-pressed="true">{t("Auto-play next")}</button>
                <button type="button" className="small" data-end-mode="loop" aria-pressed="false">{t("Loop video")}</button>
                <button type="button" className="small" data-end-mode="pause" aria-pressed="false">{t("Pause at end")}</button>
              </div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Sleep timer")}</span>
              <div id="player-sleep-group" className="player-pill-group" role="group" aria-label={t("Sleep timer")}>
                <button type="button" className="small active" data-sleep="0" aria-pressed="true">{t("Off")}</button>
                <button type="button" className="small" data-sleep="15" aria-pressed="false">{t("15 min")}</button>
                <button type="button" className="small" data-sleep="30" aria-pressed="false">{t("30 min")}</button>
                <button type="button" className="small" data-sleep="60" aria-pressed="false">{t("60 min")}</button>
                <button type="button" className="small" data-sleep="end" aria-pressed="false">{t("End of video")}</button>
                <span id="player-sleep-status" className="player-sync-readout" hidden></span>
              </div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Quick tools")}</span>
              <div className="player-pill-group">
                <button id="player-picture-in-picture" type="button" className="small secondary">{actionIcon('pip')}{t("Picture in Picture")}</button>
                <button id="player-screenshot" type="button" className="small secondary">{actionIcon('camera')}{t("Capture frame")}</button>
              </div>
            </div>
            <details id="player-advanced-picture" className="player-studio-disclosure">
              <summary>
                <span>{t("Advanced video & VR tools")}</span>
                <span id="player-advanced-picture-badge" className="badge" hidden>{t("Active")}</span>
              </summary>
              <div className="player-studio-disclosure-body">
                <div className="player-studio-group">
                  <span className="player-studio-label">{t("Picture enhancement")}</span>
                  <div className="player-pill-group" role="group" aria-label={t("Picture enhancement")}>
                    <button id="player-ambilight-toggle" type="button" className="small secondary" aria-pressed="false">{actionIcon('sparkles')}{t("Ambient glow")}</button>
                    <button id="player-sharpen" type="button" className="small secondary" aria-pressed="false">{t("Clarity boost")}</button>
                    <button id="player-deband" type="button" className="small secondary" aria-pressed="false">{t("Smooth gradients")}</button>
                    <button id="player-hdr-tonemap" type="button" className="small secondary" aria-pressed="false">{t("HDR balance")}</button>
                    <button id="player-super-res" type="button" className="small secondary" aria-pressed="false">{t("Detail upscale")}</button>
                  </div>
                </div>
                <div className="player-studio-group">
                  <span className="player-studio-label">{t("View mode")}</span>
                  <div id="player-projection-group" className="player-pill-group" role="group" aria-label={t("View mode")}>
                    <button type="button" className="small active" data-projection="flat" aria-pressed="true">{t("Standard")}</button>
                    <button type="button" className="small" data-projection="vr180" aria-pressed="false">{actionIcon('globe')}{t("180° Panorama")}</button>
                    <button type="button" className="small" data-projection="vr360" aria-pressed="false">{actionIcon('globe')}{t("360° VR")}</button>
                    <button id="player-vr-reset" type="button" className="small secondary" hidden>{t("Center view")}</button>
                  </div>
                </div>
                <div className="player-studio-group">
                  <span className="player-studio-label">{t("Orientation & zoom")}</span>
                  <div className="player-pill-group">
                    <button id="player-rotate" type="button" className="small secondary">{actionIcon('rotate')}{t("Rotate 90°")}</button>
                    <button id="player-mirror" type="button" className="small secondary" aria-pressed="false">{t("Mirror")}</button>
                    <button type="button" className="small active" data-zoom="1" aria-pressed="true">100%</button>
                    <button type="button" className="small" data-zoom="1.25" aria-pressed="false">125%</button>
                    <button type="button" className="small" data-zoom="1.5" aria-pressed="false">150%</button>
                  </div>
                </div>
                <div className="player-studio-group">
                  <div className="player-shortcuts-heading">
                    <span className="player-studio-label">{t("Color adjustment")}</span>
                    <button id="player-fine-picture-reset" type="button" className="small secondary">{t("Reset")}</button>
                  </div>
                  <div className="player-slider-grid">
                    <label className="player-slider-row"><span>{t("Brightness")}</span><input id="player-brightness" type="range" min="50" max="150" step="5" defaultValue="100" aria-label={t("Brightness")} /><span id="player-brightness-value" className="player-slider-value">100%</span></label>
                    <label className="player-slider-row"><span>{t("Contrast")}</span><input id="player-contrast" type="range" min="50" max="150" step="5" defaultValue="100" aria-label={t("Contrast")} /><span id="player-contrast-value" className="player-slider-value">100%</span></label>
                    <label className="player-slider-row"><span>{t("Saturation")}</span><input id="player-saturation" type="range" min="0" max="200" step="5" defaultValue="100" aria-label={t("Saturation")} /><span id="player-saturation-value" className="player-slider-value">100%</span></label>
                  </div>
                </div>
                <div className="player-studio-group">
                  <span className="player-studio-label">{t("Loop A–B")}</span>
                  <div className="player-pill-group">
                    <button id="player-ab-loop" type="button" className="small secondary">{actionIcon('loop')}{t("Loop A–B")}</button>
                  </div>
                </div>
              </div>
            </details>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Open in app")}</span>
              <div id="player-external-links" className="player-pill-group"></div>
            </div>
          </div>
          <div id="player-studio-panel-audio" className="player-studio-panel" hidden>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Output level")}</span>
              <div className="player-audio-meter" aria-hidden="true"><div id="player-audio-meter-fill" className="player-audio-meter-fill"></div></div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Volume boost")}</span>
              <div id="player-audio-boost-group" className="player-pill-group" role="group" aria-label={t("Volume boost")}>
                <button type="button" className="small active" data-audio-boost="100" aria-pressed="true">100%</button>
                <button type="button" className="small" data-audio-boost="150" aria-pressed="false">150%</button>
                <button type="button" className="small" data-audio-boost="200" aria-pressed="false">200%</button>
                <button type="button" className="small" data-audio-boost="300" aria-pressed="false">300%</button>
              </div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Sound mode")}</span>
              <div id="player-audio-preset-group" className="player-pill-group" role="group" aria-label={t("Sound mode")}>
                <button type="button" className="small active" data-audio-preset="standard" aria-pressed="true">{t("Standard")}</button>
                <button type="button" className="small" data-audio-preset="dialogue" aria-pressed="false">{t("Clear dialogue")}</button>
                <button type="button" className="small" data-audio-preset="night" aria-pressed="false">{t("Night mode")}</button>
                <button type="button" className="small" data-audio-preset="bass" aria-pressed="false">{t("Cinema bass")}</button>
                <button id="player-spatial-audio" type="button" className="small secondary" aria-pressed="false">{actionIcon('sparkles')}{t("Spatial sound")}</button>
              </div>
            </div>
            <details id="player-advanced-audio" className="player-studio-disclosure">
              <summary>
                <span>{t("Advanced audio: Equalizer & sync")}</span>
                <span id="player-advanced-audio-badge" className="badge" hidden>{t("Active")}</span>
              </summary>
              <div className="player-studio-disclosure-body">
                <div className="player-studio-group">
                  <div className="player-shortcuts-heading">
                    <span className="player-studio-label">{t("Equalizer")}</span>
                    <button id="player-eq-reset" type="button" className="small secondary">{t("Reset")}</button>
                  </div>
                  <div id="player-eq-sliders" className="player-slider-grid">
                    <label className="player-slider-row"><span>60 Hz</span><input id="player-eq-0" type="range" min="-12" max="12" step="1" defaultValue="0" data-eq-band="0" aria-label="60 Hz" /><span id="player-eq-value-0" className="player-slider-value">0 dB</span></label>
                    <label className="player-slider-row"><span>230 Hz</span><input id="player-eq-1" type="range" min="-12" max="12" step="1" defaultValue="0" data-eq-band="1" aria-label="230 Hz" /><span id="player-eq-value-1" className="player-slider-value">0 dB</span></label>
                    <label className="player-slider-row"><span>910 Hz</span><input id="player-eq-2" type="range" min="-12" max="12" step="1" defaultValue="0" data-eq-band="2" aria-label="910 Hz" /><span id="player-eq-value-2" className="player-slider-value">0 dB</span></label>
                    <label className="player-slider-row"><span>3.6 kHz</span><input id="player-eq-3" type="range" min="-12" max="12" step="1" defaultValue="0" data-eq-band="3" aria-label="3.6 kHz" /><span id="player-eq-value-3" className="player-slider-value">0 dB</span></label>
                    <label className="player-slider-row"><span>14 kHz</span><input id="player-eq-4" type="range" min="-12" max="12" step="1" defaultValue="0" data-eq-band="4" aria-label="14 kHz" /><span id="player-eq-value-4" className="player-slider-value">0 dB</span></label>
                  </div>
                </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Channel output")}</span>
              <div id="player-audio-channel-group" className="player-pill-group" role="group" aria-label={t("Channel output")}>
                <button type="button" className="small active" data-audio-channel="stereo" aria-pressed="true">{t("Stereo")}</button>
                <button type="button" className="small" data-audio-channel="mono" aria-pressed="false">{t("Mono mix")}</button>
                <button type="button" className="small" data-audio-channel="left" aria-pressed="false">{t("Left channel")}</button>
                <button type="button" className="small" data-audio-channel="right" aria-pressed="false">{t("Right channel")}</button>
              </div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Audio sync")}</span>
              <div className="player-pill-group player-sync-controls">
                <button type="button" className="small secondary" data-audio-delay="-0.1">-0.1s</button>
                <span id="player-audio-delay-value" className="player-sync-readout">0.0s</span>
                <button type="button" className="small secondary" data-audio-delay="0.1">+0.1s</button>
                <button type="button" className="small secondary" data-audio-delay="0.25">+0.25s</button>
                <button id="player-audio-delay-reset" type="button" className="small secondary">{t("Reset")}</button>
              </div>
            </div>
              </div>
            </details>
          </div>
          <div id="player-studio-panel-subtitles" className="player-studio-panel" hidden>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Subtitle sources")}</span>
              <div className="player-pill-group">
                <button id="player-caption-upload-option" type="button" className="small secondary" aria-label={t("Add subtitles")} title={t("Add subtitle file (.srt, .vtt, .ass, .sup)")}>{actionIcon('addCaptions')}{t("Add subtitle file")}</button>
                <input id="player-caption-upload" hidden type="file" accept=".vtt,.srt,.ass,.ssa,.sup" aria-label={t("Add subtitle file (.srt, .vtt, .ass, .sup)")} />
                <button id="player-online-subtitles-toggle" type="button" className="small secondary" aria-label={t("Online subtitles")} title={t("Online subtitles")} aria-expanded="false" aria-controls="player-online-subtitles">{actionIcon('globe')}{t("Online subtitles")}</button>
              </div>
            </div>
            <div className="player-studio-group">
              <label className="player-studio-label" htmlFor="player-secondary-subtitle">{t("Secondary subtitle (bilingual)")}</label>
              <Select id="player-secondary-subtitle" aria-label={t("Secondary subtitle (bilingual)")}><option value="">{t("Off")}</option></Select>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Subtitle timing sync")}</span>
              <div className="player-pill-group player-sync-controls">
                <button type="button" className="small secondary" data-sub-offset="-0.5">-0.5s</button>
                <button type="button" className="small secondary" data-sub-offset="-0.1">-0.1s</button>
                <span id="player-sub-offset-value" className="player-sync-readout">0.0s</span>
                <button type="button" className="small secondary" data-sub-offset="0.1">+0.1s</button>
                <button type="button" className="small secondary" data-sub-offset="0.5">+0.5s</button>
                <button id="player-sub-offset-reset" type="button" className="small secondary">{t("Reset")}</button>
              </div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Subtitle size")}</span>
              <div id="player-sub-size-group" className="player-pill-group" role="group" aria-label={t("Subtitle size")}>
                <button type="button" className="small" data-sub-size="small" aria-pressed="false">{t("Small")}</button>
                <button type="button" className="small active" data-sub-size="normal" aria-pressed="true">{t("Normal")}</button>
                <button type="button" className="small" data-sub-size="large" aria-pressed="false">{t("Large")}</button>
                <button type="button" className="small" data-sub-size="xlarge" aria-pressed="false">{t("Extra large")}</button>
              </div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Vertical position")}</span>
              <div id="player-sub-lift-group" className="player-pill-group" role="group" aria-label={t("Vertical position")}>
                <button type="button" className="small active" data-sub-lift="auto" aria-pressed="true">{t("Auto")}</button>
                <button type="button" className="small" data-sub-lift="0" aria-pressed="false">{t("Bottom")}</button>
                <button type="button" className="small" data-sub-lift="36" aria-pressed="false">{t("Raised")}</button>
                <button type="button" className="small" data-sub-lift="76" aria-pressed="false">{t("High")}</button>
              </div>
            </div>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Subtitle style")}</span>
              <div id="player-sub-bg-group" className="player-pill-group" role="group" aria-label={t("Subtitle style")}>
                <button type="button" className="small active" data-sub-bg="outline" aria-pressed="true">{t("Cinema outline")}</button>
                <button type="button" className="small" data-sub-bg="yellow" aria-pressed="false">{t("Classic yellow")}</button>
                <button type="button" className="small" data-sub-bg="dim" aria-pressed="false">{t("Dim box")}</button>
                <button type="button" className="small" data-sub-bg="solid" aria-pressed="false">{t("Solid box")}</button>
              </div>
            </div>
            <div id="player-cue-browser" className="player-studio-group" hidden>
              <label className="player-studio-label" htmlFor="player-cue-search">{t("Subtitle lines")}</label>
              <div className="player-cue-search-row">
                <input id="player-cue-search" type="search" placeholder={t("Search subtitle lines…")} aria-label={t("Search subtitle lines")} />
              </div>
              <div id="player-cue-list" className="player-chapters-list player-cue-list"></div>
            </div>
          </div>
          <div id="player-studio-panel-chapters" className="player-studio-panel" hidden>
            <div className="player-studio-group">
              <span className="player-studio-label">{t("Bookmarks")}</span>
              <div className="player-pill-group">
                <button id="player-bookmark-add" type="button" className="small secondary">{actionIcon('plus')}{t("Add bookmark")}</button>
                <button id="player-bookmark-clear" type="button" className="small secondary" hidden>{actionIcon('delete')}{t("Clear bookmarks")}</button>
              </div>
              <div id="player-bookmarks-list" className="player-chapters-list" hidden></div>
            </div>
            <div id="player-chapters-list" className="player-chapters-list"></div>
          </div>
          </div>
        </div>
        <div id="player-online-subtitles" className="player-shortcuts player-online-subtitles" role="region" aria-label={t("Online subtitles")} tabIndex={-1} hidden>
          <div className="player-shortcuts-heading"><h3>{t("Online subtitles")}</h3><button id="player-online-subtitles-close" type="button" className="icon-button player-studio-icon-btn" aria-label={t("Close")} title={t("Close")}>{actionIcon('close')}</button></div>
          <p>{t("Search Chinese and English subtitles by file hash, IMDb ID, or title.")}</p>
          <form id="player-online-subtitles-form" className="player-online-subtitles-form">
            <input id="player-online-subtitles-query" type="search" aria-label={t("Subtitle search query")} placeholder={t("Movie or episode title")} />
            <button id="player-online-subtitles-submit" type="submit" className="icon-button primary" aria-label={t("Search")} title={t("Search")}>{actionIcon('search')}</button>
          </form>
          <p id="player-online-subtitles-status" role="status" hidden></p>
          <div id="player-online-subtitles-results" className="player-online-subtitles-results"></div>
        </div>
        <div id="player-shortcuts" className="player-shortcuts" role="region" aria-label={t("Keyboard shortcuts")} tabIndex={-1} hidden>
          <div className="player-shortcuts-heading"><h3>{t("Keyboard shortcuts")}</h3><button id="player-shortcuts-close" type="button" className="icon-button player-studio-icon-btn" aria-label={t("Close")} title={t("Close")}>{actionIcon('close')}</button></div>
          <p>{t("Shortcuts work while the player is focused. Tab moves between controls.")}</p>
          <dl>
            <div><dt>{t("Space / K")}</dt><dd>{t("Play / pause")}</dd></div>
            <div><dt>← / →</dt><dd id="player-seek-help">{t("Seek {0} seconds", 5)}</dd></div>
            <div><dt>{t("J / L")}</dt><dd id="player-skip-help">{t("Seek {0} seconds", 10)}</dd></div>
            <div><dt>↑ / ↓</dt><dd>{t("Adjust volume")}</dd></div>
            <div><dt>M</dt><dd>{t("Mute / unmute")}</dd></div>
            <div><dt>0–9</dt><dd>{t("Jump to 0–90%")}</dd></div>
            <div><dt>{t("Home / End")}</dt><dd>{t("Start / end of available video")}</dd></div>
            <div><dt>?</dt><dd>{t("Keyboard shortcuts")}</dd></div>
            <div><dt>Esc</dt><dd>{t("Close help or menu, exit fullscreen, then close player")}</dd></div>
          </dl>
          <dl className="player-video-only">
            <div><dt>F</dt><dd>{t("Fullscreen")}</dd></div>
            <div><dt>, / .</dt><dd>{t("Previous / next frame (while paused)")}</dd></div>
            <div><dt>{t("< / >")}</dt><dd>{t("Playback speed -0.25× / +0.25×")}</dd></div>
            <div><dt>[ / ]</dt><dd>{t("Subtitle sync -0.1s / +0.1s")}</dd></div>
            <div><dt>C</dt><dd>{t("Toggle subtitles")}</dd></div>
            <div><dt>{t("A / P / S")}</dt><dd>{t("Aspect ratio / Picture-in-Picture / Screenshot")}</dd></div>
            <div><dt>{t("V / R / B / I")}</dt><dd>{t("Sound mode / Rotate / Bookmark / Skip intro")}</dd></div>
            <div><dt>Shift+D</dt><dd>{t("Playback info")}</dd></div>
          </dl>
        </div>
      </section>

      <section id="library-view" className="panel page-shell-canvas">
        <div className="section-heading library-heading">
          <div className="library-heading-top">
            <div className="library-title-group">
              <h2 id="library-heading-title">{t("Downloads")}</h2>
              <nav id="library-breadcrumbs" className="library-breadcrumbs" aria-label={t("Folder path")} hidden></nav>
              <span id="library-count" className="badge">0</span>
            </div>
            <div id="status-strip" className="status-strip" role="region" aria-label={t("Server statistics")} hidden>
              <div id="stat-speed-cell" className="status-strip-speed"><span className="sr-only">{t("Download")}</span><span className="stat-arrow" aria-hidden="true">↓</span><strong id="stat-speed">—</strong><span id="stat-sparkline" className="stat-sparkline-wrap" aria-hidden="true" hidden><svg className="stat-sparkline" viewBox="0 0 64 20" width={64} height={20}><path id="stat-sparkline-area" className="stat-sparkline-area" d="" /><path id="stat-sparkline-line" className="stat-sparkline-line" d="" /></svg></span><span id="stat-queue-eta" className="stat-queue-eta" hidden></span><button id="stat-speed-cap" type="button" className="stat-speed-cap" hidden></button></div>
              <div id="stat-active-trigger" className="status-strip-link" role="button" tabIndex={0}><span>{t("Active")}</span><strong id="stat-active">—</strong><small id="stat-total" className="sr-only">{t("Waiting for server")}</small></div>
              <div id="stat-storage-trigger" className="status-strip-link" role="button" tabIndex={0}><span>{t("Free space")}</span><strong id="stat-storage">—</strong><small id="stat-disk" className="sr-only">{t("Waiting for server")}</small></div>
            </div>
          </div>
          <div className="library-heading-controls">
            <div className="library-scope-stack">
              <div id="library-scope-switch" className="transfer-scope-switch library-scope-switch" role="group" aria-label={t("Item status")}>
                <button type="button" className="small active" data-library-scope="all" aria-pressed="true">{t("All")}</button>
                <button type="button" className="small" data-library-scope="downloading" aria-pressed="false">{t("Unfinished")}</button>
                <button type="button" className="small" data-library-scope="completed" aria-pressed="false">{t("Completed")}</button>
                <button type="button" className="small attention-scope" data-library-scope="attention" aria-pressed="false" hidden>{t("Needs attention")}</button>
                <button type="button" className="small" data-library-scope="seeding" aria-pressed="false" hidden>{t("Seeding")}</button>
                <button type="button" className="small" data-library-scope="incomplete" aria-pressed="false" hidden>{t("Incomplete")}</button>
              </div>
              <div id="library-unfinished-subfilters" className="library-subfilters" role="group" aria-label={t("Unfinished breakdown")} hidden>
                <button type="button" className="small active" data-unfinished-sub="all" aria-pressed="true">{t("All")}</button>
                <button type="button" className="small" data-unfinished-sub="active" aria-pressed="false">{t("Active")}</button>
                <button type="button" className="small" data-unfinished-sub="queued" aria-pressed="false">{t("Queued")}</button>
                <button type="button" className="small" data-unfinished-sub="paused" aria-pressed="false">{t("Paused")}</button>
              </div>
              <div id="library-completed-actions" className="library-subfilters library-completed-actions" role="group" aria-label={t("Completed actions")} hidden>
                <button id="library-quick-batch-import" type="button" className="small secondary">{actionIcon('sparkles')}{t("Batch import")}</button>
                <button id="library-quick-move-completed" type="button" className="small secondary">{actionIcon('moveFolder')}{t("Move completed to folder…")}</button>
              </div>
            </div>
            <div className="toolbar library-toolbar">
              <label className="library-search-field"><span className="sr-only">{t("Search this folder")}</span><input id="library-filter" type="search" maxLength={200} placeholder={t("Search downloads…")} aria-describedby="library-filter-help" /></label>
              <button id="library-filter-clear" type="button" className="icon-button small secondary" aria-label={t("Clear filter")} title={t("Clear filter")} hidden>{actionIcon('close')}</button>
              <div className="library-sort-field"><label className="sr-only" htmlFor="library-sort">{t("Sort files")}</label><Select id="library-sort"><option value="name">{t("Name")}</option><option value="speed">{t("Download speed")}</option><option value="progress">{t("Progress")}</option><option value="eta">{t("Shortest ETA")}</option><option value="peers">{t("Peers")}</option><option value="queue">{t("Queue order")}</option><option value="newest">{t("Recently modified")}</option><option value="size">{t("Largest first")}</option></Select><button id="library-sort-dir" type="button" className="icon-button small secondary library-sort-dir" data-dir="asc" aria-label={t("Reverse sort order")} title={t("Reverse sort order")}><span data-sort-icon="asc">{actionIcon('sortAsc')}</span><span data-sort-icon="desc" hidden>{actionIcon('sortDesc')}</span></button></div>
              <button id="resume-all" type="button" className="icon-button small secondary" data-action="bulk-start" aria-label={t("Resume all")} title={t("Resume all")} hidden disabled>{actionIcon('resume')}</button>
              <button id="pause-all" type="button" className="icon-button small secondary" data-action="bulk-stop" aria-label={t("Pause all")} title={t("Pause all")} hidden disabled>{actionIcon('pause')}</button>
              <button id="library-up" type="button" className="icon-button small secondary" aria-label={t("Up")} title={t("Up")} hidden>{actionIcon('up')}</button>
              <button id="library-select" type="button" className="icon-button small secondary" aria-pressed="false" aria-label={t("Select")} title={t("Select")}><span data-select-icon="select">{actionIcon('checklist')}</span><span data-select-icon="done" hidden>{actionIcon('check')}</span></button>
              <button id="library-refresh" type="button" className="icon-button small secondary" aria-label={t("Refresh")} title={t("Refresh")} hidden>{actionIcon('retry')}</button>
            </div>
          </div>
          <div className="library-columns" aria-hidden="true"><span>{t("Name")}</span><span className="library-column">{t("Date modified")}</span><span className="library-column">{t("Kind")}</span><span className="library-column library-size">{t("Size")}</span></div>
        </div>
        <div id="library-selection" className="library-selection" hidden>
          <span id="library-selected-count"></span>
          <button id="library-select-all" type="button" className="small">{t("Select loaded items")}</button>
          <button id="library-bulk-prioritize" type="button" className="small secondary" hidden>{t("Prioritize")}</button>
          <button id="library-bulk-resume" type="button" className="small secondary" hidden>{t("Resume")}</button>
          <button id="library-bulk-pause" type="button" className="small secondary" hidden>{t("Pause")}</button>
          <button id="library-bulk-replace" type="button" className="small secondary" hidden>{t("Swap source")}</button>
          <button id="library-move-selected" type="button" className="small secondary" hidden>{t("Move to folder…")}</button>
          <button id="library-delete-selected" type="button" className="small danger">{t("Delete selected")}</button>
        </div>
        <p id="library-filter-help" className="library-filter-help" hidden>{t("Searches names in this folder, including items not yet loaded. Subfolders are not searched.")}</p>
        <section id="library-details" className="file-details" aria-label={t("File details")} hidden></section>
        <div id="library" className="rows library-tree" aria-label={t("Files")}></div>
        <div id="library-empty" className="empty empty-state"><span className="empty-state-icon" aria-hidden="true">{actionIcon('download')}</span><h3 id="library-empty-title">{t("No files or downloads yet")}</h3><p id="library-empty-description">{t("Paste a magnet link above, drop a .torrent file, or browse Movies & TV to start downloading.")}</p><button id="empty-search" className="primary" type="button">{t("Search resources")}</button></div>
      </section>
      <section id="file-media-inspector" className="file-media-inspector" aria-label={t("Inspect media")} hidden></section>
    </div>

    <section id="discover-view" className="panel page-shell-canvas" hidden>
      <div className="section-heading"><div><h2>{t("Resource search")}</h2><p>{t("Search BitTorrent, eD2K and KAD networks for films, TV, music and other files.")}</p></div></div>
      <form id="search-form" className="discover-search">
        <div className="search-query-row"><label className="sr-only" htmlFor="search-query">{t("Resource search")}</label><input id="search-query" type="search" required minLength={2} maxLength={200} placeholder={t("Search BT, eD2K or KAD…")} /><button id="search-submit" className="icon-button primary" type="submit" aria-label={t("Search")} title={t("Search")} disabled>{actionIcon('search')}</button></div>
        <div id="search-options-state" className="search-options-state"><span id="search-options-status" role="status">{t("Loading search filters…")}</span><button id="search-options-retry" type="button" className="small" hidden>{t("Retry filters")}</button></div>
        <fieldset id="search-filters" className="search-filters" disabled>
          <legend className="sr-only">{t("Search filters")}</legend>
          <div className="search-switch-row">
            <div id="search-protocol-switch" className="search-domain-switch search-protocol-switch" role="group" aria-label={t("Network protocol")}>
              <button type="button" className="small active" data-search-protocol="all" aria-pressed="true">{t("All networks")}</button>
              <button type="button" className="small" data-search-protocol="bt" aria-pressed="false">{t("BT / Magnet")}</button>
              <button type="button" className="small" data-search-protocol="p2p" aria-pressed="false">{t("eD2K / KAD")}</button>
            </div>
            <div id="search-domain-switch" className="search-domain-switch" role="group" aria-label={t("Server channels")}>
              <button type="button" className="small active" data-search-domain="all" aria-pressed="true">{t("All channels")}</button>
              <button type="button" className="small" data-search-domain="video" aria-pressed="false">{t("Film & TV")}</button>
              <button type="button" className="small" data-search-domain="archive" aria-pressed="false">{t("Books & Archives")}</button>
              <button type="button" className="small" data-search-domain="games" aria-pressed="false">{t("Games")}</button>
              <button type="button" className="small" data-search-domain="anime" aria-pressed="false">{t("Anime")}</button>
              <button type="button" className="small" data-search-domain="software" aria-pressed="false">{t("Software & OS")}</button>
            </div>
          </div>
          <div className="search-filter-bar">
            <div className="search-filter-field"><label htmlFor="search-category">{t("Category")}</label><Select id="search-category" aria-describedby="search-category-help"><option value="">{t("All categories")}</option></Select></div>
            <div className="search-filter-field"><label htmlFor="search-sort">{t("Sort by")}</label><Select id="search-sort"><option value="provider">{t("Relevance")}</option><option value="seeders">{t("Most seeders")}</option><option value="size">{t("Largest first")}</option><option value="size-asc">{t("Smallest first")}</option><option value="newest">{t("Newest first")}</option><option value="name">{t("Name")}</option></Select></div>
            <button id="search-reset" type="button" className="icon-button small secondary" aria-label={t("Reset filters")} title={t("Reset filters")}>{actionIcon('retry')}</button>
          </div>
          <p id="search-category-help" className="search-filter-help" role="status" hidden></p>
          <details id="search-providers" className="search-providers">
            <summary id="search-provider-summary">{t("Providers")}</summary>
            <div className="search-provider-tools"><label className="sr-only" htmlFor="search-provider-filter">{t("Filter providers")}</label><input id="search-provider-filter" type="search" placeholder={t("Filter providers…")} aria-controls="search-provider-list" /><button id="search-provider-clear" type="button" className="icon-button small secondary" aria-label={t("Clear provider filter")} title={t("Clear filter")} hidden>{actionIcon('close')}</button><button id="search-provider-all" type="button" className="small">{t("Select all")}</button><button id="search-provider-none" type="button" className="small secondary">{t("Clear all")}</button><button id="search-provider-healthy" type="button" className="small secondary">{t("Healthy only")}</button><button id="search-provider-probe" type="button" className="small secondary">{t("Test servers")}</button></div>
            <p id="search-health-summary" className="search-health-summary" role="status" hidden></p>
            <p id="search-provider-match-status" className="search-filter-help" role="status" hidden></p>
            <div id="search-provider-list" className="search-provider-list"></div>
          </details>
        </fieldset>
      </form>
      <div id="search-history-bar" className="search-history-bar" role="group" aria-label={t("Recent searches")} hidden></div>
      <div id="search-status" role="status" className="muted search-status"></div>
      <div className="search-result-filters">
        <div id="search-result-protocol-bar" className="search-result-protocol-bar" role="group" aria-label={t("Filter results by protocol")} hidden></div>
        <div id="search-result-size-bar" className="search-result-protocol-bar" role="group" aria-label={t("Filter results by size")} hidden></div>
        <label id="search-result-refine-field" className="search-refine-field" hidden><span className="sr-only">{t("Refine loaded results")}</span><input id="search-result-refine" type="search" maxLength={120} placeholder={t("Refine results (e.g. 2160p, HEVC)…")} /></label>
        <button id="search-subscribe" type="button" className="small secondary search-subscribe-btn" hidden>{t("Subscribe")}</button>
      </div>
      <div id="search-active-chips" className="media-active-chips" role="group" aria-label={t("Active filters")} hidden></div>
      <div id="search-results" className="rows"></div>
      <div id="search-result-actions" className="search-result-actions" hidden>
        <p id="search-page-status" role="status" hidden></p>
        <button id="search-show-more" className="secondary" hidden>{t("Show more results")}</button>
        <button id="search-more" className="secondary" hidden>{t("Load more results")}</button>
      </div>
    </section>

    <section id="media-view" className="media-review" hidden>
      <div className="media-review-heading">
        <h2>{t("Media library")}</h2>
        <div className="media-review-filters" role="group" aria-label={t("Library filter")}>
          <button className="small active" type="button" data-media-filter="all">{actionIcon('browse')}{t("All")}</button>
          <button className="small" type="button" data-media-filter="movie">{actionIcon('film')}{t("Movies")}</button>
          <button className="small" type="button" data-media-filter="series">{actionIcon('tv')}{t("TV Series")}</button>
          <button className="small" type="button" data-media-filter="music">{actionIcon('music')}{t("Music")}</button>
        </div>
        <span id="media-count" className="badge" aria-label={t("Titles")}>0</span>
        <div className="media-search">
          <label><span className="sr-only">{t("Search media")}</span><input id="media-filter" type="search" maxLength={200} placeholder={t("Title, actor, director or file")} aria-describedby="media-filter-help" /></label>
          <button id="media-filter-clear" type="button" className="icon-button small secondary" aria-label={t("Clear filter")} title={t("Clear filter")} hidden>{actionIcon('close')}</button>
          <button id="media-filter-continue" type="button" className="small secondary media-filter-continue" aria-label={t("Continue watching")} title={t("Continue watching")} aria-pressed="false" hidden>{actionIcon('play')}<span className="media-filter-continue-label">{t("Continue watching")}</span><span id="media-filter-continue-count" className="media-filter-continue-count"></span></button>
          <button id="media-more-filters" type="button" className="small secondary media-more-filters" aria-expanded="false" aria-controls="media-filter-options" title={t("Filters")}>{actionIcon('settings')}<span className="media-more-filters-label">{t("Filters")}</span><span id="media-filter-badge" className="filter-count-badge" aria-hidden="true" hidden></span></button>
        </div>
        <p id="media-filter-help" className="sr-only">{t("Searches names in the current view and storage location.")}</p>
        <label id="media-sort-field" className="media-location-field">
          <span className="sr-only">{t("Sort media")}</span>
          <Select id="media-sort" aria-label={t("Sort media")}>
            <option value="recent">{t("Recently added")}</option>
            <option value="title">{t("Title A–Z")}</option>
            <option value="rating">{t("Highest rated")}</option>
            <option value="year">{t("Release year")}</option>
            <option value="size">{t("Largest first")}</option>
          </Select>
        </label>
        <label id="media-location-field" className="media-location-field" hidden>
          <span className="sr-only">{t("Storage location")}</span>
          <Select id="media-location" aria-label={t("Storage location")}><option value="">{t("All locations")}</option></Select>
        </label>
      </div>
      <div id="media-active-chips" className="media-active-chips" role="group" aria-label={t("Active filters")} hidden></div>
      <div id="media-filter-options" className="media-filter-drawer" hidden>
        <div className="media-filter-drawer-toggles" role="group" aria-label={t("Quick filters")}>
          <button id="media-filter-favorites" type="button" className="small secondary" aria-pressed="false">{actionIcon('star')}{t("Favorites")}</button>
          <button id="media-filter-unwatched" type="button" className="small secondary" aria-pressed="false">{actionIcon('eye')}{t("Unwatched")}</button>
          <button id="media-filter-has-sub" type="button" className="small secondary" aria-pressed="false">{actionIcon('captions')}{t("Has Chinese subtitles")}</button>
          <button id="media-filter-missing-sub" type="button" className="small secondary" aria-pressed="false">{actionIcon('captions')}{t("Missing Chinese subtitles")}</button>
          <button id="media-random-pick" type="button" className="small secondary" title={t("Pick a random title")}>{actionIcon('sparkles')}{t("Surprise me")}</button>
        </div>
        <div className="media-filter-drawer-selects">
          <label id="media-genre-field" className="media-drawer-field" hidden>
            <span>{t("Genre")}</span>
            <Select id="media-genre" aria-label={t("Genre")}><option value="">{t("All genres")}</option></Select>
          </label>
          <label id="media-year-field" className="media-drawer-field" hidden>
            <span>{t("Year")}</span>
            <Select id="media-year" aria-label={t("Year")}><option value="">{t("All years")}</option></Select>
          </label>
          <label id="media-runtime-field" className="media-drawer-field">
            <span>{t("Runtime")}</span>
            <Select id="media-runtime" aria-label={t("Runtime")}>
              <option value="">{t("Any length")}</option>
              <option value="under120">{t("Under 2 hours")}</option>
              <option value="short">{t("Under 90 minutes")}</option>
              <option value="long">{t("Over 150 minutes")}</option>
            </Select>
          </label>
        </div>
        <div id="media-saved-views-root" />
      </div>
      <div id="media-feedback" className="media-feedback">
        <p id="media-status" className="movies-status" role="status">{t("Loading your library…")}</p>
        <button id="media-batch-sub-btn" type="button" className="small secondary" hidden>{t("Batch fill missing Chinese subtitles")}</button>
        <button id="media-retry" type="button" className="small secondary" hidden>{t("Retry")}</button>
      </div>
      <div className="media-review-layout">
        <div id="media-list" className="media-list" tabIndex={0} aria-label={t("Media library")}></div>
        <article id="media-detail" className="media-detail" tabIndex={0} aria-label={t("Details")} hidden>
          <div id="media-player-slot" hidden></div>
          <div id="media-detail-content"></div>
          <div id="media-preview-content"></div>
        </article>
      </div>
    </section>

    <section id="movies-view" className="panel movies-view" aria-labelledby="movies-title" hidden>
      <div className="movies-heading">
        <h2 id="movies-title" className="sr-only">{t("Movies & TV")}</h2>
        <div className="movie-heading-actions">
          <div className="movie-kind-switch" role="group" aria-label={t("Release type")}>
            <button id="movies-kind-movie" className="small active" type="button" aria-pressed="true">{actionIcon('film')}{t("Movies")}</button>
            <button id="movies-kind-series" className="small" type="button" aria-pressed="false">{actionIcon('tv')}{t("TV Series")}</button>
            <button id="movies-kind-watchlist" className="small" type="button" aria-pressed="false">{actionIcon('star')}{t("Watchlist")}</button>
          </div>
          <span id="movie-count" className="badge" aria-hidden="true">0</span>
        </div>
        <button id="movies-refresh" className="movie-tool-button secondary" type="button" aria-label={t("Check for new releases")} title={t("Check for new releases")}>{actionIcon('retry')}</button>
      </div>
      <div className="movie-filters" aria-label={t("Filter releases")}>
        <div className="movie-filter-bar">
          <label className="movie-filter-query"><span className="sr-only">{t("Find a title or person")}</span><input id="movies-filter-query" type="search" placeholder={t("Title, actor or director")} maxLength={200} /></label>
          <button id="movies-more-filters" type="button" className="movie-tool-button icon-button secondary" aria-expanded="false" aria-controls="movies-filter-options" title={t("Filters")}>{actionIcon('settings')}<span id="movies-filter-label" className="sr-only">{t("Filters")}</span><span id="movies-filter-badge" className="filter-count-badge" aria-hidden="true" hidden></span></button>
          <button id="movies-filter-reset" type="button" className="movie-tool-button secondary" aria-label={t("Reset filters")} title={t("Reset filters")} hidden disabled>{actionIcon('close')}</button>
        </div>
        <div id="movies-filter-options" className="movie-filter-extra" hidden>
          <div id="movies-region-pills" className="movie-region-pills" role="group" aria-label={t("Region")}>
            <button type="button" className="small active" data-region="" aria-pressed="true">{t("All regions")}</button>
            <button type="button" className="small" data-region="zh" aria-pressed="false">{t("Chinese")}</button>
            <button type="button" className="small" data-region="kr" aria-pressed="false">{t("Korea")}</button>
            <button type="button" className="small" data-region="jp" aria-pressed="false">{t("Japan")}</button>
            <button type="button" className="small" data-region="west" aria-pressed="false">{t("Europe & US")}</button>
          </div>
          <label>{t("Genre")}<Select id="movies-filter-genre" /></label>
          <label>{t("Sort by")}<Select id="movies-filter-sort"><option value="newest">{t("Newest torrent")}</option><option value="rating">{t("Highest rated")}</option><option value="released">{t("Release date")}</option><option value="title">{t("Title A–Z")}</option></Select></label>
          <label className="movies-hide-owned-option"><input id="movies-hide-owned" type="checkbox" />{t("Hide titles in library")}</label>
          <label>{t("Discovery source")}<Select id="movies-filter-source" /></label>
          <label>{t("Film release date")}<Select id="movies-filter-release-period"><option value="">{t("Any release date")}</option><option value="90">{t("Released in last 90 days")}</option><option value="180">{t("Released in last 180 days")}</option><option value="365">{t("Released in last year")}</option></Select></label>
          <label>{t("Torrent published")}<Select id="movies-filter-period"><option value="">{t("Any time")}</option><option value="7">{t("Last 7 days")}</option><option value="30">{t("Last 30 days")}</option><option value="90">{t("Last 90 days")}</option></Select></label>
          <label>{t("Runtime")}<Select id="movies-filter-runtime"><option value="">{t("Any length")}</option><option value="short">{t("Under 90 minutes")}</option><option value="standard">{t("90–150 minutes")}</option><option value="long">{t("Over 150 minutes")}</option></Select></label>
          <div id="movies-saved-views-root" className="movies-saved-views-slot" />
          <div className="movie-filter-info"><p id="movies-description"></p><p id="movies-updated"></p></div>
        </div>
        <div id="movies-active-chips" className="media-active-chips" role="group" aria-label={t("Active filters")} hidden></div>
      </div>
      <div id="movies-status" className="movies-status muted" role="status">{t("Loading new releases…")}</div>
      <div id="movies-posters-feedback" className="movie-more-action" hidden><button id="movies-posters-retry" type="button" className="secondary">{t("Retry covers")}</button></div>
      <p id="movies-results" className="sr-only" role="status"></p>
      <div id="movie-wall" className="movie-wall"></div>
      <div className="movie-more-action"><button id="movies-show-more" className="secondary" type="button" hidden>{t("Show more")}</button></div>
      <p id="movies-cover-credit" className="movie-more-action muted" hidden>{t("Additional TV covers from")}{" "}<a href="https://www.tvmaze.com" target="_blank" rel="noopener noreferrer">{t("TVmaze")}</a></p>
      <div id="movies-empty" className="empty empty-state" hidden>
        <span className="empty-state-icon" aria-hidden="true">{actionIcon('film')}</span>
        <h3 id="movies-empty-title">{t("No releases available yet")}</h3>
        <p id="movies-empty-description">{t("New verified releases appear here as the catalog refreshes.")}</p>
        <button id="movies-retry" className="primary" type="button">{t("Try again")}</button>
        <button id="movies-empty-reset" className="secondary" type="button" hidden>{t("Reset filters")}</button>
      </div>
    </section>

  </main>
  <dialog id="movie-dialog" className="movie-dialog" aria-labelledby="movie-detail-title">
    <div className="movie-detail-heading"><h2 id="movie-detail-title"></h2><button id="movie-detail-close" type="button" className="icon-button secondary" aria-label={t("Close movie details")} title={t("Close")}>{actionIcon('close')}</button></div>
    <div id="movie-detail-body"></div>
  </dialog>
  <dialog id="library-move-dialog" className="confirm-dialog library-move-dialog" aria-labelledby="library-move-title">
    <form id="library-move-form">
      <h2 id="library-move-title">{t("Move completed items")}</h2>
      <p id="library-move-summary" className="muted"></p>
      <label className="library-move-field" htmlFor="library-move-dest">
        <span>{t("Destination folder inside Downloads")}</span>
        <input id="library-move-dest" type="text" required maxLength={120} placeholder={t("e.g. done")} defaultValue="done" />
      </label>
      <p id="library-move-error" className="torrent-error" role="alert" hidden></p>
      <div className="panel-actions">
        <button id="library-move-cancel" type="button" className="secondary">{t("Cancel")}</button>
        <button id="library-move-submit" type="submit" className="primary">{t("Move items")}</button>
      </div>
    </form>
  </dialog>
  <aside id="mini-resume-pill" className="mini-resume-pill" aria-label={t("Paused playback")} hidden>
    <button id="mini-resume-return" type="button" className="mini-resume-main">
      <span className="mini-resume-icon" aria-hidden="true">{actionIcon('play')}</span>
      <span className="mini-resume-copy">
        <strong id="mini-resume-title"></strong>
        <small id="mini-resume-time"></small>
      </span>
    </button>
    <button id="mini-resume-close" type="button" className="icon-button small secondary" aria-label={t("Dismiss paused playback")} title={t("Dismiss paused playback")}>{actionIcon('close')}</button>
  </aside>
  <div id="drop-overlay" hidden>{t("Drop .torrent files to add them")}</div>
</>;
}
