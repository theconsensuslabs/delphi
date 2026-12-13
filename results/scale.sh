#!/bin/bash
# scale.sh OUT ENGINE...: runs the scale families (plain and indexed, one run
# per family) and the large shapes (plain, or-and also indexed, one run per
# size, stopping a shape at the first size that fails) on each engine, and
# writes OUT/ENGINE.FAMILY.jsonl with the engine's process-tree memory beside
# it in OUT/ENGINE.FAMILY.mem. SHAPE=deep writes every predicate as a
# left-deep chain instead of a balanced tree. DELPHI and WRAP work as in
# run.sh.
set -eu
[ $# -ge 2 ] || { echo "usage: scale.sh OUT ENGINE..." >&2; exit 2; }
out=$(cd "$1" && pwd); shift
here=$(cd "$(dirname "$0")" && pwd)
delphi=${DELPHI:-delphi}
case $delphi in */*) delphi=$(cd "$(dirname "$delphi")" && pwd)/$(basename "$delphi") ;; esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
~/.cache/delphi/venv/bin/python "$here/../probes/boolean-minimization/generate.py" scale "$tmp" ${SHAPE:+"$SHAPE"} > /dev/null
cd "$tmp"

run() { # LABEL FILE QUERY-TIMEOUT VARIANT-ARGS...
  label=$1 file=$2 limit=$3; shift 3
  ${WRAP:-} timeout 900 "$delphi" -run -json -query-timeout "$limit" "$@" "$e" "$file" \
    > "$out/$label.jsonl" 2> "$out/$label.err" &
  job=$!
  python3 "$here/scale.py" sample $job > "$out/$label.mem" &
  status=0
  wait $job || status=$?
  wait
  echo "$label exit $status, $(wc -l < "$out/$label.jsonl") lines, $(grep -c 'FAIL timeout' "$out/$label.jsonl" || true) timeouts"
}

for e in "$@"; do
  for f in bounds-unsat bounds-implied ne-unsat in-unsat or-pk dead-arms valid distribute late-conflict; do
    run "$e.$f" "$f.sql" 20s -variant plain -variant indexed:setup=indexes.sql
  done
  for f in ne-chain gt-chain or-eq or-pk or-and; do
    variants="-variant plain"
    [ $f = or-and ] && variants="$variants -variant indexed:setup=indexes.sql"
    for n in 1024 4096 16384 65536; do
      sed -n '1,/^---$/p' "large-$f.sql" > "large-$f-$n.sql"
      grep " size=$n\$" "large-$f.sql" >> "large-$f-$n.sql"
      for link in large-$f.sql.*; do ln -sf "$(readlink "$link")" "large-$f-$n.sql.${link##*.}"; done
      run "$e.large-$f-$n" "large-$f-$n.sql" 30s $variants
      want=$(( $(grep -c " size=$n\$" "large-$f-$n.sql") * $(echo $variants | grep -o variant | wc -l) ))
      label=$out/$e.large-$f-$n
      if [ "$(wc -l < "$label.jsonl")" -lt $want ] || grep -q 'FAIL timeout\|query failed\|"plan":\["error' "$label.jsonl"; then
        echo "$e $f stops at $n"
        break
      fi
    done
  done
done
