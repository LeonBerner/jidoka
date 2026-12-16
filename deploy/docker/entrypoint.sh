#!/bin/bash
# Starts Jidoka in one container. The control plane runs as jidoka and owns
# /data. The runner runs as root, reads its token from /data and starts the
# steps of each run as a step user of its own, jidoka-step-1 to jidoka-step-N
# for N slots, which can read neither. When either process exits, the other is
# stopped and the container exits, so Docker's restart policy starts both
# again. docs/docker.md describes the variables.
set -euo pipefail

jidoka=/usr/local/bin/jidoka
data=/data
runner_config=/etc/jidoka/runner.yaml

# The agents' credentials, each with the hosts that may receive it. The runner
# keeps each one that is set, and a step sees a placeholder. Codex sends its
# key to chatgpt.com as well as to the API.
credentials=(CLAUDE_CODE_OAUTH_TOKEN ANTHROPIC_API_KEY OPENAI_API_KEY)
declare -A credential_hosts=(
	[CLAUDE_CODE_OAUTH_TOKEN]=api.anthropic.com
	[ANTHROPIC_API_KEY]=api.anthropic.com
	[OPENAI_API_KEY]=api.openai.com,chatgpt.com
)

fail() {
	echo "jidoka: $*" >&2
	exit 1
}

# step_variables sets variables to the names in JIDOKA_RUNNER_ENV, which must be
# set and whose values a step gets, and kept to each agent credential that is
# set and is not one of them.
step_variables() {
	local name names
	variables=()
	kept=()
	IFS=$', \t\n' read -ra names <<<"${JIDOKA_RUNNER_ENV-}"
	for name in "${names[@]}"; do
		[[ -n $name ]] || continue
		[[ $name =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] || fail "JIDOKA_RUNNER_ENV: $name is not a variable name"
		[[ -n ${!name-} ]] || fail "JIDOKA_RUNNER_ENV names $name, which is not set. Pass it with docker run -e $name."
		[[ " ${variables[*]} " == *" $name "* ]] || variables+=("$name")
	done
	for name in "${credentials[@]}"; do
		[[ -z ${!name-} || " ${variables[*]} " == *" $name "* ]] || kept+=("$name")
	done
}

# step_users sets users to one step user for each slot JIDOKA_SLOTS asks for,
# jidoka-step-1 to jidoka-step-N.
step_users() {
	local slots=${JIDOKA_SLOTS:-2} number
	[[ $slots =~ ^[1-9][0-9]*$ ]] || fail "JIDOKA_SLOTS must be a whole number above 0, not $slots"
	users=()
	for ((number = 1; number <= slots; number++)); do
		users+=("jidoka-step-$number")
	done
}

# acp_programs sets programs to the names in JIDOKA_RUNNER_ACP: the programs
# that speak the Agent Client Protocol the runner offers, which an image built
# on this one installs.
acp_programs() {
	local name names
	programs=()
	IFS=$', \t\n' read -ra names <<<"${JIDOKA_RUNNER_ACP-}"
	for name in "${names[@]}"; do
		[[ -n $name ]] || continue
		[[ $name =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || fail "JIDOKA_RUNNER_ACP: $name is not a program name"
		programs+=("$name")
	done
}

# create_step_users creates each step user that does not exist yet:
# jidoka-step-N gets UID and GID 2000+N, a group of its own, no home and no
# login shell. A restarted container keeps the users it created before.
create_step_users() {
	local index id
	for index in "${!users[@]}"; do
		id=$((2001 + index))
		getent group "${users[index]}" >/dev/null || groupadd --gid "$id" "${users[index]}"
		getent passwd "${users[index]}" >/dev/null ||
			useradd --uid "$id" --gid "$id" --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin "${users[index]}"
	done
}

# runner_yaml prints the runner's configuration.
runner_yaml() {
	echo "control_plane: http://127.0.0.1:7331"
	echo "token_file: $data/.jidoka/runner.token"
	echo "data_directory: /var/lib/jidoka-runner"
	echo "slots: ${#users[@]}"
	local IFS=,
	echo "step_users: [${users[*]}]"
	echo "env: [${variables[*]}]"
	if ((${#kept[@]} > 0)); then
		echo "credentials:"
		local name
		for name in "${kept[@]}"; do
			printf '  - name: %s\n    hosts: [%s]\n' "$name" "${credential_hosts[$name]}"
		done
	fi
	((${#programs[@]} == 0)) || echo "acp: [${programs[*]}]"
	case ${JIDOKA_SANDBOX:-false} in
	true) printf 'sandbox:\n  enabled: true\n' ;;
	false) ;;
	*) fail "JIDOKA_SANDBOX must be true or false, not $JIDOKA_SANDBOX" ;;
	esac
}

# control_plane_command sets as_jidoka to the command that runs jidoka as the
# control plane's user, without the variables only the runner gets. It is one
# command, so started in the background its PID is the control plane's.
control_plane_command() {
	local name
	as_jidoka=(env)
	for name in "${variables[@]}" "${kept[@]}"; do
		as_jidoka+=(-u "$name")
	done
	as_jidoka+=(/usr/local/sbin/jidoka)
}

# runner_command sets as_runner to the command that runs jidoka as the runner,
# as root, without JIDOKA_PROXY_SECRET. Only the control plane checks the
# secret, and with it anyone could sign in as any member through the proxy.
runner_command() {
	as_runner=(env -u JIDOKA_PROXY_SECRET HOME=/root "$jidoka")
}

# prepare_data gives /data to the control plane and, on the first start, runs
# init there. A start that finds no runner token, the last file init writes,
# runs it again, and init keeps the files that exist.
prepare_data() {
	chown jidoka:jidoka "$data"
	chmod 0700 "$data"
	find "$data" -xdev ! -user jidoka -exec chown -h jidoka:jidoka {} +
	if [[ ! -e $data/.jidoka/runner.token ]]; then
		"${as_jidoka[@]}" init "$data" --listen 0.0.0.0:7331 --public-url http://localhost:7331 >/dev/null
		# The runner reads the runner.yaml this script writes, not this one.
		rm -f "$data/runner.yaml"
		echo "jidoka: ran jidoka init in $data"
	fi
}

wait_for_control_plane() {
	local status=0
	for _ in $(seq 300); do
		curl -fs -o /dev/null http://127.0.0.1:7331/healthz && return
		if ! kill -0 "$control_plane" 2>/dev/null; then
			wait "$control_plane" || status=$?
			exit $((status == 0 ? 1 : status))
		fi
		sleep 0.2
	done
	fail "the control plane did not answer on 127.0.0.1:7331 within a minute"
}

# stop stops the runner first, so it can report the runs it holds while the
# control plane still answers, and then the control plane.
stop() {
	trap - TERM INT
	local pid
	for pid in "${runner-}" "${control_plane-}"; do
		[[ -n $pid ]] || continue
		kill -TERM "$pid" 2>/dev/null || true
		wait "$pid" 2>/dev/null || true
	done
}

main() {
	[[ $EUID -eq 0 ]] || fail "start this container as root. It runs the control plane as jidoka and the steps of each run as a jidoka-step user of their own."
	step_variables
	step_users
	acp_programs
	create_step_users
	control_plane_command
	runner_command
	install -d -m 0700 "$(dirname "$runner_config")"
	(umask 077 && runner_yaml >"$runner_config.tmp")
	mv "$runner_config.tmp" "$runner_config"
	prepare_data

	trap 'stop; exit 0' TERM INT
	"${as_jidoka[@]}" start --config "$data/config.yaml" &
	control_plane=$!
	wait_for_control_plane
	"${as_runner[@]}" runner start --config "$runner_config" &
	runner=$!

	local status=0
	wait -n "$control_plane" "$runner" || status=$?
	stop
	exit $((status == 0 ? 1 : status))
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
	main "$@"
fi
