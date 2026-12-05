import { ShieldCheck, ShieldOff, type LucideIcon } from "lucide-react";
import { StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { Panel, PanelSection } from "@/components/ui/panel";
import { Problem } from "@/components/ui/problem";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import type { RepositoryAccess } from "../../gen/jidoka/v1/setup_pb";
import { branchProblems, protection } from "../integrations";

const shields: Partial<Record<string, LucideIcon>> = { done: ShieldCheck, attention: ShieldOff };

// Branches lists each project's default branch and whether it is protected.
// Each thing set up wrong sits under its repository, with the guide that
// fixes it.
export function Branches({ repositories, app }: { repositories: RepositoryAccess[]; app: boolean }) {
  if (!repositories.length) {
    return <EmptyState title="No projects yet" action={<Button asChild><a href="#/settings/projects">Add a repository</a></Button>}>
      <p>Each project’s default branch shows here, with whether a check guards it. Add a repository on the Projects page.</p>
    </EmptyState>;
  }
  return <Panel title="Default branches" titleId="branches-title" data-github-branches>
    <PanelSection>
      <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">Branch protection is what stops a pull request merging before its checks pass. Jidoka does not change it.</p>
    </PanelSection>
    <Table label="Default branches" flush className="border-t border-border-subtle rounded-b-container">
      <TableHeader className="static">
        <TableRow>
          <TableHead>Repository</TableHead>
          <TableHead className="w-px max-sm:hidden">Default branch</TableHead>
          <TableHead className="w-px max-sm:hidden">Protection</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>{repositories.map(repo => <Branch key={repo.repository} repo={repo} app={app} />)}</TableBody>
    </Table>
  </Panel>;
}

function ProtectionBadge({ repo }: { repo: RepositoryAccess }) {
  const badge = protection(repo);
  return <StatusBadge state={badge.state} icon={shields[badge.state]}>{badge.label}</StatusBadge>;
}

function Branch({ repo, app }: { repo: RepositoryAccess; app: boolean }) {
  const problems = branchProblems(repo, { app });
  return <TableRow data-branch={repo.repository}>
    {/* Every cell keeps its first line in a 24px band, 8px from the top, so a
        row with no problem stands its 40px and the badge stays level with the
        name when problems stack under it. */}
    <TableRowHead className="py-2 align-top font-normal">
      <div className="flex min-w-0 flex-col gap-1">
        <span className="flex min-h-6 items-center font-medium break-words">{repo.repository}</span>
        {/* On a phone the branch and its badge sit under the name, so a
            problem below them has the row's whole width. */}
        <span className="flex flex-wrap items-center gap-2 sm:hidden">
          {repo.defaultBranch && <Code>{repo.defaultBranch}</Code>}
          <ProtectionBadge repo={repo} />
        </span>
        {problems.length > 0 && <div data-branch-problems className="flex flex-col gap-1">
          {problems.map(problem => <Problem key={problem.message} state={problem.state} href={problem.href} fix={problem.fix}>{problem.message}</Problem>)}
        </div>}
      </div>
    </TableRowHead>
    <TableCell className="py-2 align-top whitespace-nowrap max-sm:hidden"><span className="flex h-6 items-center">{repo.defaultBranch && <Code>{repo.defaultBranch}</Code>}</span></TableCell>
    <TableCell className="py-2 align-top whitespace-nowrap max-sm:hidden">
      <span className="flex h-6 items-center"><ProtectionBadge repo={repo} /></span>
    </TableCell>
  </TableRow>;
}
