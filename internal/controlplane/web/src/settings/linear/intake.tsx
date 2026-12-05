import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { Panel } from "@/components/ui/panel";
import type { GetLinearSettingsResponse } from "../../gen/jidoka/v1/setup_pb";
import { pollLabel } from "../../settings";
import { CodeAnd, CodeList } from "../facts";

// Intake is how Linear starts jobs: the app user an issue is assigned to, who
// may assign it, the pipeline and the pace, and where the credentials live.
export function Intake({ linear }: { linear: GetLinearSettingsResponse }) {
  return <Panel title="Intake" data-linear-intake>
    <DescriptionList label="Linear settings" layout="rows" className="px-4">
      <Description term="App user" hint="Assigning an issue to this Linear user starts a job"><Code className="break-all">{linear.appUserId}</Code></Description>
      <Description term="Allowed users" hint="Only their assignments start jobs"><CodeList label="Allowed users" values={linear.allowedUsers} /></Description>
      <Description term="Pipeline"><Code>{linear.pipeline}</Code></Description>
      {pollLabel(linear.pollInterval) && <Description term="Poll interval"><span className="tabular-nums">{pollLabel(linear.pollInterval)}</span></Description>}
      {linear.maxJobsPerHour > 0 && <Description term="Limit"><span className="tabular-nums">{linear.maxJobsPerHour} jobs an hour</span></Description>}
      <Description term="Sign-in" hint={linear.renews ? "Jidoka gets and renews its own access token. The secret is never shown." : "A fixed access token, read from the environment. It is never shown."}>
        <CodeAnd values={linear.credentialEnv} />
      </Description>
    </DescriptionList>
  </Panel>;
}
