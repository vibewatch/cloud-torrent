# Product UX & Design System

**[简体中文](design-system.zh-CN.md)** · **[Docs Hub](../README.md)** · **[Architecture Overview](../architecture/overview.md)**

This document defines Cloud Torrent's product principles, information architecture, visual design tokens (`web/src/tokens.css`), Calm UI error gate, accessibility standards, and English/Chinese terminology contract.

---

## 1. Core Design Principles

1. **Beginner-Friendly Surface, Deep Server Observability:** End users see plain everyday wording (`Original`, `Compatible playback`, `Clear dialogue`, `HDR balance`) instead of FFmpeg flags or scraper errors; detailed telemetry goes to structured server logs (`[playback]`, `[playback-client]`) and sanitized `/api/diagnostics`.
2. **Client-First Processing:** Video grading, sharpening, debanding, HDR tone-mapping, VR projection, Ambilight, audio DSP, virtual audio selection, and subtitle/PGS rendering execute in the browser—reserving server CPU/GPU encoding strictly as a compatibility or bandwidth fallback.
3. **Explicit File Ownership:** Downloading, inspecting, playing, and organizing into the permanent library are distinct actions. Editing paths never moves files; background scans never rename stored media.
4. **Icon-Driven Clarity:** Dense toolbars and rows use crisp `24×24` stroke SVG icons (`web/src/icons.tsx`) paired with translated `aria-label` and `title` (`data-tooltip`) tooltips across desktop and `320px` mobile viewports.
5. **Single-Binary Self-Containment:** Zero external font/CDN requests; variable fonts (`Mona Sans` + Unicode-subsetted `Noto Sans SC`) and all assets embed directly in the Go binary.
6. **True Bilingual Parity (`en` & `zh-CN`):** Both languages are first-class co-designed experiences across UI strings, compact badges, metadata fallbacks, and subtitle decoding.

---

## 2. Information Architecture

```mermaid
flowchart LR
    A["Movies & TV\n(?view=movies)"] -->|"Pick edition /\nWatchlist"| C["Downloads\n(/?view=library)"]
    B["Resource search\n(?view=discover)"] -->|"Add link /\nChoose files"| C
    C -->|"Inspect -> Preview -> Confirm\n(or Auto-Import)"| D["Media library\n(?view=media)"]
    C -.->|"Direct / Sequential Stream"| P["Cinema Player"]
    D -->|"Continue Watching / Gallery"| P
```

| View | Desktop Label | Mobile Label | Boundary |
| --- | --- | --- | --- |
| `?view=movies` | **Movies & TV** | **Discover** | Current-year discovery wall + Watchlist; never exposes disk paths. |
| `?view=discover` | **Resource search** | **Search** | Multi-protocol federated search (BitTorrent, Magnet, eD2K, KAD) with domain channel presets. |
| `/?view=library` (default) | **Downloads** | **Downloads** | Unified live transfers + download directory + media inspection & import. |
| `?view=media` | **Media library** | **Library** | Stored-only Movies / TV Series / Music gallery (`storage=stored`); zero staging actions. |
| `?view=settings` | **Settings** | **Settings** | Four focused tabs with sticky dirty-state save/discard bar. |

### Connection Hygiene
Leaving **Movies & TV** or opening a title detail modal cancels inactive wall poster loads and in-flight Chinese metadata requests so browser HTTP connections stay free for the active screen; returning restores native lazy loading cleanly without marking cancellations as errors.

---

## 3. Visual Design System (`web/src/tokens.css`)

`web/src/tokens.css` is the single source of truth for typography, colors, spacing, radii, shadows, and layering. `tests/unit/design-system.test.mjs` enforces that literal colors, font sizes, radii, and shadows do not leak into component CSS.

### Typography Scale (`14px` Control Floor)

Latin uses self-hosted **Mona Sans**; Simplified Chinese uses self-hosted **Noto Sans SC Variable** (`--font-synthesis: none`, `font-display: swap`). All sizes are `rem`-based:

| Role | Size Token | Weight Token | Default (16px root) |
| --- | --- | --- | --- |
| Selected detail title | `--text-display` | `--weight-display` | `24px / 700` |
| Page / section heading | `--text-heading` | `--weight-heading` | `20px / 600` |
| Subheading | `--text-title` | `--weight-title` | `16px / 600` |
| Card / row title | `--text-body` | `--weight-title` | `14px / 600` |
| Body / input value | `--text-body` | `--weight-body` | `14px / 400` |
| **All interactive controls** (buttons, compact buttons, tabs, selects, popup options) | `--text-control` | `--weight-control` | **`14px / 600`** |
| Field / switch label | `--text-meta` / `--text-body` | `--weight-label` | `13px` / `14px` (`500`) |
| Timestamp / tooltip / player time | `--text-caption` | `--weight-caption` | `12px / 400` |
| Status pill badge | `--text-caption` | `--weight-badge` | `12px / 500` |

- **Compact controls (`button.small`) reduce height/padding (`32px` vs `40px`), never font size.**
- On mobile (`<= 680px`), controls expand to `44px` touch targets and editable inputs become `16px` to prevent iOS auto-zoom.
- Hover or active selection never alters font weight, size, or letter spacing.

### Color, Spacing & Status Pills

| Concern | Shared Tokens |
| --- | --- |
| Surfaces | `--page`, `--surface`, `--surface-soft`, `--surface-raised`, `--surface-selected` |
| Ink | `--ink`, `--ink-secondary`, `--muted`, `--ink-inverse` |
| Accent & Semantics | `--accent`, `--accent-hover`, `--green`, `--orange`, `--red` |
| Status Pills | Solid `--status-ready-bg`, `--status-active-bg`, `--status-warn-bg`, `--status-new-bg`, `--status-neutral-bg` with `--ink-inverse` and concise 1–2 word labels (`New`/`新`, `Ready`/`就绪`, `Downloading`/`下载中`) |
| Spacing & Radii | `--space-1`..`--space-12` (`2..64px`), `--radius-small/item/control/panel/dialog` (`4/6/8/12/16px`) |
| Icons | `--icon-size` (`18px`), `--icon-size-control` (`20px`), `--icon-size-navigation` (`24px`); every SVG subpath starts inside `24×24` `viewBox` |

---

## 4. Calm UI & Error-Handling Gate

External trackers, scrapers, and metadata providers frequently throttle or drop connections. UI feedback obeys a strict **Actionability Gate**:

| Category | UI Behavior | Observability |
| --- | --- | --- |
| **Transient / Self-Healing** (missing `zh-CN` synopsis, background catalog poll hiccup, `AbortError` during rapid track switch, indexer failover) | **Silent in UI.** Preserve cached/original fields and retry with backoff in the background. | `console.warn` (`[catalog-metadata]`) + server `[playback]` / health metrics |
| **Scoped User Action Failure** (clicking **Test** on an API key, unreachable `.torrent` URL, 0 online subtitle hits) | **Calm inline message** next to the owning control with one-click **Retry**. | Server request log + `X-Request-ID` |
| **Action-Required Blocker** (disk full, overlapping import lock, unplayable format without FFmpeg, destructive delete) | **Explicit warning or confirmation dialog** with plain-language next step (`Cancel` focused by default). | `/healthz`, `/api/diagnostics`, server error log |

### 4.1 UI Interaction & Feedback Best Practices

Every view, form, filter bar, modal, and background poller must adhere to these seven lifecycle invariants:

1. **Bounded Inline Error Lifecycle:** Inline validation and submission errors (`.dialog-error`, `.torrent-error`, `#search-status[role="alert"]`) stay visible while the user reads them (never auto-disappearing on a short toast timer), provide an explicit dismiss control (`×`) on persistent error banners, and **automatically clear** as soon as the user edits the offending field, switches tabs/views, closes the owning modal, or completes a successful submission.
2. **Non-Destructive Filtering & State Continuity:** Switching client-side filters or protocol/channel presets after loading results must filter in place when the current payload already covers the scope, or seamlessly re-query when switching to unfetched providers—never silently discarding results into an empty screen. Starting a new search or clicking **Reset** must reset all secondary client filters (`protocol`, `size`) together.
3. **Zero-Flicker Background Polling:** Periodic polling and WebSocket updates must diff data signatures before touching the DOM, preserve keyboard focus, scroll position, open menus, and unsaved form drafts, and never replay entrance animations or unmount/remount active controls.
4. **Clean Modal Hygiene:** Closing any detail, matcher, or confirmation modal must clear transient per-modal error/status banners, restore scroll position without reloading the underlying page, and return keyboard focus to the trigger control.
5. **Single-Contract Frontend↔Backend Schemas:** Every form field name, value type, validation bound (e.g., interval minimums), and response summary count must match the Go handler contract and be covered by automated Go + E2E tests.
6. **Predictable Loading & Optimistic Transitions:** Disable only the submitting control (with clear progress text such as `Saving…` / `Searching…`) while keeping surrounding navigation responsive; cancel superseded requests via `AbortController`.
7. **Token & Bilingual Parity by Construction:** Use semantic tokens from `web/src/tokens.css` (never raw colors/font-sizes/radii in component CSS) and translate every new label, error, and `aria-label` in `web/src/zh-CN.ts`.

---

## 5. Interaction & Player OSD Contracts

- **Top-Layer Popovers:** Custom select menus (`web/src/ui-controls.ts`) and Video.js menus (`.vjs-menu-content`) render via HTML Popover API (or inside active `<dialog>` / `#video` fullscreen hosts) so overflow-clipped panels or mobile navbars never cut them off.
- **Minimal Plex-Inspired Player OSD:**
  - `.player-heading-actions` exposes at most **Picture-in-Picture** (desktop video) and **Close** (re-hosted inside `#video` in fullscreen).
  - `#player-tools` in `.vjs-control-bar` exposes only **Audio track**, **Subtitles**, and **Playback settings**.
  - Secondary actions (**Compatible playback**, **Capture frame**, **Save original**, **Shortcuts**, subtitle upload/search) live inside the bounded `#player-studio` popover.
- **Polling Stability:** Background refreshes preserve keyboard focus, open menus, manual scroll positions, and unsaved input drafts, and never replay list-entry animations (`prefers-reduced-motion` respected).

---

## 6. Bilingual Terminology Contract (`web/src/zh-CN.ts`)

All text translates through `t(...)` during React render or controller updates—never via post-render DOM patching:

| Concept | English (`en`) | Simplified Chinese (`zh-CN`) |
| --- | --- | --- |
| Discovery Catalog | `Movies & TV` | `影视发现` |
| Watchlist | `Watchlist` | `追剧关注` |
| Federated Search | `Resource search` | `资源搜索` |
| Unified Transfer & Staging Workspace | `Downloads` | `下载` |
| Stored Media Gallery | `Media library` | `媒体库` |
| Explicit Organization Flow | `Organize & import` | `整理并入库` |
| Metadata Binding Tool | `Match metadata` | `匹配影视信息` |
| Server Transcode Fallback | `Compatible playback` | `兼容模式播放` |
| Browser File Download | `Save to device` | `保存到设备` |
