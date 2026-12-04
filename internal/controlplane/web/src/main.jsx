import React, { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/inter";
import "@fontsource-variable/ibm-plex-sans";
import "@fontsource/ibm-plex-mono/400.css";
import "@fontsource/ibm-plex-mono/500.css";
import { galleryHash, navPage, redirectFor, routeFromHash, settingsHref } from "@/routes";
import { createStatusLoader } from "@/status-loader";
import { api, SignedOutError } from "./api.js";
import { AppShell, BootSkeleton } from "./app-shell.jsx";
import { CommandPalette } from "./command-palette.jsx";
import { inboxItems, inboxPath } from "./inbox.js";
import { InboxPage } from "./inbox-page.jsx";
import { AutomationsPage } from "./automations-view.jsx";
import { DashboardPage } from "./dashboard/dashboard-page.jsx";
import { JobPage } from "./job/page.jsx";
import { JobsPage } from "./jobs/jobs-page.jsx";
import { NewJobPage } from "./new-job/new-job-page.jsx";
import { RunnersPage } from "./runners.jsx";
import { settingsNeedAttention, shouldOpenSetup } from "./setup.js";
import { settingsPageOnTokens } from "./settings.js";
import { SettingsPage } from "./settings/shell.jsx";
import { clearSettingsCache } from "./settings/use-resource.js";
import { isNewJobShortcut, isPaletteShortcut } from "./shortcuts.js";
import { SignIn } from "./sign-in.jsx";
import "./styles.css";

const pollMillis = 2000;
const inboxPollMillis = 10000;
const emptyStatus = { runners: [], queue: null };
const emptyInbox = { tickets: [], loaded: false, error: "", retrying: false };
const defaultAuthStatus = { methods: [], token_signin_enabled: true };

// followRedirect moves an old address, such as #/setup, to where it lives now,
// in place, so Back does not return to it. It returns the hash to show.
function followRedirect(role = "admin") {
  const moved = redirectFor(window.location.hash, role);
  if (moved) window.history.replaceState(null, "", moved);
  return window.location.hash;
}

async function loadStatus() {
  const runners = await api("/api/v1/runners");
  return { runners: runners.runners, queue: runners.queue };
}

function App() {
  const [session, setSession] = useState({ checked: false, signedIn: false, me: null });
  const [authStatus, setAuthStatus] = useState(defaultAuthStatus);
  const [status, setStatus] = useState(emptyStatus);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState("");
  const [bootError, setBootError] = useState("");
  const role = session.me?.role || "admin";
  const isAdmin = role === "admin";
  const [route, setRoute] = useState(() => routeFromHash(followRedirect("admin"), "admin"));
  const [setup, setSetup] = useState(null);
  const [signingOut, setSigningOut] = useState(false);
  const [inbox, setInbox] = useState(emptyInbox);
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
  const loader = useRef(null);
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
  const inboxLoader = useRef(null);
  if (!inboxLoader.current) inboxLoader.current = createStatusLoader({
    request: () => api(inboxPath),
    apply: result => {
      if (result.kind === "success") setInbox({ tickets: result.status?.tickets || [], loaded: true, error: "", retrying: false });
      else if (result.message === new SignedOutError().message) signedOut();
      else setInbox(current => ({ ...current, error: result.message, retrying: false }));
    },
  });
  const refreshInbox = useCallback(() => {
    setInbox(current => (current.error ? { ...current, retrying: true } : current));
    return inboxLoader.current.refresh();
  }, []);

  const checkSession = useCallback(async () => {
    setBootError("");
    try {
      const found = await api("/api/v1/auth/status");
      setAuthStatus({
        methods: Array.isArray(found.methods) ? found.methods : [],
        token_signin_enabled: Boolean(found.token_signin_enabled),
      });
      if (!found.authenticated) {
        signedOut();
        return;
      }
      const me = await api("/api/v1/me");
      const nextRole = me?.role || "admin";
      setSession({ checked: true, signedIn: true, me });
      setRoute(routeFromHash(followRedirect(nextRole), nextRole));
    } catch (failure) {
      if (failure instanceof SignedOutError) signedOut();
      else { setSession({ checked: true, signedIn: false, me: null }); setBootError(failure.message); }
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
    if (!session.signedIn || role === "viewer") return undefined;
    const onKeyDown = event => {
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
    const onKeyDown = event => {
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
    let timer;
    const load = async () => {
      await inboxLoader.current.refresh();
      if (!stopped) timer = window.setTimeout(load, inboxPollMillis);
    };
    load();
    return () => { stopped = true; inboxLoader.current.cancel(); window.clearTimeout(timer); };
  }, [session.signedIn]);

  useEffect(() => {
    if (!session.signedIn) return undefined;
    let stopped = false;
    let timer;
    const load = async () => {
      await loader.current.refresh();
      if (!stopped) timer = window.setTimeout(load, pollMillis);
    };
    load();
    return () => { stopped = true; loader.current.cancel(); window.clearTimeout(timer); };
  }, [session.signedIn]);

  // A new install opens on the setup checklist until every required step is done.
  // Only admins can read /api/v1/setup.
  useEffect(() => {
    if (!session.signedIn || !isAdmin) return;
    let cancelled = false;
    api("/api/v1/setup").then(found => {
      if (cancelled) return;
      setSetup(found);
      if (shouldOpenSetup(found, window.location.hash)) window.location.hash = settingsHref("overview");
    }).catch(() => {});
    return () => { cancelled = true; };
  }, [session.signedIn, isAdmin]);

  async function signOut() {
    if (signingOut) return;
    setSigningOut(true);
    try {
      await api("/api/v1/session", { method: "DELETE" }).catch(() => {});
      signedOut();
    } finally {
      setSigningOut(false);
    }
  }

  const items = useMemo(() => inboxItems(inbox.tickets, { me: session.me, role }), [inbox.tickets, session.me, role]);

  if (!session.checked) return <BootSkeleton />;
  if (!session.signedIn) return <SignIn authStatus={authStatus} error={bootError} onRetry={checkSession} onSignedIn={checkSession} />;
  const user = session.me?.user;
  const handle = user ? `@${user.github_login}` : session.me?.token_name;

  return <AppShell
    active={navPage(route)}
    role={role}
    inboxCount={items.length}
    settingsAttention={isAdmin && settingsNeedAttention(setup)}
    handle={handle}
    avatar={user?.avatar_url}
    onOpenPalette={() => setPaletteOpen(true)}
    signOut={{ busy: signingOut, run: signOut }}
    tokens={route.view === "inbox" || route.view === "jobs" || route.view === "dashboard" || route.view === "job" || route.view === "new" || (route.view === "settings" && settingsPageOnTokens(route.page, role))}
  >
    {route.view === "inbox" && <InboxPage inbox={{ ...inbox, items }} role={role} onRefresh={refreshInbox} onSignedOut={signedOut} />}
    {route.view === "jobs" && <JobsPage runners={status.runners} role={role} onSignedOut={signedOut} />}
    {route.view === "automations" && <AutomationsPage runners={status.runners} role={role} onSignedOut={signedOut} />}
    {route.view === "new" && role !== "viewer" && <NewJobPage role={role} onSignedOut={signedOut} />}
    {route.view === "job" && <JobPage key={route.jobID} jobID={route.jobID} role={role} onSignedOut={signedOut} />}
    {route.view === "dashboard" && <DashboardPage role={role} onSignedOut={signedOut} />}
    {route.view === "settings" && <SettingsPage page={route.page} setup={setup} me={session.me} role={role} onSignedOut={signedOut} onSetupChange={setSetup} />}
    {route.view === "runners" && <RunnersPage runners={status.runners} queue={status.queue} loaded={loaded} error={error} role={role} onChange={() => loader.current.refresh()} onSignedOut={signedOut} />}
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

export const appRoot = createRoot(document.getElementById("root"));
appRoot.render(<Root />);
