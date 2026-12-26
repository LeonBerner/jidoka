import json
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
ENTRYPOINT = HERE / "entrypoint.sh"


def bash_version():
    bash = shutil.which("bash")
    if bash is None:
        return None, ()
    out = subprocess.run([bash, "-c", "echo ${BASH_VERSINFO[0]}.${BASH_VERSINFO[1]}"], capture_output=True, text=True).stdout
    return bash, tuple(int(part) for part in out.strip().split("."))


BASH, VERSION = bash_version()


@unittest.skipUnless(BASH and VERSION >= (4, 4), "the entrypoint runs on the image's bash 5; this host's bash is older")
class RunnerConfigTests(unittest.TestCase):
    """The entrypoint turns the container's environment into runner.yaml."""

    def runner_yaml(self, **env):
        return subprocess.run(
            [BASH, "-c", 'source "$1"; step_variables; step_users; acp_programs; runner_yaml', "_", str(ENTRYPOINT)],
            env={"PATH": "/usr/bin:/bin", **env},
            capture_output=True,
            text=True,
        )

    def env_line(self, result):
        self.assertEqual(result.returncode, 0, result.stderr)
        return re.search(r"(?m)^env: \[(.*)\]$", result.stdout).group(1)

    def test_the_runner_keeps_each_agent_credential_that_is_set(self):
        result = self.runner_yaml(CLAUDE_CODE_OAUTH_TOKEN="a", OPENAI_API_KEY="b", ANTHROPIC_API_KEY="")
        self.assertEqual(self.env_line(result), "")
        self.assertIn(
            "credentials:\n"
            "  - name: CLAUDE_CODE_OAUTH_TOKEN\n    hosts: [api.anthropic.com]\n"
            "  - name: OPENAI_API_KEY\n    hosts: [api.openai.com,chatgpt.com]\n",
            result.stdout,
        )
        self.assertNotIn("ANTHROPIC_API_KEY", result.stdout)

    def test_steps_get_no_variables_without_credentials(self):
        result = self.runner_yaml()
        self.assertEqual(self.env_line(result), "")
        self.assertNotIn("credentials", result.stdout)

    def test_tsune_runner_env_adds_names_once(self):
        result = self.runner_yaml(ANTHROPIC_API_KEY="a", LINEAR_API_KEY="b", NPM_TOKEN="c", TSUNE_RUNNER_ENV="LINEAR_API_KEY, NPM_TOKEN,,ANTHROPIC_API_KEY")
        self.assertEqual(self.env_line(result), "LINEAR_API_KEY,NPM_TOKEN,ANTHROPIC_API_KEY")
        self.assertNotIn("credentials", result.stdout)

    def test_a_name_in_tsune_runner_env_that_is_not_set_stops_the_start(self):
        result = self.runner_yaml(LINEAR_API_KEY="b", TSUNE_RUNNER_ENV="LINEAR_API_KEY,NPM_TOKEN")
        self.assertEqual(result.returncode, 1)
        self.assertIn("TSUNE_RUNNER_ENV names NPM_TOKEN, which is not set", result.stderr)
        self.assertEqual(result.stdout, "")

    def test_a_name_that_is_not_a_variable_stops_the_start(self):
        result = self.runner_yaml(TSUNE_RUNNER_ENV="*")
        self.assertEqual(result.returncode, 1)
        self.assertIn("TSUNE_RUNNER_ENV: * is not a variable name", result.stderr)

    def test_the_runner_has_two_slots_each_with_a_step_user_of_its_own(self):
        result = self.runner_yaml()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("control_plane: http://127.0.0.1:7331\n", result.stdout)
        self.assertIn("token_file: /data/state/runner.token\n", result.stdout)
        self.assertIn("slots: 2\n", result.stdout)
        self.assertIn("step_users: [tsune-step-1,tsune-step-2]\n", result.stdout)
        self.assertNotIn("sandbox", result.stdout)

    def test_slots_and_the_sandbox_follow_their_variables(self):
        result = self.runner_yaml(TSUNE_SLOTS="3", TSUNE_SANDBOX="true")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("slots: 3\n", result.stdout)
        self.assertIn("step_users: [tsune-step-1,tsune-step-2,tsune-step-3]\n", result.stdout)
        self.assertIn("sandbox:\n  enabled: true\n", result.stdout)

    def test_the_runner_offers_the_acp_programs_tsune_runner_acp_names(self):
        result = self.runner_yaml()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("acp:", result.stdout)
        result = self.runner_yaml(TSUNE_RUNNER_ACP="opencode, gemini,,cursor-agent")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("acp: [opencode,gemini,cursor-agent]\n", result.stdout)

    def test_a_name_in_tsune_runner_acp_that_is_not_a_program_stops_the_start(self):
        result = self.runner_yaml(TSUNE_RUNNER_ACP="opencode,/opt/bin/gemini")
        self.assertEqual(result.returncode, 1)
        self.assertIn("TSUNE_RUNNER_ACP: /opt/bin/gemini is not a program name", result.stderr)
        self.assertEqual(result.stdout, "")

    def test_bad_slots_or_sandbox_values_stop_the_start(self):
        for env, message in [({"TSUNE_SLOTS": "0"}, "TSUNE_SLOTS"), ({"TSUNE_SLOTS": "two"}, "TSUNE_SLOTS"), ({"TSUNE_SANDBOX": "yes"}, "TSUNE_SANDBOX")]:
            result = self.runner_yaml(**env)
            self.assertEqual(result.returncode, 1, env)
            self.assertIn(message, result.stderr)


@unittest.skipUnless(BASH and VERSION >= (4, 4), "the entrypoint runs on the image's bash 5; this host's bash is older")
class RunnerProcessTests(unittest.TestCase):
    """The runner runs as root with the container's environment, less what only the control plane may hold."""

    def test_the_arguments_of_the_container_are_flags_of_tsune_start(self):
        for arguments in [[], ["--commands-token-file=/data/state/commands.token", "--role", "a b"]]:
            result = subprocess.run(
                [BASH, "-c", 'source "$1"; shift; variables=(); kept=(); control_plane_command "$@"; printf "%s\\n" "${start[@]}"', "_", str(ENTRYPOINT), *arguments],
                capture_output=True,
                text=True,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout.splitlines()[-3 - len(arguments):], ["start", "--config", "/data/config.yaml", *arguments])

    def test_the_runner_never_holds_the_proxys_secret(self):
        result = subprocess.run(
            [BASH, "-c", 'source "$1"; tsune=/usr/bin/env; runner_command; "${as_runner[@]}"', "_", str(ENTRYPOINT)],
            env={"PATH": "/usr/bin:/bin", "TSUNE_PROXY_SECRET": "s" * 32, "ANTHROPIC_API_KEY": "a"},
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        environment = dict(line.split("=", 1) for line in result.stdout.splitlines())
        self.assertNotIn("TSUNE_PROXY_SECRET", environment)
        self.assertEqual(environment.get("ANTHROPIC_API_KEY"), "a")
        self.assertEqual(environment.get("HOME"), "/root")


@unittest.skipUnless(BASH and VERSION >= (4, 4), "the entrypoint runs on the image's bash 5; this host's bash is older")
class StepUserTests(unittest.TestCase):
    """The entrypoint creates a step user for each slot, and only the ones that are missing."""

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.bin = Path(directory.name) / "bin"
        self.bin.mkdir()
        self.accounts = Path(directory.name) / "accounts"
        self.calls = Path(directory.name) / "calls"
        fakes = {
            "getent": 'grep -qx "$1 $2" "$ACCOUNTS"',
            "groupadd": 'echo "groupadd $*" >>"$CALLS"; echo "group ${!#}" >>"$ACCOUNTS"',
            "useradd": 'echo "useradd $*" >>"$CALLS"; echo "passwd ${!#}" >>"$ACCOUNTS"',
        }
        for name, body in fakes.items():
            path = self.bin / name
            path.write_text(f"#!{BASH}\n{body}\n", encoding="utf-8")
            path.chmod(0o755)

    def create_step_users(self, slots):
        result = subprocess.run(
            [BASH, "-c", 'source "$1"; step_users; create_step_users', "_", str(ENTRYPOINT)],
            env={"PATH": f"{self.bin}:/usr/bin:/bin", "TSUNE_SLOTS": slots, "ACCOUNTS": str(self.accounts), "CALLS": str(self.calls)},
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls.read_text(encoding="utf-8").splitlines() if self.calls.exists() else []
        self.calls.unlink(missing_ok=True)
        return calls

    def test_each_missing_step_user_gets_a_group_and_a_uid_of_its_own(self):
        # A start that stopped between groupadd and useradd left tsune-step-2 half made.
        self.accounts.write_text("group tsune-step-1\npasswd tsune-step-1\ngroup tsune-step-2\n", encoding="utf-8")
        user = "--no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin"
        self.assertEqual(
            self.create_step_users("3"),
            [
                f"useradd --uid 2002 --gid 2002 {user} tsune-step-2",
                "groupadd --gid 2003 tsune-step-3",
                f"useradd --uid 2003 --gid 2003 {user} tsune-step-3",
            ],
        )
        self.assertEqual(self.create_step_users("3"), [])


class WrapperTests(unittest.TestCase):
    """docker exec runs tsune in the container through the wrapper, as root or as the user tsune."""

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        root = Path(directory.name).resolve()
        self.data = root / "data"
        self.data.mkdir()
        self.bin = root / "bin"
        self.bin.mkdir()
        self.calls = root / "calls"
        self.program = root / "tsune-program"
        text = (HERE / "tsune").read_text(encoding="utf-8")
        for path, fake in (("/usr/local/bin/tsune", self.program), ("/data", self.data)):
            self.assertIn(path, text)
            text = re.sub(re.escape(path) + r"(?![\w-])", str(fake), text)
        self.wrapper = root / "wrapper"
        fakes = {
            self.wrapper: text,
            self.program: '#!/bin/sh\necho "HOME=$HOME"\nfor word in "$@"; do echo "$word"; done\n',
            self.bin / "id": '#!/bin/sh\necho "$FAKE_UID"\n',
            self.bin / "setpriv": '#!/bin/sh\nwhile [ "${1#--}" != "$1" ]; do echo "$1" >>"$CALLS"; shift; done\nexec "$@"\n',
        }
        for path, body in fakes.items():
            path.write_text(body, encoding="utf-8")
            path.chmod(0o755)

    def run_wrapper(self, uid, *arguments):
        self.calls.unlink(missing_ok=True)
        result = subprocess.run(
            ["/bin/sh", str(self.wrapper), *arguments],
            env={"PATH": f"{self.bin}:/usr/bin:/bin", "HOME": "/root", "FAKE_UID": str(uid), "CALLS": str(self.calls)},
            cwd="/",
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        home, *words = result.stdout.splitlines()
        dropped = self.calls.read_text(encoding="utf-8").split() if self.calls.exists() else []
        return home, words, dropped

    def test_a_command_of_root_runs_as_tsune_with_the_configuration_of_the_container(self):
        home, words, dropped = self.run_wrapper(0, "token", "create", "two words")
        self.assertEqual(home, f"HOME={self.data}")
        self.assertEqual(words, ["--config", f"{self.data}/config.yaml", "token", "create", "two words"])
        for option in ("--reuid=tsune", "--regid=tsune", "--init-groups", "--bounding-set=-all", "--no-new-privs"):
            self.assertIn(option, dropped)

    def test_a_command_of_the_user_tsune_has_the_same_configuration(self):
        home, words, dropped = self.run_wrapper(7331, "token", "list")
        self.assertEqual(home, f"HOME={self.data}")
        self.assertEqual(words, ["--config", f"{self.data}/config.yaml", "token", "list"])
        self.assertEqual(dropped, [], "the user tsune cannot change to another user")

    def test_init_writes_to_the_folder_that_the_container_reads(self):
        data = str(self.data)
        for given, want in (
            (["init"], ["init", data]),
            (["init", "--repo", "owner/name"], ["init", data, "--repo", "owner/name"]),
            (["init", data, "--repo", "owner/name"], ["init", data, "--repo", "owner/name"]),
        ):
            for uid in (0, 7331):
                with self.subTest(given=given, uid=uid):
                    self.assertEqual(self.run_wrapper(uid, *given)[1], want)

    def test_a_runner_command_reads_the_file_of_the_runner_as_root(self):
        _, words, dropped = self.run_wrapper(0, "runner", "check", "--repo", "owner/name")
        self.assertEqual(words, ["--config", "/etc/tsune/runner.yaml", "runner", "check", "--repo", "owner/name"])
        self.assertEqual(dropped, [], "only root can read the file of the runner")


class ImageTests(unittest.TestCase):
    def test_the_release_publishes_tsune_and_both_runners_from_this_dockerfile(self):
        workflow = (ROOT / ".github" / "workflows" / "release.yml").read_text(encoding="utf-8")
        self.assertRegex(workflow, r'suffix: ""\n\s+file: deploy/docker/Dockerfile\n')
        self.assertRegex(workflow, r"suffix: -runner\n\s+file: deploy/docker/Dockerfile\n\s+target: runner\n")
        self.assertRegex(workflow, r"suffix: -runner-browser\n\s+file: deploy/docker/Dockerfile\n\s+target: runner-browser\n")
        self.assertIn("target: ${{ matrix.image.target }}", workflow)

    def test_a_build_without_a_target_is_the_one_container_image(self):
        stages = re.findall(r"(?m)^FROM .*$", (HERE / "Dockerfile").read_text(encoding="utf-8"))
        self.assertIn("FROM runner AS runner-browser", stages)
        self.assertEqual(stages[-1], "FROM runner")

    def test_the_browser_runner_has_the_browsers_of_the_web_apps_playwright(self):
        package = json.loads((ROOT / "web" / "package.json").read_text(encoding="utf-8"))
        version = package["devDependencies"]["@playwright/test"]
        pinned = re.search(r"(?m)^ARG PLAYWRIGHT_VERSION=(\S+)$", (HERE / "Dockerfile").read_text(encoding="utf-8")).group(1)
        self.assertEqual(pinned, version, "bump PLAYWRIGHT_VERSION in deploy/docker/Dockerfile with @playwright/test")


if __name__ == "__main__":
    unittest.main()
