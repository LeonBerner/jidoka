#!/bin/sh
# Apple's mktemp puts a file it names itself in the per-user temporary
# directory, not in TMPDIR. A sandboxed step can only write its own TMPDIR, so
# pass TMPDIR when mktemp would choose the directory: no template and no -p.
real=/usr/bin/mktemp
for argument do
	case $argument in
	--) break ;;
	--*) exec "$real" "$@" ;;
	esac
done
OPTIND=1
while getopts dp:qt:u option 2>/dev/null; do
	case $option in
	p | \?) exec "$real" "$@" ;;
	esac
done
if [ "$OPTIND" -le "$#" ] || [ -z "${TMPDIR:-}" ]; then
	exec "$real" "$@"
fi
exec "$real" -p "$TMPDIR" "$@"
