import { useEffect, useRef, useState, type ChangeEvent, type FormEvent } from "react";
import { useMutation } from "@connectrpc/connect-query";
import { LoaderCircle } from "lucide-react";
import { Brand } from "@/components/ui/brand";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Field } from "@/components/ui/field";
import { Figure } from "@/components/ui/figure";
import { Input } from "@/components/ui/input";
import { Panel, PanelSection } from "@/components/ui/panel";
import { Skeleton } from "@/components/ui/skeleton";
import { AuthMethod, IdentityService, UserRole, type GetAuthStatusResponse } from "@/gen/jidoka/v1/identity_pb";
import { describeError, SignedOutError } from "./client";
import { answersSignedOut } from "./query";

// oauthErrorMessages turns the reason the server sends back from GitHub
// (oauth_http.go) into what happened and what to do next.
export const oauthErrorMessages: Record<string, string> = {
  disabled: "Your Jidoka account is turned off. Ask an admin to turn it back on, then sign in again.",
  not_invited: "Your GitHub account is not invited to this Jidoka. Ask an admin for an invite link, open it, then continue with GitHub.",
  oauth_denied: "GitHub sign-in was cancelled. Continue with GitHub to try again.",
  oauth_failed: "GitHub couldn’t finish signing you in. Continue with GitHub to try again. If it fails again, ask an admin to check the GitHub OAuth app.",
};

export const invalidTokenMessage = "That token is not valid. Check it, or create one with jidoka token create <name>.";
export const invalidInviteMessage = "This invite link is invalid or has expired. Ask an admin for a new one.";

function parseHashError(hash: string): string {
  const queryIndex = hash.indexOf("?");
  if (queryIndex < 0) return "";
  const params = new URLSearchParams(hash.slice(queryIndex + 1));
  const code = params.get("error") || "";
  return oauthErrorMessages[code] || "";
}

function parseInviteSecret(hash: string): string {
  if (!hash.startsWith("#/invite#")) return "";
  return hash.slice("#/invite#".length).trim();
}

function buildOAuthStartURL(startUrl: string | undefined, hash: string): string {
  const base = startUrl || "/auth/github/start";
  if (!hash || hash.startsWith("#/sign-in") || hash.startsWith("#/invite")) return base;
  const sep = base.includes("?") ? "&" : "?";
  return `${base}${sep}return_to=${encodeURIComponent("/" + hash)}`;
}

type SignInProps = {
  // How a person can sign in on this instance, as GetAuthStatus says.
  authStatus?: Pick<GetAuthStatusResponse, "methods">;
  // Why the control plane refuses the person the proxy in front named. While
  // the proxy names someone, only that person can be signed in, so a token
  // would not help and its form is hidden. GitHub stays, since accepting an
  // invite with it can make them a member.
  proxyRefusal?: string;
  // A failure to ask the control plane who is signed in, shown with a retry.
  error?: string;
  onRetry?: () => unknown;
  onSignedIn: () => unknown;
};

// SignIn is the first screen a new person sees: what Jidoka is beside the way
// in. On a desk the two sit side by side, centred in the window; on a phone
// the identity comes first, from the top.
export function SignIn({ authStatus = { methods: [] }, proxyRefusal = "", error: initialError = "", onRetry, onSignedIn }: SignInProps) {
  const [token, setToken] = useState("");
  const [error, setError] = useState(() => parseHashError(window.location.hash) || initialError);
  const [showingBootError, setShowingBootError] = useState(() => !parseHashError(window.location.hash) && Boolean(initialError));
  const [retrying, setRetrying] = useState(false);
  // Both calls take a secret the person holds, and answer to it: an invite
  // that is no good, or a token that is no good, is a refusal to sign in, which
  // here is the answer and not a sign-out.
  const prepare = useMutation(IdentityService.method.prepareInvite, { meta: answersSignedOut });
  const signIn = useMutation(IdentityService.method.signIn, { meta: answersSignedOut });
  const invite = prepare.data;
  const preparingInvite = prepare.isPending;
  const pending = signIn.isPending;

  const githubEnabled = authStatus.methods.includes(AuthMethod.GITHUB);
  const tokenEnabled = authStatus.methods.includes(AuthMethod.TOKEN) && !proxyRefusal;

  // Re-sync the banner only when the boot error prop itself changes. Local
  // errors (token or invite failures) clear showingBootError and must not be
  // overwritten by a boot error the user has already moved past.
  const lastInitialError = useRef(initialError);
  useEffect(() => {
    if (lastInitialError.current === initialError) return;
    lastInitialError.current = initialError;
    if (initialError) {
      setError(initialError);
      setShowingBootError(true);
    } else if (showingBootError) {
      setError("");
      setShowingBootError(false);
    }
  }, [initialError]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    const secret = parseInviteSecret(window.location.hash);
    if (!secret) return;
    // Strip the secret from browser history immediately so it cannot linger.
    window.history.replaceState(null, "", "#/sign-in");
    setShowingBootError(false);
    setError("");
    prepare.mutate({ token: secret }, {
      onError: failure => setError(failure instanceof SignedOutError ? invalidInviteMessage : describeError(failure) || invalidInviteMessage),
    });
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  async function retry() {
    if (!onRetry) return;
    setRetrying(true);
    try {
      await onRetry();
    } finally {
      setRetrying(false);
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    setShowingBootError(false);
    setError("");
    try {
      await signIn.mutateAsync({ token: token.trim() });
      onSignedIn();
    } catch (failure) {
      setError(failure instanceof SignedOutError ? invalidTokenMessage : describeError(failure));
    }
  }

  const startHref = buildOAuthStartURL(invite?.startUrl, window.location.hash);
  // A boot error means the methods are not known yet, so the panel shows the
  // error and Retry rather than claiming no method is on.
  const noMethod = !githubEnabled && !tokenEnabled && !showingBootError && !proxyRefusal;

  return <main data-sign-in className="flex min-h-dvh items-start justify-center bg-background-body px-4 py-8 md:items-center md:px-8">
    <div className="grid w-full max-w-4xl items-center gap-8 md:grid-cols-2 md:gap-12">
      <Identity />
      <Panel title="Sign in" className="w-full">
        {proxyRefusal && <PanelSection>
          <ErrorBanner message={proxyRefusal} onRetry={onRetry ? retry : undefined} retrying={retrying} />
        </PanelSection>}
        {error && <PanelSection>
          <ErrorBanner message={error} onRetry={showingBootError && onRetry ? retry : undefined} retrying={retrying} />
        </PanelSection>}
        {preparingInvite && <InviteSkeleton />}
        {!preparingInvite && noMethod && <NoMethod />}
        {!preparingInvite && githubEnabled && <PanelSection>
          {invite && <p role="status" className="text-base text-pretty text-text-primary">
            You’re invited as <strong className="font-semibold">{UserRole[invite.role]?.toLowerCase()}</strong>. Continue with GitHub to accept.
          </p>}
          <Button asChild variant="primary" size="lg" className="w-full">
            <a href={startHref}>Continue with GitHub</a>
          </Button>
        </PanelSection>}
        {!preparingInvite && tokenEnabled && <PanelSection>
          <form onSubmit={submit} className="flex flex-col gap-3">
            {githubEnabled && <p className="text-sm text-text-secondary">Or sign in with a token</p>}
            <Field label="Token" hint={<>Create one with <Code>jidoka token create &lt;name&gt;</Code></>}>
              <Input id="token" type="password" autoComplete="current-password" autoFocus={!githubEnabled} value={token} onChange={(event: ChangeEvent<HTMLInputElement>) => setToken(event.target.value)} disabled={pending} />
            </Field>
            <Button type="submit" variant={githubEnabled ? "secondary" : "primary"} size={githubEnabled ? "md" : "lg"} className="w-full" disabled={pending || !token.trim()} aria-busy={pending || undefined}>
              {pending && <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />}
              {pending ? "Signing in" : "Sign in with token"}
            </Button>
          </form>
        </PanelSection>}
      </Panel>
    </div>
  </main>;
}

// Identity says whose door this is: the mark, the name and what Jidoka does,
// over the padlock that signing in opens.
function Identity() {
  return <div className="flex flex-col items-start gap-4">
    <Figure name="sign-in" ground="body" className="w-32 md:w-44" />
    <Brand />
    <div className="flex flex-col gap-2">
      <h1 className="text-lg font-medium text-balance text-text-primary">A job runner for coding agents</h1>
      <p className="max-w-(--size-prose) text-base text-pretty text-text-secondary">See what each job is running and what is waiting on a person.</p>
    </div>
  </div>;
}

// InviteSkeleton holds the GitHub action's place while the invite link is
// checked: the invitation line, then the button.
function InviteSkeleton() {
  return <PanelSection role="status" aria-busy="true">
    <span className="sr-only">Checking your invite link</span>
    <Skeleton className="w-2/3" />
    <Skeleton className="h-(--size-element-lg)" />
  </PanelSection>;
}

// NoMethod is the empty state: the control plane answers, but has every way
// in turned off, so only its config can let anyone in.
function NoMethod() {
  return <PanelSection>
    <p className="text-base font-medium text-text-primary">No way to sign in is turned on</p>
    <p className="text-sm text-pretty text-text-secondary">
      An admin turns one on in the control plane’s config: <Code>auth.github.enabled</Code> for GitHub, or <Code>auth.disable_token_signin: false</Code> for tokens. Reload this page once it restarts.
    </p>
  </PanelSection>;
}
