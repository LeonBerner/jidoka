import React, { lazy, Suspense, useEffect, useMemo, useState } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/geist";
import "@fontsource-variable/geist-mono";
import { useQuery } from "@connectrpc/connect-query";
import { breadcrumbs, galleryHash, navPage, redirectFor, routeFromHash } from "@/routes";
import { AuthMethod, IdentityService, UserRole, type GetMeResponse } from "@/gen/jidoka/v1/identity_pb";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { RunnerService } from "@/gen/jidoka/v1/runners_pb";
import { SetupService } from "@/gen/jidoka/v1/setup_pb";
import { AppShell, BootSkeleton, scrollPageToTop } from "@/shell/app-shell";
import { CommandPalette } from "@/shell/command-palette";
import { HarnessesProvider, useLoadedHarnesses } from "@/shared/harnesses";
import { HomePage } from "@/features/home/home-page";
import { inboxItems, inboxRequest } from "@/shared/inbox";
import { AutomationsPage } from "@/features/automations/automations-page";
import { InsightsPage } from "@/features/insights/insights-page";
import { EvalsPage } from "@/features/evals/evals-page";
import { AgentsPage } from "@/features/factory/agents-page";
import { PipelinePage } from "@/features/factory/pipeline-page";
import { PipelinesPage } from "@/features/factory/pipelines-page";
import { JobPage } from "@/features/job/page";
import { JobsPage } from "@/features/jobs/jobs-page";
import { NewJobPage } from "@/features/new-job/new-job-page";
import { useLiveJobs } from "@/api/live";
import { createQueryClient, DataProvider, errorText, pollEvery, refetchOnWindowFocus, useEndSession, useWrite } from "@/api/query";
import { RunnersPage } from "@/features/runners/runners-page";
import { endSession, useSession } from "@/api/session";
import { setupProblems } from "@/shared/setup";
import { SettingsPage } from "@/features/settings/shell";
import { setupOf } from "@/features/settings/use-setup";
import { isNewJobShortcut, isPaletteShortcut } from "@/components/shortcuts";
import { SignIn } from "@/features/sign-in/sign-in";
import { useKeydown } from "@/components/use-keydown";
import "./styles.css";

const fleetPollMillis = 2000;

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
  const [route, setRoute] = useState(() => routeFromHash(followRedirect(role), role));
  const [paletteOpen, setPaletteOpen] = useState(false);

  const fleet = useQuery(RunnerService.method.listRunners, {}, { refetchInterval: pollEvery(fleetPollMillis) });
  const inbox = useQuery(JobService.method.listJobs, inboxRequest);
  const setup = useQuery(SetupService.method.getSetup, {}, { enabled: isAdmin, select: setupOf });
  const problems = useMemo(() => setupProblems(setup.data), [setup.data]);

  useEffect(() => {
    const update = () => {
      setRoute(routeFromHash(followRedirect(role), role));
      scrollPageToTop();
    };
    window.addEventListener("hashchange", update);
    return () => window.removeEventListener("hashchange", update);
  }, [role]);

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
    active={navPage(route)}
    crumbs={breadcrumbs(route, role)}
    role={role}
    inboxCount={items.length + problems.length}
    handle={handle}
    avatar={user?.avatarUrl}
    onOpenPalette={() => setPaletteOpen(true)}
    signOut={me.authMethod === AuthMethod.PROXY ? undefined : { busy: signOut.isPending, run: signOutNow }}
  >
    {route.view === "home" && <HomePage
      inbox={{ items, loaded: inbox.data !== undefined, error: errorText(inbox.error), retrying: inbox.isError && inbox.isFetching }}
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
