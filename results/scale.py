"""Scale runs: sample memory while one runs, summarize them, print the table.

  scale.py sample PID         prints "unix_us rss_kb" for PID's process tree
                              every 100 ms until PID exits
  scale.py summarize OUT      reads scale.sh's OUT and prints JSON: for each
                              engine, family, variant, and size, the verdict,
                              the median ms over the repeats, the peak MB, and
                              the error text when the run failed
  scale.py table SUMMARY      prints the large-shapes table for docs/scale.md
"""
import json
import os
import re
import statistics
import subprocess
import sys
import time

FAMILIES = ["bounds-unsat", "bounds-implied", "ne-unsat", "in-unsat", "or-pk", "dead-arms", "valid", "distribute",
            "late-conflict"]
LARGE = ["ne-chain", "gt-chain", "or-eq", "or-pk", "or-and"]
SIZES = [1024, 4096, 16384, 65536]
ENGINES = [("duckdb", "DuckDB"), ("sqlite", "SQLite"), ("datafusion", "DataFusion"), ("hyper", "Hyper"),
           ("calcite", "Calcite"), ("postgres", "PostgreSQL"), ("mysql", "MySQL"), ("mariadb", "MariaDB"),
           ("clickhouse", "ClickHouse"), ("cockroach", "CockroachDB"), ("mongodb", "MongoDB"),
           ("elasticsearch", "Elasticsearch")]
PREFIX = "SELECT count(*) FROM t WHERE "


def sample(root):
  while True:
    ps = subprocess.run(["ps", "-A", "-o", "pid=,ppid=,rss="], capture_output=True, text=True).stdout
    children, rss = {}, {}
    for line in ps.split("\n"):
      parts = line.split()
      if len(parts) == 3:
        pid, ppid, kb = map(int, parts)
        children.setdefault(ppid, []).append(pid)
        rss[pid] = kb
    if root not in rss:
      return
    total, stack = 0, [root]
    while stack:
      p = stack.pop()
      total += rss.get(p, 0)
      stack += children.get(p, [])
    print(int(time.time() * 1e6), total, flush=True)
    time.sleep(0.1)


def verdict(record):
  a = " ".join(record["assert"])
  if "FAIL timeout" in a:
    return "timeout"
  if "query failed" in a or record["plan"][:1] and record["plan"][0].startswith("error"):
    return "error"
  if "FAIL result" in a:
    return "wrong"
  if "OK empty" in a:
    return "empty"
  if "RUNTIME empty" in a:
    return "empty at run time"
  return "scan"


def error_text(record):
  text = " ".join(record["plan"][:1] + [record.get("result", "")])
  text = re.sub(r'"SELECT .*?": ', "", text, flags=re.S)
  return re.sub(r"\s+", " ", text)[:200]


def summarize(out):
  summary, versions = {}, {}
  for name in sorted(os.listdir(out)):
    m = re.fullmatch(r"([a-z]+)\.(.+)\.jsonl", name)
    if not m:
      continue
    engine, family = m.groups()
    large = re.fullmatch(r"large-(.+)-(\d+)", family)
    if large:
      family = "large-" + large.group(1)
    base = os.path.join(out, name[:-len(".jsonl")])
    # Records with no plan compare variants; every run also has a record with one.
    records = [r for r in (json.loads(line) for line in open(base + ".jsonl") if line.strip()) if "plan" in r]
    memory = [tuple(map(int, line.split())) for line in open(base + ".mem") if line.strip()]
    killed = re.search(r"killed at (\d+)MB", open(base + ".err").read())
    if records and records[0].get("version"):
      versions[engine] = records[0]["version"].split()[0].removeprefix("v").removesuffix("-MariaDB")
    groups = {}
    for r in records:
      size = int(large.group(2)) if large else predicate_size(r["query"][len(PREFIX):])
      groups.setdefault((r["variant"], size), []).append(r)
    cells = summary.setdefault(engine, {}).setdefault(family, {})
    for (variant, size), rs in groups.items():
      start = min(r["started_us"] for r in rs)
      end = max(r["started_us"] + r["elapsed_us"] for r in rs)
      cell = {"verdict": verdict(rs[0]), "ms": round(statistics.median(r["elapsed_us"] for r in rs) / 1000),
              "mb": max([kb for t, kb in memory if start <= t <= end] or [0]) // 1024, "repeats": len(rs)}
      if cell["verdict"] == "error":
        cell["error"] = error_text(rs[0])
      cells.setdefault(variant, {})[str(size)] = cell
    if killed and large:
      cells.setdefault("plain", {})[large.group(2)] = {"verdict": "killed", "mb": int(killed.group(1))}
  json.dump({"versions": versions, "runs": summary}, sys.stdout, indent=1, sort_keys=True)
  print()


SCALE_SIZE = {}


def predicate_size(predicate):
  if not SCALE_SIZE:
    sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "../probes/boolean-minimization"))
    import generate
    for generate.SHAPE in ("balanced", "deep"):
      for family, (check, sizes, build) in generate.FAMILIES.items():
        for n in sizes:
          SCALE_SIZE[build(n)] = n
  return SCALE_SIZE[predicate]


# What each engine's error says, in a few words. MySQL's is delphi's: the
# optimizer trace it reads is cut at MySQL's default 1 MB.
REASONS = [
  ("json_extract", "not measured"),
  ("compiling generated Java code", "🚫 generated code does not compile"),
  ("AST is too big", "🚫 AST past 50,000 nodes"),
  ("Max query size exceeded", "🚫 query past the size limit"),
  ("causing stack overflow when generating the parsing tree", "🚫 parse tree too deep"),
  ("SQL statement is too large", "🚫 query past the size limit"),
  ("Expression tree is too large", "🚫 past the depth limit of 1,000"),
  ("stack depth limit exceeded", "🚫 past the stack depth limit"),
  ("while converting", "🚫 fails converting to a plan, no reason given"),
  ("memory budget exceeded", "🚫 past the 256 MB SQL memory budget"),
  ("overflowed its stack", "❌ crashed: stack overflow"),
  ("all shards failed", "❌ all shards failed"),
]


def cell_text(cell):
  if cell is None:
    return "not run"
  if cell["verdict"] == "killed":
    return "❌ killed past %s MB" % format(cell["mb"], ",")
  if cell["verdict"] == "timeout":
    return "❌ timeout"
  if cell["verdict"] == "error":
    return next((reason for text, reason in REASONS if text in cell["error"]), "🚫 error")
  return "%s ms, %s MB" % (format(cell["ms"], ","), format(cell["mb"], ","))


def table(summary_path):
  saved = json.load(open(summary_path))
  summary, versions = saved["runs"], saved["versions"]
  print("| Engine | Shape | " + " | ".join(format(n, ",") + " terms" for n in SIZES) + " |")
  print("|---|---|" + "---|" * len(SIZES))
  for engine, name in ENGINES:
    for shape in LARGE:
      cells = summary.get(engine, {}).get("large-" + shape, {}).get("plain", {})
      row, stopped = [], False
      for n in SIZES:
        cell = cells.get(str(n))
        row.append("" if stopped else cell_text(cell))
        stopped = stopped or cell is None or cell["verdict"] not in ("scan", "empty", "empty at run time")
      label = "%s %s" % (name, versions[engine]) if shape == LARGE[0] else ""
      print("| %s | %s | %s |" % (label, shape, " | ".join(row)))


if __name__ == "__main__":
  if sys.argv[1:2] == ["sample"] and len(sys.argv) == 3:
    sample(int(sys.argv[2]))
  elif sys.argv[1:2] == ["summarize"] and len(sys.argv) == 3:
    summarize(sys.argv[2])
  elif sys.argv[1:2] == ["table"] and len(sys.argv) == 3:
    table(sys.argv[2])
  else:
    sys.exit(__doc__)
