#!/usr/bin/env bash

set -euo pipefail

if [[ $(id -u) -ne 0 ]]; then
  echo "run this script as root" >&2
  exit 1
fi

jidoka_version=${JIDOKA_VERSION:-}
if [[ ! $jidoka_version =~ ^v[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.-]+)?$ ]]; then
  echo "set JIDOKA_VERSION to the release being installed, such as v0.5.0" >&2
  exit 2
fi

legacy_root_install=false
if [[ -d /root/.jidoka ]]; then
  legacy_root_install=true
fi
for legacy_unit in jidoka-control-plane.service jidoka-worker.service; do
  if [[ -f /etc/systemd/system/$legacy_unit ]] && grep -q '^User=root$' "/etc/systemd/system/$legacy_unit"; then
    legacy_root_install=true
  fi
done
if [[ $legacy_root_install == true ]]; then
  echo "legacy root-based Jidoka installation detected" >&2
  echo "follow the v0.1.x migration steps in docs/vm-deployment.md before running this bootstrap" >&2
  exit 3
fi

if [[ ! -r /etc/os-release ]]; then
  echo "unsupported Linux distribution: /etc/os-release is missing" >&2
  exit 1
fi
. /etc/os-release
if [[ ${ID:-} != ubuntu && ${ID:-} != debian ]]; then
  echo "unsupported Linux distribution: ${ID:-unknown}" >&2
  exit 1
fi

export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y bubblewrap ca-certificates curl git gh jq openssh-client tar

# The runner sandboxes each step with bwrap, which needs unprivileged user
# namespaces. Ubuntu 23.10 and later allow them only to a program whose
# AppArmor profile permits them, and ship none for bwrap.
if [[ $(sysctl -n kernel.apparmor_restrict_unprivileged_userns 2>/dev/null || echo 0) == 1 && ! -e /etc/apparmor.d/bwrap ]]; then
  apt-get install -y apparmor
  cat >/etc/apparmor.d/bwrap <<'PROFILE'
abi <abi/4.0>,
include <tunables/global>

profile bwrap /usr/bin/bwrap flags=(unconfined) {
  userns,
  include if exists <local/bwrap>
}
PROFILE
  apparmor_parser -r /etc/apparmor.d/bwrap
fi

# The control plane and the runner run as separate users, so an agent the
# runner starts cannot read the control plane's database, environment or keys.
runtime_user=jidoka
runner_user=jidoka-runner
home_of() {
  local home
  home=$(getent passwd "$1" | cut -d: -f6)
  if [[ -z $home || ! -d $home ]]; then
    echo "could not determine home directory for $1" >&2
    exit 1
  fi
  printf '%s\n' "$home"
}
for user in "$runtime_user" "$runner_user"; do
  if ! id "$user" >/dev/null 2>&1; then
    useradd --create-home --shell /bin/bash "$user"
  fi
  chmod 0700 "$(home_of "$user")"
done
runtime_home=$(home_of "$runtime_user")
runner_home=$(home_of "$runner_user")

# root installs Codex and Claude Code under agent_home, where the runner's
# user, and so every step, can run them but not change them, so no job can
# replace what a later one starts. The runner's unit puts agent_home's
# .local/bin on PATH, and the sandbox mounts /opt read-only. Nothing links
# them into root's PATH.
agent_home=/opt/jidoka-agents
install -d -m 0755 "$agent_home"
env HOME="$agent_home" bash -c 'umask 022 && curl -fsSL https://chatgpt.com/codex/install.sh | sh'
env HOME="$agent_home" bash -c 'umask 022 && curl -fsSL https://claude.ai/install.sh | bash'
for agent_command in codex claude; do
  agent_path="$agent_home/.local/bin/$agent_command"
  if [[ ! -x "$agent_path" ]]; then
    echo "$agent_command installer did not create $agent_path" >&2
    exit 1
  fi
  # An older bootstrap linked these into root's PATH.
  if [[ -L /usr/local/bin/$agent_command ]]; then
    rm -f "/usr/local/bin/$agent_command"
  fi
done
curl -fsSL "https://raw.githubusercontent.com/LeonBerner/jidoka/$jidoka_version/install.sh" | \
  env JIDOKA_VERSION="$jidoka_version" sh

# The control plane runs from its home, which holds the config and factory.
# --sandbox turns on the runner's sandbox, so each step writes only its own run.
runuser -u "$runtime_user" -- env HOME="$runtime_home" bash -c 'cd && jidoka init --sandbox'

# The runner runs from its own home, with its config and token. jidoka init
# writes them beside the control plane's. runner.yaml moves once, so a later
# run of this script keeps the runner's own. The token always moves: init
# writes one only after revoking the last, so the one it wrote is the only
# one that works.
install -d -o "$runner_user" -g "$runner_user" -m 0700 "$runner_home/.jidoka"
if [[ -e $runtime_home/runner.yaml && ! -e $runner_home/runner.yaml ]]; then
  install -o "$runner_user" -g "$runner_user" -m 0600 \
    "$runtime_home/runner.yaml" "$runner_home/runner.yaml"
fi
rm -f "$runtime_home/runner.yaml"
runner_token_moved=false
if [[ -e $runtime_home/.jidoka/runner.token ]]; then
  install -o "$runner_user" -g "$runner_user" -m 0600 \
    "$runtime_home/.jidoka/runner.token" "$runner_home/.jidoka/runner.token"
  rm -f "$runtime_home/.jidoka/runner.token"
  runner_token_moved=true
fi

service_base_url="https://raw.githubusercontent.com/LeonBerner/jidoka/$jidoka_version/deploy/systemd"
service_tmp_dir=$(mktemp -d)
trap 'rm -rf "$service_tmp_dir"' EXIT
curl -fsSL "$service_base_url/jidoka-control-plane.service" \
  -o "$service_tmp_dir/jidoka-control-plane.service"
curl -fsSL "$service_base_url/jidoka-runner.service" \
  -o "$service_tmp_dir/jidoka-runner.service"
install -m 0644 "$service_tmp_dir/jidoka-control-plane.service" \
  /etc/systemd/system/jidoka-control-plane.service
install -m 0644 "$service_tmp_dir/jidoka-runner.service" \
  /etc/systemd/system/jidoka-runner.service
# The runner's unit needs runner.env to exist, even when it holds nothing, as
# with a GitHub App and a Claude login.
install -d -m 0700 /etc/jidoka
for env_file in /etc/jidoka/control-plane.env /etc/jidoka/runner.env; do
  [[ -e $env_file ]] || install -m 0600 /dev/null "$env_file"
done
systemctl daemon-reload
systemctl enable jidoka-control-plane.service
systemctl restart jidoka-control-plane.service
# The runner needs credentials first, so the operator enables it in the steps
# below. One already running picks up its new user and token.
systemctl disable --now jidoka-worker.service 2>/dev/null || true
if [[ $runner_token_moved == true ]]; then
  systemctl try-restart jidoka-runner.service
fi

cat <<'EOF'

VM bootstrap complete.

Next steps:
  1. Run `su - jidoka`, then edit ~/config.yaml and set github.handle
     and github.repositories. Set up a GitHub App and add github.app, as in
     docs/github-app.md.
  2. Run `su - jidoka-runner`, then edit ~/runner.yaml and name in credentials
     the variable each harness reads. Each step runs in a sandbox with a private
     home, where a Claude login saved in ~/.claude does not reach. Use
     ANTHROPIC_API_KEY, or run `/opt/jidoka-agents/.local/bin/claude setup-token`
     and use CLAUDE_CODE_OAUTH_TOKEN.
  3. Exit back to root. Put the variables named in runner.yaml's credentials
     and env in /etc/jidoka/runner.env. Without a GitHub App, also put GH_TOKEN, for the
     bot account, in both /etc/jidoka/runner.env and
     /etc/jidoka/control-plane.env. Make both files readable only by root.
  4. Run `systemctl restart jidoka-control-plane`.
  5. Without a GitHub App, run `su - jidoka-runner -c 'set -a; . /etc/jidoka/runner.env; jidoka runner check --repo owner/name'` as root.
  6. Run `systemctl enable --now jidoka-runner`.
  7. Check `systemctl status jidoka-control-plane jidoka-runner`.
  8. Run `su - jidoka -c 'jidoka token create your-name'` and copy the token.

Keep the control plane on 127.0.0.1. Reach it from your computer with:
  ssh -N -L 7331:127.0.0.1:7331 jidoka
then open http://127.0.0.1:7331, sign in with the token and start a job.
EOF
