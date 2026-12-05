# Discovery, Search & Downloads

**[简体中文](discovery-and-downloads.zh-CN.md)** · **[<- Getting Started](getting-started.md)** · **[Next: Media Library & Import ->](media-library-and-import.md)**

This guide walks through finding newly released films and shows, tracking upcoming releases with Watchlist, running multi-protocol searches, and managing transfers in **Files & downloads**.

---

## 1. Movies & TV Discovery Wall

Open **Movies & TV** (`影视发现`) to browse newly published films and TV episodes worth watching—without needing any external API key.

![Movies & TV Discovery Wall](../images/movies-discovery.png)

### How Releases Are Curated

- **Current-Year Focus:** The film catalog tracks releases from the **current calendar year (UTC)** (accumulating titles across daily refreshes) and rejects stale older releases or unverified future dates.
- **Verified Metadata:** Release candidates are verified against IMDb/TMDB/TVmaze/Cinemeta/Wikidata/Chinese Wikipedia before displaying plot summaries, director, stars, runtime, and ratings.
- **Quality Scoring:** Clicking any card opens its detail dialog with ranked download editions marked for resolution (`4K`/`2160p`, `1080p`), dynamic range (`DV`, `HDR10+`, `HDR`), audio (`Atmos`, `7.1`, `5.1`), Chinese subtitles, and `CAM`/`TS` low-quality warnings.
- **Instant Status Badges:** Cards automatically reflect whether a title is already **In library** or currently **Downloading**.

![Movie Detail Modal](../images/movie-detail.png)

### Using Watchlist (`追剧关注`)

Inside any title's detail modal, click **Add to watchlist**:

- **Movie Auto-Upgrade:** Pick a target quality (`1080p` or `2160p`) and optionally **Chinese subs preferred**. Cloud Torrent skips `CAM`/`TS` rips and automatically downloads or upgrades when a clean edition arrives.
- **TV Series Following:** Automatically tracks newly aired `SxxExx` episodes without duplicating episodes already downloaded or imported into your library.

---

## 2. Multi-Protocol Federated Search

Open **Search torrents** (`种子搜索`) to find specific films, TV episodes, anime, books, games, or OS ISOs across 33+ public sources, live **eD2K Network** servers, and your own custom indexers.

![Search Torrents](../images/search-torrents.png)

1. **Choose a Channel Preset:** Filter providers quickly using **All channels**, **Film & TV**, **Books & Archives**, **Games**, **Anime**, or **Software & OS**.
2. **Enter Keywords:** Search by title, IMDb ID (`tt15239678`), or episode code (`S02E05`).
3. **Deduplicated & Health-Ranked Results:** Duplicate torrents across mirrors are merged by canonical hash (combining seeders and sources) while protocol badges identify **BitTorrent**, **eD2K**, and **HTTP** links.
4. **Add or Choose Files:** Click the red **Download** icon to start immediately, or the list icon (**Choose files**) to pick individual files from multi-file torrents before downloading.

---

## 3. Unified Files & Downloads Workspace

**Files & downloads** (`文件与下载`) merges active transfers, seeding tasks, and your server's download directory into one file tree—so you never need to cross-reference two separate tabs.

![Files & Downloads](../images/files-downloads.png)

### Supported Transfer Inputs

Use the **Quick Add** bar at the top (or press **`Ctrl+V` / `Cmd+V`** anywhere outside an input field) or drag-and-drop `.torrent` files onto the window:

| Protocol | Examples | Capabilities |
| --- | --- | --- |
| **BitTorrent (v1 / v2 / Hybrid)** | `magnet:?xt=urn:btih:...`, `magnet:?xt=urn:btmh:...`, `.torrent` file/URL | Multi-line paste, file selection before download, sequential streaming, active queue cap, seeding controls |
| **eD2K / eMule (Pure Go)** | `ed2k://\|file\|Name\|Size\|MD4\|/`, `ed2k://\|server\|...`, `ed2k://\|serverlist\|...` | `>4 GiB` 64-bit chunks, MD4 9.728 MiB hashset verification, WebSeed (`s=`) acceleration, peer upload |
| **Direct HTTP / HTTPS** | `https://example.com/movie.mkv`, `.iso`, `.zip`, `.flac` | Multi-range resumable downloads, chunked unknown-length streaming, automatic `.torrent` detection |

### Scope Pills & Transfer Lifecycle

```mermaid
stateDiagram-v2
    [*] --> Reviewing: Add with "Select files"
    [*] --> Downloading: Add directly
    Reviewing --> Downloading: Confirm selected files
    Downloading --> Completed: All selected pieces verified
    Completed --> Seeding: Seeding enabled (BT / eD2K)
    Seeding --> Completed: Stop seeding (keeps files)
    Downloading --> Incomplete: Cancel & keep incomplete files
    Downloading --> [*]: Cancel & delete files
    Completed --> Library: Organize & import
```

Filter rows instantaneously with the scope pills above the tree:

- **All:** Every folder, active transfer, and completed file in your download root.
- **Downloading:** Active, queued, or paused downloads.
- **Completed:** Verified finished files ready to watch, save to device, or organize into your Media Library.
- **Seeding:** Completed BitTorrent/eD2K tasks actively uploading to peers (**Stop seeding** removes the task while keeping files).
- **Incomplete:** Partial files retained after cancelling an unfinished download so you can inspect or delete them cleanly later.

### Safe Cancellation & Deletion

- **Cancelling an unfinished transfer** with data on disk offers two explicit choices:
  - **Cancel & delete files** — removes only unshared partial files while protecting completed siblings.
  - **Keep incomplete files** — cancels the task and tags leftovers under **Incomplete**.
- **Stream while downloading:** Open the row `⋯` menu on an active video transfer and click **Stream now** to play sequentially while pieces download ahead of your playback cursor.
- **Save to device:** Copies a file (or `.zip` archive of a folder) from your server to your local computer/phone.
