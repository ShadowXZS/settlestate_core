# SettleState Core — Static Invariant, LOC & Test Hygiene Audit Ledger

> Audit Date: 2026-12-25
> Role: **Code Auditor** (*Static Invariant Verification, Test Hygiene & Spec Compliance*)
> Governing Rules: `.antigravity/rules/04-code-auditor.md`, `.antigravity/rules/05-test-refactorer.md`, `.antigravity/rules/40-acceptance-readiness-verifier.md`, `.antigravity/rules/antigravityrules.md`, `.antigravity/Agents.md`
> Unused Placeholders: `PROJECT_SPEC.md`: `N/A` (not present in repo) | `docs/CONFIG_FLAGS.md`: `N/A` (Phase `4.1`) | `docs/FLAG_HYGIENE_LEDGER.md`: `N/A` (Phase `4.1`) | `docs/SECURITY_BOUNDARIES.md`: `N/A` | `docs/ACCEPTANCE_REPORT.md`: `N/A` (not requested in write-scope) | `cmd/server/main.go`: `N/A` (not yet authored) | `Dockerfile` / `docker-compose.yml`: `N/A` (not yet authored)

---

## 1. Executive Summary

| Gate / Check | Status | Evidence / Notes |
| :--- | :--- | :--- |
| Domain purity (`float32\|float64\|time.Now(\|math/rand`) | `PASS` | Zero hits in `internal/domain/` (no `net/http`, `database/sql`, `pgx`, `os.`, `crypto/rand`) |
| Float-free money across `internal/app/`, `internal/adapters/`, `internal/config/`, `web/src/` | `PASS` | Zero `float32`/`float64` in Go; zero `parseFloat`/`Number()`/`toFixed`/`Math.` in `web/src/lib`, `types`, `fixtures`, `views` |
| Untyped escape scan (`any`, `@ts-ignore`, `@ts-expect-error`) | `PASS` | Zero hits in `web/src/lib/micros.ts`, `apiClient.ts`, `types/ledger.ts`, `fixtures/sandboxDataset.ts` |
| SQL schema (`BIGINT` micros, `FORCE RLS`, append-only revokes, SoD check) | `PASS` | Zero `FLOAT`/`DOUBLE`/`REAL`/`NUMERIC`/`DECIMAL`; exact `REVOKE UPDATE, DELETE ON audit_log, ledger_events FROM app_user;` at `migrations/001_init.sql:315` |
| Error code parity (`internal/domain/errors.go` ↔ `api/openapi.yaml` ↔ `web/src/types/ledger.ts`) | `PASS` | All 15 backend codes match identically; `web/` adds client-only `NETWORK_ERROR` |
| `/logo.png` shell wiring & local-first assets | `PASS` | Root & `web/public/logo.png` SHA-256 match (`b17e0c2f...83428`, 179,522 B); wired in `web/index.html` favicon & `web/src/App.tsx` header; zero remote URLs |
| Design tokens, 5-state Cooper coverage & plainspoken copy (`web/src/views/*`) | `PASS` | All 6 views cover 5/5 states (`IDLE\|INITIALIZING\|PROCESSING\|SUCCESS\|FAILURE`), 0 raw hex, 0 raw `px`, 0 inline styles, 0 banned buzzwords |
| File LOC ceilings (`<= 250` Go / `<= 150` TS/TSX) & function ceiling (`<= 40` LOC) | `FAIL (OPEN ITEMS)` | 4 Go files (`batches_handler.go`, `governance_handler.go`, `handler_test.go`, originally `service_test.go`) and 5 TS/TSX files (`types/ledger.ts`, `lib/micros.ts`, `lib/apiClient.ts`, `fixtures/sandboxDataset.ts`, originally `state.test.tsx`) exceeded caps; test files in write-scope remediated, production/adapter splits logged below |
| Cross-layer business-rule parity (`RequiresApproval` boundary) | `FAIL (OPEN ITEM)` | `domain/rules.go:108` & `VarianceWorkbench.tsx:66` use strict `>`, while `internal/app/governance.go:71` uses `>=` |
| Live Go checks (`go vet ./...`, `go test -race ./...`) | `BLOCKED` | `go` binary is not installed and `go.mod` is not present in this environment |
| Live `npm --prefix web run typecheck` / `npm --prefix web test` | `BLOCKED` | `web/package.json` is not present; Node `v24.19.0` rejects `.tsx` extensions under direct `node --test` |
| Node 24 direct TS invariant execution (`types/`, `lib/`, `fixtures/`) | `PASS` | Executed inline Node 24 ESM assertions (`NODE_TS_CHECKS_PASSED`) covering `AsyncState`, FSM, `BigInt` overflow, formatting, sandbox isolation, and `apiClient` shadow-write rejection |

---

## 2. Static Invariant Scan Results

### 2.1 Go Backend (`internal/`)
- **Domain Guardrail (`grep -rnE "float32|float64|time\.Now\(|math/rand|crypto/rand|database/sql|net/http|pgx|os\." internal/domain/`):**
  - Zero real violations. Substring matches occurred only on `Micros.` / `ToleranceMicros` / `ApprovalThresholdMicros` identifiers and comments.
  - `internal/domain/fsm.go` and `internal/domain/rules.go` import `time` strictly for caller-supplied `time.Time` values and `time.LoadLocation` (zero `time.Now()`).
- **App, Config & Adapters (`float32|float64`):** `CLEAN` (zero matches).
- **Cross-Tenant `404` Anti-Enumeration & Conflict Codes:**
  - `internal/domain/errors.go`: `TENANT_NOT_FOUND` -> `404`; `FSM_INVALID_TRANSITION`, `PERIOD_LOCKED`, `IDEMPOTENCY_CONFLICT`, `OPTIMISTIC_CONFLICT`, `CHECKSUM_MISMATCH`, `SEQUENCE_GAP` -> `409`; `SOD_VIOLATION`, `SHADOW_FLAG_DISABLED`, `SANDBOX_DISABLED`, `FORBIDDEN` -> `403`; `OVERFLOW_ERROR` -> `422`.
  - `internal/adapters/postgres/tx.go`: `pgx.ErrNoRows` and `23503` FK violations map to `404 TENANT_NOT_FOUND`; `23514` (`chk_pending_approvals_sod`) maps to `403 SOD_VIOLATION`; `23505` idempotency constraints map to `409 IDEMPOTENCY_CONFLICT`; raw SQL error messages/details are never leaked.
  - `internal/adapters/http/router.go:161`: Fallback `/` route returns `404 TENANT_NOT_FOUND`.
  - `internal/app/governance.go:98`: `recordDenial` clears `batchID` when `code == ErrCodeTenantNotFound` to avoid recording untrusted cross-tenant IDs in `audit_log`.
- **PostgreSQL Locking & Parameterization:**
  - `setLocalTenantSQL` uses parameterized `SELECT set_config('app.current_tenant_id', $1, true)`.
  - `batches`, `pending_approvals`, and `accounting_periods` lock rows via `FOR UPDATE` inside read-write transactions (`internal/adapters/postgres/batch_repo.go`, `governance_repo.go`).
  - `EventRepo` and `AuditWriter` contain zero `UPDATE` or `DELETE` SQL statements.

### 2.2 Database Schema (`migrations/001_init.sql`)
- Zero floating-point or decimal SQL column types (`FLOAT`, `DOUBLE`, `REAL`, `NUMERIC`, `DECIMAL`). All monetary columns are `BIGINT`.
- `app_user` created with `NOLOGIN NOBYPASSRLS` (lines 14–16).
- `ENABLE ROW LEVEL SECURITY` + `FORCE ROW LEVEL SECURITY` applied to all 6 core tables (`rule_configs`, `accounting_periods`, `batches`, `ledger_events`, `pending_approvals`, `audit_log`).
- Policies enforce fail-closed `tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')`.
- Composite tenant-scoped foreign keys prevent cross-tenant linking.
- `chk_pending_approvals_sod` enforces `checker_actor_id IS NULL OR checker_actor_id <> maker_actor_id` (line 194).
- Append-only privileges verified verbatim:
  - Line 313: `REVOKE DELETE ON batches, pending_approvals, accounting_periods FROM app_user;`
  - Line 314: `REVOKE UPDATE, DELETE ON rule_configs FROM app_user;`
  - Line 315: `REVOKE UPDATE, DELETE ON audit_log, ledger_events FROM app_user;`

### 2.3 Web SPA (`web/src/` & `web/index.html`)
- **Logo Wiring:**
  - `logo.png` and `web/public/logo.png` are byte-identical (`179522` bytes, SHA-256 `b17e0c2f796de66c8f36ad9f5d6cb15f546731e86076aac19fc7612527683428`).
  - `web/index.html`: `<link rel="icon" type="image/png" href="/logo.png" />` and `<link rel="apple-touch-icon" href="/logo.png" />`; zero external URLs.
  - `web/src/App.tsx`: `<img src="/logo.png" alt="SettleState Core" className="ss-logo-img" />` wrapped in `.ss-logo-plate` (`--surface-logo-plate: #FFFFFF`, `object-fit: contain`).
- **Design Token Source (`web/src/main.tsx`):** Defines Dark (`#0B0C10`, `#14171F`, `#1C212B`) and Light (`#F8FAFC`, `#FFFFFF`, `#F1F5F9`) custom properties, `:focus-visible` ring (`--focus-ring`), `tabular-nums`, and `@media (prefers-reduced-motion: reduce)` (`0ms` durations, static skeletons).
- **View Audit (`web/src/views/*.tsx`):**

| View File | LOC | 5-State Coverage | Raw Hex | Raw `px` | Inline `style={{` | Banned Buzzwords |
| :--- | ---: | :--- | :---: | :---: | :---: | :---: |
| `ApprovalInbox.tsx` | 142 | `5/5` | 0 | 0 | 0 | 0 |
| `AuditSandboxView.tsx` | 116 | `5/5` | 0 | 0 | 0 | 0 |
| `ReconciliationDashboard.tsx` | 135 | `5/5` | 0 | 0 | 0 | 0 |
| `ReplayInspector.tsx` | 138 | `5/5` | 0 | 0 | 0 | 0 |
| `RuleShadowStudio.tsx` | 123 | `5/5` | 0 | 0 | 0 | 0 |
| `VarianceWorkbench.tsx` | 149 | `5/5` | 0 | 0 | 0 | 0 |

---

## 3. LOC Ceiling & Function Length Audit

### 3.1 Files Exceeding Ceilings (After In-Scope Test Remediations)

| File | LOC | Ceiling | Status | Owner / Next Action |
| :--- | ---: | ---: | :--- | :--- |
| `internal/adapters/http/batches_handler.go` | 323 | 250 | `OVER` | Split DTOs/mappers into `batches_dto.go` (Phase `4.0`/`4.1`) |
| `internal/adapters/http/governance_handler.go` | 448 | 250 | `OVER` | Split DTOs/mappers & domain handlers (Phase `4.0`/`4.1`) |
| `internal/adapters/http/handler_test.go` | 528 | 250 | `OVER` | Split test harness (`testenv_test.go`) from suites (Phase `4.0`/`4.1`) |
| `web/src/types/ledger.ts` | 244 | 150 | `OVER` | Split `stateMachine.ts` & `contracts.ts` (Phase `4.0`/`4.1`) |
| `web/src/lib/micros.ts` | 227 | 150 | `OVER` | Split `microsFormat.ts` from `microsMath.ts` (Phase `4.0`/`4.1`) |
| `web/src/lib/apiClient.ts` | 191 | 150 | `OVER` | Split response type guards into `apiGuards.ts` (Phase `4.0`/`4.1`) |
| `web/src/fixtures/sandboxDataset.ts` | 231 | 150 | `OVER` | Split batch/approval/replay builders (Phase `4.0`/`4.1`) |

### 3.2 Files Approaching Ceilings (`> 120` WARN for UI / Near `250` for Go)
- **Go (all `<= 250`):** `internal/app/service.go` (250), `internal/domain/errors.go` (249), `internal/app/governance.go` (249), `internal/app/shadow.go` (247), `internal/app/memstore_test.go` (246 after split), `internal/domain/fsm.go` (244), `internal/domain/money.go` (243), `internal/adapters/postgres/governance_repo.go` (243), `internal/adapters/http/middleware.go` (241), `internal/config/config_test.go` (241), `internal/app/ports.go` (240), `internal/adapters/postgres/batch_repo.go` (238), `internal/config/config.go` (236), `internal/adapters/http/router.go` (231), `internal/adapters/postgres/tx.go` (230), `internal/adapters/postgres/postgres_test.go` (225), `internal/adapters/http/errors.go` (222), `internal/domain/replay.go` (219), `internal/adapters/postgres/pool.go` (211), `internal/domain/rules.go` (201), `internal/domain/money_test.go` (200), `internal/domain/fsm_test.go` (160), `internal/app/governance_test.go` (154), `internal/domain/replay_test.go` (143), `internal/domain/rules_test.go` (139), `internal/app/service_test.go` (120 after split), `internal/adapters/postgres/audit_writer.go` (95), `internal/domain/errors_test.go` (78 new).
- **Web UI (`> 120` WARN, all `<= 150`):** `VarianceWorkbench.tsx` (149), `ApprovalInbox.tsx` (142), `App.tsx` (139), `ReplayInspector.tsx` (138), `state.test.tsx` (138 after split), `ReconciliationDashboard.tsx` (135), `shell.test.tsx` (129), `main.tsx` (125), `RuleShadowStudio.tsx` (123). Compliant under 120: `AuditSandboxView.tsx` (116), `micros.test.tsx` (86 new).

### 3.3 Go Functions `> 35` LOC
- **`OVER 40`:** `internal/adapters/http/handler_test.go:444-487` `TestRBACMakerCheckerAndFeatureFlags` (`44 LOC`) — outside write-scope; split in Phase `4.0`/`4.1`.
- **`NEAR 40` (36–40 LOC):** `internal/app/service.go:131-170` (`persistIngest`, 40), `internal/adapters/http/handler_test.go:489-528` (40), `internal/adapters/http/governance_handler.go:226-264` (`decodeCreateRuleReq`, 39), `internal/adapters/http/handler_test.go:274-312` (`newTestEnv`, 39), `internal/adapters/http/handler_test.go:341-378` (38), `internal/config/config_test.go:204-241` (38), `internal/app/governance_test.go:31-67` (`TestRBAC_Denials`, 37), `internal/domain/rules_test.go:104-139` (36), `internal/adapters/http/governance_handler.go:279-314` (`runShadowSimulation`, 36).

---

## 4. Test Hygiene Remediations Applied (In-Scope)

| Change | File(s) | Reason |
| :--- | :--- | :--- |
| Added canonical error contract tests | `internal/domain/errors_test.go` (`78 LOC`) | Added table-driven `StatusCodeFor` coverage for all 15 canonical codes (`404`, `409`, `403`, `422`, `400`, `401`, `500`), slice-clone immutability (`WithDetails`), correlation copy isolation (`WithCorrelationID`), and nil receiver safety. |
| Split oversized app test file & eliminated assertion roulette | `internal/app/memstore_test.go` (`246 LOC`), `internal/app/service_test.go` (`120 LOC`) | Previous `service_test.go` was `351 LOC` (`OVER 250`). Extracted in-memory boundary store into `memstore_test.go`, split compound tests into single-reason behavioral tests (`TestIngestBatch_IdempotentReplayReturnsExistingBatch`, `TestIngestBatch_MismatchedPayloadReturnsIdempotencyConflict`, `TestTransitionBatch_IllegalJumpReturnsFSMConflict`, `TestTransitionBatch_StaleVersionReturnsOptimisticConflict`, `TestCrossTenantIsolation_ReturnsNotFoundWithoutLeakingBatchID`, `TestVerifyReplay_ConfirmsZeroPermutationDrift`, `TestRunShadowSimulation_RespectsFlagAndPerformsZeroWrites`), and added optimistic-lock + audit denial non-leakage checks. |
| Split oversized web test file & parameterized tables | `web/src/state.test.tsx` (`138 LOC`), `web/src/micros.test.tsx` (`86 LOC`) | Previous `state.test.tsx` was `204 LOC` (`OVER 150`). Extracted `BigInt` micro-unit validation, overflow, arithmetic, and formatting tests into `micros.test.tsx` and converted FSM matrix / error normalization checks into focused behavioral assertions. |

---

## 5. Open Findings & Action Items for Phase `4.0` / `4.1`

1. **`[HIGH — Correctness]` Maker-Checker Threshold Boundary Mismatch:**
   - `internal/domain/rules.go:108` (`RequiresApproval`) and `web/src/views/VarianceWorkbench.tsx:66` use strict `>` (`absDelta > threshold`), matching `domain/fsm.go:158`.
   - `internal/app/governance.go:71` (`requiresMakerChecker`) uses `>=` (`rule.RequiresApproval(absDelta) || absDelta == rule.ApprovalThresholdMicros`).
   - Align `app`, `domain`, and `web` on a single contract rule before Phase `4.1` acceptance.
2. **`[MEDIUM — Auditability]` HTTP Shadow Flag Pre-Check Skips Denial Audit:**
   - `internal/adapters/http/governance_handler.go:314` returns `403 SHADOW_FLAG_DISABLED` before calling `h.svc.RunShadowSimulation`, bypassing `s.recordDenial` audit logging inside `internal/app/shadow.go:175`.
3. **`[MEDIUM — Integrity]` Incomplete Rule Config Checksum Coverage:**
   - `internal/adapters/http/governance_handler.go:275` (`decodeCreateRuleReq`) hashes only `tenant_id | rule_version_id | tolerance_micros | approval_threshold_micros`, omitting `psp_source`, `currency`, `cutoff_time_local`, `cutoff_timezone`, and `clearing_schedule`.
4. **`[MEDIUM — Accessibility]` Modal `Escape` & Focus Trap Wiring:**
   - `web/src/views/VarianceWorkbench.tsx` and `web/src/views/ApprovalInbox.tsx` render `role="dialog" aria-modal="true"` without `Escape` key dismissal or keyboard focus trapping (per `docs/UI_SPEC.md` §5).
5. **`[MEDIUM — Maintainability]` Production / Adapter File LOC Splits:**
   - Decompose the 3 HTTP adapter files (`batches_handler.go`, `governance_handler.go`, `handler_test.go`) and 4 web TS support files (`types/ledger.ts`, `lib/micros.ts`, `lib/apiClient.ts`, `fixtures/sandboxDataset.ts`) listed in §3.1.
6. **`[LOW — Contract]` Pagination Total, Error Code & Limit Caps:**
   - `internal/adapters/http/batches_handler.go:120` sets `total: int64(len(items))` (current page length, not filtered count).
   - `internal/adapters/http/errors.go:88` (`NewMakerCheckerDisabledError`) reuses `ErrCodeForbidden` instead of a dedicated `ErrorCode`.
   - `internal/adapters/postgres/batch_repo.go:20` allows `maxBatchListLimit = 200` while `api/openapi.yaml` specifies `LimitParam` max `100` (HTTP enforces `100`).
7. **`[BLOCKER — Build/Verify]` Missing Toolchain & Packaging Artifacts:**
   - Install Go 1.24+, author `go.mod`, `web/package.json`, `PROJECT_SPEC.md`, `cmd/server/main.go`, `Dockerfile`, and `docker-compose.yml` to unlock `go vet ./...`, `go test -race ./...`, `npm --prefix web run typecheck`, `npm --prefix web test`, and Docker smoke verification.
