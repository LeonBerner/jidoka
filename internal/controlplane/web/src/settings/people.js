// The words Team and My Account show for people, their roles and the
// browsers they sign in from. Pure, so the tests read them without a page.

export const roles = [
  ["admin", "Admin"],
  ["member", "Member"],
  ["viewer", "Viewer"],
];

export function displayRole(role) {
  return roles.find(([value]) => value === role)?.[1] || role || "";
}

const plural = (count, one, many = `${one}s`) => `${count} ${count === 1 ? one : many}`;

// teamLine says how many people are on the team, how many are disabled, and
// how many invites wait to be accepted.
export function teamLine(members = [], invites = []) {
  const disabled = members.filter(member => member.disabled_at).length;
  const parts = [members.length ? plural(members.length, "member") : "No members"];
  if (disabled) parts.push(`${disabled} disabled`);
  if (invites.length) parts.push(`${plural(invites.length, "invite")} waiting`);
  return parts.join(", ");
}

// accountLine says who this browser is signed in as, and how.
export function accountLine(me) {
  if (me?.user) return `Signed in with GitHub as @${me.user.github_login}`;
  if (me?.token_name) return `Signed in with the ${me.token_name} token`;
  return "";
}

export function memberName(member) {
  return member.name || member.github_login || member.id;
}

// inviteTarget is who an invite is for: a GitHub login or an email address,
// and which of the two.
export function inviteTarget(invite) {
  if (invite.github_login) return { name: `@${invite.github_login}`, kind: "GitHub" };
  return { name: invite.email || invite.id, kind: "Email" };
}

const browsers = [
  [/Edg(?:e|A|iOS)?\//, "Edge"],
  [/OPR\/|Opera/, "Opera"],
  [/Firefox\/|FxiOS\//, "Firefox"],
  [/Chrome\/|CriOS\//, "Chrome"],
  [/Safari\//, "Safari"],
];

const systems = [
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
export function deviceName(userAgent = "") {
  const agent = userAgent.trim();
  if (!agent) return "Unknown browser";
  if (!/^Mozilla\//.test(agent)) return agent;
  const browser = browsers.find(([pattern]) => pattern.test(agent))?.[1];
  const system = systems.find(([pattern]) => pattern.test(agent))?.[1];
  if (browser && system) return `${browser} on ${system}`;
  return browser || (system ? `A browser on ${system}` : "Unknown browser");
}
