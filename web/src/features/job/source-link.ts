import type { Job } from "@/gen/jidoka/v1/jobs_pb";

// Only a web link is followed, so stored text can never become script.
export function sourceLink(job: Pick<Job, "sourceUrl"> | undefined): string {
  const link = job?.sourceUrl || "";
  return /^https?:\/\//i.test(link) ? link : "";
}

const siteNames: Record<string, string> = { "linear.app": "Linear", "github.com": "GitHub", "atlassian.net": "Jira", "slack.com": "Slack" };

export function sourceLinkText(link: string): string {
  let host;
  try { host = new URL(link).hostname.replace(/^www\./, ""); } catch { return "Open the original"; }
  const site = Object.keys(siteNames).find(name => host === name || host.endsWith(`.${name}`));
  return `Open in ${site ? siteNames[site] : host}`;
}
