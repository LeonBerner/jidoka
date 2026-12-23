"""Tests how the spread of a change is counted, on made-up commits and on the map of the target layout."""

import os
import pathlib
import subprocess
import tempfile
import unittest

import measure_spread
from measure_spread import folder, is_production, percentile, read_commits, read_layout, spread

SCRIPTS = pathlib.Path(__file__).resolve().parent


class ProductionTest(unittest.TestCase):
    def test_hand_written_source_counts(self):
        for path in (
            "internal/engine/engine.go",
            "internal/jobs/store/queries/shared.sql",
            "internal/database/migrations/00001_init.sql",
            "internal/controlplane/web/src/app.tsx",
            "api/jidoka/v1/jobs.proto",
            "cmd/jidoka/main.go",
            "web/src/app.tsx",
        ):
            with self.subTest(path=path):
                self.assertTrue(is_production(path))

    def test_tests_docs_and_generated_code_do_not(self):
        for path in (
            "internal/engine/engine_test.go",
            "internal/controlplane/web/src/app.test.tsx",
            "internal/controlplane/web/src/gen/jobs_pb.ts",
            "internal/jobs/store/internal/sqlitedb/shared.sql.go",
            "api/jidoka/v1/jobs.pb.go",
            "internal/fakegh/fakegh.go",
            "internal/e2e/server.go",
            "internal/engine/AGENTS.md",
            "docs/development.md",
            "scripts/release.sh",
            "site/src/scripts/copy.ts",
        ):
            with self.subTest(path=path):
                self.assertFalse(is_production(path))


class ModuleTest(unittest.TestCase):
    def test_a_folder_owns_its_queries(self):
        self.assertEqual(folder("internal/jobs/store/queries/shared.sql"), "internal/jobs/store")
        self.assertEqual(folder("internal/database/migrations/00001_init.sql"), "internal/database")
        self.assertEqual(folder("internal/controlplane/web/src/jobs/list.tsx"), "web")

    def test_the_first_pattern_wins(self):
        module = read_layout("# comment\n\nshipping internal/engine/pulls.go\nworkflow internal/engine/*\n")
        self.assertEqual(module("internal/engine/pulls.go"), "shipping")
        self.assertEqual(module("internal/engine/advance.go"), "workflow")
        self.assertIsNone(module("internal/ship/gate.go"))

    def test_the_target_layout_splits_the_engine(self):
        module = read_layout((SCRIPTS / "target-layout.txt").read_text())
        self.assertEqual(module("internal/engine/leases.go"), "dispatch")
        self.assertEqual(module("internal/engine/advance.go"), "workflow")
        self.assertEqual(module("internal/database/migrations/00001_init.sql"), "job")
        self.assertEqual(module("internal/database/database.go"), "platform")
        self.assertEqual(module("internal/scores/store/store.go"), "-")


class SpreadTest(unittest.TestCase):
    def test_counts_the_files_and_modules_of_features_and_fixes(self):
        log = (
            "\0feat(engine): one\n\ninternal/engine/a.go\ninternal/engine/b.go\ninternal/jobs/c.go\ndocs/x.md\n"
            "\0fix!: two\n\ninternal/jobs/c.go\ninternal/jobs/c_test.go\n"
            "\0feat: only docs\n\ndocs/x.md\n"
            "\0feature list\n\ninternal/jobs/c.go\n"
            "\0refactor: three\n\ninternal/jobs/c.go\n"
        )
        counts, unmapped = spread(read_commits(log), folder)
        self.assertEqual(counts, {"feat": ([3], [2]), "fix": ([1], [1])})
        self.assertEqual(unmapped, set())

    def test_code_without_a_place_does_not_count(self):
        module = read_layout("- internal/scores/*\njob internal/jobs/*\n")
        log = "\0feat: one\n\ninternal/scores/a.go\ninternal/jobs/b.go\n"
        self.assertEqual(spread(read_commits(log), module)[0], {"feat": ([1], [1])})

    def test_names_the_files_that_the_map_forgot(self):
        log = "\0feat: one\n\ninternal/new/a.go\n"
        self.assertEqual(spread(read_commits(log), read_layout(""))[1], {"internal/new/a.go"})

    def test_percentile_is_a_value_of_the_list(self):
        self.assertEqual(percentile([5, 1, 2, 3, 4, 6, 7, 8, 9, 10], 0.9), 9)
        self.assertEqual(percentile([4], 0.9), 4)


class HistoryTest(unittest.TestCase):
    def test_reads_only_the_commits_in_the_range(self):
        with tempfile.TemporaryDirectory() as directory:
            for day in ("2026-01-01", "2026-01-02", "2026-01-03"):
                environment = os.environ | {
                    "GIT_CONFIG_GLOBAL": os.devnull,
                    "GIT_AUTHOR_DATE": f"{day}T12:00:00Z",
                    "GIT_COMMITTER_DATE": f"{day}T12:00:00Z",
                }

                def git(*arguments):
                    identity = ["-c", "user.name=t", "-c", "user.email=t@example.com"]
                    subprocess.run(["git", *identity, *arguments], cwd=directory, env=environment, check=True)

                if day == "2026-01-01":
                    git("init", "-q")
                path = pathlib.Path(directory, "internal", "jobs", f"{day}.go")
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("package jobs\n")
                git("add", ".")
                git("commit", "-q", "-m", f"feat: {day}")

            before = os.getcwd()
            os.chdir(directory)
            try:
                log = measure_spread.git_log("2026-01-02", "2026-01-03")
            finally:
                os.chdir(before)
        self.assertEqual(
            sorted(read_commits(log)),
            [("feat", ["internal/jobs/2026-01-02.go"]), ("feat", ["internal/jobs/2026-01-03.go"])],
        )


if __name__ == "__main__":
    unittest.main()
