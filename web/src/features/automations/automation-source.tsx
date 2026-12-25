import { FileText } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Tooltip } from "@/components/ui/tooltip";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";

// The badge takes a focus stop so its tooltip opens from the keyboard too.
export function SourceBadge({ automation }: { automation: Automation }) {
  if (automation.editable) return null;
  return <Tooltip content="Defined in factory/automations/ in the repository. Change it there, not here.">
    <Badge data-source="file" tabIndex={0}>
      <FileText aria-hidden="true" />
      File<span className="sr-only"> (read only)</span>
    </Badge>
  </Tooltip>;
}
