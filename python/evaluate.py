"""SQL's three-valued logic over in-memory rows, the ground truth the
reference engines are checked against.

compile_condition(node) turns a parsed WHERE condition into a function from
a row to True, False, or None for unknown, so a predicate is parsed once and
evaluated on every row without dispatching on node types again.

ROWS holds the data each script in probes/boolean-minimization loads,
written out from the definition in the script's header.
"""

import math
import re

from sqlglot import exp


def _probes(i):
  return dict(id=i, x=i % 1000, y=i * 7 % 1000, z=i * 13 % 1000, w=i * 17 % 1000,
              n=None if i % 10 == 0 else i % 1000, p=i % 2 == 0, q=i % 3 == 0, r=i % 5 == 0, s=str(i))


def _harvested(v):
  u = None if v % 9 == 0 else ["foo", "Foo", "bar", "BAR", "abc", ""][v % 6]
  return dict(id=v, i=v % 100 - 50, j=v * 7 % 100 - 50,
              k=None if v % 7 == 0 else v % 100 - 50,
              m=None if v % 11 == 0 else v * 3 % 100 - 50,
              n=None if v % 13 == 0 else v * 11 % 100 - 50,
              b=v % 2 == 0, c=None if v % 5 == 0 else v % 3 == 0, d=None if v % 7 == 3 else v % 4 == 0,
              s=str(v), u=u, f=None if v % 17 == 0 else (v % 100 - 50) / 4.0)


ROWS = {
  "probes.sql": [_probes(i) for i in range(1, 10001)],
  "harvested.sql": [_harvested(v) for v in range(1, 1001)],
}


class Unsupported(Exception):
  pass


def _strict(f, *args):
  def g(row):
    values = [a(row) for a in args]
    return None if any(v is None for v in values) else f(*values)
  return g


def _like(pattern, flags):
  regex = re.compile("".join(".*" if ch == "%" else "." if ch == "_" else re.escape(ch) for ch in pattern), flags)
  return lambda v: regex.fullmatch(v) is not None


COMPARE = {exp.EQ: lambda a, b: a == b, exp.NEQ: lambda a, b: a != b, exp.LT: lambda a, b: a < b,
           exp.LTE: lambda a, b: a <= b, exp.GT: lambda a, b: a > b, exp.GTE: lambda a, b: a >= b}
ARITHMETIC = {exp.Add: lambda a, b: a + b, exp.Sub: lambda a, b: a - b, exp.Mul: lambda a, b: a * b,
              exp.Mod: lambda a, b: int(math.fmod(a, b)) if isinstance(a, int) and isinstance(b, int) else math.fmod(a, b)}
FUNCTIONS = {exp.Lower: str.lower, exp.Upper: str.upper, exp.Length: len, exp.Abs: abs}


def compile_value(n):
  """A term as a function from a row to its value, None for NULL."""
  if isinstance(n, exp.Paren):
    return compile_value(n.this)
  if isinstance(n, exp.Column):
    name = n.name
    return lambda row: row[name]
  if isinstance(n, exp.Null):
    return lambda row: None
  if isinstance(n, exp.Boolean):
    v = n.this
    return lambda row: v
  if isinstance(n, exp.Literal):
    v = n.this if n.is_string else int(n.this) if re.fullmatch(r"\d+", n.this) else float(n.this)
    return lambda row: v
  if isinstance(n, exp.Neg):
    return _strict(lambda a: -a, compile_value(n.this))
  if type(n) in FUNCTIONS:
    return _strict(FUNCTIONS[type(n)], compile_value(n.this))
  if type(n) in ARITHMETIC:
    return _strict(ARITHMETIC[type(n)], compile_value(n.this), compile_value(n.expression))
  if isinstance(n, exp.Coalesce):
    terms = [compile_value(e) for e in [n.this] + list(n.expressions)]
    return lambda row: next((v for v in (t(row) for t in terms) if v is not None), None)
  if isinstance(n, exp.Nullif):
    a, b = compile_value(n.this), compile_value(n.expression)
    def nullif(row):
      x, y = a(row), b(row)
      return None if x is not None and y is not None and x == y else x
    return nullif
  if isinstance(n, exp.Case):
    subject = compile_value(n.this) if n.this is not None else None
    arms = [(compile_value(w.this) if subject else compile_condition(w.this), compile_value(w.args["true"]))
            for w in n.args.get("ifs") or []]
    default = compile_value(n.args["default"]) if n.args.get("default") is not None else (lambda row: None)
    def case(row):
      s = subject(row) if subject else None
      for test, then in arms:
        t = test(row)
        if (s is not None and t is not None and s == t) if subject else t is True:
          return then(row)
      return default(row)
    return case
  return compile_condition(n)


def compile_condition(n):
  """A condition as a function from a row to True, False, or None."""
  if n.args.get("negate"):
    # sqlglot marks infix NOT LIKE, NOT ILIKE, and IS NOT with a flag.
    copy = n.copy()
    copy.set("negate", None)
    inner = compile_condition(copy)
    return lambda row: None if (v := inner(row)) is None else not v
  if isinstance(n, exp.Paren):
    return compile_condition(n.this)
  if isinstance(n, exp.Not):
    inner = compile_condition(n.this)
    return lambda row: None if (v := inner(row)) is None else not v
  if isinstance(n, (exp.And, exp.Or)):
    a, b = compile_condition(n.this), compile_condition(n.expression)
    if isinstance(n, exp.And):
      def conjunction(row):
        x, y = a(row), b(row)
        return False if x is False or y is False else None if x is None or y is None else True
      return conjunction
    def disjunction(row):
      x, y = a(row), b(row)
      return True if x is True or y is True else None if x is None or y is None else False
    return disjunction
  if isinstance(n, exp.Is):
    v = compile_value(n.this)
    if isinstance(n.expression, exp.Null):
      return lambda row: v(row) is None
    if isinstance(n.expression, exp.Boolean):
      target = n.expression.this
      return lambda row: v(row) is target
    raise Unsupported("IS " + n.expression.sql())
  if isinstance(n, (exp.NullSafeEQ, exp.NullSafeNEQ)):
    a, b = compile_value(n.this), compile_value(n.expression)
    equal = isinstance(n, exp.NullSafeEQ)
    def same(row):
      x, y = a(row), b(row)
      return ((x is None and y is None) or (x is not None and y is not None and x == y)) == equal
    return same
  if isinstance(n, exp.Between):
    v, low, high = compile_value(n.this), compile_value(n.args["low"]), compile_value(n.args["high"])
    above, below = _strict(lambda x, y: x >= y, v, low), _strict(lambda x, y: x <= y, v, high)
    def between(row):
      x, y = above(row), below(row)
      return False if x is False or y is False else None if x is None or y is None else True
    return between
  if isinstance(n, exp.In):
    if n.args.get("query") is not None:
      raise Unsupported("IN subquery")
    v, items = compile_value(n.this), [compile_value(e) for e in n.expressions]
    def member(row):
      x = v(row)
      if x is None:
        return None
      values = [i(row) for i in items]
      return True if x in values else None if None in values else False
    return member
  if isinstance(n, (exp.Like, exp.ILike)):
    if isinstance(n.expression, exp.Null):
      return lambda row: None
    if not isinstance(n.expression, exp.Literal):
      raise Unsupported("LIKE pattern " + n.expression.sql())
    return _strict(_like(n.expression.this, re.S | (re.I if isinstance(n, exp.ILike) else 0)), compile_value(n.this))
  if type(n) in COMPARE:
    return _strict(COMPARE[type(n)], compile_value(n.this), compile_value(n.expression))
  if isinstance(n, (exp.Column, exp.Boolean, exp.Null, exp.Case, exp.Coalesce, exp.Nullif)):
    return compile_value(n)
  raise Unsupported(type(n).__name__ + ": " + n.sql())


def count(node, rows):
  """The number of rows where the condition is TRUE."""
  f = compile_condition(node)
  return sum(1 for row in rows if f(row) is True)


def masks(node, rows, leaves, replaced=None, texts=None):
  """The rows where node is TRUE and where it is FALSE, as two bitmasks
  over rows. AND, OR, and NOT combine their operands' masks, so a leaf is
  evaluated row by row only once: leaves caches each by its text. replaced
  maps id(n) to the truth value that stands in for node n, and texts can
  map id(n) to n.sql(), which saves generating it again."""
  everything = (1 << len(rows)) - 1
  stack, out = [(node, False)], {}
  while stack:
    n, ready = stack.pop()
    if replaced and id(n) in replaced:
      out[id(n)] = (everything, 0) if replaced[id(n)] else (0, everything)
    elif isinstance(n, (exp.And, exp.Or, exp.Not, exp.Paren)) and not n.args.get("negate"):
      parts = [n.this] if isinstance(n, (exp.Not, exp.Paren)) else [n.this, n.expression]
      if not ready:
        stack.append((n, True))
        stack += [(p, False) for p in parts]
        continue
      (at, af), (bt, bf) = out[id(parts[0])], out[id(parts[-1])]
      out[id(n)] = ((af, at) if isinstance(n, exp.Not) else (at, af) if isinstance(n, exp.Paren)
                    else (at & bt, af | bf) if isinstance(n, exp.And) else (at | bt, af & bf))
    else:
      if replaced and any(id(d) in replaced for d in n.walk()):
        # A replacement inside a leaf: evaluate a copy row by row.
        copy = n.copy()
        for d, e in list(zip(n.walk(), copy.walk())):
          if id(d) in replaced:
            e.replace(exp.Boolean(this=replaced[id(d)]))
        key, f = None, compile_condition(copy)
      else:
        key = texts[id(n)] if texts else n.sql()
        f = None if key in leaves else compile_condition(n)
      if key is None or key not in leaves:
        t = fa = 0
        for k, row in enumerate(rows):
          v = f(row)
          if v is True:
            t |= 1 << k
          elif v is False:
            fa |= 1 << k
        if key is None:
          out[id(n)] = (t, fa)
          continue
        leaves[key] = (t, fa)
      out[id(n)] = leaves[key]
  return out[id(node)]
