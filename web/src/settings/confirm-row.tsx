import type { ComponentProps } from "react";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { TableCell, TableRow } from "@/components/ui/table";

export function ConfirmRow({ columns, ...props }: { columns: number } & ComponentProps<typeof ConfirmInline>) {
  return <TableRow data-confirm-row className="bg-background-hover">
    <TableCell colSpan={columns} className="py-2 text-right">
      <ConfirmInline {...props} />
    </TableCell>
  </TableRow>;
}
