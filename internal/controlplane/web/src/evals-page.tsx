import { EmptyState } from "@/components/ui/empty-state";

// EvalsPage is where a change to the factory is tried on past jobs before it
// is reloaded. The control plane cannot list evals yet, so it says what one is.
export function EvalsPage() {
  return <div data-page="evals" className="mx-auto flex w-full max-w-(--size-page) min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-col gap-1">
      <h1 className="text-lg font-medium text-balance">Evals</h1>
      <p className="text-sm text-text-secondary">Try a change to the factory on past jobs before you reload it</p>
    </header>
    <EmptyState title="No evals yet" figure="evals">
      <p>An eval replays past jobs with a candidate factory, such as your edits not yet reloaded, and compares what each replay does with what its job did on the live factory.</p>
    </EmptyState>
  </div>;
}
