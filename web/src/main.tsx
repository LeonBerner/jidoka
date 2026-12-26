import React, { lazy, Suspense, useEffect, useLayoutEffect, useMemo, useState, useTransition } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/geist";
import "@fontsource-variable/geist-mono";
import { useQuery } from "@connectrpc/connect-query";
import { breadcrumbs, galleryHash, navPage, redirectFor, routeFromHash } from "@/routes";
import { AuthMethod, IdentityService, UserRole, type GetMeResponse } from "@/gen/tsune/v1/identity_pb";
import { JobService } from "@/gen/tsune/v1/jobs_pb";
import { RunnerService } from "@/gen/tsune/v1/runners_pb";
import { SetupService } from "@/gen/tsune/v1/setup_pb";
import { AppShell, BootSkeleton, PageSkeleton, scrollPageToTop } from "@/shell/app-shell";
import { CommandPalette } from "@/shell/command-palette";
import { EarlyPages, lazyPage, PageBoundary } from "@/shell/lazy-page";
import { HarnessesProvider, useLoadedHarnesses } from "@/shared/harnesses";
import { inboxItems, inboxRequest } from "@/shared/inbox";
import { useLiveJobs } from "@/api/live";
import { createQueryClient, DataProvider, errorText, pollEvery, refetchOnWindowFocus, useEndSession, useWrite } from "@/api/query";
import { endSession, useSession } from "@/api/session";
import { setupOf, setupProblems } from "@/shared/setup";
import { isNewJobShortcut, isPaletteShortcut } from "@/components/shortcuts";
import { SignIn } from "@/features/sign-in/sign-in";
import { useKeydown } from "@/components/use-keydown";
import "./styles.css";

const fleetPollMillis = 2000;

const HomePage = lazyPage(() => import("@/features/home/home-page").then(module => module.HomePage));
const AutomationsPage = lazyPage(() => import("@/features/automations/automations-page").then(module => module.AutomationsPage));
const InsightsPage = lazyPage(() => import("@/features/insights/insights-page").then(module => module.InsightsPage));
const EvalsPage = lazyPage(() => import("@/features/evals/evals-page").then(module => module.EvalsPage));
const AgentsPage = lazyPage(() => import("@/features/factory/agents-page").then(module => module.AgentsPage));
const PipelinePage = lazyPage(() => import("@/features/factory/pipeline-page").then(module => module.PipelinePage));
const PipelinesPage = lazyPage(() => import("@/features/factory/pipelines-page").then(module => module.PipelinesPage));
const JobPage = lazyPage(() => import("@/features/job/page").then(module => module.JobPage));
const JobsPage = lazyPage(() => import("@/features/jobs/jobs-page").then(module => module.JobsPage));
const NewJobPage = lazyPage(() => import("@/features/new-job/new-job-page").then(module => module.NewJobPage));
const RunnersPage = lazyPage(() => import("@/features/runners/runners-page").then(module => module.RunnersPage));
const SettingsPage = lazyPage(() => import("@/features/settings/shell").then(module => module.SettingsPage));

// followRedirect replaces the old address, so Back does not return to it.
function followRedirect(role: UserRole): string {
  const moved = redirectFor(window.location.hash, role);
  if (moved) window.history.replaceState(null, "", moved);
  return window.location.hash;
}

function Workspace({ me }: { me: GetMeResponse }) {
  const signedOut = useEndSession();
  useLiveJobs();
  const role = me.role;
  const isAdmin = role === UserRole.ADMIN;
  const [address, setAddress] = useState(() => routeFromHash(followRedirect(role), role));
  const [route, setRoute] = useState(address);
  const [loading, startTransition] = useTransition();
  const [paletteOpen, setPaletteOpen] = useState(false);

  const fleet = useQuery(RunnerService.method.listRunners, {}, { refetchInterval: pollEvery(fleetPollMillis) });
  const inbox = useQuery(JobService.method.listJobs, inboxRequest);
  const setup = useQuery(SetupService.method.getSetup, {}, { enabled: isAdmin, select: setupOf });
  const problems = useMemo(() => setupProblems(setup.data), [setup.data]);

  useEffect(() => {
    const update = () => {
      const next = routeFromHash(followRedirect(role), role);
      setAddress(next);
      startTransition(() => setRoute(next));
    };
    window.addEventListener("hashchange", update);
    return () => window.removeEventListener("hashchange", update);
  }, [role]);
  useLayoutEffect(scrollPageToTop, [route]);

  useKeydown(event => {
    if (role === UserRole.VIEWER || !isNewJobShortcut(event, document) || window.location.hash === "#/new") return;
    event.preventDefault();
    window.location.hash = "#/new";
  });

  useKeydown(event => {
    if (!isPaletteShortcut(event)) return;
    event.preventDefault();
    setPaletteOpen(open => !open);
  });

  const signOut = useWrite(IdentityService.method.signOut, { invalidates: [] });
  async function signOutNow() {
    if (signOut.isPending) return;
    await signOut.mutateAsync({}).catch(() => {});
    signedOut();
  }

  const items = useMemo(() => inboxItems(inbox.data?.jobs, { me, role }), [inbox.data, me, role]);
  const runners = fleet.data?.runners ?? [];
  const harnesses = useLoadedHarnesses(fleet.data?.harnesses);
  const who = me.identity;
  const user = who.case === "user" ? who.value : undefined;
  const handle = user ? `@${user.githubLogin}` : who.case === "tokenName" ? who.value : undefined;

  return <HarnessesProvider value={harnesses}><AppShell
    active={navPage(address)}
    crumbs={breadcrumbs(address, role)}
    loading={loading}
    role={role}
    inboxCount={items.length + problems.length}
    handle={handle}
    avatar={user?.avatarUrl}
    onOpenPalette={() => setPaletteOpen(true)}
    signOut={me.authMethod === AuthMethod.PROXY ? undefined : { busy: signOut.isPending, run: signOutNow }}
  >
    <PageBoundary route={route}>
      <Suspense fallback={<PageSkeleton />}>
        {route.view === "home" && <HomePage
          inbox={{ items, loaded: inbox.data !== undefined, error: errorText(inbox.error), retrying: inbox.isError && inbox.isFetching, more: inbox.data?.hasMore }}
          setup={problems}
          fleet={{ runners, loaded: fleet.data !== undefined, error: errorText(fleet.error) }}
          role={role}
          onRefresh={() => inbox.refetch()}
        />}
        {route.view === "jobs" && <JobsPage runners={runners} role={role} me={me} />}
        {route.view === "automations" && <AutomationsPage runners={runners} role={role} />}
        {route.view === "new" && role !== UserRole.VIEWER && <NewJobPage key={`${route.from}:${route.pipeline}`} role={role} from={route.from} pipeline={route.pipeline} />}
        {route.view === "job" && <JobPage key={route.jobID} jobID={route.jobID} role={role} />}
        {route.view === "insights" && <InsightsPage role={role} />}
        {route.view === "pipelines" && <PipelinesPage role={role} />}
        {route.view === "pipeline" && <PipelinePage key={route.pipeline} name={route.pipeline ?? ""} role={role} />}
        {route.view === "agents" && <AgentsPage role={role} />}
        {(route.view === "evals" || route.view === "eval") && <EvalsPage role={role} name={route.eval} />}
        {route.view === "settings" && <SettingsPage page={route.page ?? ""} me={me} role={role} />}
        {route.view === "runners" && <RunnersPage runners={runners} queue={fleet.data?.queue} loaded={fleet.data !== undefined} error={errorText(fleet.error)} role={role} onRetry={() => fleet.refetch()} />}
        <EarlyPages />
      </Suspense>
    </PageBoundary>
    <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} role={role} inbox={items} />
  </AppShell></HarnessesProvider>;
}

function App() {
  const { checking, me, methods, proxyRefusal, error, retry } = useSession();
  if (checking) return <BootSkeleton />;
  if (!me) return <SignIn authStatus={{ methods }} proxyRefusal={proxyRefusal} error={error} onRetry={retry} onSignedIn={retry} />;
  return <Workspace me={me} />;
}

const Gallery = lazy(() => import("@/features/gallery/gallery"));

function Root() {
  const [gallery, setGallery] = useState(() => window.location.hash === galleryHash);
  useEffect(() => {
    const update = () => setGallery(window.location.hash === galleryHash);
    window.addEventListener("hashchange", update);
    return () => window.removeEventListener("hashchange", update);
  }, []);
  if (gallery) return <Suspense fallback={null}><Gallery /></Suspense>;
  return <App />;
}

const queryClient = createQueryClient(() => endSession(queryClient));
refetchOnWindowFocus();

export const appRoot = createRoot(document.getElementById("root") as HTMLElement);
appRoot.render(<DataProvider client={queryClient}><Root /></DataProvider>);
