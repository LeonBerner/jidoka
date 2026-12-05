import { FileText } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Tooltip } from "@/components/ui/tooltip";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";

// SourceBadge marks an automation that lives in the repository, under
// factory/automations/, and cannot be changed here. One saved in Jidoka has no
// badge, because it can be edited and deleted from this screen. The badge is
// neutral: a source is not a state. It takes a focus stop so the tooltip,
// which says where to change it, opens from the keyboard too.
export function SourceBadge({ automation }: { automation: Automation }) {
  if (automation.editable) return null;
  return <Tooltip content="Defined in factory/automations/ in the repository. Change it there, not here.">
    <Badge data-source="file" tabIndex={0}>
      <FileText aria-hidden="true" />
      File<span className="sr-only"> (read only)</span>
    </Badge>
  </Tooltip>;
}
