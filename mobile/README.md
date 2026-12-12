# Cloud Torrent Mobile (Android & iOS)

Cross-platform **Flutter + `media_kit` (`libmpv`)** client for self-hosted **Cloud Torrent** (`v0.1.86+`) servers, targeting **Android phones/tablets** and **iPhone/iPad**.

## Key Capabilities

- **Native Hardware-Accelerated Cinema Player (`libmpv`)**: Direct-plays `/api/media-library/{id}/content` over authenticated HTTP Range—4K 10-bit HEVC, HDR, MKV, DTS/TrueHD/AC3, ASS/SSA, and Blu-ray PGS subtitles with zero server transcoding.
- **Cinema Controls & Sync**: Double-tap `±10s`, long-press `2.0x`, speed picker (`0.5x–2.0x`), Fit/Fill toggle, chapters & **Skip Intro**, **Next Episode**, embedded + sidecar + **Online Subtitles** (Shooter / ASSRT / OpenSubtitles) with one-tap **Save beside video**, and automatic Watch History sync (`POST /api/watch-history`).
- **Multi-Server Secure Vault**: Connect and switch between multiple self-hosted servers with credentials stored in Android Keystore / iOS Keychain (`flutter_secure_storage`).
- **Full Server Control**: Browse **Media library** (with integrated Continue watching, Favorites, and TV episode grouping), **Movies & TV** discovery & Watchlist, multi-protocol **Resource search** (non-destructive All / BitTorrent / eD2K & KAD tabs + Search Subscriptions), **Downloads** queue & P2P health (`BT DHT`, `eD2K HighID`, `KAD v2`), and system deep-link handling for `magnet:` and `ed2k://`.
- **Bilingual & Adaptive UI**: English & Simplified Chinese (`zh-CN`), Cinema Dark & Light themes, responsive phone `NavigationBar` and tablet `NavigationRail`.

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
flutter build apk --release --split-per-abi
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

[`.github/workflows/mobile.yml`](../.github/workflows/mobile.yml) automatically runs `flutter analyze --fatal-infos` and `flutter test`, builds Android release APKs on `ubuntu-latest`, and packages an unsigned iOS `.ipa` on `macos-latest`. Configure repository secrets (`ANDROID_KEYSTORE_BASE64`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`, `ANDROID_STORE_PASSWORD`) to sign Android CI builds automatically.
