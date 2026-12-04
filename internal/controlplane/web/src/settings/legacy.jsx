import React from "react";
import { ExternalLink, RefreshCw } from "lucide-react";

// The Settings pages not yet on the tokens (GitHub, Linear, Tokens, Team,
// Pipelines and agents, My Account) share these. They draw in the legacy
// palette, so they stay readable inside the dark legacy region the shell puts
// those pages in. Each page moves to settings/head.jsx and the primitives
// (DescriptionList for Facts and Fact, Badge or StatusBadge for OnOff,
// TextLink for DocsLink) in its own screen issue, and the last one deletes
// this file.

// LegacySettingsHead keeps the heading, subtitle line and right-side action
// geometry steady across cold skeleton loads, background refreshes, and
// resolved states.
export function LegacySettingsHead({ title, sub, loading = false, refreshing = false, actionPlaceholder = null, children }) {
  const actions = loading ? actionPlaceholder : children;
  return <header className="page-head settings-head">
    <div className="settings-head-main">
      <div className="settings-head-title">
        <h1>{title}</h1>
        {refreshing && <span className="settings-refresh" role="status" aria-label={`Refreshing ${title}`} title="Refreshing"><RefreshCw className="size-3.5 state-working" aria-hidden="true" /></span>}
      </div>
      {sub
        ? <p className="page-sub">{sub}</p>
        : loading
          ? <p className="page-sub" aria-hidden="true"><span className="skeleton skeleton-sub" /></p>
          : <p className="page-sub settings-sub-spacer" aria-hidden="true">&nbsp;</p>}
    </div>
    {actions && <div className="settings-head-actions">{actions}</div>}
  </header>;
}

export function OnOff({ on, labels = ["On", "Off"] }) {
  return <span className={`pill ${on ? "pill-success" : ""}`}>{on ? labels[0] : labels[1]}</span>;
}

// Facts is a list of settings, a name beside each value.
export function Facts({ label, children }) {
  return <dl className="list settings-facts" aria-label={label}>{children}</dl>;
}

export function Fact({ name, children, hint }) {
  return <div className="settings-fact">
    <dt>{name}</dt>
    <dd>{children}{hint && <p className="ticket-meta">{hint}</p>}</dd>
  </div>;
}

export function DocsLink({ href, children }) {
  return <a className="settings-link" href={href} target="_blank" rel="noreferrer">{children}<ExternalLink className="size-3" aria-hidden="true" /></a>;
}
