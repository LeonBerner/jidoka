import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]

FAKES = {
    "id": '[ "${1-}" != -u ] || echo 0',
    "sysctl": "echo 0",
    "getent": 'echo "$2:x:1:1::$ROOT/home/$2:/bin/bash"',
    "curl": """while [ $# -gt 0 ]; do
  case $1 in
  -o) file=$2; shift ;;
  http*) url=$1 ;;
  esac
  shift
done
[ -z "${file-}" ] || cp "$UNITS/${url##*/}" "$file\"""",
    "apt-get": "",
    "install": 'words=(); while [ $# -gt 0 ]; do case $1 in -o|-g) shift ;; *) words+=("$1") ;; esac; shift; done; exec /usr/bin/install "${words[@]}"',
    "runuser": """while [ "$1" != -- ]; do
  [ "$1" != -u ] || export ACCOUNT=$2
  shift
done
shift
exec "$@\"""",
    "tsune": """[ "$1" = init ] || exit 1
shift
folder=$HOME/.tsune
for word in "$@"; do case $word in -*) ;; *) folder=$word ;; esac; done
mkdir -p "$folder/state"
for name in config.yaml runner.yaml state/runner.token; do
  [ -e "$folder/$name" ] || echo made >"$folder/$name"
done""",
    "systemctl": """echo "$*" >>"$ROOT/calls"
command=$1; shift
for unit in "$@"; do
  unit=${unit%.service}
  case "$command $*" in
  try-restart*) [ ! -e "$ROOT/active-$unit" ] || echo "$unit" >>"$ROOT/started" ;;
  start*|restart*|reload-or-restart*|enable*--now*) echo "$unit" >>"$ROOT/started" ;;
  is-active*) [ -e "$ROOT/active-$unit" ] || exit 3 ;;
  esac
done""",
}

# Each of these programs opens the files that its arguments name.
OPENS = ("awk", "cat", "chown", "cp", "grep", "head", "install", "ln", "mkdir", "mv", "rm", "sed", "stat", "tail", "tee", "test", "touch")
LOGS = """echo "${ACCOUNT-root} ${0##*/} $*" >>"$ROOT/opens"
if [ "${0##*/}" = cat ]; then
  kind=read; [ $# != 0 ] || kind=write
  if [ -e "$ROOT/$kind-fails" ]; then
    PATH=/usr/bin:/bin
    cat "$@" | head -c 5
    echo "cat: the $kind fails" >&2
    exit 1
  fi
fi
"""


class SetupVMTests(unittest.TestCase):
    """The script runs here with a folder in place of the root of the machine."""

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
        for name in ("bin", "etc/systemd/system", "home/tsune", "home/tsune-runner", "opt/tsune-agents/.local/bin", "usr/local/bin"):
            (self.root / name).mkdir(parents=True)
        (self.root / "etc/os-release").write_text("ID=debian\n", encoding="utf-8")
        for name in OPENS:
            self.program(self.root / "bin" / name, LOGS + FAKES.get(name, 'PATH=/usr/bin:/bin; exec "${0##*/}" "$@"'))
        for name, body in FAKES.items():
            if name not in OPENS:
                self.program(self.root / "bin" / name, body)
        for name in ("codex", "claude"):
            self.program(self.root / "opt/tsune-agents/.local/bin" / name, "")
        text = (ROOT / "scripts" / "setup-vm.sh").read_text(encoding="utf-8")
        self.script = self.root / "setup-vm.sh"
        self.script.write_text(re.sub(r"(?<![\w/.:>}~])/(?=(?:etc|opt|usr/local|home)/)", f"{self.root}/", text), encoding="utf-8")

    def program(self, path, body):
        path.write_text(f"#!/bin/bash\n{body}\n", encoding="utf-8")
        path.chmod(0o755)

    def environment(self):
        return {"PATH": f"{self.root}/bin:/usr/bin:/bin", "HOME": str(self.root), "ROOT": str(self.root), "UNITS": str(ROOT / "deploy" / "systemd"), "TSUNE_VERSION": "v1.0.0"}

    def set_up(self, fails=False):
        for name in ("started", "calls", "opens"):
            (self.root / name).unlink(missing_ok=True)
        result = subprocess.run(
            ["/bin/bash", str(self.script)],
            env=self.environment(),
            cwd=self.root,
            capture_output=True,
            text=True,
        )
        self.said = result.stdout + result.stderr
        if fails is not None:
            self.assertEqual(result.returncode != 0, fails, result.stdout + result.stderr)
        started = self.root / "started"
        return result.stdout, started.read_text(encoding="utf-8").split() if started.exists() else []

    def test_a_new_machine_has_no_account_so_the_control_plane_waits(self):
        output, started = self.set_up()
        for name in ("runner.yaml", "state/runner.token"):
            self.assertEqual(self.read(f"tsune-runner/.tsune/{name}"), "made\n")
            self.assertIsNone(self.read(f"tsune/.tsune/{name}"), "an agent of the control plane's user could read it")
        self.assertEqual(started, [], "without an account the unit ends and starts again every 5 seconds")
        self.assertNotIn("bootstrap complete", output)
        self.assertRegex(output, r"(?i)control plane[^.]*account|account[^.]*control plane")
        self.assertIn("TSUNE_GITHUB_HANDLE", output)
        self.assertRegex(output, r"systemctl (enable --now|start|restart) tsune-control-plane")

    def test_a_second_run_restarts_what_runs(self):
        self.set_up()
        for unit in ("tsune-control-plane", "tsune-runner"):
            (self.root / f"active-{unit}").touch()
        self.assertIn("tsune-control-plane", self.set_up()[1])

    def test_a_second_run_starts_nothing_that_a_person_stopped(self):
        self.set_up()
        self.assertEqual(self.set_up()[1], [])

    def start_command(self, unit):
        """The command that systemd runs, with the files that change the unit."""
        folder = self.root / "etc/systemd/system"
        lines = []
        for path in [folder / unit, *sorted((folder / f"{unit}.d").glob("*.conf"))]:
            lines += path.read_text(encoding="utf-8").splitlines()
        return [line for line in lines if line.startswith("ExecStart=/")][-1].replace(str(self.root), "")

    def write(self, files):
        for name, body in files.items():
            path = self.root / "home" / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(body, encoding="utf-8")

    def read(self, name):
        path = self.root / "home" / name
        return path.read_text(encoding="utf-8") if path.exists() else None

    def test_a_new_token_goes_where_the_runner_reads_it(self):
        self.set_up()
        for token_file in ("keys/token", f"{self.root}/home/tsune-runner/keys/token"):
            with self.subTest(token_file=token_file):
                self.write({"tsune-runner/.tsune/runner.yaml": f'token_file: "{token_file}"\n'})
                self.set_up()
                folder = "" if token_file.startswith("/") else ".tsune/"
                self.assertEqual(self.read(f"tsune-runner/{folder}keys/token"), "made\n")

    def test_a_new_token_goes_where_each_form_of_the_path_leads(self):
        self.set_up()
        for written, place in (
            ("token_file: ~/keys/token", "keys/token"),
            ('token_file: "~/my keys/token"  # of the runner', "my keys/token"),
            ("token_file: '~/my keys/token'", "my keys/token"),
            ("token_file: my keys/token", ".tsune/my keys/token"),
            ('token_file: "my keys/token"', ".tsune/my keys/token"),
            ("token_file:\tkeys/#1 # of the runner", ".tsune/keys/#1"),
            ("token_file: ~keys/token\r", ".tsune/~keys/token"),
            ("token_file:", ".tsune/state/runner.token"),
            ('token_file: ""\nslots: 2', ".tsune/state/runner.token"),
            ("# token_file: keys/token\nslots: 2 # and no token_file", ".tsune/state/runner.token"),
        ):
            with self.subTest(written=written):
                self.empty_the_homes()
                self.write({"tsune-runner/.tsune/runner.yaml": f"slots: 7\n{written}\n"})
                self.set_up()
                self.assertEqual(self.read(f"tsune-runner/{place}"), "made\n", self.said)

    def test_the_token_that_init_made_is_found_in_the_home_of_its_account(self):
        self.write({"tsune/.tsune/runner.yaml": 'token_file: "~/my keys/token"\n', "tsune/my keys/token": "mch_made\n"})
        self.set_up()
        self.assertEqual(self.read("tsune-runner/my keys/token"), "mch_made\n")
        self.assertIsNone(self.read("tsune/my keys/token"), "an agent of the control plane's user could read it")

    def test_a_path_that_the_script_cannot_read_stops_it_before_the_old_token_ends(self):
        for written in (
            'token_file: "keys\\ttoken"',
            "token_file: 'it''s/token'",
            'token_file: "keys #1/token"',
            "token_file: &key keys/token",
            "token_file: >-\n  keys/token",
            "token_file: keys/token\n\n  of the runner",
            "token_file:\n  keys/token",
            "token_file: ~",
            "token_file: null",
            "{slots: 2, token_file: keys/token}",
            '"token_file": keys/token',
            "? token_file\n: keys/token",
        ):
            with self.subTest(written=written):
                self.empty_the_homes()
                files = {"tsune-runner/.tsune/runner.yaml": f"{written}\n", "tsune-runner/.tsune/state/runner.token": "mch_old\n"}
                self.write(files)
                self.set_up(fails=True)
                self.assertRegex(self.said, r"token_file in \S*/home/tsune-runner/\.tsune/runner\.yaml")
                self.assertIsNone(self.read("tsune/.tsune/state/runner.token"), "init ran, so the token of the runner does not work now")
                self.assertEqual({name: self.read(name) for name in files}, files)

    def test_a_settings_file_of_the_control_plane_that_the_script_cannot_read_stops_it_before_the_old_token_ends(self):
        self.set_up()
        files = {"tsune/.tsune/runner.yaml": "token_file: >-\n  keys/token\n", "tsune-runner/.tsune/state/runner.token": "mch_old\n"}
        self.write(files)
        self.set_up(fails=True)
        self.assertRegex(self.said, r"token_file in \S*/home/tsune/\.tsune/runner\.yaml")
        self.assertIsNone(self.read("tsune/.tsune/state/runner.token"), "init ran, so the token of the runner does not work now")
        self.assertEqual({name: self.read(name) for name in files}, files)

    def opened_by(self, program):
        """The account and the arguments of each call of the program."""
        lines = (self.root / "opens").read_text(encoding="utf-8").replace(str(self.root), "").splitlines()
        calls = [line.split(" ", 2) for line in lines]
        return [(account, arguments) for account, name, arguments in calls if name == program]

    def test_each_account_reads_and_deletes_only_its_own(self):
        for run in ("first", "second"):
            with self.subTest(run=run):
                self.set_up()
                for program in ("cat", "rm"):
                    homes = [(account, home) for account, arguments in self.opened_by(program) for home in re.findall(r"/home/([^/]+)/", arguments)]
                    self.assertIn(("tsune", "tsune"), homes)
                    self.assertEqual([call for call in homes if call[0] != call[1]], [], f"{program} runs as the wrong account")
                self.assertIn(("tsune-runner", "-e /home/tsune-runner/.tsune/runner.yaml"), self.opened_by("test"), "root follows a link of the account")

    def test_only_the_runner_can_read_what_moves_and_nobody_sees_the_token(self):
        self.write({"tsune/.tsune/state/runner.token": "mch_secret\n"})
        self.set_up()
        home = self.root / "home/tsune-runner/.tsune"
        self.assertEqual(self.read("tsune-runner/.tsune/state/runner.token"), "mch_secret\n")
        for path, mode in ((home, 0o700), (home / "state", 0o700), (home / "runner.yaml", 0o600), (home / "state/runner.token", 0o600)):
            self.assertEqual(oct(path.stat().st_mode & 0o777), oct(mode), path)
        self.assertEqual(sorted(path.name for path in home.rglob("*")), ["runner.token", "runner.yaml", "state"], "a part of a copy stays")
        self.assertNotIn("mch_secret", self.said + (self.root / "opens").read_text(encoding="utf-8"))

    def test_a_new_machine_needs_no_config_in_its_units(self):
        self.set_up()
        self.assertEqual(self.start_command("tsune-control-plane.service"), "ExecStart=/usr/local/bin/tsune start")
        self.assertEqual(self.start_command("tsune-runner.service"), "ExecStart=/usr/local/bin/tsune runner start")

    def test_a_copy_that_stops_loses_nothing_and_leaves_no_half_file(self):
        for kind in ("read", "write"):
            with self.subTest(stops=kind):
                self.empty_the_homes()
                self.write({"tsune/.tsune/runner.yaml": "slots: 7\n"})
                self.stop_when(kind)
                for run in ("first", "second"):
                    self.set_up(fails=True)
                    self.assertIsNone(self.read("tsune-runner/.tsune/runner.yaml"), "a runner with a part of its settings has no sandbox")
                    self.assertEqual(self.read("tsune/.tsune/runner.yaml"), "slots: 7\n", f"the {run} run deletes the only copy")
                self.go_on(kind)
                self.set_up()
                self.assertEqual(self.read("tsune-runner/.tsune/runner.yaml"), "slots: 7\n")
                self.assertIsNone(self.read("tsune/.tsune/runner.yaml"))

                self.write({"tsune/.tsune/state/runner.token": "next\n"})
                self.stop_when(kind)
                self.set_up(fails=True)
                self.assertEqual(self.read("tsune-runner/.tsune/state/runner.token"), "made\n", "the runner has half a token")
                self.assertEqual(self.read("tsune/.tsune/state/runner.token"), "next\n")
                self.go_on(kind)
                self.set_up()
                self.assertEqual(self.read("tsune-runner/.tsune/state/runner.token"), "next\n")

    def empty_the_homes(self):
        for account in ("tsune", "tsune-runner"):
            shutil.rmtree(self.root / "home" / account)
            (self.root / "home" / account).mkdir()

    def stop_when(self, kind):
        (self.root / f"{kind}-fails").touch()

    def go_on(self, kind):
        (self.root / f"{kind}-fails").unlink()

    def test_a_second_run_keeps_the_settings_of_the_runner(self):
        self.set_up()
        self.write({"tsune-runner/.tsune/runner.yaml": "slots: 7\n"})
        self.set_up()
        self.assertEqual(self.read("tsune-runner/.tsune/runner.yaml"), "slots: 7\n")
        self.assertEqual(self.read("tsune-runner/.tsune/state/runner.token"), "made\n")
        for name in ("runner.yaml", "state/runner.token"):
            self.assertIsNone(self.read(f"tsune/.tsune/{name}"), "an agent of the control plane's user could read it")

    def test_root_opens_no_file_in_the_home_of_an_account(self):
        for run in ("first", "second"):
            with self.subTest(run=run):
                self.set_up()
                opens = (self.root / "opens").read_text(encoding="utf-8").replace(str(self.root), "").splitlines()
                self.assertTrue([line for line in opens if line.startswith("tsune ")], "the test sees no program of an account")
                self.assertEqual([line for line in opens if re.search(r"^root .*/home/tsune(-runner)?/", line)], [], "an account can put a link there, and root follows it")

    def test_root_deletes_nothing_through_a_link_of_an_account(self):
        victim = self.root / "etc/other"
        for name in ("runner.yaml", "state/runner.token"):
            (victim / name).parent.mkdir(parents=True, exist_ok=True)
            (victim / name).write_text("of root", encoding="utf-8")
        self.write({"tsune-runner/.tsune/runner.yaml": "slots: 7\n"})
        (self.root / "home/tsune/.tsune").symlink_to(victim)
        # One user runs all accounts here, so this rm refuses an account what only root can delete.
        rm = self.root / "bin/rm"
        rm.write_text(rm.read_text(encoding="utf-8").replace("PATH=/usr/bin:/bin; exec", '[ -z "${ACCOUNT-}" ] || exit 1\nPATH=/usr/bin:/bin; exec'), encoding="utf-8")

        self.set_up(fails=None)

        for name in ("runner.yaml", "state/runner.token"):
            self.assertTrue((victim / name).exists(), f"root deletes {name} in a folder that a link of the account names")


if __name__ == "__main__":
    unittest.main()
