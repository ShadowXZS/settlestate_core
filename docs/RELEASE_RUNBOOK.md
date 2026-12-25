# SettleState Core — Release, Deployment & Observability Runbook

> Last updated: 2026-12-25
> Roles: Release & Deploy Engineer (`08`), Observability & Resilience Engineer (`09`), Acceptance & Readiness Verifier (`40`)
> Unused Placeholders: `PROJECT_SPEC.md`: `N/A` (not present in repo) | `docs/CONFIG_FLAGS.md`: `N/A` (scheduled outside write-scope) | `docs/FLAG_HYGIENE_LEDGER.md`: `N/A` (scheduled outside write-scope) | `docs/ONCALL_RUNBOOK.md`: `N/A` (not in Phase write-scope) | `docs/ACCEPTANCE_REPORT.md`: `N/A` (not in Phase write-scope) | `tests/integration/`, `tests/perf/`, `tests/shadow/`: `N/A` (not authored in this packaging phase)

---

## 1. Runtime Architecture & Packaging

SettleState Core deploys as a single static Go binary (`CGO_ENABLED=0`, `-tags timetzdata`, `-trimpath -ldflags="-s -w"`) running on `gcr.io/distroless/static-debian12:nonroot` (`UID 65532:65532`) with:

- **Embedded SPA (`go:embed all:dist`):** Built in Stage 1 (`node:22-alpine`) via `npm ci && npm run build` and copied into `cmd/server/dist/` during Stage 2 (`golang:1.24-alpine`). Stage 3 contains **zero Node.js runtime** and **zero shell**.
- **Static Asset & Logo Serving:** `GET /logo.png` and hashed assets are served from the embedded FS with `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `Content-Security-Policy` headers. Extensionless non-`/v1/` routes fall back to `index.html` with `Cache-Control: no-cache`.
- **Database Isolation:** Local `docker-compose.yml` mounts `migrations/001_init.sql` into PostgreSQL 16 (`:5432`). Production deployments **must** connect via a dedicated `LOGIN NOBYPASSRLS` role granted `app_user` so `FORCE ROW LEVEL SECURITY` and append-only `REVOKE UPDATE, DELETE` apply strictly.
- **Artifact Hygiene:** Never commit `.antigravity/`, `bin/settlestate-core`, `web/dist/`, or staged `cmd/server/dist/`.

---

## 2. Environment Configuration & Feature Flag Registry

All variables are parsed and validated fail-fast by `internal/config/config.go`:

| Variable | Required | Default | Secret / Redacted | Kill-Switch / Operational Notes |
| :--- | :--- | :--- | :--- | :--- |
| `DATABASE_URL` | Yes | `N/A` | Yes (`RedactedDatabaseURL()`) | Valid `postgres://` or `postgresql://` URL with host |
| `PORT` | No | `8080` | No | Integer `1..65535` |
| `AUTH_MODE` | No | `api_key` | No | `api_key` \| `header` (local/trusted proxy only) \| `oidc` |
| `API_KEY_PEPPER` | When `AUTH_MODE=api_key` | `N/A` | Yes (`[REDACTED]`) | Min 16 chars, no leading/trailing whitespace |
| `LOG_LEVEL` | No | `info` | No | `debug` \| `info` \| `warn` \| `error` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | No | `""` | No | Optional `http://` or `https://` URL with no userinfo (OTLP SDK deferred; startup logs `otel_exporter_deferred`) |
| `FEATURE_FLAG_MAKER_CHECKER` | No | `true` | No | Kill-switch `false`; disables `/v1/approvals*` with `403` (owner: `finops-security`) |
| `FEATURE_FLAG_SHADOW_REPLAY` | No | `false` | No | Kill-switch `false`; gates `POST /v1/shadow-runs` with `403 SHADOW_FLAG_DISABLED` (owner: `ledger-core`) |

---

## 3. Health, Readiness, Metrics & Graceful Drain

| Endpoint | Purpose | Failure Behavior |
| :--- | :--- | :--- |
| `GET /healthz` | Process liveness probe (used by `/settlestate-core -healthcheck`) | Non-`200` fails container healthcheck |
| `GET /readyz` | Readiness probe: checks drain flag + PostgreSQL `Ping` + all 6 core schema tables (`rule_configs`, `accounting_periods`, `batches`, `ledger_events`, `pending_approvals`, `audit_log`) within `2s` | Returns `503` if draining, PostgreSQL unreachable, or schema incomplete |
| `GET /metrics` | Prometheus exposition (`text/plain; version=0.0.4`) with bounded low-cardinality metrics | `settlestate_http_requests_total`, `settlestate_http_requests_by_class_total{class="ops\|api\|spa"}`, `settlestate_http_errors_4xx_total`, `settlestate_http_errors_5xx_total`, `settlestate_db_pool_connections{state="acquired\|idle\|total\|max"}`, `settlestate_ready`, `settlestate_build_info{version="0.1.0"}` |

> **Schema Version Note:** `migrations/001_init.sql` does not create a `schema_migrations` table; `postgres.CheckReadiness` verifies connectivity plus exact presence of all 6 core tables. Add a `schema_migrations` version check when migration lifecycle orchestration (`22-database-migration-lifecycle-engineer.md`) introduces multi-version tracking.

### Zero-PII Telemetry Contract
- Structured JSON logs via `log/slog` redact `DATABASE_URL` passwords and `API_KEY_PEPPER` via `config.Secret.LogValue()`.
- Neither logs nor Prometheus labels emit raw statement lines, account numbers, API keys, `Authorization` headers, query strings, request bodies, `batch_id`, or `tenant_id` in metric labels.

### Graceful `SIGTERM` / `SIGINT` Drain
- On `SIGINT`/`SIGTERM`, `readinessState.draining` flips to `true` immediately so `/readyz` returns `503` to load balancers.
- `http.Server.Shutdown` drains active connections for up to `15s` (`shutdownTimeout`), after which `pgxpool.Pool.Close()` closes DB connections cleanly.
- `docker-compose.yml` sets `stop_grace_period: 20s` (5s headroom above server shutdown timeout).

---

## 4. Build, Smoke & Deployment Procedure

### Local Build (Once Prerequisites Are Present)
```bash
npm --prefix web ci --no-audit --no-fund
npm --prefix web run build
rm -rf cmd/server/dist && cp -r web/dist cmd/server/dist
CGO_ENABLED=0 go build -tags timetzdata -trimpath -o bin/settlestate-core ./cmd/server
docker compose up -d --build
curl -sf http://localhost:8080/healthz
curl -sf http://localhost:8080/readyz
curl -sf http://localhost:8080/metrics | head -n 20
curl -sI http://localhost:8080/logo.png | head -n 10
```

### Progressive Rollout Stages
> Canary telemetry metrics are **NOT fabricated**. Live canary execution is `BLOCKED` until target cluster/ingress and synthetic traffic harnesses are provisioned.

| Stage | Traffic | Feature Flag State | Exit Criteria |
| :--- | :--- | :--- | :--- |
| `0` — Pre-flight | `0%` | `MAKER_CHECKER=true`, `SHADOW_REPLAY=false` | `go vet`, `-race` tests, `web` typecheck/tests, `/readyz` = `200`, container image scan clean |
| `1` — Canary | `5%` | `MAKER_CHECKER=true`, `SHADOW_REPLAY=false` | Zero `5xx` regression, `settlestate_ready == 1`, zero `CHECKSUM_MISMATCH` / `SEQUENCE_GAP` |
| `2` — Partial | `25%` | `SHADOW_REPLAY=true` (staging/allowlisted only) | Zero `ledger_writes` on shadow runs, stable pool utilization (`acquired < max`) |
| `3` — Full | `100%` | Production defaults | Sustained green SLO window |

### Rollback Triggers & Steps
1. **Trigger conditions:** `/readyz` fails > 3 consecutive probes, `5xx` rate spikes, any `CHECKSUM_MISMATCH` / `SEQUENCE_GAP` integrity alert, or unauthorized cross-tenant anomaly.
2. **Immediate kill-switch (no redeploy):** Set `FEATURE_FLAG_SHADOW_REPLAY=false` (stops shadow simulations) or `FEATURE_FLAG_MAKER_CHECKER=false` only under incident-commander authorization (halts approval endpoint surface; prefer binary rollback over disabling SoD).
3. **Binary rollback:** Redeploy previous immutable image tag; verify `GET /readyz` returns `200` and `GET /metrics` reports `settlestate_ready 1`.
4. **Database safety:** Never drop or truncate `ledger_events` or `audit_log` during rollback; migrations must remain backward-compatible.

---

## 5. Alert-to-Diagnostic Mapping

| Signal / Condition | Severity | Diagnostic Step | Remediation |
| :--- | :--- | :--- | :--- |
| `settlestate_ready == 0` | Critical | Check `postgres` health, network reachability, and table count in `public` | Restore DB connectivity or apply missing migration; do not force traffic |
| `settlestate_http_errors_5xx_total` rising | Critical | Filter JSON logs by `status >= 500` and `correlation_id` | Inspect DB pool exhaustion (`acquired == max`) or rollback image |
| `CHECKSUM_MISMATCH` / `SEQUENCE_GAP` | Critical | Query `GET /v1/batches/{batch_id}/replay` with correlation ID | Freeze batch mutations; initiate integrity investigation before replay |
| `SOD_VIOLATION` / `TENANT_NOT_FOUND` spike | High | Inspect `audit_log` denials grouped by `error_code` and `actor_role` | Investigate caller auth/tenant scoping; rotate compromised credentials |

---

## 6. Verification Blockers & Follow-Up Gaps

The following items are **BLOCKED** or **OPEN** as of 2026-12-25:

1. **Missing Toolchain / Manifests (`BLOCKED`):**
   - `go` binary (`>= 1.24`), `docker`, and `docker compose` are not installed in this environment.
   - `go.mod`, `go.sum`, `web/package.json`, `web/package-lock.json`, and `web/dist/` are not present in the repository.
   - Required exit-gate commands (`go vet ./...`, `go test -race ...`, `npm --prefix web run typecheck/test/build`, `go build`, `docker compose up -d --build`, `curl http://localhost:8080/readyz`) cannot execute until those prerequisites are provisioned.
2. **Auth & Read-Port Wiring (`OPEN`):**
   - `cmd/server/main.go` wires `failClosedAPIKeyStore` for `AUTH_MODE=api_key` (fails closed with `401 UNAUTHORIZED`, logs `auth_store_fail_closed` warning) because persistent `APIKeyStore`, `OIDCVerifier`, and optional list adapters (`Approvals`, `Rules`, `Periods`, `Audit`, `Sandbox`) are not yet implemented in `internal/adapters/postgres/`.
3. **Carried-Forward Audit Items:** See `docs/AUDIT_LEDGER.md` §5 (threshold boundary parity `>` vs `>=`, shadow flag pre-check audit, rule checksum coverage, modal Escape/focus trap, HTTP/TS file LOC splits).
