# Cloud Torrent — End-User Guide

**[简体中文用户指南 (Simplified Chinese Guide)](USER_GUIDE.zh-CN.md)** · **[Design Document](DESIGN.md)** · **[Architecture Document](ARCHITECTURE.md)**

Cloud Torrent is your personal, self-hosted download center and cinema library. You can discover newly released movies and TV episodes, search across global resource networks, download files directly to your server (via BitTorrent, eMule/eDonkey, or direct HTTP/HTTPS links), and watch 4K HDR videos with multi-audio and subtitles right in your web browser—without copying large files to your phone or laptop.

---

## Table of Contents

1. [Quick Start](#1-quick-start)
2. [Navigating the Interface](#2-navigating-the-interface)
3. [Discovering Movies, TV Series & Using Watchlist](#3-discovering-movies-tv-series--using-watchlist)
4. [Searching Resources](#4-searching-resources)
5. [Adding & Managing Downloads](#5-adding--managing-downloads)
6. [Inspecting & Importing into Your Media Library](#6-inspecting--importing-into-your-media-library)
7. [Watching Videos & Listening to Audio](#7-watching-videos--listening-to-audio)
8. [Subtitles & Audio Tracks](#8-subtitles--audio-tracks)
9. [Player Keyboard Shortcuts](#9-player-keyboard-shortcuts)
10. [Settings & Optional Integrations](#10-settings--optional-integrations)
11. [Troubleshooting & FAQ](#11-troubleshooting--faq)

---

## 1. Quick Start

### Option A: Docker (Recommended)

Docker includes everything needed for playback and subtitle rendering out of the box:

```sh
docker run -d --name cloud-torrent \
  -p 3000:3000 \
  -p 50007:50007/tcp -p 50007:50007/udp \
  -v cloud-torrent-config:/config \
  -v cloud-torrent-downloads:/downloads \
  -v cloud-torrent-media:/media \
  ghcr.io/huangyingting/cloud-torrent:latest
```

Open **`http://localhost:3000`** (or your server's IP address on port `3000`) in Chrome, Edge, Safari, or Firefox.

### Option B: Standalone Binary

Download the release binary for Linux, macOS, or Windows and run:

```sh
./cloud-torrent --port 3000 \
  --config-path /path/to/config/cloud-torrent.json \
  --download-directory /path/to/downloads \
  --media-directory /path/to/media
```

> **Tip:** Install `ffmpeg` and `ffprobe` on your server so Cloud Torrent can switch multi-audio tracks seamlessly, extract embedded subtitles, and play any video format in your browser.

---

## 2. Navigating the Interface

Cloud Torrent is organized around four main tabs at the top of the screen (shown at the bottom on mobile phones):

| Tab (Desktop) | Mobile Label | Chinese UI (`中文`) | What It Does |
| --- | --- | --- | --- |
| **Movies & TV** | **Discover** | **影视发现** | Browse current movie & TV releases with posters, ratings, cast, plot summaries, and your **Watchlist**. |
| **Search torrents** | **Search** | **种子搜索** | Search across 33+ public sources, eD2K networks, and custom indexers by keyword and channel. |
| **Files & downloads** | **Files** | **文件与下载** | Add links, monitor active downloads, browse downloaded folders, play files, or organize them into your library. |
| **Media library** | **Library** | **媒体库** | Your clean, permanent gallery of organized **Movies**, **TV Series**, and **Music**, plus **Continue watching**. |

### Top-Right Header Controls

- **Server Status (pulse icon):** Opens a live popover showing connection status, app version, CPU/memory usage, current download speed, active tasks, and free disk space.
- **Language Switch (`EN` / `中文`):** Switches the entire interface—and movie/TV plot & title metadata—between English and Simplified Chinese.
- **Settings (gear icon):** Opens storage, speed limits, API keys, indexers, and playback preferences.

---

## 3. Discovering Movies, TV Series & Using Watchlist

Open **Movies & TV** (`影视发现`) to browse newly published releases worth watching:

1. **Switch Feeds:** Choose **Movies**, **TV Series**, or **Watchlist** at the top.
2. **Filter & Sort:** Filter by genre, minimum rating, or release quality, or search by title, actor, or director.
3. **Inspect a Title:** Click any poster card to view:
   - Synopsis, director, cast stars, release year, runtime, and ratings.
   - Available download editions with clear quality badges (`4K`, `1080p`, `HDR`, `DV`, `Chinese Sub`, and `CAM` warnings for low-quality theater recordings).
4. **Download or Choose Files:**
   - Click the **Download** icon on any edition to start downloading immediately to your server.
   - Click **Choose files** if a release contains multiple files and you want to pick specific episodes or skip extras.
5. **Follow with Watchlist (`Watchlist / 追剧关注`):**
   - Click **Add to watchlist** on any movie or TV series.
   - **Automatic Quality Upgrade (Movies):** If only a lower-quality edition is available today, enable auto-upgrade so Cloud Torrent automatically grabs a clean `1080p`/`4K` release once published.
   - **Episode Following (TV Series):** Cloud Torrent tracks newly aired episodes for followed shows and can download them automatically.

---

## 4. Searching Resources

Open **Search torrents** (`种子搜索`) when you want to find a specific movie, show, book, game, anime, or Linux ISO:

1. **Pick a Channel Preset:** Choose **All channels**, **Film & TV**, **Anime**, **Books & Archives**, **Games**, or **Software & OS** to focus search sources.
2. **Enter Keywords:** Type a title, IMDb ID (`tt...`), or episode code (such as `Show Name S02E05`) and press **Search**.
3. **Review Results:** Results are automatically deduplicated and ranked by health, seeders, and quality. Protocol badges distinguish **BitTorrent**, **eD2K**, and **HTTP** direct links.
4. **Start Transfer:** Click the **Add** icon to download immediately, or **Choose files** to inspect the torrent's file list before downloading.

---

## 5. Adding & Managing Downloads

Open **Files & downloads** (`文件与下载`) to manage all transfers and server download folders in one unified view.

### Supported Download Links & Files

You can add any of the following in the **Quick Add** bar at the top:

- **BitTorrent Magnet Links:** `magnet:?xt=urn:btih:...` (supports BitTorrent v1, v2, and hybrid torrents; you can also paste multiple magnet links on separate lines at once).
- **eMule / eDonkey Links:** `ed2k://|file|Name|Size|MD4Hash|/` (single or multi-line batches), plus `ed2k://|server|...` and `ed2k://|serverlist|...` (`server.met` / `.met.gz`) to add eD2K servers.
- **Direct HTTP / HTTPS Links:** Direct links to `.mp4`, `.mkv`, `.iso`, `.zip`, `.flac`, or any downloadable file—resumable if interrupted.
- **`.torrent` Files or URLs:** Click **Choose .torrent files** or drag-and-drop `.torrent` files anywhere into the browser window.

> **Shortcut:** While viewing **Files & downloads**, pressing **`Ctrl+V` / `Cmd+V`** anywhere outside a text box immediately submits copied `magnet:` or `ed2k:` links.

### Selecting Specific Files Before Downloading

- Check **Select files before downloading** before adding a torrent (or click **Choose files** on a search result).
- Once metadata arrives, the folder expands automatically so you can check only the episodes or files you want and confirm.

### Filtering by Scope Pills

Use the scope pills above the list to focus your workspace without leaving the page:

- **All:** Every folder, completed file, and active transfer in your download directory.
- **Downloading:** Currently downloading, queued, or paused transfers.
- **Completed:** Finished, verified files ready to watch or import.
- **Seeding:** Completed BitTorrent/eD2K tasks actively sharing with peers.
- **Incomplete:** Partial leftover files kept from cancelled transfers so you can clean them up anytime.

### Pausing, Stopping Seeding & Cancelling

- **Pause / Resume:** Pause individual transfers or use **Pause all** / **Resume all**.
- **Stop Seeding:** Removes the sharing task while keeping your completed files untouched.
- **Cancel an Unfinished Download:** If partial files were already written to disk, Cloud Torrent asks whether you want to:
  - **Cancel & delete files** (deletes unfinished files cleanly while protecting any completed sibling files), or
  - **Keep incomplete files** (marks them under the **Incomplete** scope).

---

## 6. Inspecting & Importing into Your Media Library

Cloud Torrent never moves or renames your downloaded files behind your back unless you confirm an import (or explicitly turn on hands-free auto-import in Settings).

### Why Import to Media Library?

- **Files & downloads** is your staging workspace (raw torrent folders, archive files, extras).
- **Media library** (`媒体库`) is your curated, ad-free cinema shelf organized cleanly as:
  - `Movies/The Matrix (1999)/The.Matrix.1999.1080p.BluRay.x264.mkv`
  - `TV/Breaking Bad/Season 05/Breaking.Bad.S05E14.1080p.WEB-DL.mkv`
  - `Music/Artist/Album/01 - Track.flac`

### How to Organize & Import

1. Make sure at least one **Library folder** is configured in **Settings -> Storage & downloads**.
2. In **Files & downloads**, click a completed video or audio file (or open `⋯` -> **Inspect media**).
3. If movie/TV poster & plot info is missing, use **Match metadata** to search TMDB/TVmaze by title and year and link the exact film or show.
4. Under **Organize & import**:
   - Confirm the **Category** (`Movies`, `TV Series`, or `Music`), **Title**, and **Year** (or **Season / Episode**).
   - Choose the scope: just the **Selected file**, its **Containing folder**, or the **Whole download folder** (great for full TV seasons—trailers and sample clips are automatically excluded).
5. Click **Preview destination names** to review the exact target filenames and matching subtitle files.
6. Click **Confirm import**. On the same disk volume, Linux imports use instant hard links (taking zero extra disk space and finishing immediately).

---

## 7. Watching Videos & Listening to Audio

Click **Play** on any completed file in **Media library** or **Files & downloads** (or choose **Stream now** from `⋯` on an active download to begin watching sequentially while it downloads!).

### Clean, Cinema-First Controls

The player stays uncluttered while giving you full studio control when needed:

- **Top Overlay Bar:** Video title, format badges (`4K`, `HDR`, `HEVC`, `5.1`), **Picture-in-Picture** (desktop), and **Close**.
- **Bottom Control Bar:**
  - **Previous / Next** episode buttons (when playing multi-episode folders or series), adaptive **Rewind / Fast-forward**, **Play / Pause**, and **Volume**.
  - **Audio Track** selector (speaker/waveform icon).
  - **Subtitles** selector (CC icon).
  - **Playback Settings** (slider/gear icon) — opens the compact **Studio** panel.
- **Smart Prompts:**
  - **Continue Watching:** Your playback position syncs across devices automatically and appears at the top of **Media library**.
  - **Skip Intro & Chapters:** MKV/MP4 chapter markers appear on the timeline, with a one-click **Skip intro** button when intro chapters are detected.
  - **Up Next:** Prompts to start the next episode seamlessly at the end of an episode.
  - **Hold for 2× Speed:** Press and hold on the video (or hold Space on supported gestures) for temporary 2× speed.

### Inside Playback Settings (Studio Panel)

Click the **Playback settings** button in the bottom-right corner of the player:

- **Picture & view:**
  - **Video quality:** `Original` (zero-loss direct quality), `1080p HD`, `720p`, or `480p Saver` (ideal for slow mobile connections).
  - **Picture style & enhancement:** `Standard`, `Cinema warm`, `Vivid`, `Night comfort`, **Ambient glow** (Ambilight), **Clarity boost** (sharpening), **Smooth gradients** (debanding), **HDR balance** (automatic HDR-to-SDR tone-mapping on standard screens), and **Detail upscale**.
  - **View mode, framing & orientation:** `180° Panorama` / `360° VR` drag-to-look, `Fit` / `Fill crop` / `16:9` / `21:9` / `4:3`, **Rotate 90°**, **Mirror**, **Zoom**, Brightness/Contrast/Saturation sliders, **Loop A–B**, and **Sleep timer**.
  - **Open in app:** One-click launch into **IINA** (macOS), **VLC**, **PotPlayer** (Windows), or `.m3u` stream playlist.
- **Sound:**
  - **Volume boost** (`100%` up to `300%` for quiet movies).
  - **Sound mode:** `Standard`, `Clear dialogue` (boosts voices), `Night mode` (softens loud explosions), `Cinema bass`, and **Spatial sound**.
  - **5-Band Equalizer**, **Channel output** (`Stereo`, `Mono`, `Left`, `Right`), and **Audio sync** (`±0.1s` lip-sync adjustment).
- **Subtitles:** Upload local subtitle files, search **Online subtitles**, enable **Secondary subtitle (bilingual)** to read two languages simultaneously, adjust **Subtitle timing sync**, and customize font size, vertical lift, and background style.
- **Chapters & marks:** Jump to embedded chapters or save personal timestamp bookmarks.

---

## 8. Subtitles & Audio Tracks

### Switching Audio Tracks

- Click the **Audio track** menu on the bottom bar to switch between languages (e.g., Cantonese, Mandarin, English, Japanese) or commentary tracks.
- Cloud Torrent switches audio tracks directly without degrading video quality—even on `4K HEVC` `.mkv` and `.mp4` files.

### Using Subtitles

- **Automatic Discovery:** Embedded subtitles (including Blu-ray PGS image subtitles and ASS/SRT tracks) and sidecar subtitle files in the same folder load automatically, with Chinese tracks prioritized at the top when available.
- **Encoding Support:** Simplified/Traditional Chinese files encoded in `UTF-8`, `UTF-16`, `GB18030`/`GBK`, or `Big5` are detected and decoded automatically without garbled characters.
- **Add Your Own File:** Open **Playback settings -> Subtitles -> Add subtitle file** to load `.srt`, `.vtt`, `.ass`, `.ssa`, or `.sup` from your device.
- **Search Online Subtitles:** Click **Online subtitles** to search and apply matching subtitles by movie hash or title in two clicks.
- **Bilingual Subtitles:** Choose a primary subtitle on the bottom bar and a **Secondary subtitle** in **Playback settings -> Subtitles** to display both languages at once.

---

## 9. Player Keyboard Shortcuts

Press **`?`** while the player is open to view shortcuts anytime:

| Key | Action |
| --- | --- |
| `Space` or `K` | Play / Pause |
| `←` / `→` | Seek backward / forward (adaptive step based on video length) |
| `J` / `L` | Double-step seek backward / forward |
| `0` – `9` | Jump to 0% – 90% of video duration |
| `Home` / `End` | Jump to start / end |
| `↑` / `↓` | Volume up / down (`5%`) |
| `M` | Mute / Unmute |
| `F` | Toggle Fullscreen |
| `P` | Toggle Picture-in-Picture |
| `C` | Toggle Subtitles on / off |
| `[` / `]` | Shift subtitle timing (`-0.1s` / `+0.1s`) |
| `,` / `.` | Step backward / forward one frame (pauses video) |
| `<` / `>` | Decrease / increase playback speed (`±0.25×`) |
| `A` | Cycle aspect ratio (`Fit`, `Fill`, `16:9`, `21:9`, `4:3`) |
| `R` | Rotate video `90°` |
| `V` | Cycle sound mode (`Standard`, `Clear dialogue`, `Night`, `Cinema bass`) |
| `S` | Save PNG screenshot of current video frame |
| `B` | Add timestamp bookmark |
| `Escape` | Close open Studio/menu, exit Fullscreen, or close player |

---

## 10. Settings & Optional Integrations

Click the **Settings** gear icon in the top-right header to configure four clean sections:

1. **Storage & downloads:**
   - Set your **Server download folder** and **Library folders** (separate, non-overlapping absolute directories).
   - Set BitTorrent **Download / Upload speed limits (KiB/s)**, **Maximum simultaneous downloads**, **Retain completed torrent records**, and **Seeding** preferences.
   - View **Diagnostics** and export a sanitized health report if troubleshooting.
2. **API keys & metadata (All Optional):**
   - Cloud Torrent works out of the box using built-in public metadata sources.
   - Optionally add your own free **TMDB**, **OMDb**, or **OpenSubtitles** API keys for higher rate limits and online subtitle downloads, and click **Test** to verify connectivity.
3. **Torrent indexers:**
   - View live health pills for built-in indexers and configure custom mirror domains if your ISP blocks a site.
   - Add Jackett-free custom **HTML scrapers**, private-tracker **Passkey RSS feeds**, or **Torznab** endpoints.
   - Import custom eD2K `server.met` / `.met.gz` server lists.
4. **Playback & automation:**
   - Prefer direct streaming (`Original` quality), choose hardware acceleration (`Auto`, `NVENC`, `QSV`, `VAAPI`), enable hands-free **Auto-import completed downloads** into your Media Library, and toggle automatic Chinese subtitle sidecar saving.

---

## 11. Troubleshooting & FAQ

**Q: The video plays, or doesn't start, with missing picture or sound.**
- Open **Playback settings** (bottom-right icon in the player) and click the **Compatible playback** icon button at the top of the panel. Cloud Torrent will automatically convert the stream on the server into universal H.264/AAC so any browser or phone can play it.
- If a file uses an exotic format and FFmpeg is not installed on your server, click **Open in app** (`VLC` / `IINA` / `PotPlayer`) or **Save original to device**.

**Q: Switching audio tracks takes a second on a large file—is it re-encoding the whole movie?**
- No. For standard `.mp4` and `.mkv` files, Cloud Torrent switches audio streams instantaneously or remuxes the container losslessly (`-c:v copy`) without re-encoding video quality.

**Q: Why don't completed downloads appear in Media Library automatically?**
- By default, completed files stay in **Files & downloads** until you inspect and **Confirm import** (so random archives, extras, or unfinished season packs never clutter your library). If you prefer hands-free importing for recognized movies and TV episodes, enable **Auto-import** under **Settings -> Playback & automation**.

**Q: A movie in my Media Library has the wrong poster or missing plot information.**
- Open the movie in **Media library**, expand **Match metadata**, type the title (and year if needed), and pick the exact match. Your choice is saved permanently.

**Q: How do I protect my server with a password?**
- Start Cloud Torrent with `--auth "username:strongpassword"` (or set the `AUTH=username:strongpassword` environment variable in Docker) and place it behind HTTPS (either via `--cert-path` / `--key-path` or a reverse proxy such as Caddy or Nginx).
