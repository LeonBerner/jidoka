import { ErrorBanner } from "@/components/ui/error-banner";
import { TextLink } from "@/components/ui/text-link";
import { setup as setupClient } from "../../client";
import { SettingsHead } from "../head";
import { githubLine } from "../integrations";
import { useResource, type Resource } from "../use-resource";
import type { GetGitHubSettingsResponse } from "../../gen/jidoka/v1/setup_pb";
import { Branches } from "./branches";
import { Connection } from "./connection";
import { GitHubSkeleton } from "./github-skeleton";
import { Issues } from "./issues";

const githubSettings: Resource<GetGitHubSettingsResponse> = {
  key: "GetGitHubSettings",
  load: () => setupClient.getGitHubSettings({}),
};

// GitHubPage shows how Jidoka reaches GitHub, whether GitHub Issues start
// jobs, and whether each project's default branch is protected. It is read
// only: config.yaml and GitHub itself change these.
export function GitHubPage({ onSignedOut }: { onSignedOut?: () => void }) {
  const { data: settings, error, refreshing, retrying, retry } = useResource(githubSettings, onSignedOut);
  const loading = !settings && !error;
  return <>
    <SettingsHead
      title="GitHub"
      sub={settings && githubLine(settings)}
      loading={loading}
      refreshing={Boolean(settings && refreshing)}
      actions={settings?.app?.installUrl && <TextLink href={settings.app.installUrl} external className="text-sm">Install the GitHub App on more repositories</TextLink>}
    />
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {loading && <GitHubSkeleton />}
    {settings && <>
      <Connection settings={settings} />
      <Issues issues={settings.issues} />
      <Branches repositories={settings.repositories} app={Boolean(settings.app)} />
    </>}
  </>;
}
