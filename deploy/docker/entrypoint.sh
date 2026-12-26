#!/bin/bash
# When either process exits, the script stops the other and the container
# exits, so Docker's restart policy starts both again.
set -euo pipefail

tsune=/usr/local/bin/tsune
data=/data
runner_config=/etc/tsune/runner.yaml

# The runner keeps each credential that is set, and a step sees a placeholder.
# Codex sends its key to chatgpt.com as well as to the API.
credentials=(CLAUDE_CODE_OAUTH_TOKEN ANTHROPIC_API_KEY OPENAI_API_KEY)
declare -A credential_hosts=(
	[CLAUDE_CODE_OAUTH_TOKEN]=api.anthropic.com
	[ANTHROPIC_API_KEY]=api.anthropic.com
	[OPENAI_API_KEY]=api.openai.com,chatgpt.com
)

fail() {
	echo "tsune: $*" >&2
	exit 1
}

step_variables() {
	local name names
	variables=()
	kept=()
	IFS=$', \t\n' read -ra names <<<"${TSUNE_RUNNER_ENV-}"
	for name in "${names[@]}"; do
		[[ -n $name ]] || continue
		[[ $name =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] || fail "TSUNE_RUNNER_ENV: $name is not a variable name"
		[[ -n ${!name-} ]] || fail "TSUNE_RUNNER_ENV names $name, which is not set. Pass it with docker run -e $name."
		[[ " ${variables[*]} " == *" $name "* ]] || variables+=("$name")
	done
	for name in "${credentials[@]}"; do
		[[ -z ${!name-} || " ${variables[*]} " == *" $name "* ]] || kept+=("$name")
	done
}

step_users() {
	local slots=${TSUNE_SLOTS:-2} number
	[[ $slots =~ ^[1-9][0-9]*$ ]] || fail "TSUNE_SLOTS must be a whole number above 0, not $slots"
	users=()
	for ((number = 1; number <= slots; number++)); do
		users+=("tsune-step-$number")
	done
}

acp_programs() {
	local name names
	programs=()
	IFS=$', \t\n' read -ra names <<<"${TSUNE_RUNNER_ACP-}"
	for name in "${names[@]}"; do
		[[ -n $name ]] || continue
		[[ $name =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || fail "TSUNE_RUNNER_ACP: $name is not a program name"
		programs+=("$name")
	done
}

create_step_users() {
	local index id
	for index in "${!users[@]}"; do
		id=$((2001 + index))
		getent group "${users[index]}" >/dev/null || groupadd --gid "$id" "${users[index]}"
		getent passwd "${users[index]}" >/dev/null ||
			useradd --uid "$id" --gid "$id" --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin "${users[index]}"
	done
}

runner_yaml() {
	echo "control_plane: http://127.0.0.1:7331"
	echo "token_file: $data/state/runner.token"
	echo "data_directory: /var/lib/tsune-runner"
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
	case ${TSUNE_SANDBOX:-false} in
	true) printf 'sandbox:\n  enabled: true\n' ;;
	false) ;;
	*) fail "TSUNE_SANDBOX must be true or false, not $TSUNE_SANDBOX" ;;
	esac
}

# control_plane_command is one command, so started in the background its PID
# is the control plane's. The arguments of the container are flags of tsune start.
control_plane_command() {
	local name
	as_tsune=(env)
	for name in "${variables[@]}" "${kept[@]}"; do
		as_tsune+=(-u "$name")
	done
	as_tsune+=(/usr/local/sbin/tsune)
	start=("${as_tsune[@]}" start --config "$data/config.yaml" "$@")
}

# The runner runs without TSUNE_PROXY_SECRET. Only the control plane checks
# the secret, and with it anyone could sign in as any member through the proxy.
runner_command() {
	as_runner=(env -u TSUNE_PROXY_SECRET HOME=/root "$tsune")
}

prepare_data() {
	chown tsune:tsune "$data"
	chmod 0700 "$data"
	find "$data" -xdev ! -user tsune -exec chown -h tsune:tsune {} +
	if [[ ! -e $data/state/runner.token ]]; then
		"${as_tsune[@]}" init "$data" --listen 0.0.0.0:7331 --public-url http://localhost:7331 >/dev/null
		# The runner reads the runner.yaml this script writes, not this one.
		rm -f "$data/runner.yaml"
		echo "tsune: ran tsune init in $data"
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
	[[ $EUID -eq 0 ]] || fail "start this container as root. It runs the control plane as tsune and the steps of each run as a tsune-step user of their own."
	step_variables
	step_users
	acp_programs
	create_step_users
	control_plane_command "$@"
	runner_command
	install -d -m 0700 "$(dirname "$runner_config")"
	(umask 077 && runner_yaml >"$runner_config.tmp")
	mv "$runner_config.tmp" "$runner_config"
	prepare_data

	trap 'stop; exit 0' TERM INT
	"${start[@]}" &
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
