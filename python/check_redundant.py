"""Checks a reference's "redundant" verdicts against data.

  check_redundant.py PROBES.sql VERDICTS.jsonl

VERDICTS is delphi -json output from the online or z3 reference on
PROBES. For every verdict "redundant: LEAF, as V", the leaf is replaced by V
in the SQL text and DuckDB counts both predicates over the probes' table;
the counts must match. Agreement between the two references cannot catch a
wrong verdict, since both read the predicate through translate.py's parser.
A count is a necessary check only: it covers the rows in the table, not
every table.

When a leaf's text occurs more than once, the verdict passes if replacing
some occurrence keeps the count, and the report says it was ambiguous.
A verdict whose leaf matches no occurrence fails. Exits 1 on any failure.
"""
import json
import os
import subprocess
import sys
import tempfile

import sqlglot
from sqlglot import exp

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from oracle import sql_leaves
from translate import where

# The build delphi pins, else whatever is on PATH.
DUCKDB = os.path.expanduser("~/.cache/delphi/duckdb/duckdb")
DUCKDB = DUCKDB if os.path.exists(DUCKDB) else "duckdb"


def variants(query, leaf_text, value):
  """Each predicate with one occurrence of the leaf replaced by value."""
  out = []
  for i, leaf in enumerate(sql_leaves(where(query))):
    for name, v in ((leaf.sql(), value), ("NOT " + leaf.sql(), not value)):
      if name == leaf_text:
        tree = sqlglot.parse_one(query)
        target = list(sql_leaves(tree.args["where"].this))[i]
        target.replace(exp.Boolean(this=v))
        out.append(tree.args["where"].this.sql())
  return out


def counts(setup, predicates):
  """DuckDB's count for each predicate, in one process."""
  with tempfile.TemporaryDirectory() as d:
    script = setup + "\n.mode csv\n.headers off\n" + "".join(
      "SELECT count(*) FROM t WHERE %s;\n" % p for p in predicates)
    env = {k: v for k, v in os.environ.items() if k != "AI_AGENT"}
    out = subprocess.run([DUCKDB, os.path.join(d, "t.duckdb")], input=script, capture_output=True, text=True, env=env)
    if out.returncode:
      sys.exit("duckdb failed: " + out.stderr[-500:])
    lines = out.stdout.split()
    assert len(lines) == len(predicates), (len(lines), len(predicates), out.stderr[-300:])
    return [int(l) for l in lines]


def main():
  if len(sys.argv) != 3:
    sys.exit("usage: check_redundant.py PROBES.sql VERDICTS.jsonl")
  probes, verdicts = sys.argv[1:3]
  setup = open(probes).read().split("\n---\n")[0]
  checks = []
  for line in open(verdicts):
    r = json.loads(line)
    for v in r["plan"]:
      if v.startswith("redundant: "):
        leaf, _, value = v[len("redundant: "):].rpartition(", as ")
        checks.append((r["query"], leaf, value == "TRUE", variants(r["query"], leaf, value == "TRUE")))
  predicates = sorted({where(q).sql() for q, _, _, _ in checks} | {p for _, _, _, vs in checks for p in vs})
  count = dict(zip(predicates, counts(setup, predicates)))
  failed = ambiguous = 0
  for query, leaf, value, vs in checks:
    want = count[where(query).sql()]
    kept = [p for p in vs if count[p] == want]
    if not kept:
      failed += 1
      print("FAIL %s: %s as %s gives %s, want %d" % (
        query, leaf, value, [count[p] for p in vs] or "no matching leaf", want))
    elif len(vs) > 1:
      ambiguous += 1
  print("%d verdicts checked, %d failed, %d on a leaf that occurs more than once" % (len(checks), failed, ambiguous))
  sys.exit(1 if failed else 0)


if __name__ == "__main__":
  main()
