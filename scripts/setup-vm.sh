#!/usr/bin/env bash

set -euo pipefail

if [[ $(id -u) -ne 0 ]]; then
  echo "run this script as root" >&2
  exit 1
fi

tsune_version=${TSUNE_VERSION:-}
if [[ ! $tsune_version =~ ^v[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.-]+)?$ ]]; then
  echo "set TSUNE_VERSION to the release being installed, such as v0.5.0" >&2
  exit 2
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
runtime_user=tsune
runner_user=tsune-runner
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

# root installs the agents under agent_home, where every step can run them but
# not change them. So no job can replace what a later one starts.
agent_home=/opt/tsune-agents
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
curl -fsSL "https://raw.githubusercontent.com/LeonBerner/tsune/$tsune_version/install.sh" | \
  env TSUNE_VERSION="$tsune_version" sh

runuser -u "$runtime_user" -- env HOME="$runtime_home" bash -c 'cd && tsune init --sandbox'

# runner.yaml moves once, so a later run of this script keeps the runner's own.
# The token always moves: init revokes the last one, so only the new one works.
install -d -o "$runner_user" -g "$runner_user" -m 0700 "$runner_home/.tsune"
if [[ -e $runtime_home/runner.yaml && ! -e $runner_home/runner.yaml ]]; then
  install -o "$runner_user" -g "$runner_user" -m 0600 \
    "$runtime_home/runner.yaml" "$runner_home/runner.yaml"
fi
rm -f "$runtime_home/runner.yaml"
runner_token_moved=false
if [[ -e $runtime_home/.tsune/runner.token ]]; then
  install -o "$runner_user" -g "$runner_user" -m 0600 \
    "$runtime_home/.tsune/runner.token" "$runner_home/.tsune/runner.token"
  rm -f "$runtime_home/.tsune/runner.token"
  runner_token_moved=true
fi

service_base_url="https://raw.githubusercontent.com/LeonBerner/tsune/$tsune_version/deploy/systemd"
service_tmp_dir=$(mktemp -d)
trap 'rm -rf "$service_tmp_dir"' EXIT
curl -fsSL "$service_base_url/tsune-control-plane.service" \
  -o "$service_tmp_dir/tsune-control-plane.service"
curl -fsSL "$service_base_url/tsune-runner.service" \
  -o "$service_tmp_dir/tsune-runner.service"
install -m 0644 "$service_tmp_dir/tsune-control-plane.service" \
  /etc/systemd/system/tsune-control-plane.service
install -m 0644 "$service_tmp_dir/tsune-runner.service" \
  /etc/systemd/system/tsune-runner.service
# The runner's unit needs runner.env to exist, even when it holds nothing, as
# with a GitHub App and a Claude login.
install -d -m 0700 /etc/tsune
for env_file in /etc/tsune/control-plane.env /etc/tsune/runner.env; do
  [[ -e $env_file ]] || install -m 0600 /dev/null "$env_file"
done
systemctl daemon-reload
systemctl enable tsune-control-plane.service
systemctl restart tsune-control-plane.service
if [[ $runner_token_moved == true ]]; then
  systemctl try-restart tsune-runner.service
fi

cat <<'EOF'

VM bootstrap complete.

Next steps:
  1. Run `su - tsune`, then edit ~/config.yaml and set github.handle
     and github.repositories. Set up a GitHub App and add github.app, as in
     https://github.com/LeonBerner/tsune/blob/main/docs/github-app.md.
  2. Run `su - tsune-runner`, then edit ~/runner.yaml and name in credentials
     the variable each harness reads. Each step runs in a sandbox with a private
     home, where a Claude login saved in ~/.claude does not reach. Use
     ANTHROPIC_API_KEY, or run `/opt/tsune-agents/.local/bin/claude setup-token`
     and use CLAUDE_CODE_OAUTH_TOKEN.
  3. Exit back to root. Put the variables named in runner.yaml's credentials
     and env in /etc/tsune/runner.env. Without a GitHub App, also put GH_TOKEN, for the
     bot account, in both /etc/tsune/runner.env and
     /etc/tsune/control-plane.env. Make both files readable only by root.
  4. Run `systemctl restart tsune-control-plane`.
  5. Without a GitHub App, run `su - tsune-runner -c 'set -a; . /etc/tsune/runner.env; tsune runner check --repo owner/name'` as root.
  6. Run `systemctl enable --now tsune-runner`.
  7. Check `systemctl status tsune-control-plane tsune-runner`.
  8. Run `su - tsune -c 'tsune token create your-name'` and copy the token.

Keep the control plane on 127.0.0.1. Reach it from your computer with:
  ssh -N -L 7331:127.0.0.1:7331 tsune
then open http://127.0.0.1:7331, sign in with the token and start a job.
EOF
