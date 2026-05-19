# Audit Round 15 — smartclass — CONVERGED

Executed: 2026-05-19
Base: `main @ b14dede` (after #37 merged)

## TL;DR — verdict

**CONVERGED. 0 findings.** The audit-until-clean loop terminates here. All 7 static gates pass clean, exhaustive grep sweeps for hardcoded UI strings / inline-concat / unlocalized labels / tooltips / dialog titles / hints return zero hits. Every previously-flagged remaining inline-concat is verified-intentional (runtime data, universal punctuation, native-name language picker).

| Gate | Result |
|---|---|
| `go vet ./...` | 0 |
| `staticcheck ./...` | 0 |
| `golangci-lint run ./...` | 0 |
| `gosec ./...` | 0 |
| `go test -race -count=1 ./...` | 26/26 packages |
| `flutter analyze` | 0 issues |
| `flutter test` | 73/73 |

## Round-14 carry-over status

| ID | Status |
|---|---|
| MED-R14-01 — `'Retry'` hardcoded in classroom_picker | FIXED in #37 |

## Verified intentional, not findings

Re-flagged for the record so future audits do not waste time on them:

- `'${l.X}: ${runtime_value}'` colon-separator patterns (`schedule/add_lesson_sheet.dart:147,156`) — universal punctuation around localized label, value is runtime data (formatted time).
- `'${l.X} (${l.Y})'` analytics labels (`analytics_page.dart:178,261`) — both halves localized, parens-as-grouping universal.
- `const Text('—')` placeholders (`home_page.dart:273,322`) — em-dash typography for "no data". Universal across locales.
- `profile_page.dart:172-174` locale picker shows native names (`English`/`Русский`/`Қазақша`) — deliberate cross-platform convention (iOS/macOS, Android, Windows, every major app); a Russian user lost in Kazakh UI needs to find `Русский` in its own script.
- `brand_picker.dart` IoT brand-name struct (`Xiaomi`, `Samsung`, `Tuya`) — product names, not translated.
- Local Go 1.26.2 govulncheck reports 4 stdlib vulns — informational only; CI/prod use Go 1.25-alpine which is unaffected; `Email max=254` already mitigates the reachable path even on a future 1.26.x bump.

## Audit-until-clean — full cycle summary

8 rounds executed against baseline `f7c0e2e`. 8 PRs landed.

| PR | Round | Title | Severity |
|---|---|---|---|
| #30 | 9 | Email `max=254` before email validator | HIGH (defense-in-depth) |
| #31 | 9 | l10n required-field strings (M-UX-1 regression) | MED |
| #32 | 9 | Hardening batch — ct-token, audit-drop metric, HEALTHCHECK, refreshListenable | MED ×4 |
| #33 | 10 | Login oversized-email test + de-alloc promhttp handler | MED ×2 |
| #34 | 11 | l10n iot_wizard + schedule + home + non-EOF ws read log | MED ×~20 |
| #35 | 12 | `(optional)` ICU helper | MED |
| #36 | 13 | Register-page SnackBar fallback l10n | MED |
| #37 | 14 | classroom_picker Retry l10n | MED |

**Real bugs fixed: ~30** (1 security defense-in-depth, ~5 hardening/perf, ~24 l10n).

**False positives rejected (verified inline)**:
1. `forceLogout()` orphaning refresh tokens — `_logout` only fires after the backend already rejected the token; calling `/auth/logout` with a known-bad token would 401.
2. Migration 00014 Down comment missing — comment was already there.
3. Profile locale picker native names — deliberate convention.
4. Re-flag of #3 by a different agent in round 13 — same convention.

**Static gates kept green every round**: vet, staticcheck, golangci-lint, gosec, go test -race, flutter analyze, flutter test.

The loop has converged. No further audit rounds scheduled unless a substantive change lands on `main`.
