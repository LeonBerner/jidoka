import { expect, test } from "vitest";
import { job } from "@/testing/fixtures";
import { sourceLink, sourceLinkText } from "./source-link";

test("a job's original is named by the site it is on", () => {
  expect(sourceLinkText("https://linear.app/team/issue/ENG-1/fix")).toBe("Open in Linear");
  expect(sourceLinkText("https://github.com/owner/repo/issues/7")).toBe("Open in GitHub");
  expect(sourceLinkText("https://acme.atlassian.net/browse/OPS-1")).toBe("Open in Jira");
  expect(sourceLinkText("https://tracker.example.com/1")).toBe("Open in tracker.example.com");
  expect(sourceLinkText("not a link")).toBe("Open the original");
});

test("a job's source has a link only when it is a web link", () => {
  expect(sourceLink(job({ source: "linear", sourceUrl: "https://linear.app/x/issue/ENG-1" }))).toBe("https://linear.app/x/issue/ENG-1");
  expect(sourceLink(job({ source: "api" }))).toBe("");
  expect(sourceLink(job({ source: "linear", sourceUrl: "javascript:alert(1)" }))).toBe("");
});
