"""Tests which checks CI runs for the files that a pull request changes."""

import re
import unittest

from ci_changes import (
    EVERYTHING, FORMAL_TOOLS, IMAGES, MACOS, MACOS_ALSO_TESTED, POSTGRES, ROOT, ROOT_GUIDES, SITE_INPUTS, WEB,
    changes_code, changes_site, formal_checks, full_run, output, pull_request, quiet_day,
)
from ci_result import STARTED_BY, problems

WORKFLOWS = ROOT / ".github" / "workflows"
SITE_WORKFLOW = WORKFLOWS / "site.yml"


class ChangesCodeTest(unittest.TestCase):
    def test_docs_only(self):
        for paths in (
            ["README.md"],
            ["VISION.md", "docs/configuration.md"],
            ["docs/screenshots/home.png"],
            ["AGENTS.md", "GLOSSARY.md"],
            ["docs/dev/setup.md", "docs/dev/security.md"],
            [".release-please-manifest.json", "CHANGELOG.md", "README.md", "docs/vm-deployment.md"],
        ):
            with self.subTest(paths=paths):
                self.assertFalse(changes_code(paths))

    def test_the_site_is_not_code(self):
        for paths in (
            ["site/src/pages/index.astro"],
            ["site/package.json", "site/package-lock.json"],
            ["site/checks/rules.js", "docs/dev/setup.md"],
        ):
            with self.subTest(paths=paths):
                self.assertFalse(changes_code(paths))

    def test_code(self):
        for paths in (
            [],
            ["internal/engine/engine.go"],
            ["docs/configuration.md", "internal/config/config.go"],
            ["docs/design-system/tokens.css"],
            ["examples/factory/agents/implement.md"],
            [".jidoka/verify/merge/SKILL.md"],
            [".github/workflows/ci.yml"],
            ["scripts/docs-tests.txt"],
            ["LICENSE"],
            ["site/package.json", "internal/engine/engine.go"],
            ["website/index.html"],
            ["site/public/favicon.svg"],
        ):
            with self.subTest(paths=paths):
                self.assertTrue(changes_code(paths))


class ChangesSiteTest(unittest.TestCase):
    def test_site(self):
        for paths in (
            [],
            ["site/src/pages/index.astro"],
            ["site/AGENTS.md"],
            ["site/public/favicon.svg"],
            ["internal/engine/engine.go", "site/astro.config.js"],
            ["docs/design-system/tokens.css"],
            ["README.md"],
            ["examples/factory/pipelines/default.yaml"],
            [".github/assets/harness-claude-light.svg"],
            [".tool-versions"],
            [".github/workflows/ci.yml"],
            ["scripts/ci_changes.py"],
            ["docs/configuration.md"],
            ["docs/README.md"],
            ["docs/local-factory/continuous-deployment.md"],
            ["docs/dev/web.md"],
            ["ARCHITECTURE.md"],
        ):
            with self.subTest(paths=paths):
                self.assertTrue(changes_site(paths))

    def test_a_guide_runs_the_site_checks_and_no_code_checks(self):
        paths = ["docs/pipelines.md", "GLOSSARY.md"]
        self.assertTrue(changes_site(paths))
        self.assertFalse(changes_code(paths))

    def test_no_site(self):
        for paths in (
            ["internal/engine/engine.go"],
            ["docs/adr/0001-modular-monolith.md"],
            ["docs/screenshots/home.png"],
            ["AGENTS.md"],
            ["docs/design-system/mock.css"],
            ["examples/factory/pipelines/formal-verify.yaml"],
            ["web/README.md"],
        ):
            with self.subTest(paths=paths):
                self.assertFalse(changes_site(paths))


class PullRequestTest(unittest.TestCase):
    def started(self, *paths, deleted=()):
        needs = pull_request(list(paths), deleted)
        return {name for name, value in needs.items() if value and name != "formal"}, needs["formal"]

    def test_only_the_checks_that_the_files_need(self):
        code = {"code"}
        for paths, started, formal in (
            (["internal/config/config.go"], code, []),
            (["internal/controlplane/api.go"], code | {"postgres"}, []),
            (["web/src/app.tsx"], code | {"web"}, []),
            (["web/package-lock.json"], code | {"web", "images"}, []),
            (["web/files.go"], code | {"web", "images"}, []),
            (["web/webapp.go"], code | {"web", "images"}, []),
            (["deploy/docker/Dockerfile"], code | {"images"}, []),
            (["internal/runner/warm.go"], code | {"macos"}, []),
            (["cmd/jidoka/main.go"], code | {"macos"}, []),
            (["internal/runnerconfig/paths_darwin.go"], code | {"macos"}, []),
            (["internal/fleet/store/fleet.go"], code | {"postgres"}, []),
            (["internal/fleet/lease.go"], code | {"postgres"}, []),
            (["internal/identity/migrations/00001_people.sql"], code | {"postgres"}, []),
            (["internal/jobs/decide.go"], code | {"postgres"}, ["jobs-decide", "merge-rule", "run-leases"]),
            (["internal/engine/outbox.go"], code | {"postgres"}, ["outbox-delivery"]),
            ([".jidoka/verify/merge-rule/mutants/x.patch"], code, ["merge-rule"]),
            (["Justfile"], code, list(formal_checks())),
            (["docs/adr/0001-modular-monolith.md"], set(), []),
        ):
            with self.subTest(paths=paths):
                self.assertEqual(self.started(*paths), (started, formal))

    def test_macos_tests_the_runner_side_for_a_pull_request(self):
        runner_side = [f"./{folder}..." for folder in sorted(MACOS + MACOS_ALSO_TESTED)]
        for paths, packages in (
            (["internal/runner/warm.go"], runner_side),
            (["internal/runnerconfig/paths_darwin.go"], runner_side),
            (["internal/ship/open_darwin.go"], ["./..."]),
            (["go.mod"], ["./..."]),
            (["internal/config/config.go"], []),
        ):
            with self.subTest(paths=paths):
                self.assertEqual(pull_request(paths)["macos"], packages)

    def test_a_draft_skips_only_the_macos_checks(self):
        for paths, deleted in (
            (["internal/runner/warm.go"], []),
            (["internal/runnerconfig/paths_darwin.go", "internal/engine/outbox.go"], []),
            (["go.mod"], []),
            (["internal/engine/old.go"], ["internal/engine/old.go"]),
            ([], []),
        ):
            with self.subTest(paths=paths):
                ready = pull_request(paths, deleted)
                self.assertTrue(ready["macos"])
                self.assertEqual(pull_request(paths, deleted, draft=True), ready | {"macos": []})

    def test_a_draft_gets_a_new_run_when_it_is_ready(self):
        ci = (WORKFLOWS / "ci.yml").read_text(encoding="utf-8")
        types = re.search(r"\n  pull_request:\n    types: \[(.*)\]\n", ci)[1].split(", ")
        self.assertEqual(set(types), {"opened", "synchronize", "reopened", "ready_for_review"})

    def test_the_runner_side_has_all_code_that_names_macos(self):
        for folder in ("api", "cmd", "internal"):
            for path in (ROOT / folder).rglob("*.go"):
                name = path.relative_to(ROOT).as_posix()
                if "darwin" in name or re.search(r"\bdarwin\b", path.read_text(encoding="utf-8")):
                    with self.subTest(path=name):
                        self.assertTrue(name.startswith(MACOS + MACOS_ALSO_TESTED))

    def test_postgres_follows_the_packages_of_its_job(self):
        ci = (WORKFLOWS / "ci.yml").read_text(encoding="utf-8")
        job = ci.split("\n  postgres:\n")[1].split("\n  web-e2e:\n")[0]
        for folder in POSTGRES:
            with self.subTest(folder=folder):
                self.assertIn(f"./{folder.rstrip('/')}", job)
        self.assertIn("internal/controlplane/", POSTGRES)

    def test_a_change_of_the_tools_runs_everything(self):
        for path in EVERYTHING:
            with self.subTest(path=path):
                self.assertEqual(pull_request([path]), full_run())
        self.assertEqual(pull_request([]), full_run())

    def test_a_move_in_internal_or_api_runs_everything(self):
        for deleted in (["internal/engine/outbox.go"], ["api/runner/v1/score.go"]):
            with self.subTest(deleted=deleted):
                self.assertEqual(pull_request(["internal/job/outbox.go", *deleted], deleted), full_run())
        self.assertEqual(self.started("docs/adr/0001-modular-monolith.md", deleted=["docs/adr/0001-modular-monolith.md"]), (set(), []))
        self.assertEqual(self.started("scripts/old.py", deleted=["scripts/old.py"]), ({"code"}, []))

    def test_a_full_run_leaves_nothing_out(self):
        needs = full_run()
        self.assertEqual({name for name, value in needs.items() if not value}, set())
        self.assertEqual(needs["formal"], sorted(path.parent.name for path in ROOT.glob(".jidoka/verify/*/SKILL.md")))
        self.assertEqual(output(needs["formal"]), "jobs-decide merge-rule outbox-delivery run-leases")
        self.assertEqual(output([]), "")

    def test_the_rules_name_files_that_exist(self):
        for path in EVERYTHING | FORMAL_TOOLS | set(IMAGES) | set(MACOS + MACOS_ALSO_TESTED) | set(POSTGRES) | set(WEB) | set().union(*formal_checks().values()):
            with self.subTest(path=path):
                self.assertTrue((ROOT / path).exists())


class ResultTest(unittest.TestCase):
    def needs(self, changes):
        outputs = {name: output(value) for name, value in changes.items()}
        ran = {job: outputs[name] not in ("", "false") for job, name in STARTED_BY.items()}
        ran["docs"] = outputs["code"] == "false"
        needs = {job: {"result": "success" if run else "skipped", "outputs": {}} for job, run in ran.items()}
        # GitHub leaves an empty output out of `needs`.
        sent = {name: value for name, value in outputs.items() if value}
        return needs | {"changes": {"result": "success", "outputs": sent}}

    def test_it_passes_when_each_check_that_the_change_needs_passed(self):
        for changes in (full_run(), quiet_day(), pull_request(["internal/engine/outbox.go"])):
            self.assertEqual(problems(self.needs(changes)), [])

    def test_it_fails_when_any_job_did_not_do_what_the_change_needs(self):
        for changes in (full_run(), quiet_day()):
            for job in self.needs(changes):
                for result in ("failure", "cancelled", "skipped", "success"):
                    needs = self.needs(changes)
                    if needs[job]["result"] == result:
                        continue
                    needs[job]["result"] = result
                    with self.subTest(job=job, result=result):
                        self.assertEqual(len(problems(needs)), 1)

    def test_the_workflow_agrees(self):
        ci = (WORKFLOWS / "ci.yml").read_text(encoding="utf-8")
        listed = ci.split("\n  check:\n")[1].split("    needs:\n")[1].split("    runs-on:")[0]
        self.assertEqual(set(re.findall(r"- (\S+)", listed)), {"changes", "docs"} | set(STARTED_BY))
        jobs = ci.split("\njobs:\n")[1]
        self.assertEqual(set(re.findall(r"^  ([a-z0-9-]+):$", jobs, re.M)), {"changes", "docs", "prose", "check"} | set(STARTED_BY))
        for job, name in STARTED_BY.items():
            with self.subTest(job=job):
                condition = re.search(rf"\n  {job}:\n.*?\n    if: ([^\n]+)", ci, re.S)[1]
                self.assertRegex(condition, rf"^needs\.changes\.outputs\.{name} (== 'true'|!= '')$")
        for name in full_run():
            self.assertIn(f"      {name}: ${{{{ steps.classify.outputs.{name} }}}}\n", ci)


class ReleaseWorkflowTest(unittest.TestCase):
    def test_the_release_gives_ci_each_permission_that_a_job_of_ci_asks_for(self):
        ci = (WORKFLOWS / "ci.yml").read_text(encoding="utf-8")
        asked = set(re.findall(r"^    permissions:\n((?:      [a-z-]+: \w+.*\n)+)", ci, re.M))
        asked = {line.split("#")[0].strip() for block in asked for line in block.splitlines()}
        release = (WORKFLOWS / "release.yml").read_text(encoding="utf-8")
        checks = release.split("\n  checks:\n")[1].split("\n    uses:")[0]
        given = {line.split("#")[0].strip() for line in checks.split("    permissions:\n")[1].splitlines()}
        self.assertTrue(asked)
        self.assertLessEqual(asked, given)


class SiteWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.triggers = SITE_WORKFLOW.read_text(encoding="utf-8").split("\non:\n")[1].split("\npermissions:")[0]

    def test_it_deploys_when_a_file_that_the_site_reads_changes(self):
        listed = re.findall(r'^      - "?([^"\n]+)"?$', self.triggers.split("    paths:\n")[1], re.M)
        ci_only = {".github/workflows/ci.yml", "scripts/ci_changes.py"}
        folders = {"site/**", "docs/**/*.md", "!docs/adr/**"}
        self.assertEqual(set(listed), folders | ROOT_GUIDES | (SITE_INPUTS - ci_only) | {".github/workflows/site.yml"})

    def test_only_main_and_a_person_start_it(self):
        self.assertEqual(re.findall(r"^  (\w+):", self.triggers, re.M), ["push", "workflow_dispatch"])
        self.assertIn("    branches:\n      - main\n    ", self.triggers)


if __name__ == "__main__":
    unittest.main()
