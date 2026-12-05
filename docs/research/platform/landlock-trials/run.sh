#!/bin/sh
# run.sh builds the Landlock trial binaries beside it and runs each twice, each run in its own empty temporary directory.
# Run it from a host shell outside every tmux server, such as a fresh Konsole window, never from a hub's pane:
#
#   sh docs/research/platform/landlock-trials/run.sh
#
# It builds from the repository it lies in, runs every binary from a directory under /tmp, outside every hub,
# and writes each run's output to data/<trial>-run<n>.txt beside it.
# The account-links trial reports the inode and times of the credentials file in CLAUDE_CONFIG_DIR, or ~/.claude, and never reads it.
# No trial restricts this shell or any process but the ones it starts.
set -eu

if [ -n "${TMUX:-}" ]; then
	echo "run.sh: this shell runs inside tmux; run it from a shell outside every tmux server" >&2
	exit 2
fi

here=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
root=$(git -C "$here" rev-parse --show-toplevel)
data="$here/data"
bin=$(mktemp -d /tmp/landlock-trials-bin.XXXXXX)
trap 'rm -rf "$bin"' EXIT
mkdir -p "$data"

build() {
	name=$1
	cgo=$2
	output=$3
	(cd "$root" && CGO_ENABLED=$cgo go build -o "$bin/$output" "$here/$name/main.go")
}

for trial in inheritance socket-grants tmux-domain toolchain account-links failure-modes; do
	build "$trial" 0 "$trial"
done
build threads-seccomp 0 threads-seccomp-nocgo
build threads-seccomp 1 threads-seccomp-cgo

account="${CLAUDE_CONFIG_DIR:-$HOME/.claude}"
status=0
for run in 1 2; do
	for binary in inheritance socket-grants tmux-domain toolchain account-links threads-seccomp-nocgo threads-seccomp-cgo failure-modes; do
		dir=$(mktemp -d "/tmp/landlock-trial-$binary.XXXXXX")
		out="$data/$binary-run$run.txt"
		set -- "$bin/$binary"
		if [ "$binary" = account-links ]; then
			set -- "$@" -account "$account"
		fi
		echo "== $binary, run $run, in $dir"
		if (cd "$dir" && timeout 600 "$@") >"$out" 2>&1; then
			echo "   $(tail -n 1 "$out")"
		else
			echo "   exit $?: $(tail -n 1 "$out")"
			status=1
		fi
		rm -rf "$dir"
	done
done
exit $status
