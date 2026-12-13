"""table.py RESULTS [PROBES]: the README's results table, graded from delphi's JSON.

RESULTS holds ENGINE.jsonl for every engine, online.jsonl, and
online-nocheck.jsonl, as run.sh writes them for PROBES (default
probes.sql). Each cell compares the engine's plan with the best plan the
reference shows is possible. For composed.sql a second table gives, for each
value of each axis, how many of the probes judged each engine planned
optimally."""
import json
import os
import sys

from redundant import grades, load, predicate

ENGINES = [("duckdb", "DuckDB"), ("sqlite", "SQLite"), ("datafusion", "DataFusion"),
           ("clickhouse", "ClickHouse"), ("postgres", "PostgreSQL"),
           ("postgres+ce", "PostgreSQL with constraint_exclusion on"), ("mysql", "MySQL"),
           ("mariadb", "MariaDB"), ("calcite", "Calcite"), ("hyper", "Hyper"),
           ("mongodb", "MongoDB"), ("cockroach", "CockroachDB"), ("elasticsearch", "Elasticsearch")]
# Engines whose setup cannot declare a premise, so a premise probe does not apply.
NO_PREMISE = {"check": {"calcite", "hyper", "datafusion", "mongodb", "elasticsearch"},
              "not-null": {"mongodb", "elasticsearch"}}
# Valid probes whose printed plan has no filter left, read from each plan.
DROPPED = {("calcite", "x > 5 OR x <= 5"), ("calcite", "n IS NULL OR n IS NOT NULL"),
           ("hyper", "x > 5 OR x <= 5"), ("mongodb", "n IS NULL OR n IS NOT NULL")}
# Probes the table leaves out because another row already shows the same
# finding: longer forms of a chain no engine catches at its shortest, an
# ordinary filter graded like the smaller one, and an OR of equalities every
# engine treats as the IN list above it. Larger copies of the base
# contradiction and of the OR of primary keys grade like the smallest.
REDUNDANT = {
  "x > y AND y > z AND z > w AND w > 5 AND x < 3",
  "x < y AND y < z AND z < w AND w < x",
  "x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y < 995 AND z < 994 AND w < 993",
  "(x = 1 OR x = 2) AND (x = 3 OR x = 4)",
}
REDUNDANT_PREFIXES = ("x < 1 AND x > 1 AND", "id = 1 OR id = 6 OR")
# Engines shown to decide CHECK-dependent probes from column statistics: each
# plans them the same on a table with no CHECK constraint.
STATISTICS = {"duckdb", "clickhouse"}
# Errors from delphi's translation into an engine's own query language,
# where that language has no equivalent of the SQL.
UNTRANSLATABLE = ("no MongoDB filter keeps",)


def version(results, engine):
  """The engine's version as its results record it, trimmed to the number."""
  line = open(os.path.join(results, engine.split("+")[0] + ".jsonl")).readline()
  v = json.loads(line)["version"].split()[0]
  return v.removeprefix("v").removesuffix("-MariaDB")


def mark(r, or_arm):
  """E empty plan, R zero rows read at run time (or, under OR id = 7, the
  work of a lookup), W wrong count, x rejected, n/a untranslatable."""
  if r is None:
    return "?"
  if r["plan"] and r["plan"][0].startswith("error"):
    return "n/a" if any(u in r["plan"][0] for u in UNTRANSLATABLE) else "x"
  asserts = r["assert"]
  if not any(a.startswith("OK result") for a in asserts):
    return "W"
  if any(a.startswith("OK empty") for a in asserts):
    return "E"
  if any(a.startswith("RUNTIME empty") for a in asserts):
    return "R"
  if or_arm and any(a.startswith("OK reads") for a in asserts):
    return "R"
  return "."


# The axes the composed probes vary, in the order the summary lists them.
AXES = ["seed", "form", "nulls", "premise", "depth"]


def main(results, probes_name="probes.sql"):
  probes = os.path.join(os.path.dirname(os.path.abspath(__file__)), "../probes/boolean-minimization", probes_name)
  engines = [e for e, _ in ENGINES]
  data = {e: load(results, e) for e in engines}
  online = load(results, "online")
  nocheck = load(results, "online-nocheck")
  left = grades(results, engines, NO_PREMISE["check"])
  score = {e: [0, 0] for e in engines}
  by_axis = {}
  names = []
  for e, name in ENGINES:
    words = name.split(" ", 1)
    names.append(" ".join([words[0], version(results, e)] + words[1:]))
  print("| Probe | " + " | ".join(names) + " | Reference verdict | Redundant leaves |")
  print("|---|" + "---|" * (len(ENGINES) + 2))
  for line in open(probes).read().split("\n---\n")[1].splitlines():
    if line.startswith("-- "):
      print("| **%s** |" % line[3:] + " |" * (len(ENGINES) + 2))
      continue
    q = line.split(";")[0]
    pred = predicate(q)
    if pred in REDUNDANT or pred.startswith(REDUNDANT_PREFIXES):
      continue
    note = line.split("# ")[1] if "# " in line else ""
    axes = dict(kv.split("=") for kv in note.split())
    premise = axes.get("premise", "none")
    o = online[q]["default"]["plan"]
    # A composed probe in distribute form keeps an id = 7 arm once factored.
    or_arm = axes.get("form") == "or-arm" or (axes.get("form") == "distribute" and "seed" in axes)
    on_check = premise == "check" or nocheck[q]["default"]["plan"] != o
    # What the best possible plan does, from the reference's verdict.
    if o[0] == "unsatisfiable":
      ideal = "E"
    elif o[0] == "valid":
      ideal = "T"
    elif or_arm and "reads <=" in line:
      ideal = "R"
    elif len(o) > 1:
      ideal = "redundant"
    elif q.endswith("WHERE id = 7"):
      ideal = "baseline"
    else:
      ideal = "."

    def grade(m, e, variant):
      words = {"W": "⛔ wrong count", "x": "🚫 rejected", "n/a": "n/a"}
      if m in words:
        return words[m]
      if ideal == "baseline":
        return "➖ baseline"
      if ideal == "redundant":
        if (e, variant, q) not in left:
          # The redundancy rests on a CHECK constraint this engine cannot declare.
          return "n/a"
        n, fewest = left[e, variant, q]
        if n is None:
          return "➖ not shown"
        g = "✅ optimal" if n <= fewest else "❌ missed"
      elif m == ideal or (ideal == "R" and m == "E"):
        g = "✅ optimal"
      elif ideal == "E" and m == "R":
        g = "🟡 run time"
      else:
        g = "❌ missed"
      if g != "❌ missed" and on_check and e in STATISTICS:
        g += " (statistics)"
      return g

    cells = []
    for e in engines:
      v = data[e].get(q, {})
      p, i = mark(v.get("plain"), or_arm), mark(v.get("indexed"), or_arm)
      # SQLite counts virtual machine steps, never rows. Without an index, a
      # run at lookup cost cannot have scanned, so it read no rows.
      if e == "sqlite" and p == "." and ideal == "E" and any(a.startswith("OK reads") for a in v["plain"]["assert"]):
        p = i = "R"
      if (e, pred) in DROPPED:
        p, i = p.replace(".", "T"), i.replace(".", "T")
      if e in NO_PREMISE.get(premise, ()):
        p = i = "n/a"
      p, i = grade(p, e, "plain"), grade(i, e, "indexed")
      if p not in ("➖ baseline", "➖ not shown", "n/a"):
        score[e][1] += 1
        score[e][0] += p.startswith("✅") or i.startswith("✅")
        for axis in AXES:
          if "seed" in axes:
            cell = by_axis.setdefault((axis, axes[axis]), {}).setdefault(e, [0, 0])
            cell[1] += 1
            cell[0] += p.startswith("✅") or i.startswith("✅")
      cells.append(p if p == i else "%s plain, %s indexed" % (p.split()[0], i.split()[0]))
    shown = pred if len(pred) < 60 else pred[:57] + "..."
    print("| `%s` | %s | %s | %s |" % (shown, " | ".join(cells), o[0], len(o) - 1 if len(o) > 1 else "none"))
  print("| **Optimal, of the probes judged** | " + " | ".join("%d of %d" % tuple(score[e]) for e in engines) + " | | |")
  if by_axis:
    print()
    print("| Axis value | " + " | ".join(names) + " |")
    print("|---|" + "---|" * len(ENGINES))
    for axis in AXES:
      for (a, value), cells in by_axis.items():
        if a == axis:
          print("| %s=%s | %s |" % (axis, value, " | ".join(
            "%d of %d" % tuple(cells[e]) if e in cells else "none judged" for e in engines)))


if __name__ == "__main__":
  if len(sys.argv) not in (2, 3):
    sys.exit("usage: table.py RESULTS [PROBES]")
  main(*sys.argv[1:])
