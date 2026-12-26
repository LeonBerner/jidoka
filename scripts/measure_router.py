"""Measures whether the core router skill earns its place, from one command.

It builds variants of a factory in a temporary directory, starts one eval of each over the same
past jobs, and compares them with `tsune eval compare --wait`:

  router      the factory as it is
  implement   agents/implement.md with the prompt from before the router, kept beside this script
  baseline    that prompt, and no skills/ folder at all

With --prune it adds one variant for each principle file in skills/core/references/principles:
the router without that file, and without every table row or sentence that links to it, so the
factory still loads. Each one is compared with the router.

With --holdout-command every variant runs the held-out tests: each pipeline with a merge gate
run of its own gets a last step, `tsune holdout -- COMMAND`, which runs the tests that each
replayed job's merged pull request added on its eval job's work. The command is part of every
variant alike, and `tsune eval compare` then judges them by those tests.

The variants are built the same way every time, so the same factory makes the same evals and a
rerun starts only what is missing, then waits again. --dry-run builds the variants and checks
each loads with `tsune eval start --dry-run`, which reaches no control plane.

A variant is the whole factory, so each eval starts with --folder-only. Without it, tsune would lay
the variant over its built-in files, and the skills that a variant leaves out would come back.

tsune finds the control plane as it always does: $TSUNE_URL and $TSUNE_TOKEN, or config.yaml
in the current directory.
"""

import argparse
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
NO_ROUTER_PROMPT = HERE / "implement-without-router.txt"
IMPLEMENT = pathlib.Path("agents/implement.md")
CORE = pathlib.Path("skills/core")
PRINCIPLES = CORE / "references/principles"

LINK = re.compile(r"\[[^\]]*\]\(([^)\s]+)\)")
# Where a sentence starts: after the end of one, a blank line or a list marker.
SENTENCE_START = re.compile(r"[.!?](?=\s)|\n\s*\n|\n\s*(?:[-*]|\d+\.)\s")
SENTENCE_END = re.compile(r"[.!?](?=\s|$)")
EMPTY_ITEM = re.compile(r"^\s*(?:[-*]|\d+\.)\s*$")
STARTED = re.compile(r"^Started eval (\S+) with ", re.MULTILINE)
MERGE_GATE_RUN = re.compile(r"^merge_gate_run:", re.MULTILINE)
STEPS = re.compile(r"^steps:[ \t]*(?:#.*)?$", re.MULTILINE)
# A line that starts a top-level key, which ends the steps: list.
TOP_LEVEL = re.compile(r"^[^\s#-]", re.MULTILINE)
STEP_ITEM = re.compile(r"^([ \t]*)- ", re.MULTILINE)
HOLDOUT_STEP = "holdout"


class Variant:
    def __init__(self, name, about):
        self.name, self.about = name, about


def front_matter(text):
    """Splits a Markdown file into its front matter, fences included, and its body."""
    if text.startswith("---\n"):
        end = text.find("\n---\n", 4)
        if end != -1:
            return text[: end + 5], text[end + 5 :]
    return "", text


def without_router(factory):
    """Gives agents/implement.md the prompt from before the router, under its own front matter,
    so its harness and model stay what the factory says."""
    path = factory / IMPLEMENT
    head, _ = front_matter(path.read_text(encoding="utf-8"))
    path.write_text(head + NO_ROUTER_PROMPT.read_text(encoding="utf-8"), encoding="utf-8")


def links_to(line, source, target):
    """Says whether a line of the file at source links to the file at target."""
    for match in LINK.finditer(line):
        link = match.group(1).split("#", 1)[0]
        if link and (source.parent / link).resolve() == target.resolve():
            return True
    return False


def unlink(text, source, target):
    """Takes every table row and every sentence that links to target out of the text of the file
    at source. Returns the new text and how many it took out."""
    lines = text.split("\n")
    kept = [line for line in lines if not (line.lstrip().startswith("|") and links_to(line, source, target))]
    taken = len(lines) - len(kept)
    text = "\n".join(kept)
    while True:
        match = next((m for m in LINK.finditer(text) if links_to(m.group(0), source, target)), None)
        if match is None:
            break
        start = max((m.end() for m in SENTENCE_START.finditer(text, 0, match.start())), default=0)
        end = SENTENCE_END.search(text, match.end())
        stop = end.end() if end else len(text)
        while start > 0 and text[start - 1] == " ":
            start -= 1
        text = text[:start] + text[stop:]
        taken += 1
    text = "\n".join(line for line in text.split("\n") if not EMPTY_ITEM.match(line))
    return text, taken


def prune(factory, principle):
    """Removes a principle file from the core skill, with every row and sentence that links to it.
    Returns how many it took out. It fails when the skill still names the file afterwards."""
    target = factory / PRINCIPLES / principle
    target.unlink()
    taken = 0
    for source in sorted((factory / CORE).rglob("*.md")):
        text, count = unlink(source.read_text(encoding="utf-8"), source, target)
        if count:
            source.write_text(text, encoding="utf-8")
            taken += count
    stem = pathlib.Path(principle).stem
    for source in sorted((factory / CORE).rglob("*.md")):
        for number, line in enumerate(source.read_text(encoding="utf-8").split("\n"), 1):
            if stem in line:
                raise SystemExit(f"{source.relative_to(factory)}:{number} still names {stem} without a link to take out")
    return taken


def with_holdout(factory, command):
    """Ends the steps: list of each pipeline with a merge gate run of its own with a step that runs
    `tsune holdout -- command`, so it runs in the merge gate run, after the merge step. A pipeline
    that extends one gets the step from it. Returns the pipelines it changed, and fails when there
    is none, or one has no steps: list or a step of that name already."""
    changed = []
    for path in sorted((factory / "pipelines").glob("*.yaml")):
        text = path.read_text(encoding="utf-8")
        if not MERGE_GATE_RUN.search(text):
            continue
        name = path.relative_to(factory)
        steps = STEPS.search(text)
        if steps is None:
            raise SystemExit(f"{name} has a merge gate run but no steps: list to add the held-out tests to")
        if re.search(r"^[ \t-]*name:[ \t]*" + HOLDOUT_STEP + r"[ \t]*$", text, re.MULTILINE):
            raise SystemExit(f"{name} already has a step named {HOLDOUT_STEP}")
        end = TOP_LEVEL.search(text, steps.end())
        stop = end.start() if end else len(text)
        item = STEP_ITEM.search(text, steps.end(), stop)
        if item is None:
            raise SystemExit(f"{name} lists no step to add the held-out tests after")
        indent = item.group(1)
        step = f"{indent}- name: {HOLDOUT_STEP}\n{indent}  run: {json.dumps('tsune holdout -- ' + command)}\n"
        head = text[:stop]
        if not head.endswith("\n"):
            head += "\n"
        path.write_text(head + step + text[stop:], encoding="utf-8")
        changed.append(name)
    if not changed:
        raise SystemExit(f"{factory} has no pipeline with a merge gate run to run the held-out tests in")
    return changed


def build(factory, skills, out, with_prune, holdout=None):
    """Builds each variant of factory in a folder of out named after it, and returns them. With
    holdout, every variant runs the held-out tests with that command."""
    if not (factory / IMPLEMENT).is_file():
        raise SystemExit(f"{factory} has no {IMPLEMENT}")
    overlays = sorted(factory.glob("projects/**/skills/core"))
    if overlays:
        raise SystemExit(f"{overlays[0].relative_to(factory)} replaces the core skill for one project, which the variants do not vary")
    router = out / "router"
    shutil.copytree(factory, router, ignore=shutil.ignore_patterns(".git"))
    about = "the factory as it is"
    if skills:
        for skill in sorted(path.parent for path in skills.glob("*/SKILL.md")):
            shutil.rmtree(router / "skills" / skill.name, ignore_errors=True)
            shutil.copytree(skill, router / "skills" / skill.name)
        about += f", with the skills in {os.path.relpath(skills)}"
    if not (router / CORE / "SKILL.md").is_file():
        raise SystemExit(f"{factory} has no {CORE}/SKILL.md to measure: pass --skills with the repository's skills folder")
    if holdout:
        pipelines = ", ".join(str(name) for name in with_holdout(router, holdout))
        about += f", with held-out tests run by {holdout} in {pipelines}"
    variants = [Variant("router", about)]

    implement = out / "implement"
    shutil.copytree(router, implement)
    without_router(implement)
    variants.append(Variant("implement", f"{IMPLEMENT} without the router"))

    baseline = out / "baseline"
    shutil.copytree(implement, baseline)
    shutil.rmtree(baseline / "skills")
    variants.append(Variant("baseline", f"{IMPLEMENT} without the router, and no skills/"))

    if with_prune:
        for principle in sorted(path.name for path in (router / PRINCIPLES).glob("*.md")):
            name = "prune-" + pathlib.Path(principle).stem
            shutil.copytree(router, out / name)
            taken = prune(out / name, principle)
            places = "1 place that links" if taken == 1 else f"{taken} places that link"
            variants.append(Variant(name, f"the router without {PRINCIPLES / principle} and the {places} to it"))
    return variants


def run(command, temporary):
    """Runs a tsune command, echoing it, and returns what it printed. A failure ends the script.
    What it echoes calls the variants' folder $VARIANTS."""
    def short(text):
        return text.replace(str(temporary), "$VARIANTS")

    print("$ " + short(" ".join([pathlib.Path(command[0]).name, *command[1:]])), flush=True)
    result = subprocess.run(command, stdout=subprocess.PIPE, text=True)
    print(short(result.stdout), end="", flush=True)
    if result.returncode != 0:
        raise SystemExit(result.returncode)
    return result.stdout


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--factory", required=True, type=pathlib.Path, help="the factory directory to vary")
    parser.add_argument("--skills", type=pathlib.Path, help="a folder of skills to use in place of the factory's own, such as this repository's skills/")
    parser.add_argument("--trials", type=int, default=1, help="how many times each eval replays each job, from 1 to 5")
    parser.add_argument("--prune", action="store_true", help="add one variant for each principle, without it")
    parser.add_argument("--holdout-command", metavar="COMMAND", help="run the tests each replayed job added with this command in every variant's merge gate run, such as 'go test ./...'")
    parser.add_argument("--dry-run", action="store_true", help="build the variants and check each loads, and start nothing")
    parser.add_argument("--tsune", default="tsune", help="the tsune binary to run")
    parser.add_argument("job_ids", nargs="+", metavar="JOB_ID", help="the past jobs every variant replays")
    args = parser.parse_args(argv)

    with tempfile.TemporaryDirectory(prefix="tsune-router-") as folder:
        temporary = pathlib.Path(folder)
        variants = build(args.factory.resolve(), args.skills.resolve() if args.skills else None, temporary, args.prune, args.holdout_command)
        width = max(len(variant.name) for variant in variants)
        for variant in variants:
            print(f"{variant.name:<{width}}  {variant.about}")
        print(flush=True)
        if args.dry_run:
            for variant in variants:
                run([args.tsune, "eval", "start", "--dry-run", "--factory", str(temporary / variant.name), "--folder-only"], temporary)
            jobs = "1 job" if len(args.job_ids) == 1 else f"{len(args.job_ids)} jobs"
            trials = "1 trial" if args.trials == 1 else f"{args.trials} trials"
            print(f"\nDry run: {len(variants)} variants load. Without --dry-run, each replays {jobs} in {trials}.")
            return 0
        names = {}
        for variant in variants:
            started = run([args.tsune, "eval", "start", "--factory", str(temporary / variant.name), "--folder-only", "--trials", str(args.trials), *args.job_ids], temporary)
            match = STARTED.search(started)
            if match is None:
                raise SystemExit(f"tsune eval start printed no eval name for {variant.name}")
            names[variant.name] = match.group(1)

    def column(name):
        return f"{name}={names[name]}"

    run([args.tsune, "eval", "compare", "--wait", column("router"), column("implement"), column("baseline")], temporary)
    for name in names:
        if name.startswith("prune-"):
            run([args.tsune, "eval", "compare", "--wait", column("router"), column(name)], temporary)
    return 0


if __name__ == "__main__":
    sys.exit(main())
