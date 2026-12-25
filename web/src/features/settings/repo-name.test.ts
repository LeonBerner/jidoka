import { expect, test } from "vitest";
import { repoName } from "./repo-name";

test("a pasted link becomes owner/name on GitHub and host/owner/name elsewhere", () => {
  expect(repoName(" https://github.com/owner/repo/ ")).toBe("owner/repo");
  expect(repoName("owner/repo.git")).toBe("owner/repo");
  expect(repoName("owner/my.repo")).toBe("owner/my.repo");
  expect(repoName("github.com/owner/repo")).toBe("owner/repo");
  expect(repoName("https://Git.Example.com/team/app.git")).toBe("git.example.com/team/app");
  expect(repoName("git.example.com:3000/team/app")).toBe("git.example.com:3000/team/app");
  for (const bad of ["", "owner", "owner/", "a/b/c", "owner/re po", "ftp://git.example.com/team/app"]) expect(repoName(bad), bad).toBe("");
});
