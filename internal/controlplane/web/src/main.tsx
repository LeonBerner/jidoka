import React, { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/ibm-plex-sans";
import "@fontsource/ibm-plex-mono/400.css";
import "@fontsource/ibm-plex-mono/500.css";
import { galleryHash, navPage, redirectFor, routeFromHash, settingsHref } from "@/routes";
import { createStatusLoader } from "@/status-loader";
import { AuthMethod, UserRole, type GetAuthStatusResponse, type GetMeResponse } from "@/gen/jidoka/v1/identity_pb";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import type { Runner, RunQueue } from "@/gen/jidoka/v1/runners_pb";
import type { Setup } from "@/gen/jidoka/v1/setup_pb";
import { described, describeError, identity, jobs as jobsClient, runners as runnersClient, setup as setupClient, SignedOutError } from "./client";
import { AppShell, BootSkeleton } from "./app-shell";
import { CommandPalette } from "./command-palette";
import { inboxItems, inboxRequest } from "./inbox";
import { InboxPage } from "./inbox-page";
import { AutomationsPage } from "./automations/automations-page";
import { DashboardPage } from "./dashboard/dashboard-page";
import { JobPage } from "./job/page";
import { JobsPage } from "./jobs/jobs-page";
import { NewJobPage } from "./new-job/new-job-page";
import { RunnersPage } from "./runners/runners-page";
import { settingsNeedAttention, shouldOpenSetup } from "./setup";
import { SettingsPage } from "./settings/shell";
import { clearSettingsCache } from "./settings/use-resource";
import { isNewJobShortcut, isPaletteShortcut } from "./shortcuts.js";
import { SignIn } from "./sign-in";
import "./styles.css";

const pollMillis = 2000;
const inboxPollMillis = 10000;

// Status is the fleet as the shell polls it: every runner, and the run queue.
type Status = { runners: Runner[]; queue: RunQueue | undefined };

// Session is whether the shell has asked who is signed in yet, and the answer.
type Session = { checked: boolean; signedIn: boolean; me: GetMeResponse | null };

// InboxState is the jobs the inbox is worked out from, and how loading them went.
type InboxState = { jobs: Job[]; loaded: boolean; error: string; retrying: boolean };

const emptyStatus: Status = { runners: [], queue: undefined };
const emptyInbox: InboxState = { jobs: [], loaded: false, error: "", retrying: false };
// Until the control plane says how to sign in, token sign-in is offered, so a
// failed check still leaves a way in.
const defaultAuthStatus: Pick<GetAuthStatusResponse, "methods"> = { methods: [AuthMethod.TOKEN] };

// followRedirect moves an old address, such as #/setup, to where it lives now,
// in place, so Back does not return to it. It returns the hash to show.
function followRedirect(role: UserRole = UserRole.ADMIN): string {
  const moved = redirectFor(window.location.hash, role);
  if (moved) window.history.replaceState(null, "", moved);
  return window.location.hash;
}

async function loadStatus(): Promise<Status> {
  try {
    const { runners, queue } = await runnersClient.listRunners({});
    return { runners, queue };
  } catch (failure) {
    throw failure instanceof SignedOutError ? failure : new Error(describeError(failure));
  }
}

function App() {
  const [session, setSession] = useState<Session>({ checked: false, signedIn: false, me: null });
  const [authStatus, setAuthStatus] = useState(defaultAuthStatus);
  const [status, setStatus] = useState<Status>(emptyStatus);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState("");
  const [bootError, setBootError] = useState("");
  const role = session.me?.role ?? UserRole.ADMIN;
  const isAdmin = role === UserRole.ADMIN;
  const [route, setRoute] = useState(() => routeFromHash(followRedirect(UserRole.ADMIN), UserRole.ADMIN));
  const [setup, setSetup] = useState<Setup | null>(null);
  const [signingOut, setSigningOut] = useState(false);
  const [inbox, setInbox] = useState<InboxState>(emptyInbox);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const signedOut = useCallback(() => {
    clearSettingsCache();
    setSetup(null);
    setSession({ checked: true, signedIn: false, me: null });
    setStatus(emptyStatus);
    setLoaded(false);
    setInbox(emptyInbox);
    setPaletteOpen(false);
    setBootError("");
  }, []);
  const loader = useRef<ReturnType<typeof createStatusLoader<Status>> | null>(null);
  if (!loader.current) loader.current = createStatusLoader({
    request: loadStatus,
    apply: result => {
      if (result.kind === "success") {
        setStatus(result.status);
        setError("");
        setLoaded(true);
      } else if (result.message === new SignedOutError().message) signedOut();
      else setError(result.message);
    },
  });

  // The inbox is loaded here, not by its page, so the nav count, the Inbox page
  // and the palette's gates always agree.
  const inboxLoader = useRef<ReturnType<typeof createStatusLoader<Job[]>> | null>(null);
  if (!inboxLoader.current) inboxLoader.current = createStatusLoader({
    request: async () => (await described(jobsClient.listJobs(inboxRequest))).jobs,
    apply: result => {
      if (result.kind === "success") setInbox({ jobs: result.status, loaded: true, error: "", retrying: false });
      else if (result.message === new SignedOutError().message) signedOut();
      else setInbox(current => ({ ...current, error: result.message, retrying: false }));
    },
  });
  const refreshInbox = useCallback(() => {
    setInbox(current => (current.error ? { ...current, retrying: true } : current));
    return inboxLoader.current?.refresh();
  }, []);

  const checkSession = useCallback(async () => {
    setBootError("");
    try {
      const found = await identity.getAuthStatus({});
      setAuthStatus({ methods: found.methods });
      if (!found.authenticated) {
        signedOut();
        return;
      }
      const me = await identity.getMe({});
      const nextRole = me.role;
      setSession({ checked: true, signedIn: true, me });
      setRoute(routeFromHash(followRedirect(nextRole), nextRole));
    } catch (failure) {
      if (failure instanceof SignedOutError) signedOut();
      else { setSession({ checked: true, signedIn: false, me: null }); setBootError(describeError(failure)); }
    }
  }, [signedOut]);
  useEffect(() => { checkSession(); }, [checkSession]);

  useEffect(() => {
    const update = () => {
      setRoute(routeFromHash(followRedirect(role), role));
      document.documentElement.scrollTop = 0;
    };
    window.addEventListener("hashchange", update);
    return () => window.removeEventListener("hashchange", update);
  }, [role]);

  useEffect(() => {
    if (!session.signedIn || role === UserRole.VIEWER) return undefined;
    const onKeyDown = (event: KeyboardEvent) => {
      if (!isNewJobShortcut(event, document)) return;
      if (window.location.hash === "#/new") return;
      event.preventDefault();
      window.location.hash = "#/new";
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [session.signedIn, role]);

  useEffect(() => {
    if (!session.signedIn) return undefined;
    const onKeyDown = (event: KeyboardEvent) => {
      if (!isPaletteShortcut(event)) return;
      event.preventDefault();
      setPaletteOpen(open => !open);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [session.signedIn]);

  useEffect(() => {
    if (!session.signedIn) return undefined;
    let stopped = false;
    let timer: number | undefined;
    const load = async () => {
      await inboxLoader.current?.refresh();
      if (!stopped) timer = window.setTimeout(load, inboxPollMillis);
    };
    load();
    return () => { stopped = true; inboxLoader.current?.cancel(); window.clearTimeout(timer); };
  }, [session.signedIn]);

  useEffect(() => {
    if (!session.signedIn) return undefined;
    let stopped = false;
    let timer: number | undefined;
    const load = async () => {
      await loader.current?.refresh();
      if (!stopped) timer = window.setTimeout(load, pollMillis);
    };
    load();
    return () => { stopped = true; loader.current?.cancel(); window.clearTimeout(timer); };
  }, [session.signedIn]);

  // A new install opens on the setup checklist until every required step is done.
  // Only admins can read the setup.
  useEffect(() => {
    if (!session.signedIn || !isAdmin) return;
    let cancelled = false;
    setupClient.getSetup({}).then(({ setup: found }) => {
      if (cancelled || !found) return;
      setSetup(found);
      if (shouldOpenSetup(found, window.location.hash)) window.location.hash = settingsHref("overview");
    }).catch(() => {});
    return () => { cancelled = true; };
  }, [session.signedIn, isAdmin]);

  async function signOut() {
    if (signingOut) return;
    setSigningOut(true);
    try {
      await identity.signOut({}).catch(() => {});
      signedOut();
    } finally {
      setSigningOut(false);
    }
  }

  const items = useMemo(() => inboxItems(inbox.jobs, { me: session.me, role }), [inbox.jobs, session.me, role]);

  if (!session.checked) return <BootSkeleton />;
  if (!session.signedIn) return <SignIn authStatus={authStatus} error={bootError} onRetry={checkSession} onSignedIn={checkSession} />;
  const who = session.me?.identity;
  const user = who?.case === "user" ? who.value : undefined;
  const handle = user ? `@${user.githubLogin}` : who?.case === "tokenName" ? who.value : undefined;

  return <AppShell
    active={navPage(route)}
    role={role}
    inboxCount={items.length}
    settingsAttention={isAdmin && settingsNeedAttention(setup)}
    handle={handle}
    avatar={user?.avatarUrl}
    onOpenPalette={() => setPaletteOpen(true)}
    signOut={{ busy: signingOut, run: signOut }}
  >
    {route.view === "inbox" && <InboxPage inbox={{ ...inbox, items }} role={role} onRefresh={refreshInbox} onSignedOut={signedOut} />}
    {route.view === "jobs" && <JobsPage runners={status.runners} role={role} onSignedOut={signedOut} />}
    {route.view === "automations" && <AutomationsPage runners={status.runners} role={role} onSignedOut={signedOut} />}
    {route.view === "new" && role !== UserRole.VIEWER && <NewJobPage role={role} onSignedOut={signedOut} />}
    {route.view === "job" && <JobPage key={route.jobID} jobID={route.jobID} role={role} onSignedOut={signedOut} />}
    {route.view === "dashboard" && <DashboardPage role={role} onSignedOut={signedOut} />}
    {route.view === "settings" && <SettingsPage page={route.page ?? ""} setup={setup} me={session.me ?? undefined} role={role} onSignedOut={signedOut} onSetupChange={setSetup} />}
    {route.view === "runners" && <RunnersPage runners={status.runners} queue={status.queue} loaded={loaded} error={error} role={role} onChange={() => loader.current?.refresh()} onSignedOut={signedOut} />}
    <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} role={role} inbox={items} onDecided={refreshInbox} onSignedOut={signedOut} />
  </AppShell>;
}

const Gallery = lazy(() => import("./gallery.jsx"));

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

export const appRoot = createRoot(document.getElementById("root") as HTMLElement);
appRoot.render(<Root />);
