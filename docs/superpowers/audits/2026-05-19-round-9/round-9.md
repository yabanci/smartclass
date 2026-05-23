# Audit Round 9 — smartclass

Executed: 2026-05-19
Base: `main @ f7c0e2e` (HEAD = baseline; PRs since round-8 baseline are pure dep bumps #18–#29)
Methodology: same 8-lane format as `docs/FINAL_AUDIT_FINDINGS.md` and `docs/superpowers/audits/2026-05-01-deep-audit.md`.

## TL;DR — verdict

**NEEDS-FIX.** One HIGH security finding (Go stdlib `net/mail` quadratic DoS reachable through unbounded `Email` field), one MEDIUM regression (l10n inline-concat at 3 call sites), and 5 MEDIUM hardening items. All other gates are green.

| Gate | Result |
|---|---|
| `go vet ./...` | 0 issues |
| `staticcheck ./...` | 0 issues |
| `govulncheck ./...` | **4 stdlib vulns reachable** (see HIGH-R9-00) |
| `gosec ./...` | 0 issues |
| `go test -race -count=1 ./...` | 26/26 packages pass |
| `flutter analyze` | 0 issues |
| `flutter test` | 73/73 pass (was 59 at last audit) |
| `dart fix --dry-run` | Nothing to fix |
| `flutter pub outdated` | 15 SDK-locked, 3 resolvable (LOW) |
| `go list -m -u all` | 4 minor updates available (LOW) |

Raw tool output: `raw/*.txt`.

## Summary by lane

| Lane | HIGH | MED | LOW | Verdict |
|---|---|---|---|---|
| 1 Contract integrity | 0 | 0 | 0 | CLEAN |
| 2 WS protocol | 0 | 1 | 0 | POLISH |
| 3 Concurrency/lifecycle | 0 | 0 | 0 | CLEAN |
| 4 Security | **1** | 1 | 0 | NEEDS-FIX |
| 5 Migrations | 0 | 0 | 1 | CLEAN |
| 6 Mobile UX / l10n | 0 | 1 | 0 | REGRESSION |
| 7 Observability | 0 | 1 | 0 | POLISH |
| 8 CI / Infra | 0 | 1 | 2 | POLISH |
| **TOTAL** | **1** | **5** | **3** | |

## Findings

### HIGH-R9-00 — Go stdlib `net/mail` quadratic-DoS reachable through unbounded `Email` field (Lane 4)

`govulncheck` reports 4 stdlib vulnerabilities, all with example call traces in production code:

| ID | Symbol | Fixed in | Reachable from |
|---|---|---|---|
| GO-2026-4986 | quadratic string concat in `mail.consumeComment` | go1.26.3 | `validation.Validator.Struct → validator.Validate → mail.ParseAddress` |
| GO-2026-4977 | quadratic string concat in `mail.consumePhrase` | go1.26.3 | same trace as above |
| GO-2026-4971 | panic in `net.Dial`/`LookupPort` on NUL byte | go1.26.3 | Windows-only — N/A on Linux containers |
| GO-2026-4918 | infinite loop in `net/http` HTTP/2 on bad SETTINGS_MAX_FRAME_SIZE | go1.26.3 | `hass.Driver.Probe → http.Client.Do`; `pushnotif.Client.accessToken → http.PostForm` |

Local Go is `go1.26.2`; CI workflow pins `actions/setup-go@v5` with `go-version: '1.25'` — neither contains the fix.

**The exploitable one is GO-2026-4986/4977.** `RegisterReq.Email` and `LoginReq.Email` (`backend/internal/auth/dto.go:6,15`) carry `validate:"required,email"` but **no `max=` bound**. The body limit is 1 MiB, so an attacker can post `~1 MiB` worth of `email` string. `email` runs `mail.ParseAddress`, which has the quadratic concat — on 10^6-byte input that's ~10^12 ops, easy DoS of a single goroutine. Worse, register/login are pre-auth.

GO-2026-4918 is reachable only on outbound HTTP/2 to first-party servers (HASS, Google OAuth for FCM), so lower attack surface; still worth fixing.

**Fix (single PR)**:
1. Bump CI Go toolchain to `1.26.3` (or whatever latest stable is on 2026-05-19) in `.github/workflows/ci.yml`. Bump backend Dockerfile builder image to match.
2. Add `max=254` to both `Email` validate tags (RFC 5321 limit) in `backend/internal/auth/dto.go:6,15`. Also audit every other `validate:"...,email"` site for an unbounded length tag.
3. Re-run `govulncheck`; verify "0 vulnerabilities" + add a CI gate that fails the build on a non-zero hit.

### MED-R9-01 — l10n inline-concat re-introduced at 3 sites (Lane 6) — REGRESSION of M-UX-1

Validator strings hard-code English "is required" suffix and concatenate with localized labels — breaks Russian/Kazakh word order. Round-8 supposedly fixed M-UX-1, but three sites slipped in:

- `mobile/lib/features/schedule/add_lesson_sheet.dart:124` — `'${l.scheduleSubject} is required'`
- `mobile/lib/features/iot_wizard/wizard_step_view.dart:305,350` — `'${field.name} is required'` (and `field.name` is user-content, so the whole string is fragile)
- `mobile/lib/features/devices/device_form.dart:105` — `'${l.devicesName} is required'`

Equivalent dedicated keys already exist for other forms (`scenesNameRequired`, `authEmailRequired`, `authPasswordRequired`, `authFullNameRequired`, `devicesNameRequired`). **Fix**: add `scheduleSubjectRequired` + a generic `fieldRequiredNamed(String name)` ICU pattern, replace the three sites. Verify by running `flutter gen-l10n` and ensuring `flutter analyze` stays green across `en/ru/kk`.

### MED-R9-02 — routerProvider rebuilds GoRouter on every auth change (Lane 2)

`mobile/lib/core/router/router.dart:22-23` — `Provider<GoRouter>` does `ref.watch(authProvider)`, so every state change (login, logout, init complete, error toggle) discards the entire `GoRouter` instance and creates a fresh one. The `redirect` closure captures the watched `authState` rather than reading it at navigation time, which also means navigation events queued before the rebuild see stale state.

**Fix**: build `GoRouter` once with `refreshListenable: ProviderListenable<AuthState>` adapter (use a `ValueNotifier<AuthState>` bridge) and put `final authState = ref.read(authProvider)` inside the redirect closure. Same blast radius, ~10 lines.

### MED-R9-03 — WS silent give-up after maxReconnectAttempts (Lane 7) — carry-forward from M-WS-2

`mobile/lib/core/ws/*` — when `_maxReconnectAttempts=20` is reached, the reconnect loop exits but `WsConnectionNotifier.state` stays `true` (or whatever it last was). UI shows "connected" while WS is dead. Already filed in `docs/FINAL_AUDIT_FINDINGS.md` as M-WS-2; still open. Promote to a 1-PR fix: introduce `WsState` enum `{disconnected, connecting, connected, failed}`, emit `failed` after cap, add UI affordance to manually reconnect.

### MED-R9-04 — /metrics token compared with non-constant-time `!=` (Lane 4)

`backend/internal/server/server.go:98` — `if r.Header.Get("X-Metrics-Token") != token` enables a timing oracle on the metrics token. The endpoint is internal-only, so risk is low, but the fix is one line: `subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1`.

### MED-R9-05 — audit-log buffer silent-drop has no metric (Lane 7)

`backend/internal/auditlog/service.go:68-70` — when the in-memory drain buffer fills (1024 entries) and the DB is unreachable, `Record()` logs a WARN and drops. There is no counter to surface the magnitude, so a sustained outage looks identical to a single transient blip. Add `audit_entries_dropped_total` Prometheus counter; alert at rate > 0 over 1 min in prod.

### MED-R9-06 — Backend Dockerfile lacks HEALTHCHECK (Lane 8)

`backend/Dockerfile` has no `HEALTHCHECK` directive. `docker-compose.yml` compensates at the service level (`healthcheck:` block), but compose-only health misses every other consumer (k8s, plain `docker run`, swarm). Add:

```dockerfile
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=5 \
  CMD wget -qO- http://127.0.0.1:8080/readyz || exit 1
```

### LOW-R9-07 — migration 00014 Down asymmetry undocumented (Lane 5)

`backend/migrations/00014_refresh_tokens_purge.sql` — Down section deliberately does not drop the index (rationale: keep query fast on next Up). The comment block on lines 3–8 documents the intent of Up but not of Down. Add a one-line comment in the Down section: `-- Intentional: index retained; dropping would slow the purge query on next Up.`

### LOW-R9-08 — Go module minor updates available (Lane 8)

Per `raw/go-outdated.txt`:
- `google.golang.org/grpc` 1.80.0 → 1.81.1
- `modernc.org/libc` 1.72.1 → 1.72.3
- `modernc.org/sqlite` 1.49.1 → 1.50.1
- `pgregory.net/rapid` 1.2.0 → 1.3.0 (test-only)

Let Dependabot pick these up next week; no security-CVE pressure (govulncheck = 0).

### LOW-R9-09 — Flutter pub: 3 resolvable older deps (Lane 8)

Per `raw/pub-outdated.txt`: 3 deps are constrained to older-than-resolvable versions, 15 are SDK-locked (not actionable until Flutter SDK bump). Open the file for the 3-name list and either bump pubspec.yaml or let Dependabot do it.

## Lanes confirmed clean

- **Lane 1 contract integrity** — `httpx.JSON` (backend/internal/platform/httpx/response.go:19) wraps every response in `{"data": ...}`; mobile `_client.unwrap()` matches. Auth handler's `map[string]any{"user":..., "tokens":...}` becomes `data.user`/`data.tokens` — consistent.
- **Lane 3 concurrency / context** — FCM fan-out uses `context.WithoutCancel()` correctly; WS hub closes channels via `c.closed` / `shutdownCtx`; audit service drains via `sync.WaitGroup`; ticket store uses `sync.Map` + `atomic.Bool` safely; no naked sends to closed channels found.
- **Lane 4 security (most)** — JWT validates `aud`/`exp`/`iat`/`nbf` (`jwt.WithAudience(issuer)`, `WithExpirationRequired`, `WithLeeway`); refresh-token replay detection via `used_at IS NULL` + CAS `MarkUsed`; HASS admin routes gated with `RequireRole(admin)`; pgx parameterized SQL throughout; `CORS_ORIGINS` validated with prod guard; `SecurityHeaders()` middleware sets HSTS/X-Frame-Options/CSP; body limit 1 MiB.
- **Lane 5 migrations (most)** — all 18 idempotent (`IF NOT EXISTS`/`IF EXISTS`), all have Down blocks, indexes align with query plans.
- **Lane 6 mobile (most)** — riverpod 3 migration: no leftover `StateNotifier`/`ProviderRef` patterns; go_router 17 redirect signature correct; `flutter_secure_storage` v10 — no `encryptedSharedPreferences` flag remaining (PR #29); `connectivity_plus` v7 — `List<ConnectivityResult>` correctly destructured; dispose hygiene clean on `AddLessonSheet`/`LoginPage`/`DeviceFormSheet` controllers; dio 401-refresh waiter queue intact.

## Verified false positives from sub-agents

Three sub-agent HIGH findings were rejected after manual verification:

1. **"AuthNotifier init race vs router watch"** — `_AppInitializer` (`mobile/lib/main.dart:44-71`) blocks rendering on a `CircularProgressIndicator` until `init()` completes; `SmartClassApp` (which watches `routerProvider`) is not mounted until then. No race possible.
2. **"Backend envelope inconsistency"** — `httpx.JSON` (`backend/internal/platform/httpx/response.go:19`) unconditionally wraps the payload in `Envelope{Data: data}`. The auth handler passing `map[string]any{...}` as `data` is consistent with the envelope, not an exception to it.
3. **"NotificationListNotifier.markRead doesn't await backend"** — `mobile/lib/shared/providers/notification_provider.dart:32-53` does `await _endpoints.markRead(id)` BEFORE the state mutation. Behavior is correct (state updates only on success).

## Audit-until-clean status

Per the [[feedback-audit-until-clean]] rule, this round did **not** converge — HIGH-R9-00 was found. Round 10 should follow after the fix PRs land.

## Recommended PR plan

**PR-1 — `fix(backend): bound email length, bump Go toolchain (CVE-fix)`** — required.
1. Add `max=254` to both `Email` `validate:` tags in `backend/internal/auth/dto.go:6,15`.
2. Audit every other `validate:"...,email"` site, add `max=254`.
3. Bump `.github/workflows/ci.yml` setup-go `go-version: '1.25'` → `'1.26'` (latest 1.26.x). Bump backend `Dockerfile` builder image to the matching `golang:1.26-alpine`.
4. Add a CI step that fails on `govulncheck ./...` non-zero exit.
5. `make test` + `go test -race ./internal/auth/...` to verify.

**PR-2 — `fix(mobile): l10n required-field strings (round-9)`** — required.
1. Add `scheduleSubjectRequired`, `iotWizardFieldRequired` ICU-parameterized keys to `lib/l10n/app_en.arb`, `app_ru.arb`, `app_kk.arb`.
2. Replace the 3 inline-concat sites listed in MED-R9-01.
3. `flutter gen-l10n && flutter analyze && flutter test`.

**PR-3 (optional, batch hardening)** — pick from MED-R9-02..06: routerProvider refreshListenable, WsState enum, constant-time metrics token, `audit_entries_dropped_total` counter, Dockerfile HEALTHCHECK. Land one per PR or one consolidated chore PR; coverage-wise these are independent.

After PR-1 + PR-2 merge, run round-10 audit to confirm convergence.
