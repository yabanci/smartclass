# Audit Round 12 — smartclass

Executed: 2026-05-19
Base: `main @ d1f1797` (after #34 merged)

## TL;DR — verdict

**ALMOST-CLEAN.** All 7 static gates pass clean. Targeted regression sweep on the l10n family found two new sites with the same `'${l.key} (optional)'` pattern — different cosmetic-suffix from round-11, same family of bug. One round-12 PR (#35) fixes them; expect round 13 to converge to 0.

| Gate | Result |
|---|---|
| `go vet ./...` | 0 |
| `staticcheck ./...` | 0 |
| `golangci-lint run ./...` | 0 |
| `gosec ./...` | 0 |
| `go test -race -count=1 ./...` | 26/26 |
| `flutter analyze` | 0 |
| `flutter test` | 73/73 |

## Round-11 carry-over status

| ID | Status |
|---|---|
| MED-R11-01 — hardcoded mobile UI strings (~20) | FIXED in #34 |
| LOW-R11-02 — WS readPump silent error | FIXED in #34 |

## New findings

### MED-R12-01 — hardcoded `(optional)` suffix on labelText

Two sites still concat English `(optional)` after a localized label:
- `mobile/lib/features/scenes/scenes_page.dart:321` — `labelText: '${l.scenesDescription} (optional)'`
- `mobile/lib/features/schedule/add_lesson_sheet.dart:166` — `labelText: '${l.scheduleNotes} (optional)'`

Same class as MED-R11-01: the `(optional)` token is locked to English while the label is localized — RU/KK get a half-localized string.

**Fix**: add ICU-parameterized key `commonOptionalSuffix` (template `{label} (optional)` in EN, `{label} (необязательно)` in RU, `{label} (міндетті емес)` in KK) and use `l.commonOptionalSuffix(l.scenesDescription)`. Single helper covers any future "(optional)" site.

### INFO-R12-02 — `'${l.X} (${l.Y})'` analytics labels

`mobile/lib/features/analytics/analytics_page.dart:178,261` build labels like `'${l.analyticsDeviceUsage} (${l.analyticsLastWeek})'`. Both halves are localized; the parens around the period qualifier are universal punctuation. Order ("primary (secondary)") is also typographically standard across en/ru/kk. **Not changing.**

## Audit-until-clean status

PR-6 = MED-R12-01 → round-13 sweep → expect convergence to 0 findings.
