# Cloud Torrent Mobile (Android & iOS)

Cross-platform **Flutter + `media_kit` (`libmpv`)** client for self-hosted **Cloud Torrent** (`v0.1.86+`) servers, targeting **Android phones/tablets** and **iPhone/iPad**.

## Key Capabilities

- **Native Hardware-Accelerated Cinema Player (`libmpv`)**: Direct-plays `/api/media-library/{id}/content` over authenticated HTTP Range—4K 10-bit HEVC, HDR, MKV, DTS/TrueHD/AC3, ASS/SSA, and Blu-ray PGS subtitles with zero server transcoding, plus **Adaptive HLS Quality Switching** (`Original` / `1080p` / `720p` / `480p Saver`) with server-side `start` keyframe seeking.
- **Commercial Touch Gestures, Pro Audio & Subtitles**: Left-drag brightness, right-drag volume, horizontal drag seek preview, double-tap `±10s`, long-press `2.0x`, **Screen Lock**, **Audio Boost up to 200%** & audio sync (`±0.1s`), authenticated sidecar + embedded + **Online Subtitles** (Shooter / ASSRT / OpenSubtitles) with customizable font size/background, `sub-delay` timing sync, and one-tap **Save beside video**, seekbar **chapter ticks**, persistent **Bookmarks**, **Skip Intro**, **Up-Next** episode countdown, and Android TV / iPad keyboard & D-Pad shortcuts.
- **True Offline Downloads & Pending Progress Sync**: HTTP Range resumable offline download of movies & sidecar subtitles to device storage, local `libmpv` playback without network access, and automatic Watch History sync queue upon reconnect.
- **Background Music Player & Persistent Mini-Player Bar**: Queue FLAC/MP3/AAC tracks with Prev/Next/Repeat controls while browsing other tabs.
- **Multi-Server Secure Vault & Quick Pairing**: Android Keystore / iOS Keychain encrypted credentials (`flutter_secure_storage`) plus `cloudtorrent://connect?...` quick pairing link import/export and system deep-link handling for `magnet:` and `ed2k://`.
- **Full Server Management**: **Media library** (Continue watching, Unwatched, Favorites, Genre/Year filters, Sorting, Mark Watched/Unwatched, **Match Metadata** IMDb/Douban), **Movies & TV** (Region/Sort filters, Catalog Refresh, full **Watchlist** manager), **Resource search** (non-destructive All/BT/eD2K+KAD tabs, Size filter, Sorting, Search History), **Downloads** (Pre-download File Picker `review=1` + **Staged Canonical Import** with preview & token confirm), **Subscriptions Manager** (RSS/Atom & Search CRUD + Run Now), and **Settings** (Bandwidth Limits, P2P Health, Integration/Proxy/Notification 1-tap Tests, Sanitized Diagnostics, Cache Cleanup).
- **Branded Production Assets**: Custom Cinema Dark Android mipmap & iOS AppIcon sets (`20pt–1024px`) and dark launch screens, plus English & `zh-CN` i18n and adaptive phone/tablet navigation.

## Local Development

```sh
cd mobile
flutter pub get
flutter analyze --fatal-infos
flutter test
flutter run
```

## Building Release Packages

### Android APK / AAB

```sh
cd mobile
# Universal APK plus split APKs for local diagnostics
flutter build apk --release --split-per-abi
flutter build apk --release
# or for Google Play:
flutter build appbundle --release
```

To sign Android releases locally, create `mobile/android/key.properties` (ignored by git):

```properties
storePassword=YOUR_STORE_PASSWORD
keyPassword=YOUR_KEY_PASSWORD
keyAlias=YOUR_KEY_ALIAS
storeFile=release-keystore.jks
```

### iOS IPA (macOS or GitHub Actions)

```sh
cd mobile
flutter build ipa --release
# or unsigned build for AltStore / SideStore / re-signing:
flutter build ios --release --no-codesign
```

## Automated CI/CD

[`.github/workflows/mobile.yml`](../.github/workflows/mobile.yml) runs `flutter analyze --fatal-infos` and `flutter test` on `dev` and release PRs, then builds Android/iOS during tagged releases. GitHub Releases publish only the arm64 and universal APKs plus one unsigned IPA, using the same `cloud-torrent_<version>_<platform>_<variant>` naming as the desktop assets. Configure repository secrets (`ANDROID_KEYSTORE_BASE64`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`, `ANDROID_STORE_PASSWORD`) to sign Android CI builds automatically.
