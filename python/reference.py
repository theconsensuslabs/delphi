"""Reference procedures for simplifying a WHERE predicate, one per probe axis.

Each procedure is the best known online method for one class, written short
enough to read; probes/probe-axes.md cites them.
`online` uses only these; oracle.py asks Z3 the same questions, which
decides more but is too slow to run inside a planner.

A predicate is parsed into negation normal form: an "and" or "or" group of
parts, or one of the literals below. Function terms such as `x % 2` become variables
keyed by their text, which is congruence closure for terms with identical
arguments (Nelson and Oppen 1980).
"""

import math
import re

import sqlglot
from sqlglot import exp

ZERO = "0"
FLIP = {"<": ">=", "<=": ">", ">": "<=", ">=": "<", "=": "<>", "<>": "="}
SWAP = {"<": ">", "<=": ">=", ">": "<", ">=": "<=", "=": "=", "<>": "<>"}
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
  """node as "the condition is TRUE" (or FALSE, when not positive) in two-valued
  logic. Pushing NOT down is sound in SQL's three-valued logic, and a leaf on
  a nullable column is TRUE or FALSE only when the column is not NULL, which
  is the translation Guagliardo and Libkin (2017) give."""
  if isinstance(node, exp.Paren):
    return parse(node.this, positive, nullable)
  if isinstance(node, exp.Not):
    return parse(node.this, not positive, nullable)
  if isinstance(node, (exp.And, exp.Or)):
    kind = "and" if isinstance(node, exp.And) == positive else "or"
    return group(kind, [parse(n, positive, nullable) for n in operands(node)])
  if isinstance(node, exp.Boolean):
    return TRUE if node.this == positive else FALSE
  if isinstance(node, exp.Is) and isinstance(node.expression, exp.Null):
    return leaf("atom", key(node.this) + " IS NULL", positive, text(node, positive))
  unknown = sorted({c.name for c in node.find_all(exp.Column)} & nullable)
  if not unknown:
    return literal(node, positive)
  return group("and", [literal(node, positive)] + [not_null(c) for c in unknown], text(node, positive))


def not_null(column):
  return leaf("atom", column + " IS NULL", False, column + " IS NOT NULL")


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
  if isinstance(node, exp.Like):
    return leaf("like", key(node.this), positive, label, pattern=node.expression.this)
  kind = type(node).__name__
  strings = [s for s in (node.this, node.expression) if isinstance(s, exp.Literal) and s.is_string]
  if kind in ("EQ", "NEQ") and len(strings) == 1:
    other = node.expression if strings[0] is node.this else node.this
    return leaf("eq", key(other), positive == (kind == "EQ"), label, value=strings[0].this)
  if kind in OPS and linear(node.this) and linear(node.expression):
    (coefficients, c) = linear(exp.Sub(this=node.this, expression=node.expression))
    op = OPS[kind] if positive else FLIP[OPS[kind]]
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
  """A term's name: a column's name, or a function term's text."""
  if isinstance(n, exp.Column):
    return n.name
  arguments = []
  for a in n.iter_expressions():
    a = a.this if isinstance(a, exp.Paren) else a
    if isinstance(a, exp.Literal):
      arguments.append(("const", a.this if a.is_string else int(a.this)))
    else:
      arguments.append(("term", key(a)))
  TERMS[n.sql()] = (type(n).__name__, arguments)
  return n.sql()


EVALUATE = {"Mod": lambda a, b: int(math.fmod(a, b)), "Mul": lambda a, b: a * b,
            "Lower": lambda s: s.lower(), "Upper": lambda s: s.upper(), "Length": len}


def negate(f):
  if f["kind"] in ("and", "or"):
    return group("or" if f["kind"] == "and" else "and", [negate(g) for g in f["parts"]])
  if f["kind"] == "lin":
    return dict(f, op=FLIP[f["op"]])
  return dict(f, positive=not f["positive"])


# The work one call to online() does. "checks" counts theory checks.
# "steps" counts the literals each piece of work examines, so it bounds time
# whatever the predicate's size: a theory check counts the literals checked, and a
# `<>` split, a Fourier-Motzkin row, or a theory exchange counts one. Past
# "budget" steps the search stops with TimeoutError, as a planner must.
work = {"checks": 0, "steps": 0, "budget": 0, "used": []}


def step(n=1):
  work["steps"] += n
  if work["steps"] > work["budget"]:
    raise TimeoutError()


def note(name):
  if name not in work["used"]:
    work["used"].append(name)


# DPLL(T) over the ORs (Nieuwenhuis, Oliveras, and Tinelli 2006): collect
# the literals under ANDs onto a trail and check them, then decide the open
# OR with the fewest arms left. A failed check is explained by dropping each
# earlier decision whose literals it does not need. The decisions left form
# a nogood that no later branch repeats, and the search backjumps past the
# deepest of them (conflict-directed backjumping, Prosser 1993; learning as
# in GRASP, Marques-Silva and Sakallah 1999).
def satisfiable(todo):
  lits, ors, trail, chosen, nogoods = [], [], [], {}, {}
  # ors holds [OR, index of the decision that opened it or None, closed];
  # trail holds decisions (index into ors, arm, len(lits), len(ors)) as they
  # stood before the decision; chosen maps id(OR) to the arm decided for it.

  def collect(f, parent):
    stack = [f]
    while stack:
      f = stack.pop()
      if f["kind"] == "and":
        stack += f["parts"]
      elif f["kind"] == "or":
        ors.append([f, parent, False])
      else:
        lits.append(f)

  def key(j):
    i, arm, _, _ = trail[j]
    return (id(ors[i][0]), arm)

  def blocking(f, arm):
    for n in nogoods.get((id(f), arm), ()):
      if all(chosen.get(k) == a for k, a in n if k != id(f)):
        return n
    return None

  def decided(j):
    end = trail[j + 1][2] if j + 1 < len(trail) else len(lits)
    return lits[trail[j][2]:end]

  def holds(js):
    return consistent(lits[:trail[0][2]] + [l for j in sorted(js) for l in decided(j)])

  # A smallest set of candidates that fails the check with background,
  # by halving (QuickXplain, Junker 2004).
  def quickxplain(background, candidates, changed):
    if changed and not holds(background):
      return []
    if len(candidates) <= 1:
      return candidates
    first, second = candidates[:len(candidates) // 2], candidates[len(candidates) // 2:]
    right = quickxplain(background + first, second, bool(first))
    return quickxplain(background + right, first, bool(right)) + right

  # The last decision broke the check: find the earlier ones it needs.
  def explain():
    if not trail:
      return set()
    last = len(trail) - 1
    return {key(j) for j in (quickxplain([last], list(range(last)), True) if last else []) + [last]}

  for f in todo:
    collect(f, None)
  check = True
  while True:
    if check and not consistent(lits):
      conflict = explain()
    else:
      best = None
      for i, (f, _, closed) in enumerate(ors):
        if not closed:
          free = [a for a in range(len(f["parts"])) if blocking(f, a) is None]
          if best is None or len(free) < len(best[1]):
            best = (i, free)
          if not free:
            break
      if best is None:
        return True
      i, free = best
      if free:
        trail.append((i, free[0], len(lits), len(ors)))
        ors[i][2], chosen[id(ors[i][0])] = True, free[0]
        collect(ors[i][0]["parts"][free[0]], len(trail) - 1)
        check = True
        continue
      f, parent, _ = ors[i]
      conflict = {k for a in range(len(f["parts"])) for k in blocking(f, a) if k[0] != id(f)}
      if parent is not None:
        conflict.add(key(parent))
    if not conflict:
      return False
    position = {key(j): j for j in range(len(trail))}
    n = tuple(sorted(conflict, key=position.get))
    step(len(n))
    note("conflict learning")
    for k in n:
      nogoods.setdefault(k, []).append(n)
    while len(trail) > position[n[-1]]:
      i, arm, nl, no = trail.pop()
      del lits[nl:], ors[no:]
      ors[i][2] = False
      del chosen[id(ors[i][0])]
    check = False


# One theory check: each theory decides the literals it owns, then theory
# combination adds what one theory implies for another and checks again.
def consistent(literals):
  work["checks"] += 1
  step(len(literals))
  of = lambda kind: [l for l in literals if l["kind"] == kind]
  atoms = {(l["term"], l["positive"]) for l in of("atom")}
  if any((k, not p) in atoms for k, p in atoms):
    note("complementary atoms")
    return False
  eqs, likes = of("eq"), of("like")
  if (eqs or likes) and not strings_consistent(eqs, likes):
    return False
  if likes and not like_consistent(likes):
    note("LIKE containment")
    return False
  if of("in"):
    return domain_consistent(literals)
  bounds = [normalize(l["terms"], l["op"], l["c"]) for l in of("lin")]
  if not linear_consistent(bounds):
    return False
  new_bounds, new_eqs = exchange([b for b in bounds if b not in (True, False)], eqs, likes)
  if not new_bounds and not new_eqs:
    return True
  step()
  note("Nelson-Oppen exchange")
  return consistent(literals + [lin(*b) for b in new_bounds] + new_eqs)


# Integer normalization from the Omega test (Pugh 1991): divide sum k*v op c
# by g = gcd(k). An equality whose c is not a multiple of g has no integer
# solution (the GCD test); an inequality rounds c toward the feasible side.
# Returns True, False, or a bound (terms, op, c) with the first coefficient
# positive and op one of <=, >=, =, <>.
def normalize(terms, op, c, quiet=False):
  terms = sorted((v, k) for v, k in terms if k)
  if not terms:
    return eval_op(0, op, c)
  g = math.gcd(*(k for _, k in terms))
  if c % g and op in ("=", "<>"):
    if not quiet:
      note("GCD test")
    return op == "<>"
  c = {"<": (c - 1) // g, "<=": c // g, ">": -((-c - 1) // g), ">=": -(-c // g)}.get(op, c // g)
  op = {"<": "<=", ">": ">="}.get(op, op)
  if terms[0][1] < 0:
    terms, op, c = [(v, -k) for v, k in terms], SWAP[op], -c
  return (tuple((v, k // g) for v, k in terms), op, c)


# `<>` is not a linear constraint: split it into < or >, but only when the
# solution found without it breaks it, as a DPLL(T) theory solver does.
# Splits can still double the work, which is where `<>` between columns
# turns NP-hard (Rosenkrantz and Hunt 1980). Differences go to
# Bellman-Ford, anything wider to omega.
def linear_consistent(bounds):
  if False in bounds:
    return False
  bounds = [b for b in bounds if b is not True]
  def split(i):
    step()
    note("case split on <>")
    terms, _, c = bounds[i]
    rest = bounds[:i] + bounds[i + 1:]
    return any(linear_consistent(rest + [normalize(terms, side, c)]) for side in ("<", ">"))
  if not all(pair(terms) for terms, _, _ in bounds):
    unequal = [i for i, (_, op, _) in enumerate(bounds) if op == "<>"]
    return split(unequal[0]) if unequal else omega(bounds)
  if bounds:
    note("Bellman-Ford")
  model = shortest_paths([pair(terms) + (op, c) for terms, op, c in bounds if op != "<>"])
  if model is None:
    return False
  broken = [i for i, (terms, op, c) in enumerate(bounds)
            if op == "<>" and model.get(pair(terms)[0], 0) - model.get(pair(terms)[1], 0) == c]
  if not broken:
    return True
  decided = excluded_points(bounds)
  if decided is None:
    return False
  undecided = [i for i in broken if pair(bounds[i][0])[0] not in decided]
  return split(undecided[0]) if undecided else True


# A variable bounded only against constants can take any value in the
# variable's range except the points `<>` excludes, so it needs no case
# split: it has a value unless the distinct excluded points fill a bounded
# range. Returns the variables decided this way, or None when one has no
# value.
def excluded_points(bounds):
  paired = {v for terms, _, _ in bounds if len(terms) == 2 for v, _ in terms}
  lo, hi, points = {}, {}, {}
  for terms, op, c in bounds:
    u = terms[0][0]
    if len(terms) != 1 or u in paired:
      continue
    if op == "<>":
      points.setdefault(u, set()).add(c)
    if op in ("<=", "="):
      hi[u] = min(hi.get(u, c), c)
    if op in (">=", "="):
      lo[u] = max(lo.get(u, c), c)
  if not points:
    return set()
  step(sum(len(p) for p in points.values()))
  note("excluded points")
  for u, p in points.items():
    if u in lo and u in hi and sum(lo[u] <= x <= hi[u] for x in p) > hi[u] - lo[u]:
      return None
  return set(points)


# Difference logic: a set of u - v <= c is unsatisfiable exactly when the
# graph with an edge v -> u of weight c has a negative cycle; Bellman-Ford
# finds one (Cotton and Maler 2006), and otherwise the distances it finds are a
# solution. Returns that solution, or None.
def shortest_paths(differences):
  edges = graph(differences)
  dist = {n: 0 for e in edges for n in e[:2]}
  for _ in range(len(dist) + 1):
    step(len(edges))
    changed = False
    for v, u, w in edges:
      if dist[v] + w < dist[u]:
        dist[u], changed = dist[v] + w, True
    if not changed:
      return dist
  return None


# All-pairs shortest paths (Floyd-Warshall): d[a][b] is the tightest c with
# b - a <= c, so u - v = c is implied when d[v][u] = -d[u][v] = c.
def distances(differences):
  edges = graph(differences)
  nodes = {n for e in edges for n in e[:2]}
  d = {a: {b: 0 if a == b else math.inf for b in nodes} for a in nodes}
  for v, u, w in edges:
    d[v][u] = min(d[v][u], w)
  for k in nodes:
    step(len(nodes) ** 2)
    for a in nodes:
      for b in nodes:
        d[a][b] = min(d[a][b], d[a][k] + d[k][b])
  return d


# Linear integer arithmetic past differences, after the Omega test (Pugh
# 1991): solve an equality for a variable with coefficient 1 and substitute,
# renormalizing so the GCD test sees the result; then Fourier-Motzkin
# elimination with integer tightening, the Omega test's real shadow. An
# unsatisfiable shadow proves the bounds unsatisfiable; a satisfiable one is
# reported satisfiable, which can miss a contradiction but never invents one.
def omega(bounds):
  for i, (terms, op, c) in enumerate(bounds):
    unit = next((v for v, k in terms if k in (1, -1)), None) if op == "=" else None
    if unit:
      note("equality elimination")
      k = dict(terms)[unit]
      def substitute(t, op2, c2):
        d = dict(t)
        m = d.pop(unit, 0)
        for v, kv in terms:
          if v != unit:
            d[v] = d.get(v, 0) - m * k * kv
        return normalize(d.items(), op2, c2 - m * k * c)
      return linear_consistent([substitute(*b) for b in bounds[:i] + bounds[i + 1:]])
  note("Fourier-Motzkin")
  rows = [r for b in bounds for r in upper(*b)]
  while rows:
    v = next(iter(rows[0][0]))
    pos, neg = [r for r in rows if r[0].get(v, 0) > 0], [r for r in rows if r[0].get(v, 0) < 0]
    rows = [r for r in rows if v not in r[0]]
    step(len(pos) * len(neg))
    for (dp, cp), (dn, cn) in [(p, n) for p in pos for n in neg]:
      a, b = dp[v], -dn[v]
      r = normalize([(u, b * dp.get(u, 0) + a * dn.get(u, 0)) for u in dp.keys() | dn.keys() if u != v], "<=", b * cp + a * cn)
      if r is False:
        return False
      step()
      rows += upper(*r) if r is not True else []
  return True


# Strings: two equalities on one term must agree, and each LIKE on that
# term must match the value. lower() never returns an uppercase letter.
def strings_consistent(eqs, likes):
  values = {}
  for e in eqs:
    if e["positive"] and values.setdefault(e["term"], e["value"]) != e["value"]:
      note("string equality")
      return False
  for l in eqs + likes:
    value = l["value"] if l["kind"] == "eq" else l["pattern"]
    if l["positive"] and l["term"].upper().startswith("LOWER(") and value != value.lower():
      note("range of lower()")
      return False
  def holds(l):
    v = values.get(l["term"])
    same = v == l["value"] if l["kind"] == "eq" else v is not None and re.fullmatch(like_regex(l["pattern"]), v) is not None
    return v is None or same == l["positive"]
  if not all(holds(l) for l in eqs + likes):
    note("string equality")
    return False
  return True


# LIKE: any pattern with c inside one of the literal runs in it implies %c%; two
# prefixes a% and b% exclude each other unless one starts the other. A
# sound fragment of pattern containment (Petersen 2019 classifies the
# general problem).
def like_consistent(likes):
  def core(p):
    inner = p[1:-1] if len(p) > 1 and p.startswith("%") and p.endswith("%") else None
    return inner if inner is not None and "%" not in inner and "_" not in inner else None
  for a in likes:
    for b in likes:
      if a["term"] != b["term"] or not a["positive"]:
        continue
      p, q = a["pattern"], b["pattern"]
      if not b["positive"] and (p == q or (core(q) is not None and any(core(q) in run for run in re.split("[%_]", p)))):
        return False
      if b["positive"] and p.endswith("%") and q.endswith("%") and "%" not in p[:-1] + q[:-1] and "_" not in p + q:
        if not (p[:-1].startswith(q[:-1]) or q[:-1].startswith(p[:-1])):
          return False
  return True


# Finite domains, `x IN (...)` against constants: intersect the allowed
# sets, remove what NOT IN and the variable's own bounds exclude, then try
# each value left for the variable with the fewest, the case split a
# solver makes over a finite domain.
def domain_consistent(literals):
  ins = [l for l in literals if l["kind"] == "in"]
  rest = [l for l in literals if l["kind"] != "in"]
  allowed = {}
  for l in sorted(ins, key=lambda l: not l["positive"]):
    t = l["term"]
    if l["positive"]:
      allowed[t] = allowed.get(t, l["values"]) & l["values"]
    elif t in allowed:
      allowed[t] -= l["values"]
    else:
      rest += [lin(((t, 1),), "<>", v) for v in sorted(l["values"])]
  for l in rest:
    b = normalize(l["terms"], l["op"], l["c"]) if l["kind"] == "lin" else None
    if isinstance(b, tuple) and len(b[0]) == 1 and b[0][0][1] == 1 and b[0][0][0] in allowed:
      t = b[0][0][0]
      allowed[t] = {v for v in allowed[t] if eval_op(v, b[1], b[2])}
  note("finite domains")
  if any(not values for values in allowed.values()):
    return False
  if not allowed:
    return consistent(rest)
  t = min(allowed, key=lambda u: len(allowed[u]))
  others = [leaf("in", u, True, "", values=frozenset(allowed[u])) for u in allowed if u != t]
  return any(consistent(rest + others + [lin(((t, 1),), "=", v)]) for v in sorted(allowed[t]))


# Theory combination (Nelson and Oppen 1979): each theory reports the
# equalities the literals it owns imply, here which terms equal a constant and which
# are equal to each other. Congruence then makes f(a) = f(b) when a = b,
# and evaluation gives f(a) a value when every argument has one. Returns
# the new bounds and string equalities, empty once nothing is new;
# consistent() rechecks every theory with them.
def exchange(bounds, eqs, likes):
  numeric = {v for terms, _, _ in bounds for v, _ in terms}
  functions = sorted((numeric | {s["term"] for s in eqs + likes}) & TERMS.keys())
  if not functions:
    return [], []
  d = distances([pair(terms) + (op, c) for terms, op, c in bounds if pair(terms) and op != "<>"])
  strings = {e["term"]: e["value"] for e in eqs if e["positive"]}
  known_eqs = {(e["term"], e["value"], e["positive"]) for e in eqs}
  new_bounds, new_eqs, first = [], [], {}
  for t in functions:
    function, arguments = TERMS[t]
    new_bounds += [b for b in modulo_range(t, function, arguments, d) if b not in bounds and b not in new_bounds]
    shape = (function, tuple(resolve(kind, x, d, strings) for kind, x in arguments))
    fact = implied(t, shape, first.setdefault(shape, t), numeric)
    if isinstance(fact, tuple) and fact not in bounds:
      new_bounds.append(fact)
    elif isinstance(fact, dict) and (fact["term"], fact["value"], True) not in known_eqs:
      new_eqs.append(fact)
  return new_bounds, new_eqs


# What evaluation or congruence says about function term t, given the
# arguments of t resolved to constants or to representatives of equal terms:
# a bound, a string equality, or None.
def implied(t, shape, twin, numeric):
  function, arguments = shape
  if function in EVALUATE and all(kind == "const" for kind, _ in arguments):
    try:
      value = EVALUATE[function](*[x for _, x in arguments])
    except (TypeError, ZeroDivisionError):
      return None
    if isinstance(value, int):
      return normalize(((t, 1),), "=", value)
    return leaf("eq", t, True, t, value=value)
  if twin != t and t in numeric and twin in numeric:
    return normalize(((t, 1), (twin, -1)), "=", 0)
  return None


def resolve(kind, x, d, strings):
  """A function argument as a constant when the literals fix the value, or
  else as the smallest term the difference bounds make equal to it."""
  if kind == "const" or x not in strings and x not in d:
    return (kind, x)
  if x in strings:
    return ("const", strings[x])
  if ZERO in d and d[ZERO][x] == -d[x][ZERO]:
    return ("const", d[ZERO][x])
  return ("term", min(y for y in d if d[x][y] == 0 and d[y][x] == 0))


# SQL's a % m has the sign of a and is smaller than m in magnitude. Bounds
# flow both ways: a >= 0 makes a % m >= 0, and a % m >= 1 makes a >= 1.
def modulo_range(t, function, arguments, d):
  if function != "Mod" or arguments[1][0] != "const" or arguments[0][0] != "term" or not arguments[1][1]:
    return []
  a, m = arguments[0][1], abs(arguments[1][1])
  low = lambda u: -d[u][ZERO] if u in d and ZERO in d else -math.inf
  high = lambda u: d[ZERO][u] if u in d and ZERO in d else math.inf
  rules = [(t, "<=", m - 1, True), (t, ">=", 1 - m, True), (t, ">=", 0, low(a) >= 0),
           (t, "<=", 0, high(a) <= 0), (a, ">=", 1, low(t) >= 1), (a, "<=", -1, high(t) <= -1)]
  return [normalize(((v, 1),), op, c) for v, op, c, when in rules if when]


def graph(differences):
  """Edges v -> u of weight c, one for each u - v <= c."""
  edges = []
  for u, v, op, c in differences:
    if op in ("<=", "="):
      edges.append((v, u, c))
    if op in (">=", "="):
      edges.append((u, v, -c))
  return edges


def pair(terms):
  """terms as (u, v) when they read u - v, or u - ZERO for one unit variable."""
  if len(terms) == 1 and terms[0][1] == 1:
    return (terms[0][0], ZERO)
  if len(terms) == 2 and (terms[0][1], terms[1][1]) == (1, -1):
    return (terms[0][0], terms[1][0])
  return None


def upper(terms, op, c):
  """A bound as rows ({variable: k}, c) meaning sum <= c."""
  d = dict(terms)
  out = [(d, c)] if op in ("<=", "=") else []
  return out + ([({v: -k for v, k in d.items()}, -c)] if op in (">=", "=") else [])


def eval_op(a, op, b):
  return {"<": a < b, "<=": a <= b, ">": a > b, ">=": a >= b, "=": a == b, "<>": a != b}[op]


def like_regex(pattern):
  return "".join(".*" if ch == "%" else "." if ch == "_" else re.escape(ch) for ch in pattern)


# Leaf redundancy: a leaf's critical constraint is what must hold for the
# leaf's value to matter, the leaf's AND siblings and the negated OR siblings, up
# to the root. The leaf can become TRUE when the constraint implies it and
# FALSE when the constraint excludes it (Dillig, Dillig, and Aiken 2010).
def redundant_leaves(f, unsat, out, context=TRUE, implied=lambda f: False):
  """Appends to out each leaf that can become TRUE or FALSE. A guarded
  literal on a nullable column carries a text and is one leaf."""
  if f["kind"] in ("and", "or") and f["text"] is None:
    effective = f["parts"] if f["kind"] == "and" else [negate(o) for o in f["parts"]]
    table = tightest(effective)
    for i, g in enumerate(f["parts"]):
      siblings = effective[:i] + effective[i + 1:]
      redundant_leaves(g, unsat, out, group("and", [context] + siblings), lambda l, i=i: implied_by(l, table, i))
  elif implied(f) or unsat(group("and", [context, negate(f)])):
    out.append("redundant: %s, as TRUE" % f["text"])
  elif unsat(group("and", [context, f])):
    out.append("redundant: %s, as FALSE" % f["text"])


# A sibling bound on the same terms that is at least as tight implies the
# leaf, and since every sibling is in the leaf's critical constraint, the
# leaf is redundant as TRUE with no search. For each set of terms, tightest
# keeps the two smallest upper and two largest lower constants among the
# siblings, with where each came from, so a leaf can leave out the entry it made.
def tightest(siblings):
  step(len(siblings))
  table = {}
  for j, s in enumerate(siblings):
    b = normalize(s["terms"], s["op"], s["c"], quiet=True) if s["kind"] == "lin" else True
    if b in (True, False):
      continue
    terms, op, c = b
    up, low = table.setdefault(terms, ([], []))
    if op in ("<=", "="):
      up[:] = sorted(up + [(c, j)])[:2]
    if op in (">=", "="):
      low[:] = sorted(low + [(-c, j)])[:2]
  return table


def implied_by(l, table, i):
  b = normalize(l["terms"], l["op"], l["c"], quiet=True) if l["kind"] == "lin" else True
  if b in (True, False) or b[0] not in table:
    return False
  _, op, c = b
  up, low = table[b[0]]
  hi = next((x for x, j in up if j != i), None)
  lo = next((-x for x, j in low if j != i), None)
  below, above = hi is not None and hi <= c, lo is not None and lo >= c
  return {"<=": below, ">=": above, "=": below and above,
          "<>": (hi is not None and hi < c) or (lo is not None and lo > c)}[op]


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


# Literals the search may examine before it stops with "unknown".
BUDGET = 1000000


def online(query, declared):
  """Returns plan lines (unsatisfiable, valid, or satisfiable and the
  redundant leaves), procedures used, theory checks, and whether it is
  unsatisfiable."""
  nullable, required, checks = declared
  f = parse(where(query), True, nullable)
  premises = [not_null(c) for c in required] + [negate(parse(c, False, nullable)) for c in checks]
  work.update(checks=0, steps=0, budget=BUDGET, used=[])
  unsat = lambda g: not satisfiable([group("and", premises + [g])])
  stopped = "stopped: work budget of %d literals examined reached" % BUDGET
  try:
    if unsat(f):
      return ["unsatisfiable"], work["used"], work["checks"], True
    # Valid: true for every row, so the WHERE clause can go entirely.
    if unsat(negate(f)):
      return ["valid"], work["used"], work["checks"], False
  except TimeoutError:
    return ["unknown", stopped], work["used"], work["checks"], False
  lines = ["satisfiable"]
  try:
    redundant_leaves(f, unsat, lines)
  except TimeoutError:
    lines.append(stopped)
  return lines, work["used"] + (["leaf redundancy"] if len(lines) > 1 else []), work["checks"], False


def tree(query, declared):
  """The predicate and premises online() reasons about, as JSON-ready data,
  so the Go port in reference/ decides exactly what online() decides. Each
  function term that a literal or another function term names comes with
  the function and arguments, which theory combination reads."""
  nullable, required, checks = declared
  f = parse(where(query), True, nullable)
  premises = [not_null(c) for c in required] + [negate(parse(c, False, nullable)) for c in checks]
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
  terms, pending = {}, [n for n in names if n in TERMS]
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
  # reference.py tree SCRIPT.sql prints tree() for each query of a delphi
  # script, one JSON object per line.
  import json
  import sys
  sys.setrecursionlimit(100000)
  if sys.argv[1:2] != ["tree"] or len(sys.argv) != 3:
    sys.exit("usage: reference.py tree SCRIPT.sql")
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
