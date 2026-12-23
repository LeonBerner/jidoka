#!/usr/bin/env -S python3 -I
"""Read what people asked for in review, and propose the lessons an agent drew from it.

The review-lessons pipeline runs `collect` before its agent and `propose` after it.
"""

import collections
import datetime
import itertools
import json
import os
import pathlib
import re
import subprocess
import sys
import urllib.parse

CONTROL = pathlib.Path(os.environ["JIDOKA_DIR"])
CORRECTIONS = CONTROL / "corrections.json"
LESSONS = CONTROL / "lessons.json"
MAX_PULLS = 100
MAX_LESSONS = 5
MAX_TEXT = 2000
MAX_STATEMENT = 300
MAY_CHANGE = re.compile(r"factory/(projects/.+/)?(prompts/rules\.md|skills/.+)")


def fail(message):
    sys.exit(f"review-lessons: {message}")


def number(name, least):
    value = os.environ.get(f"JIDOKA_INPUT_{name}", "")
    if not value.isdecimal() or int(value) < least:
        fail(f"the input {name.lower()} is {value!r}, and must be a whole number of {least} or more")
    return int(value)


def run(*command):
    done = subprocess.run(command, stdout=subprocess.PIPE, text=True)
    if done.returncode:
        fail(f"{' '.join(command[:3])} failed")
    return done.stdout


def github(path):
    token = next(filter(None, map(os.environ.get, ("REVIEW_COMMENTS_TOKEN", "JIDOKA_FORGE_AGENT_TOKEN", "GH_TOKEN"))), "")
    environment = {**os.environ, "GH_TOKEN": token, "GITHUB_TOKEN": token}
    done = subprocess.run(["gh", "api", path], capture_output=True, text=True, env=environment)
    if done.returncode:
        fail(f"cannot read {path}: {done.stderr.strip()}\nThe token of this step must read the repository. See docs/lessons.md.")
    return json.loads(done.stdout)


def pages(path):
    for page in itertools.count(1):
        items = github(f"{path}{'&' if '?' in path else '?'}per_page=100&page={page}")
        yield from items
        if len(items) < 100:
            return


def merged_pulls(repository, since):
    prefix = os.environ.get("JIDOKA_INPUT_BRANCH_PREFIX", "")
    recent = itertools.takewhile(
        lambda pull: pull["updated_at"] >= since,
        pages(f"repos/{repository}/pulls?state=closed&sort=updated&direction=desc"),
    )
    merged = [pull for pull in recent if (pull["merged_at"] or "") >= since and pull["head"]["ref"].startswith(prefix)]
    merged.sort(key=lambda pull: pull["merged_at"], reverse=True)
    if len(merged) > MAX_PULLS:
        print(f"{repository}: {len(merged)} pull requests merged, and this pass reads the last {MAX_PULLS}")
    return merged[:MAX_PULLS]


def left_out(note, at, pull, commits, may_write):
    author = note["user"] or {}
    if author.get("type") != "User":
        return "from a bot"
    if author["id"] == (pull["user"] or {}).get("id"):
        return "from the account that opened the pull request"
    if not any(at < commit["commit"]["committer"]["date"] <= pull["merged_at"] for commit in commits):
        return "with no commit between the comment and the merge"
    if not may_write(author["login"]):
        return "from people who cannot write to the repository"
    return None


def corrections(days):
    since = (datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=days)).strftime("%Y-%m-%dT%H:%M:%SZ")
    found = []
    for repository in os.environ.get("JIDOKA_INPUT_REPOSITORIES", "").split() or [os.environ["JIDOKA_REPO"]]:
        permissions = {}

        def may_write(login):
            if login not in permissions:
                answer = github(f"repos/{repository}/collaborators/{urllib.parse.quote(login, safe='')}/permission")
                permissions[login] = answer["permission"] in ("admin", "write")
            return permissions[login]

        pulls = merged_pulls(repository, since)
        kept, skipped = 0, collections.Counter()
        for pull in pulls:
            root = f"repos/{repository}/pulls/{pull['number']}"
            sources = (
                (f"{root}/comments", "created_at"),
                (f"repos/{repository}/issues/{pull['number']}/comments", "created_at"),
                (f"{root}/reviews", "submitted_at"),
            )
            notes = [(note, note.get(at)) for path, at in sources for note in pages(path)]
            notes = [(note, at) for note, at in notes if at and (note["body"] or "").strip()]
            commits = list(pages(f"{root}/commits")) if notes else []
            for note, at in notes:
                reason = left_out(note, at, pull, commits, may_write)
                if reason:
                    skipped[reason] += 1
                    continue
                kept += 1
                found.append({
                    "url": note["html_url"],
                    "author": note["user"]["login"],
                    "repository": repository,
                    "pull_request": pull["number"],
                    "pull_request_title": pull["title"],
                    "path": note.get("path", ""),
                    "diff": note.get("diff_hunk", "")[-MAX_TEXT:],
                    "text": note["body"][:MAX_TEXT],
                })
        print(f"{repository}: {len(pulls)} pull requests merged since {since}, with {kept} corrections")
        for reason, count in sorted(skipped.items()):
            print(f"  left out {count} {reason}")
    return found


def collect():
    if os.environ.get("JIDOKA_FORGE_KIND") != "github":
        fail("this pipeline reads pull requests on GitHub only")
    CORRECTIONS.write_text(json.dumps(corrections(number("DAYS", 1)), indent=2))


def proposed(known, threshold):
    try:
        lessons = json.loads(LESSONS.read_text())
        lessons = [(" ".join(lesson["statement"].split()), sorted(set(lesson["comments"]))) for lesson in lessons]
    except (OSError, ValueError, TypeError, KeyError, AttributeError) as problem:
        fail(f"the agent wrote no valid lessons.json: {problem!r}")
    if len(lessons) > MAX_LESSONS:
        fail(f"the agent proposes {len(lessons)} lessons, and a pass proposes at most {MAX_LESSONS}")
    for statement, urls in lessons:
        if not statement or len(statement) > MAX_STATEMENT:
            fail(f"each lesson needs a statement of 1 to {MAX_STATEMENT} characters")
        unknown = [url for url in urls if url not in known]
        if unknown:
            fail(f"a lesson cites {unknown[0]!r}, which is not one of the corrections")
        if len({pull_of(known[url]) for url in urls}) < threshold:
            fail(f"a lesson needs comments on {threshold} pull requests or more: {statement!r}")
    return lessons


def pull_of(correction):
    return correction["repository"], correction["pull_request"]


def commit_changes():
    run("git", "add", "-A", "factory")
    if run("git", "diff", "--cached", "--name-only"):
        run("git", "commit", "--quiet", "-m", "Propose lessons from review comments")
    base = os.environ.get("JIDOKA_BASE_REF") or "origin/HEAD"
    changed = run("git", "diff", "--name-only", "--no-renames", "-z", f"{base}...HEAD").split("\0")[:-1]
    for path in changed:
        if not MAY_CHANGE.fullmatch(path):
            fail(f"the branch changes {path}, and a lesson changes only rules.md files and skills under factory/")
    return changed


def body(lessons, known):
    lines = [
        "People asked for the same thing on more than one merged pull request. Each lesson links every comment that it"
        " comes from. No lesson reaches an agent until a person merges this pull request.",
    ]
    for position, (statement, urls) in enumerate(lessons, 1):
        cited = [known[url] for url in urls]
        scope = ", ".join(f"`{repository}`" for repository in sorted({each["repository"] for each in cited}))
        # In a code span, an agent's text can hold no link, mention or closing keyword.
        lines += ["", f"## Lesson {position}", "", "`" + statement.replace("`", "'") + "`", "", f"From review in {scope}:", ""]
        lines += [f"- [{each['author']} on {each['repository']}#{each['pull_request']}]({each['url']})" for each in cited]
    return "\n".join(lines) + "\n"


def propose():
    known = {each["url"]: each for each in corrections(number("DAYS", 1) + 1)}
    lessons = proposed(known, number("THRESHOLD", 2))
    changed = commit_changes()
    if not lessons and not changed:
        (CONTROL / "result.md").write_text("The review comments teach no new lesson.\n")
        return
    if not lessons or not changed:
        fail("the agent must change the factory for the lessons that it lists, and for nothing else")
    text = CONTROL / "pr-body.md"
    text.write_text(body(lessons, known))
    run("jidoka", "push")
    title = f"Propose {len(lessons)} lesson{'s' if len(lessons) > 1 else ''} from review comments"
    url = run("jidoka", "pr", "open", "--title", title, "--body-file", str(text)).strip()
    (CONTROL / "result.md").write_text(f"Opened: {url}\n")


if __name__ == "__main__":
    commands = {"collect": collect, "propose": propose}
    if len(sys.argv) != 2 or sys.argv[1] not in commands:
        fail("say collect or propose")
    commands[sys.argv[1]]()
