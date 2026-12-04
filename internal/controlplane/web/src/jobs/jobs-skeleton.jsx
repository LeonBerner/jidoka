import React from "react";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import { boardColumns } from "../jobs.js";
import { listColumns } from "./job-list.jsx";

// Card and row counts and widths vary, so the skeleton reads as jobs and not
// as a grid of identical bars.
const boardCards = [["w-4/5", "w-3/5"], ["w-3/4", "w-2/3", "w-4/5"], ["w-2/3"], ["w-4/5", "w-3/4", "w-3/5"]];
const listTitles = ["w-2/3", "w-1/2", "w-3/4", "w-3/5", "w-2/3", "w-1/2"];

function ToolbarSkeleton() {
  return <div className="flex flex-wrap items-center justify-between gap-3">
    <Skeleton shape="control" className="w-full sm:w-96" />
    <Skeleton shape="control" className="w-full sm:w-48" />
  </div>;
}

function BoardSkeleton() {
  return <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-4">
    {boardColumns.map((column, index) => <div key={column.key} data-skeleton-column className="flex min-w-0 flex-col gap-2">
      <div className="flex h-(--size-element-md) items-center justify-between border-b border-border-subtle text-sm font-medium text-text-primary">
        {column.label}
        <Skeleton className="w-4" />
      </div>
      {boardCards[index].map(title => <div key={title} className="flex flex-col gap-2 rounded-container border border-border-subtle bg-background-surface p-3 shadow-(--shadow-low)">
        <div className="flex justify-between gap-3"><Skeleton className="w-24" /><Skeleton className="w-10" /></div>
        <Skeleton className={title} />
        <Skeleton className="w-20" />
      </div>)}
    </div>)}
  </div>;
}

function ListSkeleton() {
  return <>
    <Table label="Jobs" className="max-sm:hidden">
      <TableHeader><TableRow>{listColumns.map(item => <TableHead key={item.key} className={item.className}>{item.label}</TableHead>)}</TableRow></TableHeader>
      <TableBody>
        {listTitles.map((title, index) => <TableRow key={index} data-skeleton-row>
          {listColumns.map(item => <TableCell key={item.key} className={item.className}>
            <Skeleton className={cn(item.key === "title" ? title : "w-16", item.key === "updated" && "ml-auto w-12")} />
          </TableCell>)}
        </TableRow>)}
      </TableBody>
    </Table>
    <div className="flex flex-col gap-2 sm:hidden">
      {listTitles.map((title, index) => <Skeleton key={index} className="h-(--size-row-touch)" />)}
    </div>
  </>;
}

// JobsSkeleton holds the toolbar and the board or the list in the shape they
// will take, until the first jobs arrive.
export function JobsSkeleton({ view }) {
  return <div data-jobs-skeleton data-view={view} role="status" aria-busy="true" className="flex flex-col gap-4">
    <span className="sr-only">Loading jobs</span>
    <div aria-hidden="true" className="contents">
      <ToolbarSkeleton />
      {view === "board" ? <BoardSkeleton /> : <ListSkeleton />}
    </div>
  </div>;
}
