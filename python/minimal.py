"""The smallest working version of reference.py: decide whether a WHERE
predicate is unsatisfiable, valid, or satisfiable, and list the leaves that
can be replaced by TRUE or FALSE.

A predicate is a tree of tuples:
  ("and", [parts])  ("or", [parts])
  ("le", u, v, c)         u - v <= c, over integers
  ("atom", name, positive)  a boolean column, or anything opaque
"""

ZERO = "0"  # a variable pinned to 0, so x <= 5 is x - ZERO <= 5
BUDGET = 10_000  # literals examined before giving up with "unknown"
steps = 0


class OutOfBudget(Exception):
  pass


def cmp(u, op, c, v=ZERO):
  """u op v + c as bounds. Integers make x < 3 the same as x <= 2."""
  if op == "<=": return ("le", u, v, c)
  if op == "<": return ("le", u, v, c - 1)
  if op == ">=": return ("le", v, u, -c)
  if op == ">": return ("le", v, u, -c - 1)
  if op == "=": return ("and", [cmp(u, "<=", c, v), cmp(u, ">=", c, v)])
  if op == "<>": return ("or", [cmp(u, "<", c, v), cmp(u, ">", c, v)])


def negate(f):
  """Push NOT to the leaves. NOT (u - v <= c) is v - u <= -c - 1."""
  if f[0] == "and": return ("or", [negate(g) for g in f[1]])
  if f[0] == "or": return ("and", [negate(g) for g in f[1]])
  if f[0] == "le": return ("le", f[2], f[1], -f[3] - 1)
  return ("atom", f[1], not f[2])


def theory(lits):
  """Whether a conjunction of literals has a solution."""
  global steps
  steps += len(lits)
  if steps > BUDGET:
    raise OutOfBudget
  atoms = {(f[1], f[2]) for f in lits if f[0] == "atom"}
  if any((name, not positive) in atoms for name, positive in atoms):
    return False
  # u - v <= c is an edge v -> u of weight c. The bounds have no solution
  # exactly when the graph has a negative cycle, which Bellman-Ford finds.
  edges = [(f[2], f[1], f[3]) for f in lits if f[0] == "le"]
  dist = {n: 0 for e in edges for n in e[:2]}
  for _ in range(len(dist)):
    changed = False
    for v, u, c in edges:
      if dist[v] + c < dist[u]:
        dist[u], changed = dist[v] + c, True
    if not changed:
      return True
  return not any(dist[v] + c < dist[u] for v, u, c in edges)


def collect(f, lits, ors):
  """Literals under ANDs go on the trail; ORs wait for a decision."""
  if f[0] == "and":
    for g in f[1]:
      collect(g, lits, ors)
  elif f[0] == "or":
    ors.append(f)
  else:
    lits.append(f)


def search(lits, ors):
  """DPLL(T): check the trail, then try each arm of the smallest open OR."""
  if not theory(lits):
    return False
  if not ors:
    return True
  smallest = min(ors, key=lambda o: len(o[1]))
  rest = [o for o in ors if o is not smallest]
  for arm in smallest[1]:
    lits2, ors2 = list(lits), list(rest)
    collect(arm, lits2, ors2)
    if search(lits2, ors2):
      return True
  return False


def satisfiable(f):
  lits, ors = [], []
  collect(f, lits, ors)
  return search(lits, ors)


def redundant(f, unsat, context, out):
  """A leaf matters only when its critical constraint holds: its AND
  siblings and its negated OR siblings, up to the root (Dillig, Dillig, and
  Aiken 2010). Under that constraint the leaf may be forced TRUE or FALSE."""
  if f[0] in ("and", "or"):
    for i, g in enumerate(f[1]):
      siblings = f[1][:i] + f[1][i + 1:]
      if f[0] == "or":
        siblings = [negate(s) for s in siblings]
      redundant(g, unsat, ("and", [context] + siblings), out)
  elif unsat(("and", [context, negate(f)])):
    out.append(show(f) + " is always TRUE")
  elif unsat(("and", [context, f])):
    out.append(show(f) + " is always FALSE")


def online(f, premises=()):
  global steps
  steps = 0
  unsat = lambda g: not satisfiable(("and", list(premises) + [g]))
  try:
    if unsat(f):
      return ["unsatisfiable"]
    if unsat(negate(f)):
      return ["valid"]
    out = ["satisfiable"]
    redundant(f, unsat, ("and", []), out)
    return out
  except OutOfBudget:
    return ["unknown"]


def show(f):
  if f[0] == "atom":
    return f[1] if f[2] else "NOT " + f[1]
  _, u, v, c = f
  if v == ZERO: return f"{u} <= {c}"
  if u == ZERO: return f"{v} >= {-c}"
  return f"{u} - {v} <= {c}"


if __name__ == "__main__":
  And = lambda *parts: ("and", list(parts))
  Or = lambda *parts: ("or", list(parts))
  p = ("atom", "p", True)
  examples = [
    ("x > 5 AND x < 3", And(cmp("x", ">", 5), cmp("x", "<", 3)), ()),
    ("x > 5 OR x <= 5", Or(cmp("x", ">", 5), cmp("x", "<=", 5)), ()),
    ("x > 5 AND x > 3", And(cmp("x", ">", 5), cmp("x", ">", 3)), ()),
    ("(x > 5 AND x < 3) OR id = 7",
     Or(And(cmp("x", ">", 5), cmp("x", "<", 3)), cmp("id", "=", 7)), ()),
    ("x < y AND y < z AND z < x",
     And(cmp("x", "<", 0, "y"), cmp("y", "<", 0, "z"), cmp("z", "<", 0, "x")), ()),
    ("p AND NOT p", And(p, negate(p)), ()),
    ("x < 0, with CHECK (x >= 0)", cmp("x", "<", 0), [cmp("x", ">=", 0)]),
  ]
  for text, f, premises in examples:
    print(f"{text:32} {'; '.join(online(f, premises))}")
