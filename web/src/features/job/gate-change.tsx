import React, { useState, type ChangeEvent, type KeyboardEvent } from "react";
import type { MessageInitShape } from "@bufbuild/protobuf";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Disclosure } from "@/components/ui/disclosure";
import { Textarea } from "@/components/ui/input";
import { DiffSide, FileChangeKind, type CommitChange, type DiffHunk, type FileChange, type GetGateChangeResponse, type LineCommentSchema, type WorkStart } from "@/gen/tsune/v1/jobs_pb";
import { cn, focusRing } from "@/components/class-names";
import { shortSha } from "./run-words";

// A merge has one list of files for each parent, and each list has line numbers of its own.
type List = { commit: string; parent: string };
type Place = List & { path: string; line: number; side: DiffSide };
export type Draft = Place & { body: string };
export type Drafts = ReadonlyMap<string, Draft>;

const placeKey = ({ commit, parent, path, side, line }: Place) => JSON.stringify([commit, parent, path, side, line]);

export function withDraft(drafts: Drafts, place: Place, body: string | null): Drafts {
  const next = new Map(drafts);
  if (body === null) next.delete(placeKey(place));
  else next.set(placeKey(place), { ...place, body });
  return next;
}

export function written(drafts: Drafts): MessageInitShape<typeof LineCommentSchema>[] {
  return [...drafts.values()].filter(draft => draft.body.trim()).map(draft => ({ ...draft, body: draft.body.trim() }));
}

export type DiffLine = { mark: string; text: string; side: DiffSide; line?: number };

// A removed line has its number from before the change, and any other line has
// its number from after it. "\ No newline at end of file" has none.
export function numberedLines({ oldStart, newStart, lines }: Pick<DiffHunk, "oldStart" | "newStart" | "lines">): DiffLine[] {
  let before = oldStart;
  let after = newStart;
  return lines.map(line => {
    const mark = line.slice(0, 1) || " ";
    const text = line.slice(1);
    if (mark === "\\") return { mark: " ", text: line, side: DiffSide.NEW };
    if (mark === "-") return { mark, text, side: DiffSide.OLD, line: before++ };
    if (mark === " ") before++;
    return { mark, text, side: DiffSide.NEW, line: after++ };
  });
}

// A mark that turns the direction of text can make a line read as another one.
const visible = (text: string) => text.replace(/[\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/g, mark => `<U+${mark.charCodeAt(0).toString(16).toUpperCase().padStart(4, "0")}>`);

const kindWords: Partial<Record<FileChangeKind, string>> = {
  [FileChangeKind.ADDED]: "Added",
  [FileChangeKind.DELETED]: "Deleted",
  [FileChangeKind.RENAMED]: "Renamed",
};

// A change with more lines than this starts with its files closed, and so does a list with more files than this.
const openLines = 200;
const openFiles = 20;
const shownLines = 1000;

const lineCount = (files: FileChange[]) => files.reduce((sum, file) => sum + file.hunks.reduce((lines, hunk) => lines + hunk.lines.length, 0), 0);
const fileWords = (count: number) => count === 1 ? "1 file" : `${count.toLocaleString("en-US")} files`;
const commentWords = (count: number) => count === 1 ? "1 comment" : `${count} comments`;

type OnDraft = (place: Place, body: string | null) => void;

function LineDraft({ draft, where, onDraft }: { draft: Draft; where: string; onDraft: OnDraft }) {
  return <div data-line-comment className="flex min-w-0 flex-col gap-2 border-y border-border-subtle bg-background-surface p-3 font-sans">
    <Textarea
      autoFocus={!draft.body}
      rows={2}
      value={draft.body}
      aria-label={`Comment on ${where}`}
      placeholder="Say what to change here"
      onChange={(event: ChangeEvent<HTMLTextAreaElement>) => onDraft(draft, event.target.value)}
      className="max-h-64 min-h-16 resize-none field-sizing-content"
    />
    <Button variant="ghost" size="sm" className="self-end" onClick={() => onDraft(draft, null)}>Remove comment</Button>
  </div>;
}

function FileLines({ list, file, drafts, onDraft }: { list: List; file: FileChange; drafts: Drafts; onDraft?: OnDraft }) {
  const [all, setAll] = useState(false);
  const [reached, setReached] = useState("");
  const lines = file.hunks.flatMap((hunk, at) => numberedLines(hunk).map((line, index) => ({ ...line, starts: at > 0 && index === 0 })));
  const shown = all ? lines : lines.slice(0, shownLines);
  const placed = shown.map(line => line.line === undefined ? undefined : { ...list, path: file.path, side: line.side, line: line.line });
  const keys = placed.map(place => place && placeKey(place));
  // One line number of a file takes a Tab, and the arrow keys move between them.
  const stop = keys.includes(reached) ? reached : keys.find(Boolean);

  function move(event: KeyboardEvent<HTMLOListElement>) {
    const by = event.key === "ArrowDown" ? 1 : event.key === "ArrowUp" ? -1 : 0;
    const from = event.target as HTMLElement;
    if (!by || !from.matches("button[data-line]")) return;
    const buttons = [...event.currentTarget.querySelectorAll<HTMLElement>("button[data-line]")];
    event.preventDefault();
    buttons[buttons.indexOf(from) + by]?.focus();
  }

  return <div className="min-w-0 overflow-hidden rounded-container border border-border-subtle bg-background-sunken">
    <ol aria-label={`Lines of ${visible(file.path)}`} onKeyDown={move} className="m-0 list-none p-0 font-mono text-sm">
      {shown.map((line, index) => {
        const place = placed[index];
        const key = keys[index];
        const draft = key ? drafts.get(key) : undefined;
        const where = `line ${line.line}${line.side === DiffSide.OLD ? " before the change" : ""}`;
        const number = "w-12 shrink-0 pr-2 text-right text-xs leading-6 text-text-secondary tabular-nums select-none";
        return <li key={key ?? `note-${index}`} data-mark={line.mark} className={cn(line.starts && "border-t border-border-strong")}>
          <div className={cn("flex min-w-0 items-start", line.mark === "+" && "bg-background-hover", line.mark === " " ? "text-text-secondary" : "text-text-primary")}>
            {place && onDraft
              ? <button type="button" data-line={line.line} tabIndex={key === stop ? 0 : -1} aria-label={`Comment on ${where}`} aria-expanded={Boolean(draft)} onFocus={() => setReached(key ?? "")} onClick={() => { if (!draft) onDraft(place, ""); }} className={cn(number, "rounded-inner hover:bg-background-hover hover:text-text-primary", focusRing)}>{line.line}</button>
              : <span className={number}>{line.line}</span>}
            <span aria-hidden="true" className="w-4 shrink-0 text-center leading-6 select-none">{line.mark === "-" ? "−" : line.mark}</span>
            <code className="min-w-0 flex-1 pr-3 leading-6 [overflow-wrap:anywhere] whitespace-pre-wrap">{visible(line.text)}</code>
          </div>
          {draft && onDraft && <LineDraft draft={draft} where={where} onDraft={onDraft} />}
        </li>;
      })}
    </ol>
    {shown.length < lines.length && <div className="border-t border-border-subtle p-2"><Button variant="ghost" size="sm" onClick={() => setAll(true)}>Show all {lines.length.toLocaleString("en-US")} lines</Button></div>}
  </div>;
}

function LineCounts({ files }: { files: FileChange[] }) {
  const lines = files.flatMap(file => file.hunks.flatMap(hunk => hunk.lines));
  const count = (mark: string) => lines.filter(line => line.startsWith(mark)).length.toLocaleString("en-US");
  return lines.length > 0 && <span className="flex gap-2 tabular-nums"><span>+{count("+")}</span><span>−{count("-")}</span></span>;
}

const commentsOn = (drafts: Drafts, { commit, parent }: List, path?: string) =>
  written(drafts).filter(draft => draft.commit === commit && draft.parent === parent && (path === undefined || draft.path === path)).length;

function ChangedFile({ list, file, open, drafts, onDraft }: { list: List; file: FileChange; open: boolean; drafts: Drafts; onDraft?: OnDraft }) {
  const comments = commentsOn(drafts, list, file.path);
  const word = kindWords[file.kind];
  return <Disclosure data-changed-file={file.path} defaultOpen={open} className="flex flex-col gap-2" summary={<span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
    <Code className="min-w-0 [overflow-wrap:anywhere]">{visible(file.oldPath && file.oldPath !== file.path ? `${file.oldPath} → ${file.path}` : file.path)}</Code>
    {word && <Badge>{word}</Badge>}
    <LineCounts files={[file]} />
    {comments > 0 && <span className="text-text-primary">{commentWords(comments)}</span>}
  </span>}>
    {file.hunks.length > 0
      ? <FileLines list={list} file={file} drafts={drafts} onDraft={onDraft} />
      : <p className="text-sm text-text-secondary">{file.binary ? "A binary file has no lines to show." : "No line of this file changed."}</p>}
  </Disclosure>;
}

type Side = { sha: string; baseBranch: string; files: FileChange[] };

// The parent that differs least comes first.
const sidesOf = ({ parents }: CommitChange): Side[] => parents
  .map(({ sha, baseBranch, files }) => ({ sha, baseBranch, files, lines: lineCount(files) }))
  .sort((a, b) => a.files.length - b.files.length || a.lines - b.lines);

const isLong = (files: FileChange[]) => files.length > openFiles || lineCount(files) > openLines;

function Start({ start }: { start: WorkStart }) {
  const branch = start.baseBranch ? <Code>{visible(start.baseBranch)}</Code> : "the base branch";
  return <p data-work-start className="max-w-(--size-prose) text-sm font-medium text-pretty text-text-primary">
    {start.sha
      ? <>This work starts from <Code title={start.sha}>{shortSha(start.sha)}</Code>, which is {start.behind > 0 && (start.behind === 1 ? "1 commit " : `${start.behind.toLocaleString("en-US")} commits `)}behind {branch}.</>
      : <>This work has no history in common with {branch}. Its files replace all files of it.</>}
  </p>;
}

const noFile = "text-sm text-text-secondary";

export function GateChange({ change, drafts, onDraft }: { change: GetGateChangeResponse; drafts: Drafts; onDraft?: OnDraft }) {
  const { commits, uncommitted, start, noRepository } = change;
  const unchanged = !commits.length && !uncommitted.length;
  if (noRepository) return <p data-gate-change className={noFile}>This workspace has no Git repository, so the gate shows no files.</p>;
  if (unchanged && !start) return <p data-gate-change className={noFile}>No file changed before this gate.</p>;
  const subjects = new Map(commits.map(commit => [commit.sha, commit.subject]));
  const lists = [...commits.flatMap(commit => [commit.files, ...commit.parents.map(parent => parent.files)]), uncommitted];
  const open = lineCount(lists.filter(list => !isLong(list)).flat()) <= openLines;
  const files = (list: List, changed: FileChange[]) => changed.map(file => <ChangedFile key={file.path} list={list} file={file} open={open && !isLong(changed)} drafts={drafts} onDraft={onDraft} />);

  function side(commit: CommitChange, { sha, baseBranch, files: changed }: Side, at: number) {
    const list = { commit: commit.sha, parent: sha };
    const comments = commentsOn(drafts, list);
    const against = <span className="min-w-0 text-text-primary [overflow-wrap:anywhere]">Against {baseBranch
      ? <><Code>{visible(baseBranch)}</Code> (<Code title={sha}>{shortSha(sha)}</Code>)</>
      : <Code title={sha}>{shortSha(sha)}</Code>}{subjects.has(sha) && <> {visible(subjects.get(sha) ?? "")}</>}</span>;
    if (!changed.length) return <p key={sha} data-change-parent={sha} className={cn("flex min-h-(--size-row-compact) min-w-0 flex-wrap items-center gap-x-3 gap-y-1", noFile)}>{against}<span>This merge has the same files as {shortSha(sha)}. It keeps nothing of the other {commit.parents.length > 2 ? "sides" : "side"}.</span></p>;
    return <Disclosure key={sha} data-change-parent={sha} defaultOpen={at === 0 || !isLong(changed)} className="flex flex-col gap-1" summary={<span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
      {against}
      <span>{fileWords(changed.length)}</span>
      <LineCounts files={changed} />
      {comments > 0 && <span className="text-text-primary">{commentWords(comments)}</span>}
    </span>}>
      <div className="flex min-w-0 flex-col gap-1 pl-5">{files(list, changed)}</div>
    </Disclosure>;
  }

  return <section data-gate-change aria-labelledby="gate-change" className="flex min-w-0 flex-col gap-4">
    <header className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1">
      <h3 id="gate-change" className="text-base font-medium text-text-primary">Change so far</h3>
      {onDraft && !unchanged && <p className="text-sm text-text-secondary">Pick a line number to comment on that line.</p>}
    </header>
    {start && <Start start={start} />}
    {unchanged && <p className={noFile}>No file changed before this gate.</p>}
    {commits.map(commit => <section key={commit.sha} data-change-commit={commit.sha} className="flex min-w-0 flex-col gap-1">
      <h4 className="flex min-w-0 flex-wrap items-baseline gap-2 text-sm font-medium text-text-primary"><Code title={commit.sha}>{shortSha(commit.sha)}</Code><span className="min-w-0 [overflow-wrap:anywhere]">{visible(commit.subject)}</span>{commit.parents.length > 0 && <Badge>Merge</Badge>}</h4>
      {commit.parents.length > 0
        ? <>
          <p className={noFile}>A merge joins {commit.parents.length} commits. Each list shows what this merge changes against one of them.</p>
          {sidesOf(commit).map((each, at) => side(commit, each, at))}
        </>
        : commit.files.length > 0 ? files({ commit: commit.sha, parent: "" }, commit.files) : <p className={noFile}>This commit changes no file.</p>}
    </section>)}
    {uncommitted.length > 0 && <section data-change-uncommitted className="flex min-w-0 flex-col gap-1">
      <h4 className="text-sm font-medium text-text-primary">Not committed</h4>
      {files({ commit: "", parent: "" }, uncommitted)}
    </section>}
  </section>;
}
