# Audit Round 14 — smartclass

Executed: 2026-05-19
Base: `main @ 9f43a18` (after #36 merged)

## TL;DR — verdict

**ONE FINDING LEFT.** 7/7 static gates clean. Exhaustive sweep for hardcoded strings found exactly one missed site: `shared/widgets/classroom_picker.dart:25` Retry button label. The `commonRetry` key already exists in all 3 ARBs — one-line use, no new key. After PR #37 lands, round-15 is expected to hit **0 findings = true convergence**.

| Gate | Result |
|---|---|
| `go vet ./...` | 0 |
| `staticcheck ./...` | 0 |
| `golangci-lint run ./...` | 0 |
| `gosec ./...` | 0 |
| `go test -race -count=1 ./...` | 26/26 |
| `flutter analyze` | 0 |
| `flutter test` | 73/73 |

## Round-13 carry-over status

| ID | Status |
|---|---|
| MED-R13-01 — `'Registration failed'` hardcoded in register page | FIXED in #36 |

## New finding

### MED-R14-01 — `'Retry'` hardcoded in classroom_picker

`mobile/lib/shared/widgets/classroom_picker.dart:25` — `label: const Text('Retry')`. The widget already binds `final l = AppLocalizations.of(context)` at line 15, and `commonRetry` is already defined in all 3 ARBs (en: "Retry", ru: "Повторить", kz: "Қайталау"). One-line fix: `label: Text(l.commonRetry)`.

This site was missed by every prior round because it's in `shared/widgets/`, not `features/`, and previous greps were scoped to `features/`.

## Verified intentional (not fixing)

- `'${l.X}: ${runtime_value}'` colon-separator patterns at `add_lesson_sheet.dart:147,156` — universal punctuation around a localized label, value is runtime data (formatted time). Accepted.
- `'${l.X} (${l.Y})'` analytics labels at `analytics_page.dart:178,261` — both halves localized, parens-as-grouping universal. Accepted (carry from INFO-R12-02).
- `const Text('—')` placeholders at `home_page.dart:273,322` — em-dash typography for "no data". Universal across locales.
- `profile_page.dart:172-174` locale picker native names. Accepted (carry from round-11).
- `brand_picker.dart` IoT brand-name struct (product names). Accepted (carry from round-11).

## Audit-until-clean status

PR #37 = MED-R14-01 → round-15 should be the convergence round with 0 findings.
