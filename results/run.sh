#!/bin/bash
# run.sh OUT ENGINE...: runs a probe set from probes/boolean-minimization,
# PROBES (default probes.sql, or composed.sql), on each engine, on a plain
# table and with indexes on x and p, plus PostgreSQL with
# constraint_exclusion = on both ways, and writes OUT/ENGINE.jsonl.
# online-nocheck reruns the reference on a schema with no CHECK constraint.
# DELPHI names the delphi binary (default: delphi on PATH), and
# WRAP, when set, is a command each run goes through, such as a memory cap.
set -eu
[ $# -ge 2 ] || { echo "usage: run.sh OUT ENGINE..." >&2; exit 2; }
out=$(cd "$1" && pwd); shift
delphi=${DELPHI:-delphi}
case $delphi in */*) delphi=$(cd "$(dirname "$delphi")" && pwd)/$(basename "$delphi") ;; esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
probes=${PROBES:-probes.sql}
cd "$(dirname "$0")/../probes/boolean-minimization"
for e in "$@"; do
  start=$(date +%s)
  case $e in
    online | z3) args="-json $e $probes" ;;
    online-nocheck)
      cp "$probes" "$tmp/$probes"
      cp probes.sql.calcite "$tmp/$probes.online"
      args="-json online $tmp/$probes" ;;
    postgres) args="-run -json -query-timeout 20s -variant plain -variant indexed:setup=indexes.sql
      -variant exclusion:setup=constraint-exclusion.sql -variant exclusion-indexed:setup=constraint-exclusion-indexed.sql $e $probes" ;;
    *) args="-run -json -query-timeout 20s -variant plain -variant indexed:setup=indexes.sql $e $probes" ;;
  esac
  status=0
  ${WRAP:-} timeout 900 "$delphi" $args > "$out/$e.jsonl" 2> "$out/$e.err" || status=$?
  echo "$e exit $status in $(( $(date +%s) - start ))s, $(wc -l < "$out/$e.jsonl") lines, $(grep -c 'FAIL timeout' "$out/$e.jsonl" || true) timeouts"
done
