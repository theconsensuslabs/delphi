"""Classical rewriting with a full theory solver, and no search.

The atoms under the top-level ANDs are facts. A theory solver (whole
numbers, Bellman-Ford) decides whether the facts can all hold. Each OR is
then simplified against the facts, over and over until nothing changes:

- drop an arm that conflicts with the facts,
- drop the whole OR if one arm already follows from the facts,
- if exactly one arm is left, that arm must hold: its atoms become facts
  (SAT solvers call this unit propagation).

It never guesses an arm. When every OR keeps two or more arms, it stops and
keeps the filter, even if every combination of arms would fail. Finding that
takes a case split, which dpllt_walkthrough.py does.

Postgres does a weaker version: predicate_refuted_by compares clauses two at
a time, atoms only on the same column, and numbers as real, not whole.

    python3 classical_rewrite.py "SELECT * FROM t WHERE x > 5 AND (x < 3 OR y = 1)"
"""
import re
import sys

# A predicate is an atom (column, op, int-or-column) or ("and"|"or", [children]).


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
    s = f" {n[0].upper()} ".join(show(k, False) for k in n[1])
    return s if top else f"({s})"


def split(n):
    """The atoms under ANDs, and the ORs met."""
    if is_atom(n):
        return [n], []
    if n[0] == "or":
        return [], [n]
    atoms, ors = [], []
    for k in n[1]:
        a, o = split(k)
        atoms, ors = atoms + a, ors + o
    return atoms, ors


def factor(n):
    """(A AND B) OR (A AND C) becomes A AND (B OR C)."""
    if is_atom(n):
        return n
    kids = [factor(k) for k in n[1]]
    if n[0] == "or":
        arms = [k[1] if not is_atom(k) and k[0] == "and" else [k] for k in kids]
        common = [c for c in arms[0] if all(c in a for a in arms[1:])]
        if common:
            rest = [[c for c in a if c not in common] for a in arms]
            if any(not r for r in rest):  # A OR (A AND B) is A
                return common[0] if len(common) == 1 else ("and", common)
            ors = ("or", [r[0] if len(r) == 1 else ("and", r) for r in rest])
            return ("and", common + [ors])
    if n[0] == "and":
        kids = [c for k in kids for c in (k[1] if not is_atom(k) and k[0] == "and" else [k])]
    return (n[0], kids)


def negate(n):
    if is_atom(n):
        col, op, rhs = n
        if op == "=":
            return ("or", [(col, "<", rhs), (col, ">", rhs)])
        return (col, {"<": ">=", "<=": ">", ">": "<=", ">=": "<"}[op], rhs)
    return ("or" if n[0] == "and" else "and", [negate(k) for k in n[1]])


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


def conflict(atoms):
    """A smallest set of the atoms that can't all hold, as text."""
    core = list(atoms)
    for a in list(core):
        without = [b for b in core if b is not a]
        if solve(without) is None:
            core = without
    return " AND ".join(show(a) for a in core)


def follows(facts, atom):
    """Whether the facts force the atom: the facts plus each way the atom
    could be false can't hold."""
    col, op, rhs = atom
    opposite = {"<": [">="], "<=": [">"], "=": ["<", ">"], ">=": ["<"], ">": ["<="]}[op]
    return all(solve(facts + [(col, o, rhs)]) is None for o in opposite)


# ---- simplify


def simplify(pred):
    """Returns None if the predicate is always false, else the simplified
    predicate."""
    facts, ors = split(pred)
    shown = None
    changed = True
    while changed:
        changed = False
        model = solve(facts)
        if model is None:
            print(f"  facts: {conflict(facts)} can't all hold")
            return None
        if facts != shown:
            shown = list(facts)
            print(f"  facts: {', '.join(show(a) for a in facts) or 'none'}"
                  + (f"   e.g. {', '.join(f'{k}={v}' for k, v in model.items())}" if model else ""))
        for o in list(ors):
            live = []
            for arm in o[1]:
                atoms, _ = split(arm)
                if solve(facts + atoms) is None:
                    print(f"    {show(o, False)}: drop {show(arm)}, since {conflict(facts + atoms)} can't all hold")
                else:
                    live.append(arm)
            ors.remove(o)
            if not live:
                print("    no arm left")
                return None
            done = [a for a in live if not split(a)[1] and all(follows(facts, b) for b in split(a)[0])]
            if done:
                print(f"    {show(o, False)}: {show(done[0])} already follows from the facts, drop the OR")
                changed = True
            elif len(live) == 1:
                atoms, nested = split(live[0])
                print(f"    {show(o, False)}: only {show(live[0])} is left, so it must hold")
                facts, ors = facts + atoms, ors + nested
                changed = True
                break  # recheck the facts before going on
            else:
                ors.append(("or", live) if len(live) < len(o[1]) else o)
                changed |= len(live) < len(o[1])
    for a in list(facts):
        rest = [b for b in facts if b is not a]
        if rest and follows(rest, a):
            print(f"    {show(a)} follows from the other facts, drop it")
            facts = rest
    if ors:
        print("  Each OR left has two or more arms, and nothing more follows without a case split.")
    result = facts + ors
    return result[0] if len(result) == 1 else ("and", result)


def main(query):
    pred = parse(query)
    print(f"predicate: {show(pred)}")
    if factor(pred) != pred:
        pred = factor(pred)
        print(f"factor:    {show(pred)}")
    print("\nCan it be true?")
    result = simplify(pred)
    if result is None:
        print("=> ALWAYS FALSE: the query returns no rows")
        return
    if result == ("and", []):
        print("=> ALWAYS TRUE: drop the filter")
        return
    print(f"\nCan it be false? Simplify NOT predicate the same way: {show(negate(pred))}")
    if simplify(negate(pred)) is None:
        print("=> ALWAYS TRUE: drop the filter")
        return
    print(f"=> keep the filter: {show(result)}")


if __name__ == "__main__":
    main(" ".join(sys.argv[1:]))
