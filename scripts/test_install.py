"""Tests for the shell installer script.

Each test runs offline against a local HTTP server so the scripts run as they do in CI and production without the network.
"""

import hashlib
import http.server
import io
import json
import os
import pathlib
import platform
import subprocess
import tarfile
import tempfile
import threading
import unittest

SCRIPTS = pathlib.Path(__file__).resolve().parent
REPO_ROOT = SCRIPTS.parent


def host_target():
    sys_name = platform.system()
    if sys_name == "Linux":
        goos = "linux"
    elif sys_name == "Darwin":
        goos = "darwin"
    else:
        raise unittest.SkipTest(f"unsupported OS for install.sh: {sys_name}")

    machine = platform.machine().lower()
    if machine in ("x86_64", "amd64"):
        goarch = "amd64"
    elif machine in ("arm64", "aarch64"):
        goarch = "arm64"
    else:
        raise unittest.SkipTest(f"unsupported architecture for install.sh: {machine}")

    return goos, goarch


def build_tarball(binary_bytes):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tf:
        info = tarfile.TarInfo(name="jidoka")
        info.size = len(binary_bytes)
        info.mode = 0o755
        tf.addfile(info, io.BytesIO(binary_bytes))
    return buf.getvalue()


class InstallScriptTest(unittest.TestCase):
    def setUp(self):
        self.goos, self.goarch = host_target()
        self.tmp = tempfile.TemporaryDirectory()
        self.install_dir = pathlib.Path(self.tmp.name) / "bin"
        # Fake commands go first on PATH, so the tests never reach a real gh or curl.
        self.fake_bin = pathlib.Path(self.tmp.name) / "fake-bin"
        self.fake_bin.mkdir()
        self.calls = pathlib.Path(self.tmp.name) / "calls"
        self.fake_gh(signed_in=False)

        self.routes = {}
        routes = self.routes

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                entry = routes.get(self.path)
                if entry is None:
                    self.send_response(404)
                    self.end_headers()
                    return
                body = entry if isinstance(entry, bytes) else entry.encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, format, *args):
                pass

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)
        self.tmp.cleanup()

    def register_release(self, version, payload, corrupt_checksum=False):
        release_name = version.removeprefix("v")
        archive_name = f"jidoka_{release_name}_{self.goos}_{self.goarch}.tar.gz"
        archive = build_tarball(payload)
        digest = "0" * 64 if corrupt_checksum else hashlib.sha256(archive).hexdigest()
        self.routes[f"/downloads/{version}/checksums.txt"] = f"{digest}  {archive_name}\n"
        self.routes[f"/downloads/{version}/{archive_name}"] = archive

    def fake_command(self, name, body):
        command = self.fake_bin / name
        command.write_text(f'#!/bin/sh\necho "{name} $*" >> "{self.calls}"\n{body}\n')
        command.chmod(0o755)

    def fake_gh(self, signed_in, verifies=True):
        self.fake_command(
            "gh",
            f'case "$1" in auth) exit {0 if signed_in else 1} ;; attestation) exit {0 if verifies else 1} ;; esac\nexit 2',
        )

    def recorded_calls(self, name):
        if not self.calls.exists():
            return []
        return [line for line in self.calls.read_text().splitlines() if line.startswith(name + " ")]

    def run_installer(self, extra_env=None, local_server=True):
        env = {
            **os.environ,
            "PATH": f"{self.fake_bin}:{os.environ.get('PATH', '')}",
            "JIDOKA_INSTALL_DIR": str(self.install_dir),
        }
        if local_server:
            env["JIDOKA_API_BASE"] = f"http://127.0.0.1:{self.port}/api"
            env["JIDOKA_RELEASE_BASE"] = f"http://127.0.0.1:{self.port}/downloads"
        if extra_env:
            env.update(extra_env)
        return subprocess.run(
            ["sh", str(SCRIPTS / "install.sh")],
            env=env,
            text=True,
            capture_output=True,
        )

    def test_installs_latest_stable_release(self):
        self.routes["/api/releases/latest"] = json.dumps({"tag_name": "v0.5.0"})
        self.register_release("v0.5.0", b"#!/bin/sh\necho stable-0.5.0\n")

        res = self.run_installer()
        self.assertEqual(res.returncode, 0, res.stderr)
        installed = self.install_dir / "jidoka"
        self.assertEqual(installed.read_bytes(), b"#!/bin/sh\necho stable-0.5.0\n")
        self.assertEqual(installed.stat().st_mode & 0o777, 0o755)
        self.assertIn("Installed jidoka v0.5.0", res.stdout)

    def test_installs_pinned_version(self):
        self.register_release("v0.4.2", b"pinned-binary")
        res = self.run_installer({"JIDOKA_VERSION": "v0.4.2"})
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual((self.install_dir / "jidoka").read_bytes(), b"pinned-binary")

    def test_checksum_mismatch_leaves_existing_binary_untouched(self):
        self.install_dir.mkdir(parents=True)
        existing = self.install_dir / "jidoka"
        existing.write_bytes(b"original-binary")
        self.register_release("v0.5.0", b"tampered-binary", corrupt_checksum=True)

        res = self.run_installer({"JIDOKA_VERSION": "v0.5.0"})
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("checksum mismatch", res.stderr)
        self.assertEqual(existing.read_bytes(), b"original-binary")

    def test_verifies_build_provenance_when_gh_is_signed_in(self):
        self.fake_gh(signed_in=True, verifies=True)
        self.register_release("v0.5.0", b"attested-binary")

        res = self.run_installer({"JIDOKA_VERSION": "v0.5.0"})
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual((self.install_dir / "jidoka").read_bytes(), b"attested-binary")
        [call] = self.recorded_calls("gh attestation")
        self.assertIn(f"jidoka_0.5.0_{self.goos}_{self.goarch}.tar.gz", call)
        self.assertIn("--repo LeonBerner/jidoka", call)
        self.assertIn("--signer-workflow LeonBerner/jidoka/.github/workflows/release.yml", call)

    def test_refuses_an_archive_whose_provenance_does_not_verify(self):
        self.install_dir.mkdir(parents=True)
        existing = self.install_dir / "jidoka"
        existing.write_bytes(b"original-binary")
        self.fake_gh(signed_in=True, verifies=False)
        self.register_release("v0.5.0", b"unattested-binary")

        res = self.run_installer({"JIDOKA_VERSION": "v0.5.0"})
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("build provenance", res.stderr)
        self.assertEqual(existing.read_bytes(), b"original-binary")

    def test_skips_the_provenance_check_without_a_signed_in_gh(self):
        self.register_release("v0.5.0", b"binary")

        res = self.run_installer({"JIDOKA_VERSION": "v0.5.0"})
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn("Skipping the build provenance check", res.stdout)
        self.assertEqual(self.recorded_calls("gh attestation"), [])

    def test_downloads_only_over_https_with_tls_1_2_or_newer(self):
        self.fake_command("curl", "exit 22")

        res = self.run_installer({"JIDOKA_VERSION": "v0.5.0"}, local_server=False)
        self.assertNotEqual(res.returncode, 0)
        calls = self.recorded_calls("curl")
        self.assertTrue(calls, res.stderr)
        for call in calls:
            self.assertIn("--proto =https --tlsv1.2", call)
            self.assertIn("https://github.com/LeonBerner/jidoka/releases/download/v0.5.0/", call)

    def test_runs_nothing_until_the_whole_script_has_arrived(self):
        lines = [line for line in (SCRIPTS / "install.sh").read_text().splitlines() if line.strip()]
        self.assertEqual(lines[-1], 'main "$@"')

    def test_root_install_script_matches_scripts_copy(self):
        scripts_copy = (SCRIPTS / "install.sh").read_bytes()
        root_copy = (REPO_ROOT / "install.sh").read_bytes()
        self.assertEqual(
            scripts_copy,
            root_copy,
            "install.sh must match scripts/install.sh",
        )


if __name__ == "__main__":
    unittest.main()
