import { agreementOf, type StatsGroup, type AgreementFigures } from "@/shared/stats";

// A forge takes its name in any case.
export function agreementFor(groups: StatsGroup[], repository: string): AgreementFigures {
  return agreementOf(groups.find(group => group.name.toLowerCase() === repository.toLowerCase())?.agreement);
}
