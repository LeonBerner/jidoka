import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { Panel, PanelSection } from "@/components/ui/panel";
import { TextLink } from "@/components/ui/text-link";
import type { GitHubIssuesSettings } from "../../gen/jidoka/v1/setup_pb";
import { pollLabel } from "../../settings";
import { CodeList, OnOff } from "../facts";
import { fixes } from "../integrations";

// Issues is GitHub Issues as an intake: on, with the label and the people
// whose labels start jobs, or off, with how to turn it on.
export function Issues({ issues }: { issues: GitHubIssuesSettings | undefined }) {
  const on = Boolean(issues?.enabled);
  return <Panel title="GitHub Issues" titleId="github-issues-title" data-github-issues actions={<OnOff on={on} />}>
    {issues?.enabled
      ? <>
        <PanelSection className="pb-0">
          <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">Open GitHub issues with the trigger label start jobs when an allowed user labels them</p>
        </PanelSection>
        <DescriptionList label="GitHub Issues settings" layout="rows" className="px-4">
          <Description term="Trigger label" hint={<><Code>github_issues.label</Code>: labelling an open issue with it queues a job</>}><Code>{issues.label}</Code></Description>
          {issues.inProgressLabel && <Description term="In-progress label" hint={<><Code>github_issues.in_progress_label</Code>: on the issue while its job runs</>}><Code>{issues.inProgressLabel}</Code></Description>}
          <Description term="Watched repositories" hint="Open issues in these repositories are polled"><CodeList label="Watched repositories" values={issues.repositories} /></Description>
          <Description term="Allowed users" hint="Only their labels and follow-up comments start jobs"><CodeList label="Allowed users" values={issues.allowedUsers} /></Description>
          {issues.pipeline && <Description term="Pipeline"><Code>{issues.pipeline}</Code></Description>}
          {pollLabel(issues.pollInterval) && <Description term="Poll interval"><span className="tabular-nums">{pollLabel(issues.pollInterval)}</span></Description>}
          {issues.maxJobsPerHour > 0 && <Description term="Limit"><span className="tabular-nums">{issues.maxJobsPerHour} jobs an hour</span></Description>}
        </DescriptionList>
      </>
      : <PanelSection>
        <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">
          Add a <Code>github_issues</Code> section to config.yaml with <Code>allowed_users</Code>, then run <Code>jidoka reload</Code>, to start jobs from labelled GitHub issues
        </p>
        <TextLink href={issues?.docs || fixes.githubIssues} external className="self-start text-sm">Read the setup guide</TextLink>
      </PanelSection>}
  </Panel>;
}
