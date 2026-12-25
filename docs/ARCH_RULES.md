# SettleState Core — Architecture Rules & System Boundaries

> Status: Authored (Software Architect — Phase `0.1`)
> Governing Rules: `.antigravity/rules/01-software-architect.md`, `.antigravity/rules/15-data-storage-architect.md`, `.antigravity/rules/13-security-auth-boundary-auditor.md`, `.antigravity/rules/antigravityrules.md`
> Canonical Contracts: `api/openapi.yaml`, `internal/domain/errors.go`, `migrations/001_init.sql`
> Unused Placeholders: `<PROJECT_SPEC.md>`: `N/A` (pending) | `<docs/SECURITY_BOUNDARIES.md>`: `N/A` (pending) | `<docs/DATA_MODEL.md>`: `N/A` (superseded by `migrations/001_init.sql` for Phase `0.1`)

## 1. Core Architectural Laws

1. **Conflict Precedence:** Safety / Auth / Blast-Radius > Correctness / State Determinism > Cost / Latency / Style.
2. **Exact Integer Money (`int64` Micros):** `1.00 = 1,000,000` micros across all layers (`int64` in Go, `BIGINT` in PostgreSQL, canonical base-10 integer strings on HTTP/JSON wires, `BigInt` formatting in React/TS). `float32`, `float64`, `FLOAT`, `DOUBLE PRECISION`, `REAL`, and JS `Number()` currency math are strictly forbidden.
3. **Pure, Clock-Free Domain Core:** `internal/domain/` MUST be 100% deterministic — zero `time.Now()`, zero `math/rand`, zero random UUID generation, zero database drivers, zero HTTP imports, and zero environment reads.
4. **Inside-Out Dependency Rule:** Outer adapters depend on inner contracts and domain types. Inner layers NEVER import outer layers.
5. **Fail-Closed Security & Isolation:** Every tenant-scoped operation runs inside a PostgreSQL transaction configured with `SET LOCAL app.current_tenant_id` under `FORCE ROW LEVEL SECURITY`. Missing or cross-tenant lookups return identical `404 TENANT_NOT_FOUND` errors.
6. **Append-Only Evidence:** `ledger_events` and `audit_log` are strictly append-only; `app_user` lacks `UPDATE` and `DELETE` privileges on both tables (and on `rule_configs`).

---

## 2. Layer Boundaries & Dependency Direction

```mermaid
flowchart LR
    WEB["web/ (React + TS SPA)"] -->|HTTP/JSON string micros| HTTP["internal/adapters/http"]
    MAIN["cmd/server/main.go"] --> CFG["internal/config"]
    MAIN --> HTTP
    MAIN --> PG["internal/adapters/postgres"]
    MAIN --> APP["internal/app"]
    HTTP --> APP
    HTTP --> DOM["internal/domain (PURE)"]
    PG --> APP
    PG --> DOM
    APP --> DOM
    PG -->|pgx/v5 + SET LOCAL RLS| DB[("PostgreSQL 16+")]
```

| Layer / Package | Allowed Imports | Strictly Forbidden Imports | Responsibility |
| :--- | :--- | :--- | :--- |
| `internal/domain` | Go stdlib pure packages (`errors`, `fmt`, `crypto/sha256`, `encoding/hex`, etc.) | `net/http`, `database/sql`, `pgx`, `internal/app`, `internal/adapters`, `internal/config`, `time.Now()`, `math/rand`, `float32`/`float64` | Typed error taxonomy, `int64` micros arithmetic, FSM transition matrix, rule evaluation, replay fold & checksum verification |
| `internal/config` | Go stdlib (`os`, `net/url`, `log/slog`, `strconv`, `encoding/json`) | `internal/domain`, `internal/adapters`, `web/` | Fail-fast env var parsing, `Secret` redaction, typed feature flags |
| `internal/app` | `internal/domain`, `internal/config`, pure stdlib, outbound port interfaces | `net/http`, `pgx`, concrete SQL drivers, UI frameworks | Use-case orchestration, RBAC, Maker-Checker SoD, period-lock checks, idempotency hash verification, audit emission |
| `internal/adapters/postgres` | `internal/app`, `internal/domain`, `pgx/v5` | `net/http`, UI frameworks | Transaction management, `SET LOCAL app.current_tenant_id`, `FOR UPDATE` row locks, append-only writes |
| `internal/adapters/http` | `internal/app`, `internal/domain`, `internal/config`, `net/http` | `pgx`, raw SQL strings | Request validation, `AUTH_MODE` verification, correlation ID propagation, structured error envelopes matching `api/openapi.yaml` |
| `cmd/server` | All internal packages + `embed` | Business rules, raw SQL | Bootstrap, fail-fast config validation, SIGTERM drain, `go:embed` SPA serving |
| `web/` | React 18, TypeScript, Vite, design tokens (`docs/DESIGN_SYSTEM.md`) | Remote font/icon CDNs, `parseFloat`/`Number` for micros, client-side secrets | Embedded 6-view ops GUI implementing Cooper's 5 UI states |

---

## 3. Canonical Wire, Domain & Storage Alignment

All 10 core micro-unit fields share exact names across OpenAPI (`api/openapi.yaml`) and PostgreSQL (`migrations/001_init.sql`):

| Field Name | Wire (`api/openapi.yaml`) | Storage (`migrations/001_init.sql`) | Domain (`internal/domain`) |
| :--- | :--- | :--- | :--- |
| `gross_micros`, `fee_micros`, `refund_micros`, `chargeback_micros`, `reserve_micros`, `adjustment_micros` | `MicrosString` (`^-?(0\|[1-9][0-9]{0,18})$`) | `BIGINT NOT NULL DEFAULT 0` | `int64` (checked arithmetic) |
| `net_micros`, `variance_micros` | `MicrosString` | `BIGINT NOT NULL DEFAULT 0` | `int64` (checked arithmetic) |
| `tolerance_micros`, `approval_threshold_micros` | `MicrosString` | `BIGINT NOT NULL CHECK (>= 0)` | `int64` (non-negative) |

**FSM Lifecycle States:** `INGESTED`, `MATCHED`, `VARIANCE_HOLD`, `DISPUTED`, `RESOLVED`.
**Accounting Period Lock States:** `OPEN`, `SOFT`, `HARD` (`OPEN → SOFT → HARD`; `HARD` is irreversible).
**Approval Statuses:** `PENDING`, `APPROVED`, `REJECTED`, `EXPIRED`.
**Root-Cause Tags:** `TIMING_CUTOFF`, `FEE_DISCREPANCY`, `FX_SPREAD`, `UNMATCHED_REFUND`, `CHARGEBACK_DEBIT`, `RESERVE_HOLD`, `DUPLICATE_SETTLEMENT`, `MISSING_PAYOUT`, `MANUAL_ADJUSTMENT`, `UNCLASSIFIED`.

---

## 4. Error Taxonomy & Transport Mapping

Defined in `internal/domain/errors.go` (zero `net/http` imports) and mirrored in `api/openapi.yaml` (`ErrorCode`):

| Error Code | Category | HTTP Status | Retryable | Semantics & Security Rule |
| :--- | :--- | :--- | :--- | :--- |
| `FSM_INVALID_TRANSITION` | `CONFLICT` | `409` | `false` | Illegal state jump blocked by explicit FSM transition matrix |
| `PERIOD_LOCKED` | `CONFLICT` | `409` | `false` | Backdated or mutating action targeting a `HARD` (or disallowed `SOFT`) period |
| `SOD_VIOLATION` | `FORBIDDEN` | `403` | `false` | Maker-Checker Segregation of Duties failure (`maker_actor_id == checker_actor_id`) |
| `IDEMPOTENCY_CONFLICT` | `CONFLICT` | `409` | `false` | Reuse of `(tenant_id, idempotency_key)` with mismatched `request_hash_sha256` |
| `OPTIMISTIC_CONFLICT` | `CONFLICT` | `409` | `true` | Stale `version` token during concurrent update |
| `TENANT_NOT_FOUND` | `NOT_FOUND` | `404` | `false` | Uniform anti-enumeration response for missing and cross-tenant resources |
| `OVERFLOW_ERROR` | `VALIDATION` | `422` | `false` | Checked `int64` micro-unit overflow or underflow |
| `VALIDATION_ERROR` | `VALIDATION` | `400` | `false` | Malformed input, invalid regex/enum, or missing required field |
| `UNAUTHORIZED` | `UNAUTHORIZED` | `401` | `false` | Missing or invalid credentials under active `AUTH_MODE` |
| `FORBIDDEN` | `FORBIDDEN` | `403` | `false` | Authenticated actor lacks required role permission |
| `SHADOW_FLAG_DISABLED` | `FEATURE_DISABLED` | `403` | `false` | `POST /v1/shadow-runs` blocked when `FEATURE_FLAG_SHADOW_REPLAY=false` |
| `SANDBOX_DISABLED` | `FEATURE_DISABLED` | `403` | `false` | Sandbox reset/toggle blocked in production environment |
| `CHECKSUM_MISMATCH` | `INTEGRITY` | `409` | `false` | Replay fold checksum diverged from recorded `checksum_sha256` |
| `SEQUENCE_GAP` | `INTEGRITY` | `409` | `false` | Missing or non-contiguous `sequence_num` in `ledger_events` |
| `INTERNAL_ERROR` | `INTERNAL` | `500` | `true` | Safe generic envelope; raw errors logged server-side only |

---

## 5. Security, Auth, Multi-Tenancy & Audit Boundaries

- **Auth Mode Alignment (`internal/config/config.go`):**
  - `api_key` (default): Requires `API_KEY_PEPPER` (min 16 chars, no outer whitespace). Verifies `X-API-Key` server-side; never trusts client-supplied `X-Tenant-Id`/`X-Role`.
  - `oidc`: Verifies Bearer JWT signature/claims server-side; derives tenant, actor, and role strictly from verified claims.
  - `header`: Dev/trusted-proxy mode only; reads `X-Tenant-Id`, `X-Actor-Id`, `X-Role` inside local isolated environments.
- **PostgreSQL Tenant Isolation (`migrations/001_init.sql`):**
  - Runtime role `app_user` is `NOBYPASSRLS`.
  - Every table has `ENABLE ROW LEVEL SECURITY` and `FORCE ROW LEVEL SECURITY` with policy `tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')` (fail-closed if unset or empty).
  - Composite foreign keys include `tenant_id` across `rule_configs`, `accounting_periods`, `batches`, `ledger_events`, `pending_approvals`, and `audit_log` so cross-tenant links are impossible at the schema level.
- **Append-Only Enforcement:**
  - `REVOKE UPDATE, DELETE ON audit_log, ledger_events FROM app_user;`
  - `REVOKE UPDATE, DELETE ON rule_configs FROM app_user;`
  - `REVOKE DELETE ON batches, pending_approvals, accounting_periods FROM app_user;`
- **DB-Level SoD Defense-in-Depth:** `chk_pending_approvals_sod` enforces `checker_actor_id IS NULL OR checker_actor_id <> maker_actor_id` in addition to application checks.
- **Zero Secrets / Zero PII in Logs:** `config.Secret` redacts in `String()`, `GoString()`, `LogValue()`, `MarshalText()`, and `MarshalJSON()`. `audit_log.metadata_json` and structured logs must never store secrets, tokens, card numbers, or raw PII.

---

## 6. Concurrency, Idempotency & Feature Flags

- **Transactional Locking:** Mutations acquire `SELECT ... FOR UPDATE` on the target `batches` row (and `accounting_periods` row check) inside a single transaction after `SET LOCAL app.current_tenant_id`.
- **Idempotency:** Every mutating ledger/approval request carries `idempotency_key` and computes `request_hash_sha256`. Exact retries return the original result; mismatched payloads return `409 IDEMPOTENCY_CONFLICT`.
- **Sequencing:** `ledger_events` enforces `UNIQUE (tenant_id, idempotency_key)` and `UNIQUE (batch_id, sequence_num)` for gap-free replay folds.
- **Feature Flags (`internal/config/config.go`):**
  - `FEATURE_FLAG_MAKER_CHECKER` (default `true`, kill-switch `false`): Enforces two-person approval queueing above `approval_threshold_micros`.
  - `FEATURE_FLAG_SHADOW_REPLAY` (default `false`, kill-switch `false`): Gates `POST /v1/shadow-runs` and Shadow-Test Studio execution.

---

## 7. Code Hygiene, LOC Budgets & Deferred Boundaries

- **File Size Ceilings:** Max `150 LOC` per UI component file; max `250 LOC` per domain/service source file; functions `<= 40 LOC`.
- **Zero Untyped Escapes:** No `any`, un-narrowed `unknown`, `@ts-ignore`, or loose property bags in domain/API/UI contracts.
- **Contract Immutability:** `api/openapi.yaml` and `internal/domain/errors.go` are read-only outside Software Architect phases.
- **Static Domain Guardrail:** `grep -rnE "float32|float64|time\.Now\(|math/rand" internal/domain/` must return zero matches.
- **Deferred Specialist Ownership:**
  - Migration lifecycle, rollbacks, and backfills: `22-database-migration-lifecycle-engineer.md` (Phase `2.0`).
  - Full multi-tenant residency & isolation hardening: `38-multi-tenancy-isolation-engineer.md` (Phase `2.0`).
  - Rollout percentages & canary ramps: `08-release-and-deploy-engineer.md` (Phase `4.0`).
  - Supply chain / license audits: `23-supply-chain-license-auditor.md` (Phase `4.0`).
  - Stale flag retirement: `39-feature-lifecycle-flag-hygiene-engineer.md` (Phase `4.1`).
