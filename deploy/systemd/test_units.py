import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SYSTEMD_DIR = Path(__file__).resolve().parent

SHARED_HARDENING = {
    "UMask": "0077",
    "NoNewPrivileges": "yes",
    "ProtectSystem": "strict",
    "ProtectHome": "tmpfs",
    "PrivateTmp": "yes",
    "ProtectProc": "invisible",
    "RestrictSUIDSGID": "yes",
    "CapabilityBoundingSet": "",
}


def service(name):
    """The [Service] section of a unit, as a mapping of directive to value."""
    text = (SYSTEMD_DIR / name).read_text(encoding="utf-8")
    section = re.search(r"(?ms)^\[Service\]\n(.*?)(?=^\[|\Z)", text).group(1)
    directives = {}
    for line in section.splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        key, _, value = line.partition("=")
        directives.setdefault(key, value)
    return directives


class SystemdUnitTests(unittest.TestCase):
    def test_the_runner_and_control_plane_run_as_different_users(self):
        control_plane = service("tsune-control-plane.service")
        runner = service("tsune-runner.service")
        self.assertEqual(control_plane["User"], "tsune")
        self.assertEqual(runner["User"], "tsune-runner")
        self.assertNotEqual(control_plane["Group"], runner["Group"])

    def test_each_service_is_hardened_and_writes_only_its_own_home(self):
        for name, home in (("tsune-control-plane.service", "/home/tsune"), ("tsune-runner.service", "/home/tsune-runner")):
            with self.subTest(unit=name):
                directives = service(name)
                for key, value in SHARED_HARDENING.items():
                    self.assertEqual(directives.get(key), value, f"{name}: {key}")
                self.assertEqual(directives["BindPaths"], home)
                self.assertEqual(directives["ReadWritePaths"], home)
                self.assertEqual(directives["WorkingDirectory"], home)

    def test_the_runner_runs_agents_no_step_can_replace(self):
        # root installs the agents outside the runner's home, so a step,
        # which runs as the runner's user, cannot change what a later run
        # starts. The sandbox never mounts a PATH entry inside that home.
        unit = (SYSTEMD_DIR / "tsune-runner.service").read_text(encoding="utf-8")
        path = re.search(r"(?m)^Environment=PATH=(.*)$", unit).group(1).split(":")
        self.assertEqual(path[0], "/opt/tsune-agents/.local/bin")
        self.assertFalse([entry for entry in path if entry.startswith("/home/")], path)
        script = (ROOT / "scripts" / "setup-vm.sh").read_text(encoding="utf-8")
        self.assertIn("agent_home=/opt/tsune-agents", script)
        self.assertNotRegex(script, r"runuser -u \"\$runner_user\" -- env HOME=\"\$runner_home\"\s+\\\s+bash -c 'curl")
        self.assertNotRegex(script, r"ln -s\S* .*/usr/local/bin")

    def test_the_runner_sandboxes_every_step(self):
        # bwrap mounts a fresh /proc for each step, which each of these
        # prevents, with the rest of the unit, under systemd 255.
        runner = service("tsune-runner.service")
        for key in ("ProtectKernelTunables", "ProtectKernelLogs", "ProtectHostname"):
            self.assertNotEqual(runner.get(key), "yes", key)
        script = (ROOT / "scripts" / "setup-vm.sh").read_text(encoding="utf-8")
        self.assertRegex(script, r"apt-get install -y [^\n]*\bbubblewrap\b")
        self.assertIn("tsune init --sandbox", script)

    def test_a_unit_names_no_settings(self):
        # test_setup_vm.py runs the script and checks the folder that each unit reads.
        for name in ("tsune-control-plane.service", "tsune-runner.service"):
            self.assertNotIn("--config", service(name)["ExecStart"])

    def test_a_stop_reaches_the_runner_alone_and_gives_it_time(self):
        runner = service("tsune-runner.service")
        self.assertEqual(runner["KillMode"], "mixed")
        timeout = re.fullmatch(r"(\d+)s", runner["TimeoutStopSec"])
        self.assertIsNotNone(timeout, runner["TimeoutStopSec"])
        source = (ROOT / "internal" / "runner" / "runner.go").read_text(encoding="utf-8")
        grace = re.search(r"(?m)^\s*stopGrace\s*=\s*(\d+) \* time\.Second$", source)
        self.assertIsNotNone(grace, "stopGrace in internal/runner/runner.go")
        # Each step gets its stop grace, and then the runner kills and checks what is left.
        self.assertGreaterEqual(int(timeout.group(1)), 10 * int(grace.group(1)))


if __name__ == "__main__":
    unittest.main()
