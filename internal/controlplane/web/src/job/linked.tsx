import React, { Fragment } from "react";
import { TextLink } from "@/components/ui/text-link";
import { linkParts } from "../jobs";

// Linked shows text with its web links made into links.
export function Linked({ text }: { text: string }) {
  return linkParts(text).map((part, index) => part.href
    ? <TextLink key={index} href={part.href} external className="inline break-all">{part.href}</TextLink>
    : <Fragment key={index}>{part.text}</Fragment>);
}
