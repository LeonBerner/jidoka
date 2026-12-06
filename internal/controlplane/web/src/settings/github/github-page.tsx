import { useQuery } from "@connectrpc/connect-query";
import { ErrorBanner } from "@/components/ui/error-banner";
import { TextLink } from "@/components/ui/text-link";
import { SetupService } from "../../gen/jidoka/v1/setup_pb";
import { errorText, useRetry, useRevalidating } from "../../query";
import { sentence } from "../../settings";
import { SettingsHead } from "../head";
import { githubLine } from "../integrations";
import { Branches } from "./branches";
import { Connection } from "./connection";
import { GitHubSkeleton } from "./github-skeleton";
import { Issues } from "./issues";

// GitHubPage shows how Jidoka reaches GitHub, whether GitHub Issues start
// jobs, and whether each project's default branch is protected. It is read
// only: config.yaml and GitHub itself change these.
export function GitHubPage() {
  const query = useQuery(SetupService.method.getGitHubSettings);
  const { retry, retrying } = useRetry(query.refetch);
  const refreshing = useRevalidating(query.isFetching);
  const settings = query.data;
  const error = sentence(errorText(query.error));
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
