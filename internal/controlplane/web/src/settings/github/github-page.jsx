import React from "react";
import { ErrorBanner } from "@/components/ui/error-banner";
import { TextLink } from "@/components/ui/text-link";
import { SettingsHead } from "../head.jsx";
import { githubLine } from "../integrations.js";
import { fromRoutes, useResource } from "../use-resource";
import { Branches } from "./branches.jsx";
import { Connection } from "./connection.jsx";
import { GitHubSkeleton } from "./github-skeleton.jsx";
import { Issues } from "./issues.jsx";

// GitHubPage shows how Jidoka reaches GitHub, whether GitHub Issues start
// jobs, and whether each project's default branch is protected. It is read
// only: config.yaml and GitHub itself change these.
export function GitHubPage({ onSignedOut }) {
  const { data, error, refreshing, retrying, retry } = useResource(fromRoutes(["/api/v1/settings/github"]), onSignedOut);
  const settings = data?.[0];
  const loading = !settings && !error;
  return <>
    <SettingsHead
      title="GitHub"
      sub={settings && githubLine(settings)}
      loading={loading}
      refreshing={Boolean(settings && refreshing)}
      actions={settings?.app?.install_url && <TextLink href={settings.app.install_url} external className="text-sm">Install the GitHub App on more repositories</TextLink>}
    />
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {loading && <GitHubSkeleton />}
    {settings && <>
      <Connection settings={settings} />
      <Issues issues={settings.github_issues} />
      <Branches repositories={settings.repositories || []} app={Boolean(settings.app)} />
    </>}
  </>;
}
