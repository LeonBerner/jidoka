import { Component, lazy, Suspense, type ReactNode } from "react";
import { cn } from "@/lib/utils";

// Hairline is one chunk, fetched the first time any figure shows, so a user who
// never meets an empty state never downloads it.
const hairline = () => import("@lucasmarkes/hairline/react");
type Drawing = "Basket" | "Relay" | "Plug" | "Branches" | "Drawer" | "Padlock";

const drawing = (name: Drawing) => lazy(() => hairline().then(module => ({ default: module[name] })));

// figures maps each moment that gets a figure to the Hairline drawing that means
// it. docs/design-system.md lists the same mapping and says why.
const figures = {
  jobs: { Drawing: drawing("Basket"), label: "An empty wire basket, waiting for work" },
  automations: { Drawing: drawing("Relay"), label: "A hub whose branches pass a signal along, hop by hop" },
  runners: { Drawing: drawing("Plug"), label: "A plug on the floor, short of its socket" },
  repositories: { Drawing: drawing("Branches"), label: "A commit graph with a branch forking off main" },
  projects: { Drawing: drawing("Drawer"), label: "A filing cabinet with an empty drawer" },
  "sign-in": { Drawing: drawing("Padlock"), label: "A padlock with its shackle closed" },
};

export type FigureName = keyof typeof figures;

export const figureNames = Object.keys(figures) as FigureName[];

// grounds names what a figure can sit on. Its plate must be that colour, or
// the plate shows as a patch: an EmptyState sits on a surface, sign-in on the
// page itself.
const grounds: Record<"surface" | "body", string> = {
  surface: "",
  body: "[&_[data-hairline]]:[--hairline-plate:var(--color-background-body)]",
};

// Figure draws the Hairline figure for name: still, and answering the pointer
// only faintly. Until its chunk arrives it holds the figure's 5:4 box, so
// nothing moves when it draws. styles.css maps its colours to the tokens.
export function Figure({ name, ground = "surface", className }: { name: FigureName; ground?: keyof typeof grounds; className?: string }) {
  const { Drawing, label } = figures[name];
  return <div data-slot="figure" data-ground={ground} className={cn("w-full", grounds[ground], className)}>
    <FigureBoundary>
      <Suspense fallback={<div className="aspect-[5/4]" aria-busy="true" />}>
        <Drawing label={label} intensity={0.2} />
      </Suspense>
    </FigureBoundary>
  </div>;
}

// A figure only illustrates. When its chunk fails to load, or the browser
// can't draw it, the page keeps its words and loses the picture.
class FigureBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  render() {
    return this.state.failed ? null : this.props.children;
  }
}
