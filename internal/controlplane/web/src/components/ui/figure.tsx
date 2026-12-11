import { Component, Suspense, use, useCallback, useState, type ReactNode } from "react";
import { cn } from "@/lib/utils";

type Draw = (el: HTMLElement, options: { label: string; intensity: number; onRead: (text: string) => void }) => { destroy(): void };

const once = (load: () => Promise<Draw>) => {
  let loading: Promise<Draw> | undefined;
  return () => loading ??= load();
};
const ours = (name: keyof typeof import("@/components/hairline")) => once(() => import("@/components/hairline").then(module => module[name]));
const library = (name: keyof typeof import("@lucasmarkes/hairline")) => once(() => import("@lucasmarkes/hairline").then(module => module[name]));

// figures maps each moment that gets a figure to the drawing that means it.
// docs/design-system.md lists the same mapping and says why.
const figures = {
  "needs-you": { load: ours("andon"), label: "A signal tower with every lamp dark" },
  jobs: { load: ours("line"), label: "An empty conveyor with nothing on its belt" },
  runners: { load: ours("rack"), label: "An empty rack, its rails holding no machine" },
  evals: { load: ours("balance"), label: "A balance with both of its pans empty" },
  automations: { load: library("relay"), label: "A hub whose branches pass a signal along, hop by hop" },
  repositories: { load: library("branches"), label: "A commit graph with a branch forking off main" },
  projects: { load: library("drawer"), label: "A filing cabinet with an empty drawer" },
  "sign-in": { load: library("padlock"), label: "A padlock with its shackle closed" },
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

// Figure draws the Hairline figure for name, answering the pointer only
// faintly. readOut adds the line under it that says what is under the
// pointer, or "rest". Until its chunk arrives it holds its box, so nothing
// moves when it draws. styles.css maps its colours to the tokens.
export function Figure({ name, ground = "surface", readOut = false, className }: { name: FigureName; ground?: keyof typeof grounds; readOut?: boolean; className?: string }) {
  return <div data-slot="figure" data-ground={ground} className={cn("flex w-full flex-col gap-2", grounds[ground], className)}>
    <FigureBoundary>
      <Suspense fallback={<>
        <div className="aspect-[5/4]" aria-busy="true" />
        {readOut && <p className="h-4" />}
      </>}>
        <Drawing name={name} readOut={readOut} />
      </Suspense>
    </FigureBoundary>
  </div>;
}

function Drawing({ name, readOut }: { name: FigureName; readOut: boolean }) {
  const { load, label } = figures[name];
  const draw = use(load());
  const [reading, setReading] = useState("rest");
  const mount = useCallback((el: HTMLDivElement) => {
    const figure = draw(el, { label, intensity: 0.2, onRead: setReading });
    return () => figure.destroy();
  }, [draw, label]);
  return <>
    <div ref={mount} className="aspect-[5/4]" />
    {readOut && <p aria-hidden="true" className="h-4 font-mono text-xs text-text-tertiary">{reading}</p>}
  </>;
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
