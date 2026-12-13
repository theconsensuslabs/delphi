"""Grades the probes whose only improvement is dropping redundant leaves:
counts the column references left in each engine's printed filter and
compares that with the fewest the reference allows. table.py calls grades()."""
import json, os, re, subprocess, tempfile

COLS = "x y z w s n p q r id".split()
MENTION = re.compile(r"(?<![A-Za-z0-9_])(?:scan_)?(?:%s)(?![A-Za-z0-9_(])" % "|".join(COLS))
SQLITE = os.path.expanduser("~/.cache/delphi/sqlite/sqlite3")
BOOLEAN = os.path.join(os.path.dirname(os.path.abspath(__file__)), "../probes/boolean-minimization")
SEEKS = {"SeekGE", "SeekGT", "SeekLE", "SeekLT", "IdxGE", "IdxGT", "IdxLE", "IdxLT"}
# Variants each column reads from another engine's results, renamed.
RENAME = {
  "postgres": ("postgres", {"exclusion": None, "exclusion-indexed": None}),
  "postgres+ce": ("postgres", {"plain": None, "indexed": None, "exclusion": "plain", "exclusion-indexed": "indexed"}),
}


def load(results, engine):
  """{query: {variant: record}} from RESULTS/ENGINE.jsonl."""
  source, rename = RENAME.get(engine, (engine, {}))
  out = {}
  for l in open(os.path.join(results, source + ".jsonl")):
    r = json.loads(l)
    variant = rename.get(r["variant"], r["variant"])
    if variant:
      out.setdefault(r["query"], {})[variant] = r
  return out


def predicate(query):
  """The WHERE clause of a probe, which is always SELECT count(*) FROM t WHERE ..."""
  return query.removeprefix("SELECT count(*) FROM t WHERE ")


def filter_text(engine, plan):
  """The parts of a printed plan that test rows; None when the plan shows no filter."""
  keep = []
  # A row fetched while planning tests every leaf there and prints none.
  if any("Rows fetched before execution" in l for l in plan):
    return None
  if engine == "duckdb":
    keep = [m for l in plan for m in re.findall(r"(?:Filters|FILTER; Expression): (.*?)(?:; Table|$)", l)]
  elif engine == "datafusion":
    keep = [l.split("Filter:", 1)[1] for l in plan if "Filter:" in l]
  elif engine == "clickhouse":
    # The rewritten query ClickHouse prints first is the one it runs; a
    # filter evaluated while reading never appears as a plan step.
    keep = [l for l in plan if re.match(r"(PREWHERE|WHERE) ", l)]
  elif engine == "postgres":
    keep = [l.split(":", 1)[1] for l in plan if re.search(r"^\s*(Filter|Index Cond|One-Time Filter):", l)]
  elif engine == "mysql":
    keep = [l for l in plan if "Filter:" in l or "lookup" in l]
    if not any("Filter:" in l for l in plan):
      keep += [l.split(" over ", 1)[1] for l in plan if "range scan" in l and " over " in l]
  elif engine == "mariadb":
    keep = [l.split(":", 1)[1] for l in plan if l.startswith("rewritten WHERE:")]
    # A const table is read while planning, which leaves WHERE as a constant.
    if any(k.strip() in ("1", "0") for k in keep):
      return None
  elif engine == "calcite":
    keep = [l.split("condition:", 1)[1] for l in plan if "condition:" in l]
  elif engine == "hyper":
    keep = [p.split(":", 1)[1] for l in plan for p in l.split("; ") if p.startswith(("restriction:", "residual:"))]
  elif engine == "mongodb":
    keep = [l.split(":", 1)[1] for l in plan if l.startswith("parsed:")]
  elif engine == "elasticsearch":
    keep = [l.split(":", 1)[1] for l in plan if l.startswith("dsl:")]
  elif engine == "cockroach":
    depth = None
    for l in plan:
      ind = len(l) - len(l.lstrip(" │├└─"))
      if depth is not None and ind <= depth:
        depth = None
      if depth is not None:
        keep.append(l)
      elif l.rstrip().endswith("filters"):
        depth = ind
      elif "constraint:" in l and "check constraint" not in l:
        # A span names the column by ordinal, as /1: [/7 - /7].
        keep.append(" x" * len(re.findall(r"/\w+:", l)))
  text = " ".join(keep)
  if not text.strip():
    return None
  return text


def sqlite_references(db, pred):
  """Column references in SQLite's bytecode: each Column load and SeekRowid
  tests one leaf, and an index span counts once per distinct key register,
  so an equality's SeekGE and IdxGT on one key count once."""
  out = subprocess.run([SQLITE, db, "EXPLAIN SELECT count(*) FROM t WHERE " + pred],
                       capture_output=True, text=True, timeout=30).stdout
  n, keys = 0, set()
  for line in out.splitlines()[2:]:
    f = line.split()
    if len(f) < 5: continue
    op = f[1]
    if op in ("Column", "SeekRowid"):
      n += 1
    elif op in SEEKS:
      keys.add(f[4])
  return n + len(keys)

def references(text):
  text = re.sub(r"'[^']*'", "''", text)
  text = re.sub(r"(`?[A-Za-z_]\w*`?\.)+(?=`?[A-Za-z_])", "", text)
  return len(MENTION.findall(text)) + len(re.findall(r"__common_expr_\d+", text))

def droppable(pred, verdicts):
  """How many leaves can go together: of a leaf repeated n times and
  redundant in every copy, only n - 1 copies can go."""
  listed = {}
  for v in verdicts:
    leaf = v[len("redundant: "):].rsplit(", as ", 1)[0]
    listed[leaf] = listed.get(leaf, 0) + 1
  total = 0
  for leaf, n in listed.items():
    copies = len(re.findall(re.escape(leaf) + r"(?![0-9A-Za-z_])", pred))
    total += n - 1 if n == copies and n > 1 else n
  return total

def sqlite_databases(directory):
  """SQLite's probe table, plain and indexed, for reading bytecode."""
  setup = open(os.path.join(BOOLEAN, "probes.sql.sqlite")).read()
  indexes = open(os.path.join(BOOLEAN, "indexes.sql")).read()
  paths = {"plain": os.path.join(directory, "plain.db"), "indexed": os.path.join(directory, "indexed.db")}
  for variant, path in paths.items():
    script = setup + (indexes if variant == "indexed" else "")
    subprocess.run([SQLITE, path], input=script, text=True, check=True, timeout=120)
  return paths


def grades(results, engines, no_check):
  """{(engine, variant, query): (left, fewest)}, where left is None when the
  plan does not show the filter."""
  check = load(results, "online")
  nocheck = load(results, "online-nocheck")
  out = {}
  with tempfile.TemporaryDirectory() as tmp:
    databases = sqlite_databases(tmp)
    for e in engines:
      rows = load(results, e)
      for q in check:
        ref = (nocheck if e in no_check else check)[q]["default"]
        if ref["plan"][0] != "satisfiable" or len(ref["plan"]) == 1 or q.endswith("OR id = 7"):
          continue
        pred = predicate(q)
        fewest = references(pred) - droppable(pred, ref["plan"][1:])
        for v in ("plain", "indexed"):
          r = rows.get(q, {}).get(v)
          if not r or r["plan"][0].startswith("error"):
            continue
          if e == "sqlite":
            left = sqlite_references(databases[v], pred)
          else:
            t = filter_text(e.split("+")[0], r["plan"])
            left = None if t is None else references(t)
          out[e, v, q] = (left, fewest)
  return out
