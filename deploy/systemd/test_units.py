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

    def test_the_runner_finds_its_agents_without_links_in_roots_path(self):
        unit = (SYSTEMD_DIR / "jidoka-runner.service").read_text(encoding="utf-8")
        self.assertRegex(unit, r"(?m)^Environment=PATH=/home/jidoka-runner/\.local/bin:")
        script = (ROOT / "scripts" / "setup-vm.sh").read_text(encoding="utf-8")
        self.assertNotRegex(script, r"ln -s\S* .*/usr/local/bin")
        self.assertIn("runner_user=jidoka-runner", script)


if __name__ == "__main__":
    unittest.main()
