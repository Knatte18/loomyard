#!/bin/sh
# run.sh builds the area access probes and runs each of them three times, each run in its own empty directory.
# Give it a work directory outside every hub's area and outside the tracked tree; it builds the binaries into <work>/bin:
#
#   sh docs/research/platform/area-access-probes/run.sh <work directory>
#
# It builds from the repository it lies in and writes each run's output to data/<probe>-run<n>.txt beside it.
# No probe restricts this shell or any process but the ones it starts.
# netprobe and proxyprobe connect to github.com, proxy.golang.org and sum.golang.org;
# proxyprobe sends each of its timed programs 20 times direct and 20 times through its proxy.
set -eu

if [ $# -ne 1 ]; then
	echo "usage: run.sh <work directory>" >&2
	exit 2
fi
here=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
root=$(git -C "$here" rev-parse --show-toplevel)
mkdir -p "$1"
work=$(CDPATH= cd -- "$1" && pwd -P)
data="$here/data"
bin="$work/bin"
mkdir -p "$data" "$bin"

for probe in confine netprobe proxyprobe; do
	(cd "$root" && CGO_ENABLED=0 go build -o "$bin/$probe" "$here/$probe/main.go")
done
cp "$here/folders.sh" "$bin/folders.sh"

status=0
for run in 1 2 3; do
	for probe in netprobe proxyprobe folders; do
		dir="$work/run$run-$probe"
		rm -rf "$dir"
		mkdir -p "$dir"
		out="$data/$probe-run$run.txt"
		case $probe in
		netprobe) set -- "$bin/netprobe" -confine "$bin/confine" ;;
		proxyprobe) set -- "$bin/proxyprobe" -confine "$bin/confine" -netprobe "$bin/netprobe" ;;
		folders) set -- sh "$bin/folders.sh" "$bin/confine" "$dir" ;;
		esac
		echo "== $probe, run $run, in $dir"
		# The work directory's path is written as <work>, so the data holds no path of the machine it ran on.
		code=0
		(cd "$dir" && timeout 3600 "$@") >"$out.raw" 2>&1 || code=$?
		sed "s|$work|<work>|g" "$out.raw" >"$out"
		rm -f "$out.raw"
		if [ "$code" -eq 0 ]; then
			echo "   $(tail -n 1 "$out")"
		else
			echo "   exit $code: $(tail -n 1 "$out")"
			status=1
		fi
	done
done
exit $status
