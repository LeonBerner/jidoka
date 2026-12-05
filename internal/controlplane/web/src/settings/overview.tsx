import { ChevronRight, Play } from "lucide-react";
import type { Setup, SetupCheck } from "../gen/jidoka/v1/setup_pb";
import { Badge, StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { IconButton } from "@/components/ui/icon-button";
import { Panel, PanelSection } from "@/components/ui/panel";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { TextLink } from "@/components/ui/text-link";
import { cn } from "@/lib/utils";
import { checkLink } from "../settings";
import { setupLine } from "../setup";
import { SettingsHead } from "./head";
import { useSetup } from "./use-setup";

// nextStep is the check to do now: the first required one still missing,
// then anything out of date. Optional checks never block, so they are never
// the next step.
export function nextStep(checks: SetupCheck[] = []): SetupCheck | null {
  return checks.find(check => check.required && !check.ok) || checks.find(check => check.warning && !check.ok) || null;
}

// CheckState is a check's state, as an icon and a word. A missing required
// step and an out-of-date one wait on a person; an optional one that is off
// is not a state, so it is a neutral badge.
function CheckState({ check }: { check: SetupCheck }) {
  if (check.ok) return <StatusBadge state="done" />;
  if (check.required) return <StatusBadge state="attention">Needed</StatusBadge>;
  if (check.warning) return <StatusBadge state="attention">Out of date</StatusBadge>;
  return <Badge>Not set up</Badge>;
}

function CheckRow({ check, current }: { check: SetupCheck; current: boolean }) {
  const [href, label] = checkLink(check.name);
  return <li data-setup-check={check.name} aria-current={current ? "step" : undefined} className={cn(
    "grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3 gap-y-1 px-4 py-3 sm:grid-cols-[auto_minmax(0,1fr)_auto]",
    "border-b border-border-subtle last:border-b-0",
    current && "bg-background-hover",
  )}>
    <span className="flex h-(--size-element-sm) items-center sm:w-24"><CheckState check={check} /></span>
    <div className="col-span-2 row-start-2 flex min-w-0 flex-col gap-1 sm:col-span-1 sm:row-start-auto sm:py-1">
      <h3 className="text-base font-medium text-text-primary">{check.name}</h3>
      <p className="text-sm text-pretty text-text-secondary">{check.detail}</p>
      {!check.ok && check.fix && <p className="text-sm text-pretty text-text-primary">
        {check.fix}
        {check.link && <> <TextLink href={check.link} external>Read how</TextLink></>}
      </p>}
      {check.ok && check.fix && check.link && <p className="text-sm"><TextLink href={check.link} external>{check.fix}</TextLink></p>}
    </div>
    {href
      ? <IconButton href={href} label={label} size="sm" className="col-start-2 row-start-1 sm:col-start-3"><ChevronRight aria-hidden="true" /></IconButton>
      : <span aria-hidden="true" />}
  </li>;
}

function Checklist({ title, checks, current }: { title: string; checks: SetupCheck[]; current: SetupCheck | null }) {
  if (!checks.length) return null;
  const id = `setup-${title.toLowerCase()}`;
  return <Panel aria-labelledby={id}>
    <header className="flex min-h-(--size-row-default) items-center border-b border-border-subtle px-4">
      <h2 id={id} className="text-md font-semibold text-balance">{title}</h2>
    </header>
    <ol className="m-0 list-none p-0">
      {checks.map(check => <CheckRow key={check.name} check={check} current={check === current} />)}
    </ol>
  </Panel>;
}

// Progress is how many required steps are done, and the one thing to do next:
// the next missing step and where to fix it, or, once every required step is
// done, the first job.
function SetupProgress({ setup, next }: { setup: Setup; next: SetupCheck | null }) {
  const required = setup.checks.filter(check => check.required);
  const done = required.filter(check => check.ok).length;
  const [href, label] = next ? checkLink(next.name) : ["", ""];
  return <Panel data-setup-progress aria-labelledby="setup-progress-title">
    <PanelSection className="gap-4">
      <Progress value={done} max={required.length} label="Required setup steps" valueText={setupLine(setup)} />
      {setup.ready
        ? <div data-setup-ready className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 flex-col gap-1">
            <h2 id="setup-progress-title" className="text-md font-semibold text-balance">Every required step is done</h2>
            <p className="text-sm text-pretty text-text-secondary">Everything is connected and ready for your first run</p>
          </div>
          <Button asChild variant="primary">
            <a href="#/new"><Play aria-hidden="true" />Start your first job</a>
          </Button>
        </div>
        : next && <div data-setup-next className="flex flex-col gap-3">
          <div className="flex min-w-0 flex-col gap-1">
            <h2 id="setup-progress-title" className="text-md font-semibold text-balance">Next step: {next.name}</h2>
            <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">{next.detail}</p>
            {next.fix && <p className="max-w-(--size-prose) text-base text-pretty text-text-primary">{next.fix}</p>}
          </div>
          {(href || next.link) && <div className="flex flex-wrap items-center gap-3">
            {href && <Button asChild variant="primary"><a href={href}>{label}</a></Button>}
            {next.link && <TextLink href={next.link} external>Read how</TextLink>}
          </div>}
        </div>}
      {!setup.ready && !next && <h2 id="setup-progress-title" className="sr-only">Setup progress</h2>}
    </PanelSection>
  </Panel>;
}

function OverviewSkeleton() {
  return <div data-settings-skeleton role="status" aria-busy="true" className="flex flex-col gap-6">
    <span className="sr-only">Checking setup</span>
    <Panel aria-hidden="true">
      <PanelSection className="gap-4">
        <Skeleton className="h-1" />
        <Skeleton shape="title" />
        <Skeleton className="w-2/3" />
      </PanelSection>
    </Panel>
    <Panel aria-hidden="true">
      <div className="flex min-h-(--size-row-default) items-center border-b border-border-subtle px-4"><Skeleton className="w-24" /></div>
      {["w-1/3", "w-1/2", "w-2/5", "w-1/2"].map((width, index) => <div key={index} data-skeleton-row className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3 gap-y-1 border-b border-border-subtle px-4 py-3 last:border-b-0 sm:grid-cols-[auto_minmax(0,1fr)_auto]">
        <span className="flex h-(--size-element-sm) items-center sm:w-24"><Skeleton className="h-5 w-16" /></span>
        <div className="col-span-2 row-start-2 flex flex-col gap-1 sm:col-span-1 sm:row-start-auto sm:py-1">
          <Skeleton className="w-24" />
          <Skeleton className={width} />
        </div>
        <Skeleton className="col-start-2 row-start-1 size-(--size-element-sm) sm:col-start-3" />
      </div>)}
    </Panel>
  </div>;
}

// OverviewPage is the setup checklist: how far setup has got, the next step,
// then every check, required first. A new install opens here until every
// required step is done.
export function OverviewPage({ setup: initialSetup = null, onSignedOut, onChange }: { setup?: Setup | null; onSignedOut?: () => void; onChange?: (setup: Setup) => void }) {
  const { setup, loadError, refreshing, retrying, retry } = useSetup({ initialSetup, onSignedOut, onChange });
  const loading = !setup && !loadError;
  const checks = setup?.checks || [];
  const next = setup?.ready ? null : nextStep(checks);
  return <>
    <SettingsHead title="Overview" sub={setup && setupLine(setup)} loading={loading} refreshing={Boolean(setup && refreshing)} />
    {loadError && <ErrorBanner message={loadError} onRetry={retry} retrying={retrying} />}
    {loading && <OverviewSkeleton />}
    {setup && <>
      <SetupProgress setup={setup} next={next} />
      <div data-setup-checks className="flex flex-col gap-6">
        <Checklist title="Required" checks={checks.filter(check => check.required)} current={next} />
        <Checklist title="Optional" checks={checks.filter(check => !check.required)} current={next} />
      </div>
    </>}
  </>;
}
