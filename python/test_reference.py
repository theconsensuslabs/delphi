"""Checks every claim the reference engines make against the data.

online and z3 each say a predicate is unsatisfiable, valid, or
satisfiable with some leaves redundant. Each claim is a fact about every
table, so it must hold on the rows each script loads: an unsatisfiable
predicate is TRUE on no row, a valid one on every row, and replacing a
redundant leaf by the value claimed keeps the count of rows where the
predicate is TRUE. evaluate.py counts those rows in SQL's three-valued logic.

The engines run through delphi itself, built from this tree, so online is
checked on the trees translate.py hands it. Run from this directory
with the delphi venv's Python; the suite finishes well within two minutes:

  timeout 120 ~/.cache/delphi/venv/bin/python -m unittest test_reference
"""

import json
import os
import re
import subprocess
import tempfile
import unittest

import sqlglot
from sqlglot import exp

import evaluate

HERE = os.path.dirname(os.path.abspath(__file__))
DELPHI = os.path.dirname(HERE)
SCRIPTS = os.path.join(DELPHI, "probes", "boolean-minimization")
ENGINES = ("online", "z3")
BINARY = None


def setUpModule():
  global BINARY
  BINARY = os.path.join(tempfile.mkdtemp(), "delphi")
  subprocess.run(["go", "build", "-o", BINARY, "."], cwd=DELPHI, check=True)


def run(engine, script):
  """delphi's -json records for each query of script. delphi exits 1
  when a result assertion cannot be checked, which the reference engines
  never run, so the exit status says nothing here."""
  out = subprocess.run([BINARY, "-json", engine, script], capture_output=True, text=True, timeout=100)
  records = [json.loads(line) for line in out.stdout.splitlines()]
  if not records:
    raise AssertionError("%s printed nothing for %s:\n%s" % (engine, script, out.stderr[-2000:]))
  return records


def where(query):
  return sqlglot.parse_one(query).args["where"].this


def wrong_claims(records, rows):
  """Each claim in records that the rows refute, and each error, as text."""
  wrong, leaves = [], {}
  for r in records:
    query, plan = r["query"], r.get("plan") or []
    if r.get("error") or any(line.startswith("error") for line in plan):
      wrong.append("%s: error %s %s" % (query, r.get("error"), plan))
      continue
    node = where(query)
    texts = {id(n): n.sql() for n in node.walk() if not isinstance(n, (exp.Identifier, exp.If))}
    total = evaluate.masks(node, rows, leaves, texts=texts)[0].bit_count()
    if "unsatisfiable" in plan and total != 0:
      wrong.append("%s: unsatisfiable, but TRUE on %d rows" % (query, total))
    if "valid" in plan and total != len(rows):
      wrong.append("%s: valid, but TRUE on %d of %d rows" % (query, total, len(rows)))
    for line in plan:
      m = re.fullmatch(r"redundant: (.*), as (TRUE|FALSE)", line)
      if not m:
        continue
      # A leaf under a NOT is named "NOT leaf", and leaf takes the other value.
      label, value = m.group(1), m.group(2) == "TRUE"
      targets = [(n, value) for n in node.walk() if texts.get(id(n)) == label]
      if label.startswith("NOT "):
        targets += [(n, not value) for n in node.walk() if texts.get(id(n)) == label[4:]]
      counts = [evaluate.masks(node, rows, leaves, {id(n): v}, texts)[0].bit_count() for n, v in targets]
      if total not in counts:
        wrong.append("%s: %s, but the count goes from %d to %s" % (query, line, total, counts or "no leaf with that text"))
  return wrong


def setup(script):
  with open(os.path.join(SCRIPTS, script)) as f:
    return f.read().split("\n---\n")[0]


def script_of(predicates):
  """A script over harvested.sql's table with one query per predicate."""
  path = os.path.join(tempfile.mkdtemp(), "harvested.sql")
  with open(path, "w") as f:
    f.write(setup("harvested.sql") + "\n---\n")
    f.writelines("SELECT count(*) FROM t WHERE %s;\n" % p for p in predicates)
  return path


def shape(plan):
  """The verdict and the number of redundant leaves. A leaf's text and the
  value it takes depend on whether a NOT is part of the leaf, so an infix NOT
  and a NOT node can name the same leaf both ways."""
  return plan[:1] + [sum(line.startswith("redundant: ") for line in plan)]


class DataTest(unittest.TestCase):
  def test_every_claim_holds_on_the_scripts(self):
    for script, rows in (("probes.sql", "probes.sql"), ("harvested.sql", "harvested.sql"),
                         ("composed.sql", "probes.sql")):
      for engine in ENGINES:
        with self.subTest(script=script, engine=engine):
          wrong = wrong_claims(run(engine, os.path.join(SCRIPTS, script)), evaluate.ROWS[rows])
          self.assertEqual(wrong, [])


class CompositionTest(unittest.TestCase):
  def test_online_decides_every_composed_probe_as_z3_does(self):
    """Each composed probe combines opportunities online decides one at a
    time, so online must reach z3's verdict and redundant leaves on all of
    them."""
    script = os.path.join(SCRIPTS, "composed.sql")
    online, z3 = ({r["query"]: r["plan"] for r in run(e, script)} for e in ENGINES)
    differ = [q for q in z3 if shape(online[q]) != shape(z3[q])]
    self.assertEqual(differ, [])


# Each operator sqlglot can negate: (the infix negated form, the positive
# form, a condition that holds with the negated form and contradicts the
# positive one). sqlglot 30.40 marks LIKE, ILIKE, and IS with a negate flag
# instead of a NOT node; the others parse as a NOT node already.
NEGATABLE = [
  ("u NOT LIKE 'f%'", "u LIKE 'f%'", "u LIKE 'b%'"),
  ("u NOT ILIKE 'f%'", "u ILIKE 'f%'", "u = 'bar'"),
  ("k NOT IN (1, 2)", "k IN (1, 2)", "k = 3"),
  ("k NOT BETWEEN 1 AND 5", "k BETWEEN 1 AND 5", "k = 7"),
  ("u NOT SIMILAR TO 'f%'", "u SIMILAR TO 'f%'", "u IS NOT NULL"),
  ("k IS NOT NULL", "k IS NULL", "k = 1"),
  ("c IS NOT TRUE", "c IS TRUE", "c IS NULL"),
  ("k IS DISTINCT FROM 5", "k IS NOT DISTINCT FROM 5", "k IS NULL"),
]


class NegationTest(unittest.TestCase):
  def test_infix_negation_is_the_negated_positive_form(self):
    predicates = []
    for negated, positive, context in NEGATABLE:
      for other in (positive, context):
        predicates += ["%s AND %s" % (negated, other), "NOT (%s) AND %s" % (positive, other)]
    script = script_of(predicates)
    for engine in ENGINES:
      records = run(engine, script)
      with self.subTest(engine=engine):
        self.assertEqual(wrong_claims([r for r in records if "SIMILAR" not in r["query"]], evaluate.ROWS["harvested.sql"]), [])
      for k in range(0, len(records), 2):
        infix, node = records[k], records[k + 1]
        with self.subTest(engine=engine, query=infix["query"]):
          self.assertEqual(shape(infix.get("plan") or []), shape(node.get("plan") or []))
          if k % 4 == 0:
            self.assertEqual((infix.get("plan") or [])[:1], ["unsatisfiable"])


# NULL-tolerant constructs: TRUE or FALSE where an operand is NULL. Each runs
# on the nullable k and the NOT NULL i, alone, negated, and beside the
# column's NULL test and a strict leaf on it.
TOLERANT = [
  "{c} IS DISTINCT FROM NULL", "{c} IS NOT DISTINCT FROM NULL", "{c} IS DISTINCT FROM 5",
  "{c} IS NOT DISTINCT FROM 5", "NULL IS NOT DISTINCT FROM {c}",
  "({c} > 5) IS TRUE", "({c} > 5) IS NOT TRUE", "({c} > 5) IS FALSE", "({c} > 5) IS NOT FALSE",
  "({c} > 5) IS UNKNOWN", "({c} > 5) IS NOT UNKNOWN", "({c} + 1) IS NULL", "({c} + 1) IS NOT NULL",
  "{c} > 5 OR NULL", "{c} > 5 AND NULL", "NULL", "NULL IS NOT TRUE", "NULL IS NULL", "NOT NULL",
]


class NullTolerantTest(unittest.TestCase):
  def test_tolerant_constructs_on_nullable_and_not_null_columns(self):
    predicates = []
    for template in TOLERANT:
      for column in ("k", "i"):
        c = template.format(c=column)
        predicates += [c, "NOT (%s)" % c, "%s AND %s IS NULL" % (c, column), "%s AND %s IS NOT NULL" % (c, column),
                       "%s OR %s > 5" % (c, column)]
    script = script_of(dict.fromkeys(predicates))
    for engine in ENGINES:
      with self.subTest(engine=engine):
        self.assertEqual(wrong_claims(run(engine, script), evaluate.ROWS["harvested.sql"]), [])


# Constructs the reference models beyond strict comparisons: CASE and
# COALESCE terms, leaves without columns, LIKE patterns of only %, and
# BETWEEN. Each runs on the nullable k and the NOT NULL i, alone, negated, and
# beside the column's NULL test and a strict leaf on it.
CONSTRUCTS = [
  "CASE WHEN {c} > 5 THEN {c} ELSE 5 END < 3", "CASE WHEN {c} > 5 THEN {c} END < 3",
  "CASE WHEN {c} > 5 THEN {c} ELSE 5 END >= 5", "CASE {c} WHEN 1 THEN TRUE WHEN 2 THEN FALSE END",
  "CASE WHEN {c} > 0 THEN FALSE END", "CASE WHEN {c} > 0 THEN TRUE ELSE {c} < -10 END",
  "CASE WHEN {c} IS NULL THEN TRUE ELSE {c} > 0 END", "(CASE WHEN {c} > 0 THEN {c} END) IS NULL",
  "COALESCE({c}, 5) < 3", "COALESCE({c}, 5) = 5", "COALESCE({c}, m, 5) > 0", "COALESCE({c}, NULL) IS NULL",
  "COALESCE({c} > 5, TRUE)", "COALESCE({c} > 5, {c} < 0, FALSE)",
  "'12' = '13'", "'abc' < 'abd'", "'Abc' < 'abd'", "1 IS NULL", "NULL IS NULL", "2.0 = 2", "1 <> 1.0",
  "1 = NULL", "NULL <> 2 OR {c} > 5", "'foo' LIKE 'f%'", "'foo' NOT LIKE 'b%'", "'foo' IN ('a', 'b')", "1 + 1 = 3", "{c} > 5 AND 2 > 3",
  "u LIKE '%'", "u NOT LIKE '%%'", "s LIKE '%%'", "u LIKE '%%a%%' AND u NOT LIKE '%a%'", "u LIKE '%a%%'",
  "{c} BETWEEN 5 AND 3", "{c} BETWEEN 3 AND 3", "{c} BETWEEN 1 AND 5", "{c} NOT BETWEEN 1 AND 5", "{c} BETWEEN 1 AND 5 AND {c} > 5",
  "{c} BETWEEN NULL AND 5",
]


class ConstructTest(unittest.TestCase):
  def test_modeled_constructs_on_nullable_and_not_null_columns(self):
    predicates = []
    for template in CONSTRUCTS:
      for column in ("k", "i"):
        c = template.format(c=column)
        predicates += [c, "NOT (%s)" % c, "%s AND %s IS NULL" % (c, column), "%s AND %s IS NOT NULL" % (c, column),
                       "%s OR %s > 5" % (c, column)]
    script = script_of(dict.fromkeys(predicates))
    for engine in ENGINES:
      with self.subTest(engine=engine):
        self.assertEqual(wrong_claims(run(engine, script), evaluate.ROWS["harvested.sql"]), [])


BOOLEANS = ["TRUE = FALSE", "TRUE <> FALSE", "FALSE < TRUE", "TRUE = TRUE", "b = TRUE", "b > TRUE", "b <> FALSE",
            "c = TRUE", "c = FALSE OR c = TRUE", "b = TRUE AND NOT b", "(k > 5) = TRUE AND k < 3"]


class BooleanComparisonTest(unittest.TestCase):
  def test_boolean_comparisons(self):
    script = script_of(BOOLEANS + ["NOT (%s)" % p for p in BOOLEANS])
    for engine in ENGINES:
      with self.subTest(engine=engine):
        self.assertEqual(wrong_claims(run(engine, script), evaluate.ROWS["harvested.sql"]), [])


if __name__ == "__main__":
  unittest.main()
