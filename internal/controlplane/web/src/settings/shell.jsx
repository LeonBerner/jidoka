import React, { useEffect, useRef } from "react";
import { Hand } from "lucide-react";
import { cn, focusRing, pressable } from "@/lib/utils";
import { onTokens } from "../app-shell.jsx";
import { settingsHref } from "../routes.js";
import { resolveSettingsPage, settingsPageOnTokens, visibleSettingsPages } from "../settings.js";
import { PipelinesPage } from "./pipelines/pipelines-page.jsx";
import { factoryUpdates, missingSteps } from "../setup.js";
import { AccountPage } from "./account/account-page.jsx";
import { GitHubPage } from "./github/github-page.jsx";
import { LinearPage } from "./linear/linear-page.jsx";
import { OverviewPage } from "./overview.jsx";
import { ProjectsPage } from "./projects.jsx";
import { TeamPage } from "./team/team-page.jsx";
import { TokensPage } from "./tokens/tokens-page.jsx";

const pages = {
  overview: OverviewPage,
  projects: ProjectsPage,
  github: GitHubPage,
  linear: LinearPage,
  tokens: TokensPage,
  team: TeamPage,
  pipelines: PipelinesPage,
  account: AccountPage,
};

// A topic is a tab along the top on a phone or a narrow window, with the
// current one ruled in ink, and a row in a side list on a wide one, with the
// current one on the hover ground. Never a hue.
const topic = cn(
  "flex h-(--size-hit-target) shrink-0 items-center gap-2 border-b-2 border-transparent text-base text-text-secondary -mb-px",
  "hover:text-text-primary aria-[current=page]:border-accent aria-[current=page]:font-medium aria-[current=page]:text-text-primary",
  "lg:mb-0 lg:h-(--size-element-md) lg:rounded-element lg:border-b-0 lg:px-2 lg:hover:bg-background-hover lg:aria-[current=page]:bg-background-hover",
  "[&_svg]:size-(--size-icon-sm) [&_svg]:shrink-0",
  pressable,
  focusRing,
);

// Attention marks a topic that waits on a person, in the attention colours,
// with the words for a screen reader. Never a dot.
function Attention({ label }) {
  return <Hand data-settings-attention role="img" aria-label={label} className="text-(--status-attention-fg) lg:ml-auto" />;
}

function SettingsNav({ topics, current, attention }) {
  const list = useRef(null);
  // The current topic scrolls into view now, and again once the web fonts
  // have loaded, since they change how wide every topic before it is.
  useEffect(() => {
    let live = true;
    const reveal = () => live && list.current?.querySelector('[aria-current="page"]')?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    reveal();
    document.fonts?.ready.then(reveal);
    return () => { live = false; };
  }, [current]);

  return <nav data-tokens data-settings-nav aria-label="Settings" className="min-w-0 lg:sticky lg:top-6 lg:w-48 lg:shrink-0 lg:self-start">
    <p className="hidden px-2 pb-2 text-xs font-medium text-text-secondary lg:block">Settings</p>
    <div ref={list} className="-mx-4 flex gap-4 overflow-x-auto border-b border-border-subtle px-4 [scrollbar-width:none] md:-mx-8 md:px-8 lg:mx-0 lg:flex-col lg:gap-0 lg:overflow-visible lg:border-b-0 lg:px-0">
      {topics.map(([name, label]) => <a key={name} href={settingsHref(name)} aria-current={name === current ? "page" : undefined} className={topic}>
        {label}
        {attention[name] && <Attention label={attention[name]} />}
      </a>)}
    </div>
  </nav>;
}

// SettingsPage shows how Jidoka is configured, one topic a page, beside a
// side nav. Non-admins only see Pipelines and My Account. Pages already on
// the tokens draw straight on the shell; the rest sit in the legacy region
// (.settings-body in styles.css) that keeps their dark palette readable until
// each moves.
export function SettingsPage({ page, setup, me, role = "admin", onSignedOut, onSetupChange }) {
  const current = resolveSettingsPage(page, role);
  const Page = pages[current] || AccountPage;
  const isAdmin = role === "admin";
  const attention = {
    overview: isAdmin && missingSteps(setup).length > 0 && "Setup needs attention",
    pipelines: isAdmin && factoryUpdates(setup).length > 0 && "Factory files are out of date",
  };
  const body = <Page key={current} setup={setup} me={me} onSignedOut={onSignedOut} onChange={onSetupChange} />;

  return <div className={cn("flex min-h-full min-w-0 flex-col gap-6 bg-background-body px-4 pt-2 pb-12 md:px-8 lg:flex-row lg:pt-6 lg:gap-8", onTokens)}>
    <SettingsNav topics={visibleSettingsPages(role)} current={current} attention={attention} />
    {settingsPageOnTokens(current, role)
      ? <div data-tokens data-settings-page={current} className="flex min-w-0 max-w-4xl flex-1 flex-col gap-6">{body}</div>
      : <div data-settings-page={current} className="settings-body">{body}</div>}
  </div>;
}
