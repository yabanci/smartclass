# Audit Round 10 — smartclass

Executed: 2026-05-19
Base: `main @ 50b1e97` (after round-9 fix PRs #30, #31, #32 merged)

## TL;DR — verdict

**ALMOST-CLEAN** — round 9's HIGH and 4 of 5 MEDs are confirmed fixed on `main`; a fresh-eyes review found 2 new minor findings (1 test-coverage gap, 1 pre-existing perf nit, neither blocking). One more round-11 cycle should converge to 0.

| Gate | Round-9 | Round-10 |
|---|---|---|
| `go vet ./...` | 0 | 0 |
| `staticcheck ./...` | 0 | 0 |
| `govulncheck ./...` (local Go 1.26.2) | 4 stdlib vulns | 4 stdlib vulns (same — informational; CI runs Go 1.25 which is unaffected) |
| `gosec ./...` | 0 | 0 |
| `go test -race -count=1 ./...` | 26/26 | 26/26 |
| `flutter analyze` | 0 | 0 |
| `flutter test` | 73/73 | 73/73 |

## Round-9 carry-over status

| ID | Title | Status |
|---|---|---|
| HIGH-R9-00 | Email length bound | FIXED in #30, regression test added |
| MED-R9-01 | l10n inline-concat | FIXED in #31 (all 4 sites; new ARB keys; gen-l10n green) |
| MED-R9-02 | router rebuild storm | FIXED in #32 (refreshListenable + ref.read in redirect) |
| MED-R9-03 | WS silent give-up | **FALSE POSITIVE** — already in place; removed from open list |
| MED-R9-04 | constant-time `/metrics` token | FIXED in #32 (`subtle.ConstantTimeCompare`) |
| MED-R9-05 | `audit_entries_dropped_total` | FIXED in #32 (counter registered, increment wired, Reset rebuilds it) |
| MED-R9-06 | Dockerfile HEALTHCHECK | FIXED in #32 (`wget` in apk, HEALTHCHECK on `/readyz`) |
| LOW-R9-07 | Migration 00014 Down comment | **FALSE POSITIVE** — comment was already present at lines 15-16 |
| LOW-R9-08 | Go module bumps | DEFER to Dependabot |
| LOW-R9-09 | Flutter pub bumps | DEFER to Dependabot (major-version bumps) |

## New findings

### MED-R10-01 — `TestHandler_LoginAndRefresh` lacks oversized-email regression

`backend/internal/auth/handler_test.go` — `TestHandler_Register` got the oversized-email case in PR #30, but `TestHandler_LoginAndRefresh` did not — yet `LoginRequest.Email` has the same `max=254,email` tag. The two endpoints share the bound, but only one is covered. If a future change accidentally drops `max=254` from `LoginRequest`, no test will catch it.

**Fix**: add a `t.Run("400 on oversized email")` sub-test under `TestHandler_LoginAndRefresh` posting a 300-char email to `/auth/login` and asserting 400.

### MED-R10-02 — `promhttp.HandlerFor` re-allocated per metrics request (pre-existing, predates round-9)

`backend/internal/server/server.go:104-107` — when `MetricsToken` is set, the gated path calls `promhttp.HandlerFor(...)` on every authenticated request, even though `metricsHandler` already holds an identical handler at line 92. `HandlerFor` allocates and configures fresh state per call — wasted work and a minor GC churn on every Prometheus scrape.

This bug existed before round 9; the timing-oracle fix (MED-R9-04) just refactored around it without resolving it.

**Fix**: capture the outer handler in a local var before the wrap, call `inner.ServeHTTP(w, r)`:

```go
inner := promhttp.HandlerFor(metrics.Registry, promhttp.HandlerOpts{
    Registry: metrics.Registry, EnableOpenMetrics: true,
})
metricsHandler = inner
if d.Cfg.MetricsToken != "" {
    expected := []byte(d.Cfg.MetricsToken)
    metricsHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        got := []byte(r.Header.Get("X-Metrics-Token"))
        if subtle.ConstantTimeCompare(got, expected) != 1 { ... return }
        inner.ServeHTTP(w, r)
    })
}
```

### INFO-R10-03 — govulncheck on local toolchain (dev-only)

Local `go1.26.2` still reports `GO-2026-4977/4986/4971/4918`. Production builds use `golang:1.25-alpine` in Dockerfile and `go-version: '1.25'` in CI — both unaffected by these specific stdlib vulns. Re-flagged purely for dev-environment awareness. When Go 1.26.3+ ships, bump CI + Dockerfile and re-run; the existing `max=254` bound on Email already mitigates the reachable path.

## Next-PR plan

**PR-4 (this round)** — `test(backend): cover oversized email on /auth/login + fix per-request promhttp alloc`. Single PR covering both new findings (small, related to PR #30 + #32). Then round 11.
