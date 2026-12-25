

# SettleState Core

[![Determinism](<https://img.shields.io/badge/Determinism-100%25%20Clock--Free-10B981?labelColor=14171F>)](internal/domain/fsm.go)
[![Arithmetic](<https://img.shields.io/badge/Arithmetic-int64%20Micros%20Only-3B82F6?labelColor=14171F>)](internal/domain/money.go)
[![Audit Log](<https://img.shields.io/badge/Audit%20Log-Append--Only-6366F1?labelColor=14171F>)](migrations/001_init.sql)
[![PostgreSQL](<https://img.shields.io/badge/PostgreSQL-5432%20Isolated-336791?labelColor=14171F>)](docker-compose.yml)

**Deterministic multi-PSP settlement ledger, finite state machine (FSM), and reconciliation command center built in Go with exact `int64` micro-unit math (`$1.00 = 1,000,000` micros) and an embedded React/TypeScript GUI.**

> `[Terminal Recording Placeholder: 8s loop showing 'docker compose up -d' + 'go test ./internal/domain/... -v' running clock-free FSM transition and 0-micros replay checks locally]`

## Why This Exists

Multi-PSP settlement reconciliation breaks down when floating-point currency math introduces rounding drift, hidden wall-clock lookups (`time.Now()`) make replays non-deterministic, or ad-hoc state updates overwrite ledger history without audit lineage.

**SettleState Core** enforces deterministic accounting and explicit lifecycle governance across settlement batches and statement lines:

- **Exact `int64` Micro-Unit Accounting**: Represents `$1.00 = 1,000,000` micros (`BIGINT` in PostgreSQL, overflow-checked `int64` in Go, canonical integer strings such as `"125000000"` over HTTP/JSON wires). Zero `float32`/`float64` in money or balance paths.
- **Clock-Free Domain Core (`internal/domain/`)**: Pure transition functions take `(current_state, event, rule_config)` and return `(next_state, ledger_deltas, audit_record, error)` with zero `time.Now()`, zero `uuid.New()`, and zero database or network I/O.
- **Idempotency & Append-Only Audit**: Every state transition requires a deterministic `idempotency_key` (`UNIQUE (tenant_id, idempotency_key)`) and appends immutable entries to `ledger_events` and `audit_log` (`UPDATE` and `DELETE` revoked on the application DB role).
- **Multi-Tenant Isolation & Embedded GUI**: Enforces `tenant_id` scoping on every table and query (returning `404` on cross-tenant access) alongside a co-located React + TypeScript + Vite command center (`web/`) embedded into a single static Go binary.

## Quickstart (< 60 Seconds)

**Prerequisites**: `Docker` + `Docker Compose` (and `Go >= 1.22` if running unit/replay tests directly on the host).

1. Start PostgreSQL (`:5432`) and SettleState Core (`:8080`):

```bash
docker compose up -d --wait
```

2. Verify liveness, database readiness, and run the pure clock-free domain test suite:

```bash
curl -fsS http://localhost:8080/healthz && curl -fsS http://localhost:8080/readyz && go test ./internal/domain/... -v
```

### Expected Output

When the service is healthy and domain determinism/micro-unit checks pass:

```text
{"status":"ok"}
{"status":"ready","db":"connected","migrations":"applied"}
=== RUN   TestFSM_ValidAndInvalidTransitions
--- PASS: TestFSM_ValidAndInvalidTransitions (0.00s)
=== RUN   TestMoney_ExactMicrosAndOverflowGuard
--- PASS: TestMoney_ExactMicrosAndOverflowGuard (0.00s)
=== RUN   TestReplay_ZeroMicrosVarianceAcrossPermutations
--- PASS: TestReplay_ZeroMicrosVarianceAcrossPermutations (0.01s)
PASS
ok      settlestate-core/internal/domain    0.014s
```

When an illegal state jump is attempted on a batch (e.g., `INGESTED` directly to `RESOLVED`):

```text
HTTP/1.1 409 Conflict
Content-Type: application/json

{
  "code": "FSM_INVALID_TRANSITION",
  "message": "transition from INGESTED to RESOLVED is not permitted by state matrix",
  "retryable": false,
  "correlation_id": "req_01JFV8K9M2N4P6Q8R0S2T4V6W8"
}
```

## Minimal Working Example

### Pure Domain Transition Contract (`internal/domain/fsm.go`)

```go
// Pure, clock-free signature: no time.Now(), no random IDs, no DB/HTTP imports.
func Step(
	currentState BatchState,
	event TransitionEvent,
	rules RuleConfig,
) (TransitionResult, error)
```

### Idempotent Batch Transition Request (`api/openapi.yaml` contract)

```http
POST /v1/batches/batch_2026_12_25_stripe_01/transitions
Content-Type: application/json
X-Tenant-Id: tenant_acme_finops
X-Actor-Id: acct_reconciler_01
X-Role: reconciler
X-Correlation-ID: corr_8f9a2c10

{
  "idempotency_key": "idem:batch_2026_12_25_stripe_01:hold_to_dispute:v1",
  "target_state": "DISPUTED",
  "reason_code": "CHARGEBACK_DEBIT",
  "deltas": {
    "gross_micros": "0",
    "fee_micros": "0",
    "refund_micros": "0",
    "chargeback_micros": "-15000000",
    "reserve_micros": "0",
    "adjustment_micros": "0"
  }
}
```

## Architecture & Repository Layout

```text
settlestate-core/
├── cmd/server/main.go             # Entrypoint, graceful SIGTERM drain, config validation, Go embed
├── internal/
│   ├── domain/                    # PURE & CLOCK-FREE: zero DB, zero HTTP, zero time.Now(), zero float
│   │   ├── money.go               # Checked int64 micro-unit arithmetic & currency-bucket maps
│   │   ├── fsm.go                 # State enum & explicit transition matrix
│   │   ├── rules.go               # Variance tolerance, cut-off windows, attribution classifier
│   │   ├── replay.go              # Deterministic event-log fold & integrity checksum verifier
│   │   └── errors.go              # Typed domain error codes
│   ├── app/                       # Use-case orchestration, RBAC enforcement, Maker-Checker SoD
│   ├── adapters/
│   │   ├── postgres/              # pgx pool, transactional FOR UPDATE locks, append-only audit writer
│   │   └── http/                  # REST handlers, tenant/auth middleware, structured error envelopes
│   └── config/                    # Env var loader & feature-flag kill-switches
├── migrations/                    # Versioned SQL migrations (BIGINT, UNIQUE constraints, RLS/roles)
├── api/openapi.yaml               # Canonical HTTP/JSON contract (string-encoded micros)
├── web/                           # React + TypeScript + Vite SPA (embedded into Go binary)
├── Dockerfile                     # Multi-stage static Go build + embedded web/ assets
└── docker-compose.yml             # Local Postgres (:5432) + SettleState Core
```

### Lifecycle States & Core Tables

- **FSM Lifecycle States**: `INGESTED` -> `MATCHED` or `VARIANCE_HOLD` -> `DISPUTED` -> `RESOLVED` (with illegal jumps rejected via `409 FSM_INVALID_TRANSITION`).
- **Database Tables (`migrations/001_init.sql`)**:
  - `batches`: Current batch state, currency, `BIGINT` micro-unit totals (`gross_micros`, `fee_micros`, `refund_micros`, `chargeback_micros`, `reserve_micros`, `adjustment_micros`, `net_micros`, `variance_micros`), `root_cause_tag`, `rule_version_id`, `period_key`, `version`.
  - `ledger_events` (append-only): Immutable event log with `UNIQUE (tenant_id, idempotency_key)` and `UNIQUE (batch_id, sequence_num)`.
  - `pending_approvals`: Maker-Checker workflow records enforcing `maker_actor_id != checker_actor_id` above `approval_threshold_micros`.
  - `rule_configs`: Immutable rule versions for micro-unit tolerances, cut-off windows (`23:59 UTC`, `17:00 EST`, local bank clearing schedules), and approval thresholds.
  - `accounting_periods`: Period lock states (`OPEN`, `SOFT`, `HARD`) rejecting backdated mutations with `409 PERIOD_LOCKED`.
  - `audit_log` (append-only): Immutable action history (`UPDATE` and `DELETE` revoked on the application DB role).

## Capabilities & Comparison Matrix

| Dimension                           | SettleState Core (`int64` FSM)                                     | Floating-Point / Spreadsheet Scripts                 | Ad-Hoc DB Row Updates                      |
| :---------------------------------- | :------------------------------------------------------------------- | :--------------------------------------------------- | :----------------------------------------- |
| **Monetary Representation**   | Exact `int64` micros (`1,000,000` / `$1.00`), string JSON wire | Binary floats (`float64`) / decimal rounding drift | Varies; often unguarded or mixed types     |
| **State Determinism**         | Pure `(state, event, rules)` fold; replayable from events          | Implicit script order; time/state side effects       | Overwrites state in place; no replay proof |
| **Idempotency & Concurrency** | `UNIQUE (tenant_id, idempotency_key)` + `FOR UPDATE` TX          | Manual file/row checks; race-prone under retries     | Often missing or non-transactional         |
| **Audit & Period Controls**   | Append-only `audit_log` + SoD approvals + `OPEN/SOFT/HARD` locks | Manual change logs; no lock enforcement              | Mutable history; hard to prove compliance  |
| **Deployment Footprint**      | Single static Go binary + embedded `web/` SPA + Postgres `:5432` | Local scripts / notebooks / manual sheets            | Custom service + ad-hoc SQL                |

### Embedded Web GUI (`web/`) & Operational Controls

- **GUI Views (Cooper's 5 UI States — Blank, Loading, Partial, Error, Ideal)**: Reconciliation Dashboard, Variance Hold & Dispute Workbench, Maker-Checker Approval Inbox, Step-Through Replay Inspector, Rule Config & Shadow-Test Studio, and Audit Trail with a pre-loaded synthetic tenant dataset toggle.
- **Environment & Runtime Knobs**: `DATABASE_URL`, `PORT` (`8080`), `AUTH_MODE`, `API_KEY_PEPPER`, `LOG_LEVEL`, `OTEL_EXPORTER_OTLP_ENDPOINT`, `FEATURE_FLAG_MAKER_CHECKER`, `FEATURE_FLAG_SHADOW_REPLAY`, plus `/healthz`, `/readyz`, and `/metrics`.
- **Static CI Guardrail**: Blocks any `float32`, `float64`, `time.Now()`, or `math/rand` usage inside `internal/domain/`.

## Ecosystem Context & Contributing

SettleState Core is Project 1 of a 4-project deterministic financial architecture alongside **StatementForge Ingest** (ingestion & DLQ pipeline), **LedgerForge MCP Bridge** (authenticated MCP orchestration), and **OracleChaos Suite** (independent `decimal.Decimal` `ROUND_HALF_EVEN` ground-truth oracle and chaos harness).

- See `CONTRIBUTING.md` for local test commands, migration rules, and domain purity checks.
- Report bugs or propose invariant improvements via repository Issues.
- If SettleState Core saves you reconciliation and debugging time, star the repository.
