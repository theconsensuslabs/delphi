"""DPLL(T): the chosen atoms sit on a trail, and a theory solver checks
whether the trail can all be true. Before each guess, unit propagation
drops every OR arm that conflicts with the trail and puts a lone surviving
arm on the trail. Only then does the search guess an arm of the next OR. A
conflict blames the guesses that led to it, and a guess that is not to blame
skips its other arms, since they would fail the same way (backjumping).

Propagation uses the theory solver both ways: an arm the trail makes false
is dropped, and an OR with an arm the trail makes true is already satisfied.

It asks whether the predicate can be true (if not, it is always false) and
whether it can be false (if not, it is always true). Then it tries each atom
as TRUE and as FALSE, and keeps a replacement when the predicate stays
equivalent (the redundant-atom test of Dillig, Dillig, and Aiken 2010).

    python3 dpllt_walkthrough.py "SELECT * FROM t WHERE x > 5 AND (x < 3 OR y = 1)"
"""
import re
import sys

# A predicate is an atom (column, op, int-or-column) or ("and"|"or", [children]).
TRUE, FALSE = ("and", []), ("or", [])


def parse(query):
    text = re.split(r"(?i)\bwhere\b", query)[-1].strip().rstrip(";")
    toks = re.findall(r"<=|>=|<>|!=|[<>=(),]|-?\d+|\w+", text)
    pos = 0

    def peek():
        return toks[pos].upper() if pos < len(toks) else ""

    def take():
        nonlocal pos
        pos += 1
        return toks[pos - 1]

    def expr(kind="OR"):
        sub = (lambda: expr("AND")) if kind == "OR" else atom
        kids = [sub()]
        while peek() == kind:
            take()
            kids.append(sub())
        return kids[0] if len(kids) == 1 else (kind.lower(), kids)

    def atom():
        if peek() == "(":
            take()
            e = expr()
            take()
            return e
        col = take()
        if peek() in ("IN", "NOT"):  # x IN (1, 2) is an OR of =, NOT IN an AND of <>
            negated = take().upper() == "NOT"
            if negated:
                take()
            take()
            values = []
            while peek() != ")":
                t = take()
                if t != ",":
                    values.append(int(t) if t.lstrip("-").isdigit() else t)
            take()
            if negated:
                parts = [("or", [(col, "<", v), (col, ">", v)]) for v in values]
            else:
                parts = [(col, "=", v) for v in values]
            return parts[0] if len(parts) == 1 else ("and" if negated else "or", parts)
        op, rhs = take(), take()
        rhs = int(rhs) if rhs.lstrip("-").isdigit() else rhs
        if op in ("<>", "!="):
            return ("or", [(col, "<", rhs), (col, ">", rhs)])
        return (col, op, rhs)

    return expr()


def is_atom(n):
    return len(n) == 3


def show(n, top=True):
    if is_atom(n):
        return f"{n[0]} {n[1]} {n[2]}"
    if not n[1]:
        return "TRUE" if n[0] == "and" else "FALSE"
    s = f" {n[0].upper()} ".join(show(k, False) for k in n[1])
    return s if top else f"({s})"


def negate(n):
    if is_atom(n):
        col, op, rhs = n
        if op == "=":
            return ("or", [(col, "<", rhs), (col, ">", rhs)])
        return (col, {"<": ">=", "<=": ">", ">": "<=", ">=": "<"}[op], rhs)
    return ("or" if n[0] == "and" else "and", [negate(k) for k in n[1]])


def fold(n):
    """Remove TRUE and FALSE, and merge an AND inside an AND (OR in OR)."""
    if is_atom(n):
        return n
    unit, zero = (TRUE, FALSE) if n[0] == "and" else (FALSE, TRUE)
    kids = []
    for k in map(fold, n[1]):
        if k == zero:
            return zero
        if k != unit:
            kids += k[1] if not is_atom(k) and k[0] == n[0] else [k]
    return kids[0] if len(kids) == 1 else (n[0], kids)


# ---- theory: whole numbers, compared with constants or with each other


def solve(atoms):
    """Each atom becomes 'u - v <= c'. Bellman-Ford either finds values for
    every column or finds constraints that add up to 0 <= negative.
    Returns the values, or None."""
    edges = []
    for x, op, y in atoms:
        v, c = (y, 0) if isinstance(y, str) else ("0", y)
        edges += {"<=": [(x, v, c)], "<": [(x, v, c - 1)], ">=": [(v, x, -c)],
                  ">": [(v, x, -c - 1)], "=": [(x, v, c), (v, x, -c)]}[op]
    dist = {n: 0 for u, v, _ in edges for n in (u, v)} | {"0": 0}
    for _ in range(len(dist)):
        changed = False
        for u, v, c in edges:
            if dist[v] + c < dist[u]:
                dist[u], changed = dist[v] + c, True
        if not changed:
            return {n: d - dist["0"] for n, d in sorted(dist.items()) if n != "0"}
    return None


def explain(entries):
    """Drop (atom, tag) entries while the rest still conflict."""
    core = list(entries)
    for e in list(core):
        without = [f for f in core if f is not e]
        if solve([a for a, _ in without]) is None:
            core = without
    return core


def follows(trail, atom):
    """Whether the trail forces the atom: each way the atom could be false
    conflicts with the trail."""
    col, op, rhs = atom
    opposite = {"<": [">="], "<=": [">"], "=": ["<", ">"], ">=": ["<"], ">": ["<="]}[op]
    return all(solve([a for a, _ in trail] + [(col, o, rhs)]) is None for o in opposite)


# ---- search


def expand(n, tag):
    """The atoms under ANDs as (atom, tag), and the ORs met as
    (OR, arms, tag). A tag is the set of guesses something depends on."""
    if is_atom(n):
        return [(n, tag)], []
    if n[0] == "or":
        return [], [(n, list(n[1]), tag)]
    atoms, ors = [], []
    for k in n[1]:
        a, o = expand(k, tag)
        atoms, ors = atoms + a, ors + o
    return atoms, ors


def names(tags):
    return ", ".join(sorted(tags)) or "nothing"


class Search:
    def __init__(self, verbose=True):
        self.names, self.verbose = {}, verbose

    def log(self, line):
        if self.verbose:
            print(line)

    def name(self, o):
        return self.names.setdefault(id(o), f"OR{len(self.names) + 1}")

    def satisfiable(self, pred):
        atoms, ors = expand(pred, frozenset())
        return self.search(ors, atoms, "  ") is None

    def search(self, pending, trail, pad):
        """Returns None if some choice of arms works, else the guesses to blame."""
        before = len(trail)
        model = solve([a for a, _ in trail])
        if model is None:
            core = explain(trail)
            blame = set().union(*(t for _, t in core))
            self.log(f"{pad}conflict: {' AND '.join(show(a) for a, _ in core)} can't all hold,"
                     f" blame {names(blame)}")
            return blame
        values = ", ".join(f"{k}={v}" for k, v in model.items())
        self.log(f"{pad}ok: {', '.join(show(a) for a, _ in trail) or 'nothing yet'}"
                 + (f"   e.g. {values}" if values else ""))
        pending, trail, blame = self.propagate(pending, trail, pad)
        if blame is not None:
            return blame
        if not pending:
            if len(trail) == before:
                return None
            model = solve([a for a, _ in trail])
            self.log(f"{pad}ok: {', '.join(show(a) for a, _ in trail)}   e.g. "
                     + ", ".join(f"{k}={v}" for k, v in model.items()))
            return None
        (o, arms, tag), rest = pending[0], pending[1:]
        name = self.name(o)
        blamed = set()
        for arm in arms:
            self.log(f"{pad}{name}: guess {show(arm)}")
            atoms, ors = expand(arm, frozenset({name}))
            blame = self.search(rest + ors, trail + atoms, pad + "  ")
            if blame is None:
                return None
            if name not in blame:
                self.log(f"{pad}{name} is not to blame, so its other arms can't help: jump back")
                return blame
            blamed |= blame - {name}
        blamed |= tag
        self.log(f"{pad}{name}: no arm left, blame {names(blamed)}")
        return blamed

    def propagate(self, pending, trail, pad):
        """Unit propagation. Returns (pending, trail, None), or a blame set
        as the third item when some OR has no arm left."""
        changed = True
        while changed:
            changed = False
            kept = []
            for i, (o, arms, tag) in enumerate(pending):
                name, live, why = self.name(o), [], set(tag)
                for arm in arms:
                    test = trail + expand(arm, frozenset())[0]
                    if solve([a for a, _ in test]) is None:
                        core = explain(test)
                        why = why.union(*(t for _, t in core))
                        self.log(f"{pad}{name}: drop {show(arm)}, since"
                                 f" {' AND '.join(show(a) for a, _ in core)} can't all hold")
                    else:
                        live.append(arm)
                if not live:
                    self.log(f"{pad}{name}: no arm left, blame {names(why)}")
                    return pending, trail, why
                done = [a for a in live if not expand(a, None)[1]
                        and all(follows(trail, b) for b, _ in expand(a, None)[0])]
                if done:
                    self.log(f"{pad}{name}: {show(done[0])} already follows from the trail, so the OR holds")
                    pending = kept + pending[i + 1:]
                    changed = True
                    break
                if len(live) == 1:
                    self.log(f"{pad}{name}: only {show(live[0])} is left, so it must hold")
                    atoms, ors = expand(live[0], frozenset(why))
                    trail = trail + atoms
                    pending = kept + pending[i + 1:] + ors
                    changed = True
                    break
                kept.append((o, live, frozenset(why)))
            else:
                pending = kept
        return pending, trail, None


# ---- simplify


def leaves(n):
    if is_atom(n):
        return [n]
    return [a for k in n[1] for a in leaves(k)]


def replace(n, i, value):
    """n with the i-th atom (counting from 0, left to right) set to value."""
    def go(n):
        nonlocal i
        if is_atom(n):
            i -= 1
            return value if i == -1 else n
        return (n[0], [go(k) for k in n[1]])
    return go(n)


def equivalent(a, b):
    return (not Search(verbose=False).satisfiable(("and", [a, negate(b)]))
            and not Search(verbose=False).satisfiable(("and", [b, negate(a)])))


def main(query):
    pred = fold(parse(query))
    print(f"predicate: {show(pred)}")
    print("\nCan it be true?")
    if not Search().satisfiable(pred):
        print("=> ALWAYS FALSE: the query returns no rows")
        return
    print(f"\nCan it be false? Search NOT predicate: {show(negate(pred))}")
    if not Search().satisfiable(negate(pred)):
        print("=> ALWAYS TRUE: drop the filter")
        return
    print("\nTry each atom [in brackets] as TRUE and as FALSE. Keep a change that leaves the predicate equivalent:")
    i, shown = 0, set()
    while i < len(leaves(pred)):
        col, op, rhs = leaves(pred)[i]
        marked = show(replace(pred, i, ("[" + col, op, f"{rhs}]")))
        for value in (TRUE, FALSE):
            candidate = fold(replace(pred, i, value))
            if equivalent(pred, candidate):
                print(f"  {marked}\n      as {show(value)}: {show(candidate)}")
                pred, i = candidate, 0  # an atom needed before may not be now
                break
        else:
            if marked not in shown:
                print(f"  {marked}\n      needed")
                shown.add(marked)
            i += 1
    print(f"=> keep the filter: {show(pred)}")


if __name__ == "__main__":
    main(" ".join(sys.argv[1:]))
