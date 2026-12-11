import json
import re
import shutil
import subprocess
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
            [BASH, "-c", 'source "$1"; step_variables; runner_yaml', "_", str(ENTRYPOINT)],
            env={"PATH": "/usr/bin:/bin", **env},
            capture_output=True,
            text=True,
        )

    def env_line(self, result):
        self.assertEqual(result.returncode, 0, result.stderr)
        return re.search(r"(?m)^env: \[(.*)\]$", result.stdout).group(1)

    def test_steps_get_each_agent_credential_that_is_set(self):
        result = self.runner_yaml(CLAUDE_CODE_OAUTH_TOKEN="a", OPENAI_API_KEY="b", ANTHROPIC_API_KEY="")
        self.assertEqual(self.env_line(result), "CLAUDE_CODE_OAUTH_TOKEN,OPENAI_API_KEY")

    def test_steps_get_no_variables_without_credentials(self):
        self.assertEqual(self.env_line(self.runner_yaml()), "")

    def test_jidoka_runner_env_adds_names_once(self):
        result = self.runner_yaml(ANTHROPIC_API_KEY="a", LINEAR_API_KEY="b", NPM_TOKEN="c", JIDOKA_RUNNER_ENV="LINEAR_API_KEY, NPM_TOKEN,,ANTHROPIC_API_KEY")
        self.assertEqual(self.env_line(result), "ANTHROPIC_API_KEY,LINEAR_API_KEY,NPM_TOKEN")

    def test_a_name_in_jidoka_runner_env_that_is_not_set_stops_the_start(self):
        result = self.runner_yaml(LINEAR_API_KEY="b", JIDOKA_RUNNER_ENV="LINEAR_API_KEY,NPM_TOKEN")
        self.assertEqual(result.returncode, 1)
        self.assertIn("JIDOKA_RUNNER_ENV names NPM_TOKEN, which is not set", result.stderr)
        self.assertEqual(result.stdout, "")

    def test_a_name_that_is_not_a_variable_stops_the_start(self):
        result = self.runner_yaml(JIDOKA_RUNNER_ENV="*")
        self.assertEqual(result.returncode, 1)
        self.assertIn("JIDOKA_RUNNER_ENV: * is not a variable name", result.stderr)

    def test_the_runner_starts_steps_as_the_step_user_with_two_slots(self):
        result = self.runner_yaml()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("control_plane: http://127.0.0.1:7331\n", result.stdout)
        self.assertIn("token_file: /data/.jidoka/runner.token\n", result.stdout)
        self.assertIn("step_user: jidoka-step\n", result.stdout)
        self.assertIn("slots: 2\n", result.stdout)
        self.assertNotIn("sandbox", result.stdout)

    def test_slots_and_the_sandbox_follow_their_variables(self):
        result = self.runner_yaml(JIDOKA_SLOTS="3", JIDOKA_SANDBOX="true")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("slots: 3\n", result.stdout)
        self.assertIn("sandbox:\n  enabled: true\n", result.stdout)

    def test_bad_slots_or_sandbox_values_stop_the_start(self):
        for env, message in [({"JIDOKA_SLOTS": "0"}, "JIDOKA_SLOTS"), ({"JIDOKA_SLOTS": "two"}, "JIDOKA_SLOTS"), ({"JIDOKA_SANDBOX": "yes"}, "JIDOKA_SANDBOX")]:
            result = self.runner_yaml(**env)
            self.assertEqual(result.returncode, 1, env)
            self.assertIn(message, result.stderr)


class ImageTests(unittest.TestCase):
    def test_the_release_publishes_jidoka_and_both_runners_from_this_dockerfile(self):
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
        package = json.loads((ROOT / "internal" / "controlplane" / "web" / "package.json").read_text(encoding="utf-8"))
        version = package["devDependencies"]["@playwright/test"]
        pinned = re.search(r"(?m)^ARG PLAYWRIGHT_VERSION=(\S+)$", (HERE / "Dockerfile").read_text(encoding="utf-8")).group(1)
        self.assertEqual(pinned, version, "bump PLAYWRIGHT_VERSION in deploy/docker/Dockerfile with @playwright/test")


if __name__ == "__main__":
    unittest.main()
