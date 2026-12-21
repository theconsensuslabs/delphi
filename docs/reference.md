# Reference Solver (`online` and `z3`)

Back to [README](../README.md).


`online` decides a predicate in three stages, and reads no data: it
translates the predicate into literals, decides a verdict, and then, on a
satisfiable predicate, searches for leaves it can drop. `z3`
(`python/oracle.py`) asks the same questions of the same translation, which
is how the Reference (online) against Z3 row of each results table grades
`online`.

**Translation.** `python/translate.py` parses the predicate with sqlglot
into AND and OR groups over literals, in negation normal form. A literal is
one of:

- A linear comparison over the integers, `k1*v1 + ... + kn*vn op c`, which
  covers a bound on one column, a difference between two columns, and wider
  sums.
- A string equality, a LIKE, or an IN list of integer constants.
- An opaque atom, such as a boolean column or `x IS NULL`, which
  contradicts only the same atom negated.

A function term such as `x % 2` becomes a variable keyed by the term's text, with
each argument named by the one variable or constant it equals, so equal
terms share a variable (congruence closure, Nelson and Oppen 1980). For
NULL, the translator writes one formula for "the predicate is TRUE" and
another for "the predicate is FALSE" (Guagliardo and Libkin 2017). A
comparison on a nullable column carries the guard `n IS NOT NULL`, and CASE
and COALESCE become ORs of guarded arms. From the setup's CREATE TABLE
statements, NOT NULL makes `c IS NULL` false and `CHECK (p)` says p is not
FALSE. Both join every question as premises (King 1981; Chakravarthy,
Grant, and Minker 1990).

**Verdict.** The predicate is unsatisfiable when it contradicts the
premises, so the best plan reads nothing, and valid when the predicate's
negation does, so the best plan drops the filter. `online` asks both with
DPLL(T) (Ganzinger, Hagen, Nieuwenhuis, Oliveras, and Tinelli 2004;
Nieuwenhuis, Oliveras, and Tinelli 2006). The search puts the
literals under ANDs onto a trail, checks them, and then picks an arm of the
first open OR. When a check fails, QuickXplain (Junker 2004) finds the
earlier decisions the failure needs. They become a nogood that no later
branch repeats, and the search backjumps past the deepest of them (Prosser
1993; Marques-Silva and Sakallah 1999).

Each check runs the theories in this order:

1. Opaque atoms: an atom and the same atom negated fail together.
2. Strings: equalities, and a sound fragment of LIKE containment.
3. Finite domains: the IN lists on a column are intersected, the values NOT
   IN and the column's bounds exclude are removed, and each value left is
   tried for the column with the fewest.
4. Linear arithmetic. Each comparison is divided by the GCD of the
   comparison's coefficients, and the constant is rounded, which is how `2 * x = 3` and
   `x > 1 AND x < 2` fail (Pugh 1991). Differences go to Bellman-Ford,
   which finds a negative cycle or else a solution (Bellman 1958; Cotton
   and Maler 2006). A `<>` is checked against that solution and split into
   `<` or `>` only when the solution breaks it. Wider sums go to the Omega
   test's equality elimination and then the Fourier-Motzkin real shadow
   (Pugh 1991; Dantzig and Eaves 1973), which can miss a contradiction over
   the integers but never reports one that is not there.
5. Theory combination: each theory reports which terms equal a constant or
   each other, congruence and evaluation turn those into facts about
   function terms, and the check runs again with the new facts (Nelson and
   Oppen 1979).

While the trail holds only bounds against constants and opaque atoms,
`online` keeps each column's range as literals join and an undo log takes
them back, so a decision costs a check of the literals it adds, not of the
whole trail.

**Redundant leaves.** A leaf's critical constraint is the leaf's AND
siblings and the negations of the leaf's OR siblings, up to the root. A
leaf can become TRUE when the critical constraint implies it, and FALSE
when the critical constraint contradicts it (Dillig, Dillig, and Aiken
2010). Each test is one more unsatisfiability question. A leaf that a
sibling bound already implies is settled without building the constraint,
and a flat group of bounds tests the group's leaves by halving instead of once per
leaf.

**Limits.** A call may examine at most 1,000,000 literals (`Budget` in
`reference/reference.go`), counting every literal a check reads and every
OR arm the search tries. A predicate may hold at most 65,536 distinct terms
and atoms (`MaxTerms`), theory combination skips difference bounds over
more than 256 variables (`MaxCombinedVariables`), and the search nests at
most 8,192 deep. `online` sizes one arena from the budget when it starts
and allocates nothing per call.

When the budget or a cap stops the search, `online` asks the same
questions again without case splits, under a separate budget. That
pass is the procedure of classical rewriting (`python/classical_rewrite.py`):
it drops each OR arm that contradicts what the rest of the predicate
asserts, closes an OR with an arm the rest implies, and puts an OR left
with one arm on the trail as if it were a literal. Where it would have to
split, it gives up on that question. The pass's work grows polynomially with the
predicate, so it can answer where the search's case splits ran out. The
answer keeps that pass's verdict when the search reached none, and that
pass's redundant leaves when they outnumber the ones the search found
before it stopped. A search that finishes proves everything the pass
without splits proves, so the pass runs only when the search stops. With
no verdict from either, `online` prints `unknown`, any leaves kept, and
what stopped the search. The results tables grade a stopped search 🛑,
and also a call that skipped theory combination.
