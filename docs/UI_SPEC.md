# SettleState Core — UI Specification & State Architecture

> Status: Drafted (UX Systems Designer — Phase `0.2` artifacts)
> Depends On: `docs/DESIGN_SYSTEM.md`, `internal/config/config.go` (`FEATURE_FLAG_MAKER_CHECKER`, `FEATURE_FLAG_SHADOW_REPLAY`)
> Governing Rules: `.antigravity/rules/02-ux-systems-designer.md`, `.antigravity/rules/11-copywriter.md`, `.antigravity/rules/12-accessibility-interaction-specialist.md`, `.antigravity/rules/antigravityrules.md`
> Protected Shell Files (Read-Only for feature phases): `web/src/App.tsx`, `web/src/main.tsx`, `web/index.html`, `cmd/server/main.go`
> Unused Placeholders: `<marketing-landing-page>`: `N/A` | `<websocket-live-cursor>`: `N/A` | `<file-upload-dropzone>`: `N/A`

## 1. Async Lifecycle State Machine (Discriminated Union)

Every view and mutating workflow MUST model its asynchronous state using a single exhaustive discriminated union (no loose parallel booleans like `isLoading`, `isError`, `hasData`).

```ts
type AsyncState<TData, TWarning = string> =
  | { readonly kind: "IDLE" }
  | { readonly kind: "INITIALIZING"; readonly message: string }
  | { readonly kind: "PROCESSING"; readonly message: string; readonly previous?: TData; readonly idempotencyKey?: string }
  | { readonly kind: "SUCCESS"; readonly data: TData; readonly warning?: TWarning }
  | {
      readonly kind: "FAILURE";
      readonly code: DomainErrorCode;
      readonly title: string;
      readonly message: string;
      readonly retryable: boolean;
      readonly correlationId: string;
      readonly previous?: TData;
    };
```

### Allowed Transitions

| From | Event | To | Notes |
| :--- | :--- | :--- | :--- |
| `IDLE` | `mount` / `fetch` | `INITIALIZING` | First load before any cached payload exists |
| `INITIALIZING` | `resolve` (empty set) | `SUCCESS` (`data` empty) | Maps to Cooper **Blank** state |
| `INITIALIZING` | `resolve` (populated) | `SUCCESS` | Maps to **Ideal** (or **Partial** if `warning` present) |
| `INITIALIZING` | `reject` | `FAILURE` | Maps to Cooper **Error** state |
| `SUCCESS` | `submit` / `refresh` / `step` | `PROCESSING` | Preserves `previous` data to prevent layout jump |
| `PROCESSING` | `resolve` | `SUCCESS` | Updates snapshot; announces result via `aria-live="polite"` |
| `PROCESSING` | `reject` | `FAILURE` | Retains `previous` + draft inputs + `idempotencyKey` for safe retry |
| `FAILURE` | `retry` | `PROCESSING` (if `previous`) or `INITIALIZING` | Reuses exact `idempotencyKey` on mutating retries |

### Mapping to Cooper's 5 Core UI States

| Cooper State | Discriminated Union Condition | Visual & ARIA Contract |
| :--- | :--- | :--- |
| **Blank / Empty** | `IDLE` or `SUCCESS` with zero records | Clear title, plainspoken reason, primary next action; never an empty table |
| **Loading / Progress** | `INITIALIZING` (skeleton) or `PROCESSING` (inline progress bar/spinner + preserved view) | `aria-busy="true"`, `role="status"` polite announcement; reduced-motion replaces shimmer with static `--bg-elevated` blocks |
| **Partial / Warning** | `SUCCESS` with `warning` set (e.g., `SOFT` lock, feature flag off, truncated page, Sandbox active, or degraded readiness) | Warning banner above affected region using `--color-warning-text` + `▲` glyph + plain next step; primary data stays usable |
| **Error / Recovery** | `FAILURE` | Inline alert (`role="alert"`) displaying plain title, actionable message, error code, copyable `correlationId`, and `Retry request` (only when `retryable: true`) |
| **Ideal / Populated** | `SUCCESS` with data and no warnings | Full interactive workspace with right-aligned `tabular-nums` micros and distinct semantic badges |

---

## 2. Global App Shell, Landmarks & Navigation

### 2.1 Semantic HTML Structure

- **Skip Link:** First focusable element (`<a href="#main-content">Skip to main content</a>`), visually hidden until `:focus-visible`.
- **`<header>` (Topbar, `--space-12` height, `--bg-surface`, bottom `--border-subtle`):**
  - Mobile drawer toggle button (below `--bp-compact`, `aria-expanded`, `aria-controls="primary-nav"`).
  - Active view breadcrumb + active tenant badge + active period lock badge (`OPEN` / `SOFT` / `HARD`).
  - Sandbox indicator pill (visible **only** when Sandbox Mode is active; links to exit/reset controls).
  - `Exact micros` display toggle (`aria-pressed`).
  - Theme toggle (`Dark` / `Light`, `aria-label="Switch color theme"`).
  - Active actor badge (`actor_id` + `role` chip — display only, never trusted for authorization).
- **`<nav id="primary-nav" aria-label="Primary navigation">` (Sidebar `--sidebar-width` desktop / `64px` tablet rail / modal drawer mobile):**
  - Brand link (`<a href="/">`): `/logo.png` inside `32px × 32px` `--surface-logo-plate` container (`object-contain`, `alt=""` adjacent to `SettleState Core`).
  - 6 ordered routes with `aria-current="page"` on active item:
    1. `Reconciliation` (`/`)
    2. `Disputes` (`/disputes`) — badge count of `VARIANCE_HOLD` + `DISPUTED`
    3. `Approvals` (`/approvals`) — badge count of `PENDING` (muted padlock icon if `FEATURE_FLAG_MAKER_CHECKER=false`)
    4. `Replay Inspector` (`/replay`)
    5. `Rules & Shadow Test` (`/rules`) — subtle `OFF` chip when `FEATURE_FLAG_SHADOW_REPLAY=false`
    6. `Audit & Sandbox` (`/audit`)
- **`<main id="main-content" tabindex="-1">` (`--bg-base` canvas, max width `--content-max-width`):**
  - Renders active view header, optional persistent Sandbox / Period Lock banner, and view workspace.
- **`<footer>` (compact status strip):** Service version, read-only health indicator (`/readyz`), and keyboard shortcut guide trigger (`?`).

### 2.2 Global Keyboard & Focus Contract

| Key | Scope | Behavior |
| :--- | :--- | :--- |
| `Tab` / `Shift+Tab` | Global | Moves focus strictly in visual DOM order with `--focus-ring` always visible |
| `Enter` / `Space` | Buttons, checkboxes, table row links, tabs | Activates control (`Space` toggles checkboxes/switches; never scrolls page when inside control) |
| `Escape` | Modals, drawers, popovers | Closes topmost overlay and restores focus to the exact trigger element |
| `ArrowLeft` / `ArrowRight` | Tablists, Replay step scrubber | Moves between tabs or steps backward/forward one ledger event |
| `ArrowUp` / `ArrowDown` | Dropdown menus, dense ledger grids | Moves row/option focus via roving `tabindex` |
| `Home` / `End` | Replay Inspector, Tablists | Jumps to first/last event sequence or tab |
| `?` | Global (outside inputs) | Opens Keyboard Shortcuts dialog |

- **Target Sizes:** Primary buttons and top-level nav controls maintain `>= 44px × 44px` hit target on touch/primary flows; compact dense table action buttons maintain `>= 28px` height with `>= 4px` spacing (`>= 24px × 24px` WCAG 2.2 AA minimum).
- **Focus Trap Prevention:** Only open `role="dialog" aria-modal="true"` modals constrain `Tab` focus; all inline drawers/popovers release focus cleanly on `Escape` or outside click.

---

## 3. Atomic Design Decomposition (`<= 150 LOC` per Component)

| Tier | Component Name | Target Path (Phase `3.x`) | LOC Budget | Responsibility |
| :--- | :--- | :--- | :--- | :--- |
| **Atom** | `MicrosAmount` | `web/src/components/atoms/MicrosAmount.tsx` | `<= 60` | `BigInt`-only string formatter, `tabular-nums`, sign `−`, currency code, `aria-label` |
| **Atom** | `StateBadge` | `web/src/components/atoms/StateBadge.tsx` | `<= 60` | Renders FSM, Period Lock, or Approval badge with glyph + label + semantic token |
| **Atom** | `RootCauseTag` | `web/src/components/atoms/RootCauseTag.tsx` | `<= 55` | Renders one of 10 attribution tags with unique glyph + contrast-verified tint |
| **Atom** | `Button` | `web/src/components/atoms/Button.tsx` | `<= 65` | Variant (`primary`, `secondary`, `danger`, `ghost`), loading state, focus ring |
| **Atom** | `CopyableId` | `web/src/components/atoms/CopyableId.tsx` | `<= 55` | Monospace truncated ID with accessible copy action & polite `"Copied"` feedback |
| **Molecule** | `AsyncBanner` | `web/src/components/molecules/AsyncBanner.tsx` | `<= 85` | Handles Partial/Warning, `FAILURE` (`role="alert"`), and Sandbox isolation banners |
| **Molecule** | `EmptyStatePanel` | `web/src/components/molecules/EmptyStatePanel.tsx` | `<= 65` | Blank state title, explanation, and single clear action CTA |
| **Molecule** | `KpiMetricCard` | `web/src/components/molecules/KpiMetricCard.tsx` | `<= 80` | Label, `MicrosAmount` KPI, delta indicator, and optional filter link |
| **Molecule** | `SkeletonTable` | `web/src/components/molecules/SkeletonTable.tsx` | `<= 75` | Loading placeholder honoring `prefers-reduced-motion` |
| **Molecule** | `PeriodLockStrip` | `web/src/components/molecules/PeriodLockStrip.tsx` | `<= 75` | Displays `OPEN`/`SOFT`/`HARD` state and mutation eligibility copy |
| **Molecule** | `ReasonCodeSelect` | `web/src/components/molecules/ReasonCodeSelect.tsx` | `<= 70` | Validated dropdown of domain reason codes with inline error link |
| **Organism** | `BatchSummaryTable` | `web/src/features/dashboard/BatchSummaryTable.tsx` | `<= 140` | Filterable, sortable settlement batches table with sticky batch ID column |
| **Organism** | `LedgerBucketBreakdown` | `web/src/features/disputes/LedgerBucketBreakdown.tsx` | `<= 125` | 6 buckets (`gross`, `fee`, `refund`, `chargeback`, `reserve`, `adjustment`) + `net` + `variance` |
| **Organism** | `TransitionForm` | `web/src/features/disputes/TransitionForm.tsx` | `<= 145` | Allowed target-state selector, delta inputs, `idempotency_key`, validation |
| **Organism** | `ApprovalDiffCard` | `web/src/features/approvals/ApprovalDiffCard.tsx` | `<= 135` | Maker/checker metadata, exact micro-unit diff, SoD lock notice, action triggers |
| **Organism** | `SoDDecisionModal` | `web/src/features/approvals/SoDDecisionModal.tsx` | `<= 145` | Accessible `role="dialog"` modal for approve/reject with reason code & note |
| **Organism** | `ReplayEventTimeline` | `web/src/features/replay/ReplayEventTimeline.tsx` | `<= 130` | Keyboard-navigable sequence list (`sequence_num`, event type, delta preview) |
| **Organism** | `ReplayStateDiffPane` | `web/src/features/replay/ReplayStateDiffPane.tsx` | `<= 130` | Before/after state fold, checksum parity badge, permutation verifier result |
| **Organism** | `RuleVersionList` | `web/src/features/rules/RuleVersionList.tsx` | `<= 120` | Immutable rule versions, cut-off schedules, tolerance & approval threshold |
| **Organism** | `ShadowTestRunner` | `web/src/features/rules/ShadowTestRunner.tsx` | `<= 145` | Draft rule vs active rule dry-run form gated by `FEATURE_FLAG_SHADOW_REPLAY` |
| **Organism** | `AuditLogTable` | `web/src/features/audit/AuditLogTable.tsx` | `<= 140` | Append-only event table with actor, correlation ID, chain verification badge |
| **Organism** | `SandboxControlPanel` | `web/src/features/audit/SandboxControlPanel.tsx` | `<= 120` | Synthetic tenant dataset toggle, reset dialog trigger, isolation checklist |
| **Template** | `AppShellLayout` | `web/src/components/templates/AppShellLayout.tsx` | `<= 140` | Landmark shell housing topbar, nav rail, banner slot, and `<main>` |
| **View** | 6 View containers | `web/src/features/<view>/<View>.tsx` | `<= 150` each | Connects headless state hook to organisms and maps all 5 UI states |

> Protected shell rule: Feature work in Phases `3.1`–`3.3` consumes `AppShellLayout` without modifying `web/src/App.tsx`, `web/src/main.tsx`, or `web/index.html`.

---

## 4. Six Core Views & Cooper's 5 UI States

### 4.1 View 1 — Reconciliation Dashboard (`/`)

- **Purpose:** Daily settlement overview showing exact balance totals, `0 micros` parity status, active variance holds, pending approvals, and accounting period lock state.
- **Primary Controls:** Period selector (`period_key`), FSM state filter chips (`All`, `INGESTED`, `MATCHED`, `VARIANCE_HOLD`, `DISPUTED`, `RESOLVED`), currency filter, search by batch ID, `Refresh` button, row click opening View 2 (`/disputes?batchId=...`).
- **KPI Strip (4 cards):** Total Gross (`MicrosAmount`), Total Net (`MicrosAmount`), Open Variance (`0 micros` parity in `--color-accent-text` or non-zero in `--color-warning-text`), Action Required Count (`VARIANCE_HOLD` + `DISPUTED` + `PENDING` approvals).
- **Columns:** Batch ID (sticky, monospace) · PSP / Source · Period (`period_key` + lock chip) · FSM State (`StateBadge`) · Root Cause (`RootCauseTag`) · Net (`MicrosAmount`, right-aligned) · Variance (`MicrosAmount`, right-aligned) · Rule Version · Actions (`Inspect`).

| UI State | Trigger | Display & Plainspoken Copy |
| :--- | :--- | :--- |
| **Blank / Empty** | `SUCCESS` with `0` batches (or filter matches `0`) | **No settlement batches yet.** Title: *"No batches match this view"*. Body: *"No batches were found for period `{{period_key}}` with the current filters."* Action: `Clear filters` (if filtered) or `Open Sandbox Mode` (if workspace empty). |
| **Loading / Progress** | `INITIALIZING` / `PROCESSING` | 4 static/subtle KPI card skeletons + 6-row `SkeletonTable`. Status: *"Loading settlement batches…"*. On refresh (`PROCESSING`), existing table stays visible at crisp opacity with top progress bar and disabled refresh trigger (`aria-busy="true"`). |
| **Partial / Warning** | `SOFT` period lock, partial page cap (`> 100` rows), or `/readyz` warning | Top `AsyncBanner` (warning): *"Period `{{period_key}}` is in SOFT lock. Changes may require additional approval."* Table remains interactive. Truncation notice: *"Showing first 100 of `{{total}}` batches. Filter by state or period to narrow results."* |
| **Error / Recovery** | `FAILURE` (`NETWORK_ERROR`, `5xx`, auth failure) | `role="alert"` panel: *"Could not load settlement batches."* + correlation ID copy button + `Retry request` button (when `retryable: true`). Keeps last successful snapshot dimmed below if available, labeled *"Showing last saved snapshot"*. |
| **Ideal / Populated** | `SUCCESS` with batches and no warnings | Live KPI strip (`0 micros` parity badge highlighted with `●`), full sortable `BatchSummaryTable` with `aria-sort`, keyboard row navigation, and direct links to Workbench and Replay Inspector. |

---

### 4.2 View 2 — Variance Hold & Dispute Workbench (`/disputes`)

- **Purpose:** Inspect a single batch's 6 micro-unit ledger buckets (`gross`, `fee`, `refund`, `chargeback`, `reserve`, `adjustment`), root-cause tag, and submit idempotent FSM state transitions (`VARIANCE_HOLD` → `DISPUTED` / `RESOLVED`, etc.) guarded by the backend transition matrix.
- **Layout:** Split pane (`>= 1024px`): Left column (`~40%`) queue list of `VARIANCE_HOLD` / `DISPUTED` batches; Right column (`~60%`) selected batch detail, `LedgerBucketBreakdown`, `TransitionForm`, and compact link to `Open in Replay Inspector`.
- **Allowed Transitions Rule:** Populate target-state buttons **only** from legal FSM transitions for the batch's current state. Disallowed states render in a compact collapsed legend (`"Blocked by state matrix"`) so operators understand why jumps like `INGESTED → RESOLVED` are refused (`409 FSM_INVALID_TRANSITION`).

| UI State | Trigger | Display & Plainspoken Copy |
| :--- | :--- | :--- |
| **Blank / Empty** | Zero `VARIANCE_HOLD` or `DISPUTED` batches, or no batch selected | Left queue: *"No open holds or disputes. All batches in this period are matched or resolved."* Action: `Back to Reconciliation`. Right pane (when queue non-empty, none selected): *"Select a batch from the list to review its buckets and submit a transition."* |
| **Loading / Progress** | `INITIALIZING` batch detail or `PROCESSING` transition | Skeleton bucket grid + disabled transition form while submitting. Processing text: *"Recording transition with idempotency key `{{short_key}}`…"* — prevents double submission. |
| **Partial / Warning** | Period `SOFT` lock, Maker-Checker threshold exceeded, or batch `HARD` locked | **Threshold warning:** *"This delta exceeds `{{threshold}}`. Sending this change will create a pending approval request for a second reviewer."* **HARD lock warning:** All delta inputs and transition controls become read-only with banner *"Period `{{period_key}}` is HARD locked. No backdated changes are allowed."* |
| **Error / Recovery** | `FSM_INVALID_TRANSITION`, `PERIOD_LOCKED`, `IDEMPOTENCY_CONFLICT`, `OVERFLOW_ERROR`, `TENANT_NOT_FOUND` (`404`), `NETWORK_ERROR` | Inline `role="alert"` banner above submit button using the Section 7 copy map from `docs/DESIGN_SYSTEM.md`. Preserves entered deltas, reason code, and `idempotency_key` on retryable errors. Field-level validation links via `aria-describedby` + `aria-invalid="true"`. |
| **Ideal / Populated** | Selected batch loaded, period `OPEN`, valid transition ready | Exact `LedgerBucketBreakdown` (all 6 buckets + `net_micros` + `variance_micros`), `RootCauseTag`, read-only `rule_version_id`, and live `TransitionForm` computing preview net/variance using `BigInt` integer math before submission. |

---

### 4.3 View 3 — Maker-Checker Approval Inbox (`/approvals`)

- **Purpose:** Review pending high-value batch transitions exceeding `approval_threshold_micros`, verify exact micro-unit deltas, and enforce Segregation of Duties (`maker_actor_id != checker_actor_id`).
- **Feature Flag Behavior:** Controlled by `FEATURE_FLAG_MAKER_CHECKER` (`internal/config/config.go`, default `true`, kill-switch `false`).
- **Controls:** Filter tabs (`Pending`, `Approved`, `Rejected`, `Expired`), compact toggle `"Hide items I created"`, `Approve transition` button, `Reject request` button (both open `SoDDecisionModal`).
- **SoD Enforcement Rule:** When `current_actor_id === maker_actor_id`, `Approve transition` MUST be visibly disabled with `aria-describedby` pointing to *"You created this request. A different checker must approve or reject it."* (Backend still enforces `SOD_VIOLATION` independently — UI is explanatory, never the sole guard.)

| UI State | Trigger | Display & Plainspoken Copy |
| :--- | :--- | :--- |
| **Blank / Empty** | Zero pending items in active filter | *"No approval requests waiting."* Body: *"Transitions above `{{approval_threshold}}` appear here for a second review."* Action: `View approved history` or `Open Disputes`. |
| **Loading / Progress** | `INITIALIZING` queue or `PROCESSING` decision | Skeleton approval cards (`3` cards). While submitting approval/rejection, modal action buttons lock and read *"Saving decision…"* with `aria-busy="true"`. |
| **Partial / Warning** | `FEATURE_FLAG_MAKER_CHECKER` is `false`, or queue contains self-created (`SOD_BLOCKED`) items | **Flag off banner:** *"Two-person approval is currently turned off (`FEATURE_FLAG_MAKER_CHECKER=false`). Transitions are not queued here; past records remain readable."* **SoD notice:** Amber/danger dashed `SOD_BLOCKED` badge on self-created cards with exact reason. |
| **Error / Recovery** | `SOD_VIOLATION`, `PERIOD_LOCKED`, stale version conflict (`409`), `NETWORK_ERROR` | Inline `role="alert"` inside modal or card top. On stale conflict: *"Another reviewer already acted on this request. Refresh queue to see the latest decision."* Primary button: `Refresh queue`. |
| **Ideal / Populated** | Pending items loaded, checker != maker, period `OPEN` | Stacked `ApprovalDiffCard` list showing batch ID, proposed transition (`from → to`), maker ID, timestamp, rule version, exact signed `BigInt` deltas (`Exact micros` defaults **on**), and `Approve transition` / `Reject request` actions. |

---

### 4.4 View 4 — Step-Through Replay Inspector (`/replay`)

- **Purpose:** Deterministically fold immutable `ledger_events` for any batch using its recorded `rule_version_id`, verify `0 micros` variance across event permutations, and inspect the integrity checksum at every `sequence_num`.
- **Controls:** Batch ID selector, `First` (`|◀`), `Previous` (`◀`), `Next` (`▶`), `Last` (`▶|`) step controls, sequence range slider (`<input type="range">` with ARIA value text `"Step 3 of 12, sequence 3"`), `Run permutation check` button, `Exact micros` default **on**.
- **Layout:** Left column `ReplayEventTimeline`; Right column `ReplayStateDiffPane` showing *State Before*, *Applied Event Delta*, *State After*, and *Checksum & Parity Verification*.

| UI State | Trigger | Display & Plainspoken Copy |
| :--- | :--- | :--- |
| **Blank / Empty** | No batch selected or batch has `0` replayable events | *"Choose a batch to replay its ledger events."* Action: batch ID picker + `Pick recent batch`. Zero-event batch: *"This batch has no ledger events recorded yet."* |
| **Loading / Progress** | `INITIALIZING` event log or `PROCESSING` permutation check | Static event-list skeletons + progress bar during fold/permutation check: *"Verifying event order independence (`{{done}}` of `{{total}}` checks)…"*. |
| **Partial / Warning** | Event log truncated beyond view cap, or rule version differs from current active rule | **Historical rule notice:** *"Replaying with rule version `{{rule_version_id}}`. Current workspace uses `{{active_rule_version_id}}`."* **Large log notice:** *"Loaded events 1–500. Use sequence jump to inspect later entries."* |
| **Error / Recovery** | Checksum mismatch, missing sequence gap, `404` batch, `NETWORK_ERROR` | **Mismatch alert (`role="alert"`, `--color-danger-text`):** *"Checksum mismatch at sequence `{{seq}}`. Expected `{{expected}}`, got `{{actual}}`. Variance is `{{diff}} micros`. Export correlation ID and escalate before closing this period."* Includes `Copy diagnostic summary`. |
| **Ideal / Populated** | Full event log folded, checksum verified, `0 micros` permutation delta | Highlighted active sequence row, side-by-side before/after bucket table with exact signed deltas, verified chain badge (`✓ Checksum matches`), and `0 micros variance across permutations` indicator (`--color-resolved-text`). |

---

### 4.5 View 5 — Rule Config & Shadow-Test Studio (`/rules`)

- **Purpose:** Inspect immutable `rule_configs` (micro-unit variance tolerances, PSP cut-off windows such as `23:59 UTC`, `17:00 EST`, and local bank clearing schedules, plus `approval_threshold_micros`) and dry-run proposed draft rules against historical batches via Shadow Replay.
- **Feature Flag Behavior:** Shadow test execution is gated by `FEATURE_FLAG_SHADOW_REPLAY` (`internal/config/config.go`, default `false`). Read-only rule version inspection ALWAYS works even when the flag is `false`.
- **Safety Rule:** Shadow runs are strictly read-only simulations — never mutate `batches`, `ledger_events`, or `audit_log`. Clearly display a `"Simulation only — no ledger writes"` label next to `Run shadow test`.

| UI State | Trigger | Display & Plainspoken Copy |
| :--- | :--- | :--- |
| **Blank / Empty** | No rule versions saved yet, or no shadow run executed | Rule list empty: *"No rule versions configured yet."* Shadow result pane: *"Edit a draft tolerance or cut-off window and select Run shadow test to compare outcomes."* |
| **Loading / Progress** | `INITIALIZING` rule versions or `PROCESSING` shadow replay | Rule cards skeleton; during shadow run, inline spinner + cancelable status *"Comparing draft rule against `{{batch_count}}` historical batches…"*. |
| **Partial / Warning** | `FEATURE_FLAG_SHADOW_REPLAY=false` or draft has unsaved changes | **Flag-off warning (`AsyncBanner`):** *"Shadow Replay is turned off (`FEATURE_FLAG_SHADOW_REPLAY=false`). You can inspect saved rule versions, but draft simulations are disabled."* `Run shadow test` button is disabled with accessible explanation. |
| **Error / Recovery** | Invalid tolerance/threshold (`OVERFLOW_ERROR` / negative value), `SHADOW_FLAG_DISABLED`, `NETWORK_ERROR` | Inline field errors next to tolerance, cut-off timezone, or threshold inputs (`"Tolerance must be 0 or greater in whole micros."`). Failed simulation shows `role="alert"` banner with correlation ID and `Retry shadow test`. |
| **Ideal / Populated** | Rule versions loaded, shadow test complete (`flag=true`) | Immutable `RuleVersionList` showing version ID, effective window, tolerance micros, cut-off schedule, approval threshold; side-by-side comparison table showing *Batches changed*, *State flips*, *Net variance diff (`MicrosAmount`)*, and `0` production writes confirmation. |

---

### 4.6 View 6 — Audit Trail & Sandbox Mode (`/audit`)

- **Purpose:** Search and inspect the append-only `audit_log` with chain integrity verification, period lock summary, and control the synthetic tenant dataset toggle (**Sandbox Mode**).
- **Columns:** Sequence / Timestamp (UTC, `tabular-nums`) · Actor (`actor_id` + role) · Action / Transition · Target Batch ID · Period Lock · Reason Code · Chain Verification (`✓ Verified` / `◆ Mismatch`) · Correlation ID (`CopyableId`).
- **Immutability Cue:** Header chip reads `"Append-only audit log"` (tooltip: `"Entries cannot be edited or deleted by the application."`). Zero edit/delete row buttons anywhere in the table.

| UI State | Trigger | Display & Plainspoken Copy |
| :--- | :--- | :--- |
| **Blank / Empty** | No audit entries match filters (or fresh tenant) | *"No audit entries match these filters."* Action: `Clear filters`. Fresh tenant: *"Ledger actions and approval decisions will appear here automatically."* |
| **Loading / Progress** | `INITIALIZING` audit feed or `PROCESSING` filter/chain verification | `SkeletonTable` (8 rows) with polite status *"Loading append-only audit trail…"*. Sandbox toggle shows *"Switching to synthetic workspace…"* while active. |
| **Partial / Warning** | Sandbox Mode is active, or audit export/filter capped at page size | **Sandbox banner (persistent across all 6 views when active):** *"Sandbox Mode active — synthetic dataset loaded. Changes stay inside the isolated sandbox tenant and never affect live records."* Includes `Reset sandbox data` and `Exit sandbox`. |
| **Error / Recovery** | Chain integrity failure, `NETWORK_ERROR`, or sandbox reset failure | **Chain failure (`role="alert"`):** *"Audit record mismatch detected at entry `{{entry_id}}`. Do not close the current period until investigated."* Includes `Copy correlation ID`. Network failure retains prior loaded page + `Retry request`. |
| **Ideal / Populated** | Verified append-only rows loaded | Clean filterable table (date range, actor, action, batch ID, reason code, period key), verified chain badge (`--color-resolved-text` `✓`), `CopyableId` correlation column, and clear `SandboxControlPanel` card. |

---

## 5. Maker-Checker SoD Reason-Code Modal Specification

Triggered from View 3 (`Approve transition` / `Reject request`) and reusable for high-risk `HARD` / `SOFT` lock override requests where applicable.

- **Semantics & Focus:** `role="dialog"`, `aria-modal="true"`, `aria-labelledby="sod-modal-title"`, `aria-describedby="sod-modal-desc"`. Moves initial focus to the first interactive input (`Reason code` select), traps `Tab` within dialog, closes on `Escape` (unless `PROCESSING`), restores focus to the triggering button on close.
- **Required Content:**
  1. **Title:** `"Approve transition"` or `"Reject request"` (never `"Confirm Action"`).
  2. **Scope Summary:** Batch ID, proposed FSM transition (`{{from_state}}` → `{{to_state}}`), accounting period (`period_key` + lock chip), rule version ID, and `idempotency_key` (`CopyableId`).
  3. **Exact Micro-Unit Diff Well (`--bg-elevated`, `tabular-nums`, `Exact micros` forced ON):** Every non-zero bucket delta with explicit `+` / `−`, raw integer micros, and resulting net/variance.
  4. **Identity & SoD Check Strip:** Shows `Maker: {{maker_actor_id}}` and `Checker: {{current_actor_id}}`. If identical, hides confirmation button and displays `SOD_VIOLATION` alert box with single `Close` button.
  5. **Reason Code (`<select required>`):**
     - Approval codes: `EVIDENCE_VERIFIED`, `PSP_STATEMENT_MATCHED`, `CONTRACT_FEE_CONFIRMED`, `CHARGEBACK_VALIDATED`, `CUTOFF_TIMING_CONFIRMED`.
     - Rejection codes: `INSUFFICIENT_EVIDENCE`, `AMOUNT_MISMATCH`, `WRONG_REASON_CODE`, `DUPLICATE_REQUEST`, `PERIOD_POLICY_BLOCK`.
  6. **Operator Note (`<textarea>`):** Optional for approvals (`<= 280` chars); **required** for rejections (`min 12` chars explaining what to fix). Helper text: *"Do not include card numbers, bank credentials, or personal customer data."*
  7. **Footer Actions:** `Cancel` (secondary, ghost/border) and `Approve transition` (`--color-primary-fill` `#1D4ED8` with `#FFFFFF` label) or `Reject request` (`--color-danger-fill` `#BE123C` with `#FFFFFF` label).

---

## 6. Sandbox Mode Specification

- **Purpose:** Lets evaluators and operators explore all 6 views, variance holds, disputes, Maker-Checker SoD blocks, deterministic replay, and shadow tests safely using a pre-loaded synthetic tenant dataset.
- **Strict Isolation Rules:**
  - Switches request scope to the dedicated synthetic tenant (never mutates or reads live tenant data).
  - Prod-exclusion guard banner states clearly when Sandbox Mode is unavailable in production builds (`"Sandbox Mode is disabled in this environment."`).
- **Persistent Visual Cue:** When active, every view renders a slim top banner under `<header>` styled with `--color-warning` accent border, warning tint, `▲` icon, exact text: *"Sandbox Mode — Synthetic dataset only. Changes never affect live tenants."* plus `Reset sandbox data` and `Exit sandbox` buttons.
- **Reset Confirmation:** Clicking `Reset sandbox data` opens a lightweight confirmation dialog: *"Reset synthetic batches, approvals, and audit records to their starting state? Live tenants are not affected."* Actions: `Cancel` and `Reset sandbox data`.
- **Exit Behavior:** Returning to live mode clears any in-memory draft forms and re-initializes the active view (`IDLE → INITIALIZING`).

---

## 7. Accessibility & Interaction Acceptance Matrix

| Requirement | Concrete UI Spec |
| :--- | :--- |
| **WCAG AA Contrast** | All body/badge text `>= 4.5:1`, large text & focus rings `>= 3:1` (verified exact ratios recorded in `docs/DESIGN_SYSTEM.md` §2). |
| **Non-Color Indicators** | Every FSM state (`○`, `●`, `▲`, `◆`, `✓`), Period Lock (`○`, `▲`, `■`), Root-Cause Tag, and Approval State pairs hue with unique glyph + plain label. |
| **Keyboard Operability** | All 6 views, dense tables, Replay scrubber, Sandbox controls, and SoD modals operate with keyboard only; zero keyboard traps. |
| **Screen-Reader Semantics** | Proper `<header>`, `<nav>`, `<main>`, `<footer>`, `<table>` (`<caption>` + `scope="col"`), `aria-current="page"`, `role="status"` (polite) vs `role="alert"` (assertive errors), `aria-busy`, `aria-invalid`, `aria-describedby`. |
| **Micro-Unit Announcements** | `MicrosAmount` exposes readable sign, currency, and formatted value so screen readers avoid reading `"125000000"` ambiguously. |
| **Reduced Motion** | `@media (prefers-reduced-motion: reduce)` sets durations to `0ms` and disables skeleton shimmer/pulse while keeping status text visible. |
| **Zero Untrusted Input / PII** | Operator notes disallow raw HTML rendering (React escaped text only); copy reminds operators not to paste secrets/PII; error messages never echo stack traces or SQL strings. |
