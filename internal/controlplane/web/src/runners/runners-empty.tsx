import type { ReactNode } from "react";
import { KeyRound } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code, CodeBlock } from "@/components/ui/code";
import { CopyButton } from "@/components/ui/copy-button";
import { EmptyState } from "@/components/ui/empty-state";
import { TextLink } from "@/components/ui/text-link";
import { runnerConfigSnippet, runnerStartCommand } from "./fleet";

// Snippet is a few lines to paste, under what they are, with a button that
// copies them.
function Snippet({ label, code, copyLabel }: { label: ReactNode; code: string; copyLabel: string }) {
  return <div className="flex w-full flex-col gap-2">
    <div className="flex min-h-(--size-element-sm) items-center justify-between gap-2">
      <span className="text-sm font-medium text-text-primary">{label}</span>
      <CopyButton value={code} label={copyLabel} />
    </div>
    <CodeBlock>{code}</CodeBlock>
  </div>;
}

// ConnectRunner is how to connect a runner: a runner token, a runner.yaml
// that points at this control plane, and the command that starts it. Only an
// admin can create the token, so anyone else is told to ask one.
export function ConnectRunner({ isAdmin }: { isAdmin: boolean }) {
  const origin = typeof window !== "undefined" ? window.location?.origin : "";
  return <>
    <p>
      {isAdmin
        ? <>Runners poll this control plane and execute job steps. Create a runner token on <TextLink href="#/settings/tokens">Tokens</TextLink> (or run <Code>jidoka token create &lt;name&gt; --runner</Code>), save it to <Code>.jidoka/runner.token</Code>, then start a runner.</>
        : <>Runners poll this control plane and execute job steps. Ask an admin to create a runner token and connect a runner before jobs can start.</>}
    </p>
    <Snippet label={<>Minimal <Code>runner.yaml</Code></>} code={runnerConfigSnippet(origin)} copyLabel="Copy runner.yaml" />
    <Snippet label="Start the runner" code={runnerStartCommand} copyLabel="Copy start command" />
  </>;
}

// RunnersEmpty is the fleet before its first runner: what a runner is, how to
// connect one, and for an admin the one action that starts it, a token.
export function RunnersEmpty({ isAdmin }: { isAdmin: boolean }) {
  return <EmptyState title="No runners connected" figure="runners" action={isAdmin && <Button asChild variant="primary">
    <a href="#/settings/tokens"><KeyRound aria-hidden="true" />Create runner token</a>
  </Button>}>
    <ConnectRunner isAdmin={isAdmin} />
  </EmptyState>;
}
