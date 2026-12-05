import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { Panel } from "@/components/ui/panel";
import { Problem } from "@/components/ui/problem";
import { TextLink } from "@/components/ui/text-link";
import type { GetGitHubSettingsResponse, GitHubApp } from "../../gen/jidoka/v1/setup_pb";
import { sentence } from "../../settings";
import { OnOff } from "../facts";
import { fixes } from "../integrations";

// Connection is how Jidoka reaches GitHub: the login it acts as, the GitHub
// App that hands each run its token, and whether pull requests merge on
// their own.
export function Connection({ settings }: { settings: GetGitHubSettingsResponse }) {
  return <Panel title="Connection" data-github-connection>
    <DescriptionList label="GitHub settings" layout="rows" className="px-4">
      <Description term="Handle" hint={settings.handle && <><Code>github.handle</Code>: the login that owns the token. Jobs commit and comment under it.</>}>
        {settings.handle
          ? <Code>{settings.handle}</Code>
          : <Problem href={fixes.handle} fix="Set github.handle"><Code>github.handle</Code> is not set in config.yaml, so jobs have no login to commit and comment under.</Problem>}
      </Description>
      <App app={settings.app} />
      <Description term="Auto-merge" hint={settings.autoMerge
        ? <><Code>github.auto_merge</Code>: merges low-risk pull requests once checks, review and the merge gate pass</>
        : <><Code>github.auto_merge</Code> is false (observe mode): the merge gate still evaluates and comments on every pull request, and nothing merges on its own</>}>
        <OnOff on={settings.autoMerge} labels={["On", "Observe mode"]} />
      </Description>
    </DescriptionList>
  </Panel>;
}

function App({ app }: { app: GitHubApp | undefined }) {
  if (!app) {
    return <Description term="GitHub App" hint={<>Set <Code>github.app</Code> in config.yaml so each run gets a token for its repository alone, and commits as the app</>}>
      <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <OnOff on={false} labels={["Set", "Not set"]} />
        <TextLink href={fixes.app} external>Read how</TextLink>
      </span>
    </Description>;
  }
  if (app.error) {
    return <Description term="GitHub App" hint={app.id ? <><Code>github.app.id</Code> {String(app.id)}</> : null}>
      <Problem state="stopped" href={fixes.appCheck} fix="Check the app">{sentence(`Jidoka cannot reach the GitHub App: ${app.error}`)}</Problem>
    </Description>;
  }
  return <Description term="GitHub App" hint={<><Code>github.app.id</Code> {String(app.id)}. The private key stays in its file.</>}>
    {app.name}
  </Description>;
}
