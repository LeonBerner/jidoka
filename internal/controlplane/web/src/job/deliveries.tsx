import React from "react";
import { Section } from "./section";
import { StatusIcon } from "@/components/ui/status-icon";
import type { Delivery } from "@/gen/jidoka/v1/jobs_pb";
import { timestampISO, timestampMillis } from "@/lib/timestamp";
import { cn } from "@/lib/utils";
import { useNow } from "../display";
import { formatCountdown } from "./gate-panel";

// kindWords say what a delivery is in the words a person uses. The API sends the
// kind by name and any kind it adds still shows, as its name.
const kindWords: Record<string, string> = {
  trigger: "Start the child job",
  message: "Comment on the issue",
  webhook: "Webhook",
  tracker: "Update the tracker",
  trace: "Send the trace",
  screenshots: "Delete the screenshots branch",
};

const deliveryWhat = (kind: string) => kindWords[kind] ?? kind;

// isTrouble is a delivery worth showing: one that failed, or that Jidoka gave up on. A
// delivery that has not been tried yet is normal and brief.
const isTrouble = (delivery: Delivery) => delivery.givenUp || delivery.attempts > 0;

const attemptsWords = (attempts: number) => attempts === 1 ? "1 attempt" : `${attempts} attempts`;

// retryWords says when Jidoka tries again.
function retryWords(delivery: Delivery, now: number): string {
  if (delivery.givenUp) return "Gave up";
  if (!Number.isFinite(timestampMillis(delivery.nextAttemptAt))) return "Retrying";
  const left = formatCountdown(delivery.nextAttemptAt, now);
  return left === "Timed out" ? "Retrying now" : `Retrying in ${left}`;
}

function Row({ delivery, now }: { delivery: Delivery; now: number }) {
  const state = delivery.givenUp ? "stopped" : "queued";
  return <li data-delivery={delivery.kind} data-given-up={delivery.givenUp || undefined} className="flex flex-col gap-1 py-3 first:pt-0">
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-1">
      <p className="flex min-w-0 items-center gap-2 text-base font-medium text-text-primary">
        <StatusIcon state={state} />
        <span className="min-w-0 break-words">{deliveryWhat(delivery.kind)}</span>
      </p>
      <p className={cn("text-sm font-medium tabular-nums", delivery.givenUp ? "text-(--status-stopped-fg)" : "text-(--status-queued-fg)")}>
        <time data-delivery-retry dateTime={delivery.givenUp ? undefined : timestampISO(delivery.nextAttemptAt)}>{retryWords(delivery, now)}</time>
      </p>
    </div>
    {delivery.lastError && <p data-delivery-error className="max-w-(--size-prose) text-sm text-pretty break-words whitespace-pre-wrap text-text-secondary">{delivery.lastError}</p>}
    <p className="text-xs text-text-tertiary">{attemptsWords(delivery.attempts)}</p>
  </li>;
}

// Deliveries is what Jidoka could not send for the job and is still trying to send, or has
// given up on, each with the error the target gave and when it tries again.
export function Deliveries({ deliveries }: { deliveries: Delivery[] }) {
  const trouble = deliveries.filter(isTrouble);
  const now = useNow(trouble.length > 0);
  if (!trouble.length) return null;
  return <Section data-deliveries title="Not delivered">
    <ol className="m-0 list-none p-0 [&>li+li]:border-t [&>li+li]:border-border-subtle">
      {trouble.map((delivery, index) => <Row key={`${delivery.kind}:${timestampISO(delivery.createdAt)}:${index}`} delivery={delivery} now={now} />)}
    </ol>
  </Section>;
}
