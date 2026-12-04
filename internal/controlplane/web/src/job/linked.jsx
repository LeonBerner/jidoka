import React, { Fragment } from "react";
import { TextLink } from "@/components/ui/text-link";
import { linkParts } from "../jobs.js";

// Linked shows text with its web links made into links.
export function Linked({ text }) {
  return linkParts(text).map((part, index) => part.href
    ? <TextLink key={index} href={part.href} external className="inline break-all">{part.href}</TextLink>
    : <Fragment key={index}>{part.text}</Fragment>);
}
