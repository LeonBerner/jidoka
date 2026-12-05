import React from "react";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { Panel } from "@/components/ui/panel";
import { pollLabel } from "../../settings.js";
import { CodeAnd, CodeList } from "../facts.jsx";

// Intake is how Linear starts jobs: the app user an issue is assigned to, who
// may assign it, the pipeline and the pace, and where the credentials live.
export function Intake({ linear }) {
  return <Panel title="Intake" data-linear-intake>
    <DescriptionList label="Linear settings" layout="rows" className="px-4">
      <Description term="App user" hint="Assigning an issue to this Linear user starts a job"><Code className="break-all">{linear.app_user_id}</Code></Description>
      <Description term="Allowed users" hint="Only their assignments start jobs"><CodeList label="Allowed users" values={linear.allowed_users || []} /></Description>
      <Description term="Pipeline"><Code>{linear.pipeline || linear.preset}</Code></Description>
      {linear.poll_seconds > 0 && <Description term="Poll interval"><span className="tabular-nums">{pollLabel(linear.poll_seconds)}</span></Description>}
      {linear.max_jobs_per_hour > 0 && <Description term="Limit"><span className="tabular-nums">{linear.max_jobs_per_hour} jobs an hour</span></Description>}
      <Description term="Sign-in" hint={linear.renews ? "Jidoka gets and renews its own access token. The secret is never shown." : "A fixed access token, read from the environment. It is never shown."}>
        <CodeAnd values={linear.credential_env || []} />
      </Description>
    </DescriptionList>
  </Panel>;
}
