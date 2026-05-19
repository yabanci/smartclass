# Audit Round 13 — smartclass

Executed: 2026-05-19
Base: `main @ bb58365` (after #35 merged)

## TL;DR — verdict

**ALMOST-CLEAN.** 7/7 static gates clean. Final convergence sweep found one remaining hardcoded English string: `register_page.dart:43` SnackBar fallback `'Registration failed'`. Login page (`login_page.dart:36`) already does the right thing via `l10n.authLoginFailed`; register page just didn't mirror the pattern. One ARB key + one line fix in PR #36.

| Gate | Result |
|---|---|
| `go vet ./...` | 0 |
| `staticcheck ./...` | 0 |
| `golangci-lint run ./...` | 0 |
| `gosec ./...` | 0 |
| `go test -race -count=1 ./...` | 26/26 |
| `flutter analyze` | 0 |
| `flutter test` | 73/73 |

## Round-12 carry-over status

| ID | Status |
|---|---|
| MED-R12-01 — `(optional)` suffix hard-coded | FIXED in #35 via `commonOptionalSuffix` ICU helper |
| INFO-R12-02 — analytics labels with `${a} (${b})` | Confirmed acceptable (both halves localized, universal punctuation) |

## New findings

### MED-R13-01 — register-page SnackBar fallback hardcoded `'Registration failed'`

`mobile/lib/features/auth/register_page.dart:43` — `final error = ref.read(authProvider).error ?? 'Registration failed';`

Login page at `mobile/lib/features/auth/login_page.dart:36` already uses `l10n.authLoginFailed` as the fallback. Register page slipped through. Fix: add `authRegisterFailed` to en/ru/kk ARBs and mirror the login pattern (`l10n.authRegisterFailed`).

## Verified intentional (not fixing)

### HIGH-R13-XX — profile language dropdown native names — **REJECTED again**

Round-11 already established that `'English'/'Русский'/'Қазақша'` in the locale picker is the deliberate cross-platform convention (iOS/macOS, Android, Windows, Chrome, Firefox, GitHub, Slack). A Russian user lost in Kazakh UI needs to find `Русский` in its own script to know it's an option. Re-flagging by a fresh agent is expected; the decision stands.

## Audit-until-clean status

PR-7 (#36) = MED-R13-01 → round-14 should converge to 0 if no new sites surface.
