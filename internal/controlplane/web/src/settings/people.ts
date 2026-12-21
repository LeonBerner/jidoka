import { AuthMethod, UserRole, type ForgeAccount, type GetMeResponse, type Profile } from "../gen/jidoka/v1/identity_pb";
import type { Invite, Member } from "../gen/jidoka/v1/team_pb";

export const roles: [UserRole, string][] = [
  [UserRole.ADMIN, "Admin"],
  [UserRole.MEMBER, "Member"],
  [UserRole.VIEWER, "Viewer"],
];

export function displayRole(role: UserRole | undefined): string {
  return roles.find(([value]) => value === role)?.[1] ?? "";
}

const plural = (count: number, one: string, many = `${one}s`) => `${count} ${count === 1 ? one : many}`;

export function teamLine(members: Pick<Member, "disabledAt">[] = [], invites: unknown[] = []): string {
  const disabled = members.filter(member => member.disabledAt).length;
  const parts = [members.length ? plural(members.length, "member") : "No members"];
  if (disabled) parts.push(`${disabled} disabled`);
  if (invites.length) parts.push(`${plural(invites.length, "invite")} waiting`);
  return parts.join(", ");
}

export function signedInProfile(me: GetMeResponse | undefined): Profile | undefined {
  return me?.identity.case === "user" ? me.identity.value : undefined;
}

export function signedInToken(me: GetMeResponse | undefined): string {
  return me?.identity.case === "tokenName" ? me.identity.value : "";
}

export function accountLine(me: GetMeResponse | undefined): string {
  const user = signedInProfile(me);
  if (user && me?.authMethod === AuthMethod.PROXY) return `Signed in as @${user.githubLogin} by the proxy in front of Jidoka, where you sign out`;
  if (user) return `Signed in with GitHub as @${user.githubLogin}`;
  const token = signedInToken(me);
  return token ? `Signed in with the ${token} token` : "";
}

export function memberName(member: Pick<Member, "name" | "githubLogin" | "id">): string {
  return member.name || member.githubLogin || member.id;
}

export const githubHost = "github.com";

export function forgeName(host: string): string {
  return host === githubHost ? "GitHub" : host;
}

export type AccountLine = { host: string; login?: string };

export function accountLines(accounts: Pick<ForgeAccount, "host" | "login">[], linkable: string[]): AccountLine[] {
  const lines: AccountLine[] = accounts.map(({ host, login }) => ({ host, login }));
  for (const host of linkable) if (!accounts.some(account => account.host === host)) lines.push({ host });
  const rank = (line: AccountLine) => (line.host === githubHost ? 0 : 1);
  return lines.sort((a, b) => rank(a) - rank(b) || a.host.localeCompare(b.host));
}

export function showsAccounts(members: Pick<Member, "accounts">[], linkable: string[]): boolean {
  return linkable.length > 0 || members.some(member => member.accounts.some(account => account.host !== githubHost));
}

export function inviteTarget(invite: Pick<Invite, "githubLogin" | "email" | "id">): { name: string; kind: string } {
  if (invite.githubLogin) return { name: `@${invite.githubLogin}`, kind: "GitHub" };
  return { name: invite.email || invite.id, kind: "Email" };
}

const browsers: [RegExp, string][] = [
  [/Edg(?:e|A|iOS)?\//, "Edge"],
  [/OPR\/|Opera/, "Opera"],
  [/Firefox\/|FxiOS\//, "Firefox"],
  [/Chrome\/|CriOS\//, "Chrome"],
  [/Safari\//, "Safari"],
];

const systems: [RegExp, string][] = [
  [/iPhone/, "iPhone"],
  [/iPad/, "iPad"],
  [/Android/, "Android"],
  [/CrOS/, "ChromeOS"],
  [/Mac OS X|Macintosh/, "macOS"],
  [/Windows/, "Windows"],
  [/Linux/, "Linux"],
];

export function deviceName(userAgent = ""): string {
  const agent = userAgent.trim();
  if (!agent) return "Unknown browser";
  if (!/^Mozilla\//.test(agent)) return agent;
  const browser = browsers.find(([pattern]) => pattern.test(agent))?.[1];
  const system = systems.find(([pattern]) => pattern.test(agent))?.[1];
  if (browser && system) return `${browser} on ${system}`;
  return browser || (system ? `A browser on ${system}` : "Unknown browser");
}
