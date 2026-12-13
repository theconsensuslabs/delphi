"""Writes the predicate simplification probes for delphi.

  generate.py probes            rewrites probes.sql beside this file
  generate.py composed          rewrites composed.sql beside this file
  generate.py case-split        rewrites case-split.sql beside this file
  generate.py scale DIRECTORY [deep]
                                writes one file per scale family into
                                DIRECTORY, as balanced trees or, with deep,
                                as left-deep chains

Each expected result comes from a three-valued evaluator over the data
definition below, not from any engine. Run it with the delphi driver's
Python, which has sqlglot: ~/.cache/delphi/venv/bin/python generate.py.
"""
import os
import sys
import sqlglot
from sqlglot import exp

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "python"))
import evaluate  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
ENGINES = ["calcite", "clickhouse", "cockroach", "datafusion", "elasticsearch", "hyper", "mariadb", "mongodb",
           "mysql", "sqlite"]

HEADER = """-- Predicate simplification probes for delphi, laid out on the seven axes
-- in the README. Each probe varies one axis from the base probe,
-- `x > 5 AND x < 3`, and its note gives every coordinate:
--
--   verdict  unsat, valid, implied (an atom the rest implies; Guo, Sun, and
--            Weiss 1996; Dillig, Dillig, and Aiken 2010), smaller (Quine
--            1955 for consensus terms), or sat (nothing to simplify)
--   theory   the mechanism that decides the probe: ground (no columns, decided by evaluating it),
--            duplicate (the same atom twice), complement (an atom and the
--            same atom negated), reflexive (a term compared with itself), prop
--            (propositional reasoning over several atoms; Nieuwenhuis,
--            Oliveras, and Tinelli 2006), substitution (t = c put in place
--            of t elsewhere, then folded), column-equality (x = y shares
--            facts between the columns; Nelson and Oppen 1980), interval
--            (a low and high bound per column; Rosenkrantz and Hunt 1980),
--            set (IN lists intersected), set-distinct (IN lists with <>
--            between columns, which needs a case split), integer (open
--            bounds rounded to integers; Guo, Sun, and Weiss 1996), chain
--            (a constant bound pushed along x > y), cycle (a closure over
--            comparisons between columns; Bellman 1958), linear (sums over
--            columns; Dantzig and Eaves 1973), linear-int (sums over the
--            integers; Pugh 1992), like-prefix (LIKE 'a%' as a range),
--            like-contain (substrings between patterns), or function (what
--            a function can return)
--   nulls    no (NOT NULL columns), yes (a nullable column), literal, or
--            tolerant (an operator that is TRUE or FALSE on NULL, such as
--            IS DISTINCT FROM, IS NOT TRUE, or IS NULL of an expression);
--            Guagliardo and Libkin 2017
--   form     top, or-arm, distribute, split, or conditional (inside a CASE
--            or COALESCE term)
--   width    the size of the smallest contradictory or implying subset
--   premise  none, not-null, or check (King 1981; Chakravarthy, Grant, and
--            Minker 1990)
--   atoms    the number of atoms
--
-- The README's References section has the full entries.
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

PROBES_INTRO = HEADER[:HEADER.index("-- Every engine loads")]
COMPOSED_INTRO = """-- Composed predicate simplification probes for delphi. Each takes one
-- opportunity from probes.sql (the seed) and changes several of
-- the README's axes at once, so it passes only when the engine's rules compose.
-- Every pair of values of the five axes below appears in at least one probe,
-- a pairwise covering array built greedily as AETG does (Cohen, Dalal,
-- Fredman, and Patton 1997).
-- The note gives each probe's coordinates:
--
--   seed     the opportunity, named by probes.sql's theory values:
--            interval, integer, set, substitution, cycle, term-substitution
--            (substitution into x % 2), linear-int, like-prefix, or
--            complement (each unsatisfiable), implied, or valid
--   verdict  what Z3 concludes about the whole predicate: unsat, valid,
--            redundant (some leaf can become TRUE or FALSE), or sat
--   form     top; conjunct (beside y >= 0); or-arm (beside OR id = 7);
--            demorgan (written as NOT of its negation); or distribute (each
--            atom ORed with id = 7, so the arm shows only after factoring)
--   nulls    no, or yes (x becomes the nullable n)
--   premise  none, or check (the second atom ORed with length(s) > 5, which
--            CHECK (length(s) <= 5) rules out)
--   depth    how many rewrites the first atom needs before the seed shows:
--            alias (x moved to w with x = w), fold (w becomes w + 0), and
--            flip (x > 5 becomes NOT (x <= 5)), in that order
--
"""


def count(predicate):
  node = sqlglot.parse_one("SELECT count(*) FROM t WHERE " + predicate).args["where"].this
  return evaluate.count(node, evaluate.ROWS["probes.sql"])


BASE = dict(verdict="unsat", theory="interval", nulls="no", form="top", width="2", premise="none", atoms="2")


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


SHAPE = "balanced"


def tree(op, items):
  """items joined by op as a balanced tree, so n atoms nest about log2(n)
  deep, or with SHAPE "deep" as a left-deep chain n deep. SQLite rejects an
  expression nested more than 1,000 deep."""
  items = list(items)
  if SHAPE == "deep":
    return (" %s " % op).join(items)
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

  section("Theory, syntax: decided without knowing what the columns hold.")
  probe("'12' = '13'", "empty", theory="ground", width="1", atoms="1")
  probe("p AND NOT p", "empty", theory="complement")
  section("Theory, substitution: t = c put in place of t in the other atoms, then folded.")
  probe("x = 1 AND x <> 1", "empty", theory="substitution")
  probe("x % 2 = 0 AND x % 2 = 1", "empty", theory="substitution")
  probe("s = '12' AND s = '13'", "empty", theory="substitution")
  probe("s = '12' AND s LIKE '%3%'", "empty", theory="substitution")
  probe("x = 3 AND x % 2 = 0", "empty", theory="substitution")
  probe("s = '12' AND lower(s) = 'ab'", "empty", theory="substitution")
  section("Theory, column equality: x = y lets facts about one column apply to the other.")
  probe("x = y AND x % 2 = 0 AND y % 2 = 1", "empty", theory="column-equality", width="3", atoms="3")
  section("Theory, one column against constants: IN lists and integers, beside the base probe's interval.")
  probe("x IN (1, 2) AND x IN (3, 4)", "empty", theory="set", atoms="4")
  probe("x > 1 AND x < 2", "empty", theory="integer")
  probe("x IN (0, 1) AND y IN (0, 1) AND z IN (0, 1) AND x <> y AND y <> z AND x <> z", "empty", theory="set-distinct", width="6", atoms="9")
  section("Theory, differences between columns, with no constant to anchor them.")
  probe("x < y AND y < x", "empty", theory="cycle")
  probe("x <= y - 3 AND y <= x", "empty", theory="cycle")
  section("Theory, linear arithmetic: sums over several columns.")
  probe("x + y > 10 AND x < 2 AND y < 2", "empty", theory="linear", width="3", atoms="3")
  probe("2 * x = 3", "empty", theory="linear-int", width="1", atoms="1")
  probe("x + y = 1 AND x - y = 0", "empty", theory="linear-int")
  section("Theory, strings: LIKE prefixes and substrings.")
  probe("s LIKE '1%' AND s LIKE '2%'", "empty", theory="like-prefix")
  probe("s LIKE '%123%' AND NOT s LIKE '%12%'", "empty", theory="like-contain")
  section("Theory, functions: what a function can return.")
  probe("lower(s) = 'ABC'", "empty", theory="function", width="1", atoms="1")

  section("Width: how many atoms the contradiction needs together.")
  probe("x > y AND y > 5 AND x < 3", "empty", theory="chain", width="3", atoms="3")
  probe("x > y AND y > z AND z > 5 AND x < 3", "empty", theory="chain", width="4", atoms="4")
  probe("x > y AND y > z AND z > w AND w > 5 AND x < 3", "empty", theory="chain", width="5", atoms="5")
  probe("x < y AND y < z AND z < x", "empty", theory="cycle", width="3", atoms="3")
  probe("x < y AND y < z AND z < w AND w < x", "empty", theory="cycle", width="4", atoms="4")

  section("Form: where the contradiction sits in the boolean structure.")
  probe("(x > 5 AND x < 3) OR id = 7", "signal", form="or-arm", atoms="3")
  probe("(x = 1 AND x = 2) OR id = 7", "signal", theory="substitution", form="or-arm", atoms="3")
  probe("(p AND NOT p) OR id = 7", "signal", theory="complement", form="or-arm", atoms="3")
  probe("x >= 10 AND (x < 3 OR x < 7)", "empty", form="distribute", atoms="3")
  probe("(x = 1 OR x = 2) AND (x = 3 OR x = 4)", "empty", theory="set", form="distribute", atoms="4")
  probe("(x = 1 OR y = 1) AND (x = 1 OR y <> 1) AND x <> 1", "empty", theory="substitution", form="split", width="3", atoms="5")
  probe("CASE WHEN x > 5 THEN x ELSE 5 END < 3", "empty", form="conditional")
  probe("COALESCE(n, 5) < 3 AND n > 5", "empty", nulls="tolerant", form="conditional")

  section("Nulls: n is NULL on every tenth row, and the other columns are NOT NULL.")
  probe("n > 5 AND n < 3", "empty", nulls="yes")
  probe("n > 5 OR n <= 5", verdict="valid", nulls="yes")
  probe("NOT (n = 1) OR n = 1", verdict="valid", theory="complement", nulls="yes")
  probe("n IS NULL OR n IS NOT NULL", theory="complement", verdict="valid", nulls="yes")
  probe("n <> n", "empty", theory="reflexive", nulls="yes", width="1", atoms="1")
  probe("n = 1 AND n IS NULL", "empty", theory="substitution", nulls="yes")
  probe("x NOT IN (1, NULL)", "empty", theory="set", nulls="literal", width="1", atoms="2")
  probe("(n > 5) IS TRUE AND (n < 3) IS TRUE", "empty", nulls="tolerant")
  probe("n > 5 OR (n > 5) IS NOT TRUE", theory="complement", verdict="valid", nulls="tolerant")
  probe("n IS NOT DISTINCT FROM 5 AND n IS DISTINCT FROM 5", "empty", theory="complement", nulls="tolerant")
  probe("(n + x) IS NULL AND n IS NOT NULL", "empty", theory="function", nulls="tolerant")

  section("Premise: x is NOT NULL with CHECK (x >= 0), and s has CHECK (length(s) <= 5), where the engine accepts one.")
  probe("x IS NULL", "empty", theory="complement", premise="not-null", width="1", atoms="1")
  probe("x < 0", "empty", premise="check", width="1", atoms="1")
  probe("x < 0 OR id = 7", "signal", premise="check", form="or-arm", width="1")
  # Column statistics cannot decide this one: they bound s, not length(s).
  probe("length(s) > 5", "empty", theory="interval", premise="check", width="1", atoms="1")
  probe("x >= 0 AND id = 7", "signal", verdict="implied", premise="check", width="1")

  section("Verdict: what the rewrite should produce, beside the base probe's unsatisfiable.")
  probe("x > 5 OR x <= 5", verdict="valid")
  probe("x > 5 AND x > 3", verdict="implied")
  probe("s LIKE '%123%' AND s LIKE '%12%'", verdict="implied", theory="like-contain")
  probe("s LIKE '%12%' AND s LIKE '%12%'", verdict="implied", theory="duplicate")
  probe("s LIKE '%99%' OR s LIKE '%99%'", verdict="implied", theory="duplicate", form="or-arm")
  probe("x = 1 OR s LIKE '%77%' OR (x = 1 AND s LIKE '%99%')", verdict="smaller", theory="prop", form="or-arm", width="1", atoms="4")
  probe("x = 1 OR (x = 1 AND s LIKE '%99%')", verdict="smaller", theory="prop", form="or-arm", width="1", atoms="3")
  probe("(x = 1 AND s LIKE '%00%') OR (x = 1 AND s LIKE '%10%')", verdict="smaller", theory="prop", form="or-arm", width="1", atoms="4")
  probe("(x = 1 AND s LIKE '%00%') OR (x = 2 AND s LIKE '%20%')", verdict="smaller", theory="prop", form="or-arm", width="1", atoms="4")
  probe("(p AND q) OR (NOT p AND r) OR (q AND r)", verdict="smaller", theory="prop", form="or-arm", width="3", atoms="6")
  probe("x = 0 OR x = 6 OR x = 12 OR x = 18", theory="set", verdict="smaller", form="or-arm", width="1", atoms="4")

  section("Controls: satisfiable ranges and exclusions over four columns, the predicates a planner sees every day.")
  for n in (2, 8, 32, 128):
    probe(ordinary(n), verdict="sat", form="top", width="0", atoms=str(n))

  section("Atoms: the same shapes with more atoms.")
  for n in (8, 32, 128):
    probe("x < 1 AND " + chain(n - 1, 1, ">"), "empty", atoms=str(n))
  for n in (8, 32, 128):
    probe(chain(n, 1, ">"), verdict="implied", atoms=str(n))
  for n in (8, 32, 128):
    probe(" OR ".join("id = %d" % (1 + 5 * k) for k in range(n)), verdict="smaller", theory="set", form="or-arm", width="1", atoms=str(n))

  open(os.path.join(HERE, "probes.sql"), "w").write(HEADER + "\n".join(out) + "\n")
  print(len([l for l in out if not l.startswith("--")]), "probes")


# Composed probes: each seed is one opportunity from probes.sql, placed in a
# context and reached through rewrites, so a probe passes only when the
# engine's rules work together. Every pair of axis values appears in at least
# one probe (a pairwise covering array, chosen greedily), and z3 labels each
# probe's verdict, since a context can change it.
SEEDS = {
  "interval": ("AND", ["x > 5", "x < 3"]),
  "integer": ("AND", ["x > 1", "x < 2"]),
  "set": ("AND", ["x IN (1, 2)", "x IN (3, 4)"]),
  "substitution": ("AND", ["x = 1", "x <> 1"]),
  "cycle": ("AND", ["x < y", "y < x"]),
  "term-substitution": ("AND", ["x % 2 = 0", "x % 2 = 1"]),
  "linear-int": ("AND", ["x + y = 1", "x - y = 0"]),
  "like-prefix": ("AND", ["s LIKE '1%'", "s LIKE '2%'"]),
  "complement": ("AND", ["p", "NOT p"]),
  "implied": ("AND", ["x > 5", "x > 3"]),
  "valid": ("OR", ["x > 5", "x <= 5"]),
}
FORMS = ["top", "conjunct", "or-arm", "demorgan", "distribute"]
STEPS = ["alias", "fold", "flip"]
NEGATE = {exp.GT: exp.LTE, exp.GTE: exp.LT, exp.LT: exp.GTE, exp.LTE: exp.GT, exp.EQ: exp.NEQ, exp.NEQ: exp.EQ}


def with_column(atom, old, new):
  """atom with every column old replaced by the SQL new."""
  def swap(n):
    if not (isinstance(n, exp.Column) and n.name == old):
      return n
    term = sqlglot.parse_one(new)
    return exp.Paren(this=term) if isinstance(term, exp.Binary) else term
  return sqlglot.parse_one(atom).transform(swap).sql()


def flip(atom):
  """atom written as NOT of its complement: x > 5 as NOT (x <= 5)."""
  n = sqlglot.parse_one(atom)
  if type(n) in NEGATE:
    inner = NEGATE[type(n)](this=n.this, expression=n.expression).sql()
  elif isinstance(n, (exp.In, exp.Like)):
    inner = "NOT " + n.sql()
  else:
    inner = "NOT (%s)" % n.sql()
  return "NOT (%s)" % inner


def compose(seed, form, nulls, premise, depth):
  """The probe's predicate and the rewrites used, or None when the
  combination cannot be built. nulls, alias, and fold rewrite the subject
  column x. alias narrows the predicate, which keeps an AND's verdict but
  not an OR's, and the premise only matters to an unsatisfiable seed."""
  op, (a, b) = SEEDS[seed]
  subject = "x" if any(c.name == "x" for c in sqlglot.parse_one(a).find_all(exp.Column)) else None
  if nulls == "yes" and subject is None:
    return None
  if premise == "check" and seed in ("implied", "valid"):
    return None
  if nulls == "yes":
    a, b, subject = with_column(a, "x", "n"), with_column(b, "x", "n"), "n"
  if premise == "check":
    b = "(%s OR length(s) > 5)" % b
  usable = {"alias": subject is not None and op == "AND", "fold": subject is not None, "flip": True}
  steps = [s for s in STEPS if usable[s]][:depth]
  if len(steps) < depth:
    return None
  column, extra = subject, []
  for step in steps:
    if step == "alias":
      a, extra, column = with_column(a, column, "w"), ["%s = w" % subject], "w"
    elif step == "fold":
      a = with_column(a, column, "%s + 0" % column)
    else:
      a = flip(a)
  a = " AND ".join(["(%s)" % a] + extra) if extra else a
  if form == "demorgan":
    other = "OR" if op == "AND" else "AND"
    return "NOT (NOT (%s) %s NOT (%s))" % (a, other, b), steps
  if form == "distribute":
    if op != "AND":
      return None
    return "(%s OR id = 7) AND (%s OR id = 7)" % (a, b), steps
  p = "%s %s %s" % (a, op, b)
  if form == "conjunct":
    return "(%s) AND y >= 0" % p, steps
  if form == "or-arm":
    return "(%s) OR id = 7" % p, steps
  return p, steps


def covering(axes, build):
  """Combinations of axis values, one per probe, so that every pair of
  values that some buildable combination holds appears together at least
  once. Greedy: take the combination that covers the most pairs not yet
  covered, first in axis order on a tie."""
  import itertools
  names = list(axes)
  combos = [dict(zip(names, vs)) for vs in itertools.product(*axes.values())]
  combos = [c for c in combos if build(c) is not None]
  pairs = lambda c: {((i, c[i]), (j, c[j])) for i, j in itertools.combinations(names, 2)}
  left = set().union(*map(pairs, combos))
  chosen = []
  while left:
    best = max(combos, key=lambda c: len(pairs(c) & left))
    chosen.append(best)
    left -= pairs(best)
  return chosen


def verdict(predicate, declared):
  import oracle
  lines, _, _, _ = oracle.oracle("SELECT count(*) FROM t WHERE " + predicate, declared)
  if lines[0] in ("unsatisfiable", "valid"):
    return {"unsatisfiable": "unsat", "valid": "valid"}[lines[0]]
  return "redundant" if len(lines) > 1 else "sat"


def write_composed():
  import translate
  declared = translate.schema(HEADER)
  axes = {"seed": list(SEEDS), "form": FORMS, "nulls": ["no", "yes"], "premise": ["none", "check"],
          "depth": [0, 1, 2, 3]}
  build = lambda c: compose(c["seed"], c["form"], c["nulls"], c["premise"], c["depth"])
  out = []
  for c in sorted(covering(axes, build), key=lambda c: (c["depth"], list(SEEDS).index(c["seed"]), FORMS.index(c["form"]))):
    predicate, steps = build(c)
    v = verdict(predicate, declared)
    under_or = c["form"] in ("or-arm", "distribute")
    check = "empty" if v == "unsat" else "signal" if under_or and verdict_of_seed(c["seed"]) == "unsat" else ""
    note = "seed=%s verdict=%s form=%s nulls=%s premise=%s depth=%d steps=%s" % (
      c["seed"], v, c["form"], c["nulls"], c["premise"], c["depth"], "+".join(steps) or "none")
    out.append("SELECT count(*) FROM t WHERE %s; -- assert %s # %s" % (predicate, assertion(predicate, check), note))
  header = HEADER.replace(PROBES_INTRO, COMPOSED_INTRO)
  open(os.path.join(HERE, "composed.sql"), "w").write(header + "\n".join(out) + "\n")
  for engine in ENGINES:
    for kind in ("composed.sql.", ):
      link = os.path.join(HERE, kind + engine)
      if os.path.exists(os.path.join(HERE, "probes.sql." + engine)) and not os.path.lexists(link):
        os.symlink("probes.sql." + engine, link)
  print(len(out), "composed probes")


CASE_SPLIT_INTRO = """-- Case-split probes for delphi. In each predicate every OR keeps two or more
-- arms under the facts the rest of the predicate fixes, so no arm can be
-- dropped or promoted, and deciding it takes a case split (Nieuwenhuis,
-- Oliveras, and Tinelli 2006). The one-column probes are decidable by
-- intersecting and uniting each column's ranges, which needs no search; the
-- others relate two or more columns.
-- The note gives each probe's coordinates:
--
--   verdict  what Z3 concludes about the whole predicate: unsat, valid,
--            redundant (some leaf can become TRUE or FALSE), or sat
--   columns  one, or several (the ORs relate two or more columns)
--   theory   prop (opaque booleans), set (IN and NOT IN), interval (bounds
--            against constants), or difference (comparisons between columns)
--
"""

CASE_SPLIT = [
  ("x IN (1, 2) AND x > 0", "one", "set"),
  ("(x < 18 OR x > 65) AND x <> 30", "one", "interval"),
  ("x IN (1, 2) AND x NOT IN (3, 4)", "one", "set"),
  ("(x = 1 OR x = 2) AND (x = 2 OR x = 3) AND x <> 2", "one", "set"),
  ("(p OR q) AND (p OR NOT q) AND (NOT p OR q) AND (NOT p OR NOT q)", "several", "prop"),
  ("(p AND q) OR (p AND NOT q) OR (NOT p AND q) OR (NOT p AND NOT q)", "several", "prop"),
  ("(x > 5 OR y > 5) AND (x > 5 OR y <= 5) AND (x <= 5 OR y > 5) AND (x <= 5 OR y <= 5)", "several", "interval"),
  ("(x > 5 AND y > 5) OR (x > 5 AND y <= 5) OR (x <= 5 AND y > 5) OR (x <= 5 AND y <= 5)", "several", "interval"),
  ("x IN (1, 2) AND y IN (1, 2) AND z IN (1, 2) AND x < y AND y < z", "several", "difference"),
  ("((x = 1 AND y = 1) OR (x = 2 AND y = 2)) AND x <> y", "several", "difference"),
  ("x IN (1, 2) AND (x = 1 OR x = 2 OR y = 3)", "several", "set"),
  ("(x < y OR x > y) AND x IN (1, 2) AND y IN (1, 2) AND (x = y OR x > 1)", "several", "difference"),
]


def write_case_split():
  import translate
  declared = translate.schema(HEADER)
  out = []
  for predicate, columns, theory in CASE_SPLIT:
    v = verdict(predicate, declared)
    note = "verdict=%s columns=%s theory=%s" % (v, columns, theory)
    out.append("SELECT count(*) FROM t WHERE %s; -- assert %s # %s" % (
      predicate, assertion(predicate, "empty" if v == "unsat" else ""), note))
  header = HEADER.replace(PROBES_INTRO, CASE_SPLIT_INTRO)
  open(os.path.join(HERE, "case-split.sql"), "w").write(header + "\n".join(out) + "\n")
  for engine in ENGINES:
    link = os.path.join(HERE, "case-split.sql." + engine)
    if os.path.exists(os.path.join(HERE, "probes.sql." + engine)) and not os.path.lexists(link):
      os.symlink("probes.sql." + engine, link)
  print(len(out), "case-split probes")


def verdict_of_seed(seed):
  return {"implied": "implied", "valid": "valid"}.get(seed, "unsat")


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
  elif sys.argv[1:2] == ["composed"]:
    write_composed()
  elif sys.argv[1:2] == ["case-split"]:
    write_case_split()
  elif sys.argv[1:2] == ["scale"] and len(sys.argv) in (3, 4) and sys.argv[3:] in ([], ["deep"]):
    SHAPE = "deep" if sys.argv[3:] else SHAPE
    write_scale(sys.argv[2])
  else:
    sys.exit(__doc__)
