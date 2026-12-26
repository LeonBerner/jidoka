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
done
curl -fsSL "https://raw.githubusercontent.com/LeonBerner/tsune/$tsune_version/install.sh" | \
  env TSUNE_VERSION="$tsune_version" sh

# An account can put a link in its home, and its runner.yaml can name any path.
# So root opens no file there, and each account reads and writes its own.
made_config=$runtime_home/.tsune/runner.yaml
runner_config=$runner_home/.tsune/runner.yaml

# token_file_of prints the path that the runner.yaml $2 of the account $1 names. It stops at a
# form of YAML that it does not know, because the runner would read its token elsewhere.
token_file_of() {
  local text line file='' last=''
  local plain='^token_file:([[:space:]]+([A-Za-z0-9_./][^:]*|~[^:]+))?$'
  local quoted="^token_file:[[:space:]]+(\"([^\"\\]*)\"|'([^']*)')\$"
  text=$(runuser -u "$1" -- sed -E 's/(^|[[:space:]])#.*//; s/[[:space:]]+$//' "$2") || return
  while IFS= read -r line; do
    if [[ $line =~ $plain && ${BASH_REMATCH[2]-} != [Nn]ull && ${BASH_REMATCH[2]-} != NULL ]]; then
      file=${BASH_REMATCH[2]-}
    elif [[ $line =~ $quoted ]]; then
      file=${BASH_REMATCH[2]-}${BASH_REMATCH[3]-}
    elif [[ $line == *token_file* || ( $last == token_file* && $line == [[:space:]]* ) ]]; then
      echo "cannot read token_file in $2; write it on one line, such as token_file: \"state/runner.token\"" >&2
      return 1
    fi
    last=${line:-$last}
  done <<<"$text"
  file=${file:-state/runner.token}
  case $file in
  /*) ;;
  '~/'*) file=$(home_of "$1")/${file#'~/'} ;;
  *) file=$(dirname "$2")/$file ;;
  esac
  printf '%s\n' "$file"
}

# The new name comes only after a whole copy, and the source goes last.
move_to_runner() {
  runuser -u "$runtime_user" -- cat "$1" |
    runuser -u "$runner_user" -- sh -c 'umask 077 && mkdir -p "$(dirname "$1")" && cat >"$1.new"' sh "$2"
  runuser -u "$runner_user" -- mv -f "$2.new" "$2"
  runuser -u "$runtime_user" -- rm -f "$1"
}

# init can end the token of the runner, so a runner.yaml that this script cannot read stops it before that.
runner_token=
if runuser -u "$runner_user" -- test -e "$runner_config"; then
  runner_token=$(token_file_of "$runner_user" "$runner_config")
fi
if runuser -u "$runtime_user" -- test -e "$made_config"; then
  token_file_of "$runtime_user" "$made_config" >/dev/null
fi
runuser -u "$runtime_user" -- env HOME="$runtime_home" bash -c 'cd && tsune init --sandbox'

# runner.yaml moves once, so a later run of this script keeps the runner's own.
# The token moves each time: init revokes the last one, so only the new one works.
made_token=$(token_file_of "$runtime_user" "$made_config")
if [[ -n $runner_token ]]; then
  runuser -u "$runtime_user" -- rm -f "$made_config"
else
  move_to_runner "$made_config" "$runner_config"
  runner_token=$(token_file_of "$runner_user" "$runner_config")
fi
if [[ $made_token != "$runner_token" ]]; then
  move_to_runner "$made_token" "$runner_token"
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
# Without an account the control plane ends at once, and systemd would start it for ever.
systemctl try-restart tsune-control-plane.service
systemctl try-restart tsune-runner.service

cat <<'EOF'

Tsune is installed. On a new VM, the control plane does not run yet, because
it needs the GitHub account that Tsune works as.

Next steps:
  1. Run `su - tsune`, then edit ~/.tsune/config.yaml and set github.handle
     and github.repositories. TSUNE_GITHUB_HANDLE in
     /etc/tsune/control-plane.env can name the account too. Set up a GitHub App
     and add github.app, as in
     https://github.com/LeonBerner/tsune/blob/main/docs/github-app.md.
  2. Run `su - tsune-runner`, then edit ~/.tsune/runner.yaml and name in
     credentials the variable each harness reads. Each step runs in a sandbox with a private
     home, where a Claude login saved in ~/.claude does not reach. Use
     ANTHROPIC_API_KEY, or run `/opt/tsune-agents/.local/bin/claude setup-token`
     and use CLAUDE_CODE_OAUTH_TOKEN.
  3. Exit back to root. Put the variables named in runner.yaml's credentials
     and env in /etc/tsune/runner.env. Without a GitHub App, also put GH_TOKEN, for the
     bot account, in both /etc/tsune/runner.env and
     /etc/tsune/control-plane.env. Make both files readable only by root.
  4. Run `systemctl enable --now tsune-control-plane`. If it ran before, run
     `systemctl restart tsune-control-plane` instead.
  5. Without a GitHub App, run `su - tsune-runner -c 'set -a; . /etc/tsune/runner.env; tsune runner check --repo owner/name'` as root.
  6. Run `systemctl enable --now tsune-runner`.
  7. Check `systemctl status tsune-control-plane tsune-runner`.
  8. Run `su - tsune -c 'tsune token create your-name'` and copy the token.

Keep the control plane on 127.0.0.1. Reach it from your computer with:
  ssh -N -L 7331:127.0.0.1:7331 tsune
then open http://127.0.0.1:7331, sign in with the token and start a job.
EOF
