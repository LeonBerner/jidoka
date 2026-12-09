import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SYSTEMD_DIR = Path(__file__).resolve().parent

# Directives both services need: neither writes outside its own home or
# gains privileges, and neither sees another user's home or processes.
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
        control_plane = service("jidoka-control-plane.service")
        runner = service("jidoka-runner.service")
        self.assertEqual(control_plane["User"], "jidoka")
        self.assertEqual(runner["User"], "jidoka-runner")
        self.assertNotEqual(control_plane["Group"], runner["Group"])

    def test_each_service_is_hardened_and_writes_only_its_own_home(self):
        for name, home in (("jidoka-control-plane.service", "/home/jidoka"), ("jidoka-runner.service", "/home/jidoka-runner")):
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
        unit = (SYSTEMD_DIR / "jidoka-runner.service").read_text(encoding="utf-8")
        path = re.search(r"(?m)^Environment=PATH=(.*)$", unit).group(1).split(":")
        self.assertEqual(path[0], "/opt/jidoka-agents/.local/bin")
        self.assertFalse([entry for entry in path if entry.startswith("/home/")], path)
        script = (ROOT / "scripts" / "setup-vm.sh").read_text(encoding="utf-8")
        self.assertIn("agent_home=/opt/jidoka-agents", script)
        self.assertNotRegex(script, r"runuser -u \"\$runner_user\" -- env HOME=\"\$runner_home\"\s+\\\s+bash -c 'curl")
        self.assertNotRegex(script, r"ln -s\S* .*/usr/local/bin")

    def test_the_runner_sandboxes_every_step(self):
        # bwrap mounts a fresh /proc for each step, which each of these
        # prevents, with the rest of the unit, under systemd 255.
        runner = service("jidoka-runner.service")
        for key in ("ProtectKernelTunables", "ProtectKernelLogs", "ProtectHostname"):
            self.assertNotEqual(runner.get(key), "yes", key)
        script = (ROOT / "scripts" / "setup-vm.sh").read_text(encoding="utf-8")
        self.assertRegex(script, r"apt-get install -y [^\n]*\bbubblewrap\b")
        self.assertIn("jidoka init --sandbox", script)


if __name__ == "__main__":
    unittest.main()
