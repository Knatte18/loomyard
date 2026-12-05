#!/bin/sh
# run.sh builds the account directory trial binaries beside it and runs them, each run in its own directory under /tmp.
#
#   sh docs/research/platform/account-dir-trials/run.sh grants
#   sh docs/research/platform/account-dir-trials/run.sh session <layout> <account directory>
#
# `grants` runs the grant set trial twice and writes each run's output to data/grants-run<n>.txt.
# It starts no Claude Code session.
# `session` runs one real Claude Code session under <layout> on a copy of the login in <account directory>,
# such as ~/.claude-account2, and writes its report to data/session-<layout>.txt
# and the digest of its trace to data/session-<layout>-digest.tsv.
# A session that was killed writes no digest, and run.sh removes the digest an earlier run left.
# The layouts are baseline, subpaths, readonly-root, lock-root, managed and launch-flags.
# A session's working directory holds its whole trace, which names private paths, so it stays under /tmp.
# run.sh removes the copied login and account file when the session ends or a terminal interrupt stops it.
# Every layout links `plugins` to the operator's ~/.claude/plugins.
# Under baseline, managed and launch-flags the session writes there, under synced/ and data/
# and possibly the plugin cache.
# The program leaves Claude Code's auto-updater on, so a run can update the installed version.
# Neither trial restricts this shell or any process but the ones it starts.
set -eu

here=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
root=$(git -C "$here" rev-parse --show-toplevel)
data="$here/data"
bin=$(mktemp -d /tmp/account-dir-trials-bin.XXXXXX)
trap 'rm -rf "$bin"' EXIT
mkdir -p "$data"

build() {
	(cd "$root" && CGO_ENABLED=0 go build -o "$bin/$1" "$here/$1/main.go")
}

case "${1:-}" in
grants)
	build grants
	status=0
	for run in 1 2; do
		dir=$(mktemp -d /tmp/account-dir-trial-grants.XXXXXX)
		out="$data/grants-run$run.txt"
		if (cd "$dir" && "$bin/grants") >"$out" 2>&1; then
			echo "grants, run $run: $(tail -n 1 "$out")"
		else
			echo "grants, run $run: exit $?: $(tail -n 1 "$out")"
			status=1
		fi
		rm -rf "$dir"
	done
	exit $status
	;;
session)
	layout=${2:?a layout is required}
	account=${3:?an account directory is required}
	build session
	dir=$(mktemp -d "/tmp/account-dir-trial-session-$layout.XXXXXX")
	out="$data/session-$layout.txt"
	# The copied login, the account file and the backup copy Claude Code makes of it at every start.
	remove_login() {
		rm -rf "$dir/account/.credentials.json" "$dir/account/.claude.json" "$dir/account/backups" \
			"$dir/state/.credentials.json" "$dir/state/.claude.json" "$dir/state/backups"
	}
	trap 'remove_login; exit 1' INT TERM
	rm -f "$data/session-$layout-digest.tsv"
	(cd "$dir" && env -u TMUX "$bin/session" -layout "$layout" -account "$account" \
		-digest "$data/session-$layout-digest.tsv") >"$out" 2>&1 || echo "session $layout: exit $?"
	remove_login
	tail -n 3 "$out"
	echo "session $layout: the trace is under $dir/out; remove $dir when it is no longer needed"
	;;
*)
	echo "usage: run.sh grants | run.sh session <layout> <account directory>" >&2
	exit 2
	;;
esac
