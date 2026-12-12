# Media Library & Organized Import

**[简体中文](media-library-and-import.zh-CN.md)** · **[<- Discovery & Downloads](discovery-and-downloads.md)** · **[Next: Cinema Player ->](cinema-player.md)**

Cloud Torrent keeps your raw download workspace (**Downloads**) strictly separated from your permanent cinema gallery (**Media library**). Completed files are never moved or renamed behind your back unless you explicitly confirm an import or opt into hands-free auto-import.

![Media Library](../images/media-library.png)

---

## 1. Staging Workspace vs Media Library

| Aspect | Downloads (`/?view=library`) | Media library (`/?view=media`) |
| --- | --- | --- |
| **Backed by** | `DownloadDirectory` (staging root) | One or more named `MediaDirectories` (`storage=stored`) |
| **Contents** | Active transfers, archives, extras, season packs, incomplete leftovers | Curated **Movies**, **TV Series**, and **Music** only |
| **Actions** | Pause/resume, file selection, inspect media, **Organize & import**, delete | Browse posters, compact **Continue watching** filter, favorites, next-unwatched episode resume, Genre/Year/Cast/Director filters, **Match metadata**, remove |

---

## 2. Inspecting Media & Matching Metadata

1. Make sure at least one **Library folder** exists in **Settings -> Storage & downloads**.
2. In **Downloads**, click any completed video/audio file (or choose `⋯` -> **Inspect media**).
3. Cloud Torrent automatically samples **12 visual preview frames** so you can verify video quality, aspect ratio, and burned-in captions at a glance.
4. If a title lacks a poster or synopsis (or matched the wrong film), expand **Match metadata** (`匹配影视信息`), search by title, year, IMDb ID (`tt...`), or Douban ID, and bind the exact record—either for one file or an entire TV series folder. Douban/IMDb bridging keeps library status badges synchronized back on **Movies & TV**.

---

## 3. Safe Preview-and-Confirm Import Flow

Every organized import—single file, containing folder, or full season pack—runs through the same two-step **read-only preview -> cryptographic confirmation token** contract:

```mermaid
sequenceDiagram
    actor User
    participant UI as Inspection / Import Editor
    participant API as Canonical Import Planner
    participant FS as Downloads & Media Disk

    User->>UI: Choose Category, Title/Year/Season, Scope & Library Folder
    UI->>API: GET /api/media-library/{id}/import (read-only)
    API-->>UI: Exact target paths + matched subtitles + excluded clips + token
    Note over UI: Editing any field invalidates the token
    User->>UI: Click "Confirm import"
    UI->>API: POST /api/media-library/{id}/import (with token)
    API->>API: Recompute token, verify source fingerprints & zero collisions
    API->>FS: Hardlink (same volume) or temp copy + fsync + atomic rename
    API->>FS: Stop completed seed task, remove source, prune empty dirs
    API-->>UI: Stored library item (same stable ID & 12 previews preserved)
```

### Step-by-Step

1. Open **Organize & import** in the media inspection view.
2. Verify **Category** (`Movies`, `TV Series`, or `Music`), **Title**, **Year** (for movies) or **Season / Episode** (for TV), destination **Library folder**, and **Import scope** (`Selected file`, `Containing folder`, or `Whole download folder`).
3. Click **Preview destination names** to inspect:
   - Exact canonical destination paths.
   - Matching subtitle sidecars (`.srt`, `.vtt`, `.ass`, `.ssa`, `.sup`) that will move alongside the video.
   - Excluded non-feature files (samples, trailers, featurettes, bonus clips, loose audio) that stay untouched in Downloads.
4. Click **Confirm import**.
   - **Zero extra disk space on the same filesystem:** Linux/macOS same-volume imports use instant hard links before safely cleaning up the source.
   - **Zero overwrites:** Collisions with existing library files are rejected automatically.
   - **Stable IDs & previews:** Your media item keeps its ID, watch progress, and 12 sampled previews across the move.

---

## 4. Canonical Naming Rules

Cloud Torrent generates clean, dot-separated filenames that preserve important technical tags while stripping noisy release-group tags:

| Category | Destination Layout | Example |
| --- | --- | --- |
| **Movies** | `Movies/<Title> (<Year>)/<Title>.<Year>[.<Tags>].<ext>` | `Movies/Dune Part Two (2024)/Dune.Part.Two.2024.2160p.WEB-DL.HDR10.HEVC.mkv` |
| **TV Series** | `TV/<Show>/Season <NN>/<Show>.S<NN>E<NN>[.<Tags>].<ext>` | `TV/Breaking Bad/Season 05/Breaking.Bad.S05E14.1080p.BluRay.x264.mkv` |
| **Music** | `Music/<Artist>/<Album>/<Track>.<ext>` | `Music/Hans Zimmer/Interstellar/01 - Dreaming of the Crash.flac` |

### Key Naming Guarantees

- **Preserved technical tags:** Resolution (`2160p`, `1080p`), source (`BluRay`, `WEB-DL`, `REMUX`), video codec (`HEVC`, `x265`, `x264`, `AV1`), dynamic range (`DV`, `HDR10+`, `HDR`), and audio (`Atmos`, `DTS-HD.MA`, `TrueHD`, `DDP5.1`).
- **No guessing:** Cloud Torrent never invents missing movie years or renames already-stored files during background scans.
- **Smart exclusions:** Batch movie/TV imports automatically skip trailers, sample clips, featurettes, and standalone audio files, listing every exclusion and its reason in the read-only preview.
- **Shared subtitles protected:** Source subtitle files stay in Downloads if another unimported video file still references them.

---

## 5. Hands-Free Auto-Import (Optional)

If you want recognized completed movies and TV episodes to move into your default library folder automatically once verified:

1. Configure a default **Library folder** in **Settings -> Storage & downloads**.
2. Turn on **Auto-import completed downloads** in **Settings -> Playback & automation**.
3. Only clearly identified movies (with release year) and TV episodes (with `SxxExx`) are auto-imported—personal clips, archives, and ambiguous folders remain safely in **Downloads**.
