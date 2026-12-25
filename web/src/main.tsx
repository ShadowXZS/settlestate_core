import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { App } from './App.tsx';

export const DESIGN_TOKENS_CSS = `
:root, [data-theme="dark"] {
  --bg-base: #0B0C10; --bg-surface: #14171F; --bg-elevated: #1C212B; --bg-muted: #232936;
  --border-subtle: #232936; --border-strong: #334155; --border-control: #64748B;
  --text-primary: #F1F5F9; --text-secondary: #CBD5E1; --text-muted: #94A3B8;
  --surface-logo-plate: #FFFFFF; --color-primary: #3B82F6; --color-primary-fill: #1D4ED8;
  --color-primary-on-fill: #FFFFFF; --color-primary-text: #60A5FA; --color-accent: #10B981;
  --color-accent-text: #10B981; --color-resolved: #34D399; --color-resolved-text: #34D399;
  --color-warning: #F59E0B; --color-warning-text: #F59E0B; --color-warning-bg: #451A03;
  --color-danger: #F43F5E; --color-danger-fill: #BE123C; --color-danger-text: #FB7185;
  --color-danger-bg: #4C0519; --color-resolved-bg: #064E3B; --focus-ring-color: #3B82F6;
  --elevation-2: 0 8px 24px rgba(0, 0, 0, 0.45);
}
[data-theme="light"] {
  --bg-base: #F8FAFC; --bg-surface: #FFFFFF; --bg-elevated: #F1F5F9; --bg-muted: #E2E8F0;
  --border-subtle: #E2E8F0; --border-strong: #CBD5E1; --border-control: #64748B;
  --text-primary: #0F172A; --text-secondary: #334155; --text-muted: #475569;
  --surface-logo-plate: #FFFFFF; --color-primary: #1D4ED8; --color-primary-fill: #1D4ED8;
  --color-primary-on-fill: #FFFFFF; --color-primary-text: #1D4ED8; --color-accent: #10B981;
  --color-accent-text: #047857; --color-resolved: #34D399; --color-resolved-text: #065F46;
  --color-warning: #F59E0B; --color-warning-text: #92400E; --color-warning-bg: #FEF3C7;
  --color-danger: #F43F5E; --color-danger-fill: #BE123C; --color-danger-text: #BE123C;
  --color-danger-bg: #FFE4E6; --color-resolved-bg: #D1FAE5; --focus-ring-color: #1D4ED8;
  --elevation-2: 0 8px 24px rgba(15, 23, 42, 0.10);
}
:root {
  --space-1: 4px; --space-2: 8px; --space-3: 12px; --space-4: 16px; --space-6: 24px; --space-12: 48px;
  --sidebar-width: 240px; --content-max-width: 1440px; --radius-sm: 4px; --radius-md: 6px; --radius-lg: 8px;
  --font-sans: ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif;
  --font-mono: ui-monospace, "SFMono-Regular", Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace;
  --focus-ring: 2px solid var(--focus-ring-color);
  --motion-duration-fast: 120ms; --motion-duration-base: 180ms; --motion-easing: cubic-bezier(0.2, 0, 0, 1);
}
*, *::before, *::after { box-sizing: border-box; }
html, body { margin: 0; background: var(--bg-base); color: var(--text-primary); font-family: var(--font-sans); font-size: 14px; line-height: 20px; }
.ss-skip-link { position: fixed; top: -48px; left: var(--space-3); z-index: 50; background: var(--color-primary-fill); color: var(--color-primary-on-fill); padding: var(--space-2) var(--space-3); border-radius: var(--radius-md); text-decoration: none; }
.ss-skip-link:focus-visible { top: var(--space-2); }
.ss-shell { min-height: 100vh; display: grid; grid-template-rows: auto 1fr auto; }
.ss-topbar { min-height: var(--space-12); display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); padding: var(--space-2) var(--space-4); background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); flex-wrap: wrap; }
.ss-brand { display: inline-flex; align-items: center; gap: var(--space-2); color: var(--text-primary); text-decoration: none; font-weight: 600; }
.ss-logo-plate { width: 32px; height: 32px; background: var(--surface-logo-plate); border-radius: var(--radius-md); padding: 2px; display: inline-flex; align-items: center; justify-content: center; flex-shrink: 0; }
.ss-logo-img { width: 28px; height: 28px; object-fit: contain; display: block; }
.ss-body { display: grid; grid-template-columns: var(--sidebar-width) 1fr; min-height: 0; }
.ss-sidebar { background: var(--bg-surface); border-right: 1px solid var(--border-subtle); padding: var(--space-3); }
.ss-nav-list { list-style: none; margin: 0; padding: 0; display: grid; gap: var(--space-1); }
.ss-nav-btn { width: 100%; min-height: 40px; display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); padding: var(--space-2) var(--space-3); border: 1px solid transparent; border-radius: var(--radius-md); background: transparent; color: var(--text-secondary); cursor: pointer; text-align: left; font: inherit; transition: background var(--motion-duration-fast) var(--motion-easing); }
.ss-nav-btn:hover { background: var(--bg-elevated); color: var(--text-primary); }
.ss-nav-btn[aria-current="page"] { background: var(--bg-elevated); border-color: var(--color-primary); color: var(--text-primary); font-weight: 600; }
.ss-main { max-width: var(--content-max-width); width: 100%; padding: var(--space-6); overflow-x: auto; }
.ss-footer { padding: var(--space-2) var(--space-4); border-top: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-muted); font-size: 12px; display: flex; justify-content: space-between; gap: var(--space-3); }
.ds-view { display: grid; gap: var(--space-4); }
.ds-view-header { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
.ds-page-title { margin: 0; font-size: 20px; line-height: 28px; font-weight: 600; }
.ds-section-title { margin: 0; font-size: 16px; line-height: 24px; font-weight: 600; }
.ds-caption { margin: 0; font-size: 12px; color: var(--text-muted); }
.ds-label { font-size: 12px; font-weight: 600; color: var(--text-secondary); }
.ds-mono, .ds-num { font-family: var(--font-mono); font-variant-numeric: tabular-nums lining-nums; }
.ds-num { text-align: right; }
.ds-sr-only { position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip: rect(0, 0, 0, 0); white-space: nowrap; border: 0; }
.ds-kpi-grid, .ds-bucket-grid, .ds-form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: var(--space-3); }
.ds-stack { display: grid; gap: var(--space-3); list-style: none; padding: 0; margin: 0; }
.ds-card, .ds-empty-panel { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: var(--radius-lg); padding: var(--space-4); display: grid; gap: var(--space-2); }
.ds-kpi-value { font-family: var(--font-mono); font-variant-numeric: tabular-nums; font-size: 22px; line-height: 30px; }
.ds-elevated-well { background: var(--bg-elevated); border: 1px solid var(--border-subtle); border-radius: var(--radius-md); padding: var(--space-3); display: grid; gap: var(--space-1); }
.ds-table-wrap { overflow-x: auto; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: var(--radius-lg); }
.ds-table { width: 100%; border-collapse: collapse; font-size: 13px; }
.ds-table th, .ds-table td { padding: var(--space-2) var(--space-3); border-bottom: 1px solid var(--border-subtle); text-align: left; white-space: nowrap; }
.ds-sticky-col { position: sticky; left: 0; background: var(--bg-surface); }
.ds-badge, .ds-tag { display: inline-flex; align-items: center; gap: var(--space-1); padding: 2px var(--space-2); border-radius: var(--radius-md); border: 1px solid var(--border-strong); font-size: 12px; font-weight: 600; background: var(--bg-elevated); color: var(--text-secondary); }
.ds-accent-text { color: var(--color-accent-text); } .ds-warning-text { color: var(--color-warning-text); }
.ds-resolved-text { color: var(--color-resolved-text); } .ds-danger-text { color: var(--color-danger-text); }
.ds-banner-warning, .ds-banner-danger, .ds-banner-resolved { padding: var(--space-3) var(--space-4); border-radius: var(--radius-lg); border: 1px solid; display: flex; flex-direction: column; gap: var(--space-2); }
.ds-banner-warning { background: var(--color-warning-bg); border-color: var(--color-warning); color: var(--color-warning-text); }
.ds-banner-danger { background: var(--color-danger-bg); border-color: var(--color-danger); color: var(--color-danger-text); }
.ds-banner-resolved { background: var(--color-resolved-bg); border-color: var(--color-resolved); color: var(--color-resolved-text); }
.ds-actions { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2); }
.ds-btn-primary, .ds-btn-secondary, .ds-btn-danger, .ds-btn-ghost { min-height: 32px; padding: var(--space-1) var(--space-3); border-radius: var(--radius-md); font: inherit; font-weight: 600; cursor: pointer; border: 1px solid var(--border-control); transition: opacity var(--motion-duration-fast) var(--motion-easing); }
.ds-btn-primary { background: var(--color-primary-fill); color: var(--color-primary-on-fill); border-color: var(--color-primary-fill); }
.ds-btn-secondary { background: var(--bg-elevated); color: var(--text-primary); }
.ds-btn-danger { background: var(--color-danger-fill); color: var(--color-primary-on-fill); border-color: var(--color-danger-fill); }
.ds-btn-ghost { background: transparent; color: var(--color-primary-text); border-color: transparent; }
button:disabled { opacity: 0.55; cursor: not-allowed; }
.ds-focus-ring:focus-visible, :focus-visible { outline: var(--focus-ring); outline-offset: 2px; }
.ds-split-layout { display: grid; grid-template-columns: minmax(220px, 320px) 1fr; gap: var(--space-4); }
.ds-queue-pane { display: grid; align-content: start; gap: var(--space-2); list-style: none; margin: 0; padding: 0; }
.ds-queue-item { width: 100%; display: flex; justify-content: space-between; align-items: center; padding: var(--space-2) var(--space-3); border: 1px solid var(--border-subtle); border-radius: var(--radius-md); background: var(--bg-surface); color: var(--text-primary); cursor: pointer; }
.ds-queue-item.ds-active { border-color: var(--color-primary); background: var(--bg-elevated); }
.ds-detail-pane { display: grid; align-content: start; gap: var(--space-4); }
.ds-diff-row { display: flex; justify-content: space-between; gap: var(--space-3); }
.ds-field { display: grid; gap: var(--space-1); font-size: 13px; }
.ds-field input, .ds-field select, .ds-field textarea { background: var(--bg-elevated); color: var(--text-primary); border: 1px solid var(--border-control); border-radius: var(--radius-md); padding: var(--space-2); font: inherit; }
.ds-modal { position: fixed; inset: 50% auto auto 50%; transform: translate(-50%, -50%); width: min(520px, calc(100vw - 32px)); background: var(--bg-elevated); border: 1px solid var(--border-strong); border-radius: var(--radius-lg); padding: var(--space-6); box-shadow: var(--elevation-2); display: grid; gap: var(--space-3); z-index: 40; }
.ds-skeleton-group { display: grid; gap: var(--space-2); }
.ds-skeleton-row { height: 40px; border-radius: var(--radius-md); background: var(--bg-elevated); border: 1px solid var(--border-subtle); animation: ss-pulse 1200ms ease-in-out infinite; }
.ds-snapshot-dim { opacity: 0.72; } .ds-progress-line { margin: 0; color: var(--color-primary-text); font-weight: 500; }
@keyframes ss-pulse { 0%, 100% { opacity: 1; } 50% { opacity: 0.6; } }
@media (max-width: 768px) { .ss-body, .ds-split-layout { grid-template-columns: 1fr; } .ss-sidebar { border-right: 0; border-bottom: 1px solid var(--border-subtle); } }
@media (prefers-reduced-motion: reduce) {
  :root { --motion-duration-fast: 0ms; --motion-duration-base: 0ms; --motion-easing: linear; }
  .ds-skeleton-row { animation: none; }
  .ds-motion-safe, .ds-motion-safe *, .ss-nav-btn, .ds-btn-primary, .ds-btn-secondary, .ds-btn-danger, .ds-btn-ghost { transition-duration: 0ms; animation: none; }
}
`;

export function injectDesignTokens(doc: Document): void {
  if (doc.getElementById('ss-tokens') !== null) return;
  const style = doc.createElement('style');
  style.id = 'ss-tokens';
  style.textContent = DESIGN_TOKENS_CSS;
  doc.head.appendChild(style);
}

const rootEl = typeof document !== 'undefined' ? document.getElementById('root') : null;
if (rootEl !== null) {
  injectDesignTokens(document);
  createRoot(rootEl).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
}
