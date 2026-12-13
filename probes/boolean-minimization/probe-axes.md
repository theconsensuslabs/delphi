# Probe axes for predicate simplification

Seven axes describe a WHERE predicate, each independent of what any engine
implements. Each says where it comes from and the best procedure the
literature gives for it, so an engine's result can be read against what is
known to be decidable and at what cost. Axes or framings that are ours, and
not taken from a source, say so.

A probe gets one value on every axis. The probe set starts from one base,
`x > 5 AND x < 3` (unsatisfiable, one column against constants, two-valued,
top-level, width 2, no premises, 2 atoms), and varies one axis at a time,
with a few corner combinations on top.

## Reference implementations

delphi has two engines that decide each probe without data, so every
result table can show what is possible beside what each database did.

- `online` implements the best known procedure for each class in this file,
  all cheap enough to run inside a planner, in the Go package `reference/`.
  Work is counted in theory checks.
- `z3` asks the Z3 SMT solver the same questions. It decides more classes,
  but costs too much to run per query, so it marks what is decidable at all
  rather than what a planner should do.

| Procedure in `online` | Class it decides | Source |
|---|---|---|
| collect the literals under ANDs, check them once, branch on the shortest OR; on a conflict, learn its cause as a nogood and backjump past it | boolean structure (axis 4) | DPLL(T) ([Nieuwenhuis, Oliveras, and Tinelli 2006](https://homepage.cs.uiowa.edu/~tinelli/papers/NieOT-JACM-06.pdf)) with conflict-directed backjumping (Prosser 1993) and learning as in GRASP (Marques-Silva and Sakallah 1999); QuickXplain (Junker 2004) finds the cause |
| Bellman-Ford negative-cycle check, strict bounds tightened for integers | one column against constants, and differences between columns | [Cotton and Maler 2006](https://link.springer.com/doi/10.1007/11814948_19) |
| a `<>` against a constant is an excluded point, with no split; a `<>` between two columns splits into `<` or `>` only when the Bellman-Ford solution breaks it | `<>` | lazy splitting as in DPLL(T); each split can double the work, the source of the NP-hardness ([Rosenkrantz and Hunt 1980](https://www.vldb.org/dblp/db/conf/vldb/RosenkrantzH80.html)) |
| divide by the GCD of the coefficients and round the constant; an equality the GCD does not divide is unsatisfiable | integer tightening and divisibility, `2 * x = 3` | normalization and the GCD test of the Omega test ([Pugh 1991](https://www.cs.utexas.edu/%7Epingali/CS395T/2009fa/papers/omega.pdf)) |
| solve an equality for a unit-coefficient variable and substitute, then Fourier-Motzkin elimination with integer tightening | linear arithmetic past differences, `x + y = 1 AND x - y = 0` | equality elimination and the real shadow of the Omega test (Pugh 1991); Fourier-Motzkin in [Kroening and Strichman 2016](https://link.springer.com/10.1007/978-3-662-50497-0), chapter 5. Sound but not complete for integers: a contradiction only the dark shadow finds is missed |
| complementary atoms; function terms keyed by their text | booleans, opaque atoms, and functions with identical arguments | congruence closure ([Nelson and Oppen 1980](https://web.eecs.umich.edu/~weimerw/2011-6610/reading/nelson-oppen-congruence.pdf)), restricted to syntactically equal arguments |
| two equalities on one string term must agree, and each LIKE on it must match the value; `lower()` never returns an uppercase letter | string equality, `lower(s) = 'ABC'` | ours: one fact about the function's range added to congruence closure |
| any pattern with `c` in one of its literal runs implies `%c%`; prefixes that cannot both hold; a run of `%` is one `%`, and `%` alone matches every string | a sound fragment of LIKE containment | ours; [Petersen 2019](https://arxiv.org/pdf/1903.06195) for the general problem |
| give each leaf one formula for TRUE and one for FALSE, which an unknown leaf satisfies neither of. A strict operator is NULL when an operand is, and IS [NOT] TRUE, IS [NOT] DISTINCT FROM, and IS NULL are read from the two formulas | three-valued logic and null-tolerant operators (axis 3) | the translation to two-valued logic of [Guagliardo and Libkin 2017](https://www.pure.ed.ac.uk/ws/files/46755003/Guagliardo_Libkin_2017_A_Formal_Semantics.pdf) |
| a leaf whose term holds `CASE WHEN c THEN a ELSE b END` becomes `(c AND leaf(a)) OR (NOT c AND leaf(b))`; COALESCE is a CASE on `IS NOT NULL` | conditional terms (axis 4) | term if-then-else elimination, as Z3's `elim-term-ite` tactic does |
| evaluate a leaf with no columns, ordering two strings only when both are lowercase ASCII letters | ground leaves (axis 2) | constant folding; the string limit is ours, since collations order other strings differently |
| NOT NULL and CHECK from the setup's CREATE TABLE join the predicate as premises | declared constraints (axis 6) | semantic query optimization ([King 1981](https://www.vldb.org/dblp/db/conf/vldb/King81.html); [Chakravarthy, Grant, and Minker 1990](https://dblp1.uni-trier.de/rec/journals/tods/ChakravarthyGM90.html)) |
| test each leaf against its critical constraint: its AND siblings and the negations of its OR siblings, up to the root; a leaf a sibling bounds at least as tightly needs no check | redundant leaves (axis 1) | [Dillig, Dillig, and Aiken 2010](https://www.cs.utexas.edu/~isil/sas2010.pdf) |

On the 75 probes in `probes.sql` the
two engines agree on every verdict and every redundant leaf. On the 751
predicates in `harvested.sql`, taken from the engines' own simplifier tests,
every unsatisfiable, valid, and redundant-leaf verdict of either engine holds
on that script's data. The two differ there only where Z3 reasons over real
numbers and `online` treats a decimal as opaque, and in how a literal TRUE or
FALSE leaf is reported. Fourier-Motzkin is the one procedure there whose worst case is
exponential in a way that matters at query size; simplex ([Dutertre and de
Moura 2006](https://link.springer.com/doi/10.1007/11817963_11)) is what a
production engine would use for that class.

Cost shows on the scale axis. Unsatisfiable bounds over 128 atoms take one
theory check, because the search checks every literal of an AND together.
Finding the 127 implied bounds in `x > 1 AND ... AND x > 128` takes 130
checks, and the 128-way OR of primary-key equalities 384, since each leaf
costs about two checks on a formula no larger than the original. The
consensus predicate `(p AND q) OR (NOT p AND r) OR (q AND r)` takes 52.

## 1. Verdict: what the simplifier should conclude

| Value | Question | Example |
|---|---|---|
| Unsatisfiable | is the predicate false for every row? | `x > 5 AND x < 3` |
| Valid | is it true for every row? | `x > 5 OR x <= 5` on a NOT NULL column |
| Implied atom | does the rest imply one atom, so it can be dropped? | `x > 5 AND x > 3` |
| Equivalent and smaller | is there a shorter equivalent? | `(x = 1 AND p) OR (x = 1 AND q)` to `x = 1 AND (p OR q)` |
| Satisfiable | nothing to simplify: a control for the cost of planning | bounds and exclusions over x, y, z, and w, at each size on the scale axis |

Source: satisfiability, implication, and equivalence of conjunctive
comparison predicates are the three problems Guo, Sun, and Weiss study
([TODS 1996](https://discovery.fiu.edu/display/pub81671); the companion
paper in IEEE TKDE 8(4), 1996, covers `X op C`, `X op Y`, and `X op Y + C`
with `≠`). Validity is unsatisfiability of the negation, the standard
reduction in decision procedures
([Kroening and Strichman, 2nd ed., 2016](https://link.springer.com/10.1007/978-3-662-50497-0)).

Best known:
- Unsatisfiable, valid, implied atom: one satisfiability check each, by
  whatever procedure the atoms' theory needs (axis 2).
- Implied atom, over the whole predicate: ask, for each leaf, whether
  replacing it with true or false changes the predicate. That takes one
  solver call per leaf, each on a formula no larger than the original
  ([Dillig, Dillig, and Aiken, SAS 2010](https://www.cs.utexas.edu/~isil/sas2010.pdf)).
  It removes redundancy and does not minimize.
- Smallest equivalent: Σ2P-complete for OR-of-ANDs
  ([Umans, FOCS 1998](https://eccc.weizmann.ac.il/report/2009/107/download)),
  so exact minimization is not a goal any engine should hold itself to.
  Quine's consensus method finds every prime implicant without expanding to
  the full normal form ([Quine, American Mathematical Monthly 62, 1955](https://www.doi.org/10.2307/2307285)),
  which is exponential in the worst case.

## 2. Atom theory: what the atoms mean

The values follow the theories decision procedures are organized by
([Kroening and Strichman, 2016](https://link.springer.com/10.1007/978-3-662-50497-0):
propositional logic, equality and uninterpreted functions in chapter 4,
linear arithmetic in chapter 5). Mapping SQL atoms onto them is ours.

| Value | Example probe | Best known procedure | Cost |
|---|---|---|---|
| Propositional: atoms opaque | `p AND NOT p`; consensus `(p AND q) OR (NOT p AND r) OR (q AND r)` | DPLL and conflict-driven clause learning ([Nieuwenhuis, Oliveras, and Tinelli, JACM 2006](https://homepage.cs.uiowa.edu/~tinelli/papers/NieOT-JACM-06.pdf)) | NP-complete in general; fast on predicates of query size |
| One column against constants | `x > 5 AND x < 3`, `x IN (1, 2) AND x IN (3, 4)`, `x = 1 AND x <> 1` | intersect each column's intervals | polynomial, `<>` against constants included ([Rosenkrantz and Hunt, VLDB 1980](https://www.vldb.org/dblp/db/conf/vldb/RosenkrantzH80.html)) |
| One column, integer domain | `x > 1 AND x < 2` | the same, after tightening strict bounds (`x > 1` to `x >= 2`) | polynomial |
| Differences between columns | `x < y AND y < x`; `x < y AND y < z AND z < x`; `x <= y - 3 AND y <= x` | difference logic: a negative cycle in the constraint graph, found by Bellman-Ford ([Cotton and Maler, SAT 2006](https://link.springer.com/doi/10.1007/11814948_19)) | polynomial over reals and integers |
| Differences with `<>` between columns | `x <> y AND y <> z AND x <> z` with each column limited to two values | none efficient | NP-hard: it encodes graph coloring ([Rosenkrantz and Hunt 1980](https://www.vldb.org/dblp/db/conf/vldb/RosenkrantzH80.html); Guo, Sun, and Weiss, TKDE 1996, over integers) |
| Equality with uninterpreted functions | `x % 2 = 0 AND x % 2 = 1`; `lower(s) = 'a' AND lower(s) = 'b'` | congruence closure ([Nelson and Oppen, JACM 1980](https://web.eecs.umich.edu/~weimerw/2011-6610/reading/nelson-oppen-congruence.pdf)) | O(n log n); treats each function as opaque, so it sees `lower(s) = 'ABC'` is false only with a fact about the range of `lower()` |
| Linear arithmetic, reals | `x + 1 > 5 AND x < 3`; `x + y > 10 AND x < 2 AND y < 2` | simplex adapted for DPLL(T) ([Dutertre and de Moura, CAV 2006](https://link.springer.com/doi/10.1007/11817963_11)) | polynomial in theory, simplex in practice |
| Linear arithmetic, integers | `2 * x = 3`; `x + y = 1 AND x - y = 0` | the Omega test ([Pugh, Supercomputing 1991](https://www.cs.utexas.edu/%7Epingali/CS395T/2009fa/papers/omega.pdf)) | NP-complete; exponential worst case, low-order polynomial on the common cases Pugh reports |
| Ground: no columns | `'12' = '13'`; `1 IS NULL`; `TRUE <> FALSE` | evaluate it | linear in the leaf's size; ordering strings depends on the collation |
| Strings and LIKE | `s LIKE '%123%' AND NOT s LIKE '%12%'`; `s LIKE 'a%' AND s LIKE 'b%'` | patterns as automata; Petersen classifies the complexity of LIKE nonemptiness and equivalence ([arXiv 2019](https://arxiv.org/pdf/1903.06195)) | partial: some of Petersen's bounds are open, and containment between LIKE patterns has no direct result we found |

Correction to the outline's framing: integers make satisfiability NP-hard
only in the `X op Y` and `X op Y + C` classes with `≠`. One column against
constants stays polynomial over integers, so `x > 1 AND x < 2` is an easy
probe that tests whether an engine tightens bounds, and not a hard case.

## 3. Truth values: whether atoms can be unknown

| Value | Example |
|---|---|
| Two-valued: NOT NULL columns | `x > 5 OR x <= 5` is valid |
| Three-valued: nullable columns | the same predicate is unknown when `x` is NULL, so not valid |
| Null-tolerant operators | `x IS DISTINCT FROM 5`, `(x > 5) IS NOT TRUE`, and `(x + y) IS NULL` are TRUE or FALSE on every row, so `x > 5 OR (x > 5) IS NOT TRUE` is valid on a nullable column |

Source: SQL conditions in the select-from-where fragment with subqueries
and set operations can be evaluated under two-valued logic after a
translation ([Guagliardo and Libkin, PVLDB 2017](https://www.pure.ed.ac.uk/ws/files/46755003/Guagliardo_Libkin_2017_A_Formal_Semantics.pdf)).

Best known: translate to two-valued logic, then use the procedure for the
atoms' theory. The translation gives each condition a formula for TRUE and one
for FALSE, which is what lets the null-tolerant operators read them: `c IS NOT
TRUE` is the negation of c's TRUE formula, and `a IS NOT DISTINCT FROM b` is
"both NULL, or neither NULL and equal". This axis is where a simplifier can return a wrong answer
rather than miss a rewrite, so probes on this axis rely on `result` assertions more
than on rows read.

## 4. Structure: how far the opportunity sits from the given form

| Value | Example |
|---|---|
| In the top-level AND | `x > 5 AND x < 3` |
| Inside one OR arm | `(x > 5 AND x < 3) OR id = 7` |
| Visible only after distributing | `(x = 1 OR x = 2) AND (x = 3 OR x = 4)` |
| Needs a case split | `(x = 1 OR y = 1) AND (x = 1 OR y <> 1) AND x <> 1` |
| Inside a conditional term | `CASE WHEN x > 5 THEN x ELSE 5 END < 3`; `COALESCE(n, 5) < 3 AND n > 5` |

The four values are ours. What grounds them: converting to OR-of-ANDs can
grow a formula exponentially, while Tseitin's encoding gives a linear-size
equisatisfiable AND-of-ORs by naming each subformula
([Tseitin 1968](https://yurichev.com/mirrors/SAT/Tseitin/Tseitin1968_en.pdf)),
and DPLL(T) handles any boolean structure over theory atoms directly
([Nieuwenhuis, Oliveras, and Tinelli 2006](https://homepage.cs.uiowa.edu/~tinelli/papers/NieOT-JACM-06.pdf)).
A CASE or COALESCE inside a term hides boolean structure in the term itself;
lifting it out, as SMT solvers eliminate term if-then-else, turns it into the
ORs DPLL(T) already handles, at the cost of one copy of the leaf per branch.

Best known: DPLL(T) makes the structure axis disappear for the
unsatisfiable, valid, and implied verdicts: a contradiction under an OR or after a
case split costs the same search as one at the top level, up to the
worst-case exponent.

## 5. Width: how many atoms must be considered together

| Value | Example |
|---|---|
| 2 | `x > 5 AND x < 3` |
| 3 | `x < y AND y < z AND z < x` |
| k | a cycle of k columns |

Source: resolution width, the largest clause in a refutation. Ben-Sasson and
Wigderson relate width to proof size, and a refutation of width w can be
found by searching all clauses up to that width, in time n to the O(w)
([JACM 48(2), 2001](https://cris.huji.ac.il/en/publications/short-proofs-are-narrow-resolution-made-simple/)).
Reading a pairwise contradiction check in an engine as a width-2 procedure
is our mapping.

Best known: the theory procedures in axis 2 have no width limit within their
theory (Bellman-Ford finds a cycle of any length), so width matters only for
engines built from pairwise rules.

## 6. Premises: facts beyond the predicate

| Value | Example |
|---|---|
| None | `x > 5 AND x < 3` |
| Declared constraints | `CHECK (x >= 0)` with `x < 0`; NOT NULL with `x IS NULL` |

Source: semantic query optimization, which uses integrity constraints to
rewrite queries ([King, VLDB 1981](https://www.vldb.org/dblp/db/conf/vldb/King81.html);
[Chakravarthy, Grant, and Minker, TODS 1990](https://dblp1.uni-trier.de/rec/journals/tods/ChakravarthyGM90.html),
whose residue method attaches the parts of constraints relevant to a query).

Best known: add the relevant constraints as extra conjuncts, then decide as
in axes 1 and 2.

## 7. Scale: how many atoms

Values: 2, 8, 32, and 128 atoms of the same shape. The axis is ours. It
finds where an engine's cost grows faster than the predicate, such as a
pairwise check that is quadratic in the number of atoms. The cost bounds in
axis 1 are the reference: redundancy removal is a linear number of solver
calls (Dillig, Dillig, and Aiken), while exact minimization is Σ2P-complete
(Umans).

## Composed probes

`probes.sql` changes one axis at a time, which shows whether an engine has
each rule but not whether its rules compose. A rule-based simplifier
matches each rule against the predicate as written, so an opportunity that
another rewrite or a surrounding context has to expose first can go unseen.
`composed.sql` takes eleven seeds from `probes.sql` (nine contradictions,
an implied atom, and a valid OR) and changes five axes at once:

| Axis | Values |
|---|---|
| Seed | bounds, int-bounds, in, bounds-ne, diff, euf, lin-int, like, prop, implied, valid |
| Form | top; beside `AND y >= 0`; beside `OR id = 7`; written as NOT of its negation; each atom ORed with `id = 7`, so the arm shows only after factoring |
| Nulls | `x`, or the nullable `n` in its place |
| Premise | none, or the second atom ORed with `length(s) > 5`, which only CHECK (length(s) <= 5) rules out |
| Depth | the rewrites the first atom needs before the seed shows: none; alias (`x` moved to `w` with `x = w`); then fold (`w` becomes `w + 0`); then flip (`w > 5` becomes `NOT (w <= 5)`) |

Every pair of values from two axes appears in at least one probe: a
pairwise covering array ([Cohen, Dalal, Fredman, and Patton, IEEE TSE
1997](https://doi.org/10.1109/32.605761)), chosen greedily, which gives 54
probes where the full product would give 880. Pairs are the target because
most failures in field studies need no more than two factors to interact
([Kuhn, Wallace, and Gallo, IEEE TSE 2004](https://doi.org/10.1109/TSE.2004.24)).
A context can change the verdict (a valid OR on a nullable column is no
longer valid), so Z3 labels each probe's verdict rather than the seed.

Results of running the probes on twelve engines are in
[`README.md`](../../README.md).

## Caveats

- The outline cites Guo, Sun, and Weiss TODS 1996 for NP-hardness of
  `X op Y + C` over integers. The search found that statement in the
  abstract of their companion TKDE 1996 paper; check which paper carries
  the theorem before the article cites it.
- Most citations here were checked against bibliographic records and
  abstracts, not full texts. The Tseitin linear-size claim comes from
  secondary summaries.
