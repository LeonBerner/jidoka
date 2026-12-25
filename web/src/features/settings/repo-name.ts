import { host } from "@/shared/setup";

const segment = "[A-Za-z0-9][A-Za-z0-9_.-]{0,99}";

const ownerName = new RegExp(`^${segment}/${segment}$`);

export function repoName(text: string): string {
  const value = text.trim().replace(/^https?:\/\//i, "").replace(/\/+$/, "").replace(/\.git$/i, "");
  if (ownerName.test(value)) return value;
  const slash = value.indexOf("/");
  const server = value.slice(0, slash).toLowerCase();
  const rest = value.slice(slash + 1);
  if (slash < 0 || !host.test(server) || !ownerName.test(rest)) return "";
  return server === "github.com" ? rest : `${server}/${rest}`;
}
