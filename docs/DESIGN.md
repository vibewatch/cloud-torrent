# Cloud Torrent — Product & UX Design Document

**[End-User Guide](USER_GUIDE.md)** · **[中文用户指南](USER_GUIDE.zh-CN.md)** · **[System Architecture](ARCHITECTURE.md)**

This document defines the product vision, user-experience philosophy, information architecture, visual design system, interaction invariants, and functional workflow contracts of Cloud Torrent.

---

## Table of Contents

1. [Product Vision & Core Design Principles](#1-product-vision--core-design-principles)
2. [Information Architecture & Lifecycle Navigation](#2-information-architecture--lifecycle-navigation)
3. [Visual Design System & Accessibility](#3-visual-design-system--accessibility)
4. [Calm UI & Error-Handling Philosophy](#4-calm-ui--error-handling-philosophy)
5. [Subsystem UX & Workflow Designs](#5-subsystem-ux--workflow-designs)
   - [5.1 Discovery Wall, Release Scoring & Watchlist](#51-discovery-wall-release-scoring--watchlist)
   - [5.2 Multi-Protocol Federated Search](#52-multi-protocol-federated-search)
   - [5.3 Unified Files & Downloads Workspace](#53-unified-files--downloads-workspace)
   - [5.4 Safe Media Inspection & Token-Bound Import Contract](#54-safe-media-inspection--token-bound-import-contract)
   - [5.5 Plex-Inspired Cinema Player & Client-First Studio](#55-plex-inspired-cinema-player--client-first-studio)
6. [Bilingual Localization & Terminology Contract](#6-bilingual-localization--terminology-contract)
7. [Key Design Trade-offs & Rejected Alternatives](#7-key-design-trade-offs--rejected-alternatives)

---

## 1. Product Vision & Core Design Principles

Cloud Torrent bridges two worlds that traditionally required maintaining half a dozen separate self-hosted containers (torrent daemon, eMule daemon, indexer proxy, release radar, media organizer, and streaming server): **effortless media acquisition** and **cinema-grade browser playback**.

Every product and engineering decision follows six core principles:

1. **Beginner-Friendly Surface, Deep Server Observability:**
   - End users should never be confronted with codec names, FFmpeg flags, muxing pipeline jargon, or transient upstream scraper errors.
   - UI labels use plain, everyday language (`Original`, `Compatible playback`, `Clear dialogue`, `HDR balance`), while detailed diagnostic telemetry is recorded in structured backend logs (`[playback]`, `[playback-client]`) and sanitized `/api/diagnostics` exports for troubleshooting.
2. **Client-First Media Processing, Zero Unnecessary Transcoding:**
   - Video color grading, sharpening, debanding, HDR-to-SDR tone-mapping, 180°/360° VR projection, Ambilight, audio boost/EQ/spatial sound, multi-audio track switching, and subtitle rendering (including Blu-ray PGS bitmaps and legacy Chinese charsets) execute directly in the browser via WebGPU/WebGL2, Web Audio API, WebAssembly, and virtual container header selection.
   - Server CPU/GPU encoding is reserved strictly as a last-resort compatibility fallback or explicit user bandwidth saver (`1080p` / `720p` / `480p`).
3. **Explicit, Non-Destructive File Ownership:**
   - Downloading a file, inspecting it, playing it, and organizing it into the permanent Media Library are distinct operations.
   - Storage paths never move existing files when edited, background scans never rename user-curated files, and cancelling or deleting tasks explicitly distinguishes between task metadata, unshared partial files, and completed sibling media.
4. **Icon-Driven Clarity Over Text Clutter:**
   - Dense lists, player chrome, and header toolbars use crisp `24×24` stroke icons paired with accessible `aria-label` and hover/focus tooltips (`title` / `data-tooltip`), keeping interfaces breathable on both widescreen desktops and `320px` mobile screens.
5. **Single-Binary Self-Containment:**
   - Zero external runtime daemons, zero CDN dependencies, and locally embedded fonts, icons, and scripts ensure instant, private loads even on air-gapped or restricted networks.
6. **True Bilingual Parity (`en` & `zh-CN`):**
   - English and Simplified Chinese are first-class co-designed experiences across UI strings, compact status pills, metadata fallbacks (`TMDB` / `Bangumi` / `Wikidata` / `Wikipedia`), and Chinese subtitle encoding detection.

---

## 2. Information Architecture & Lifecycle Navigation

The top-level navigation mirrors the natural four-stage media lifecycle, avoiding nested sidebars or fragmented "active transfers vs downloaded files" tabs:

```mermaid
flowchart LR
    A["1. Movies & TV\n(Discover & Watchlist)"] -->|"Pick edition /\nAuto-upgrade"| C["3. Files & downloads\n(Unified Transfers + Staging Tree)"]
    B["2. Search torrents\n(BT / eD2K / HTTP Search)"] -->|"Add link /\nChoose files"| C
    C -->|"Inspect & Confirm Import\n(or Hands-free Auto-import)"| D["4. Media library\n(Curated Movies / TV / Music)"]
    C -.->|"Direct / Sequential\nStream"| P["Cinema Player"]
    D -->|"Continue Watching /\nGallery Play"| P
```

### Primary Destinations

| Route / View | Desktop Label | Mobile Label | Role & Boundary |
| --- | --- | --- | --- |
| `?view=movies` | **Movies & TV** | **Discover** | Curated new-release wall for Movies & TV Series plus the **Watchlist** tab. Never exposes filesystem paths. |
| `?view=discover` | **Search torrents** | **Search** | Ad-hoc keyword search with domain channel presets (`All`, `Film & TV`, `Anime`, `Books & Archives`, `Games`, `Software & OS`). |
| `/?view=library` (default `/`) | **Files & downloads** | **Files** | Unified server download folder + live transfer workspace (`All`, `Downloading`, `Completed`, `Seeding`, `Incomplete` scope pills). Owns completed-file inspection and **Organize & import**. |
| `?view=media` | **Media library** | **Library** | Stored-only **Movies / TV Series / Music** gallery (`storage=stored`) with **Continue watching** shelf. Contains zero staging clutter or Keep/import prompts. |
| `?view=settings` | **Settings** (header icon) | **Settings** | Standalone configuration view with four focused tabs (`Storage & downloads`, `API keys & metadata`, `Torrent indexers`, `Playback & automation`) and sticky dirty-state save bar. |

### Navigation & Viewport Ergonomics

- **Header Restraint:** The top header holds only the Home brand link, the 4 primary navigation tabs (moved to a fixed bottom bar on mobile), **Server status** popover trigger, **Language switch**, and **Settings** button—no permanent status banners or footers stealing vertical space.
- **Connection Hygiene on Navigation:** Leaving **Movies & TV** or opening a title detail modal suspends background wall poster image loads and cancels in-flight metadata requests so browser HTTP connection pools remain free for the user's active screen; returning restores lazy loading seamlessly without marking cancelled images as errors.

---

## 3. Visual Design System & Accessibility

### Typography & Spacing Tokens (`web/src/tokens.css`)

- **14px Interactive Control Floor:** All interactive controls—buttons, inputs, tabs, select triggers, and popup menu options—use semantic `rem` tokens anchored at `14px` (`0.875rem`). Compact variants (`button.small`) reduce padding and height, **never** font size, preserving readability across CJK and Latin scripts.
- **Local Variable Fonts:** Embedded `Mona Sans` (Latin) and subsetted `Noto Sans SC` (Simplified Chinese) ensure consistent metrics across operating systems without Google Fonts requests.

### Solid Semantic Status Pills

Status badges across **Media library**, **Movies & TV**, and **Files & downloads** follow a unified high-contrast pill language:
- Solid semantic background tokens (`--status-ready-bg`, `--status-active-bg`, `--status-warn-bg`, `--status-new-bg`, `--status-neutral-bg`) paired with crisp white text (`var(--ink-inverse)`), no decorative brackets, and concise **1–2 word labels** (e.g., `New` / `新`, `Saved` / `已入库`, `Ready` / `就绪`, `Seeding` / `做种中`, `CAM`).
- Media library cards avoid multi-line metadata badge stacking so titles and artwork never get squeezed on narrow viewports.

### Top-Layer Popovers, Modals & Focus Management

- **Top-Layer Hosting:** Custom select popovers (`web/src/ui-controls.ts`) and Video.js track menus (`.vjs-menu-content`) mount using the browser HTML Popover API (or inside active `<dialog>` / `#video` fullscreen hosts) so `overflow: hidden` panels, sticky mobile navbars, and fullscreen video layers never clip or obscure menus.
- **Keyboard & Screen-Reader Parity:**
  - Settings tabs implement WAI-ARIA `tablist` roving `tabIndex` (`ArrowLeft`/`ArrowRight`/`Home`/`End`).
  - Destructive actions live inside a single accessible `⋯` action menu and always open an explicit confirmation step (`Cancel` focused by default).
  - Polling refreshes preserve keyboard focus, open select menus, scroll positions, and unsaved input drafts.

---

## 4. Calm UI & Error-Handling Philosophy

A media center relies on dozens of external torrent trackers, public HTML/API indexers, and community metadata/subtitle services that regularly experience ISP blocking, rate-limiting, or missing translations. Exposing raw network hiccups directly to end users creates alarm without offering any meaningful action.

Cloud Torrent enforces a strict **Actionability Gate** for UI feedback:

| Event Category | UX Behavior | Diagnostic Channel |
| --- | --- | --- |
| **Transient / Self-Healing Events** (missing Chinese plot translation, slow metadata mirror, background catalog poll timeout, mid-playback `ffprobe` timeout, `play()` `AbortError` during rapid track switch, indexer cooldown failover) | **Silent in UI.** Retain cached/original data, automatically fall back or schedule background backoff retry, and keep playback/browsing uninterrupted. | `console.warn` (`[catalog-metadata]`, `[watchlist]`) and server logs (`[playback]`, `[playback-client]`, provider health records). |
| **User-Initiated Scoped Failures** (clicking **Test** on an API key, submitting an unreachable `.torrent` URL, online subtitle query returning 0 matches, initial cold Watchlist load with zero cached data) | **Calm inline status** localized to the exact control or panel with a one-click **Retry** action. | Server structured request log + inline response message. |
| **Action-Required Blockers** (disk full, overlapping folder import lock, unplayable proprietary stream when FFmpeg is absent, destructive file deletion) | **Explicit banner or confirmation dialog** explaining the plain-language resolution (`Switch to compatible mode`, `Download original for VLC`, or confirm scope). | `/healthz` warning, `/api/diagnostics`, and server error log. |

---

## 5. Subsystem UX & Workflow Designs

### 5.1 Discovery Wall, Release Scoring & Watchlist

- **Freshness & Quality First:** The discovery catalog filters for current, watchable releases rather than dumping uncurated archival torrents. Each release edition is parsed (`internal/server/release_quality.go`) for resolution (`2160p`/`1080p`), dynamic range (`DV`/`HDR10+`/`HDR`), audio (`Atmos`/`7.1`/`5.1`), embedded/hardcoded Chinese subtitles, and theater-rip `CAM`/`TS` warnings.
- **Verified Metadata Enrichment:** Release candidates verify exact IMDb/year/type identity against TMDB, TVmaze, OMDb, Bangumi, Wikidata, and Chinese Wikipedia—disambiguating movie vs TV collisions before displaying cast, director, synopsis, or source attributions (`资料来源`).
- **Watchlist Automation:** Users can track upcoming or airing titles in the **Watchlist** tab. Movie entries support **Auto-upgrade** (replacing a provisional release once a clean 1080p/4K Web/BluRay edition appears); TV entries track aired `SxxExx` episodes and acquire new episodes automatically without duplicating already-downloaded or imported episodes.

### 5.2 Multi-Protocol Federated Search

- **Unified Protocol Surface:** Search federates BitTorrent indexers, live `eD2K Network` server queries, and direct HTTP archive/ISO sources into one ranked table.
- **Canonical Deduplication:** Duplicate results across mirrors are merged by canonical transfer identity (`btih`/`btmh` infohash or canonical SHA-1 of `ed2k|<MD4>|<size>` / HTTP URL), combining seeders and peer/WebSeed sources while preserving protocol badges.
- **Zero-Jackett Extensibility:** Users can add custom HTML regex/CSS magnet scrapers (supporting `{query}` and `{page}` placeholders), private-tracker Passkey RSS feeds, and Torznab endpoints directly in **Settings -> Torrent indexers** with instant **Test** validation.

### 5.3 Unified Files & Downloads Workspace

- **Folder-Transfer Fusion:** Instead of forcing users to bounce between a "Transfers" tab and a "File Manager" tab, active and seeding transfers fuse directly onto their corresponding top-level folder or file row in **Files & downloads**.
- **Unknown-Size & Protocol-Aware States:**
  - Chunked HTTP downloads without a `Content-Length` header display downloaded bytes and `Size unknown` with an indeterminate progress bar—never falsely jumping to `100%` or `Verifying files` mid-stream.
  - Non-uploading protocols (direct HTTP downloads, or BitTorrent/eD2K when peer upload is disabled) complete cleanly without showing misleading `Seeding` labels.
- **Three-Way Unfinished Cancellation:** Cancelling an unfinished transfer that has already created files presents a clear choice: **Cancel & delete files** (purging only unshared incomplete files while protecting finished siblings) vs **Keep incomplete files** (retaining partial files under the **Incomplete** scope pill).

### 5.4 Safe Media Inspection & Token-Bound Import Contract

- **Single Inspection Entry Point:** File rows never spam repeated "Import" modals across nested directories. Clicking a completed media item opens its dedicated inspection view with 12 sampled visual previews, an optional **Match metadata** search tool (for files lacking catalog metadata), and **Organize & import**.
- **Read-Only Preview -> Token Confirmation:**
  1. Selecting category (`Movies`, `TV Series`, `Music`), metadata, and scope (`file`, `folder`, or `group`) generates a **read-only naming preview** showing exact dot-normalized target paths (e.g., `Movies/Title (2024)/Title.2024.2160p.WEB-DL.HEVC.mkv`), matched subtitle sidecars, and excluded extras/samples.
  2. Editing any field invalidates the preview token.
  3. **Confirm import** submits the cryptographic preview token, ensuring the backend moves only the exact source fingerprints and destinations reviewed by the user—never overwriting existing library files.

### 5.5 Plex-Inspired Cinema Player & Client-First Studio

- **Decluttered Primary Chrome:**
  - Top heading exposes only the title, concise format pills, desktop **Picture-in-Picture**, and **Close** (re-hosted inside `#video` during browser fullscreen so top-bar controls stay interactive).
  - Bottom transport cluster exposes `Previous` / `-Skip` / `Play` / `+Skip` / `Next`, timeline with chapter ticks & hover timestamp, `Volume`, and just **three** right-hand icon triggers: **Audio track**, **Subtitles**, and **Playback settings**.
- **Bounded Studio Popover:** Clicking **Playback settings** opens a compact, tabbed popover (`Picture & view`, `Sound`, `Subtitles`, `Chapters & marks`) bounded cleanly between the top heading and bottom control bar, with icon quick-actions in its header (`Compatible playback`, `Capture frame`, `Save original`, `Keyboard shortcuts`).
- **Seamless Audio & Subtitle Switching:**
  - Switching audio tracks on multi-audio `.mkv`/`.mp4` files preserves playback time, active captions, and `Original` video quality via native `audioTracks`, zero-copy virtual container header track selection (`?audio=<index>`), or lossless multi-audio fMP4 HLS—never unexpectedly burning CPU to transcode video.
  - Subtitle tracks (embedded text, embedded/sidecar Blu-ray PGS `.sup` bitmaps, local uploads, and online OpenSubtitles matches) render entirely in the browser, prioritizing Chinese tracks and supporting simultaneous bilingual primary + secondary captions.

---

## 6. Bilingual Localization & Terminology Contract

All user-facing text passes through `t(...)` (`web/src/i18n.ts` + `web/src/zh-CN.ts`) during React render or controller updates—never via post-render DOM mutation. Canonical terminology pairs are enforced across views:

| Concept | English (`en`) | Simplified Chinese (`zh-CN`) |
| --- | --- | --- |
| Discovery Catalog | `Movies & TV` | `影视发现` |
| Watchlist | `Watchlist` | `追剧关注` |
| Federated Search | `Search torrents` | `种子搜索` |
| Unified Transfer & Staging Workspace | `Files & downloads` | `文件与下载` |
| Curated Stored Gallery | `Media library` | `媒体库` |
| Explicit Organization Flow | `Organize & import` | `整理并入库` |
| Metadata Completion Tool | `Match metadata` | `匹配影视信息` |
| Fallback Server Transcode Action | `Compatible playback` | `兼容模式播放` |
| Browser Download Copy | `Save to device` | `保存到设备` |

---

## 7. Key Design Trade-offs & Rejected Alternatives

1. **Unified `Files & downloads` Tree vs Separate `Transfers` & `File Manager` Tabs:**
   - *Rejected:* Keeping active downloads in one tab and on-disk folders in another forced users to mentally join two lists and wonder why a partially downloaded season folder appeared in both places.
   - *Chosen:* Fusing transfer state onto top-level filesystem rows with instant scope pills (`All`, `Downloading`, `Completed`, `Seeding`, `Incomplete`) gives one source of truth.
2. **Browser-Rendered Subtitles (Including WebAssembly PGS) vs Server Subtitle Burn-In:**
   - *Rejected:* Burning subtitles via FFmpeg `libass`/`overlay` forces a full video re-encode on every subtitle toggle, destroys 4K HDR quality, breaks instant seeking, and stalls multi-user servers.
   - *Chosen:* Extracting text and `.sup` PGS streams into windowed/cached browser tracks allows instant toggling, timing adjustment, font restyling, and bilingual dual-caption display at zero video CPU cost.
3. **Virtual Container Header Rewriting (`?audio=N`) vs Mandatory HLS Transcoding for Multi-Audio MKV/MP4:**
   - *Rejected:* Chromium browsers expose only the first `default` audio track in native `<video>` playback for many `.mkv`/`.mp4` files; naive servers transcode the entire movie via HLS whenever a user picks track 2.
   - *Chosen:* Dynamically rewriting Matroska EBML `FlagDefault`/`TrackEntry` order (with recomputed CRC-32) and MP4 `moov` `trak`/`tkhd` enablement flags in memory over `206 Partial Content` HTTP Range requests switches audio tracks in milliseconds with zero disk cache and zero remux/transcode overhead, escalating to lossless `-c:v copy` fMP4 HLS only if a container codec requires MSE.
