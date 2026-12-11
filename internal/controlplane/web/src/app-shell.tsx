import type { ReactNode } from "react";
import { Bot, CalendarClock, ChartColumn, FlaskConical, Hand, House, LoaderCircle, LogOut, Rows3, Search, Server, Settings2, Workflow, type LucideIcon } from "lucide-react";
import { Brand } from "@/components/ui/brand";
import { Skeleton } from "@/components/ui/skeleton";
import { Tooltip } from "@/components/ui/tooltip";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { cn, focusRing, pressable } from "@/lib/utils";
import { navHref, navigation, phoneBarPages, settingsHref, type NavGroup, type NavPage } from "./routes";
import { shortcutKeys } from "./shortcuts";

const icons: Record<NavPage, LucideIcon> = {
  home: House,
  jobs: Rows3,
  pipelines: Workflow,
  agents: Bot,
  automations: CalendarClock,
  evals: FlaskConical,
  runners: Server,
  insights: ChartColumn,
  settings: Settings2,
};
const groups = [...new Set<NavGroup>(navigation.map(item => item.group))].filter(group => group !== "settings");
const byPage = Object.fromEntries(navigation.map(item => [item.page, item])) as Record<NavPage, (typeof navigation)[number]>;

const sidebarItem = cn(
  "flex h-(--size-element-md) w-full items-center gap-2 rounded-element px-2 text-left text-base text-text-secondary",
  "hover:bg-background-hover hover:text-text-primary aria-[current=page]:bg-background-hover aria-[current=page]:font-medium aria-[current=page]:text-text-primary",
  "[&_svg]:size-(--size-icon-md) [&_svg]:shrink-0",
  pressable,
  focusRing,
);

const iconLink = cn(
  "inline-flex size-(--size-hit-target) shrink-0 items-center justify-center rounded-element text-text-secondary",
  "hover:bg-background-hover hover:text-text-primary aria-[current=page]:text-text-primary disabled:cursor-not-allowed disabled:text-text-tertiary",
  "[&_svg]:size-(--size-icon-md)",
  pressable,
  focusRing,
);

// SignOut is the sign-out button's state: whether a sign-out is under way, and
// what runs it.
type SignOut = { busy: boolean; run: () => void };

// ShellProps is what the shell's sidebar and bars read. A bar takes only the
// ones it draws.
type ShellProps = {
  active: NavPage;
  role: UserRole;
  inboxCount: number;
  settingsAttention: boolean;
  handle?: string;
  avatar?: string;
  onOpenPalette: () => void;
  signOut: SignOut;
};

// Kbd is a key, as the palette and its trigger show them.
export function Kbd({ children }: { children?: ReactNode }) {
  return <kbd className="inline-flex h-5 min-w-5 items-center justify-center rounded-inner border border-border-subtle bg-background-body px-1 font-sans text-xs text-text-secondary">{children}</kbd>;
}

// InboxCount is how many things wait on the person: a number in the attention
// colours beside the word Home, whose link says what it counts.
function InboxCount({ count, className }: { count: number; className?: string }) {
  if (!count) return null;
  return <span data-inbox-count aria-hidden="true" className={cn("inline-flex h-4 min-w-4 items-center justify-center rounded-inner bg-(--status-attention-tint) px-1 text-xs font-medium tabular-nums text-(--status-attention-fg)", className)}>{count}</span>;
}

function navLabel(page: NavPage, inboxCount: number): string | undefined {
  const { label } = byPage[page];
  if (page !== "home" || !inboxCount) return undefined;
  return `${label}, ${inboxCount} waiting on you`;
}

function SettingsAttention() {
  return <Hand data-settings-attention className="ml-auto text-(--status-attention-fg)" aria-label="Settings need attention" role="img" />;
}

// Sidebar is the desktop shell: the mark, the palette, the pages in their
// groups, then who is signed in, Settings and Sign out.
function Sidebar({ active, role, inboxCount, settingsAttention, handle, avatar, onOpenPalette, signOut }: ShellProps) {
  const keys = shortcutKeys("palette");
  return <aside className="hidden h-dvh w-56 md:sticky md:top-0 shrink-0 flex-col gap-4 border-r border-border-subtle bg-background-sunken px-3 py-4 md:flex">
    <Brand className="px-2" />
    <button type="button" onClick={onOpenPalette} aria-keyshortcuts="Meta+K Control+K" className={cn(sidebarItem, "border border-border-subtle bg-background-body")}>
      <Search aria-hidden="true" />
      <span className="flex-1">Search</span>
      <span className="flex gap-1" aria-hidden="true">{keys.map(key => <Kbd key={key}>{key}</Kbd>)}</span>
    </button>
    <nav aria-label="Primary" className="flex flex-1 flex-col gap-4">
      {groups.map(group => <ul key={group} className="flex flex-col gap-1">
        {navigation.filter(item => item.group === group).map(({ page, label }) => {
          const Icon = icons[page];
          return <li key={page}>
            <a href={navHref(page, role)} aria-current={active === page ? "page" : undefined} aria-label={navLabel(page, inboxCount)} className={sidebarItem}>
              <Icon aria-hidden="true" />
              <span className="flex-1">{label}</span>
              {page === "home" && <InboxCount count={inboxCount} />}
            </a>
          </li>;
        })}
      </ul>)}
      <ul className="mt-auto flex flex-col gap-1">
        <li>
          <a href={navHref("settings", role)} aria-current={active === "settings" ? "page" : undefined} className={sidebarItem}>
            <Settings2 aria-hidden="true" />
            <span>Settings</span>
            {settingsAttention && <SettingsAttention />}
          </a>
        </li>
      </ul>
    </nav>
    <div className="flex flex-col gap-1 border-t border-border-subtle pt-3">
      {handle && <a href={settingsHref("account")} data-sidebar-user className={cn(sidebarItem, "h-(--size-row-default)")}>
        {avatar ? <img className="size-5 shrink-0 rounded-inner object-cover" src={avatar} alt="" width="20" height="20" /> : null}
        <span className="min-w-0 flex-1 truncate font-medium text-text-primary">{handle}</span>
        <span className="text-xs text-text-tertiary">{UserRole[role]?.toLowerCase()}</span>
      </a>}
      <SignOutButton className={sidebarItem} signOut={signOut} withLabel />
    </div>
  </aside>;
}

function SignOutButton({ className, signOut, withLabel = false }: { className: string; signOut: SignOut; withLabel?: boolean }) {
  const { busy, run } = signOut;
  const label = busy ? "Signing out" : "Sign out";
  const button = <button type="button" className={className} onClick={run} disabled={busy} aria-busy={busy || undefined} aria-label={withLabel ? undefined : label}>
    {busy ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <LogOut aria-hidden="true" />}
    {withLabel && <span>{label}</span>}
  </button>;
  return withLabel ? button : <Tooltip content={label}>{button}</Tooltip>;
}

// PhoneTopBar holds what a phone's bottom bar has no room for: the palette,
// Settings and Sign out.
function PhoneTopBar({ active, role, settingsAttention, onOpenPalette, signOut }: Omit<ShellProps, "inboxCount" | "handle" | "avatar">) {
  return <header className="z-30 flex h-(--size-row-touch) max-md:sticky max-md:top-0 items-center gap-1 border-b border-border-subtle bg-background-sunken px-2 md:hidden">
    <Brand className="mr-auto px-2" />
    <Tooltip content="Search">
      <button type="button" className={iconLink} onClick={onOpenPalette} aria-label="Search" aria-keyshortcuts="Meta+K Control+K"><Search aria-hidden="true" /></button>
    </Tooltip>
    <Tooltip content={settingsAttention ? "Settings need attention" : "Settings"}>
      <a href={navHref("settings", role)} className={cn(iconLink, "relative")} aria-current={active === "settings" ? "page" : undefined} aria-label={settingsAttention ? "Settings need attention" : "Settings"}>
        <Settings2 aria-hidden="true" />
        {settingsAttention && <Hand data-settings-attention aria-hidden="true" className="absolute top-2 right-2 size-(--size-icon-sm)! text-(--status-attention-fg)" />}
      </a>
    </Tooltip>
    <SignOutButton className={iconLink} signOut={signOut} />
  </header>;
}

// PhoneBar is the phone's primary nav: five pages along the bottom.
function PhoneBar({ active, role, inboxCount }: Pick<ShellProps, "active" | "role" | "inboxCount">) {
  return <nav aria-label="Primary" className="fixed inset-x-0 bottom-0 z-40 border-t border-border-subtle bg-background-sunken pb-[env(safe-area-inset-bottom)] md:hidden">
    <ul className="grid grid-cols-5">
      {phoneBarPages.map(page => {
        const Icon = icons[page];
        return <li key={page}>
          <a href={navHref(page, role)} aria-current={active === page ? "page" : undefined} aria-label={navLabel(page, inboxCount)} className={cn(
            "relative flex h-(--size-row-touch) flex-col items-center justify-center gap-1 text-xs text-text-secondary",
            "hover:text-text-primary aria-[current=page]:font-medium aria-[current=page]:text-text-primary",
            "aria-[current=page]:before:absolute aria-[current=page]:before:inset-x-4 aria-[current=page]:before:top-0 aria-[current=page]:before:h-0.5 aria-[current=page]:before:bg-text-primary",
            "[&_svg]:size-(--size-icon-md)",
            focusRing,
          )}>
            <Icon aria-hidden="true" />
            <span>{byPage[page].label}</span>
            {page === "home" && <InboxCount count={inboxCount} className="absolute top-1 left-[calc(50%+var(--spacing-1))]" />}
          </a>
        </li>;
      })}
    </ul>
  </nav>;
}

// phoneBarSpace keeps the end of a page clear of the phone bar.
const phoneBarSpace = "pb-[calc(var(--size-row-touch)+1px+env(safe-area-inset-bottom))] md:pb-0";

// AppShell is the signed-in frame: the sidebar on a desk, the top and bottom
// bars on a phone, and the page between them.
export function AppShell({ active, role, inboxCount = 0, settingsAttention = false, handle, avatar, onOpenPalette, signOut, children }: Omit<ShellProps, "inboxCount" | "settingsAttention"> & Partial<Pick<ShellProps, "inboxCount" | "settingsAttention">> & { children?: ReactNode }) {
  return <div className="flex min-h-dvh flex-col md:flex-row">
    <Sidebar active={active} role={role} inboxCount={inboxCount} settingsAttention={settingsAttention} handle={handle} avatar={avatar} onOpenPalette={onOpenPalette} signOut={signOut} />
    <PhoneTopBar active={active} role={role} settingsAttention={settingsAttention} onOpenPalette={onOpenPalette} signOut={signOut} />
    <main className={cn("app-main min-w-0 flex-1 bg-background-body", phoneBarSpace)}>{children}</main>
    <PhoneBar active={active} role={role} inboxCount={inboxCount} />
  </div>;
}

const bootLabelWidths = ["w-12", "w-20", "w-10", "w-24", "w-16"];

// BootSkeleton holds the shell's place while Jidoka checks who is signed in:
// the same frame, with the page as a title and rows.
export function BootSkeleton() {
  return <div className="flex min-h-dvh flex-col md:flex-row">
    <aside aria-hidden="true" className="hidden h-dvh w-56 md:sticky md:top-0 shrink-0 flex-col gap-4 border-r border-border-subtle bg-background-sunken px-3 py-4 md:flex">
      <Brand className="px-2" />
      <Skeleton shape="control" />
      <div className="flex flex-col gap-1">
        {bootLabelWidths.map(width => <div key={width} className="flex h-(--size-element-md) items-center gap-2 px-2">
          <Skeleton className="size-(--size-icon-md) shrink-0" />
          <Skeleton className={width} />
        </div>)}
      </div>
    </aside>
    <header aria-hidden="true" className="flex h-(--size-row-touch) max-md:sticky max-md:top-0 items-center border-b border-border-subtle bg-background-sunken px-2 md:hidden">
      <Brand className="px-2" />
    </header>
    <main className={cn("app-main min-w-0 flex-1", phoneBarSpace)}>
      <div role="status" aria-busy="true" className="flex flex-col gap-6 px-4 pt-6 md:px-8">
        <span className="sr-only">Loading Jidoka</span>
        <Skeleton shape="title" />
        <div className="flex flex-col gap-2">
          {[0, 1, 2, 3, 4].map(row => <Skeleton key={row} shape="row" />)}
        </div>
      </div>
    </main>
    <div aria-hidden="true" className="fixed inset-x-0 bottom-0 grid h-(--size-row-touch) grid-cols-5 items-center justify-items-center border-t border-border-subtle bg-background-sunken md:hidden">
      {bootLabelWidths.map(width => <Skeleton key={width} className="size-(--size-icon-md)" />)}
    </div>
  </div>;
}
