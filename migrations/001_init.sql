-- SettleState Core — Initial PostgreSQL 16+ Schema (Phase 0.1)
-- Invariants:
--   * Monetary values are exact BIGINT micro-units (1.00 = 1,000,000 micros); zero floating-point types.
--   * All 6 core tables enforce tenant isolation via FORCE ROW LEVEL SECURITY + SET LOCAL app.current_tenant_id.
--   * Append-only audit_log and ledger_events revoke UPDATE and DELETE from app_user.
--   * Composite tenant-scoped foreign keys prevent cross-tenant referential leaks and circular FKs.
--   * Forward/rollback lifecycle orchestration deferred to 22-database-migration-lifecycle-engineer.md.

BEGIN;

-- Application runtime role (non-superuser, NOBYPASSRLS so RLS always applies).
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'app_user') THEN
        CREATE ROLE app_user NOLOGIN NOBYPASSRLS;
    END IF;
END
$$;

-- 1. Immutable settlement rule versions (tolerances, cut-off windows, approval thresholds).
CREATE TABLE rule_configs (
    tenant_id                 TEXT        NOT NULL,
    rule_version_id           TEXT        NOT NULL,
    psp_source                TEXT        NOT NULL,
    currency                  CHAR(3)     NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    tolerance_micros          BIGINT      NOT NULL CHECK (tolerance_micros >= 0),
    approval_threshold_micros BIGINT      NOT NULL CHECK (approval_threshold_micros >= 0),
    cutoff_time_local         TEXT        NOT NULL,
    cutoff_timezone           TEXT        NOT NULL,
    clearing_schedule         TEXT        NOT NULL,
    effective_from            TIMESTAMPTZ NOT NULL,
    effective_to              TIMESTAMPTZ NULL CHECK (effective_to IS NULL OR effective_to > effective_from),
    is_active                 BOOLEAN     NOT NULL DEFAULT TRUE,
    created_by_actor_id       TEXT        NOT NULL,
    checksum_sha256           CHAR(64)    NOT NULL CHECK (checksum_sha256 ~ '^[0-9a-f]{64}$'),
    created_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, rule_version_id)
);

CREATE INDEX idx_rule_configs_lookup
    ON rule_configs (tenant_id, psp_source, currency, effective_from DESC);
CREATE INDEX idx_rule_configs_active
    ON rule_configs (tenant_id, is_active) WHERE is_active = TRUE;

-- 2. Accounting periods and lock state governance (OPEN | SOFT | HARD).
CREATE TABLE accounting_periods (
    tenant_id               TEXT        NOT NULL,
    period_key              TEXT        NOT NULL CHECK (period_key ~ '^[0-9]{4}-(0[1-9]|1[0-2])$'),
    lock_state              TEXT        NOT NULL CHECK (lock_state IN ('OPEN', 'SOFT', 'HARD')),
    soft_locked_at          TIMESTAMPTZ NULL,
    soft_locked_by_actor_id TEXT        NULL,
    hard_locked_at          TIMESTAMPTZ NULL,
    hard_locked_by_actor_id TEXT        NULL,
    reason_code             TEXT        NULL,
    version                 BIGINT      NOT NULL DEFAULT 1 CHECK (version >= 1),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, period_key),
    CONSTRAINT chk_period_soft_metadata CHECK (
        lock_state <> 'SOFT' OR (soft_locked_at IS NOT NULL AND soft_locked_by_actor_id IS NOT NULL)
    ),
    CONSTRAINT chk_period_hard_metadata CHECK (
        lock_state <> 'HARD' OR (hard_locked_at IS NOT NULL AND hard_locked_by_actor_id IS NOT NULL)
    )
);

CREATE INDEX idx_accounting_periods_state
    ON accounting_periods (tenant_id, lock_state, period_key DESC);

-- 3. Settlement batch current projection (exact BIGINT micro-unit buckets).
CREATE TABLE batches (
    batch_id            TEXT        PRIMARY KEY,
    tenant_id           TEXT        NOT NULL,
    psp_source          TEXT        NOT NULL,
    period_key          TEXT        NOT NULL,
    currency            CHAR(3)     NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    state               TEXT        NOT NULL CHECK (state IN ('INGESTED', 'MATCHED', 'VARIANCE_HOLD', 'DISPUTED', 'RESOLVED')),
    gross_micros        BIGINT      NOT NULL DEFAULT 0,
    fee_micros          BIGINT      NOT NULL DEFAULT 0,
    refund_micros       BIGINT      NOT NULL DEFAULT 0,
    chargeback_micros   BIGINT      NOT NULL DEFAULT 0,
    reserve_micros      BIGINT      NOT NULL DEFAULT 0,
    adjustment_micros   BIGINT      NOT NULL DEFAULT 0,
    net_micros          BIGINT      NOT NULL DEFAULT 0,
    expected_net_micros BIGINT      NOT NULL DEFAULT 0,
    variance_micros     BIGINT      NOT NULL DEFAULT 0,
    root_cause_tag      TEXT        NOT NULL DEFAULT 'UNCLASSIFIED' CHECK (root_cause_tag IN (
        'TIMING_CUTOFF', 'FEE_DISCREPANCY', 'FX_SPREAD', 'UNMATCHED_REFUND',
        'CHARGEBACK_DEBIT', 'RESERVE_HOLD', 'DUPLICATE_SETTLEMENT',
        'MISSING_PAYOUT', 'MANUAL_ADJUSTMENT', 'UNCLASSIFIED'
    )),
    rule_version_id     TEXT        NOT NULL,
    last_sequence_num   BIGINT      NOT NULL DEFAULT 0 CHECK (last_sequence_num >= 0),
    checksum_sha256     CHAR(64)    NOT NULL CHECK (checksum_sha256 ~ '^[0-9a-f]{64}$'),
    is_synthetic        BOOLEAN     NOT NULL DEFAULT FALSE,
    version             BIGINT      NOT NULL DEFAULT 1 CHECK (version >= 1),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_batches_tenant_batch UNIQUE (tenant_id, batch_id),
    CONSTRAINT fk_batches_period
        FOREIGN KEY (tenant_id, period_key)
        REFERENCES accounting_periods (tenant_id, period_key)
        ON DELETE RESTRICT,
    CONSTRAINT fk_batches_rule
        FOREIGN KEY (tenant_id, rule_version_id)
        REFERENCES rule_configs (tenant_id, rule_version_id)
        ON DELETE RESTRICT
);

CREATE INDEX idx_batches_tenant_period_state
    ON batches (tenant_id, period_key, state, updated_at DESC);
CREATE INDEX idx_batches_tenant_psp_period
    ON batches (tenant_id, psp_source, period_key);
CREATE INDEX idx_batches_open_exceptions
    ON batches (tenant_id, root_cause_tag, updated_at DESC)
    WHERE state IN ('VARIANCE_HOLD', 'DISPUTED');

-- 4. Append-only immutable ledger events (idempotent & strictly sequenced per batch).
CREATE TABLE ledger_events (
    event_id             TEXT        PRIMARY KEY,
    tenant_id            TEXT        NOT NULL,
    batch_id             TEXT        NOT NULL,
    sequence_num         BIGINT      NOT NULL CHECK (sequence_num >= 1),
    idempotency_key      TEXT        NOT NULL CHECK (length(trim(idempotency_key)) > 0),
    request_hash_sha256  CHAR(64)    NOT NULL CHECK (request_hash_sha256 ~ '^[0-9a-f]{64}$'),
    event_type           TEXT        NOT NULL CHECK (event_type IN (
        'BATCH_INGESTED', 'STATE_TRANSITION', 'VARIANCE_ADJUSTMENT',
        'APPROVAL_EXECUTED', 'REPLAY_VERIFIED'
    )),
    from_state           TEXT        NULL CHECK (from_state IS NULL OR from_state IN ('INGESTED', 'MATCHED', 'VARIANCE_HOLD', 'DISPUTED', 'RESOLVED')),
    to_state             TEXT        NOT NULL CHECK (to_state IN ('INGESTED', 'MATCHED', 'VARIANCE_HOLD', 'DISPUTED', 'RESOLVED')),
    reason_code          TEXT        NOT NULL,
    gross_micros         BIGINT      NOT NULL DEFAULT 0,
    fee_micros           BIGINT      NOT NULL DEFAULT 0,
    refund_micros        BIGINT      NOT NULL DEFAULT 0,
    chargeback_micros    BIGINT      NOT NULL DEFAULT 0,
    reserve_micros       BIGINT      NOT NULL DEFAULT 0,
    adjustment_micros    BIGINT      NOT NULL DEFAULT 0,
    net_micros           BIGINT      NOT NULL DEFAULT 0,
    variance_micros      BIGINT      NOT NULL DEFAULT 0,
    rule_version_id      TEXT        NOT NULL,
    actor_id             TEXT        NOT NULL,
    actor_role           TEXT        NOT NULL,
    correlation_id       TEXT        NOT NULL,
    prev_checksum_sha256 CHAR(64)    NULL CHECK (prev_checksum_sha256 IS NULL OR prev_checksum_sha256 ~ '^[0-9a-f]{64}$'),
    checksum_sha256      CHAR(64)    NOT NULL CHECK (checksum_sha256 ~ '^[0-9a-f]{64}$'),
    recorded_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_ledger_events_tenant_idem UNIQUE (tenant_id, idempotency_key),
    CONSTRAINT uq_ledger_events_batch_seq UNIQUE (batch_id, sequence_num),
    CONSTRAINT fk_ledger_events_batch
        FOREIGN KEY (tenant_id, batch_id)
        REFERENCES batches (tenant_id, batch_id)
        ON DELETE RESTRICT,
    CONSTRAINT fk_ledger_events_rule
        FOREIGN KEY (tenant_id, rule_version_id)
        REFERENCES rule_configs (tenant_id, rule_version_id)
        ON DELETE RESTRICT
);

CREATE INDEX idx_ledger_events_replay
    ON ledger_events (tenant_id, batch_id, sequence_num ASC);
CREATE INDEX idx_ledger_events_recorded
    ON ledger_events (tenant_id, recorded_at DESC);
CREATE INDEX idx_ledger_events_correlation
    ON ledger_events (tenant_id, correlation_id);

-- 5. Maker-Checker approval queue (DB-enforced Segregation of Duties: maker != checker).
CREATE TABLE pending_approvals (
    approval_id               TEXT        PRIMARY KEY,
    tenant_id                 TEXT        NOT NULL,
    batch_id                  TEXT        NOT NULL,
    period_key                TEXT        NOT NULL,
    rule_version_id           TEXT        NOT NULL,
    idempotency_key           TEXT        NOT NULL CHECK (length(trim(idempotency_key)) > 0),
    request_hash_sha256       CHAR(64)    NOT NULL CHECK (request_hash_sha256 ~ '^[0-9a-f]{64}$'),
    from_state                TEXT        NOT NULL CHECK (from_state IN ('INGESTED', 'MATCHED', 'VARIANCE_HOLD', 'DISPUTED', 'RESOLVED')),
    to_state                  TEXT        NOT NULL CHECK (to_state IN ('INGESTED', 'MATCHED', 'VARIANCE_HOLD', 'DISPUTED', 'RESOLVED')),
    reason_code               TEXT        NOT NULL,
    gross_micros              BIGINT      NOT NULL DEFAULT 0,
    fee_micros                BIGINT      NOT NULL DEFAULT 0,
    refund_micros             BIGINT      NOT NULL DEFAULT 0,
    chargeback_micros         BIGINT      NOT NULL DEFAULT 0,
    reserve_micros            BIGINT      NOT NULL DEFAULT 0,
    adjustment_micros         BIGINT      NOT NULL DEFAULT 0,
    proposed_abs_delta_micros BIGINT      NOT NULL CHECK (proposed_abs_delta_micros >= 0),
    approval_threshold_micros BIGINT      NOT NULL CHECK (approval_threshold_micros >= 0),
    maker_actor_id            TEXT        NOT NULL,
    checker_actor_id          TEXT        NULL,
    status                    TEXT        NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'APPROVED', 'REJECTED', 'EXPIRED')),
    decision_reason_code      TEXT        NULL,
    decision_note             TEXT        NULL CHECK (decision_note IS NULL OR length(decision_note) <= 280),
    correlation_id            TEXT        NOT NULL,
    version                   BIGINT      NOT NULL DEFAULT 1 CHECK (version >= 1),
    created_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    decided_at                TIMESTAMPTZ NULL,
    expires_at                TIMESTAMPTZ NOT NULL CHECK (expires_at > created_at),
    CONSTRAINT uq_pending_approvals_tenant_idem UNIQUE (tenant_id, idempotency_key),
    CONSTRAINT chk_pending_approvals_sod CHECK (checker_actor_id IS NULL OR checker_actor_id <> maker_actor_id),
    CONSTRAINT chk_pending_approvals_decision CHECK (
        (status = 'PENDING' AND checker_actor_id IS NULL AND decided_at IS NULL)
        OR (status IN ('APPROVED', 'REJECTED') AND checker_actor_id IS NOT NULL AND decision_reason_code IS NOT NULL AND decided_at IS NOT NULL)
        OR (status = 'EXPIRED' AND decided_at IS NOT NULL)
    ),
    CONSTRAINT fk_pending_approvals_batch
        FOREIGN KEY (tenant_id, batch_id)
        REFERENCES batches (tenant_id, batch_id)
        ON DELETE RESTRICT,
    CONSTRAINT fk_pending_approvals_period
        FOREIGN KEY (tenant_id, period_key)
        REFERENCES accounting_periods (tenant_id, period_key)
        ON DELETE RESTRICT,
    CONSTRAINT fk_pending_approvals_rule
        FOREIGN KEY (tenant_id, rule_version_id)
        REFERENCES rule_configs (tenant_id, rule_version_id)
        ON DELETE RESTRICT
);

CREATE INDEX idx_pending_approvals_queue
    ON pending_approvals (tenant_id, status, created_at ASC);
CREATE INDEX idx_pending_approvals_batch
    ON pending_approvals (tenant_id, batch_id, status);
CREATE INDEX idx_pending_approvals_maker
    ON pending_approvals (tenant_id, maker_actor_id, status);

-- 6. Append-only tamper-evident audit trail (no PII, secrets, or raw credentials in metadata_json).
CREATE TABLE audit_log (
    audit_id         BIGSERIAL   PRIMARY KEY,
    tenant_id        TEXT        NOT NULL,
    batch_id         TEXT        NULL,
    period_key       TEXT        NULL,
    actor_id         TEXT        NOT NULL,
    actor_role       TEXT        NOT NULL,
    action           TEXT        NOT NULL,
    from_state       TEXT        NULL CHECK (from_state IS NULL OR from_state IN ('INGESTED', 'MATCHED', 'VARIANCE_HOLD', 'DISPUTED', 'RESOLVED')),
    to_state         TEXT        NULL CHECK (to_state IS NULL OR to_state IN ('INGESTED', 'MATCHED', 'VARIANCE_HOLD', 'DISPUTED', 'RESOLVED')),
    outcome          TEXT        NOT NULL CHECK (outcome IN ('ALLOWED', 'REJECTED', 'PENDING_APPROVAL')),
    error_code       TEXT        NULL,
    reason_code      TEXT        NULL,
    correlation_id   TEXT        NOT NULL,
    idempotency_key  TEXT        NULL,
    prev_hash_sha256 CHAR(64)    NULL CHECK (prev_hash_sha256 IS NULL OR prev_hash_sha256 ~ '^[0-9a-f]{64}$'),
    entry_hash_sha256 CHAR(64)   NOT NULL CHECK (entry_hash_sha256 ~ '^[0-9a-f]{64}$'),
    metadata_json    JSONB       NOT NULL DEFAULT '{}'::jsonb,
    recorded_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Nullable batch_id prevents FK errors on non-batch events and avoids logging untrusted cross-tenant IDs.
    CONSTRAINT fk_audit_log_batch
        FOREIGN KEY (tenant_id, batch_id)
        REFERENCES batches (tenant_id, batch_id)
        ON DELETE RESTRICT
);

CREATE INDEX idx_audit_log_tenant_time
    ON audit_log (tenant_id, recorded_at DESC, audit_id DESC);
CREATE INDEX idx_audit_log_batch
    ON audit_log (tenant_id, batch_id, recorded_at DESC)
    WHERE batch_id IS NOT NULL;
CREATE INDEX idx_audit_log_correlation
    ON audit_log (tenant_id, correlation_id);
CREATE INDEX idx_audit_log_actor
    ON audit_log (tenant_id, actor_id, recorded_at DESC);

-- Fail-closed Row-Level Security using transaction-local SET LOCAL app.current_tenant_id.
ALTER TABLE rule_configs       ENABLE ROW LEVEL SECURITY;
ALTER TABLE rule_configs       FORCE  ROW LEVEL SECURITY;
ALTER TABLE accounting_periods ENABLE ROW LEVEL SECURITY;
ALTER TABLE accounting_periods FORCE  ROW LEVEL SECURITY;
ALTER TABLE batches            ENABLE ROW LEVEL SECURITY;
ALTER TABLE batches            FORCE  ROW LEVEL SECURITY;
ALTER TABLE ledger_events      ENABLE ROW LEVEL SECURITY;
ALTER TABLE ledger_events      FORCE  ROW LEVEL SECURITY;
ALTER TABLE pending_approvals  ENABLE ROW LEVEL SECURITY;
ALTER TABLE pending_approvals  FORCE  ROW LEVEL SECURITY;
ALTER TABLE audit_log          ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_log          FORCE  ROW LEVEL SECURITY;

CREATE POLICY rule_configs_tenant_isolation ON rule_configs
    FOR ALL TO app_user
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''))
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''));

CREATE POLICY accounting_periods_tenant_isolation ON accounting_periods
    FOR ALL TO app_user
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''))
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''));

CREATE POLICY batches_tenant_isolation ON batches
    FOR ALL TO app_user
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''))
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''));

CREATE POLICY ledger_events_tenant_isolation ON ledger_events
    FOR ALL TO app_user
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''))
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''));

CREATE POLICY pending_approvals_tenant_isolation ON pending_approvals
    FOR ALL TO app_user
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''))
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''));

CREATE POLICY audit_log_tenant_isolation ON audit_log
    FOR ALL TO app_user
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''))
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), ''));

-- Least-privilege grants & strict append-only enforcement.
REVOKE ALL ON rule_configs, accounting_periods, batches, ledger_events, pending_approvals, audit_log FROM PUBLIC;

GRANT USAGE ON SCHEMA public TO app_user;
GRANT SELECT, INSERT, UPDATE ON batches, pending_approvals, accounting_periods TO app_user;
GRANT SELECT, INSERT ON rule_configs, ledger_events, audit_log TO app_user;
GRANT USAGE, SELECT ON SEQUENCE audit_log_audit_id_seq TO app_user;

REVOKE DELETE ON batches, pending_approvals, accounting_periods FROM app_user;
REVOKE UPDATE, DELETE ON rule_configs FROM app_user;
REVOKE UPDATE, DELETE ON audit_log, ledger_events FROM app_user;

COMMIT;
