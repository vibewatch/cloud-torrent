# Cloud Torrent Agent & Contributor Rules

## 1. Strict Bilingual Localization (`en` & `zh-CN`) — Mandatory

Every user-visible string across **Web (`web/src/`)** and **Mobile (`mobile/lib/`)** MUST be localized for both English and Simplified Chinese (`zh-CN`). **Never render untranslated English in Chinese mode.**

### Static UI Strings
- **Web**: Wrap every user-visible text node, `placeholder`, `title`, `aria-label`, status/notice, and error message in `t(...)` / ``t`...` `` and add its exact Simplified Chinese entry in `web/src/zh-CN.ts` (enforced by `tests/unit/i18n.test.mjs`).
- **Mobile (Flutter)**: Put every user-visible label, button, tooltip, hint, snackbar, and dialog string in `mobile/lib/core/i18n/app_strings.dart` (`AppStrings`) with both `zh` and `en` variants; never hardcode English prose inside `mobile/lib/features/**`.

### Server-Originated & Dynamic Messages (Critical)
Go backend endpoints (`internal/server/health.go`, `storage_guardian.go`, `search.go`, `api.go`, `library.go`, `media_import.go`, etc.) return canonical English warnings and error strings (including interpolated values such as GiB numbers, folder/location names, and provider names).
- **Web**: Always pass server-returned warnings, notices, and errors (`Health.Warnings`, `search.warnings`, `torrent.Error`, `ArchiveError`, skip reasons, API errors) through `t(...)` — never render raw server text directly. Whenever adding a new static or dynamic server-originated message in Go, add its exact translation to `web/src/zh-CN.ts` or its regex pattern to `translateDynamicZh()` in `web/src/i18n.ts` and add a unit test in `tests/unit/i18n.test.mjs`.
- **Mobile**: Always route server-returned `healthWarnings`, search `warnings`, and server errors through `AppStrings.translateServerMessage(...)` in `mobile/lib/core/i18n/app_strings.dart`.

## 2. Embedded Assets, Cross-Platform Builds & Governance Gates
- Whenever editing `web/src/`, run `npm run build` and commit the refreshed `web/assets/` (enforced by CI drift gate).
- Follow `web/src/tokens.css` and `docs/design/design-system.md`: no raw colors/radii/shadows in `app.css`, no `window.prompt/confirm/alert`, canonical responsive breakpoints only, SVG icons for close buttons, and Web↔Flutter token parity (`tests/unit/design-system.test.mjs`).
- Keep Go code cross-platform clean (Linux, macOS, Windows): never call Unix-only `syscall.Statfs` outside `//go:build !windows` files.
- Keep `docs/` 1:1 bilingual (`*.md` + `*.zh-CN.md`) with zero broken relative links (`tests/unit/docs.test.mjs`).
