import type { ReactNode } from "react";

export function FactoryPage({ page, title, sub, action, children }: { page: string; title: ReactNode; sub?: ReactNode; action?: ReactNode; children: ReactNode }) {
  return <div data-page={page} className="mx-auto flex w-full max-w-(--size-page) min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex min-w-0 flex-wrap items-start justify-between gap-x-4 gap-y-3">
      <div className="flex min-w-0 flex-col gap-1">
        <h1 className="text-lg font-medium text-balance [overflow-wrap:anywhere]">{title}</h1>
        {sub && <div className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">{sub}</div>}
      </div>
      {action}
    </header>
    {children}
  </div>;
}
