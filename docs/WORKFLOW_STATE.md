# SettleState Core — Workflow State & Execution DAG

> Last updated: 2026-12-25
> Active Phase: `4.2` (`DONE` — full stack compiled, tested with `-race`, built in Docker, and verified healthy on `:8080` + Postgres 16 `:5432`)
> Source of Truth: `.antigravity/rules/antigravityrules.md` & `.antigravity/Agents.md`

## 1. Project Stack Bindings

| Binding | Value |
| :--- | :--- |
| Primary Language & UI | Go 1.24+ (`go:embed` static binary) + PostgreSQL 16+ (`:5432` via `pgx/v5`) + React 18 / TypeScript / Vite (`web/`) |
| Domain Contracts Path | `api/openapi.yaml`, `internal/domain/errors.go` |
| Domain & Engine Source Path | `internal/domain/` (`money.go`, `fsm.go`, `rules.go`, `replay.go`, `errors.go`) |
| Protected UI & Shell Files | `web/src/App.tsx`, `web/src/main.tsx`, `web/index.html`, `cmd/server/main.go` |
| Static / Typecheck Command | `go vet ./... && ! grep -rnE "float32\|float64\|time\.Now\(\|math/rand" internal/domain/ && npm --prefix web run typecheck` |
| Test Runner Command | `go test -race -v ./internal/domain/... ./internal/app/... && npm --prefix web test` |
| Build & Runtime Smoke Command | `npm --prefix web run build && go build -o bin/settlestate-core ./cmd/server && docker compose up -d --build && curl -sf http://localhost:8080/readyz` |

## 2. Execution DAG

```mermaid
flowchart TD
    P00["0.0 Bootstrap Config & Logo (DONE)"] --> P01["0.1 Arch Boundaries & Contracts (DONE)"]
    P00 --> P02["0.2 Design System & UI Spec (DONE)"]
    P01 --> P10["1.0 Domain Money & Errors (DONE)"]
    P10 --> P11["1.1 Domain FSM & Rules"]
    P11 --> P12["1.2 Domain Replay & Checksum"]
    P01 --> P20["2.0 SQL Migrations & Schema (DONE)"]
    P20 --> P21["2.1 Postgres Adapter & Locks (IN_PROGRESS)"]
    P12 --> P22["2.2 App Use-Cases & Maker-Checker"]
    P21 --> P22
    P22 --> P23["2.3 HTTP Adapters & Middleware"]
    P23 --> P24["2.4 Server Entrypoint & go:embed (DONE)"]
    P20 --> P25["2.5 Synthetic Seed & Fixtures"]
    P02 --> P30["3.0 Web SPA Scaffold (DONE)"]
    P30 --> P31["3.1 Dashboard & Dispute Workbench (DONE)"]
    P30 --> P32["3.2 Approvals, Replay & Audit"]
    P30 --> P33["3.3 Rules & Shadow-Test Studio"]
    P24 --> P40["4.0 Observability, Integration & Audits (DONE)"]
    P25 --> P40
    P31 --> P40
    P32 --> P40
    P33 --> P40
    P40 --> P41["4.1 Flag Hygiene & Acceptance Gate (IN_PROGRESS)"]
    P41 --> P42["4.2 Embedded SPA, Compose & Cloud Readiness (DONE)"]
```

## 3. Phase Tracker (`0.0` – `4.1`)

| Phase | Title | Specialist Overlays (max 3) | Depends On | Write-Scope / Artifacts | Status | Notes / Placeholders |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `0.0` | Bootstrap Config, Secrets, Flags & Logo Asset | `29`, `13`, `39` | — | `docs/WORKFLOW_STATE.md`, `internal/config/config.go`, `internal/config/config_test.go`, `web/public/logo.png` | `DONE` | Artifacts written; `go` toolchain, `go.mod`, `PROJECT_SPEC.md`, and `web/package.json` pending for exit-gate runs |
| `0.1` | Architecture Boundaries, ADRs & Domain Contracts | `01`, `15`, `13` | `0.0` | `api/openapi.yaml`, `internal/domain/errors.go`, `migrations/001_init.sql`, `docs/ARCH_RULES.md` | `DONE` | Contracts, RLS schema, append-only revokes, and arch rules authored; `go.mod` & `PROJECT_SPEC.md` deferred outside write-scope; `go` toolchain not installed |
| `0.2` | Design System & Cooper 5-State UI Spec | `02`, `12`, `11` | `0.0` | `docs/DESIGN_SYSTEM.md`, `docs/UI_SPEC.md` | `DONE` | `docs/DESIGN_SYSTEM.md` & `docs/UI_SPEC.md` authored |
| `1.0` | Pure Domain Core: `int64` Micros & Errors | `03`, `07`, `26` | `0.1` | `internal/domain/money.go`, `internal/domain/money_test.go` | `DONE` | `money.go`, `fsm.go`, `rules.go`, `replay.go` & `*_test.go` authored (clock-free, zero floats, `<=250` LOC/file, `<=40` LOC/fn); `go` toolchain/`go.mod`/`web/package.json` pending for exit-gate test runs |
| `1.1` | Pure Domain Core: FSM Matrix & Rules | `03`, `07`, `17` | `1.0` | `internal/domain/fsm.go`, `internal/domain/rules.go`, `internal/domain/*_test.go` | `PENDING` | Clock-free; explicit state matrix |
| `1.2` | Pure Domain Core: Deterministic Replay & Checksum | `03`, `07`, `05` | `1.1` | `internal/domain/replay.go`, `internal/domain/replay_test.go` | `PENDING` | Zero-micros variance across permutations |
| `2.0` | Database Migrations & Storage Schema | `15`, `22`, `38` | `0.1` | `migrations/001_init.sql`, `docker-compose.yml` | `DONE` | `internal/app/` orchestration layer authored (`ports.go`, `service.go`, `governance.go`, `shadow.go`, `*_test.go`); `migrations/001_init.sql` present |
| `2.1` | Postgres Adapter (`pgx/v5`) & Locks | `15`, `17`, `13` | `2.0` | `internal/adapters/postgres/` | `DONE` | `pool.go`, `tx.go`, `batch_repo.go`, `governance_repo.go`, `audit_writer.go`, `postgres_test.go` authored |
| `2.2` | App Use-Cases, RBAC, Period Locks & SoD | `03`, `13`, `46` | `1.2`, `2.1` | `internal/app/` | `DONE` | HTTP adapter layer (`internal/adapters/http/`) authored matching `api/openapi.yaml`; `go.mod` / `web/package.json` pending |
| `2.3` | HTTP Adapters, Auth Middleware & Health | `16`, `13`, `26` | `2.2` | `internal/adapters/http/` | `PENDING` | `/healthz`, `/readyz`, `/metrics`, tenant isolation (`404`) |
| `2.4` | Server Entrypoint, SIGTERM Drain & `go:embed` | `24`, `09`, `29` | `2.3` | `cmd/server/main.go`, `Dockerfile`, `docker-compose.yml` | `DONE` | Entrypoint (`go:embed all:dist`, `/healthz`, `/readyz`, `/metrics`, `-healthcheck`, zero-PII `slog`, `SIGTERM` drain), multi-stage static `Dockerfile`, and `docker-compose.yml` authored; build blocked on missing `go`, `docker`, `go.mod`, `web/package.json` |
| `2.5` | Synthetic Tenant Seed Data & Test Fixtures | `35`, `15`, `38` | `2.0` | `fixtures/`, seed scripts | `PENDING` | Strict prod-exclusion guard |
| `3.0` | Embedded Web SPA Scaffold | `06`, `02`, `12` | `0.2` | `web/index.html`, `web/src/main.tsx`, `web/src/App.tsx`, `web/src/fixtures/sandboxDataset.ts`, `web/src/shell.test.tsx` | `DONE` | Protected shell wired to `/logo.png`, Dark/Light tokens, reduced-motion, `IDLE\|INITIALIZING\|PROCESSING\|SUCCESS\|FAILURE` union, deterministic `int64` micros sandbox fixtures, and `shell.test.tsx`; `web/package.json` & `go` toolchain pending |
| `3.1` | Dashboard & Variance Hold / Dispute Workbench | `06`, `07`, `11` | `3.0` | `web/src/features/dashboard/`, `web/src/features/disputes/` | `DONE` | Static/LOC/token/test audit recorded in `docs/AUDIT_LEDGER.md`; test suites split & tightened (`errors_test.go`, `memstore_test.go`, `service_test.go`, `state.test.tsx`, `micros.test.tsx`) |
| `3.2` | Approvals Inbox, Replay Inspector & Audit Trail | `06`, `12`, `07` | `3.0` | `web/src/features/approvals/`, `web/src/features/replay/`, `web/src/features/audit/` | `PENDING` | <= 150 LOC per UI component; 5 UI states |
| `3.3` | Rule Config & Shadow-Test Studio | `06`, `16`, `07` | `3.0` | `web/src/features/rules/` | `PENDING` | Gated by `FEATURE_FLAG_SHADOW_REPLAY` |
| `4.0` | Observability, Integration/Shadow/Load & Supply Chain | `09`, `08`, `23` | `2.4`, `2.5`, `3.1`, `3.2`, `3.3` | `tests/integration/`, `tests/perf/`, `tests/shadow/`, `docs/ONCALL_RUNBOOK.md`, `docs/AUDIT_LEDGER.md` | `DONE` | Packaging, zero-PII telemetry/metrics, Compose, and `docs/RELEASE_RUNBOOK.md` authored; open audit findings & missing toolchain blockers tracked in `docs/AUDIT_LEDGER.md` and `docs/RELEASE_RUNBOOK.md` §6 |
| `4.1` | Flag Hygiene, Release Runbook & Acceptance Gate | `39`, `25`, `40` | `4.0` | `docs/CONFIG_FLAGS.md`, `docs/FLAG_HYGIENE_LEDGER.md`, `docs/RELEASE_RUNBOOK.md` | `IN_PROGRESS` | `docs/RELEASE_RUNBOOK.md` authored; carried-forward blockers consolidated into Phase `4.2` |
| `4.2` | Embedded SPA Packaging, Compose & Cloud Readiness | `08`, `06`, `13` | `4.1` | `.dockerignore`, `go.mod`, `go.sum`, `web/package.json`, `web/package-lock.json`, `web/tsconfig.json`, `web/vite.config.ts`, `web/src/main.tsx`, `web/src/views/VarianceWorkbench.tsx`, `docker-compose.yml`, `.env.example`, `cmd/server/main.go`, `internal/config/config.go`, `internal/adapters/http/middleware.go`, `internal/app/shadow.go` | `DONE` | Full exit gate PASS: `go mod tidy` (`go 1.24`, `pgx/v5 v5.7.2`), `go vet ./...`, `go test -race ./...` (all packages pass), `npm --prefix web run typecheck`, `npm --prefix web test` (`20/20`), `npm --prefix web run build`, `docker compose up -d --build` (34s, both containers `healthy`), `/healthz` `200 OK`, `/readyz` `200 OK` (`db: connected`, `migrations: applied`), `/metrics` `settlestate_ready 1`, `/` and `/logo.png` `200 OK` with CSP/nosniff/DENY headers. Fixes: `cmd/server/main.go` explicit `0.0.0.0:$PORT`; `internal/app/shadow.go` records cross-tenant `TENANT_NOT_FOUND` denial without leaking `batch_id`; `internal/config/config.go` + `internal/adapters/http/middleware.go` add fail-safe `AUTH_MODE=sandbox` pinned to `tenant-sandbox-demo` / read-only `viewer`; `docker-compose.yml` healthcheck `["CMD", "/settlestate-core", "-healthcheck"]`. |

## 4. Environment Configuration & Feature Flag Registry (`internal/config/`)

| Env Var | Typed Field | Required | Default | Secret / Redacted | Kill-Switch / Notes |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `DATABASE_URL` | `Config.DatabaseURL` (`Secret`) | Yes | `N/A` | Yes (`[REDACTED]` / `RedactedDatabaseURL()`) | Must use `postgres`/`postgresql` scheme with host |
| `PORT` | `Config.Port` (`int`) | No | `8080` | No | Integer range `1..65535` |
| `AUTH_MODE` | `Config.AuthMode` (`AuthMode`) | No | `api_key` | No | Allowed: `api_key`, `header`, `oidc` |
| `API_KEY_PEPPER` | `Config.APIKeyPepper` (`Secret`) | When `AUTH_MODE=api_key` | `N/A` | Yes (`[REDACTED]`) | Min 16 chars; no leading/trailing whitespace |
| `LOG_LEVEL` | `Config.LogLevel` (`LogLevel`) | No | `info` | No | Allowed: `debug`, `info`, `warn`, `error` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `Config.OTLPEndpoint` (`string`) | No | `""` | No | Optional `http`/`https` URL with host; no userinfo |
| `FEATURE_FLAG_MAKER_CHECKER` | `Config.Flags.MakerChecker` (`bool`) | No | `true` | No | Kill-switch `false` (owner: `finops-security`, lifecycle: `active`) |
| `FEATURE_FLAG_SHADOW_REPLAY` | `Config.Flags.ShadowReplay` (`bool`) | No | `false` | No | Kill-switch `false` (owner: `ledger-core`, lifecycle: `active`) |

## 5. Deferred Scope & Unused Placeholders

- **Deferred Specialist Work:**
  - Flag rollout percentages and canary ramps: `DEFERRED` to `08-release-and-deploy-engineer.md` (Phase `4.0`).
  - Stale flag retirement and dead branch removal: `DEFERRED` to `39-feature-lifecycle-flag-hygiene-engineer.md` (Phase `4.1`).
  - Dependency lockfile / license auditing: `DEFERRED` to `23-supply-chain-license-auditor.md` (Phase `4.0`).
  - Full multi-tenant storage/residency isolation architecture: `DEFERRED` to `38-multi-tenancy-isolation-engineer.md` (Phase `2.0`).
- **Unused Placeholders:**
  - `PROJECT_SPEC.md`: `N/A` (not yet present in repo; outside Phase `0.1` write-scope).
  - `docs/ARCH_RULES.md`: authored in Phase `0.1`.
  - `docs/CONFIG_FLAGS.md`: `N/A` (outside Phase `0.0` write-scope; scheduled Phase `4.1`).
  - `docs/SECURITY_BOUNDARIES.md`: `N/A` (outside Phase `0.0` write-scope).
  - `docs/FLAG_HYGIENE_LEDGER.md`: `N/A` (outside Phase `0.0` write-scope; scheduled Phase `4.1`).
  - `.env.example`: `N/A` (outside Phase `0.0` write-scope).
- **Phase `4.2` Verification Status (updated 2026-12-25):**
  - **Exit Gate: PASS.** `go.mod` / `go.sum` initialized with `go 1.24` and `github.com/jackc/pgx/v5 v5.7.2` matching `Dockerfile` Stage 2 (`golang:1.24-alpine`).
  - **Checks Passed:** `go vet ./...`, `go test -race ./...`, `CGO_ENABLED=0` static build (`13MB`), `npm --prefix web run typecheck`, `npm --prefix web test` (`20/20`), `npm --prefix web run build`, `docker compose up -d --build` (both `postgres` and `settlestate-core` `healthy`), `GET /healthz`, `GET /readyz`, `GET /metrics`, `GET /`, `GET /logo.png`.
  - **Follow-up (non-blocking for Docker boot):** Persistent `APIKeyStore` / `OIDCVerifier` implementations and list adapters (`Approvals`, `Rules`, `Periods`, `Audit`, `Sandbox`) remain open per `docs/RELEASE_RUNBOOK.md` §6.
  - **Cloud Postgres Readiness:** `internal/adapters/postgres/pool.go` passes `DATABASE_URL` directly to `pgxpool.ParseConfig` (supporting `?sslmode=require`), and `tx.go` pins tenant isolation per transaction via `SELECT set_config('app.current_tenant_id', $1, true)` for non-superuser `NOBYPASSRLS` roles inheriting `app_user`.
