"""Translates a WHERE predicate into the literal tree the reference decides.

The reference itself is the Go package in reference/, run as delphi's
`online` engine; oracle.py asks Z3 the same questions over the same parse.

A predicate is parsed into negation normal form: an "and" or "or" group of
parts, or one of the literals below. Function terms such as `x % 2` become variables
keyed by their text, which is congruence closure for terms with identical
arguments (Nelson and Oppen 1980).
"""

import decimal
import re

import sqlglot
from sqlglot import exp

FLIP = {"<": ">=", "<=": ">", ">": "<=", ">=": "<", "=": "<>", "<>": "="}
OPS = {"LT": "<", "LTE": "<=", "GT": ">", "GTE": ">=", "EQ": "=", "NEQ": "<>"}


# Literals are dicts with a "kind":
#   lin:  sum of k * variable over "terms" ((variable, k), ...) "op" "c", over integers
#   eq:   "term" = "value" for a string value, or <> when not "positive"
#   like: "term" LIKE "pattern", or NOT LIKE when not "positive"
#   in:   "term" IN "values" for integer constants, or NOT IN when not "positive"
#   atom: anything else, named by "term", which only contradicts the negated atom
# and every literal carries the SQL "text" it came from. An "and" or "or" group holds
# "parts"; a group with a "text" is a guarded leaf on a nullable column, which
# counts as one leaf.
# A normalized lin is a bound, the tuple (terms, op, c).


def group(kind, parts, text=None):
  return {"kind": kind, "parts": parts, "text": text}


TRUE, FALSE = group("and", []), group("or", [])


def lin(terms, op, c, text=""):
  return {"kind": "lin", "terms": terms, "op": op, "c": c, "text": text}


def leaf(kind, term, positive, text, **fields):
  return {"kind": kind, "term": term, "positive": positive, "text": text, **fields}


def linear(n):
  """A term as ({variable: coefficient}, constant), or None when it is not integer-linear."""
  if isinstance(n, exp.Paren):
    return linear(n.this)
  if isinstance(n, exp.Literal):
    return ({}, int(n.this)) if not n.is_string and n.this.lstrip("-").isdigit() else None
  if isinstance(n, exp.Neg) and linear(n.this):
    return scale(linear(n.this), -1)
  if isinstance(n, (exp.Add, exp.Sub)) and linear(n.this) and linear(n.expression):
    (a, c), (b, d) = linear(n.this), scale(linear(n.expression), 1 if isinstance(n, exp.Add) else -1)
    return ({v: a.get(v, 0) + b.get(v, 0) for v in a.keys() | b.keys()}, c + d)
  if isinstance(n, exp.Mul) and linear(n.this) and linear(n.expression):
    (a, c), (b, d) = linear(n.this), linear(n.expression)
    if not a or not b:
      return scale((a, c), d) if not b else scale((b, d), c)
  return ({key(n): 1}, 0)


def scale(t, k):
  return ({v: k * c for v, c in t[0].items()}, k * t[1])


def text(node, positive):
  return node.sql() if positive else "NOT " + node.sql()


def parse(node, positive=True, nullable=frozenset()):
  """node as "the condition is TRUE" (or FALSE, when not positive) in
  two-valued logic, the translation Guagliardo and Libkin (2017) give: each
  condition has one formula for TRUE and one for FALSE, and a condition that
  is unknown satisfies neither. Pushing NOT down swaps the two. Every leaf
  carries the SQL text it came from and counts as one leaf."""
  if isinstance(node, exp.Paren):
    return parse(node.this, positive, nullable)
  if isinstance(node, exp.Not):
    return parse(node.this, not positive, nullable)
  if isinstance(node, (exp.And, exp.Or)):
    kind = "and" if isinstance(node, exp.And) == positive else "or"
    return group(kind, [parse(n, positive, nullable) for n in operands(node)])
  if isinstance(node, exp.Boolean):
    return TRUE if node.this == positive else FALSE
  f = condition(node, positive, nullable)
  if f["kind"] in ("and", "or"):
    return group(f["kind"], f["parts"], text(node, positive))
  return dict(f, text=text(node, positive))


def not_null(column):
  return leaf("atom", column + " IS NULL", False, column + " IS NOT NULL")


INT64 = 2 ** 63 - 1
COMPARE = {"EQ": lambda a, b: a == b, "NEQ": lambda a, b: a != b, "LT": lambda a, b: a < b,
           "LTE": lambda a, b: a <= b, "GT": lambda a, b: a > b, "GTE": lambda a, b: a >= b}
# Operators whose result is NULL exactly when an operand is.
STRICT = (exp.Add, exp.Sub, exp.Mul, exp.Div, exp.Mod, exp.Neg, exp.Lower, exp.Upper, exp.Length, exp.Abs)


def is_true(f):
  return f["kind"] == "and" and not f["parts"]


def condition(node, positive, nullable):
  """One leaf: a condition that is not AND, OR, NOT, or a boolean literal."""
  if node.args.get("negate"):
    # sqlglot marks infix NOT LIKE, NOT ILIKE, and IS NOT with a flag
    # instead of a NOT node.
    copy = node.copy()
    copy.set("negate", None)
    return condition(copy, not positive, nullable)
  if isinstance(node, exp.Null):
    return FALSE
  conditional = next(node.find_all(exp.Case, exp.Coalesce), None)
  if conditional is not None:
    return lift(node, conditional, positive, nullable)
  if isinstance(node, exp.Is) and isinstance(node.expression, exp.Null):
    if isinstance(node.this, exp.Column):
      return leaf("atom", node.this.name + " IS NULL", positive, "")
    f = null_of(node.this, nullable)
    return f if positive else negate(f)
  if isinstance(node, exp.Is) and isinstance(node.expression, exp.Boolean):
    # c IS TRUE is TRUE where c is TRUE and FALSE everywhere else.
    f = parse(node.this, node.expression.this, nullable)
    return f if positive else negate(f)
  if isinstance(node, (exp.NullSafeEQ, exp.NullSafeNEQ)):
    a, b = node.this, node.expression
    na, nb = null_of(a, nullable), null_of(b, nullable)
    equal = parse(exp.EQ(this=a.copy(), expression=b.copy()), True, nullable)
    same = group("or", [group("and", [na, nb]), group("and", [negate(na), negate(nb), equal])])
    return same if isinstance(node, exp.NullSafeEQ) == positive else negate(same)
  if isinstance(node, exp.Between):
    both = exp.And(this=exp.GTE(this=node.this.copy(), expression=node.args["low"].copy()),
                   expression=exp.LTE(this=node.this.copy(), expression=node.args["high"].copy()))
    return parse(both, positive, nullable)
  name = type(node).__name__
  if name in COMPARE and any(boolean(n) for n in (node.this, node.expression)):
    # Booleans are ordered FALSE < TRUE: the comparison holds for the pairs
    # of truth values where it holds, and each operand is TRUE or FALSE.
    return group("or", [group("and", [parse(node.this, a, nullable), parse(node.expression, b, nullable)])
                        for a in (False, True) for b in (False, True) if COMPARE[name](a, b) == positive])
  if isinstance(node, exp.In) and not node.args.get("query") and not all(integer(v) for v in node.expressions):
    # x IN (a, b) is x = a OR x = b, each comparison with its own NULLs.
    eqs = [parse(exp.EQ(this=node.this.copy(), expression=v.copy()), positive, nullable) for v in node.expressions]
    return group("or" if positive else "and", eqs)
  if not node.find(exp.Column):
    try:
      v = ground(node)
      return TRUE if v is positive else FALSE
    except (ValueError, TypeError, ArithmeticError):
      pass
  operands_ = list(node.iter_expressions()) if isinstance(node, exp.Predicate) else [node]
  unknown = []
  for n in operands_:
    f = null_of(n, nullable)
    if is_true(f):
      return FALSE
    unknown += [g for g in (f["parts"] if f["kind"] == "or" else [f]) if g not in unknown]
  numbers = [n.this for n in node.find_all(exp.Literal) if not n.is_string]
  if any(not re.fullmatch(r"\d+", v) or int(v) > INT64 for v in numbers):
    # Decimals and integers past 64 bits are opaque: engines round and
    # overflow them differently.
    f = leaf("atom", node.sql(), positive, "")
  else:
    f = literal(node, positive)
  if not unknown:
    return f
  return group("and", [f] + [negate(g) for g in sorted(unknown, key=lambda g: g["text"])])


def integer(n):
  while isinstance(n, exp.Paren):
    n = n.this
  if isinstance(n, exp.Neg):
    n = n.this
  return isinstance(n, exp.Literal) and not n.is_string and n.this.isdigit() and int(n.this) <= INT64


def boolean(n):
  """Whether n is a truth value rather than a number or a string."""
  while isinstance(n, exp.Paren):
    n = n.this
  return isinstance(n, (exp.Boolean, exp.Predicate, exp.Connector, exp.Not))


def null_of(n, nullable):
  """n IS NULL, as a formula. A strict operator is NULL exactly when an
  operand is, a condition is NULL when it is neither TRUE nor FALSE, and any
  other function is NULL as an opaque atom."""
  while isinstance(n, exp.Paren):
    n = n.this
  if isinstance(n, exp.Null):
    return TRUE
  if isinstance(n, (exp.Literal, exp.Boolean)):
    return FALSE
  if isinstance(n, exp.Column):
    return leaf("atom", n.name + " IS NULL", True, n.name + " IS NULL") if n.name in nullable else FALSE
  if isinstance(n, (exp.Case, exp.Coalesce)):
    return condition(exp.Is(this=n.copy(), expression=exp.Null()), True, nullable)
  if isinstance(n, (exp.Predicate, exp.Connector, exp.Not)):
    return group("and", [negate(parse(n, True, nullable)), negate(parse(n, False, nullable))])
  if isinstance(n, STRICT):
    parts = []
    for a in n.iter_expressions():
      f = null_of(a, nullable)
      if is_true(f):
        return TRUE
      parts += [g for g in (f["parts"] if f["kind"] == "or" else [f]) if g not in parts]
    return parts[0] if len(parts) == 1 else group("or", parts)
  return leaf("atom", n.sql() + " IS NULL", True, n.sql() + " IS NULL")


def lift(node, target, positive, nullable):
  """A leaf whose term holds CASE WHEN c THEN a ELSE b END is CASE WHEN c THEN
  leaf(a) ELSE leaf(b) END, which is boolean structure: (c AND leaf(a)) OR
  (NOT c AND leaf(b)), where c counts as taken only when it is TRUE. A missing
  ELSE is NULL, and COALESCE(a, b) is CASE WHEN a IS NOT NULL THEN a ELSE b
  END. This is term if-then-else elimination, as in Z3's elim-term-ite."""
  if isinstance(target, exp.Coalesce):
    rest = list(target.expressions)
    default = rest[0] if len(rest) == 1 else exp.Coalesce(this=rest[0], expressions=rest[1:]) if rest else exp.Null()
    branches = [(exp.Not(this=exp.Is(this=target.this.copy(), expression=exp.Null())), target.this)]
  else:
    subject = target.this
    branches = [(exp.EQ(this=subject.copy(), expression=w.this.copy()) if subject else w.this, w.args["true"])
                for w in target.args.get("ifs") or []]
    default = target.args.get("default") or exp.Null()

  def substitute(value):
    if target is node:
      return value.copy()
    copy = node.copy()
    next(copy.find_all(exp.Case, exp.Coalesce)).replace(value.copy())
    return copy

  arms, earlier = [], []
  for c, v in branches + [(None, default)]:
    taken = [parse(c, True, nullable)] if c is not None else []
    arms.append(group("and", [negate(e) for e in earlier] + taken + [parse(substitute(v), positive, nullable)]))
    earlier += taken
  return group("or", arms)


def ground(n):
  """The value of a term or condition without columns: a Decimal, a string, a
  bool, or None for NULL. Raises ValueError for what it cannot evaluate, and
  orders strings only when both are lowercase ASCII letters, where every
  collation agrees."""
  while isinstance(n, exp.Paren):
    n = n.this
  if isinstance(n, exp.Null):
    return None
  if isinstance(n, exp.Boolean):
    return n.this
  if isinstance(n, exp.Literal):
    return n.this if n.is_string else decimal.Decimal(n.this)
  if isinstance(n, exp.Neg):
    v = ground(n.this)
    return None if v is None else -v
  arithmetic = {exp.Add: lambda a, b: a + b, exp.Sub: lambda a, b: a - b, exp.Mul: lambda a, b: a * b}
  if type(n) in arithmetic:
    a, b = ground(n.this), ground(n.expression)
    if isinstance(a, (str, bool)) or isinstance(b, (str, bool)):
      raise ValueError(n.sql())
    return None if a is None or b is None else arithmetic[type(n)](a, b)
  if isinstance(n, (exp.Lower, exp.Upper, exp.Length)):
    v = ground(n.this)
    if v is not None and not isinstance(v, str):
      raise ValueError(n.sql())
    return None if v is None else v.lower() if isinstance(n, exp.Lower) else v.upper() if isinstance(n, exp.Upper) else len(v)
  if isinstance(n, exp.Like) and isinstance(n.expression, exp.Literal) and n.expression.is_string:
    v = ground(n.this)
    if v is not None and not isinstance(v, str):
      raise ValueError(n.sql())
    return None if v is None else (re.fullmatch(like_regex(n.expression.this), v, re.S) is not None) != bool(n.args.get("negate"))
  if type(n).__name__ in COMPARE:
    a, b = ground(n.this), ground(n.expression)
    if a is None or b is None:
      return None
    if type(a) is not type(b) or isinstance(a, bool):
      raise ValueError(n.sql())
    ordered = type(n).__name__ not in ("EQ", "NEQ")
    if isinstance(a, str) and ordered and not (re.fullmatch("[a-z]*", a) and re.fullmatch("[a-z]*", b)):
      raise ValueError(n.sql())
    return COMPARE[type(n).__name__](a, b)
  raise ValueError(n.sql())


def operands(node):
  """The operands of a chain of one connective, flattened without recursion,
  so a predicate of thousands of atoms parses."""
  out, stack = [], [node]
  while stack:
    n = stack.pop()
    while isinstance(n, exp.Paren):
      n = n.this
    if type(n) is type(node):
      stack += [n.expression, n.this]
    else:
      out.append(n)
  return out


def literal(node, positive):
  """A leaf on columns that are never NULL. A comparison with a NULL literal
  is unknown, so it is never TRUE or FALSE."""
  label = text(node, positive)
  if any(isinstance(node.args.get(a), exp.Null) for a in ("this", "expression")):
    return group("or", [], label)
  constants = [linear(v) for v in node.expressions] if isinstance(node, exp.In) else []
  if constants and all(c and not c[0] for c in constants) and linear(node.this) == ({key(node.this): 1}, 0):
    return leaf("in", key(node.this), positive, label, values=frozenset(c[1] for c in constants))
  if isinstance(node, exp.In):
    eqs = [exp.EQ(this=node.this, expression=v) for v in node.expressions]
    return group("or" if positive else "and", [literal(e, positive) for e in eqs], label)
  if isinstance(node, exp.Column):
    return leaf("atom", node.name, positive, label)
  if isinstance(node, exp.Like) and isinstance(node.expression, exp.Literal) and node.expression.is_string:
    # A run of % matches what one % does, and a pattern of only % matches
    # every string.
    pattern = re.sub("%+", "%", node.expression.this)
    if pattern == "%":
      return TRUE if positive else FALSE
    return leaf("like", key(node.this), positive, label, pattern=pattern)
  kind = type(node).__name__
  strings = [s for s in (node.this, node.expression) if isinstance(s, exp.Literal) and s.is_string]
  if kind in ("EQ", "NEQ") and len(strings) == 1:
    other = node.expression if strings[0] is node.this else node.this
    return leaf("eq", key(other), positive == (kind == "EQ"), label, value=strings[0].this)
  if kind in OPS and linear(node.this) and linear(node.expression):
    (coefficients, c) = linear(exp.Sub(this=node.this, expression=node.expression))
    op = OPS[kind] if positive else FLIP[OPS[kind]]
    if abs(c) <= INT64 and all(abs(k) <= INT64 for k in coefficients.values()):
      return lin(tuple(sorted((v, k) for v, k in coefficients.items() if k)), op, -c, label)
  return leaf("atom", node.sql(), positive, label)


def schema(setup):
  """Nullable columns and premises from the setup's CREATE TABLE statements.
  Declared constraints join the predicate as premises (King 1981;
  Chakravarthy, Grant, and Minker 1990): NOT NULL makes `c IS NULL` false,
  and a row passes CHECK (p) when p is not FALSE."""
  nullable, required, checks = set(), set(), []
  code = "\n".join(line for line in setup.splitlines() if not line.lstrip().startswith("--"))
  for statement in code.split(";"):
    try:
      tree = sqlglot.parse_one(statement)
    except Exception:
      continue
    if not isinstance(tree, exp.Create) or not isinstance(tree.this, exp.Schema):
      continue
    for d in tree.this.find_all(exp.ColumnDef):
      kinds = [type(c.args["kind"]) for c in d.args.get("constraints") or []]
      never_null = exp.NotNullColumnConstraint in kinds or exp.PrimaryKeyColumnConstraint in kinds
      (required if never_null else nullable).add(d.name)
    checks += [c.this for c in tree.this.find_all(exp.CheckColumnConstraint)]
  return frozenset(nullable), required, checks


# Every function term seen, as text -> (function, arguments), where an
# argument is ("const", value) or ("term", text). Theory combination reads it.
TERMS = {}


def key(n):
  """A term's name: a column's name, or a function term's text. An argument
  that is integer-linear and equal to one variable or one constant, such as
  `x + 0` or `1 + 1`, is named as that variable or constant, so `(x + 0) % 2`
  and `x % 2` are one term."""
  if isinstance(n, exp.Column):
    return n.name
  n = n.copy()
  arguments = []
  for a in list(n.iter_expressions()):
    inner = a.this if isinstance(a, exp.Paren) else a
    if isinstance(inner, exp.Literal):
      arguments.append(("const", inner.this if inner.is_string else int(inner.this)))
      continue
    form = linear(inner)
    if form and not form[0]:
      arguments.append(("const", form[1]))
      a.replace(exp.Literal.number(form[1]))
    elif form and form[1] == 0 and list(form[0].values()) == [1]:
      (v,) = form[0]
      arguments.append(("term", v))
      a.replace(exp.column(v) if v not in TERMS else sqlglot.parse_one(v))
    else:
      arguments.append(("term", key(inner)))
  TERMS[n.sql()] = (type(n).__name__, arguments)
  return n.sql()


def negate(f):
  if f["kind"] in ("and", "or"):
    return group("or" if f["kind"] == "and" else "and", [negate(g) for g in f["parts"]])
  if f["kind"] == "lin":
    return dict(f, op=FLIP[f["op"]])
  return dict(f, positive=not f["positive"])


def like_regex(pattern):
  return "".join(".*" if ch == "%" else "." if ch == "_" else re.escape(ch) for ch in pattern)


def bare_boolean(column):
  """Whether a column stands alone as a condition, as `p` does in `p AND q`."""
  p = column.parent
  while isinstance(p, exp.Paren):
    p = p.parent
  return isinstance(p, (exp.And, exp.Or, exp.Not, exp.Where))


def where(query):
  w = sqlglot.parse_one(query).args.get("where")
  if w is None:
    raise ValueError("no WHERE clause")
  return w.this


def tree(query, declared):
  """The predicate and premises, as JSON-ready data for the Go reference in
  reference/ to decide. Each function term that a literal or another
  function term names comes with the function and arguments, which theory
  combination reads."""
  nullable, required, checks = declared
  f = parse(where(query), True, nullable)
  premises = [not_null(c) for c in sorted(required)] + [negate(parse(c, False, nullable)) for c in checks]
  names = set()

  def encode(g):
    out = {"k": g["kind"], "t": g.get("text")}
    if g["kind"] in ("and", "or"):
      out["p"] = [encode(h) for h in g["parts"]]
    elif g["kind"] == "lin":
      out.update(vars=[v for v, _ in g["terms"]], ks=[k for _, k in g["terms"]], op=g["op"], c=g["c"])
      names.update(out["vars"])
    else:
      out.update(term=g["term"], pos=g["positive"])
      names.add(g["term"])
      if g["kind"] in ("eq", "like"):
        out["v"] = g["value"] if g["kind"] == "eq" else g["pattern"]
      if g["kind"] == "in":
        out["vals"] = sorted(g["values"])
    return out

  data = {"formula": encode(f), "premises": [encode(p) for p in premises]}
  terms, pending = {}, sorted(n for n in names if n in TERMS)
  while pending:
    n = pending.pop()
    if n in terms:
      continue
    function, arguments = TERMS[n]
    terms[n] = {"f": function, "args": [{"term": x} if kind == "term" else {"str": x} if isinstance(x, str) else {"int": x}
                                        for kind, x in arguments]}
    pending += [x for kind, x in arguments if kind == "term" and x in TERMS]
  data["terms"] = terms
  return data


if __name__ == "__main__":
  # translate.py tree SCRIPT.sql prints tree() for each query of a delphi
  # script, one JSON object per line.
  import json
  import sys
  sys.setrecursionlimit(100000)
  if sys.argv[1:2] != ["tree"] or len(sys.argv) != 3:
    sys.exit("usage: translate.py tree SCRIPT.sql")
  setup, _, body = open(sys.argv[2]).read().partition("\n---\n")
  declared = schema(setup)
  pending = []
  for line in body.splitlines():
    code = line.split("--")[0].strip()
    if not code:
      continue
    pending.append(code)
    if code.endswith(";"):
      print(json.dumps(tree(" ".join(pending)[:-1], declared)))
      pending = []
