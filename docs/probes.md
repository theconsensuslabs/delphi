# Boolean Minimization Probes

Back to [README](../README.md).


Each probe is `SELECT count(*) FROM t WHERE <predicate>` over 10,000 rows,
where the predicate can be simplified: it is false on every row, true on
every row, or has a leaf the rest implies. A planner that notices plans no
scan, no filter, or a filter without that leaf. Every probe also asserts the
right count, computed from how the rows are defined and not by any engine,
so a simplification that changes the answer fails.

The probes test query rewriting along seven axes. Each axis is a property
of the predicate, and each one is there because a rewriter can handle one
value of it and miss another, whatever technique the rewriter uses: rules
that match patterns, per-column ranges, or a solver. An axis earns a place
by changing some rewriter's result while the others stay fixed, and the
table at the end of this section shows each one doing that.
`probes/boolean-minimization/probes.sql` starts from `x > 5 AND x < 3` and
changes one axis at a time. Each axis value names the paper that decides it,
where one exists, and References at the end gives the full entries.

**What the predicate says**

- **Theory:** the mechanism a rewriter needs to combine the atoms. Each
  value is a fragment of a logical theory that engines implement
  separately, and each is there because some engine in the results has it without
  the value beside it.
  - Syntax: `ground` (no columns, so evaluating it decides it), `duplicate`
    (the same atom twice), `complement` (`p AND NOT p`), and `reflexive`
    (`n <> n`).
  - `prop`: propositional reasoning over several atoms, such as absorption
    and consensus.
  - `substitution`: from `t = c`, put `c` in place of `t` in the other atoms
    and fold (`x = 1 AND x <> 1`, `x = 3 AND x % 2 = 0`). MySQL and MariaDB
    catch every probe of this kind on a plain table and none of the
    `interval` ones.
  - `column-equality`: `x = y` lets facts about one column apply to the other
    (`x = y AND x % 2 = 0 AND y % 2 = 1`), which congruence closure decides
    (Nelson and Oppen 1980).
  - One column against constants: `interval` (a low and high bound per
    column, `x > 5 AND x < 3`), `set` (intersecting IN lists), and
    `integer` (`x > 1 AND x < 2`, unsatisfiable over the integers only).
    Conjunctions of `x op c` and `x op y + c` are decided in polynomial time
    unless `<>` relates two columns, and then they are NP-hard (Rosenkrantz
    and Hunt 1980).
    Guo, Sun, and Weiss decide `x op c` and `x op y` (1996a) and then
    `x op y + c` (1996b) efficiently over the reals and treat the integer
    domain separately. `set-distinct` adds `<>`
    between columns over IN lists, which needs a case split.
  - Differences between columns: `chain`, where a constant bound can be
    pushed along `x > y` (`x > y AND y > 5 AND x < 3`), and `cycle`, where
    no constant anchors the comparisons (`x < y AND y < z AND z < x`). A
    cycle is a negative cycle, which Bellman's (1958) shortest-path method
    finds.
  - `linear` and `linear-int`: sums over several columns, by Fourier-Motzkin
    elimination over the reals (Dantzig and Eaves 1973) and the Omega test
    over the integers (Pugh 1991).
  - Strings: `like-prefix` (`s LIKE '1%'` as a range on `s`) and
    `like-contain` (substrings between patterns).
  - `function`: what a function can return, such as `lower(s)` never
    holding an uppercase letter. No paper decides LIKE containment or the
    range of a function.

  No probe yet needs congruence between two function terms
  (`x = y AND x % 2 <> y % 2`) or theories exchanging equalities between
  columns (Nelson and Oppen 1979). Every probe with a function term has a
  constant beside it, so `substitution` decides it. `composed.sql` names
  each seed by these values, with `term-substitution` for
  `x % 2 = 0 AND x % 2 = 1`.
- **Width:** how many atoms the conclusion needs together
  (`x < y AND y < z AND z < x`). A rewriter that compares atoms two at a
  time catches width 2 and misses width 3, where a closure such as a
  shortest-path check catches both (Rosenkrantz and Hunt 1980).

**Where it sits**

- **Form:** the top-level AND, an OR arm, visible only after distributing,
  a case split, or inside CASE or COALESCE
  (`(x > 5 AND x < 3) OR id = 7`). A rewriter that finds a contradiction
  among top-level conjuncts has to look through the boolean structure to
  find the same one anywhere else.

**What is known besides the predicate**

- **Nulls:** NOT NULL columns, a nullable column, NULL literals, or
  operators that are never unknown (`n > 5 OR n <= 5`). A rewrite that is
  sound in two-valued logic can be wrong in SQL's three-valued logic, so a
  rewriter either models NULL or skips nullable columns. Guagliardo and
  Libkin (2017) translate three-valued conditions into two-valued logic, one
  formula for TRUE and one for FALSE.
- **Premise:** none, NOT NULL, or a CHECK constraint (`x < 0` under
  `CHECK (x >= 0)`). The fact that settles the predicate comes from the
  schema, not the query, which is semantic query optimization (King 1981;
  Chakravarthy, Grant, and Minker 1990).

**What the rewrite produces**

- **Verdict:** unsatisfiable (plan nothing), valid (drop the filter), an
  implied leaf or a smaller equivalent (drop leaves), or satisfiable with
  nothing to drop, as a control. The three outputs differ: a rewriter that
  notices an empty range need not notice a full one, and one that proves
  contradictions need not drop implied leaves. Implication between
  comparisons is the problem Guo, Sun, and Weiss (1996a) solve, and finding
  every leaf the rest of a formula makes redundant is the simplification of
  Dillig, Dillig, and Aiken (2010). `(p AND q) OR (NOT p AND r) OR
  (q AND r)` drops `q AND r`, the consensus of the other two arms
  (Quine 1955).

**How big it is**

- **Atoms:** 2 to 128 atoms of one shape (`x > 1 AND ... AND x > 128`), and
  the larger shapes in the Scale section. A rewriter can be complete on
  small predicates and stop, give up, or blow up on large ones, and that
  holds for the reference, which works within a budget.

One contradiction on one column, with the theory held fixed and one other
axis changed at a time:

| Probe | Axis changed | What changes |
|---|---|---|
| `x > 5 AND x < 3` | none | DuckDB, DataFusion, ClickHouse, Calcite, Hyper, CockroachDB, and Elasticsearch plan it empty, and so do MySQL, MariaDB, and MongoDB with the index on `x` |
| `n > 5 AND n < 3` | nulls | ClickHouse and Hyper miss it, and MySQL, MariaDB, and MongoDB miss it even with an index |
| `(x > 5 AND x < 3) OR id = 7` | form | DuckDB, DataFusion, Calcite, and Hyper scan every row |
| `x >= 10 AND (x < 3 OR x < 7)` | form | ClickHouse misses it |
| `x > 5 OR x <= 5` | verdict | only Calcite and Hyper drop it |
| `x > 5 AND x > 3` | verdict | PostgreSQL with `constraint_exclusion` on, which plans the base contradiction empty, keeps the implied leaf |
| `x < 0` under `CHECK (x >= 0)` | premise | CockroachDB, which plans the base contradiction empty, finds this one only at run time and only with the index |
| `x > y AND y > 5 AND x < 3` | width and theory | DuckDB and ClickHouse plan it empty but miss `x < y AND y < x` |

Two dimensions are not covered yet. The first is type: every probe runs
over integer columns, booleans, and one text column, and type changes
which rewrites are sound. `x > 1 AND x < 2` is empty only over the
integers, `f > 5 OR f <= 5` is not valid when `f` can be NaN, and
`s = 'a' AND s = 'A'` is satisfiable under a case-insensitive collation. A
constant whose type differs from the column's also puts a cast in front of
the comparison, which can stop a rewrite rule from matching. The second is
scope: every probe filters one table, so none passes a bound across a join
(`a.x = b.x AND a.x > 5 AND b.x < 3`), reaches into a subquery or HAVING,
or plans a placeholder whose value is unknown. `../research/probe-gaps.md`
sketches how each could become an axis.

A contradiction inside an OR sits beside `id = 7`, so the right count is 1
and the best plan is one primary-key lookup.

`composed.sql` asks whether the rules compose. It takes eleven seeds from
`probes.sql` and varies five axes at once: the form around the seed (top
level, beside `AND y >= 0`, beside `OR id = 7`, as NOT of the negated
seed, or each atom ORed with `id = 7`), a nullable column, a premise only
the CHECK constraint rules out, and zero to three rewrites in front of the
seed (aliasing `x` with `x = w`, then `w + 0`, then `NOT (w <= 5)` for
`w > 5`). Every pair of values from two axes appears in some probe, a
pairwise covering array built greedily in the manner of AETG (Cohen,
Dalal, Fredman, and Patton 1997), which takes 54 probes where the full
product takes 880.

`case-split.sql` asks whether an engine can decide a predicate whose ORs
cannot be settled one at a time. In each of its 12 probes every OR keeps two
or more arms under the facts the rest of the predicate fixes, so no arm can
be dropped or promoted, and deciding it takes a case split. Four probes use
one column, where uniting and intersecting the column's ranges decides them
without a search. The others relate two or more columns, through opaque
booleans, bounds, or comparisons between columns.

`harvested.sql` takes predicates from the engines' own simplifier
tests: 751 cases from Calcite, CockroachDB, DataFusion, DuckDB, and
PostgreSQL, each noting the source file and line at the release delphi ran
and what that engine's test expects.

`generate.py` writes `probes.sql`, `composed.sql`, and `case-split.sql`, and
`generate.py scale` writes the large shapes in the Scale section.

Two engines decide each probe without data, to show what is possible:

- `online`, in the Go package `reference/`, runs DPLL(T) with theory
  solvers for each class of atom the probes use, then searches for
  redundant leaves. [How the reference works](reference.md) describes it.
- `z3` asks the Z3 SMT solver the same questions. It decides more classes
  but costs too much per query, so it marks what is decidable at all.

The two agree on every verdict and redundant leaf in `probes.sql`.


## References

- Richard Bellman. On a routing problem. *Quarterly of Applied Mathematics*
  16(1):87-90, 1958.
- Upen S. Chakravarthy, John Grant, and Jack Minker. Logic-based approach
  to semantic query optimization. *ACM Transactions on Database Systems*
  15(2):162-207, 1990.
- D. M. Cohen, S. R. Dalal, M. L. Fredman, and G. C. Patton. The AETG
  system: an approach to testing based on combinatorial design. *IEEE
  Transactions on Software Engineering* 23(7):437-444, 1997.
- Scott Cotton and Oded Maler. Fast and flexible difference constraint
  propagation for DPLL(T). *SAT 2006*, LNCS 4121:170-183.
- George B. Dantzig and B. Curtis Eaves. Fourier-Motzkin elimination and
  its dual. *Journal of Combinatorial Theory, Series A* 14(3):288-297, 1973.
- Isil Dillig, Thomas Dillig, and Alex Aiken. Small formulas for large
  programs: on-line constraint simplification in scalable static analysis.
  *SAS 2010*, LNCS 6337:236-252.
- Paolo Guagliardo and Leonid Libkin. A formal semantics of SQL queries,
  its validation, and applications. *PVLDB* 11(1):27-39, 2017.
- Harald Ganzinger, George Hagen, Robert Nieuwenhuis, Albert Oliveras, and
  Cesare Tinelli. DPLL(T): fast decision procedures. *CAV 2004*, LNCS
  3114:175-188.
- Sha Guo, Wei Sun, and Mark A. Weiss. Solving satisfiability and
  implication problems in database systems. *ACM Transactions on Database
  Systems* 21(2):270-293, 1996a.
- Sha Guo, Wei Sun, and Mark A. Weiss. On satisfiability, equivalence, and
  implication problems involving conjunctive queries in database systems.
  *IEEE Transactions on Knowledge and Data Engineering* 8(4):604-616, 1996b.
- Ulrich Junker. QUICKXPLAIN: preferred explanations and relaxations for
  over-constrained problems. *AAAI 2004*, 167-172.
- Jonathan J. King. QUIST: a system for semantic query optimization in
  relational databases. *VLDB 1981*, 510-517.
- João P. Marques-Silva and Karem A. Sakallah. GRASP: a search algorithm
  for propositional satisfiability. *IEEE Transactions on Computers*
  48(5):506-521, 1999.
- Greg Nelson and Derek C. Oppen. Simplification by cooperating decision
  procedures. *ACM Transactions on Programming Languages and Systems*
  1(2):245-257, 1979.
- Greg Nelson and Derek C. Oppen. Fast decision procedures based on
  congruence closure. *Journal of the ACM* 27(2):356-364, 1980.
- Robert Nieuwenhuis, Albert Oliveras, and Cesare Tinelli. Solving SAT and
  SAT modulo theories: from an abstract Davis-Putnam-Logemann-Loveland
  procedure to DPLL(T). *Journal of the ACM* 53(6):937-977, 2006.
- Patrick Prosser. Hybrid algorithms for the constraint satisfaction
  problem. *Computational Intelligence* 9(3):268-299, 1993.
- William Pugh. The Omega test: a fast and practical integer programming
  algorithm for dependence analysis. *Supercomputing '91*, 4-13, 1991.
- W. V. Quine. A way to simplify truth functions. *The American
  Mathematical Monthly* 62(9):627-631, 1955.
- Daniel J. Rosenkrantz and Harry B. Hunt III. Processing conjunctive
  predicates and queries. *VLDB 1980*, 64-72.
