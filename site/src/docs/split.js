/**
 * The guides that have more than one page. Each entry names the heading where the reference starts,
 * the heading where the description starts, or both. The build fails when a guide has no such heading.
 */
export const splits = {
  "docs/agents-and-skills.md": { reference: "Agent file fields", howItWorks: "How it works" },
  "docs/configuration.md": { reference: "Files and paths", howItWorks: "How it works" },
  "docs/credentials.md": { reference: "Credential settings", howItWorks: "How it works" },
  "docs/docker.md": { reference: "Environment variables", howItWorks: "How it works" },
  "docs/evals.md": { reference: "Commands", howItWorks: "How it works" },
  "docs/forgejo.md": { reference: "Reference", howItWorks: "How it works on Forgejo" },
  "docs/github-app.md": { reference: "Token permissions", howItWorks: "How it works" },
  "docs/github-issues.md": { reference: "Settings", howItWorks: "How it works" },
  "docs/home-repository.md": { reference: "Reference", howItWorks: "How it works" },
  "docs/linear.md": { reference: "Settings", howItWorks: "How it works" },
  "docs/linked-jobs.md": { reference: "Trigger fields", howItWorks: "How it works" },
  "docs/merging.md": { reference: "Starter policies", howItWorks: "How it works" },
  "docs/monitoring.md": { reference: "Spans", howItWorks: "How it works" },
  "docs/pipelines.md": { reference: "Pipeline settings", howItWorks: "How a run works" },
  "docs/pr-steward.md": { reference: "Commands", howItWorks: "How it works" },
  "docs/remote-access.md": { reference: "Reach settings", howItWorks: "How it works" },
  "docs/run-api.md": { reference: "Requests and answers", howItWorks: "How it works" },
  "docs/runners.md": { reference: "Reference", howItWorks: "How it works" },
  "docs/sandbox.md": { reference: "Reference", howItWorks: "How it works" },
  "docs/warm-workspaces.md": { howItWorks: "How it works" },
};
