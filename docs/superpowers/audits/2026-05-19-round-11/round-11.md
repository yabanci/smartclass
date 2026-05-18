# Audit Round 11 — smartclass

Executed: 2026-05-19
Base: `main @ f531878` (after #33 merged)

## TL;DR — verdict

**ALMOST-CLEAN.** All static gates pass. Fresh-eyes review found one real MED — ~13 hardcoded English UI strings in mobile features (schedule, iot_wizard, home, brand_picker) — and one LOW (WS readPump silent error). A claimed HIGH on `forceLogout()` was verified as a false positive (it's the post-mortem path after the backend already rejected the refresh, so calling `/auth/logout` would 401 anyway).

| Gate | Round-10 | Round-11 |
|---|---|---|
| `go vet ./...` | 0 | 0 |
| `staticcheck ./...` | 0 | 0 |
| `golangci-lint run ./...` | (not run) | 0 |
| `gosec ./...` | 0 | 0 |
| `go test -race -count=1 ./...` | 26/26 | 26/26 |
| `flutter analyze` | 0 | 0 |
| `flutter test` | 73/73 | 73/73 |

## Round-10 carry-over status

| ID | Status |
|---|---|
| MED-R10-01 — `TestHandler_LoginAndRefresh` oversized-email test | FIXED in #33 |
| MED-R10-02 — per-request `promhttp.HandlerFor` allocation | FIXED in #33 (inner handler captured once) |
| INFO-R10-03 — local Go 1.26.2 stdlib vulns | INFO only; CI on Go 1.25-alpine unaffected; `Email max=254` already mitigates the reachable path |

## New findings

### MED-R11-01 — hardcoded English UI strings in mobile features

Fresh-eyes review found 13+ user-visible English strings not routed through `AppLocalizations`. None affect security; all break RU/KK UX.

Sites:
- `mobile/lib/features/schedule/add_lesson_sheet.dart:62` — SnackBar `'End time must be after start time'`
- `mobile/lib/features/home/home_page.dart:108` — `Text('Error: $e', ...)`
- `mobile/lib/features/iot_wizard/brand_picker.dart:78` — `'Pick a manufacturer'`
- `mobile/lib/features/iot_wizard/brand_picker.dart:89` — `'Cloud setup'` / `'Local network'`
- `mobile/lib/features/iot_wizard/brand_picker.dart:103` — `'Show all integrations'`
- `mobile/lib/features/iot_wizard/wizard_step_view.dart:111` — `'Open sign-in page'`
- `mobile/lib/features/iot_wizard/wizard_step_view.dart:121` — `'Could not open sign-in page'`
- `mobile/lib/features/iot_wizard/wizard_step_view.dart:143` — `'Open Home Assistant'`
- `mobile/lib/features/iot_wizard/wizard_step_view.dart:153` — `'Could not open Home Assistant'`
- `mobile/lib/features/iot_wizard/wizard_step_view.dart:189` — `'Close'`
- `mobile/lib/features/iot_wizard/wizard_step_view.dart:214` — `'Continue to devices'`
- `mobile/lib/features/iot_wizard/wizard_step_view.dart:245` — `'Next'`
- `mobile/lib/features/iot_wizard/iot_wizard_page.dart:427` — `'Try ${brand.domains.first} anyway'` (ICU placeholder needed)

**Intentional, not fixing**:
- `profile_page.dart:172-174` — locale dropdown `'English'/'Русский'/'Қазақша'` are deliberately native names (standard language-picker convention).
- `brand_picker.dart:18-60` — brand-name struct (`Xiaomi`, `Samsung`, `Tuya`) are product names, not translated.

**Fix**: add ~13 keys to `app_en.arb`/`app_ru.arb`/`app_kz.arb` (one ICU-parameterized for "Try {brand} anyway"), regen `AppLocalizations`, replace each site.

### LOW-R11-02 — WS readPump exits silently on read errors

`backend/internal/realtime/ws/handler.go:237-238` — `if _, _, err := conn.NextReader(); err != nil { return }` discards the error. Non-`io.EOF` errors (idle timeout, protocol violation, slow client closing during write) leave no log line. **Fix**: gate behind a single `errors.Is(err, io.EOF)` check and log Warn otherwise — keeps successful-disconnect noise out of logs while surfacing protocol-level issues.

## Verified false positives

### HIGH-R11-XX — `forceLogout()` doesn't call `/auth/logout` — **REJECTED**

Agent flagged `mobile/lib/shared/providers/auth_provider.dart:168-170` as a security gap leaving orphaned refresh tokens. Verification:
- `forceLogout` is wired only into `ApiClient._logout()` at `mobile/lib/core/api/client.dart:163-166`.
- `_logout()` is invoked from exactly 3 spots inside `_refreshTokens()`:
  - `client.dart:103` — refresh response has no `tokens` map
  - `client.dart:117` — refresh response's token fields are nil
  - `client.dart:130` — refresh request threw
- All three branches imply the backend already rejected/invalidated the refresh token. Calling `/auth/logout` with a known-bad refresh token would 401, not invalidate anything new.

The contract is: **explicit user logout → `logout()` → `/auth/logout`** (already correct); **detected expired/invalid token → `forceLogout` → local clear only** (also correct). No change needed.

## Audit-until-clean status

One more cycle to converge. PR-5 = MED-R11-01 (l10n) + LOW-R11-02 (WS log) → round-12 re-audit → expect 0 findings.
