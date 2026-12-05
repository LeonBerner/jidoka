import { cn } from "@/lib/utils";

// Table is for a list of things with the same fields. Rows are a fixed 40px so
// forty of them scan as one column; the head stays in view as the body
// scrolls under it. A flush table sits inside a Panel, which is its frame.
// The frame is the containing block of what it holds, so a visually hidden
// head scrolls with the table instead of widening the page.
/** @param {{ label?: string, flush?: boolean, className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function Table({ label, flush = false, className, children, ...props }) {
  return <div data-slot="table" className={cn("relative min-w-0 overflow-auto bg-background-surface", !flush && "rounded-container border border-border-subtle shadow-(--shadow-low)", className)}>
    <table aria-label={label} className="w-full border-collapse text-left text-sm text-text-primary" {...props}>{children}</table>
  </div>;
}

/** @param {{ className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function TableHeader({ className, ...props }) {
  return <thead className={cn("sticky top-0 z-10 bg-background-surface", className)} {...props} />;
}

/** @param {{ children?: import("react").ReactNode, [prop: string]: any }} props */
export function TableBody(props) {
  return <tbody {...props} />;
}

/** @param {{ className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function TableRow({ className, ...props }) {
  return <tr className={cn("h-(--size-row-default) border-b border-border-subtle last:border-b-0 [tbody_&]:hover:bg-background-hover", className)} {...props} />;
}

/** @param {{ className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function TableHead({ className, ...props }) {
  return <th scope="col" className={cn("h-(--size-element-md) border-b border-border-subtle px-3 text-xs font-medium whitespace-nowrap text-text-secondary", className)} {...props} />;
}

/** @param {{ className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function TableCell({ className, ...props }) {
  return <td className={cn("px-3 align-middle tabular-nums", className)} {...props} />;
}

// TableRowHead is the cell that names its row, so a screen reader reads it
// before each of the row's values.
/** @param {{ className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function TableRowHead({ className, ...props }) {
  return <th scope="row" className={cn("px-3 text-left align-middle font-medium tabular-nums", className)} {...props} />;
}
