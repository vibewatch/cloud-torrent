# Cinema Player, Audio & Subtitles

**[简体中文](cinema-player.zh-CN.md)** · **[<- Media Library & Import](media-library-and-import.md)** · **[Next: Settings & Troubleshooting ->](settings-and-troubleshooting.md)**

Cloud Torrent ships a **client-first cinema player** powered by Video.js, WebGPU/WebGL2 shaders, Web Audio API DSP, and a WebAssembly Blu-ray PGS subtitle renderer—keeping playback crisp and instant without unnecessary server transcoding.

![Cinema Player with Bilingual Subtitles](../images/cinema-player.png)

---

## 1. How Playback Chooses the Fastest Path

Cloud Torrent probes your browser's hardware decode capabilities (`H.264`, 8-bit/10-bit `HEVC`, `Dolby Vision`, `AV1`) and picks the lowest-overhead tier automatically:

```mermaid
flowchart TD
    Play["Click Play"] --> Direct{"Browser plays container,\nvideo & chosen audio natively?"}
    Direct -->|"Yes (Default audio)"| T1A["Direct Play (HTTP 206 Range)\nZero server CPU · Original quality"]
    Direct -->|"Yes (Alternate audio in MKV/MP4)"| T1B["Zero-Copy Virtual Audio Header (?audio=N)\nInstant track switch · Original quality"]
    Direct -->|"No (e.g. DTS / TrueHD audio)"| Remux{"Browser decodes video\nvia MSE?"}
    Remux -->|"Yes"| T2["Lossless fMP4 HLS Remux (-c:v copy)\nZero video quality loss · Multi-audio"]
    Remux -->|"No (or explicit 1080p/720p/480p\nor Compatible playback)"| T3["Compatible Playback (H.264 + AAC HLS)\nGPU NVENC / QSV / VAAPI -> CPU fallback"]
```

- **Continue Watching, AirPlay & Episode Flow:** Resume positions and chosen audio tracks sync across devices via the **Continue watching** filter in **Media library**. Multi-episode folders expose **Previous / Next**, chapter ticks, **Skip intro**, and **Up Next**, and Safari/macOS/iOS devices support native **AirPlay**.
- **Press & Hold for 2× Speed:** Hold on the video surface for temporary 2× playback speed.

---

## 2. Playback Settings (Studio Panel)

Click the **Playback settings** gear icon in the bottom-right control bar to open the compact tabbed Studio panel:

### Picture & View
- **Video quality:** `Original` (zero-loss), `1080p HD`, `720p`, or `480p Saver` for limited mobile bandwidth.
- **Picture presets & GPU shaders:** `Standard`, `Cinema warm`, `Vivid`, `Night comfort`, **Ambient glow** (Ambilight), **Clarity boost** (CAS sharpening), **Smooth gradients** (16-bit debanding), **HDR balance** (ACES HDR-to-SDR tone-mapping on SDR displays), and **Detail upscale** (Catmull-Rom super-resolution).
- **Framing & VR:** `180° Panorama` / `360° VR` drag-to-look, aspect ratio (`Fit`, `Fill crop`, `16:9`, `21:9`, `4:3`), **Rotate 90°**, **Mirror**, **Zoom**, Brightness/Contrast/Saturation, **Loop A–B**, and **Sleep timer**.
- **Header quick actions:** One-click **Compatible playback**, **Capture frame (PNG)**, **Save original**, **Keyboard shortcuts**, and external launch into **IINA**, **VLC**, **PotPlayer**, or `.m3u` playlist.

### Sound (Web Audio DSP)
- **Volume boost:** Up to `300%` for quiet cinema mixes (safely downmixing 5.1/7.1 surround so center-channel dialogue is never lost).
- **Sound presets:** `Standard`, `Clear dialogue`, `Night mode`, `Cinema bass`, plus **Spatial sound** widener.
- **Fine tuning:** **5-Band Graphic Equalizer**, **Channel output** (`Stereo`, `Mono`, `Left`, `Right`), and **Audio sync** (`±0.1s` lip-sync delay).

### Chapters & Marks
- Jump directly to embedded MKV/MP4 chapters or save personal timestamp bookmarks.

---

## 3. Subtitles & Multi-Audio Tracks

### Subtitles (Always Browser-Rendered — Zero Video Re-Encode)

- **Instant Discovery:** Embedded text tracks (`SRT`, `ASS`/`SSA`, `WebVTT`), embedded & sidecar **Blu-ray PGS bitmap tracks** (`.sup`, decoded via WebAssembly onto a crisp overlay canvas), and folder sidecar files load automatically, sorting Chinese tracks first.
- **Sub-Second Extraction on 60 GB Remuxes:** Embedded tracks load a windowed slice around your playback position immediately while warming a persistent full-file subtitle cache in the background.
- **Automatic Chinese Charset Decoding:** `UTF-8`, `UTF-16`, `GB18030`/`GBK`, and `Big5` files decode cleanly with zero garbled characters.
- **Bilingual Dual Subtitles:** Pick a primary track in the bottom **CC** menu and a **Secondary subtitle** inside **Playback settings -> Subtitles** to read two languages simultaneously.
- **Smart Positioning & Normalized Styling:** Text subtitles, ASS styles, and track-level Blu-ray PGS bitmaps share normalized sizing, top-cue stacking, and anchoring across resolutions. Customize font size, vertical offset, timing sync (`[` / `]`), and clean borderless/transparent backgrounds; in fullscreen, captions clear both the control bar and letterbox bars intelligently.
- **Local & Online Subtitles (Shooter · ASSRT · OpenSubtitles):** Upload `.srt`/`.vtt`/`.ass`/`.ssa`/`.sup` from your device, or search **Online subtitles** across **Shooter SVPlayer** (file-hash matched, zero API key), **ASSRT** (optional `ASSRT_API_TOKEN`), and **OpenSubtitles** (optional `OPENSUBTITLES_API_KEY`). Multi-subtitle archives automatically prefer Simplified Chinese / bilingual tracks, and you can **Save permanently** (`POST /api/subtitles/save`) as a clean UTF-8 sidecar beside the video in one click.

### Seamless Audio Switching

Click the **Audio track** icon on the bottom bar to switch languages or commentary tracks—preserving your playback position, active subtitles, and `Original` video quality.

---

## 4. Keyboard Shortcuts

Press **`?`** while the player is open to inspect shortcuts anytime:

| Key | Action |
| --- | --- |
| `Space` or `K` | Play / Pause |
| `←` / `→` | Seek backward / forward (adaptive step based on video duration) |
| `J` / `L` | Double-step seek backward / forward |
| `0` – `9` | Jump to 0% – 90% of video duration |
| `Home` / `End` | Jump to start / end |
| `↑` / `↓` | Volume up / down (`5%`) |
| `M` | Mute / Unmute |
| `F` | Toggle Fullscreen |
| `P` | Toggle Picture-in-Picture (desktop) |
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
