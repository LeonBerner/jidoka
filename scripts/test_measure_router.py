"""Tests that measure_router.py builds the variants it says, the same way every time, and that
each one loads with tsune's own check."""

import contextlib
import io
import pathlib
import shutil
import stat
import subprocess
import tempfile
import unittest

import measure_router

REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent
FACTORY = REPO_ROOT / "examples" / "factory"
SKILLS = REPO_ROOT / "skills"


def tree(root):
    """Each file under root by its relative path, with its text."""
    return {str(path.relative_to(root)): path.read_text(encoding="utf-8") for path in sorted(root.rglob("*")) if path.is_file()}


class BuildTest(unittest.TestCase):
    def setUp(self):
        self.out = pathlib.Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.out)
        self.variants = measure_router.build(FACTORY, SKILLS, self.out, with_prune=True)
        self.router, self.implement, self.baseline = (tree(self.out / name) for name in ("router", "implement", "baseline"))

    def test_the_router_is_the_factory_with_the_skills_given(self):
        self.assertEqual(self.variants[0].name, "router")
        for path, text in tree(FACTORY).items():
            self.assertEqual(self.router[path], text, path)
        self.assertEqual(self.router["skills/core/SKILL.md"], (SKILLS / "core" / "SKILL.md").read_text(encoding="utf-8"))

    def test_implement_swaps_only_the_prompt_and_keeps_its_front_matter(self):
        changed = {path for path in self.router if self.implement.get(path) != self.router[path]}
        self.assertEqual(changed, {"agents/implement.md"})
        head, _ = measure_router.front_matter(self.router["agents/implement.md"])
        self.assertIn("harness: claude", head)
        self.assertEqual(self.implement["agents/implement.md"], head + measure_router.NO_ROUTER_PROMPT.read_text(encoding="utf-8"))
        self.assertNotIn("skills/core", self.implement["agents/implement.md"])
        self.assertNotIn("route.json", self.implement["agents/implement.md"])

    def test_the_baseline_is_implement_without_skills(self):
        self.assertEqual(self.baseline, {path: text for path, text in self.implement.items() if not path.startswith("skills/")})

    def test_each_prune_takes_out_one_principle_and_every_link_to_it(self):
        principles = sorted(path.stem for path in (SKILLS / "core/references/principles").glob("*.md"))
        self.assertEqual([variant.name for variant in self.variants[3:]], ["prune-" + name for name in principles])
        for name in principles:
            pruned = tree(self.out / ("prune-" + name))
            gone = f"skills/core/references/principles/{name}.md"
            self.assertNotIn(gone, pruned)
            self.assertEqual(set(pruned), set(self.router) - {gone}, name)
            for path, text in pruned.items():
                if path.startswith("skills/"):
                    self.assertNotIn(name, text, f"{path} still names {name}")
            index = [line for line in pruned["skills/core/SKILL.md"].split("\n") if "references/principles/" in line]
            self.assertEqual(len(index), len(principles) - 1, name)

    def test_a_sentence_that_links_to_the_principle_goes_and_the_text_around_it_stays(self):
        bug_fix = tree(self.out / "prune-fix-root-causes")["skills/core/playbooks/bug-fix.md"]
        self.assertIn("Read the real state as the code\n   runs, and do not guess it.\n5. Write a test", bug_fix)
        premise = tree(self.out / "prune-attack-the-premise")["skills/core/playbooks/bug-fix.md"]
        self.assertIn("3. List the explanations that fit.\n4. Rule", premise)
        self.assertIn("do not guess it. See [Fix root causes](../references/principles/fix-root-causes.md).\n5.", premise)
        feature = tree(self.out / "prune-model-the-domain")["skills/core/playbooks/feature.md"]
        self.assertIn("the feature needs, before any logic.\n3. Cut the work into steps.", feature)

    def test_the_same_factory_builds_the_same_variants(self):
        again = pathlib.Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, again)
        measure_router.build(FACTORY, SKILLS, again, with_prune=True)
        self.assertEqual(tree(self.out), tree(again))

    def test_a_factory_without_the_core_skill_needs_skills_given(self):
        out = pathlib.Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, out)
        with self.assertRaises(SystemExit) as refused:
            measure_router.build(FACTORY, None, out, with_prune=False)
        self.assertIn("--skills", str(refused.exception))


class HoldoutTest(unittest.TestCase):
    """--holdout-command puts the same held-out tests at the end of every variant's merge gate run."""

    def setUp(self):
        self.out = pathlib.Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.out)

    def test_every_variant_ends_its_merge_gate_run_with_the_same_held_out_tests(self):
        measure_router.build(FACTORY, SKILLS, self.out, with_prune=False, holdout='go test ./... -run "Test.*"')
        step = '  - name: holdout\n    run: "tsune holdout -- go test ./... -run \\"Test.*\\""\n'
        default = (FACTORY / "pipelines/default.yaml").read_text(encoding="utf-8")
        for variant in ("router", "implement", "baseline"):
            pipelines = tree(self.out / variant / "pipelines")
            self.assertEqual(pipelines["default.yaml"], default + step, variant)
            for name, text in tree(FACTORY / "pipelines").items():
                if name != "default.yaml":
                    self.assertEqual(pipelines[name], text, f"{variant}: {name} has no merge gate run of its own")

    def factory(self, pipeline):
        factory = self.out / "factory"
        (factory / "pipelines").mkdir(parents=True)
        (factory / "pipelines/default.yaml").write_text(pipeline, encoding="utf-8")
        return factory

    def test_the_step_takes_the_indent_of_the_list_and_ends_it(self):
        factory = self.factory("merge_gate_run: merge\nsteps:\n- name: merge\n  run: tsune merge\n# The end.\non_merge: []\n")
        measure_router.with_holdout(factory, "make test")
        self.assertEqual(
            (factory / "pipelines/default.yaml").read_text(encoding="utf-8"),
            'merge_gate_run: merge\nsteps:\n- name: merge\n  run: tsune merge\n# The end.\n- name: holdout\n  run: "tsune holdout -- make test"\non_merge: []\n',
        )

    def test_a_pipeline_it_cannot_add_to_is_refused(self):
        for pipeline, why in [
            ("merge_gate_run: merge\nextends: default\n", "no steps: list"),
            ("merge_gate_run: merge\nsteps:\n  - name: holdout\n    run: true\n", "already has a step named holdout"),
            ("steps:\n  - name: work\n    run: true\n", "no pipeline with a merge gate run"),
        ]:
            with self.subTest(why):
                shutil.rmtree(self.out / "factory", ignore_errors=True)
                with self.assertRaises(SystemExit) as refused:
                    measure_router.with_holdout(self.factory(pipeline), "make test")
                self.assertIn(why, str(refused.exception))


class RunTest(unittest.TestCase):
    """Runs the script against a fake tsune that records its calls."""

    def setUp(self):
        self.bin = pathlib.Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.bin)
        self.calls = self.bin / "calls"
        fake = self.bin / "tsune"
        fake.write_text(
            "#!/bin/sh\n"
            f'echo "$*" >> "{self.calls}"\n'
            'if [ "$2" = start ]; then\n'
            '  while [ "$1" != --factory ]; do shift; done\n'
            '  echo "Started eval hash-$(basename "$2") with 2 eval jobs:"\n'
            "fi\n",
            encoding="utf-8",
        )
        fake.chmod(fake.stat().st_mode | stat.S_IEXEC)

    def main(self, *args):
        with contextlib.redirect_stdout(io.StringIO()):
            return measure_router.main(["--factory", str(FACTORY), "--skills", str(SKILLS), "--tsune", str(self.bin / "tsune"), *args])

    def test_it_starts_an_eval_of_each_variant_over_the_same_jobs_and_compares_them(self):
        self.assertEqual(self.main("--trials", "3", "--prune", "j_1", "j_2"), 0)
        calls = self.calls.read_text(encoding="utf-8").splitlines()
        starts = [call for call in calls if call.startswith("eval start")]
        self.assertEqual(len(starts), 3 + 9)
        for call in starts:
            self.assertTrue(call.endswith("--trials 3 j_1 j_2"), call)
        compares = [call for call in calls if call.startswith("eval compare")]
        self.assertEqual(compares[0], "eval compare --wait router=hash-router implement=hash-implement baseline=hash-baseline")
        self.assertEqual(compares[1], "eval compare --wait router=hash-router prune-attack-the-premise=hash-prune-attack-the-premise")
        self.assertEqual(len(compares), 1 + 9)

    def test_a_dry_run_only_checks_each_variant(self):
        self.assertEqual(self.main("--dry-run", "j_1"), 0)
        calls = self.calls.read_text(encoding="utf-8").splitlines()
        self.assertEqual(len(calls), 3)
        for call in calls:
            self.assertTrue(call.startswith("eval start --dry-run --factory "), call)


@unittest.skipUnless(shutil.which("go"), "needs go to build tsune")
class LoadTest(unittest.TestCase):
    """Builds tsune and has it load every variant, as eval start would."""

    def test_every_variant_loads_with_and_without_held_out_tests(self):
        binary = pathlib.Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, binary)
        tsune = binary / "tsune"
        subprocess.run(["go", "build", "-o", str(tsune), "./cmd/tsune"], cwd=REPO_ROOT, check=True)
        for extra in ([], ["--holdout-command", "go test ./..."]):
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                code = measure_router.main(["--factory", str(FACTORY), "--skills", str(SKILLS), "--prune", "--dry-run", "--tsune", str(tsune), *extra, "j_1"])
            self.assertEqual(code, 0, out.getvalue())
            self.assertEqual(out.getvalue().count(" loads: "), 12, out.getvalue())
            self.assertIn("Dry run: 12 variants load.", out.getvalue())
            self.assertEqual(out.getvalue().count(" and 0 files in skills/"), 1, out.getvalue())


if __name__ == "__main__":
    unittest.main()
