import { Code } from "@/components/ui/code";
import { Panel, PanelSection } from "@/components/ui/panel";
import { TextLink } from "@/components/ui/text-link";
import type { GetLinearSettingsResponse } from "../../gen/jidoka/v1/setup_pb";
import { CodeAnd } from "../facts";
import { fixes } from "../integrations";

// TurnOn is the Linear page while Linear is off: the four steps that turn it
// on, then the guide that walks through them.
export function TurnOn({ linear }: { linear: GetLinearSettingsResponse }) {
  return <Panel title="Turn on Linear" titleId="linear-howto" data-linear-howto>
    <PanelSection>
      <ol className="flex max-w-(--size-prose) list-decimal flex-col gap-2 pl-5 text-base text-pretty text-text-secondary marker:text-text-tertiary marker:tabular-nums">
        <li>Make a Linear app for Jidoka with client credentials on, and note its user ID.</li>
        <li>Set <CodeAnd values={linear.credentialEnv} /> where the control plane runs. Jidoka gets and renews its own access token. They never go in config.yaml.</li>
        <li>In config.yaml, add a <Code>linear</Code> section with <Code>app_user_id</Code>, <Code>allowed_users</Code> and <Code>projects</Code> or <Code>teams</Code>, which maps each project or team key to a repository.</li>
        <li>Restart the control plane if you changed environment variables, or run <Code>jidoka reload</Code>, and assign a test issue to the app.</li>
      </ol>
      <TextLink href={linear.docs || fixes.linear} external className="self-start text-sm">Read the setup guide</TextLink>
    </PanelSection>
  </Panel>;
}
