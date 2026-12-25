# SettleState Core — Design System

> Status: Drafted (UX Systems Designer — Phase `0.2` artifacts)
> Governing Rules: `.antigravity/rules/02-ux-systems-designer.md`, `.antigravity/rules/11-copywriter.md`, `.antigravity/rules/12-accessibility-interaction-specialist.md`, `.antigravity/rules/antigravityrules.md`
> Target Stack: React 18 / TypeScript / Vite embedded SPA (`web/`, served inside Go static binary via `go:embed`)
> Unused Placeholders: `<marketing-motion-spec>`: `N/A` | `<i18n-rtl-mirror-spec>`: `N/A` | `<remote-font-cdn>`: `N/A` (forbidden by local-first rule)

## 1. Design Principles & Zero-Magic-Value Rule

1. **Precision Over Decoration:** Every surface exists to surface settlement balances, state transitions, lock boundaries, and audit evidence without visual noise.
2. **Token-Only Styling:** Component files (`web/src/**`) must consume CSS custom properties or mapped theme tokens declared in this document. Raw hex colors (e.g., `#3B82F6`), arbitrary pixel widths (e.g., `w-[317px]`, `19px`), or unscaled transition durations are forbidden inside component markup.
3. **Color Never Acts Alone:** Every semantic state (FSM state, period lock, root-cause tag, parity result, approval status) pairs color with a plainspoken label, distinct icon/glyph shape, and subtle border or badge container.
4. **Local-First Assets Only:** No remote font CDNs, external icon CDNs, or third-party analytics pixels. All fonts use system stacks; brand imagery uses the local embedded asset `/logo.png`.
5. **High-Density Ops Readability:** Dark Mode (`#0B0C10`) is the default operations surface; Light Mode (`#F8FAFC`) is fully supported via `data-theme="light"` or `prefers-color-scheme: light` with parity-checked WCAG AA contrast.

---

## 2. Color & Elevation Token Hierarchy

### 2.1 Dark Mode Surface & Border Tokens (Default)

| Token | Hex | Role | Elevation / Layer |
| :--- | :--- | :--- | :--- |
| `--bg-base` | `#0B0C10` | Application canvas, outer shell background | Base `L0` |
| `--bg-surface` | `#14171F` | Sidebar, topbar, data panels, table headers, cards | Surface `L1` |
| `--bg-elevated` | `#1C212B` | Modals, drawers, popovers, selected rows, tooltips | Elevated `L2` |
| `--border-subtle` | `#232936` | Table row hairlines, section dividers, nested separators | Structural only |
| `--border-strong` | `#334155` | Panel frames, card outlines, modal boundaries, sticky headers | Structural emphasis |
| `--border-control` | `#64748B` | Unfocused input, select, checkbox, and button outlines | Interactive (`3.76:1` on `L1`, `3.39:1` on `L2`) |
| `--text-primary` | `#F1F5F9` | Primary headings, active values, micro-unit totals | `17.84:1` (`L0`), `16.35:1` (`L1`), `14.73:1` (`L2`) |
| `--text-secondary` | `#CBD5E1` | Body copy, table labels, descriptions | `13.17:1` (`L0`), `12.07:1` (`L1`), `10.87:1` (`L2`) |
| `--text-muted` | `#94A3B8` | Metadata, sequence numbers, helper text, inactive icons | `7.62:1` (`L0`), `6.99:1` (`L1`), `6.29:1` (`L2`) |
| `--surface-logo-plate` | `#FFFFFF` | Contrast-safe plate behind `/logo.png` obsidian chevron in Dark Mode | Logo isolation |

### 2.2 Light Mode Surface & Border Tokens

| Token | Hex | Role | Elevation / Layer |
| :--- | :--- | :--- | :--- |
| `--bg-base` | `#F8FAFC` | Application canvas, outer shell background | Base `L0` |
| `--bg-surface` | `#FFFFFF` | Sidebar, topbar, data panels, cards, dialogs | Surface `L1` |
| `--bg-elevated` | `#F1F5F9` | Nested summary strips, hovered rows, code wells, table headers | Elevated `L2` |
| `--bg-muted` | `#E2E8F0` | Disabled fills, subtle chips, inactive track backgrounds | Muted |
| `--border-subtle` | `#E2E8F0` | Table row hairlines, section dividers | Structural only |
| `--border-strong` | `#CBD5E1` | Panel frames, card outlines, sticky headers | Structural emphasis |
| `--border-control` | `#64748B` | Unfocused input, select, checkbox, and button outlines | Interactive (`4.76:1` on `L1`, `4.34:1` on `L2`) |
| `--text-primary` | `#0F172A` | Primary headings, active values, micro-unit totals | `17.06:1` (`L0`), `17.85:1` (`L1`), `16.30:1` (`L2`) |
| `--text-secondary` | `#334155` | Body copy, table labels, descriptions | `9.90:1` (`L0`), `10.35:1` (`L1`), `9.45:1` (`L2`) |
| `--text-muted` | `#475569` | Metadata, sequence numbers, helper text, inactive icons | `7.24:1` (`L0`), `7.58:1` (`L1`), `6.92:1` (`L2`) |
| `--surface-logo-plate` | `#FFFFFF` | Clean plate matching `/logo.png` diagonal gap | Logo isolation |

### 2.3 Brand & Core Semantic Tokens

| Token | Dark Mode | Light Mode | Meaning & Usage |
| :--- | :--- | :--- | :--- |
| `--color-primary` | `#3B82F6` | `#1D4ED8` | Primary brand accent, active nav indicator, focus ring base |
| `--color-primary-hover` | `#60A5FA` | `#1D4ED8` | Hover state for primary link/icon controls (Dark) / solid button anchor (Light) |
| `--color-primary-fill` | `#1D4ED8` | `#1D4ED8` | Filled primary CTA background with `#FFFFFF` label (`6.70:1`) |
| `--color-primary-on-fill` | `#FFFFFF` | `#FFFFFF` | Label color on `--color-primary-fill` (`6.70:1`) |
| `--color-primary-text` | `#60A5FA` | `#1D4ED8` | Small interactive text/links on `L0`–`L2` (`>= 6.12:1`) |
| `--color-accent` | `#10B981` | `#10B981` | Accent brand green, `0 micros` parity indicator, exact match dot/border |
| `--color-accent-text` | `#10B981` | `#047857` | Text for `MATCHED` / `0 micros` parity (`>= 5.01:1` Light, `>= 6.36:1` Dark) |
| `--color-resolved` | `#34D399` | `#34D399` | Resolved state indicator, verified audit chain icon/accent |
| `--color-resolved-text` | `#34D399` | `#065F46` | Text for `RESOLVED` / verified chain (`>= 7.01:1` Light, `>= 8.39:1` Dark) |
| `--color-warning` | `#F59E0B` | `#F59E0B` | `VARIANCE_HOLD`, pending approval, `SOFT` period lock, Sandbox banner accent |
| `--color-warning-text` | `#F59E0B` | `#92400E` | Text for hold/pending/soft lock (`>= 6.47:1` Light, `>= 7.51:1` Dark) |
| `--color-danger` | `#F43F5E` | `#F43F5E` | Illegal FSM transition, `HARD` period lock, `DISPUTED`, SoD block |
| `--color-danger-fill` | `#BE123C` | `#BE123C` | Destructive/reject CTA background with `#FFFFFF` label (`6.29:1`) |
| `--color-danger-text` | `#FB7185` | `#BE123C` | Small error/dispute text on `L0`–`L2` (`>= 5.74:1` Light, `>= 5.99:1` Dark) |
| `--color-info` | `#38BDF8` | `#0369A1` | Replay checkpoint, non-blocking informational callout |
| `--color-on-semantic-bright` | `#0B0C10` | `#0B0C10` | Dark ink used whenever placing text directly on `#3B82F6` (`5.31:1`), `#10B981` (`7.71:1`), `#34D399` (`10.17:1`), `#F59E0B` (`9.10:1`), or `#F43F5E` (`5.32:1`) fills |

> **Contrast Rule:** Never place `#FFFFFF` text directly on `#3B82F6` (`3.68:1`), `#10B981` (`2.54:1`), `#F59E0B` (`2.15:1`), or `#F43F5E` (`3.67:1`). Use `--color-primary-fill` (`#1D4ED8`), `--color-danger-fill` (`#BE123C`), or `#047857` (`5.48:1` with white) for filled buttons with white text, or use `#0B0C10` text on bright semantic fills.

### 2.4 FSM State Semantic Tokens (All 5 States)

Each state uses a unique hue, tint background, border, and non-color glyph shape so operators scanning dense ledgers never rely on hue alone.

| FSM State | Glyph / Shape | Dark Text / Tint | Dark Ratio | Light Text / Tint | Light Ratio | Border Token |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `INGESTED` | `○` Hollow circle | `#818CF8` / `#1E1B4B` | `5.36:1` | `#4338CA` / `#EEF2FF` | `7.07:1` | `--state-ingested-border` (`#818CF8` / `#4338CA`) |
| `MATCHED` | `●` Solid circle (`0 micros`) | `#10B981` / `#052E23` | `5.82:1` | `#047857` / `#ECFDF5` | `5.21:1` | `--color-accent` (`#10B981` / `#047857`) |
| `VARIANCE_HOLD` | `▲` Warning triangle | `#F59E0B` / `#451A03` | `6.97:1` | `#92400E` / `#FEF3C7` | `6.37:1` | `--color-warning` (`#F59E0B` / `#92400E`) |
| `DISPUTED` | `◆` Solid diamond | `#FB7185` / `#4C0519` | `5.81:1` | `#BE123C` / `#FFE4E6` | `5.24:1` | `--color-danger` (`#F43F5E` / `#BE123C`) |
| `RESOLVED` | `✓` Check badge | `#34D399` / `#064E3B` | `5.06:1` | `#065F46` / `#D1FAE5` | `6.78:1` | `--color-resolved` (`#34D399` / `#065F46`) |

### 2.5 Period Lock, Approval & Root-Cause Tag Tokens

**Accounting Period Locks**

| Lock State | Glyph | Dark Text / Tint | Light Text / Tint | Behavior Cue |
| :--- | :--- | :--- | :--- | :--- |
| `OPEN` | `○` Open ring | `#10B981` / `#052E23` | `#047857` / `#ECFDF5` | Mutations allowed per role & FSM matrix |
| `SOFT` | `▲` Shield outline | `#F59E0B` / `#451A03` | `#92400E` / `#FEF3C7` | Warning banner; approval/override policy enforced |
| `HARD` | `■` Closed lock | `#FB7185` / `#4C0519` | `#BE123C` / `#FFE4E6` | Read-only; mutations rejected (`409 PERIOD_LOCKED`) |

**Maker-Checker Approval States**

| Approval Status | Glyph | Token Mapping |
| :--- | :--- | :--- |
| `PENDING` | `◷` Clock | `--color-warning-text` on warning tint |
| `APPROVED` | `✓` Check | `--color-resolved-text` on resolved tint |
| `REJECTED` | `✕` Cross | `--color-danger-text` on danger tint |
| `SOD_BLOCKED` | `⊘` Slash circle | `--color-danger-text` on danger tint, dashed border |
| `EXPIRED` | `—` Dash | `--text-secondary` on muted tint (`#232936` Dark / `#E2E8F0` Light) |

**Root-Cause Attribution Tags** (distinct semantic pair + short icon/code prefix; verified `>= 4.52:1` Light and `>= 5.36:1` Dark)

| Root-Cause Tag | Short Label | Prefix Glyph | Dark Text / Tint | Light Text / Tint | Contrast (D / L) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `TIMING_CUTOFF` | Timing cutoff | `◷` | `#FB923C` / `#3B1A08` | `#C2410C` / `#FFEDD5` | `6.94:1` / `4.52:1` |
| `FEE_DISCREPANCY` | Fee mismatch | `%` | `#F59E0B` / `#451A03` | `#92400E` / `#FEF3C7` | `6.97:1` / `6.37:1` |
| `FX_SPREAD` | FX spread | `⇄` | `#2DD4BF` / `#0B2E2B` | `#0F766E` / `#CCFBF1` | `7.83:1` / `4.86:1` |
| `UNMATCHED_REFUND` | Unmatched refund | `↩` | `#38BDF8` / `#0C2538` | `#0369A1` / `#E0F2FE` | `7.33:1` / `5.17:1` |
| `CHARGEBACK_DEBIT` | Chargeback debit | `◆` | `#FB7185` / `#4C0519` | `#BE123C` / `#FFE4E6` | `5.81:1` / `5.24:1` |
| `RESERVE_HOLD` | Reserve hold | `▣` | `#A78BFA` / `#241942` | `#6D28D9` / `#EDE9FE` | `5.97:1` / `5.98:1` |
| `DUPLICATE_SETTLEMENT` | Duplicate payout | `⧉` | `#60A5FA` / `#172554` | `#1D4ED8` / `#DBEAFE` | `5.78:1` / `5.49:1` |
| `MISSING_PAYOUT` | Missing payout | `∅` | `#FB7185` / `#4C0519` | `#BE123C` / `#FFE4E6` | `5.81:1` / `5.24:1` (dashed border) |
| `MANUAL_ADJUSTMENT` | Manual adjustment | `✎` | `#818CF8` / `#1E1B4B` | `#4338CA` / `#EEF2FF` | `5.36:1` / `7.07:1` |
| `UNCLASSIFIED` | Unclassified | `?` | `#CBD5E1` / `#232936` | `#334155` / `#E2E8F0` | `9.81:1` / `8.40:1` |

### 2.6 Elevation & Shadow System

Financial ops tables rely on surface lightness stepping (`L0` → `L1` → `L2`) and hairline borders rather than heavy drop shadows.

| Elevation | Surface Token | Border Token | Dark Shadow | Light Shadow | Usage |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `elevation-0` | `--bg-base` | none | `none` | `none` | Page canvas |
| `elevation-1` | `--bg-surface` | `1px solid --border-subtle` | `none` | `0 1px 2px rgba(15, 23, 42, 0.04)` | Cards, tables, sidebar, topbar |
| `elevation-2` | `--bg-elevated` | `1px solid --border-strong` | `0 8px 24px rgba(0, 0, 0, 0.45)` | `0 8px 24px rgba(15, 23, 42, 0.10)` | Modals, slide-over drawers, tooltips, menus |

---

## 3. Spacing, Layout Grid & Radius Scale (Base-4/8)

| Token | Value | Usage |
| :--- | :--- | :--- |
| `--space-1` | `4px` | Icon-to-label gap, badge vertical padding, tight micro-offsets |
| `--space-2` | `8px` | Inline control gaps, compact table cell vertical padding, badge horizontal padding |
| `--space-3` | `12px` | Standard table cell horizontal padding, compact card gutters |
| `--space-4` | `16px` | Panel padding, form row spacing, toolbar gaps |
| `--space-6` | `24px` | Card-to-card section gaps, modal interior padding |
| `--space-8` | `32px` | View header bottom margin, major vertical layout breaks |
| `--space-12` | `48px` | Top header height, empty-state vertical cushion |
| `--space-16` | `64px` | Collapsed icon rail width |
| `--sidebar-width` | `240px` | Expanded desktop navigation rail |
| `--content-max-width` | `1440px` | Maximum fluid width for readable KPI grids and tables |

**Radii Scale**

| Token | Value | Usage |
| :--- | :--- | :--- |
| `--radius-sm` | `4px` | Inline code tags, micro-unit diff highlights, table focus outlines |
| `--radius-md` | `6px` | Buttons, inputs, selects, state badges |
| `--radius-lg` | `8px` | Cards, panels, alert banners, logo plate |
| `--radius-xl` | `12px` | Modals, approval dialogs, slide-over sheets |
| `--radius-full` | `9999px` | Status dots, avatar initials |

**Breakpoints**

| Token | Width | Layout Behavior |
| :--- | :--- | :--- |
| `--bp-compact` | `< 768px` | Single-column stack; sidebar collapses into accessible modal drawer; tables scroll horizontally with sticky primary batch ID column |
| `--bp-tablet` | `768px – 1023px` | Collapsed `64px` icon rail with tooltips; 2-column KPI grid |
| `--bp-desktop` | `>= 1024px` | Expanded `240px` sidebar; 4-column KPI grid; split-pane Workbench and Replay Inspector |

---

## 4. Typography & Exact Micro-Unit Formatting Rules

### 4.1 System Font Stacks (Zero Remote CDNs)

- `--font-sans`: `ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif`
- `--font-mono`: `ui-monospace, "SFMono-Regular", Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace`

| Role Token | Size / Line-Height | Weight | Family | Tracking |
| :--- | :--- | :--- | :--- | :--- |
| `--type-page-title` | `20px / 28px` | `600` | `--font-sans` | `-0.01em` |
| `--type-section-title` | `16px / 24px` | `600` | `--font-sans` | `-0.005em` |
| `--type-kpi-value` | `24px / 32px` | `600` | `--font-mono` (`tabular-nums`) | `-0.02em` |
| `--type-body` | `14px / 20px` | `400` | `--font-sans` | `0` |
| `--type-table-cell` | `13px / 20px` | `400` | `--font-sans` | `0` |
| `--type-numeric` | `13px / 20px` | `500` | `--font-mono` (`tabular-nums`) | `0` |
| `--type-micro-detail` | `11px / 16px` | `500` | `--font-mono` (`tabular-nums`) | `0.01em` |
| `--type-label` | `12px / 16px` | `600` | `--font-sans` | `0.02em` |
| `--type-caption` | `12px / 16px` | `400` | `--font-sans` | `0` |

### 4.2 Tabular Micro-Unit (`int64` / `BIGINT`) Display Invariants

The wire contract transmits money as canonical integer strings representing `1,000,000` micros per `1.00` major currency unit (e.g., `"125000000"` = `USD 125.00`).

1. **Zero Floating-Point Parsing:** UI formatters MUST parse micro strings with `BigInt` and integer string slicing. `Number(micros) / 1e6`, `parseFloat`, and floating-point summation are strictly forbidden in `web/src/`.
2. **Tabular Alignment:** Every currency value, variance delta, sequence number, checksum, and timestamp uses `font-variant-numeric: tabular-nums lining-nums` and right alignment (`text-align: right`) inside table columns.
3. **Currency Prefix (Never Hardcode `$`):** Format values with explicit ISO-4217 code (e.g., `USD 125.00`, `EUR −15.00`) so multi-currency batches never confuse units.
4. **Sign Convention:**
   - Negative amounts use Unicode minus `−` (`U+2212`), never hyphen-minus `-`, in rendered UI copy (inputs accept standard `-`).
   - Deltas in Workbench, Approval Inbox, and Replay Inspector always display an explicit sign (`+` or `−`) except exact zero (`0` / `0 micros`).
5. **Standard vs. Exact Micros Precision:**
   - Default table cell shows major currency + 2 decimals (e.g., `USD 125.00`) when trailing 4 micro digits are `0000`.
   - If trailing 4 micro digits are non-zero (sub-cent precision), display all 6 decimals (e.g., `USD 125.004250`) so precision is never silently truncated.
   - An "Exact micros" toggle (default `off` in Dashboard, default `on` in Replay Inspector and Approval Diff modal) renders raw integer micros alongside formatted decimals (e.g., `125,004,250 micros`).
6. **Zero-Variance Parity Treatment:** Variance equal to `"0"` displays `0 micros` in `--color-accent-text` with the `●` glyph — never blank or `—`.
7. **Screen-Reader Output:** Provide clear text or `aria-label` values (e.g., `"Minus 15.00 US dollars, or minus 15 million micros"`) on critical diff cells so assistive tech reads sign and currency accurately.

---

## 5. Brand Asset Specification (`/logo.png`)

- **Source File:** `web/public/logo.png` (embedded into `web/dist/logo.png` via Vite and `go:embed`).
- **Measured Metadata:** `1552 × 1386 px` PNG, `4-bit` colormap, `179,522 bytes`, `~1.12:1` aspect ratio.
- **Visual Composition:** Two interlocking hexagonal chevron halves — obsidian left half and emerald right half (`#10B981` family) separated by a crisp diagonal white cut.
- **Shell Header Placement:**
  - Slot: `28px × 28px` (expanded sidebar) or `24px × 24px` (mobile header / collapsed rail), wrapped in a `32px × 32px` container with `background: var(--surface-logo-plate)`, `border-radius: var(--radius-md)`, `padding: 2px`, and `object-contain` to preserve the `1.12:1` aspect ratio.
  - Because the left chevron is dark obsidian, `--surface-logo-plate` (`#FFFFFF`) is mandatory in Dark Mode so the mark remains fully legible on `#14171F` and `#0B0C10`.
  - Accessible attributes: `alt="SettleState Core"` when standalone, or `alt=""` with `aria-hidden="true"` when directly adjacent to visible `<span>SettleState Core</span>` wordmark inside the home `<a href="/">` link.
- **Favicon Placement (`web/index.html` — owned by Phase `3.0`):**
  - `<link rel="icon" type="image/png" href="/logo.png" />`
  - `<link rel="apple-touch-icon" href="/logo.png" />`
- **Restrictions:** Never stretch non-proportionally, apply CSS color filters, hotlink from external URLs, or duplicate the raw PNG into `web/src/assets/`.

---

## 6. Focus, Motion & Reduced-Motion Invariants

### 6.1 Focus Ring Token

- `--focus-ring-color`: `#3B82F6` (Dark: `5.31:1` on `L0`, `4.87:1` on `L1`, `4.39:1` on `L2`) / `#1D4ED8` (Light: `6.41:1` on `L0`, `6.70:1` on `L1`, `6.12:1` on `L2`).
- `--focus-ring`: `2px solid var(--focus-ring-color)` with `outline-offset: 2px`.
- Always apply via `:focus-visible`. Never suppress `outline` (`outline: none` / `outline-none`) without applying `--focus-ring` as a stronger replacement.

### 6.2 Motion Tokens & `prefers-reduced-motion`

| Token | Default | Reduced Motion (`prefers-reduced-motion: reduce`) | Usage |
| :--- | :--- | :--- | :--- |
| `--motion-duration-fast` | `120ms` | `0ms` | Hover tint, focus ring appearance, button active feedback |
| `--motion-duration-base` | `180ms` | `0ms` | Drawer/modal entrance, tab underline transition |
| `--motion-easing` | `cubic-bezier(0.2, 0, 0, 1)` | `linear` | Subtle GPU-composited `transform`/`opacity` only |

- **Loading Skeletons:** Under default motion, subtle opacity pulse (`0.6 ↔ 1.0`, `1200ms`). Under `prefers-reduced-motion: reduce`, disable pulsing/shimmer and render static `--bg-elevated` blocks with a text status (`"Loading batches…"` in `aria-live="polite"`).
- **No Layout Thrash:** Never animate `width`, `height`, `top`, `left`, or table row reflows on live updates.

---

## 7. Voice & Plainspoken Microcopy Standards

1. **Direct Everyday Language:** State what happened, what is affected, and what the operator can do next.
2. **Banned Buzzwords & Clichés:** Strictly forbidden in UI copy, tooltips, empty states, and errors: `"next-gen"`, `"seamlessly"`, `"revolutionary"`, `"delve"`, `"synergy"`, `"game-changer"`, `"holistic"`, `"leveraging"`, `"unlock"`, `"supercharge"`, `"effortlessly"`, `"blazingly fast"`, `"magic"`, `"Oops!"`, `"Something went wrong"`, `"Click here"`, `"OK"`, `"Submit"`.
3. **Action-Specific Verbs:** Buttons name the exact result:
   - Use `"Move to Disputed"`, `"Approve transition"`, `"Reject request"`, `"Run shadow test"`, `"Copy correlation ID"`, `"Reset sandbox data"`, `"Retry request"`.
   - Avoid generic `"Submit"`, `"Confirm"`, `"Proceed"`, or `"Yes"`.
4. **Three-Part Error Copy Formula:**
   - **What happened** (plain terms, no stack traces or SQL text)
   - **Scope / rule** (batch ID, period key, state pair, or error code)
   - **Next step** (concrete action or link)
5. **Canonical Error Code Microcopy Map:**

| Error Code | Plainspoken Title | Actionable Message & Next Step |
| :--- | :--- | :--- |
| `FSM_INVALID_TRANSITION` | Transition not allowed | Cannot move from `{{from_state}}` to `{{to_state}}`. Choose an allowed next state from the action menu. |
| `PERIOD_LOCKED` | Accounting period is locked | Period `{{period_key}}` is `HARD` locked. No backdated changes are allowed. Switch to an `OPEN` period or open a new adjustment batch. |
| `SOD_VIOLATION` | Same-person approval blocked | You created this request (`{{maker_actor_id}}`). A different authorized checker must approve or reject it. |
| `IDEMPOTENCY_CONFLICT` | Duplicate request key | Key `{{idempotency_key}}` was already used with different details. Refresh the batch to inspect its current state before creating a new request. |
| `TENANT_NOT_FOUND` (`404`) | Batch not found | This record does not exist in your active workspace. Check the batch ID or return to the Reconciliation Dashboard. |
| `OVERFLOW_ERROR` | Amount out of range | The entered micro-unit delta exceeds exact `int64` limits. Split the adjustment or verify the decimal scale (`1.00 = 1,000,000` micros). |
| `SHADOW_FLAG_DISABLED` | Shadow Replay is turned off | Shadow test runs are disabled by `FEATURE_FLAG_SHADOW_REPLAY`. Ask an administrator to enable it or review saved rule versions in read-only mode. |
| `VALIDATION_ERROR` | Check the highlighted fields | Fix the flagged inputs before sending the transition. |
| `NETWORK_ERROR` | Could not reach server | Connection dropped before saving. Your draft is still here. Retry request using the same idempotency key. |

6. **Glossary (Domain Term → UI Label):**
   - `int64` micros → `Micros` (with inline tooltip: `"Exact integer units. 1.00 = 1,000,000 micros."`)
   - `MAKER_CHECKER` / SoD → `Two-person approval` (keeping `SoD` in technical badges/codes where auditors expect it)
   - `idempotency_key` → `Idempotency key` (with helper: `"Prevents duplicate ledger entries on retry."`)
   - `audit_log` → `Audit Trail` (labeled `"Append-only"`)
   - `correlation_id` → `Correlation ID` (with one-click copy button)
