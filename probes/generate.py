"""Writes the predicate simplification probes for delphi.

  generate.py probes            rewrites probes.sql beside this file
  generate.py scale DIRECTORY   writes one file per scale family into DIRECTORY

Each expected result comes from a three-valued evaluator over the data
definition below, not from any engine. Run it with the delphi driver's
Python, which has sqlglot: ~/.cache/delphi/venv/bin/python generate.py.
"""
import os
import re
import sys
import sqlglot
from sqlglot import exp

HERE = os.path.dirname(os.path.abspath(__file__))
ENGINES = ["calcite", "clickhouse", "cockroach", "datafusion", "elasticsearch", "hyper", "mariadb", "mongodb",
           "mysql", "sqlite"]

HEADER = """-- Predicate simplification probes for delphi, laid out on the seven axes
-- in probe-axes.md. Each probe varies one axis from the base probe,
-- `x > 5 AND x < 3`, and its note gives every coordinate:
--
--   goal     unsat, valid, implied (an atom the rest implies), or smaller
--   theory   prop (opaque booleans), bounds (one column against constants),
--            bounds-ne (with <>), int-bounds (needs integer tightening),
--            diff (differences between columns), diff-ne (with <>), euf
--            (functions as opaque terms), euf+range (needs what lower()
--            returns), lin-real, lin-int, string, like, a + of two, or
--            combination (needs two theories to exchange equalities)
--   nulls    no (NOT NULL columns), yes (a nullable column), or literal
--   form     top, or-arm, distribute, or split
--   width    the size of the smallest contradictory or implying subset
--   premise  none, not-null, or check
--   atoms    the number of atoms
--
-- Every engine loads the same 10,000 rows: id from 1 to 10,000; x, y, z, and
-- w as id, 7 * id, 13 * id, and 17 * id mod 1000; n as id mod 1000 except
-- NULL when id is a multiple of 10; p, q, and r true when id is a multiple of
-- 2, 3, and 5; and s as id written in digits. Each `result` is computed from
-- that definition by a three-valued evaluator, not by any engine, so a wrong
-- answer fails whatever the plan looks like. Contradictions under an OR carry
-- an `id = 7` arm, so the answer is 1, and an engine that folds the whole
-- predicate away by mistake returns 0.
--
-- `assert empty` marks a predicate false for every row, which a complete
-- simplifier plans as no scan; `reads <= 50` holds when executing it does
-- about the work of a single-row lookup. Run with
-- -variant indexed:setup=indexes.sql to compare a table with secondary indexes.
CREATE TABLE t (
  id INTEGER PRIMARY KEY, x INTEGER NOT NULL CHECK (x >= 0), y INTEGER NOT NULL, z INTEGER NOT NULL,
  w INTEGER NOT NULL, n INTEGER, p BOOLEAN NOT NULL, q BOOLEAN NOT NULL, r BOOLEAN NOT NULL, s VARCHAR NOT NULL CHECK (length(s) <= 5));
INSERT INTO t
  WITH RECURSIVE g(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM g WHERE i < 10000)
  SELECT i, i % 1000, i * 7 % 1000, i * 13 % 1000, i * 17 % 1000, CASE WHEN i % 10 = 0 THEN NULL ELSE i % 1000 END,
         i % 2 = 0, i % 3 = 0, i % 5 = 0, CAST(i AS VARCHAR) FROM g;
ANALYZE t;
---
"""

ROWS = [dict(id=i, x=i % 1000, y=i * 7 % 1000, z=i * 13 % 1000, w=i * 17 % 1000,
             n=None if i % 10 == 0 else i % 1000, p=i % 2 == 0, q=i % 3 == 0, r=i % 5 == 0, s=str(i))
        for i in range(1, 10001)]


def value(n, row):
  if isinstance(n, exp.Paren):
    return value(n.this, row)
  if isinstance(n, exp.Column):
    return row[n.name]
  if isinstance(n, exp.Null):
    return None
  if isinstance(n, exp.Literal):
    return n.this if n.is_string else int(n.this)
  if isinstance(n, exp.Neg):
    v = value(n.this, row)
    return None if v is None else -v
  if isinstance(n, exp.Lower):
    v = value(n.this, row)
    return None if v is None else v.lower()
  if isinstance(n, exp.Length):
    v = value(n.this, row)
    return None if v is None else len(v)
  ops = {exp.Add: lambda a, b: a + b, exp.Sub: lambda a, b: a - b, exp.Mul: lambda a, b: a * b, exp.Mod: lambda a, b: a % b}
  if type(n) in ops:
    a, b = value(n.this, row), value(n.expression, row)
    return None if a is None or b is None else ops[type(n)](a, b)
  return truth(n, row)


def truth(n, row):
  """SQL's three-valued logic: True, False, or None for unknown."""
  if isinstance(n, exp.Paren):
    return truth(n.this, row)
  if isinstance(n, exp.Not):
    v = truth(n.this, row)
    return None if v is None else not v
  if isinstance(n, exp.And):
    a, b = truth(n.this, row), truth(n.expression, row)
    return False if a is False or b is False else None if a is None or b is None else True
  if isinstance(n, exp.Or):
    a, b = truth(n.this, row), truth(n.expression, row)
    return True if a is True or b is True else None if a is None or b is None else False
  if isinstance(n, exp.Column):
    return row[n.name]
  if isinstance(n, exp.Boolean):
    return n.this
  if isinstance(n, exp.Is):
    return value(n.this, row) is None
  if isinstance(n, exp.In):
    v = value(n.this, row)
    items = [value(e, row) for e in n.expressions]
    if v is None:
      return None
    return True if v in items else None if None in items else False
  if isinstance(n, exp.Like):
    v = value(n.this, row)
    pattern = "".join(".*" if ch == "%" else "." if ch == "_" else re.escape(ch) for ch in n.expression.this)
    return None if v is None else re.fullmatch(pattern, v, re.S) is not None
  compare = {exp.EQ: lambda a, b: a == b, exp.NEQ: lambda a, b: a != b, exp.LT: lambda a, b: a < b,
             exp.LTE: lambda a, b: a <= b, exp.GT: lambda a, b: a > b, exp.GTE: lambda a, b: a >= b}
  a, b = value(n.this, row), value(n.expression, row)
  return None if a is None or b is None else compare[type(n)](a, b)


def count(predicate):
  node = sqlglot.parse_one("SELECT count(*) FROM t WHERE " + predicate).args["where"].this
  return sum(1 for row in ROWS if truth(node, row) is True)



BASE = dict(goal="unsat", theory="bounds", nulls="no", form="top", width="2", premise="none", atoms="2")


def assertion(predicate, check):
  """check is "empty" for a contradiction at the top, "signal" for one under
  an OR beside id = 7, or "" for a result only."""
  result = count(predicate)
  asserts = ["result %d" % result]
  if check == "empty":
    assert result == 0, predicate
    asserts += ["empty", "reads <= 50"]
  if check == "signal":
    asserts += ["reads <= 50"]
  return " and ".join(asserts)


def chain(n, start, op="<", var="x"):
  return " AND ".join("%s %s %d" % (var, op, start + k) for k in range(n))


def tree(op, items):
  """items joined by op as a balanced tree, so n atoms nest about log2(n)
  deep: SQLite rejects an expression nested more than 1,000 deep, which a
  left-deep chain of 1,000 atoms reaches."""
  items = list(items)
  while len(items) > 1:
    items = ["(%s %s %s)" % (items[k], op, items[k + 1]) if k + 1 < len(items) else items[k]
             for k in range(0, len(items), 2)]
  return items[0]


def ordinary(n):
  """n satisfiable atoms: lower and upper bounds and exclusions cycling over x,
  y, z, and w."""
  atoms = []
  for k in range(n):
    column, shape = "xyzw"[k % 4], k // 4 % 3
    atoms.append("%s >= %d" % (column, k) if shape == 0 else "%s < %d" % (column, 1000 - k) if shape == 1 else "%s <> %d" % (column, k))
  return " AND ".join(atoms)


def write_probes():
  out = []

  def section(title):
    out.append("-- " + title)

  def probe(predicate, check="", **axes):
    note = " ".join("%s=%s" % kv for kv in dict(BASE, **axes).items())
    out.append("SELECT count(*) FROM t WHERE %s; -- assert %s # %s" % (predicate, assertion(predicate, check), note))

  section("Calibration: one row by primary key, the work a folded contradiction should cost.")
  out.append("SELECT count(*) FROM t WHERE id = 7; -- assert result 1 and reads <= 50")
  section("Base: an unsatisfiable pair of bounds on one column.")
  probe("x > 5 AND x < 3", "empty")

  section("Goal: which question the simplifier answers.")
  probe("x > 5 OR x <= 5", goal="valid")
  probe("x > 5 AND x > 3", goal="implied")
  probe("s LIKE '%123%' AND s LIKE '%12%'", goal="implied", theory="like")
  probe("s LIKE '%12%' AND s LIKE '%12%'", goal="implied", theory="like")
  probe("s LIKE '%99%' OR s LIKE '%99%'", goal="implied", theory="like", form="or-arm")
  probe("x = 1 OR s LIKE '%77%' OR (x = 1 AND s LIKE '%99%')", goal="smaller", theory="bounds+like", form="or-arm", width="1", atoms="4")
  probe("x = 1 OR (x = 1 AND s LIKE '%99%')", goal="smaller", theory="bounds+like", form="or-arm", width="1", atoms="3")
  probe("(x = 1 AND s LIKE '%00%') OR (x = 1 AND s LIKE '%10%')", goal="smaller", theory="bounds+like", form="or-arm", width="1", atoms="4")
  probe("(x = 1 AND s LIKE '%00%') OR (x = 2 AND s LIKE '%20%')", goal="smaller", theory="bounds+like", form="or-arm", width="1", atoms="4")
  probe("(p AND q) OR (NOT p AND r) OR (q AND r)", goal="smaller", theory="prop", form="or-arm", width="3", atoms="6")
  probe("x = 0 OR x = 6 OR x = 12 OR x = 18", goal="smaller", form="or-arm", width="1", atoms="4")

  section("Atom theory: what the atoms mean.")
  probe("p AND NOT p", "empty", theory="prop")
  probe("x IN (1, 2) AND x IN (3, 4)", "empty", atoms="4")
  probe("x = 1 AND x <> 1", "empty", theory="bounds-ne")
  probe("x > 1 AND x < 2", "empty", theory="int-bounds")
  probe("x < y AND y < x", "empty", theory="diff")
  probe("x <= y - 3 AND y <= x", "empty", theory="diff")
  probe("x IN (0, 1) AND y IN (0, 1) AND z IN (0, 1) AND x <> y AND y <> z AND x <> z", "empty", theory="diff-ne", width="6", atoms="9")
  probe("x % 2 = 0 AND x % 2 = 1", "empty", theory="euf")
  probe("s = '12' AND s = '13'", "empty", theory="string")
  probe("lower(s) = 'ABC'", "empty", theory="euf+range", width="1", atoms="1")
  probe("x + y > 10 AND x < 2 AND y < 2", "empty", theory="lin-real", width="3", atoms="3")
  probe("2 * x = 3", "empty", theory="lin-int", width="1", atoms="1")
  probe("x + y = 1 AND x - y = 0", "empty", theory="lin-int")
  probe("s LIKE '%123%' AND NOT s LIKE '%12%'", "empty", theory="like")
  probe("s LIKE '1%' AND s LIKE '2%'", "empty", theory="like")
  probe("s = '12' AND s LIKE '%3%'", "empty", theory="string+like")

  section("Theory combination: the contradiction needs facts from two theories.")
  probe("x = 3 AND x % 2 = 0", "empty", theory="combination")
  probe("x = y AND x % 2 = 0 AND y % 2 = 1", "empty", theory="combination", width="3", atoms="3")
  probe("s = '12' AND lower(s) = 'ab'", "empty", theory="combination")

  section("Truth values: n is NULL on every tenth row; the other columns are NOT NULL.")
  probe("n > 5 AND n < 3", "empty", nulls="yes")
  probe("n > 5 OR n <= 5", goal="valid", nulls="yes")
  probe("NOT (n = 1) OR n = 1", goal="valid", theory="bounds-ne", nulls="yes")
  probe("n IS NULL OR n IS NOT NULL", goal="valid", nulls="yes")
  probe("n <> n", "empty", theory="diff", nulls="yes", width="1", atoms="1")
  probe("n = 1 AND n IS NULL", "empty", nulls="yes")
  probe("x NOT IN (1, NULL)", "empty", nulls="literal", width="1", atoms="2")

  section("Structure: how far the contradiction sits from the top-level AND.")
  probe("(x > 5 AND x < 3) OR id = 7", "signal", form="or-arm", atoms="3")
  probe("(x = 1 AND x = 2) OR id = 7", "signal", form="or-arm", atoms="3")
  probe("(p AND NOT p) OR id = 7", "signal", theory="prop", form="or-arm", atoms="3")
  probe("x >= 10 AND (x < 3 OR x < 7)", "empty", form="distribute", atoms="3")
  probe("(x = 1 OR x = 2) AND (x = 3 OR x = 4)", "empty", form="distribute", atoms="4")
  probe("(x = 1 OR y = 1) AND (x = 1 OR y <> 1) AND x <> 1", "empty", theory="bounds-ne", form="split", width="3", atoms="5")

  section("Width: how many atoms the contradiction needs together.")
  probe("x > y AND y > 5 AND x < 3", "empty", theory="diff", width="3", atoms="3")
  probe("x > y AND y > z AND z > 5 AND x < 3", "empty", theory="diff", width="4", atoms="4")
  probe("x > y AND y > z AND z > w AND w > 5 AND x < 3", "empty", theory="diff", width="5", atoms="5")
  probe("x < y AND y < z AND z < x", "empty", theory="diff", width="3", atoms="3")
  probe("x < y AND y < z AND z < w AND w < x", "empty", theory="diff", width="4", atoms="4")

  section("Premises: x is NOT NULL with CHECK (x >= 0), and s has CHECK (length(s) <= 5), where the engine accepts one.")
  probe("x IS NULL", "empty", premise="not-null", width="1", atoms="1")
  probe("x < 0", "empty", premise="check", width="1", atoms="1")
  probe("x < 0 OR id = 7", "signal", premise="check", form="or-arm", width="1")
  # Column statistics cannot decide this one: they bound s, not length(s).
  probe("length(s) > 5", "empty", theory="euf", premise="check", width="1", atoms="1")
  probe("x >= 0 AND id = 7", "signal", goal="implied", premise="check", width="1")

  section("Ordinary filters: satisfiable ranges and exclusions over four columns, the predicates a planner sees every day.")
  for n in (2, 8, 32, 128):
    probe(ordinary(n), goal="sat", form="top", width="0", atoms=str(n))

  section("Scale: the same shapes with more atoms.")
  for n in (8, 32, 128):
    probe("x < 1 AND " + chain(n - 1, 1, ">"), "empty", atoms=str(n))
  for n in (8, 32, 128):
    probe(chain(n, 1, ">"), goal="implied", atoms=str(n))
  for n in (8, 32, 128):
    probe(" OR ".join("id = %d" % (1 + 5 * k) for k in range(n)), goal="smaller", form="or-arm", width="1", atoms=str(n))

  open(os.path.join(HERE, "probes.sql"), "w").write(HEADER + "\n".join(out) + "\n")
  print(len([l for l in out if not l.startswith("--")]), "probes")


# Scale families: each shape at growing sizes. A family's work, time, or
# memory should grow at most with the predicate's length; faster growth is a
# blowup. Each size runs REPEAT times so timings carry their spread.
REPEAT = 5
LINEAR = (16, 64, 256, 1024)
FAMILIES = {
  "bounds-unsat": ("empty", LINEAR, lambda n: "x < 1 AND " + tree("AND", ("x > %d" % k for k in range(1, n)))),
  "bounds-implied": ("", LINEAR, lambda n: tree("AND", ("x > %d" % k for k in range(1, n + 1)))),
  "ne-unsat": ("empty", LINEAR, lambda n: "x > 0 AND " + tree("AND", ("x <> %d" % k for k in range(1, n - 1))) +
      " AND x < %d" % (n - 1)),
  "in-unsat": ("empty", LINEAR, lambda n: "x IN (%s) AND x IN (%s)" % (
      ", ".join(str(k) for k in range(n)), ", ".join(str(n + k) for k in range(n)))),
  "or-pk": ("", LINEAR, lambda n: tree("OR", ("id = %d" % (1 + 5 * k) for k in range(n)))),
  "dead-arms": ("signal", LINEAR, lambda n: tree("OR", ["(x > %d AND x < %d)" % (k + 5, 3 - k) for k in range(n)] +
      ["id = 7"])),
  "valid": ("", LINEAR, lambda n: tree("AND", ("(x > %d OR x <= %d)" % (k, k) for k in range(n)))),
  # Distributing k two-way ORs gives 2^k conjunctions.
  "distribute": ("empty", (2, 4, 8, 16, 24), lambda k: tree("AND", (
      "(x = %d OR x = %d)" % (2 * j, 2 * j + 1) for j in range(k)))),
  # The contradiction sits in the last OR, so a search without learning
  # tries every combination of the k earlier ORs before finding it.
  "late-conflict": ("empty", (2, 4, 8, 16, 24), lambda k: "x > 5 AND " + tree("AND", (
      "(id %% %d = 0 OR id %% %d = 1)" % (j + 2, j + 2) for j in range(k))) + " AND (x = 1 OR x = 2 OR x = 3)"),
}

# Large shapes: chains grown until an engine gives out, REPEAT_LARGE times
# each. or-and is the OR of two-column conjunctions where SQLite stops using
# its index between 8,192 and 16,384 arms. Each carries its count, since the
# evaluator takes minutes at these sizes: every size covers all 1,000 values
# of x, x = y on the 20 rows where id is a multiple of 500, and id = 1 + 5k
# matches while that is at most 10,000.
REPEAT_LARGE = 3
LARGE_SIZES = (1024, 4096, 16384, 65536)
LARGE = {
  "ne-chain": (lambda n: 0, LARGE_SIZES, lambda n: tree("AND", ("x <> %d" % k for k in range(n)))),
  "gt-chain": (lambda n: 0, LARGE_SIZES, lambda n: tree("AND", ("x > %d" % k for k in range(n)))),
  "or-eq": (lambda n: 10000, LARGE_SIZES, lambda n: tree("OR", ("x = %d" % k for k in range(n)))),
  "or-pk": (lambda n: min(n, 2000), LARGE_SIZES, lambda n: tree("OR", ("id = %d" % (1 + 5 * k) for k in range(n)))),
  "or-and": (lambda n: 20, LARGE_SIZES, lambda n: tree("OR", ("(x = %d AND y = %d)" % (k, k) for k in range(n)))),
}


def write_scale(directory):
  """One file per family, and links to every engine's setup so delphi
  loads the same table as probes.sql."""
  os.makedirs(directory, exist_ok=True)
  families = [(name, f, REPEAT) for name, f in FAMILIES.items()]
  families += [("large-" + name, f, REPEAT_LARGE) for name, f in LARGE.items()]
  for family, (check, sizes, build), repeat in families:
    lines = []
    for n in sizes:
      predicate = build(n)
      asserts = "result %d" % check(n) if callable(check) else assertion(predicate, check)
      line = "SELECT count(*) FROM t WHERE %s; -- assert %s # family=%s size=%d" % (predicate, asserts, family, n)
      lines += [line] * repeat
    path = os.path.join(directory, family + ".sql")
    open(path, "w").write(HEADER + "\n".join(lines) + "\n")
    for engine in ENGINES:
      for name, target in (("%s.sql.%s" % (family, engine), "probes.sql." + engine),
                           ("indexes.sql." + engine, "indexes.sql." + engine)):
        link = os.path.join(directory, name)
        if os.path.exists(os.path.join(HERE, target)) and not os.path.lexists(link):
          os.symlink(os.path.join(HERE, target), link)
    link = os.path.join(directory, "indexes.sql")
    if not os.path.lexists(link):
      os.symlink(os.path.join(HERE, "indexes.sql"), link)
  print(len(families), "families in", directory)


if __name__ == "__main__":
  sys.setrecursionlimit(100000)
  if sys.argv[1:2] == ["probes"]:
    write_probes()
  elif sys.argv[1:2] == ["scale"] and len(sys.argv) == 3:
    write_scale(sys.argv[2])
  else:
    sys.exit(__doc__)
