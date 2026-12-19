import { useEffect, useRef, useState, type ChangeEvent, type FormEvent } from "react";
import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { LoaderCircle, Plus, Save, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/checkbox";
import { Code } from "@/components/ui/code";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { TextLink } from "@/components/ui/text-link";
import { InsightsService } from "../gen/jidoka/v1/insights_pb";
import { GetSetupResponseSchema, ProjectSource, SetupService, type Project, type Setup } from "../gen/jidoka/v1/setup_pb";
import { jobsAtOnce } from "../jobs";
import { errorText, useSeed, useWrite } from "../query";
import { sentence } from "../settings";
import { repoName } from "../setup";
import { agreementFor, formatPercent, statsView, verdictsLine, type AgreementFigures } from "../stats";
import { ProjectDailyBudget } from "./daily-budget";
import { SettingsHead } from "./head";
import { setupOf, useSetup } from "./use-setup";

const repoHint = "owner/name on GitHub, host/owner/name on a Forgejo, or a link to either";
const badRepoHint = "Type it as owner/name on GitHub, such as octocat/hello-world, or host/owner/name on a Forgejo";

export function projectsLine(count: number): string {
  if (!count) return "No repository is connected yet";
  return `${count} ${count === 1 ? "repository" : "repositories"} connected`;
}

function AddProject({ busy, adding, onAdd }: { busy: boolean; adding: boolean; onAdd: (repository: string) => Promise<boolean> }) {
  const [repo, setRepo] = useState("");
  const name = repoName(repo);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (name && await onAdd(name)) setRepo("");
  }
  return <form data-project-add onSubmit={submit} className="flex min-w-0 items-start gap-2">
    <Field label="Repository" hint={repo && !name ? badRepoHint : repoHint} className="min-w-0 flex-1 sm:max-w-(--size-dialog)">
      <Input id="project-repo" value={repo} onChange={(event: ChangeEvent<HTMLInputElement>) => setRepo(event.target.value)} placeholder="owner/name" autoComplete="off" spellCheck={false} disabled={busy} />
    </Field>
    {/* The button lines up with the input, under the field's label. */}
    <Button type="submit" className="mt-5" disabled={!name || busy} aria-busy={adding || undefined}>
      {adding ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Plus aria-hidden="true" />}
      {adding ? "Adding" : "Add repository"}
    </Button>
  </form>;
}

// Escape, or Keep, puts the Remove button back and focus on it.
function RemoveProject({ repo, busy, removing, onRemove }: { repo: string; busy: boolean; removing: boolean; onRemove: (repository: string) => void }) {
  const [confirming, setConfirming] = useState(false);
  const group = useRef<HTMLSpanElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const reopened = useRef(false);

  useEffect(() => {
    if (confirming) group.current?.querySelector("button")?.focus();
    else if (reopened.current) trigger.current?.focus();
  }, [confirming]);

  function cancel() {
    reopened.current = true;
    setConfirming(false);
  }

  if (!confirming) {
    return <Button ref={trigger} variant="ghost" size="sm" onClick={() => setConfirming(true)} disabled={busy} aria-label={`Remove ${repo}`}>
      <Trash2 aria-hidden="true" /><span className="max-sm:sr-only">Remove</span>
    </Button>;
  }
  return <span ref={group} onKeyDown={event => { if (event.key === "Escape" && !removing) cancel(); }}>
    <ConfirmInline
      label={`Remove ${repo}?`}
      message="Jidoka stops working on it"
      confirmLabel="Remove repository"
      busyLabel="Removing"
      busy={removing}
      onConfirm={() => { if (!busy) onRemove(repo); }}
      onCancel={cancel}
    />
  </span>;
}

// An empty field means no cap. The field shows the saved cap until someone
// types, and again once what they typed is saved.
function ProjectCap({ project, busy, saving, onSave }: { project: Project; busy: boolean; saving: boolean; onSave: (repository: string, cap?: number) => Promise<boolean> }) {
  const [draft, setDraft] = useState<string | null>(null);
  const text = draft ?? (project.maxRunningJobs === undefined ? "" : String(project.maxRunningJobs));
  const cap = text.trim() ? Number(text) : undefined;
  const valid = cap === undefined || (Number.isInteger(cap) && cap >= 1);
  const changed = valid && cap !== project.maxRunningJobs;
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (await onSave(project.repository, cap)) setDraft(null);
  }
  return <form onSubmit={submit} className="flex items-center gap-2">
    <Input
      aria-label={`Cap for ${project.repository}`}
      value={text}
      onChange={(event: ChangeEvent<HTMLInputElement>) => setDraft(event.target.value)}
      placeholder="No cap"
      inputMode="numeric"
      autoComplete="off"
      aria-invalid={!valid || undefined}
      disabled={busy}
      className="h-(--size-element-sm) w-20"
    />
    <Button type="submit" size="sm" disabled={!changed || busy} aria-busy={saving || undefined} aria-label={`Save cap for ${project.repository}`}>
      {saving ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Save aria-hidden="true" />}
      <span className="max-sm:sr-only">{saving ? "Saving" : "Save cap"}</span>
    </Button>
  </form>;
}

// Off is observe mode. The switch saves at once, and shows the new setting once
// it is saved. config.yaml's projects are changed there.
function AutoMerge({ project, busy, saving, onSave }: { project: Project; busy: boolean; saving: boolean; onSave: (repository: string, autoMerge: boolean) => void }) {
  const text = project.autoMerge ? "Auto-merge on" : "Auto-merge off (observe mode)";
  if (project.source !== ProjectSource.APP) {
    return <span className="text-xs text-text-secondary">{text}. Set in <Code>config.yaml</Code>.</span>;
  }
  return <label className="inline-flex w-fit items-center gap-2 text-xs text-text-secondary">
    <Switch
      aria-label={`Auto-merge for ${project.repository}`}
      checked={project.autoMerge}
      onChange={(event: ChangeEvent<HTMLInputElement>) => onSave(project.repository, event.target.checked)}
      disabled={busy}
      aria-busy={saving || undefined}
    />
    {text}
    {saving && <LoaderCircle className="size-(--size-icon-sm) motion-safe:animate-spin-running" aria-hidden="true" />}
  </label>;
}

// The days a project's agreement covers.
const agreementDays = 30;

// Agreement is what an admin weighs before turning auto-merge on.
function Agreement({ figures }: { figures: AgreementFigures }) {
  return <span data-agreement className="text-xs text-text-secondary" title={`How often the merge gate's verdict matched what a person did, for jobs of the last ${agreementDays} days`}>
    {figures.verdicts
      ? `Agreement ${formatPercent(figures.rate)}, ${verdictsLine(figures)}, ${figures.tooLoose} too loose`
      : `No verdicts answered in ${agreementDays} days`}
  </span>;
}

// A home repository has none itself, so only a project without one can be chosen,
// and a project that others name shows how many do instead. config.yaml's
// projects are changed there.
function HomeRepository({ project, projects, busy, saving, onSave }: { project: Project; projects: Project[]; busy: boolean; saving: boolean; onSave: (repository: string, home: string) => Promise<boolean> }) {
  const [draft, setDraft] = useState<string | null>(null);
  const home = draft ?? project.home;
  const users = projects.filter(other => other.home === project.repository).length;
  const choices = projects.filter(other => other.repository !== project.repository && !other.home).map(other => other.repository);
  if (users > 0) return <span className="text-xs text-text-secondary">Home repository of {users} {users === 1 ? "project" : "projects"}</span>;
  if (project.source !== ProjectSource.APP) {
    return project.home ? <span className="text-xs break-words text-text-secondary">Home repository: {project.home}</span> : null;
  }
  if (!choices.length && !project.home) return null;
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (await onSave(project.repository, home)) setDraft(null);
  }
  return <form onSubmit={submit} className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
    <span className="w-full text-xs text-text-secondary" aria-hidden="true">Home repository</span>
    <Select aria-label={`Home repository for ${project.repository}`} value={home} onChange={(event: ChangeEvent<HTMLSelectElement>) => setDraft(event.target.value)} disabled={busy} className="w-auto max-w-full">
      <option value="">None</option>
      {choices.map(choice => <option key={choice} value={choice}>{choice}</option>)}
    </Select>
    {home !== project.home && <Button type="submit" size="sm" disabled={busy} aria-busy={saving || undefined} aria-label={`Save home repository for ${project.repository}`}>
      {saving ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Save aria-hidden="true" />}
      {saving ? "Saving" : "Save"}
    </Button>}
  </form>;
}

type DailyBudgetSave = (repository: string, budget?: { tokens?: bigint; usd?: number }) => Promise<boolean>;

function ProjectsTable({ projects, agreement, busy, busyAction, onRemove, onSetCap, onSetDailyBudget, onSetHome, onSetAutoMerge }: { projects: Project[]; agreement?: (repository: string) => AgreementFigures; busy: boolean; busyAction: string; onRemove: (repository: string) => void; onSetCap: (repository: string, cap?: number) => Promise<boolean>; onSetDailyBudget: DailyBudgetSave; onSetHome: (repository: string, home: string) => Promise<boolean>; onSetAutoMerge: (repository: string, autoMerge: boolean) => void }) {
  return <Table label="Projects">
    <TableHeader className="static">
      <TableRow>
        <TableHead>Repository</TableHead>
        <TableHead className="max-sm:hidden">Source</TableHead>
        <TableHead>Caps</TableHead>
        <TableHead className="text-right"><span className="sr-only">Actions</span></TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>
      {projects.map(project => {
        const source = project.source === ProjectSource.CONFIG ? <>From <Code>config.yaml</Code></> : `Added by ${project.addedBy}`;
        return <TableRow key={project.repository} data-project={project.repository}>
          <TableCell className="py-2">
            <div className="flex min-w-0 flex-col gap-1">
              <span className="font-medium break-words">{project.repository}</span>
              <span className="text-xs text-text-secondary sm:hidden">{source}</span>
              {project.problem && <span className="text-xs text-pretty text-(--status-stopped-fg)">{sentence(project.problem)}</span>}
              <AutoMerge project={project} busy={busy} saving={busyAction === `auto-merge:${project.repository}`} onSave={onSetAutoMerge} />
              {agreement && <Agreement figures={agreement(project.repository)} />}
              <HomeRepository project={project} projects={projects} busy={busy} saving={busyAction === `home:${project.repository}`} onSave={onSetHome} />
            </div>
          </TableCell>
          <TableCell className="text-text-secondary max-sm:hidden">{source}</TableCell>
          <TableCell className="py-2">
            <div className="flex flex-col gap-2">
              {project.source === ProjectSource.APP
                ? <ProjectCap project={project} busy={busy} saving={busyAction === `cap:${project.repository}`} onSave={onSetCap} />
                : <span>{project.maxRunningJobs === undefined ? "No cap" : jobsAtOnce(project.maxRunningJobs)}</span>}
              <ProjectDailyBudget project={project} busy={busy} saving={busyAction === `daily-budget:${project.repository}`} onSave={onSetDailyBudget} />
            </div>
          </TableCell>
          <TableCell className="py-2 text-right">
            {project.source === ProjectSource.APP
              ? <RemoveProject repo={project.repository} busy={busy} removing={busyAction === `remove:${project.repository}`} onRemove={onRemove} />
              : <span className="text-xs text-text-tertiary max-sm:hidden">Edit <Code>config.yaml</Code> to change or remove</span>}
          </TableCell>
        </TableRow>;
      })}
    </TableBody>
  </Table>;
}

function ProjectsSkeleton() {
  return <div data-settings-skeleton role="status" aria-busy="true" className="flex flex-col gap-6">
    <span className="sr-only">Loading projects</span>
    <div className="flex flex-col gap-6" aria-hidden="true">
      <Skeleton className="w-2/3" />
      <div className="flex items-start gap-2">
        <div className="flex min-w-0 flex-1 flex-col gap-1 sm:max-w-(--size-dialog)">
          <Skeleton className="h-4 w-20" />
          <Skeleton shape="control" />
        </div>
        <Skeleton className="mt-5 h-(--size-element-md) w-32" />
      </div>
      <div className="overflow-hidden rounded-container border border-border-subtle bg-background-surface">
        <div className="flex h-(--size-element-md) items-center border-b border-border-subtle px-3"><Skeleton className="h-4 w-20" /></div>
        {["w-1/3", "w-1/4"].map((width, index) => <div key={index} data-skeleton-row className="flex h-(--size-row-default) items-center justify-between gap-3 border-b border-border-subtle px-3 last:border-b-0">
          <Skeleton className={width} />
          <Skeleton className="h-(--size-element-sm) w-20" />
        </div>)}
      </div>
    </div>
  </div>;
}

// Each change answers with the new Setup, which is what the page and the nav
// show, so it replaces the cached answer without asking again. busyAction names
// the change in flight, so only its own control shows the spinner while every
// other control waits.
function useProjectChanges() {
  const seed = useSeed();
  const addProject = useWrite(SetupService.method.addProject, { invalidates: [] });
  const removeProject = useWrite(SetupService.method.removeProject, { invalidates: [] });
  const setProjectCap = useWrite(SetupService.method.setProjectCap, { invalidates: [] });
  const setProjectHome = useWrite(SetupService.method.setProjectHome, { invalidates: [] });
  const setProjectAutoMerge = useWrite(SetupService.method.setProjectAutoMerge, { invalidates: [] });
  const setProjectDailyBudget = useWrite(SetupService.method.setProjectDailyBudget, { invalidates: [] });
  const [actionError, setActionError] = useState("");
  const busyAction = addProject.isPending ? "add"
    : removeProject.isPending ? `remove:${removeProject.variables?.repository}`
    : setProjectCap.isPending ? `cap:${setProjectCap.variables?.repository}`
    : setProjectHome.isPending ? `home:${setProjectHome.variables?.repository}`
    : setProjectAutoMerge.isPending ? `auto-merge:${setProjectAutoMerge.variables?.repository}`
    : setProjectDailyBudget.isPending ? `daily-budget:${setProjectDailyBudget.variables?.repository}`
    : "";

  async function change(request: () => Promise<{ setup?: Setup }>): Promise<boolean> {
    setActionError("");
    try {
      const next = setupOf(await request());
      await seed(SetupService.method.getSetup, {}, create(GetSetupResponseSchema, { setup: next }));
      return true;
    } catch (failure) {
      setActionError(sentence(errorText(failure)));
      return false;
    }
  }

  return {
    actionError,
    busyAction,
    add: (repository: string) => change(() => addProject.mutateAsync({ repository })),
    remove: (repository: string) => change(() => removeProject.mutateAsync({ repository })),
    setCap: (repository: string, maxRunningJobs?: number) => change(() => setProjectCap.mutateAsync({ repository, maxRunningJobs })),
    setHome: (repository: string, home: string) => change(() => setProjectHome.mutateAsync({ repository, home })),
    setAutoMerge: (repository: string, autoMerge: boolean) => change(() => setProjectAutoMerge.mutateAsync({ repository, autoMerge })),
    setDailyBudget: ((repository, dailyBudget) => change(() => setProjectDailyBudget.mutateAsync({ repository, dailyBudget }))) as DailyBudgetSave,
  };
}

export function ProjectsPage() {
  const { setup, loadError, refreshing, retrying, retry } = useSetup();
  const { actionError, busyAction, add, remove, setCap, setDailyBudget, setHome, setAutoMerge } = useProjectChanges();
  const stats = useQuery(InsightsService.method.getStats, { days: agreementDays }, { select: statsView }).data;
  const busy = Boolean(busyAction);
  const projects = setup?.projects || [];
  const loading = !setup && !loadError;

  return <>
    <SettingsHead
      title="Projects"
      sub={setup && projectsLine(projects.length)}
      loading={loading}
      refreshing={Boolean(setup && refreshing)}
      actions={setup?.installUrl && <TextLink href={setup.installUrl} external className="text-sm">Install the GitHub App on more repositories</TextLink>}
    />
    {loadError && <ErrorBanner message={loadError} onRetry={retry} retrying={retrying} />}
    {loading && <ProjectsSkeleton />}
    {setup && <section aria-label="Projects" className="flex flex-col gap-6">
      <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">
        A project is a repository Jidoka can work on.{setup.installUrl && " The GitHub App must be installed on it first."}
        {" "}A project's home repository is another project that holds the instructions, skills and docs several projects share.
        {" "}With auto-merge on, Jidoka merges a pull request the merge gate rates low risk once its checks pass. In observe mode the merge gate only comments its verdict, and a person merges.
      </p>
      <AddProject busy={busy} adding={busyAction === "add"} onAdd={add} />
      {actionError && <ErrorBanner message={actionError} />}
      {projects.length > 0
        ? <ProjectsTable projects={projects} agreement={stats && (repository => agreementFor(stats.byRepository, repository))} busy={busy} busyAction={busyAction} onRemove={remove} onSetCap={setCap} onSetDailyBudget={setDailyBudget} onSetHome={setHome} onSetAutoMerge={setAutoMerge} />
        : <EmptyState title="No projects yet" figure="projects"><p>Add a repository above, and Jidoka can start work on it.</p></EmptyState>}
    </section>}
  </>;
}
