"""The questions `online` in reference.py answers, decided by Z3 over
integers, booleans, and strings in SQL's three-valued logic. It cross-checks
the reference procedures and is too slow to run inside a planner."""

from sqlglot import exp

from reference import bare_boolean, where


def oracle(query, declared):
  """The same questions answered by Z3 over integers, booleans, and strings,
  in SQL's three-valued logic."""
  import z3
  nullable, not_null, checks = declared
  node = where(query)
  types = {}
  for c in [c for n in [node] + list(checks) for c in n.find_all(exp.Column)]:
    p = c.parent
    while isinstance(p, exp.Paren):
      p = p.parent
    if bare_boolean(c):
      types[c.name] = z3.Bool
    elif isinstance(p, (exp.Like, exp.Lower, exp.Length)) or any(isinstance(s, exp.Literal) and s.is_string for s in p.iter_expressions()):
      types[c.name] = z3.String
  functions = {}
  facts = []

  def regex(pattern):
    any_char = z3.AllChar(z3.ReSort(z3.StringSort()))
    parts = [z3.Star(any_char) if ch == "%" else any_char if ch == "_" else z3.Re(z3.StringVal(ch)) for ch in pattern]
    return z3.Concat(*parts) if len(parts) > 1 else parts[0] if parts else z3.Re(z3.StringVal(""))

  def present(name):
    return z3.Bool(name + " IS NOT NULL") if name in nullable else z3.BoolVal(True)

  def tv(n):
    """(is TRUE, is FALSE) for a condition; neither holds when it is unknown."""
    if isinstance(n, exp.Paren):
      return tv(n.this)
    if isinstance(n, exp.Not):
      return tv(n.this)[::-1]
    if isinstance(n, (exp.And, exp.Or)):
      (at, af), (bt, bf) = tv(n.this), tv(n.expression)
      return (z3.And(at, bt), z3.Or(af, bf)) if isinstance(n, exp.And) else (z3.Or(at, bt), z3.And(af, bf))
    if isinstance(n, exp.Boolean):
      return z3.BoolVal(n.this), z3.BoolVal(not n.this)
    if isinstance(n, exp.Is) and isinstance(n.expression, exp.Null):
      known = present(n.this.name)
      return z3.Not(known), known
    if isinstance(n, exp.In) and any(isinstance(v, exp.Null) for v in n.expressions):
      # x IN (1, NULL) is TRUE where x = 1 and otherwise unknown, never FALSE.
      return tv(exp.In(this=n.this, expressions=[v for v in n.expressions if not isinstance(v, exp.Null)]))[0], z3.BoolVal(False)
    if any(isinstance(n.args.get(a), exp.Null) for a in ("this", "expression")):
      return z3.BoolVal(False), z3.BoolVal(False)
    known = z3.And(z3.BoolVal(True), *[present(c.name) for c in n.find_all(exp.Column)])
    value = tr(n)
    return z3.And(known, value), z3.And(known, z3.Not(value))

  def tr(n):
    if isinstance(n, exp.Paren):
      return tr(n.this)
    if isinstance(n, exp.Column):
      return types.get(n.name, z3.Int)(n.name)
    if isinstance(n, exp.Literal):
      return z3.StringVal(n.this) if n.is_string else z3.IntVal(int(n.this))
    if isinstance(n, exp.Neg):
      return -tr(n.this)
    if isinstance(n, exp.In):
      return z3.Or(*[tr(n.this) == tr(v) for v in n.expressions])
    if isinstance(n, exp.Like):
      return z3.InRe(tr(n.this), regex(n.expression.this))
    binary = {"EQ": lambda a, b: a == b, "NEQ": lambda a, b: a != b, "LT": lambda a, b: a < b,
              "LTE": lambda a, b: a <= b, "GT": lambda a, b: a > b, "GTE": lambda a, b: a >= b,
              "Add": lambda a, b: a + b, "Sub": lambda a, b: a - b, "Mul": lambda a, b: a * b,
              "Mod": lambda a, b: z3.If(a >= 0, a % b, -((-a) % b)), "Div": lambda a, b: a / b}
    if type(n).__name__ in binary:
      return binary[type(n).__name__](tr(n.this), tr(n.expression))
    if isinstance(n, exp.Length):
      return z3.Length(tr(n.this))
    if isinstance(n, exp.Lower):
      # lower() is uninterpreted except for one fact: the result has no
      # uppercase letters.
      if "lower" not in functions:
        functions["lower"] = z3.Function("lower", z3.StringSort(), z3.StringSort())
      out = functions["lower"](tr(n.this))
      # On a string constant it is the constant lowercased.
      for c in {s.this for s in node.find_all(exp.Literal) if s.is_string}:
        facts.append(functions["lower"](z3.StringVal(c)) == z3.StringVal(c.lower()))
      chars = z3.ReSort(z3.StringSort())
      facts.append(z3.InRe(out, z3.Star(z3.Intersect(z3.AllChar(chars), z3.Complement(z3.Range("A", "Z"))))))
      return out
    raise ValueError("Z3 translation has no rule for %s" % n.sql())

  f = tv(node)[0]
  facts += [z3.Not(tv(c)[1]) for c in checks]

  # Z3 gets a time limit instead of a step budget; a check past it counts as
  # not proved.
  def unsat(g):
    s = z3.Solver()
    s.set("timeout", 5000)
    s.add(g, *facts)
    return s.check() == z3.unsat

  if unsat(f):
    return ["unsatisfiable"], [], 0, True
  if unsat(z3.Not(f)):
    return ["valid"], [], 0, False
  lines = ["satisfiable"]
  for i, leaf in enumerate(sql_leaves(node)):
    for name, value in (("TRUE", True), ("FALSE", False)):
      copy = exp.Paren(this=node.copy())
      target = list(sql_leaves(copy))[i]
      target.replace(exp.Boolean(this=value))
      if unsat(f != tv(copy)[0]):
        lines.append("redundant: %s, as %s" % (leaf.sql(), name))
        break
  return lines, [], 0, False


def sql_leaves(node):
  """The predicate's leaves in a fixed order, one per occurrence."""
  if isinstance(node, (exp.And, exp.Or)):
    yield from sql_leaves(node.this)
    yield from sql_leaves(node.expression)
  elif isinstance(node, exp.Not) and not isinstance(node.this, (exp.And, exp.Or, exp.Not, exp.Paren)):
    yield node
  elif isinstance(node, (exp.Not, exp.Paren)):
    yield from sql_leaves(node.this)
  else:
    yield node
