#!/bin/bash
# memcap.sh CAP_MB COMMAND [ARGS...]: runs COMMAND and kills its whole
# process tree once the tree's memory passes CAP_MB, checking once a second.
# On macOS memory is top's MEM, which counts compressed pages; elsewhere it is
# the resident set from ps. Prints the peak on exit and exits with COMMAND's
# status, or 137 when the cap killed it. run.sh and scale.sh take it as WRAP:
#
#   WRAP="results/memcap.sh 3000" results/scale.sh OUT duckdb
set -u
[ $# -ge 2 ] || { echo "usage: memcap.sh CAP_MB COMMAND [ARGS...]" >&2; exit 2; }
cap=$1; shift
case $cap in '' | *[!0-9]*) echo "memcap: cap $cap is not a number of MB" >&2; exit 2 ;; esac

# tree prints $1 and every process below it.
tree() {
	ps -A -o pid=,ppid= | awk -v root="$1" '
		{ kids[$2] = kids[$2] " " $1 }
		END {
			n = 1; q[1] = root; out = root
			for (i = 1; i <= n; i++) {
				split(kids[q[i]], k, " ")
				for (j in k) if (k[j] != "") { q[++n] = k[j]; out = out " " k[j] }
			}
			print out
		}'
}

# footprint prints the total memory of $1's tree in MB.
footprint() {
	local pids
	pids=$(tree "$1")
	if [ "$(uname)" = Darwin ]; then
		top -l 1 -s 0 -stats pid,mem 2>/dev/null | awk -v pids="$pids" '
			BEGIN { split(pids, p, " "); for (i in p) want[p[i]] = 1 }
			want[$1] {
				v = $2; u = substr(v, length(v)); sub(/[BKMG+-]+$/, "", v)
				if (u == "G") mb += v * 1024
				else if (u == "M") mb += v
				else if (u == "K") mb += v / 1024
				else if (u == "B") mb += v / 1048576
			}
			END { printf "%d\n", mb }'
	else
		ps -o rss= -p "$(echo $pids | tr ' ' ,)" | awk '{ kb += $1 } END { printf "%d\n", kb / 1024 }'
	fi
}

child=""
trap '[ -n "$child" ] && kill -9 $(tree "$child") 2>/dev/null' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

"$@" &
child=$!
peak=0
while kill -0 "$child" 2>/dev/null; do
	mb=$(footprint "$child")
	[ "$mb" -gt "$peak" ] && peak=$mb
	if [ "$mb" -gt "$cap" ]; then
		kill -9 $(tree "$child") 2>/dev/null
		wait "$child"
		child=""
		echo "memcap: killed at ${peak}MB, cap ${cap}MB: $*" >&2
		exit 137
	fi
	sleep 1
done
wait "$child"
status=$?
child=""
echo "memcap: peak ${peak}MB of ${cap}MB" >&2
exit "$status"
