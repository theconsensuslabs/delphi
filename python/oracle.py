"""The questions the Go reference answers, decided by Z3 over integers,
booleans, and strings in SQL's three-valued logic. It cross-checks the
reference and is too slow to run inside a planner."""

from sqlglot import exp

from translate import where


def oracle(query, declared):
  """The same questions answered by Z3 over integers, booleans, and strings,
  in SQL's three-valued logic: every term is a value and a NULL flag."""
  import z3
  nullable, not_null, checks = declared
  node = where(query)
  sorts = {"bool": z3.Bool, "string": z3.String, "real": z3.Real}
  types = {}
  for c in [c for n in [node] + list(checks) for c in n.find_all(exp.Column)]:
    if role(c) in sorts:
      types[c.name] = sorts[role(c)]
  functions = {}
  facts = []
  fresh = [0]

  def regex(pattern):
    any_char = z3.AllChar(z3.ReSort(z3.StringSort()))
    parts = [z3.Star(any_char) if ch == "%" else any_char if ch == "_" else z3.Re(z3.StringVal(ch)) for ch in pattern]
    return z3.Concat(*parts) if len(parts) > 1 else parts[0] if parts else z3.Re(z3.StringVal(""))

  def null_flag(name):
    return z3.Not(z3.Bool(name + " IS NOT NULL")) if name in nullable else z3.BoolVal(False)

  def pair(a, b):
    """Two operands as (value, is NULL), a NULL literal taking the other's sort."""
    if isinstance(strip(a), exp.Null):
      vb = val(b)
      return val(a, vb[0].sort()), vb
    va = val(a)
    return va, val(b, va[0].sort())

  def tv(n):
    """(is TRUE, is FALSE) for a condition; neither holds when it is unknown."""
    if n.args.get("negate"):
      # sqlglot marks infix NOT LIKE, NOT ILIKE, and IS NOT with a flag.
      copy = n.copy()
      copy.set("negate", None)
      return tv(copy)[::-1]
    if isinstance(n, exp.Paren):
      return tv(n.this)
    if isinstance(n, exp.Not):
      return tv(n.this)[::-1]
    if isinstance(n, (exp.And, exp.Or)):
      (at, af), (bt, bf) = tv(n.this), tv(n.expression)
      return (z3.And(at, bt), z3.Or(af, bf)) if isinstance(n, exp.And) else (z3.Or(at, bt), z3.And(af, bf))
    if isinstance(n, exp.Boolean):
      return z3.BoolVal(n.this), z3.BoolVal(not n.this)
    if isinstance(n, exp.Null):
      return z3.BoolVal(False), z3.BoolVal(False)
    if isinstance(n, exp.Is) and isinstance(n.expression, exp.Null):
      unknown = val(n.this)[1]
      return unknown, z3.Not(unknown)
    if isinstance(n, exp.Is) and isinstance(n.expression, exp.Boolean):
      holds = tv(n.this)[0 if n.expression.this else 1]
      return holds, z3.Not(holds)
    if isinstance(n, (exp.NullSafeEQ, exp.NullSafeNEQ)):
      (a, na), (b, nb) = pair(n.this, n.expression)
      same = z3.Or(z3.And(na, nb), z3.And(z3.Not(na), z3.Not(nb), a == b))
      return (same, z3.Not(same)) if isinstance(n, exp.NullSafeEQ) else (z3.Not(same), same)
    if isinstance(n, exp.Between):
      return tv(exp.And(this=exp.GTE(this=n.this, expression=n.args["low"]), expression=exp.LTE(this=n.this, expression=n.args["high"])))
    if isinstance(n, exp.In):
      x, nx = val(n.this)
      items = [val(v, x.sort()) for v in n.expressions]
      return (z3.Or(*[z3.And(z3.Not(nx), z3.Not(ni), x == v) for v, ni in items]),
              z3.And(z3.Not(nx), *[z3.And(z3.Not(ni), x != v) for v, ni in items]))
    if isinstance(n, exp.Like) and isinstance(strip(n.expression), (exp.Literal, exp.Null)):
      if isinstance(strip(n.expression), exp.Null):
        return z3.BoolVal(False), z3.BoolVal(False)
      v, nv = val(n.this, z3.StringSort())
      match = z3.InRe(v, regex(n.expression.this))
      return z3.And(z3.Not(nv), match), z3.And(z3.Not(nv), z3.Not(match))
    compare = {"EQ": lambda a, b: a == b, "NEQ": lambda a, b: a != b, "LT": lambda a, b: a < b,
               "LTE": lambda a, b: a <= b, "GT": lambda a, b: a > b, "GTE": lambda a, b: a >= b}
    name = type(n).__name__
    if name in compare:
      (a, na), (b, nb) = pair(n.this, n.expression)
      if z3.is_bool(a) and name not in ("EQ", "NEQ"):
        # Booleans are ordered FALSE < TRUE.
        a, b = z3.If(a, 1, 0), z3.If(b, 1, 0)
      known = z3.And(z3.Not(na), z3.Not(nb))
      holds = compare[name](a, b)
      return z3.And(known, holds), z3.And(known, z3.Not(holds))
    if isinstance(n, (exp.Column, exp.Case, exp.Coalesce)):
      v, nv = val(n, z3.BoolSort())
      return z3.And(z3.Not(nv), v), z3.And(z3.Not(nv), z3.Not(v))
    # Anything else is opaque: TRUE, FALSE, or unknown, the same for every
    # occurrence of the same text, and never both TRUE and FALSE.
    t, f = z3.Bool("TRUE: " + n.sql()), z3.Bool("FALSE: " + n.sql())
    facts.append(z3.Not(z3.And(t, f)))
    return t, f

  def val(n, sort=None):
    """(value, is NULL) for a term; a NULL literal gets a value of sort."""
    if isinstance(n, exp.Paren):
      return val(n.this, sort)
    if isinstance(n, exp.Null):
      fresh[0] += 1
      return z3.Const("null%d" % fresh[0], z3.IntSort() if sort is None else sort), z3.BoolVal(True)
    if isinstance(n, exp.Column):
      return types.get(n.name, z3.Int)(n.name), null_flag(n.name)
    if isinstance(n, exp.Boolean):
      return z3.BoolVal(n.this), z3.BoolVal(False)
    if isinstance(n, exp.Literal):
      if n.is_string:
        return z3.StringVal(n.this), z3.BoolVal(False)
      return (z3.IntVal(int(n.this)) if n.this.isdigit() else z3.RealVal(n.this)), z3.BoolVal(False)
    if isinstance(n, exp.Neg):
      v, nv = val(n.this, sort)
      return -v, nv
    if isinstance(n, (exp.Predicate, exp.Connector, exp.Not)):
      t, f = tv(n)
      return t, z3.And(z3.Not(t), z3.Not(f))
    if isinstance(n, exp.Coalesce):
      terms = [n.this] + list(n.expressions)
      known = next((t for t in terms if not isinstance(strip(t), exp.Null)), terms[0])
      sort = val(known)[0].sort() if sort is None else sort
      v, nv = val(terms[-1], sort)
      for t in reversed(terms[:-1]):
        vt, nt = val(t, sort)
        v, nv = z3.If(z3.Not(nt), vt, v), z3.And(nt, nv)
      return v, nv
    if isinstance(n, exp.Case):
      arms = [(w.this, w.args["true"]) for w in n.args.get("ifs") or []]
      default = n.args.get("default") or exp.Null()
      values = [a for _, a in arms] + [default]
      known = next((t for t in values if not isinstance(strip(t), exp.Null)), None)
      if sort is None:
        sort = val(known)[0].sort() if known is not None else z3.IntSort()
      v, nv = val(default, sort)
      for c, a in reversed(arms):
        taken = tv(exp.EQ(this=n.this, expression=c) if n.this is not None else c)[0]
        va, na = val(a, sort)
        v, nv = z3.If(taken, va, v), z3.If(taken, na, nv)
      return v, nv
    binary = {"Add": lambda a, b: a + b, "Sub": lambda a, b: a - b, "Mul": lambda a, b: a * b,
              "Mod": lambda a, b: z3.If(a >= 0, a % b, -((-a) % b)), "Div": lambda a, b: a / b}
    if type(n).__name__ in binary:
      (a, na), (b, nb) = pair(n.this, n.expression)
      return binary[type(n).__name__](a, b), z3.Or(na, nb)
    if isinstance(n, exp.Abs):
      v, nv = val(n.this, sort)
      return z3.If(v < 0, -v, v), nv
    if isinstance(n, exp.Length):
      v, nv = val(n.this, z3.StringSort())
      return z3.Length(v), nv
    if isinstance(n, exp.Lower):
      # lower() is uninterpreted except for one fact: the result has no
      # uppercase letters.
      if "lower" not in functions:
        functions["lower"] = z3.Function("lower", z3.StringSort(), z3.StringSort())
      v, nv = val(n.this, z3.StringSort())
      out = functions["lower"](v)
      # On a string constant it is the constant lowercased.
      for c in {s.this for s in node.find_all(exp.Literal) if s.is_string}:
        facts.append(functions["lower"](z3.StringVal(c)) == z3.StringVal(c.lower()))
      chars = z3.ReSort(z3.StringSort())
      facts.append(z3.InRe(out, z3.Star(z3.Intersect(z3.AllChar(chars), z3.Complement(z3.Range("A", "Z"))))))
      return out, nv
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


def strip(n):
  while isinstance(n, exp.Paren):
    n = n.this
  return n


def role(c):
  """The kind of value column c stands for, read from where it sits: "bool",
  "string", "real", or None for an integer. A CASE or COALESCE passes on the
  kind its own position takes."""
  n = c
  while True:
    p = n.parent
    if isinstance(p, (exp.Paren, exp.Coalesce, exp.Neg)):
      n = p
    elif isinstance(p, exp.If):
      if n is p.this:
        return "bool" if p.parent.this is None else None
      n = p.parent
    elif isinstance(p, exp.Case):
      if n is p.this:
        return None
      n = p
    else:
      break
  if p is None or isinstance(p, (exp.And, exp.Or, exp.Not, exp.Where)):
    return "bool"
  if isinstance(p, exp.Is) and isinstance(p.expression, exp.Boolean):
    return "bool"
  siblings = [strip(strip(s).this if isinstance(strip(s), exp.Neg) else s) for s in p.iter_expressions() if s is not n]
  if isinstance(p, (exp.Binary, exp.In)) and any(isinstance(s, (exp.Boolean, exp.Predicate, exp.Connector, exp.Not)) for s in siblings):
    return "bool"
  if isinstance(p, (exp.Like, exp.ILike, exp.Lower, exp.Upper, exp.Length)) or any(isinstance(s, exp.Literal) and s.is_string for s in siblings):
    return "string"
  if any(isinstance(s, exp.Literal) and not s.is_string and not s.this.isdigit() for s in siblings):
    return "real"
  return None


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
