import React, { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/ibm-plex-sans";
import "@fontsource/ibm-plex-mono/400.css";
import "@fontsource/ibm-plex-mono/500.css";
import { useQuery } from "@connectrpc/connect-query";
import { galleryHash, navPage, redirectFor, routeFromHash, settingsHref } from "@/routes";
import { IdentityService, UserRole, type GetMeResponse } from "@/gen/jidoka/v1/identity_pb";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { RunnerService } from "@/gen/jidoka/v1/runners_pb";
import { SetupService } from "@/gen/jidoka/v1/setup_pb";
import { AppShell, BootSkeleton } from "./app-shell";
import { CommandPalette } from "./command-palette";
import { inboxItems, inboxRequest } from "./inbox";
import { InboxPage } from "./inbox-page";
import { AutomationsPage } from "./automations/automations-page";
import { DashboardPage } from "./dashboard/dashboard-page";
import { JobPage } from "./job/page";
import { JobsPage } from "./jobs/jobs-page";
import { NewJobPage } from "./new-job/new-job-page";
import { createQueryClient, DataProvider, errorText, pollEvery, refetchOnWindowFocus, useEndSession, useWrite } from "./query";
import { RunnersPage } from "./runners/runners-page";
import { endSession, useSession } from "./session";
import { settingsNeedAttention, shouldOpenSetup } from "./setup";
import { SettingsPage } from "./settings/shell";
import { setupOf } from "./settings/use-setup";
import { isNewJobShortcut, isPaletteShortcut } from "./shortcuts";
import { SignIn } from "./sign-in";
import "./styles.css";

// How often the fleet and the inbox are asked for again while the app is open.
const fleetPollMillis = 2000;
const inboxPollMillis = 10_000;

// followRedirect moves an old address, such as #/setup, to where it lives now,
// in place, so Back does not return to it. It returns the hash to show.
function followRedirect(role: UserRole): string {
  const moved = redirectFor(window.location.hash, role);
  if (moved) window.history.replaceState(null, "", moved);
  return window.location.hash;
}

// Workspace is the app for a person who is signed in: the shell, the page the
// address names, and the palette. What the shell shows beside them, the fleet,
// the inbox and the setup, is read here, so the nav count, the Inbox page and
// the palette's gates always agree. It ends with the session, so nothing a
// person did there outlives their sign-out.
function Workspace({ me }: { me: GetMeResponse }) {
  const signedOut = useEndSession();
  const role = me.role;
  const isAdmin = role === UserRole.ADMIN;
  const [route, setRoute] = useState(() => routeFromHash(followRedirect(role), role));
  const [paletteOpen, setPaletteOpen] = useState(false);

  const fleet = useQuery(RunnerService.method.listRunners, {}, { refetchInterval: pollEvery(fleetPollMillis) });
  const inbox = useQuery(JobService.method.listJobs, inboxRequest, { refetchInterval: pollEvery(inboxPollMillis) });
  // Only admins can read the setup. A new install opens on its checklist until
  // every required step is done, and a failed read is left to Settings to say.
  const setup = useQuery(SetupService.method.getSetup, {}, { enabled: isAdmin, select: setupOf });
  const found = setup.data;
  const opened = useRef(false);
  useEffect(() => {
    if (!found || opened.current) return;
    opened.current = true;
    if (shouldOpenSetup(found, window.location.hash)) window.location.hash = settingsHref("overview");
  }, [found]);

  useEffect(() => {
    const update = () => {
      setRoute(routeFromHash(followRedirect(role), role));
      document.documentElement.scrollTop = 0;
    };
    window.addEventListener("hashchange", update);
    return () => window.removeEventListener("hashchange", update);
  }, [role]);

  useEffect(() => {
    if (role === UserRole.VIEWER) return undefined;
    const onKeyDown = (event: KeyboardEvent) => {
      if (!isNewJobShortcut(event, document)) return;
      if (window.location.hash === "#/new") return;
      event.preventDefault();
      window.location.hash = "#/new";
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [role]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!isPaletteShortcut(event)) return;
      event.preventDefault();
      setPaletteOpen(open => !open);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const signOut = useWrite(IdentityService.method.signOut, { invalidates: [] });
  async function signOutNow() {
    if (signOut.isPending) return;
    await signOut.mutateAsync({}).catch(() => {});
    signedOut();
  }

  const items = useMemo(() => inboxItems(inbox.data?.jobs, { me, role }), [inbox.data, me, role]);
  const runners = fleet.data?.runners ?? [];
  const who = me.identity;
  const user = who.case === "user" ? who.value : undefined;
  const handle = user ? `@${user.githubLogin}` : who.case === "tokenName" ? who.value : undefined;

  return <AppShell
    active={navPage(route)}
    role={role}
    inboxCount={items.length}
    settingsAttention={isAdmin && settingsNeedAttention(found)}
    handle={handle}
    avatar={user?.avatarUrl}
    onOpenPalette={() => setPaletteOpen(true)}
    signOut={{ busy: signOut.isPending, run: signOutNow }}
  >
    {route.view === "inbox" && <InboxPage
      inbox={{ items, loaded: inbox.data !== undefined, error: errorText(inbox.error), retrying: inbox.isError && inbox.isFetching }}
      role={role}
      onRefresh={() => inbox.refetch()}
    />}
    {route.view === "jobs" && <JobsPage runners={runners} role={role} onSignedOut={signedOut} />}
    {route.view === "automations" && <AutomationsPage runners={runners} role={role} onSignedOut={signedOut} />}
    {route.view === "new" && role !== UserRole.VIEWER && <NewJobPage role={role} onSignedOut={signedOut} />}
    {route.view === "job" && <JobPage key={route.jobID} jobID={route.jobID} role={role} onSignedOut={signedOut} />}
    {route.view === "dashboard" && <DashboardPage role={role} onSignedOut={signedOut} />}
    {route.view === "settings" && <SettingsPage page={route.page ?? ""} me={me} role={role} />}
    {route.view === "runners" && <RunnersPage runners={runners} queue={fleet.data?.queue} loaded={fleet.data !== undefined} error={errorText(fleet.error)} role={role} onRetry={() => fleet.refetch()} />}
    <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} role={role} inbox={items} />
  </AppShell>;
}

// App asks who is signed in, and shows the sign-in screen until a person is.
function App() {
  const { checking, me, methods, error, retry } = useSession();
  if (checking) return <BootSkeleton />;
  if (!me) return <SignIn authStatus={{ methods }} error={error} onRetry={retry} onSignedIn={retry} />;
  return <Workspace me={me} />;
}

const Gallery = lazy(() => import("./gallery"));

// Root shows the primitives gallery at its hidden address, and the app
// everywhere else. The gallery needs no sign-in and loads only when asked for.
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

// One cache for the app's run. A call the control plane refuses for lack of a
// sign-in ends the session wherever it was made.
const queryClient = createQueryClient(() => endSession(queryClient));
refetchOnWindowFocus();

export const appRoot = createRoot(document.getElementById("root") as HTMLElement);
appRoot.render(<DataProvider client={queryClient}><Root /></DataProvider>);
