import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { Panel, PanelSection } from "@/components/ui/panel";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { TextLink } from "@/components/ui/text-link";
import type { GetLinearSettingsResponse } from "../../gen/jidoka/v1/setup_pb";
import { fixes, routingNote } from "../integrations";

// Routing is which repository an issue's job works in: by its project, then
// by its team. With neither mapped, no issue can find a repository, so the
// page says so and links the guide that maps them.
export function Routing({ linear }: { linear: GetLinearSettingsResponse }) {
  const projects = linear.projects;
  const teams = linear.teams;
  if (!projects.length && !teams.length) {
    return <EmptyState title="No projects or teams are mapped">
      <p>Issues have no repository to work in, so none start a job. Add <Code>projects</Code> or <Code>teams</Code> to the <Code>linear</Code> section of config.yaml, mapping each key to its repository.</p>
      <p><TextLink href={fixes.linearRouting} external>Map projects and teams</TextLink></p>
    </EmptyState>;
  }
  return <>
    {projects.length > 0 && <Mapping title="Projects" titleId="linear-projects-title" note={routingNote("projects", { projects, teams })} head="Project" rows={projects.map(({ project, repository }) => [project, repository])} />}
    {teams.length > 0 && <Mapping title="Teams" titleId="teams-title" note={routingNote("teams", { projects, teams })} head="Team" rows={teams.map(({ team, repository }) => [team, repository])} />}
  </>;
}

function Mapping({ title, titleId, note, head, rows }: { title: string; titleId: string; note: string; head: string; rows: [string, string][] }) {
  return <Panel title={title} titleId={titleId} data-linear-mapping={head.toLowerCase()}>
    <PanelSection>
      <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">{note}</p>
    </PanelSection>
    <Table label={title} flush className="rounded-b-container border-t border-border-subtle">
      <TableHeader className="static">
        <TableRow><TableHead>{head}</TableHead><TableHead>Repository</TableHead></TableRow>
      </TableHeader>
      <TableBody>
        {rows.map(([key, repo]) => <TableRow key={key}>
          <TableRowHead className="break-words">{key}</TableRowHead>
          <TableCell className="break-words">{repo}</TableCell>
        </TableRow>)}
      </TableBody>
    </Table>
  </Panel>;
}
