import React from "react";
import { jobHref } from "../routes";

const jobIdPattern = /\b(j_[0-9a-f]+)\b/g;

// LinkedMessage shows an error from the server with each job ID in it as a
// link to that job, so a refusal that names another job leads to it.
export function LinkedMessage({ text }: { text: string }) {
  const parts = text.split(jobIdPattern);
  // split with one capture group puts the IDs at the odd positions.
  return <>{parts.map((part, index) => index % 2 === 1
    ? <a key={index} href={jobHref(part)} className="underline">{part}</a>
    : part)}</>;
}
