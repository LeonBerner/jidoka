import { expect, test } from "@playwright/test";
import { open, viewports } from "./app.js";
import { now } from "./fixtures.js";

test.use({ viewport: viewports.desktop });

const row = (page, id) => page.locator(`[data-job-row="${id}"]`);
const title = (page, id) => row(page, id).locator("a[data-job-title]");
const preview = page => page.getByRole("complementary", { name: "Job preview" });
const selected = page => page.locator("[data-job-row][data-selected]");

test("J and K move through the jobs, the preview follows, and Enter opens the job", async ({ page }) => {
  await open(page, "#/jobs");
  const order = await page.locator("[data-job-row]").evaluateAll(rows => rows.map(item => item.dataset.jobRow));
  expect(order.slice(0, 4)).toEqual(["j_review", "j_gate", "j_failed", "j_long_output"]);
  await expect(selected(page), "the first job is selected to start with").toHaveAttribute("data-job-row", "j_review");
  await expect(preview(page).getByRole("heading", { level: 2 })).toHaveText("Show retry counts on the webhook deliveries table");

  await page.keyboard.press("j");
  await page.keyboard.press("j");
  await expect(selected(page)).toHaveAttribute("data-job-row", "j_failed");
  await expect(title(page, "j_failed"), "the row's link has the focus").toBeFocused();
  await expect(row(page, "j_failed"), "and shows it").toHaveCSS("outline-style", "solid");
  await expect(title(page, "j_failed")).toHaveAttribute("aria-current", "true");
  await expect(preview(page).getByRole("heading", { level: 2 })).toHaveText("Backport the invoice rounding fix to the June release");

  await page.keyboard.press("k");
  await expect(selected(page)).toHaveAttribute("data-job-row", "j_gate");
  await expect(preview(page).getByRole("heading", { level: 2 })).toHaveText("Backfill the customer region column before the EU split");

  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/#\/jobs\/j_gate$/);
  await expect(page.locator(".app-main h1")).toHaveText("Backfill the customer region column before the EU split");

  await page.goBack();
  await expect(selected(page)).toHaveAttribute("data-job-row", "j_gate");
  await page.keyboard.press("j");
  await expect(selected(page)).toHaveAttribute("data-job-row", "j_failed");
});

test("J moves past the bottom of the list, which scrolls to keep the job in view", async ({ page }) => {
  await page.setViewportSize({ width: viewports.desktop.width, height: 520 });
  await open(page, "#/jobs");
  const count = await page.locator("[data-job-row]").count();
  for (let index = 1; index < count; index++) await page.keyboard.press("j");
  const last = page.locator("[data-job-row]").last();
  await expect(last).toHaveAttribute("data-selected", "true");
  await expect(last).toBeInViewport({ ratio: 1 });
  await page.keyboard.press("j");
  await expect(last, "J stops at the last job").toHaveAttribute("data-selected", "true");
});

test("a click shows a job beside the list, and a click on the job shown opens it", async ({ page }) => {
  await open(page, "#/jobs");
  await title(page, "j_running").click();
  await expect(page).toHaveURL(/#\/jobs$/);
  await expect(selected(page)).toHaveAttribute("data-job-row", "j_running");
  await expect(preview(page).getByRole("heading", { level: 2 })).toHaveText("Add cursor pagination to the invoices endpoint");
  await expect(preview(page).locator('[data-step="implement"]')).toHaveAttribute("data-state", "running");
  await expect(row(page, "j_running").getByRole("img", { name: /^Steps: / })).toHaveAccessibleName("Steps: checkout passed, implement running, check pending, publish pending, merge-gate pending, merge pending");

  await title(page, "j_running").click();
  await expect(page).toHaveURL(/#\/jobs\/j_running$/);
});

test("Enter on a view chooses it, and a key in a filter is the filter's", async ({ page }) => {
  await open(page, "#/jobs");
  const failed = page.getByRole("group", { name: "Views" }).getByRole("button", { name: /^Failed/ });
  await failed.focus();
  await page.keyboard.press("Enter");
  await expect(failed).toHaveAttribute("aria-pressed", "true");
  await expect(page, "Enter on a control is the control's").toHaveURL(/#\/jobs$/);
  await expect(page.locator("[data-job-row]")).toHaveCount(2);

  const project = page.getByRole("combobox", { name: "Project" });
  for (let presses = 0; presses < 4 && !(await project.evaluate(element => element === document.activeElement)); presses++) await page.keyboard.press("Tab");
  await expect(project).toBeFocused();
  await expect(page.locator('[data-filter="project"]'), "the chip shows the focus of its select").toHaveCSS("outline-style", "solid");
  await page.keyboard.press("j");
  await expect(selected(page), "J in a filter moves nothing").toHaveAttribute("data-job-row", "j_failed");
  await project.selectOption("acme/api");
  await expect(page.locator("[data-job-row]")).toHaveCount(1);
  await expect(page.locator('[data-filter="project"] > span')).toHaveText("Project: acme/api");
});

test("under about 1100px the preview hides and a click on a row opens its job", async ({ page }) => {
  await page.setViewportSize({ width: 1050, height: 900 });
  await open(page, "#/jobs");
  await expect(preview(page)).toBeHidden();
  await expect(selected(page), "with no preview, the first job is not lit until a person chooses one").toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
  await title(page, "j_done").click();
  await expect(page).toHaveURL(/#\/jobs\/j_done$/);

  await page.goBack();
  await expect(selected(page), "the list is back before a key is pressed").toHaveAttribute("data-job-row", "j_review");
  await page.keyboard.press("j");
  await expect(selected(page)).toHaveAttribute("data-job-row", "j_gate");
  await page.keyboard.press("Enter");
  await expect(page, "J and Enter work without the preview too").toHaveURL(/#\/jobs\/j_gate$/);
});

test("the Project filter shows an older job that ended, behind more than 200 of another project", async ({ page }) => {
  const ended = (id, repository, minutesAgo) => {
    const updatedAt = new Date(Date.parse(now) - minutesAgo * 60_000).toISOString();
    return { id, title: `Job ${id}`, state: "JOB_STATE_DONE", group: "JOB_GROUP_ENDED", repository, pipeline: "default", source: "web", createdAt: updatedAt, updatedAt };
  };
  const jobs = [...Array.from({ length: 210 }, (_, index) => ended(`j_api_${index}`, "acme/api", index)), ended("j_infra", "git.example.com/acme/infra", 5000)];
  await open(page, "#/jobs");
  await page.route("**/tsune.v1.JobService/ListJobs?**", async route => {
    const { repository, doneLimit = 20 } = JSON.parse(new URL(route.request().url()).searchParams.get("message") ?? "{}");
    const matching = jobs.filter(job => !repository || job.repository === repository);
    await route.fulfill({ json: { jobs: matching.slice(0, doneLimit), total: matching.length, hasMore: matching.length > doneLimit, doneTotal: matching.length, doneLimit, sources: ["web"] } });
  });
  await page.route("**/tsune.v1.SetupService/ListRepositories?**", route => route.fulfill({ json: { repositories: ["acme/api", "git.example.com/acme/infra"] } }));
  await page.reload();
  await expect(page.locator("[data-older-jobs]")).toContainText("Showing the 50 latest of 211 jobs that ended");
  await expect(row(page, "j_infra")).toHaveCount(0);

  await page.getByRole("combobox", { name: "Project" }).selectOption("git.example.com/acme/infra");
  await expect(page.locator("[data-job-row]")).toHaveCount(1);
  await expect(title(page, "j_infra")).toBeVisible();
  await expect(page.locator("[data-older-jobs]")).toHaveCount(0);
});
