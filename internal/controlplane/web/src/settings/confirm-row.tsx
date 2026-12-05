import type { ComponentProps } from "react";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { TableCell, TableRow } from "@/components/ui/table";

// ConfirmRow asks about a table row in a row of its own under it, across every
// column, so the question has room on a phone and the row keeps its shape.
export function ConfirmRow({ columns, ...props }: { columns: number } & ComponentProps<typeof ConfirmInline>) {
  return <TableRow data-confirm-row className="bg-background-hover">
    <TableCell colSpan={columns} className="py-2 text-right">
      <ConfirmInline {...props} />
    </TableCell>
  </TableRow>;
}
