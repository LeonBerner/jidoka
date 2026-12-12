import re
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
CLOUDRUN_DIR = Path(__file__).resolve().parent


class CloudRunPackagingTests(unittest.TestCase):
    def test_dockerignore_excludes_secrets_and_state_but_keeps_web_dist(self):
        content = (ROOT / ".dockerignore").read_text(encoding="utf-8")
        lines = {line.strip() for line in content.splitlines() if line.strip() and not line.strip().startswith("#")}
        for required in (".git", ".env", ".env.*", ".jidoka", "bin", "*.db", "internal/controlplane/web/node_modules"):
            self.assertIn(required, lines, f".dockerignore missing {required}")
        self.assertNotIn("internal/controlplane/web/dist", lines)

    def test_dockerfile_is_lean_verified_and_non_root(self):
        text = (CLOUDRUN_DIR / "Dockerfile").read_text(encoding="utf-8")
        stages = re.split(r"(?m)^FROM ", text)[1:]
        self.assertEqual(len(stages), 2, "expected two-stage Dockerfile")
        builder, runtime = "FROM " + stages[0], "FROM " + stages[1]

        # Builder verifies gh checksum with pipefail enabled.
        self.assertIn("pipefail", builder)
        self.assertIn("sha256sum --check", builder)
        self.assertIn("CGO_ENABLED=0", builder)

        # Runtime stage has no curl, kubectl, or git, runs as non-root UID 1000,
        # keeps /srv/jidoka owned by root:root (read-only to UID 1000),
        # and directs writable paths to /tmp.
        self.assertIn("ca-certificates", runtime)
        for forbidden in ("curl", "kubectl", "git ", "apt-get install -y --no-install-recommends ca-certificates git"):
            self.assertNotIn(forbidden, runtime)
        self.assertIn("install -d -o root -g root -m 0755 /srv/jidoka", runtime)
        self.assertIn("USER 1000:1000", runtime)
        self.assertIn("HOME=/tmp/jidoka-home", runtime)
        self.assertIn("GH_CONFIG_DIR=/tmp/gh", runtime)
        self.assertIn('ENTRYPOINT ["jidoka"]', runtime)

    def test_example_dockerfile_and_config_have_no_secrets(self):
        example_df = (CLOUDRUN_DIR / "Dockerfile.example").read_text(encoding="utf-8")
        self.assertIn("FROM ghcr.io/leonberner/jidoka-cloudrun:", example_df)
        self.assertIn("COPY --chmod=0644 config.yaml /srv/jidoka/config.yaml", example_df)
        self.assertIn("COPY --chmod=0755 factory/ /srv/jidoka/factory/", example_df)

        example_cfg = (CLOUDRUN_DIR / "config.example.yaml").read_text(encoding="utf-8")
        self.assertIn("trusted_proxies: [", example_cfg)
        self.assertIn("forwarding rule's IP", example_cfg)
        self.assertNotIn("trusted_proxy_hops", example_cfg)
        # A private range a VPC client also uses would let it name any address.
        for client_range in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10"):
            self.assertNotIn(client_range, example_cfg)
        self.assertIn("private_key_file: /secrets/github-app.pem", example_cfg)
        for secret_key in ("client_secret:", "database:", "mch_", "ghp_"):
            self.assertNotIn(secret_key, example_cfg)

    def test_deploy_script_syntax_and_flags(self):
        script = CLOUDRUN_DIR / "deploy.sh"
        text = script.read_text(encoding="utf-8")
        self.assertIn("set -euo pipefail", text)
        for required_flag in (
            "--min-instances=1",
            "--max-instances=1",
            "--no-cpu-throttling",
            "--memory=512Mi",
            "--timeout=120",
            "--set-secrets=",
        ):
            self.assertIn(required_flag, text)
        proc = subprocess.run(["bash", "-n", str(script)], capture_output=True, text=True)
        self.assertEqual(proc.returncode, 0, proc.stderr)

    def deploy_args(self, **env):
        """Runs deploy.sh with stand-ins for docker and gcloud, and returns the
        arguments gcloud got."""
        with tempfile.TemporaryDirectory() as bin_dir:
            got = Path(bin_dir) / "gcloud.args"
            (Path(bin_dir) / "docker").write_text("#!/bin/sh\nexit 0\n")
            (Path(bin_dir) / "gcloud").write_text(f'#!/bin/sh\nprintf "%s\\n" "$@" > "{got}"\n')
            for tool in ("docker", "gcloud"):
                (Path(bin_dir) / tool).chmod(0o755)
            env = {"PATH": f"{bin_dir}:/usr/bin:/bin", "PROJECT_ID": "p", "REGION": "r", "TAG": "t", **env}
            proc = subprocess.run(
                ["bash", str(CLOUDRUN_DIR / "deploy.sh")], cwd=bin_dir, env=env, capture_output=True, text=True
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            return got.read_text(encoding="utf-8").splitlines()

    def test_deploy_script_lets_only_the_load_balancer_in_behind_one(self):
        # The run.app URL and a domain mapping reach the service from the internet.
        self.assertIn("--ingress=all", self.deploy_args())
        # Behind a load balancer, no request may skip it and its Cloud Armor rules.
        behind = self.deploy_args(LOAD_BALANCER="1")
        self.assertIn("--ingress=internal-and-cloud-load-balancing", behind)
        self.assertNotIn("--ingress=all", behind)

    def test_release_workflow_publishes_sha_pinned_multiarch_image(self):
        workflow = (ROOT / ".github" / "workflows" / "release.yml").read_text(encoding="utf-8")
        self.assertIn("publish-image:", workflow)
        self.assertIn("packages: write", workflow)
        self.assertIn("deploy/cloudrun/Dockerfile", workflow)
        self.assertIn("linux/amd64,linux/arm64", workflow)
        self.assertIn("VERSION=${{ env.RELEASE_VERSION }}", workflow)
        # Every docker/* action must be pinned to a full 40-char commit SHA.
        for match in re.finditer(r"uses:\s*(docker/[^\s]+)", workflow):
            ref = match.group(1)
            self.assertRegex(ref, r"^docker/[a-z0-9-]+@[0-9a-f]{40}$", f"unpinned action: {ref}")


if __name__ == "__main__":
    unittest.main()
