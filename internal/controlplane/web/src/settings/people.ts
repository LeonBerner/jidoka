// The words Team and My account show for people, their roles and the
// browsers they sign in from. Pure, so the tests read them without a page.
import { AuthMethod, UserRole, type GetMeResponse, type Profile } from "../gen/jidoka/v1/identity_pb";
import type { Invite, Member } from "../gen/jidoka/v1/team_pb";

// roles lists the roles a person can be given, with the name each goes by.
export const roles: [UserRole, string][] = [
  [UserRole.ADMIN, "Admin"],
  [UserRole.MEMBER, "Member"],
  [UserRole.VIEWER, "Viewer"],
];

// displayRole is the name a role goes by, or nothing for a role the control
// plane left unset.
export function displayRole(role: UserRole | undefined): string {
  return roles.find(([value]) => value === role)?.[1] ?? "";
}

const plural = (count: number, one: string, many = `${one}s`) => `${count} ${count === 1 ? one : many}`;

// teamLine says how many people are on the team, how many are disabled, and
// how many invites wait to be accepted.
export function teamLine(members: Pick<Member, "disabledAt">[] = [], invites: unknown[] = []): string {
  const disabled = members.filter(member => member.disabledAt).length;
  const parts = [members.length ? plural(members.length, "member") : "No members"];
  if (disabled) parts.push(`${disabled} disabled`);
  if (invites.length) parts.push(`${plural(invites.length, "invite")} waiting`);
  return parts.join(", ");
}

// signedInProfile is the GitHub account a browser is signed in as, if it is
// signed in with one and not with a token.
export function signedInProfile(me: GetMeResponse | undefined): Profile | undefined {
  return me?.identity.case === "user" ? me.identity.value : undefined;
}

// signedInToken is the name of the token a browser is signed in with, if it
// is signed in with one and not with a GitHub account.
export function signedInToken(me: GetMeResponse | undefined): string {
  return me?.identity.case === "tokenName" ? me.identity.value : "";
}

// accountLine says who this browser is signed in as, and how.
export function accountLine(me: GetMeResponse | undefined): string {
  const user = signedInProfile(me);
  if (user && me?.authMethod === AuthMethod.PROXY) return `Signed in as @${user.githubLogin} by the proxy in front of Jidoka, where you sign out`;
  if (user) return `Signed in with GitHub as @${user.githubLogin}`;
  const token = signedInToken(me);
  return token ? `Signed in with the ${token} token` : "";
}

// memberName is what a member is called: their name, else their login.
export function memberName(member: Pick<Member, "name" | "githubLogin" | "id">): string {
  return member.name || member.githubLogin || member.id;
}

// inviteTarget is who an invite is for: a GitHub login or an email address,
// and which of the two.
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

// deviceName turns the User-Agent a session signed in with into the words a
// person knows their browser by: "Chrome on macOS". Anything that is not a
// browser's User-Agent (a CLI, a name already readable) is shown as it is.
export function deviceName(userAgent = ""): string {
  const agent = userAgent.trim();
  if (!agent) return "Unknown browser";
  if (!/^Mozilla\//.test(agent)) return agent;
  const browser = browsers.find(([pattern]) => pattern.test(agent))?.[1];
  const system = systems.find(([pattern]) => pattern.test(agent))?.[1];
  if (browser && system) return `${browser} on ${system}`;
  return browser || (system ? `A browser on ${system}` : "Unknown browser");
}
