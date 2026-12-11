import { useState, type ReactNode } from "react";
import { create } from "@bufbuild/protobuf";
import { JobSchema, MergeRisk, PullRequestState } from "@/gen/jidoka/v1/jobs_pb";
import { ChevronRight, CircleDashed, Columns3, GitBranch, List, Minus, Play, RefreshCw, Settings2, Trash2 } from "lucide-react";
import { Avatar } from "@/components/ui/avatar";
import { Badge, StatusBadge } from "@/components/ui/badge";
import { Banner } from "@/components/ui/banner";
import { Button } from "@/components/ui/button";
import { Checkbox, Switch } from "@/components/ui/checkbox";
import { Code, CodeBlock } from "@/components/ui/code";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { CopyButton } from "@/components/ui/copy-button";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { Disclosure } from "@/components/ui/disclosure";
import { Dialog, DialogClose, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Field } from "@/components/ui/field";
import { Figure, figureNames } from "@/components/ui/figure";
import { IconButton } from "@/components/ui/icon-button";
import { Input, Textarea } from "@/components/ui/input";
import { Meter } from "@/components/ui/meter";
import { Notice } from "@/components/ui/notice";
import { PipelineNode, PipelineStrip } from "@/components/ui/pipeline-strip";
import { Problem } from "@/components/ui/problem";
import { Panel, PanelSection } from "@/components/ui/panel";
import { Progress } from "@/components/ui/progress";
import { SegmentedControl } from "@/components/ui/segmented-control";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Stat, StatGrid } from "@/components/ui/stat";
import { andonStates, type AndonState } from "@/components/ui/status";
import { StatusIcon } from "@/components/ui/status-icon";
import { StepLamp, UnlitLamp } from "@/components/ui/step-lamp";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { TextLink } from "@/components/ui/text-link";
import { Toolbar } from "@/components/ui/toolbar";
import { Tooltip } from "@/components/ui/tooltip";
import { AgentBadge, AgentBadges } from "./agent-badge";
import { HarnessBadge } from "./harness-mark";
import { PRChip } from "./pr-chip";
import { RiskBadge } from "./risk-badge";
import { Source } from "./source-mark";

// The primitives gallery, at #/gallery: every primitive in every variant, on
// the tokens alone, in whichever theme the system asks for. Nothing links
// here. The screenshot gate shoots it in dark and light.

const variants = ["primary", "secondary", "ghost", "destructive"] as const;
const sizes = ["sm", "md", "lg"] as const;
const pullRequest = (state: PullRequestState) => create(JobSchema, { pullRequest: { number: 412, url: "https://github.com/acme/api/pull/412", state } });
const risk = (risk: MergeRisk, reason = "") => create(JobSchema, { mergeGate: { risk, reason } });

const jobs: { id: string; title: string; state: AndonState; label: string; updated: string }[] = [
  { id: "j_8f2c41", title: "Fix flaky retry test in the queue worker", state: "stopped", label: "Failed", updated: "4m ago" },
  { id: "j_77ab09", title: "Approve the schema migration for billing", state: "attention", label: "Needs approval", updated: "9m ago" },
  { id: "j_5d1e3a", title: "Upgrade the Go toolchain", state: "running", label: "Running", updated: "just now" },
  { id: "j_2b9c70", title: "Add pagination to the runners API", state: "queued", label: "Queued", updated: "12m ago" },
  { id: "j_19f4d2", title: "Rename the settings route", state: "done", label: "Merged", updated: "2h ago" },
];

function Section({ title, children }: { title: string; children: ReactNode }) {
  return <section className="flex min-w-0 flex-col gap-4 border-t border-border-subtle pt-6">
    <h2 className="text-md font-medium text-balance">{title}</h2>
    {children}
  </section>;
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return <div className="flex min-w-0 flex-col gap-2">
    <h3 className="text-xs font-medium text-text-secondary">{label}</h3>
    <div className="flex min-w-0 flex-wrap items-center gap-3">{children}</div>
  </div>;
}

const noop = () => {};

function Buttons() {
  return <Section title="Buttons">
    {variants.map(variant => <Row key={variant} label={variant[0].toUpperCase() + variant.slice(1)}>
      {sizes.map(size => <Button key={size} variant={variant} size={size}>{variant === "destructive" ? "Revoke token" : "Start job"}</Button>)}
      <Button variant={variant}><Play aria-hidden="true" />With icon</Button>
      <Button variant={variant} disabled>Disabled</Button>
    </Row>)}
    <Row label="Icon buttons">
      <IconButton label="Retry step" size="sm"><RefreshCw aria-hidden="true" /></IconButton>
      <IconButton label="Pipeline settings"><Settings2 aria-hidden="true" /></IconButton>
      <IconButton label="Delete runner" disabled><Trash2 aria-hidden="true" /></IconButton>
      <CopyButton value="j_8f2c41" label="Copy job ID" />
      <IconButton label="Open runners" href="#/gallery"><ChevronRight aria-hidden="true" /></IconButton>
    </Row>
    <Row label="Links">
      <p className="text-base">Read the <TextLink href="#/gallery">runner guide</TextLink> first.</p>
      <TextLink href="https://github.com/LeonBerner/jidoka" external>Read how</TextLink>
    </Row>
  </Section>;
}

function Forms() {
  const [notify, setNotify] = useState(true);
  return <Section title="Form fields">
    <div className="grid min-w-0 gap-4 md:grid-cols-2">
      <Field label="Repository" hint="Jobs open pull requests here">
        <Input defaultValue="acme/api" />
      </Field>
      <Field label="Model" optional>
        <Input placeholder="The harness default" />
      </Field>
      <Field label="Pipeline">
        <Select defaultValue="ship">
          <option value="ship">ship</option>
          <option value="review">review</option>
        </Select>
      </Field>
      <Field label="Branch" error="A branch name can’t contain spaces">
        <Input defaultValue="fix retry" />
      </Field>
      <Field label="Prompt" hint="The first line becomes the job’s title" action={<Badge>Edited for this run</Badge>}>
        <Textarea defaultValue="Fix the flaky retry test in the queue worker." rows={3} />
      </Field>
      <Field label="Disabled">
        <Input defaultValue="Read only" disabled />
      </Field>
    </div>
    <Row label="Checkbox and switch">
      <label className="inline-flex items-center gap-2"><Checkbox defaultChecked />Run the merge gate</label>
      <label className="inline-flex items-center gap-2"><Checkbox />Skip review</label>
      <label className="inline-flex items-center gap-2"><Checkbox disabled />Disabled</label>
      <label className="inline-flex items-center gap-2"><Switch checked={notify} onChange={event => setNotify(event.target.checked)} />Notify on failure</label>
      <label className="inline-flex items-center gap-2"><Switch disabled />Disabled</label>
    </Row>
  </Section>;
}

function Badges() {
  return <Section title="Badges">
    <Row label="Status">
      {andonStates.map(state => <StatusBadge key={state} state={state} />)}
    </Row>
    <Row label="Status icon, beside a word that says the state">
      {andonStates.map(state => <span key={state} className="inline-flex items-center gap-2 text-sm"><StatusIcon state={state} /><Code>{state}</Code></span>)}
      <span className="inline-flex items-center gap-2 text-sm"><StatusIcon state="queued" icon={CircleDashed} />Pending</span>
      <span className="inline-flex items-center gap-2 text-sm"><StatusIcon state="cancelled" icon={Minus} />Skipped</span>
      <StatusIcon state="stopped" label="Failed" />
    </Row>
    <Row label="Neutral">
      <Badge>Admin</Badge>
      <Badge>Default</Badge>
      <Badge href="https://github.com/acme/api"><GitBranch aria-hidden="true" />main</Badge>
    </Row>
    <Row label="Avatar, a picture or initials">
      <Avatar name="Maya Lindqvist" />
      <Avatar name="jchen" />
      <Avatar name="Maya Lindqvist" size="md" />
    </Row>
    <Row label="Merge gate risk">
      <RiskBadge job={risk(MergeRisk.LOW)} />
      <RiskBadge job={risk(MergeRisk.MEDIUM)} />
      <RiskBadge job={risk(MergeRisk.HIGH, "Alters session handling")} />
    </Row>
    <Row label="Pull request">
      <PRChip job={pullRequest(PullRequestState.OPEN)} />
      <PRChip job={pullRequest(PullRequestState.MERGED)} />
      <PRChip job={pullRequest(PullRequestState.CLOSED)} />
    </Row>
    <Row label="Agent, harness and source">
      <AgentBadge agent={{ name: "implement", harness: "claude", model: "claude-opus-5-5" }} />
      <AgentBadge agent={{ name: "review", harness: "codex", model: "" }} />
      <HarnessBadge harness="claude" />
      <HarnessBadge harness="pi" />
      <Source source="github" />
      <Source source="linear" href="https://linear.app" />
      <Source source="schedule" compact />
    </Row>
  </Section>;
}

function Containers() {
  return <Section title="Panel, table and description list">
    <Panel title="Runner" actions={<Button size="sm">Edit runner</Button>}>
      <PanelSection>
        <DescriptionList label="Runner">
          <Description term="Name"><Code>mac-mini-2</Code></Description>
          <Description term="Harnesses" hint="What the runner reported when it last checked in">Claude Code, Codex</Description>
          <Description term="Last contact">
            <Tooltip content="3 December 2026, 23:38 UTC"><Badge tabIndex={0}><time dateTime="2026-12-03T23:38:00Z">4m ago</time></Badge></Tooltip>
          </Description>
        </DescriptionList>
      </PanelSection>
      <PanelSection>
        <DescriptionList label="Job" layout="inline">
          <Description term="Repository">acme/api</Description>
          <Description term="Pipeline"><Code>ship</Code></Description>
          <Description term="Run time">11m 56s</Description>
          <Description term="Started by">deploy-bot</Description>
        </DescriptionList>
      </PanelSection>
      <PanelSection>
        <p className="text-sm text-text-secondary">A panel inside a panel becomes a section of it, with a rule between.</p>
      </PanelSection>
    </Panel>
    <Panel title="Connection">
      <DescriptionList label="Connection" layout="rows" className="px-4">
        <Description term="Handle" hint="The login that owns the token"><Code>acme-jidoka</Code></Description>
        <Description term="Auto-merge"><StatusBadge state="done">On</StatusBadge></Description>
        <Description term="GitHub App">
          <Problem state="stopped" href="https://github.com/LeonBerner/jidoka" fix="Check the app">Jidoka cannot reach the GitHub App: the private key was rejected.</Problem>
        </Description>
      </DescriptionList>
    </Panel>
    <Panel title="Problems">
      <PanelSection>
        <Problem href="https://github.com/LeonBerner/jidoka" fix="Protect the branch">main has no branch protection, so nothing requires checks before a pull request merges.</Problem>
        <Problem state="stopped" href="https://github.com/LeonBerner/jidoka" fix="Install the GitHub App on it">Jidoka could not read this repository from GitHub.</Problem>
      </PanelSection>
    </Panel>
    <Table label="Jobs">
      <TableHeader>
        <TableRow><TableHead>State</TableHead><TableHead>Job</TableHead><TableHead>ID</TableHead><TableHead className="text-right">Updated</TableHead></TableRow>
      </TableHeader>
      <TableBody>
        {jobs.map(job => <TableRow key={job.id}>
          <TableCell><StatusBadge state={job.state}>{job.label}</StatusBadge></TableCell>
          <TableRowHead>{job.title}</TableRowHead>
          <TableCell><Code>{job.id}</Code></TableCell>
          <TableCell className="text-right text-text-tertiary">{job.updated}</TableCell>
        </TableRow>)}
      </TableBody>
    </Table>
  </Section>;
}

function Overlays() {
  const [confirming, setConfirming] = useState(false);
  return <Section title="Dialog, confirm and tooltip">
    <Row label="Dialog">
      <Dialog>
        <DialogTrigger asChild><Button>Remove runner</Button></DialogTrigger>
        <DialogContent
          title="Remove mac-mini-2?"
          description="It comes back if it asks for work again."
          footer={<>
            <DialogClose asChild><Button variant="ghost">Keep</Button></DialogClose>
            <DialogClose asChild><Button variant="destructive">Remove runner</Button></DialogClose>
          </>}
        >
          <p className="text-sm text-text-secondary">Its two running jobs stop and go back to the queue.</p>
        </DialogContent>
      </Dialog>
    </Row>
    <Row label="Confirm in place">
      {confirming
        ? <ConfirmInline label="Revoke ci-bot?" message="Its runner stops." confirmLabel="Revoke" onConfirm={() => setConfirming(false)} onCancel={() => setConfirming(false)} />
        : <Button variant="ghost" size="sm" onClick={() => setConfirming(true)}><Trash2 aria-hidden="true" />Revoke</Button>}
      <ConfirmInline label="Regenerate ci-bot?" message="Its old token stops working." confirmLabel="Regenerate" busyLabel="Regenerating" busy destructive={false} onConfirm={noop} onCancel={noop} />
    </Row>
  </Section>;
}

const quickFilters = [
  { value: "", label: "All" },
  { value: "running", label: "Running", count: 3 },
  { value: "failed", label: "Failed", count: 2 },
  { value: "needs_person", label: "Needs a person", count: 1 },
];

function Toolbars() {
  const [view, setView] = useState("board");
  const [quick, setQuick] = useState("");
  return <Section title="Segmented control and toolbar">
    <Row label="Segmented control">
      <SegmentedControl label="Show jobs as" value={view} onChange={setView} options={[
        { value: "board", label: "Board", icon: Columns3 },
        { value: "list", label: "List", icon: List },
      ]} />
    </Row>
    <Toolbar label="Filter jobs">
      <SegmentedControl label="Show jobs that are" value={quick} onChange={next => setQuick(next === quick ? "" : next)} options={quickFilters} />
      <Select className="sm:w-48" aria-label="Source" defaultValue="">
        <option value="">All sources</option>
        <option value="linear">Linear</option>
      </Select>
    </Toolbar>
  </Section>;
}

function Navigation() {
  return <Section title="Tabs">
    <Tabs defaultValue="jobs">
      <TabsList aria-label="Dashboard">
        <TabsTrigger value="jobs">Jobs</TabsTrigger>
        <TabsTrigger value="models">Models</TabsTrigger>
        <TabsTrigger value="spending">Spending</TabsTrigger>
      </TabsList>
      <TabsContent value="jobs"><p className="text-sm text-text-secondary">Jobs started, finished and failed, by day.</p></TabsContent>
      <TabsContent value="models"><p className="text-sm text-text-secondary">Which models ran which steps.</p></TabsContent>
      <TabsContent value="spending"><p className="text-sm text-text-secondary">What each repository spent.</p></TabsContent>
    </Tabs>
  </Section>;
}

const ranges = [7, 14, 30].map(days => ({ value: days, label: `${days} days` }));

// Figures is how a screen shows numbers: a row of figures in one frame, a
// share as a meter, a control that picks the range they cover, and detail
// folded away.
function Figures() {
  const [days, setDays] = useState(14);
  return <Section title="Figures">
    <Row label="Segmented control">
      <SegmentedControl label="Time range" options={ranges} value={days} onChange={setDays} />
    </Row>
    <StatGrid label="Overview">
      <Stat label="PRs merged" value="55" detail="10 today, 27 in the last 7 days" />
      <Stat label="Cycle time" value="41m 0s" detail="90% under 2h 12m" />
      <Stat label="Hands-free merges" value="78%" detail="43 of 55 merged PRs" />
      <Stat label="Jobs" value="78" detail="2 active, 1 waiting" />
    </StatGrid>
    <Row label="Meter">
      <Meter value={0.84} label="84%" />
      <Meter value={1} label="100%" />
      <Meter value={0.06} label="6%" />
    </Row>
    <Disclosure title="Detailed metrics" summary="Time-to-merge stages and daily numbers">
      <p className="text-sm text-text-secondary">What a person opens on purpose.</p>
    </Disclosure>
  </Section>;
}

function States() {
  return <Section title="Loading, empty, warning and error">
    <Row label="Progress">
      <div className="flex w-full max-w-(--size-prose) flex-col gap-3">
        <Progress value={1} max={3} label="Required setup steps" valueText="1 of 3 required steps are done" />
        <Progress value={3} max={3} label="Required setup steps" valueText="Jidoka is ready to take jobs" />
      </div>
    </Row>
    <Row label="Skeleton">
      <div className="flex w-full max-w-(--size-prose) flex-col gap-2" aria-hidden="true">
        <Skeleton shape="title" />
        <Skeleton />
        <Skeleton className="w-2/3" />
        <Skeleton shape="control" />
        <Skeleton shape="row" />
        <Skeleton shape="block" />
      </div>
    </Row>
    <EmptyState title="No jobs yet" figure="jobs" action={<Button variant="primary">Start job</Button>}>
      <p>Start one from an issue, or with New job.</p>
    </EmptyState>
    <Banner title="No runner is online, so waiting runs cannot start">
      <p>2 runs are waiting for a runner, the oldest for 5m 0s.</p>
      <p>Start one with <Code>jidoka runner start</Code>.</p>
    </Banner>
    <Banner title="1 run is waiting for a runner with Codex. No online runner has it." action={<Button size="sm">Open pipelines</Button>} />
    <Notice state="attention">No online runner has Codex, which this job’s agents run, so it cannot start. Install it on a runner and restart the runner.</Notice>
    <ErrorBanner message="Couldn’t reach the runner. It last checked in 4m ago. Check the runner’s logs, then retry." onRetry={() => {}} />
    <ErrorBanner message="Couldn’t load the pipelines." onRetry={() => {}} retrying />
    <ErrorBanner message="This token can’t start jobs." />
    <Notice>No runners are online. You can still start a job, and it waits in the queue until a runner connects. <TextLink href="#/gallery">View runners</TextLink></Notice>
    <Notice state="attention">2 jobs wait for an approval</Notice>
  </Section>;
}

// Drawings shows each Hairline figure once, named by the moment it belongs to,
// then the sign-in figure on the page's own ground. A product screen shows one
// at most.
function Drawings() {
  return <Section title="Hairline figures">
    <div className="grid grid-cols-2 gap-4 sm:grid-cols-3">
      {figureNames.map(name => <figure key={name} className="m-0 flex flex-col gap-2 rounded-container border border-border-subtle bg-background-surface p-3">
        <Figure name={name} />
        <figcaption className="text-xs text-text-secondary">{name}</figcaption>
      </figure>)}
      <figure className="m-0 flex flex-col gap-2 p-3">
        <Figure name="sign-in" ground="body" />
        <figcaption className="text-xs text-text-secondary">sign-in, on the page (ground body)</figcaption>
      </figure>
    </div>
  </Section>;
}

// lampSteps names a step for each state, as a run's lamps show them.
const lampSteps: Record<AndonState, string> = { done: "checkout", running: "implement", attention: "approve", stopped: "test", cancelled: "notify", queued: "ship" };

function Lamps() {
  return <Section title="Step lamp">
    <Row label="Lit in a step's state, dark while it is queued">
      {andonStates.map(state => <StepLamp key={state} state={state} />)}
    </Row>
    <Row label="With the step's name beside it">
      {andonStates.map(state => <StepLamp key={state} state={state} label={lampSteps[state]} />)}
    </Row>
    <Row label="Unlit, a pipeline's step before any job runs it, a gate outlined">
      <UnlitLamp label="checkout" />
      <UnlitLamp label="approve" gate />
      <UnlitLamp label="ship" />
    </Row>
  </Section>;
}

function Pipelines() {
  return <Section title="Pipeline strip">
    <Row label="A run: each node says how far its step got">
      <PipelineStrip label="Pipeline of j_8f2c41" className="w-full">
        <PipelineNode glyph={<StepLamp state="done" />} name="checkout" nameClassName="font-medium text-text-primary" meta="4s" metaClassName="text-text-secondary" label="checkout: Done" />
        <PipelineNode glyph={<StepLamp state="stopped" />} name="implement" nameClassName="font-medium text-text-primary" meta="Failed after 6m 12s" metaClassName="text-(--status-stopped-fg)" edge="stopped" label="implement: Failed"
          footer={<AgentBadges agents={[{ name: "implement", harness: "claude", model: "claude-opus-5-5" }]} step="implement" compact className="mt-1 w-full flex-col items-start" />} />
        <PipelineNode glyph={<StepLamp state="queued" />} name="review" nameClassName="text-text-secondary" meta="Pending" metaClassName="text-text-secondary" dashed disabled label="review: Pending" />
      </PipelineStrip>
    </Row>
    <Row label="A configured pipeline: numbered steps that open their details, one selected">
      <PipelineStrip label="Pipeline for ship" className="w-full">
        <PipelineNode glyph={<span className="size-(--size-icon-md) text-center text-xs text-text-tertiary tabular-nums">1</span>} name="checkout" meta="Shell" metaClassName="text-text-secondary" popup="dialog" label="Inspect step 1, checkout"
          footer={<Code className="max-w-full truncate">git clone repo</Code>} />
        <PipelineNode glyph={<span className="size-(--size-icon-md) text-center text-xs text-text-tertiary tabular-nums">2</span>} name="implement" meta="Agent" metaClassName="text-text-secondary" popup="dialog" selected label="Inspect step 2, implement"
          footer={<AgentBadges agents={[{ name: "implement", harness: "codex", model: "gpt-5" }]} step="implement" compact />} />
      </PipelineStrip>
    </Row>
  </Section>;
}

function Mono() {
  return <Section title="Code and disclosure">
    <p className="text-base">Job <Code>j_8f2c41</Code> ran at <Code>9c1e4b7</Code> on step <Code>implement</Code>.</p>
    <CodeBlock>{`$ go test ./internal/queue/...
--- FAIL: TestRetryBackoff (0.42s)
    retry_test.go:88: attempt 3 started before its backoff ended
FAIL	github.com/acme/api/internal/queue	1.204s`}</CodeBlock>
    <Disclosure summary="Prompt" className="rounded-container border border-border-subtle bg-background-surface px-4 py-1">
      <p className="pb-3 text-base text-pretty">Fix the flaky retry test in the queue worker.</p>
    </Disclosure>
    <Disclosure summary="Workspace restored on build-02" defaultOpen>
      <CodeBlock>{`Switched to a new branch 'jidoka/j_8f2c41'`}</CodeBlock>
    </Disclosure>
  </Section>;
}

export default function Gallery() {
  return <div data-standalone className="min-h-dvh bg-background-body font-sans text-base tracking-normal text-text-primary [font-feature-settings:normal]">
    <main className="mx-auto flex max-w-5xl flex-col gap-6 px-4 py-6 md:px-8">
      <header className="flex flex-col gap-1">
        <h1 className="text-lg font-medium text-balance">Primitives</h1>
        <p className="max-w-(--size-prose) text-sm text-text-secondary">Every shared component in every variant, drawn from the design tokens alone.</p>
      </header>
      <Buttons />
      <Forms />
      <Badges />
      <Containers />
      <Lamps />
      <Pipelines />
      <Overlays />
      <Navigation />
      <Toolbars />
      <Figures />
      <States />
      <Drawings />
      <Mono />
    </main>
  </div>;
}
