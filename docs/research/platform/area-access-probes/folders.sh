#!/bin/sh
# folders.sh tries whether a process inside a hub-wide Landlock domain narrows itself to its own worktree.
# It makes hub/wt-a and hub/wt-b under the work directory, each holding one file, and a file outside the hub.
# Every case runs the check below under nested confine calls; each confine adds a domain on top of the one it runs in.
# Run it through run.sh, which copies it beside the confine binary so that a restricted shell can read it:
#
#   sh folders.sh <confine binary> <work directory>
#
# It reads and writes only under the work directory.
set -u

if [ "${1:-}" = check ]; then
	label=$2
	dir=$3
	for target in hub/wt-a/file hub/wt-b/file outside.txt; do
		if out=$(cat "$dir/$target" 2>&1); then
			echo "$label: read $target: ok"
		else
			echo "$label: read $target: refused: $out"
		fi
	done
	for target in hub/wt-a hub/wt-b; do
		if out=$( (echo written >"$dir/$target/new-$label") 2>&1); then
			echo "$label: write $target/new-$label: ok"
		else
			echo "$label: write $target/new-$label: refused: $out"
		fi
	done
	if out=$(ls "$dir/hub" 2>&1); then
		echo "$label: list hub: ok: $(echo $out)"
	else
		echo "$label: list hub: refused: $out"
	fi
	exit 0
fi

confine=$1
dir=$2
self=$(dirname "$confine")/folders.sh
hub="$dir/hub"
mkdir -p "$hub/wt-a" "$hub/wt-b"
echo a >"$hub/wt-a/file"
echo b >"$hub/wt-b/file"
echo outside >"$dir/outside.txt"

echo "== no domain"
sh "$self" check none "$dir"
echo "== hub domain"
"$confine" -allow-dir "$hub" -- sh "$self" check hub "$dir"
echo "== hub domain, then a nested domain on wt-a"
"$confine" -allow-dir "$hub" -- "$confine" -allow-dir "$hub/wt-a" -- sh "$self" check session-a "$dir"
echo "== hub domain, then a nested domain on wt-b"
"$confine" -allow-dir "$hub" -- "$confine" -allow-dir "$hub/wt-b" -- sh "$self" check session-b "$dir"
echo "== hub domain, nested on wt-a, then a third domain granting wt-b"
"$confine" -allow-dir "$hub" -- "$confine" -allow-dir "$hub/wt-a" -- "$confine" -allow-dir "$hub/wt-b" -- sh "$self" check widen "$dir"
echo "== hub domain: the hub-wide shell after a child narrowed itself"
"$confine" -allow-dir "$hub" -- sh -c '"$1" -allow-dir "$2/hub/wt-a" -- true && sh "$3" check hub-after "$2"' sh "$confine" "$dir" "$self"
echo "== the nested domain's own child, started by a shell in it"
"$confine" -allow-dir "$hub" -- "$confine" -allow-dir "$hub/wt-a" -- sh -c 'sh "$1" check grandchild "$2"' sh "$self" "$dir"
