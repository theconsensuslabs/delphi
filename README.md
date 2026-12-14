# Delphi

*Disclaimer: This repo is entirely written by AI. The README is
largely written by AI. It is guided by a human. It is experimental and
may change vastly.*

Delphi is a tool for asserting against query plans (and execution) in
databases. This helps us, for example, see how queries are optimized
(or not) across databases.

```
go build
./delphi duckdb probes/boolean-minimization/probes.sql
./delphi -run -variant plain -variant indexed:setup=probes/boolean-minimization/indexes.sql \
  postgres probes/boolean-minimization/probes.sql
```

## Boolean minimization probes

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
or plans a placeholder whose value is unknown. `research/probe-gaps.md`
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
  redundant leaves. How the reference works, below the results, describes
  it.
- `z3` asks the Z3 SMT solver the same questions. It decides more classes
  but costs too much per query, so it marks what is decidable at all.

The two agree on every verdict and redundant leaf in `probes.sql`.

### Results

Twelve engines ran each probe set, each on a plain table and with secondary
indexes on `x` and `p`. Each engine is the latest release of the newest
major version, except MariaDB, whose 13.2 series is still a release
candidate.

Versions: DuckDB v2.0.1 (Cyanoptera) 8d78114e90, SQLite 3.55.0, DataFusion
56.0.0, ClickHouse 26.11.16.15, PostgreSQL 19.0 (Homebrew), MySQL 26.10.0,
MariaDB 13.1.2, Calcite 1.42.0, Hyper 0.0.27579, MongoDB 9.0.9, CockroachDB
v26.4.2, Elasticsearch 9.6.0, online (sqlglot) 30.40.0, and z3 (z3-solver)
5.5.0.0.

Each cell compares the engine with the best plan the reference shows is
possible. Where the plain and indexed tables differ, the cell shows the plain
table's grade and then the indexed table's, as in ❌/✅.

| Cell | Meaning |
|---|---|
| ✅ | optimal: the best plan possible: a contradiction planned empty, reading nothing; a contradiction under `OR id = 7` executed at the cost of a single-row lookup; a predicate TRUE on every row planned with no filter; a predicate with redundant leaves planned with them gone; or, with nothing to simplify, the right count |
| ✅ stats | optimal, but from the column statistics the engine keeps, not from logic: the engine plans the probe the same way on a table with no CHECK constraint |
| 🟡 | run time: the plan shows a scan, but executing it read no rows, so the engine found the contradiction when the scan started. SQLite counts bytecode steps, not rows, so a SQLite cell is 🟡 when the run on the table without indexes stayed within the 50 steps a lookup takes, which no scan of 10,000 rows can. An index seek whose range holds no entries also reads no rows, so `x < 0` and `x > 1 AND x < 2` with the index on `x` are 🟡 without any proof |
| ❌ | missed: the engine read rows the reference shows it need not read, or kept leaves the reference shows are redundant. A scan of the index on `x` that finds a few rows and filters them is ❌: the index narrowed the scan, and nothing proved the predicate empty |
| ➖ | baseline: `id = 7`, the calibration probe, which has nothing to simplify. Elsewhere, not shown: the plan prints no filter to count, because the engine read the single matching row while planning: MySQL's "Rows fetched before execution" and MariaDB's const tables, which test every leaf on that row and leave WHERE as a constant |
| ⛔ | wrong count: the engine returned the wrong number of rows |
| 🚫 | rejected: the engine refused the query |
| n/a | the probe tests a premise the engine's setup cannot declare (Calcite, Hyper, DataFusion, MongoDB, and Elasticsearch take no CHECK constraint, and the last two have no NOT NULL), or the engine's query language has no equivalent: no MongoDB filter keeps SQL's meaning of `x IN (1, NULL)` |

Each section of the probe set gets a table with an engine per row and a
probe per column. The last three rows describe the reference. Reference
verdict and Redundant leaves are what `online` concludes. The row Reference
(online) against Z3 grades `online`: ✅ when it reaches Z3's verdict and
finds at least as many redundant leaves, ❌ when Z3 proves more, and 🛑 when the
work budget or a cap stopped `online` before it finished. Z3 counts a check
that runs past 5 seconds as not proved, so Z3's answer is the most any
procedure here proves, not a guarantee that nothing more is provable.
`online` is optimal on every probe judged in both sets, and the budget
stopped it on none.

For a predicate with redundant leaves, the grade counts the column
references left in the filter the engine prints, and compares that with the
fewest the reference allows: the predicate's references less the leaves it
proves redundant, keeping one copy of a leaf that appears twice. A range an
engine prints as one span, such as Calcite's `SEARCH(x, Sarg[[24..972)])`
or a CockroachDB index constraint, counts once. SQLite's EXPLAIN QUERY PLAN
prints no filter, so SQLite's count comes from the bytecode (`EXPLAIN`): one
per `Column` load or `SeekRowid`, and one per distinct key an index seek
compares. Hyper's count includes the residual filter in Hyper's JSON plan, which
holds the predicates Hyper cannot evaluate as a restriction on the scan.
Where the redundancy rests
on the CHECK constraint, an engine without one is n/a.

The PostgreSQL row with `constraint_exclusion` on adds
`-variant exclusion:setup=constraint-exclusion.sql`, or
`constraint-exclusion-indexed.sql` with the indexes; the default,
`partition`, skips the check on ordinary tables. `python/check_redundant.py`
confirms each redundant leaf against data: replacing it with the value the
reference claims leaves DuckDB's count unchanged.

The table below counts, for each probe set, the probes where an engine is
optimal with or without an index, leaving out ➖ and n/a. Every results table
ranks the engines by this share, and this one ranks them by the single-axis
set. The sets differ in design and size, so their counts are not added
together.

| Engine                                       | Single-axis     | Composed        | Case-split      |
|----------------------------------------------|-----------------|-----------------|-----------------|
| Calcite 1.42.0                               | 30 of 52 (58%)  | 11 of 44 (25%)  | 4 of 12 (33%)   |
| CockroachDB 26.4.2                           | 31 of 57 (54%)  | 21 of 53 (40%)  | 2 of 12 (17%)   |
| DuckDB 2.0.1                                 | 29 of 57 (51%)  | 10 of 53 (19%)  | 0 of 12 (0%)    |
| Elasticsearch 9.6.0                          | 25 of 51 (49%)  | 14 of 45 (31%)  | 2 of 12 (17%)   |
| DataFusion 56.0.0                            | 25 of 52 (48%)  | 10 of 44 (23%)  | 3 of 12 (25%)   |
| Hyper 0.0.27579                              | 23 of 52 (44%)  | 6 of 44 (14%)   | 1 of 12 (8%)    |
| PostgreSQL 19.0 with constraint_exclusion on | 25 of 57 (44%)  | 15 of 53 (28%)  | 3 of 12 (25%)   |
| ClickHouse 26.11.16.15                       | 23 of 57 (40%)  | 4 of 53 (8%)    | 0 of 12 (0%)    |
| MongoDB 9.0.9                                | 19 of 50 (38%)  | 13 of 44 (30%)  | 3 of 12 (25%)   |
| MySQL 26.10.0                                | 21 of 56 (38%)  | 15 of 53 (28%)  | 1 of 12 (8%)    |
| MariaDB 13.1.2                               | 20 of 56 (36%)  | 15 of 53 (28%)  | 1 of 12 (8%)    |
| PostgreSQL 19.0                              | 14 of 57 (25%)  | 8 of 53 (15%)   | 2 of 12 (17%)   |
| SQLite 3.55.0                                | 7 of 57 (12%)   | 4 of 53 (8%)    | 0 of 12 (0%)    |
| Reference (online)                           | 57 of 57 (100%) | 54 of 54 (100%) | 12 of 12 (100%) |

```
python results/table.py --overview results/2026-12-12 probes.sql \
  results/2026-12-13/composed composed.sql results/2026-12-13/case-split case-split.sql
```

### Single-axis results

The tables leave out 10 of the 68 probes that grade the same on every
engine as a probe they keep: the four-column width chains, the 8-atom ordinary
filter, `(x = 1 OR x = 2) AND (x = 3 OR x = 4)`, and the 8, 32, and 128-atom
copies of the base contradiction and of the OR of primary keys. These
commands regenerate the run and the table; `probes.sql` has gained seven
probes since this run, so the table needs a fresh `run.sh`.

```
DELPHI=./delphi results/run.sh results/2026-12-12 duckdb sqlite datafusion clickhouse postgres \
  mysql mariadb calcite hyper mongodb cockroach elasticsearch online online-nocheck z3
python results/table.py results/2026-12-12
python results/pgplan.py results/2026-12-12
```

**Calibration: one row by primary key, the work a folded contradiction should cost.**

| Engine                                       | `id = 7`    |
|----------------------------------------------|-------------|
| Calcite 1.42.0                               | ➖          |
| CockroachDB 26.4.2                           | ➖          |
| DuckDB 2.0.1                                 | ➖          |
| Elasticsearch 9.6.0                          | ➖          |
| DataFusion 56.0.0                            | ➖          |
| Hyper 0.0.27579                              | ➖          |
| PostgreSQL 19.0 with constraint_exclusion on | ➖          |
| ClickHouse 26.11.16.15                       | ➖          |
| MongoDB 9.0.9                                | ➖          |
| MySQL 26.10.0                                | ➖          |
| MariaDB 13.1.2                               | ➖          |
| PostgreSQL 19.0                              | ➖          |
| SQLite 3.55.0                                | ➖          |
| Reference (online) against Z3                | ➖          |
| Reference verdict                            | satisfiable |
| Redundant leaves                             | none        |

**Base: an unsatisfiable pair of bounds on one column.**

| Engine                                       | `x > 5 AND x < 3` |
|----------------------------------------------|-------------------|
| Calcite 1.42.0                               | ✅                |
| CockroachDB 26.4.2                           | ✅                |
| DuckDB 2.0.1                                 | ✅                |
| Elasticsearch 9.6.0                          | ✅                |
| DataFusion 56.0.0                            | ✅                |
| Hyper 0.0.27579                              | ✅                |
| PostgreSQL 19.0 with constraint_exclusion on | ✅                |
| ClickHouse 26.11.16.15                       | ✅                |
| MongoDB 9.0.9                                | ❌/✅             |
| MySQL 26.10.0                                | ❌/✅             |
| MariaDB 13.1.2                               | ❌/✅             |
| PostgreSQL 19.0                              | ❌/🟡             |
| SQLite 3.55.0                                | ❌                |
| Reference (online) against Z3                | ✅                |
| Reference verdict                            | unsatisfiable     |
| Redundant leaves                             | none              |

**Theory, syntax: decided without knowing what the columns hold.**

| Engine                                       | `p AND NOT p` |
|----------------------------------------------|---------------|
| Calcite 1.42.0                               | ✅            |
| CockroachDB 26.4.2                           | ✅            |
| DuckDB 2.0.1                                 | ❌            |
| Elasticsearch 9.6.0                          | ✅            |
| DataFusion 56.0.0                            | ✅            |
| Hyper 0.0.27579                              | ❌            |
| PostgreSQL 19.0 with constraint_exclusion on | ✅            |
| ClickHouse 26.11.16.15                       | ❌            |
| MongoDB 9.0.9                                | ✅            |
| MySQL 26.10.0                                | ✅            |
| MariaDB 13.1.2                               | ✅            |
| PostgreSQL 19.0                              | ❌/🟡         |
| SQLite 3.55.0                                | ❌            |
| Reference (online) against Z3                | ✅            |
| Reference verdict                            | unsatisfiable |
| Redundant leaves                             | none          |

**Theory, substitution: t = c put in place of t in the other atoms, then folded.**

| Engine                                       | `x = 1 AND x <> 1` | `x % 2 = 0 AND x % 2 = 1` | `s = '12' AND s = '13'` | `s = '12' AND s LIKE '%3%'` | `x = 3 AND x % 2 = 0` | `s = '12' AND lower(s) = 'ab'` |
|----------------------------------------------|--------------------|---------------------------|-------------------------|-----------------------------|-----------------------|--------------------------------|
| Calcite 1.42.0                               | ✅                 | ✅                        | ✅                      | ❌                          | ❌                    | ❌                             |
| CockroachDB 26.4.2                           | ✅                 | ❌                        | ✅                      | ✅                          | ✅                    | ✅                             |
| DuckDB 2.0.1                                 | ✅                 | ✅                        | ✅                      | ❌                          | ❌                    | ❌                             |
| Elasticsearch 9.6.0                          | ✅                 | ✅                        | ✅                      | ❌                          | ❌                    | 🚫                             |
| DataFusion 56.0.0                            | ✅                 | ✅                        | ✅                      | ❌                          | ❌                    | ❌                             |
| Hyper 0.0.27579                              | ✅                 | ✅                        | ✅                      | ❌                          | ❌                    | ❌                             |
| PostgreSQL 19.0 with constraint_exclusion on | ✅                 | ✅                        | ✅                      | ❌                          | ❌                    | ❌                             |
| ClickHouse 26.11.16.15                       | ✅                 | ✅                        | ✅                      | ❌                          | ❌                    | ❌                             |
| MongoDB 9.0.9                                | ✅                 | ❌                        | ❌                      | ❌                          | ❌                    | ❌                             |
| MySQL 26.10.0                                | ✅                 | ✅                        | ✅                      | ❌                          | ✅                    | ❌                             |
| MariaDB 13.1.2                               | ✅                 | ✅                        | ✅                      | ❌                          | ✅                    | ❌                             |
| PostgreSQL 19.0                              | ❌                 | ✅                        | ✅                      | ❌                          | ❌                    | ❌                             |
| SQLite 3.55.0                                | 🟡                 | ❌                        | 🟡                      | 🟡                          | 🟡                    | 🟡                             |
| Reference (online) against Z3                | ✅                 | ✅                        | ✅                      | ✅                          | ✅                    | ✅                             |
| Reference verdict                            | unsatisfiable      | unsatisfiable             | unsatisfiable           | unsatisfiable               | unsatisfiable         | unsatisfiable                  |
| Redundant leaves                             | none               | none                      | none                    | none                        | none                  | none                           |

**Theory, column equality: x = y lets facts about one column apply to the other.**

| Engine                                       | `x = y AND x % 2 = 0 AND y % 2 = 1` |
|----------------------------------------------|-------------------------------------|
| Calcite 1.42.0                               | ❌                                  |
| CockroachDB 26.4.2                           | ❌                                  |
| DuckDB 2.0.1                                 | ✅                                  |
| Elasticsearch 9.6.0                          | 🚫                                  |
| DataFusion 56.0.0                            | ❌                                  |
| Hyper 0.0.27579                              | ❌                                  |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                                  |
| ClickHouse 26.11.16.15                       | ❌                                  |
| MongoDB 9.0.9                                | ❌                                  |
| MySQL 26.10.0                                | ❌                                  |
| MariaDB 13.1.2                               | ❌                                  |
| PostgreSQL 19.0                              | ❌                                  |
| SQLite 3.55.0                                | ❌                                  |
| Reference (online) against Z3                | ✅                                  |
| Reference verdict                            | unsatisfiable                       |
| Redundant leaves                             | none                                |

**Theory, one column against constants: IN lists and integers, beside the base probe's interval.**

| Engine                                       | `x IN (1, 2) AND x IN (3, 4)` | `x > 1 AND x < 2` | `x IN (0, 1) AND y IN (0, 1) AND z IN (0, 1) AND x <> y AN...` |
|----------------------------------------------|-------------------------------|-------------------|----------------------------------------------------------------|
| Calcite 1.42.0                               | ✅                            | ❌                | ❌                                                             |
| CockroachDB 26.4.2                           | ✅                            | ✅                | ❌                                                             |
| DuckDB 2.0.1                                 | ❌                            | ❌                | ❌                                                             |
| Elasticsearch 9.6.0                          | ❌                            | 🟡                | 🚫                                                             |
| DataFusion 56.0.0                            | ✅                            | ❌                | ❌                                                             |
| Hyper 0.0.27579                              | ❌                            | ❌                | ❌                                                             |
| PostgreSQL 19.0 with constraint_exclusion on | ✅                            | ❌/🟡             | ❌                                                             |
| ClickHouse 26.11.16.15                       | ❌                            | ❌                | ❌                                                             |
| MongoDB 9.0.9                                | ❌/✅                         | ❌/🟡             | ❌                                                             |
| MySQL 26.10.0                                | ❌/✅                         | ❌/🟡             | ❌                                                             |
| MariaDB 13.1.2                               | ❌/✅                         | ❌/🟡             | ❌                                                             |
| PostgreSQL 19.0                              | ❌/🟡                         | ❌/🟡             | ❌                                                             |
| SQLite 3.55.0                                | ❌                            | ❌                | ❌                                                             |
| Reference (online) against Z3                | ✅                            | ✅                | ✅                                                             |
| Reference verdict                            | unsatisfiable                 | unsatisfiable     | unsatisfiable                                                  |
| Redundant leaves                             | none                          | none              | none                                                           |

**Theory, differences between columns, with no constant to anchor them.**

| Engine                                       | `x < y AND y < x` | `x <= y - 3 AND y <= x` |
|----------------------------------------------|-------------------|-------------------------|
| Calcite 1.42.0                               | ❌                | ❌                      |
| CockroachDB 26.4.2                           | ❌                | ❌                      |
| DuckDB 2.0.1                                 | ❌                | ❌                      |
| Elasticsearch 9.6.0                          | 🚫                | 🚫                      |
| DataFusion 56.0.0                            | ❌                | ❌                      |
| Hyper 0.0.27579                              | ❌                | ❌                      |
| PostgreSQL 19.0 with constraint_exclusion on | ✅                | ❌                      |
| ClickHouse 26.11.16.15                       | ❌                | ❌                      |
| MongoDB 9.0.9                                | ❌                | ❌                      |
| MySQL 26.10.0                                | ❌                | ❌                      |
| MariaDB 13.1.2                               | ❌                | ❌                      |
| PostgreSQL 19.0                              | ❌                | ❌                      |
| SQLite 3.55.0                                | ❌                | ❌                      |
| Reference (online) against Z3                | ✅                | ✅                      |
| Reference verdict                            | unsatisfiable     | unsatisfiable           |
| Redundant leaves                             | none              | none                    |

**Theory, linear arithmetic: sums over several columns.**

| Engine                                       | `x + y > 10 AND x < 2 AND y < 2` | `2 * x = 3`   | `x + y = 1 AND x - y = 0` |
|----------------------------------------------|----------------------------------|---------------|---------------------------|
| Calcite 1.42.0                               | ❌                               | ❌            | ❌                        |
| CockroachDB 26.4.2                           | ❌                               | ❌            | ❌                        |
| DuckDB 2.0.1                                 | ✅                               | ✅            | ❌                        |
| Elasticsearch 9.6.0                          | ❌                               | ❌            | ❌                        |
| DataFusion 56.0.0                            | ❌                               | ❌            | ❌                        |
| Hyper 0.0.27579                              | ❌                               | ❌            | ❌                        |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                               | ❌            | ❌                        |
| ClickHouse 26.11.16.15                       | ❌                               | ❌            | ❌                        |
| MongoDB 9.0.9                                | ❌                               | ❌            | ❌                        |
| MySQL 26.10.0                                | ❌                               | ❌            | ❌                        |
| MariaDB 13.1.2                               | ❌                               | ❌            | ❌                        |
| PostgreSQL 19.0                              | ❌                               | ❌            | ❌                        |
| SQLite 3.55.0                                | ❌                               | ❌            | ❌                        |
| Reference (online) against Z3                | ✅                               | ✅            | ✅                        |
| Reference verdict                            | unsatisfiable                    | unsatisfiable | unsatisfiable             |
| Redundant leaves                             | none                             | none          | none                      |

**Theory, strings: LIKE prefixes and substrings.**

| Engine                                       | `s LIKE '1%' AND s LIKE '2%'` | `s LIKE '%123%' AND NOT s LIKE '%12%'` |
|----------------------------------------------|-------------------------------|----------------------------------------|
| Calcite 1.42.0                               | ❌                            | ❌                                     |
| CockroachDB 26.4.2                           | ✅                            | ❌                                     |
| DuckDB 2.0.1                                 | ❌                            | ❌                                     |
| Elasticsearch 9.6.0                          | ❌                            | ❌                                     |
| DataFusion 56.0.0                            | ❌                            | ❌                                     |
| Hyper 0.0.27579                              | ❌                            | ❌                                     |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                            | ❌                                     |
| ClickHouse 26.11.16.15                       | ❌                            | ❌                                     |
| MongoDB 9.0.9                                | ❌                            | ❌                                     |
| MySQL 26.10.0                                | ❌                            | ❌                                     |
| MariaDB 13.1.2                               | ❌                            | ❌                                     |
| PostgreSQL 19.0                              | ❌                            | ❌                                     |
| SQLite 3.55.0                                | ❌                            | ❌                                     |
| Reference (online) against Z3                | ✅                            | ✅                                     |
| Reference verdict                            | unsatisfiable                 | unsatisfiable                          |
| Redundant leaves                             | none                          | none                                   |

**Theory, functions: what a function can return.**

| Engine                                       | `lower(s) = 'ABC'` |
|----------------------------------------------|--------------------|
| Calcite 1.42.0                               | ❌                 |
| CockroachDB 26.4.2                           | ❌                 |
| DuckDB 2.0.1                                 | ❌                 |
| Elasticsearch 9.6.0                          | 🚫                 |
| DataFusion 56.0.0                            | ❌                 |
| Hyper 0.0.27579                              | ❌                 |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                 |
| ClickHouse 26.11.16.15                       | ❌                 |
| MongoDB 9.0.9                                | ❌                 |
| MySQL 26.10.0                                | ❌                 |
| MariaDB 13.1.2                               | ❌                 |
| PostgreSQL 19.0                              | ❌                 |
| SQLite 3.55.0                                | ❌                 |
| Reference (online) against Z3                | ✅                 |
| Reference verdict                            | unsatisfiable      |
| Redundant leaves                             | none               |

**Width: how many atoms the contradiction needs together.**

| Engine                                       | `x > y AND y > 5 AND x < 3` | `x > y AND y > z AND z > 5 AND x < 3` | `x < y AND y < z AND z < x` |
|----------------------------------------------|-----------------------------|---------------------------------------|-----------------------------|
| Calcite 1.42.0                               | ❌                          | ❌                                    | ❌                          |
| CockroachDB 26.4.2                           | ❌                          | ❌                                    | ❌                          |
| DuckDB 2.0.1                                 | ✅                          | ✅                                    | ❌                          |
| Elasticsearch 9.6.0                          | ❌                          | 🚫                                    | 🚫                          |
| DataFusion 56.0.0                            | ❌                          | ❌                                    | ❌                          |
| Hyper 0.0.27579                              | ❌                          | ❌                                    | ❌                          |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                          | ❌                                    | ❌                          |
| ClickHouse 26.11.16.15                       | ✅                          | ✅                                    | ❌                          |
| MongoDB 9.0.9                                | ❌                          | ❌                                    | ❌                          |
| MySQL 26.10.0                                | ❌                          | ❌                                    | ❌                          |
| MariaDB 13.1.2                               | ❌                          | ❌                                    | ❌                          |
| PostgreSQL 19.0                              | ❌                          | ❌                                    | ❌                          |
| SQLite 3.55.0                                | ❌                          | ❌                                    | ❌                          |
| Reference (online) against Z3                | ✅                          | ✅                                    | ✅                          |
| Reference verdict                            | unsatisfiable               | unsatisfiable                         | unsatisfiable               |
| Redundant leaves                             | none                        | none                                  | none                        |

**Form: where the contradiction sits in the boolean structure.**

| Engine                                       | `(x > 5 AND x < 3) OR id = 7` | `(x = 1 AND x = 2) OR id = 7` | `(p AND NOT p) OR id = 7` | `x >= 10 AND (x < 3 OR x < 7)` | `(x = 1 OR y = 1) AND (x = 1 OR y <> 1) AND x <> 1` |
|----------------------------------------------|-------------------------------|-------------------------------|---------------------------|--------------------------------|-----------------------------------------------------|
| Calcite 1.42.0                               | ❌                            | ❌                            | ❌                        | ✅                             | ✅                                                  |
| CockroachDB 26.4.2                           | ❌/✅                         | ❌/✅                         | ❌/✅                     | ✅                             | ❌                                                  |
| DuckDB 2.0.1                                 | ❌                            | ❌                            | ❌                        | ✅                             | ❌                                                  |
| Elasticsearch 9.6.0                          | ✅                            | ✅                            | ✅                        | ✅                             | ✅                                                  |
| DataFusion 56.0.0                            | ❌                            | ❌                            | ❌                        | ✅                             | ✅                                                  |
| Hyper 0.0.27579                              | ❌                            | ❌                            | ❌                        | ✅                             | ❌                                                  |
| PostgreSQL 19.0 with constraint_exclusion on | ❌/✅                         | ❌/✅                         | ❌/✅                     | ✅                             | ❌                                                  |
| ClickHouse 26.11.16.15                       | ✅                            | ✅                            | ❌                        | ❌                             | ❌                                                  |
| MongoDB 9.0.9                                | ❌/✅                         | ❌/✅                         | ✅                        | ❌/✅                          | ✅                                                  |
| MySQL 26.10.0                                | ❌/✅                         | ✅                            | ✅                        | ❌/✅                          | ❌                                                  |
| MariaDB 13.1.2                               | ❌/✅                         | ✅                            | ✅                        | ❌/✅                          | ❌                                                  |
| PostgreSQL 19.0                              | ❌/✅                         | ❌/✅                         | ❌/✅                     | ❌/🟡                          | ❌                                                  |
| SQLite 3.55.0                                | ❌/✅                         | ❌                            | ❌                        | ❌                             | ❌                                                  |
| Reference (online) against Z3                | ✅                            | ✅                            | ✅                        | ✅                             | ✅                                                  |
| Reference verdict                            | satisfiable                   | satisfiable                   | satisfiable               | unsatisfiable                  | unsatisfiable                                       |
| Redundant leaves                             | 2                             | 2                             | 2                         | none                           | none                                                |

**Nulls: n is NULL on every tenth row, and the other columns are NOT NULL.**

| Engine                                       | `n > 5 AND n < 3` | `n > 5 OR n <= 5` | `NOT (n = 1) OR n = 1` | `n IS NULL OR n IS NOT NULL` | `n <> n`      | `n = 1 AND n IS NULL` | `x NOT IN (1, NULL)` |
|----------------------------------------------|-------------------|-------------------|------------------------|------------------------------|---------------|-----------------------|----------------------|
| Calcite 1.42.0                               | ✅                | ✅                | ✅                     | ✅                           | ✅            | ✅                    | ✅                   |
| CockroachDB 26.4.2                           | ✅                | ✅                | ✅                     | ❌                           | ✅            | ✅                    | ❌                   |
| DuckDB 2.0.1                                 | ✅                | ✅                | ✅                     | ❌                           | ❌            | ❌                    | ❌                   |
| Elasticsearch 9.6.0                          | ✅                | ✅                | ⛔                     | ❌                           | 🚫            | ✅                    | ⛔                   |
| DataFusion 56.0.0                            | ✅                | ✅                | ✅                     | ❌                           | ❌            | ❌                    | ✅                   |
| Hyper 0.0.27579                              | ❌                | ✅                | ✅                     | ❌                           | ✅            | ❌                    | ✅                   |
| PostgreSQL 19.0 with constraint_exclusion on | ✅                | ✅                | ✅                     | ❌                           | ❌            | ✅                    | ✅                   |
| ClickHouse 26.11.16.15                       | ❌                | ✅                | ✅                     | ❌                           | ❌            | ❌                    | ⛔                   |
| MongoDB 9.0.9                                | ❌                | ✅                | ✅                     | ✅                           | ❌            | ❌                    | n/a                  |
| MySQL 26.10.0                                | ❌                | ✅                | ✅                     | ❌                           | ✅            | ✅                    | ❌                   |
| MariaDB 13.1.2                               | ❌                | ✅                | ✅                     | ❌                           | ✅            | ✅                    | ❌                   |
| PostgreSQL 19.0                              | ❌                | ✅                | ✅                     | ❌                           | ❌            | ❌                    | ❌                   |
| SQLite 3.55.0                                | ❌                | ✅                | ✅                     | ❌                           | ❌            | 🟡                    | ❌                   |
| Reference (online) against Z3                | ✅                | ✅                | ✅                     | ✅                           | ✅            | ✅                    | ✅                   |
| Reference verdict                            | unsatisfiable     | satisfiable       | satisfiable            | valid                        | unsatisfiable | unsatisfiable         | unsatisfiable        |
| Redundant leaves                             | none              | none              | none                   | none                         | none          | none                  | none                 |

**Premise: x is NOT NULL with CHECK (x >= 0), and s has CHECK (length(s) <= 5), where the engine accepts one.**

| Engine                                       | `x IS NULL`   | `x < 0`       | `x < 0 OR id = 7` | `length(s) > 5` | `x >= 0 AND id = 7` |
|----------------------------------------------|---------------|---------------|-------------------|-----------------|---------------------|
| Calcite 1.42.0                               | ✅            | n/a           | n/a               | n/a             | n/a                 |
| CockroachDB 26.4.2                           | ✅            | ❌/🟡         | ❌/✅             | ❌              | ❌                  |
| DuckDB 2.0.1                                 | ✅            | ✅ stats      | ❌                | ✅ stats        | ✅ stats            |
| Elasticsearch 9.6.0                          | n/a           | n/a           | n/a               | n/a             | n/a                 |
| DataFusion 56.0.0                            | ✅            | n/a           | n/a               | n/a             | n/a                 |
| Hyper 0.0.27579                              | ✅            | n/a           | n/a               | n/a             | n/a                 |
| PostgreSQL 19.0 with constraint_exclusion on | ✅            | ✅            | ❌/✅             | ✅              | ❌                  |
| ClickHouse 26.11.16.15                       | 🟡            | ✅ stats      | ❌                | ❌              | ❌                  |
| MongoDB 9.0.9                                | n/a           | n/a           | n/a               | n/a             | n/a                 |
| MySQL 26.10.0                                | ✅            | ❌/🟡         | ❌/✅             | ❌              | ➖                  |
| MariaDB 13.1.2                               | ✅            | ❌/🟡         | ❌/✅             | ❌              | ➖                  |
| PostgreSQL 19.0                              | ✅            | ❌/🟡         | ❌/✅             | ❌              | ❌                  |
| SQLite 3.55.0                                | 🟡            | ❌            | ❌/✅             | ❌              | ❌                  |
| Reference (online) against Z3                | ✅            | ✅            | ✅                | ✅              | ✅                  |
| Reference verdict                            | unsatisfiable | unsatisfiable | satisfiable       | unsatisfiable   | satisfiable         |
| Redundant leaves                             | none          | none          | 1                 | none            | 1                   |

**Verdict: what the rewrite should produce, beside the base probe's unsatisfiable.**

| Engine                                       | `x > 5 OR x <= 5` | `x > 5 AND x > 3` | `s LIKE '%123%' AND s LIKE '%12%'` | `s LIKE '%12%' AND s LIKE '%12%'` | `s LIKE '%99%' OR s LIKE '%99%'` | `x = 1 OR s LIKE '%77%' OR (x = 1 AND s LIKE '%99%')` | `x = 1 OR (x = 1 AND s LIKE '%99%')` | `(x = 1 AND s LIKE '%00%') OR (x = 1 AND s LIKE '%10%')` | `(x = 1 AND s LIKE '%00%') OR (x = 2 AND s LIKE '%20%')` | `(p AND q) OR (NOT p AND r) OR (q AND r)` | `x = 0 OR x = 6 OR x = 12 OR x = 18` |
|----------------------------------------------|-------------------|-------------------|------------------------------------|-----------------------------------|----------------------------------|-------------------------------------------------------|--------------------------------------|----------------------------------------------------------|----------------------------------------------------------|-------------------------------------------|--------------------------------------|
| Calcite 1.42.0                               | ✅                | ✅                | ❌                                 | ✅                                | ✅                               | ✅                                                    | ✅                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| CockroachDB 26.4.2                           | ❌                | ❌/✅             | ❌                                 | ✅                                | ✅                               | ❌                                                    | ✅                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| DuckDB 2.0.1                                 | ❌                | ✅                | ❌                                 | ❌                                | ✅                               | ❌                                                    | ✅                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| Elasticsearch 9.6.0                          | ❌                | ✅                | ❌                                 | ✅                                | ✅                               | ❌                                                    | ✅                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| DataFusion 56.0.0                            | ❌                | ✅                | ❌                                 | ✅                                | ✅                               | ❌                                                    | ✅                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| Hyper 0.0.27579                              | ✅                | ✅                | ❌                                 | ✅                                | ✅                               | ❌                                                    | ✅                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                | ❌                | ❌                                 | ❌                                | ✅                               | ❌                                                    | ✅                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| ClickHouse 26.11.16.15                       | ❌                | ✅                | ❌                                 | ❌                                | ✅                               | ✅                                                    | ✅                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| MongoDB 9.0.9                                | ❌                | ❌                | ❌                                 | ✅                                | ✅                               | ✅                                                    | ✅                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| MySQL 26.10.0                                | ❌                | ❌                | ❌                                 | ❌                                | ❌                               | ❌                                                    | ❌/✅                                | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| MariaDB 13.1.2                               | ❌                | ❌                | ❌                                 | ❌                                | ❌                               | ❌                                                    | ❌                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| PostgreSQL 19.0                              | ❌                | ❌                | ❌                                 | ❌                                | ✅                               | ❌                                                    | ✅                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| SQLite 3.55.0                                | ❌                | ❌                | ❌                                 | ❌                                | ❌                               | ❌                                                    | ❌                                   | ✅                                                       | ✅                                                       | ❌                                        | ✅                                   |
| Reference (online) against Z3                | ✅                | ✅                | ✅                                 | ✅                                | ✅                               | ✅                                                    | ✅                                   | ✅                                                       | ✅                                                       | ✅                                        | ✅                                   |
| Reference verdict                            | valid             | satisfiable       | satisfiable                        | satisfiable                       | satisfiable                      | satisfiable                                           | satisfiable                          | satisfiable                                              | satisfiable                                              | satisfiable                               | satisfiable                          |
| Redundant leaves                             | none              | 1                 | 1                                  | 2                                 | 2                                | 2                                                     | 2                                    | none                                                     | none                                                     | 2                                         | none                                 |

**Controls: satisfiable ranges and exclusions over four columns, the predicates a planner sees every day.**

| Engine                                       | `x >= 0 AND y >= 1` | `x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y...` | `x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y...` |
|----------------------------------------------|---------------------|----------------------------------------------------------------|----------------------------------------------------------------|
| Calcite 1.42.0                               | n/a                 | ✅                                                             | ✅                                                             |
| CockroachDB 26.4.2                           | ❌                  | ❌                                                             | ❌                                                             |
| DuckDB 2.0.1                                 | ✅ stats            | ✅                                                             | ✅                                                             |
| Elasticsearch 9.6.0                          | n/a                 | ✅                                                             | ✅                                                             |
| DataFusion 56.0.0                            | n/a                 | ✅                                                             | ✅                                                             |
| Hyper 0.0.27579                              | n/a                 | ✅                                                             | ✅                                                             |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                  | ❌                                                             | ❌                                                             |
| ClickHouse 26.11.16.15                       | ❌                  | ✅                                                             | ✅                                                             |
| MongoDB 9.0.9                                | n/a                 | ❌                                                             | ❌                                                             |
| MySQL 26.10.0                                | ❌                  | ❌                                                             | ❌                                                             |
| MariaDB 13.1.2                               | ❌                  | ❌                                                             | ❌                                                             |
| PostgreSQL 19.0                              | ❌                  | ❌                                                             | ❌                                                             |
| SQLite 3.55.0                                | ❌                  | ❌                                                             | ❌                                                             |
| Reference (online) against Z3                | ✅                  | ✅                                                             | ✅                                                             |
| Reference verdict                            | satisfiable         | satisfiable                                                    | satisfiable                                                    |
| Redundant leaves                             | 1                   | 24                                                             | 120                                                            |

**Atoms: the same shapes with more atoms.**

| Engine                                       | `x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 A...` | `x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 A...` | `x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 A...` |
|----------------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------|
| Calcite 1.42.0                               | ✅                                                             | ✅                                                             | ✅                                                             |
| CockroachDB 26.4.2                           | ❌/✅                                                          | ❌/✅                                                          | ❌/✅                                                          |
| DuckDB 2.0.1                                 | ✅                                                             | ✅                                                             | ✅                                                             |
| Elasticsearch 9.6.0                          | ✅                                                             | ✅                                                             | ✅                                                             |
| DataFusion 56.0.0                            | ✅                                                             | ✅                                                             | ✅                                                             |
| Hyper 0.0.27579                              | ✅                                                             | ✅                                                             | ✅                                                             |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                                                             | ❌                                                             | ❌                                                             |
| ClickHouse 26.11.16.15                       | ✅                                                             | ✅                                                             | ✅                                                             |
| MongoDB 9.0.9                                | ❌                                                             | ❌                                                             | ❌                                                             |
| MySQL 26.10.0                                | ❌                                                             | ❌                                                             | ❌                                                             |
| MariaDB 13.1.2                               | ❌                                                             | ❌                                                             | ❌                                                             |
| PostgreSQL 19.0                              | ❌                                                             | ❌                                                             | ❌                                                             |
| SQLite 3.55.0                                | ❌                                                             | ❌                                                             | ❌                                                             |
| Reference (online) against Z3                | ✅                                                             | ✅                                                             | ✅                                                             |
| Reference verdict                            | satisfiable                                                    | satisfiable                                                    | satisfiable                                                    |
| Redundant leaves                             | 7                                                              | 31                                                             | 127                                                            |

**Optimal, of the probes judged**

| Engine                                       | Optimal         |
|----------------------------------------------|-----------------|
| Calcite 1.42.0                               | 30 of 52 (58%)  |
| CockroachDB 26.4.2                           | 31 of 57 (54%)  |
| DuckDB 2.0.1                                 | 29 of 57 (51%)  |
| Elasticsearch 9.6.0                          | 25 of 51 (49%)  |
| DataFusion 56.0.0                            | 25 of 52 (48%)  |
| Hyper 0.0.27579                              | 23 of 52 (44%)  |
| PostgreSQL 19.0 with constraint_exclusion on | 25 of 57 (44%)  |
| ClickHouse 26.11.16.15                       | 23 of 57 (40%)  |
| MongoDB 9.0.9                                | 19 of 50 (38%)  |
| MySQL 26.10.0                                | 21 of 56 (38%)  |
| MariaDB 13.1.2                               | 20 of 56 (36%)  |
| PostgreSQL 19.0                              | 14 of 57 (25%)  |
| SQLite 3.55.0                                | 7 of 57 (12%)   |
| Reference (online)                           | 57 of 57 (100%) |

What the table shows:

- PostgreSQL has a contradiction check that it leaves off on ordinary
  tables. With `constraint_exclusion = on` it plans 18 probes empty, tied
  with DuckDB for the most. They include the only two-column contradiction any engine
  catches (`x < y AND y < x`), the nullable probes, and both CHECK premises.
  With the default it plans 3. Its manual says the check is off for
  ordinary tables because it costs planning time on queries that rarely
  gain from it. On PostgreSQL 19.0 the setting adds 3 µs to
  planning at 2 atoms, 10 µs at 8, 68 µs at 32, and 938 µs at 128, on top
  of 5, 10, 28, and 100 µs with the default. It grows with about the square
  of the atom count, since `predtest.c` compares clauses pairwise. Each
  figure is the median of 7 interleaved rounds of 200 plans each, in fresh
  sessions. Two copies of the default arm agreed within 1 µs at every size,
  and the setting's rounds spread by at most 41 µs, at 128 atoms.
- No engine catches a contradiction through a third column or a cycle
  (`x < y AND y < z AND z < x`), or a linear one (`x + y = 1 AND x - y = 0`).
  One Bellman-Ford pass settles every probe in the width section.
- CockroachDB alone tightens integer bounds (`x > 1 AND x < 2`) and sees
  that two LIKE prefixes clash. An equality that contradicts a LIKE
  (`s = '12' AND s LIKE '%3%'`) is planned empty by CockroachDB and skipped
  at run time by SQLite. No engine sees LIKE containment (`%123%` without
  `%12%`) or the range of `lower()`.
- Facts from two theories: `x = 3 AND x % 2 = 0` is planned empty by MySQL,
  MariaDB, and CockroachDB, and skipped at run time by SQLite.
  `x = y AND x % 2 = 0 AND y % 2 = 1` is planned empty by DuckDB 2.0.1 alone,
  and `s = '12' AND lower(s) = 'ab'` by CockroachDB alone.
- Some empty plans come from statistics, not logic. DuckDB plans `x < 0` and
  `length(s) > 5` empty on a table with no CHECK constraint, from the column
  minimum and the maximum string length it keeps. ClickHouse's `x < 0` comes
  from automatic statistics: `EXPLAIN indexes = 1` shows 0 of 625 granules read,
  with no constraint on the table. Only PostgreSQL with
  `constraint_exclusion = on` uses the CHECK on `length(s)`.
- A contradiction beside `OR id = 7` costs a single-row lookup without an
  index on ClickHouse and Elasticsearch for bounds and equalities, on MySQL
  and MariaDB for equalities and `p AND NOT p`, and on MongoDB for
  `p AND NOT p`. Otherwise PostgreSQL, SQLite, MySQL, MariaDB, CockroachDB,
  and MongoDB need the index on `x`, and DuckDB, DataFusion, Calcite, and
  Hyper scan every row either way.
- Redundant leaves: DuckDB, DataFusion, ClickHouse, Calcite, Hyper, and
  Elasticsearch keep only the tightest bound of a chain (`x > 1 AND ... AND
  x > 128` becomes `x > 128`). CockroachDB does too when `x` has an index,
  because the bound becomes the index span. PostgreSQL, SQLite, MySQL, MariaDB,
  and MongoDB test all 128 bounds, and so does PostgreSQL with
  `constraint_exclusion` on: the setting proves contradictions and leaves
  implied atoms in place. DuckDB alone drops `x >= 0` beside `y >= 1`, and
  it does so from column statistics, as with `x < 0` above, not from the
  CHECK constraint. No engine drops `s LIKE '%12%'` beside `s LIKE '%123%'`,
  or the redundant leaves of `(p AND q) OR (NOT p AND r) OR (q AND r)`.
- Valid predicates: Calcite and Hyper drop `x > 5 OR x <= 5`, and Calcite
  and MongoDB drop `n IS NULL OR n IS NOT NULL`. Every other engine
  evaluates them on every row.
- The three ⛔ cells follow each engine's documented treatment of NULL,
  which differs from SQL's. ClickHouse returns 9,990 for
  `x NOT IN (1, NULL)` with `transform_null_in` at 0 or 1, where SQL gives
  0. Elasticsearch SQL applies a two-valued NOT, so it differs from SQL on
  `x NOT IN (1, NULL)` and `NOT (n = 1) OR n = 1`. delphi translates SQL to MongoDB filters with SQL's
  three-valued meaning, and refuses `x NOT IN (1, NULL)`, which no MongoDB
  filter can express. That cell is n/a.
- ClickHouse gives wrong counts with two settings that are off by default
  and that no probe enables: with `optimize_using_constraints = 1` and
  `convert_query_to_cnf = 1`, on NOT NULL columns, `p AND NOT p`, `x = 1 AND NOT x = 1`, and
  `x = 1 AND x <> 1` each return every row of the table.
- Elasticsearch's rejections are syntax: Elasticsearch SQL rejects column
  comparisons and `lower()`. delphi writes a bare boolean column `p` as
  `p = true`, the form Elasticsearch SQL accepts. Calcite's one rejection
  is `length()`, which Calcite does not have.

### Composed results

No engine returned a wrong count on `composed.sql`.

```
PROBES=composed.sql DELPHI=./delphi results/run.sh results/2026-12-13/composed duckdb sqlite \
  datafusion clickhouse postgres mysql mariadb calcite hyper mongodb cockroach elasticsearch \
  online online-nocheck z3
python results/table.py results/2026-12-13/composed composed.sql
```

**Seed: interval**

| Engine                                       | `x > 5 AND x < 3` | `(x > 5 OR id = 7) AND (x < 3 OR id = 7)` | `((w > 5) AND n = w AND (n < 3 OR length(s) > 5)) AND y >= 0` | `NOT (NOT (((w + 0) > 5) AND x = w) OR NOT (x < 3))` | `((NOT ((w + 0) <= 5)) AND x = w AND x < 3) OR id = 7` |
|----------------------------------------------|-------------------|-------------------------------------------|---------------------------------------------------------------|------------------------------------------------------|--------------------------------------------------------|
| CockroachDB 26.4.2                           | ✅                | ❌/✅                                     | ❌                                                            | ❌                                                   | ❌                                                     |
| Elasticsearch 9.6.0                          | ✅                | ✅                                        | n/a                                                           | 🚫                                                   | 🚫                                                     |
| MongoDB 9.0.9                                | ❌/✅             | ❌/✅                                     | n/a                                                           | ❌                                                   | ❌/✅                                                  |
| PostgreSQL 19.0 with constraint_exclusion on | ✅                | ❌/✅                                     | ❌                                                            | ❌                                                   | ❌/✅                                                  |
| MySQL 26.10.0                                | ❌/✅             | ❌/✅                                     | ❌                                                            | ❌                                                   | ❌/✅                                                  |
| MariaDB 13.1.2                               | ❌/✅             | ❌/✅                                     | ❌                                                            | ❌/🟡                                                | ❌/✅                                                  |
| Calcite 1.42.0                               | ✅                | ❌                                        | n/a                                                           | ❌                                                   | ❌                                                     |
| DataFusion 56.0.0                            | ✅                | ❌                                        | n/a                                                           | ❌                                                   | ❌                                                     |
| DuckDB 2.0.1                                 | ✅                | ❌                                        | ✅ stats                                                      | ✅                                                   | ❌                                                     |
| PostgreSQL 19.0                              | ❌/🟡             | ❌/✅                                     | ❌                                                            | ❌                                                   | ❌/✅                                                  |
| Hyper 0.0.27579                              | ✅                | ❌                                        | n/a                                                           | ❌                                                   | ❌                                                     |
| SQLite 3.55.0                                | ❌                | ❌/✅                                     | ❌                                                            | ❌                                                   | ❌                                                     |
| ClickHouse 26.11.16.15                       | ✅                | ❌                                        | ❌                                                            | ❌                                                   | ❌                                                     |
| Reference (online) against Z3                | ✅                | ✅                                        | ✅                                                            | ✅                                                   | ✅                                                     |
| Reference verdict                            | unsatisfiable     | satisfiable                               | unsatisfiable                                                 | unsatisfiable                                        | satisfiable                                            |
| Redundant leaves                             | none              | 2                                         | none                                                          | none                                                 | 3                                                      |

**Seed: integer**

| Engine                                       | `x > 1 AND x < 2` | `(x > 1 OR id = 7) AND (x < 2 OR id = 7)` | `((w > 1) AND x = w AND x < 2) AND y >= 0` | `(((w + 0) > 1) AND x = w AND (x < 2 OR length(s) > 5)) OR...` | `NOT (NOT ((NOT ((w + 0) <= 1)) AND n = w) OR NOT (n < 2))` |
|----------------------------------------------|-------------------|-------------------------------------------|--------------------------------------------|----------------------------------------------------------------|-------------------------------------------------------------|
| CockroachDB 26.4.2                           | ✅                | ❌/✅                                     | ❌                                         | ❌                                                             | ❌                                                          |
| Elasticsearch 9.6.0                          | 🟡                | ✅                                        | 🚫                                         | n/a                                                            | 🚫                                                          |
| MongoDB 9.0.9                                | ❌/🟡             | ❌/✅                                     | ❌                                         | n/a                                                            | ❌                                                          |
| PostgreSQL 19.0 with constraint_exclusion on | ❌/🟡             | ❌/✅                                     | ❌                                         | ❌                                                             | ❌                                                          |
| MySQL 26.10.0                                | ❌/🟡             | ❌/✅                                     | ❌/🟡                                      | ❌                                                             | ❌                                                          |
| MariaDB 13.1.2                               | ❌/🟡             | ❌/✅                                     | ❌/🟡                                      | ❌                                                             | ❌                                                          |
| Calcite 1.42.0                               | ❌                | ❌                                        | ❌                                         | n/a                                                            | ❌                                                          |
| DataFusion 56.0.0                            | ❌                | ❌                                        | ❌                                         | n/a                                                            | ❌                                                          |
| DuckDB 2.0.1                                 | ❌                | ❌                                        | ❌                                         | ❌                                                             | ❌                                                          |
| PostgreSQL 19.0                              | ❌/🟡             | ❌/✅                                     | ❌                                         | ❌                                                             | ❌                                                          |
| Hyper 0.0.27579                              | ❌                | ❌                                        | ❌                                         | n/a                                                            | ❌                                                          |
| SQLite 3.55.0                                | ❌                | ❌/✅                                     | ❌                                         | ❌                                                             | ❌                                                          |
| ClickHouse 26.11.16.15                       | ❌                | ❌                                        | ❌                                         | ❌                                                             | ❌                                                          |
| Reference (online) against Z3                | ✅                | ✅                                        | ✅                                         | ✅                                                             | ✅                                                          |
| Reference verdict                            | unsatisfiable     | satisfiable                               | unsatisfiable                              | satisfiable                                                    | unsatisfiable                                               |
| Redundant leaves                             | none              | 2                                         | none                                       | 4                                                              | none                                                        |

**Seed: set**

| Engine                                       | `(x IN (1, 2) AND x IN (3, 4)) AND y >= 0` | `NOT (NOT (x IN (1, 2)) OR NOT (x IN (3, 4)))` | `((w IN (1, 2)) AND x = w OR id = 7) AND (x IN (3, 4) OR i...` | `((w + 0) IN (1, 2)) AND n = w AND (n IN (3, 4) OR length(...` | `((NOT (NOT (w + 0) IN (1, 2))) AND x = w AND x IN (3, 4))...` |
|----------------------------------------------|--------------------------------------------|------------------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------|
| CockroachDB 26.4.2                           | ✅                                         | ✅                                             | ❌/✅                                                          | ❌                                                             | ❌/✅                                                          |
| Elasticsearch 9.6.0                          | ❌                                         | ❌                                             | 🚫                                                             | n/a                                                            | 🚫                                                             |
| MongoDB 9.0.9                                | ❌/✅                                      | ❌/✅                                          | ❌/✅                                                          | n/a                                                            | 🚫                                                             |
| PostgreSQL 19.0 with constraint_exclusion on | ✅                                         | ✅                                             | ❌/✅                                                          | ❌                                                             | ❌/✅                                                          |
| MySQL 26.10.0                                | ❌/✅                                      | ❌/✅                                          | ❌/✅                                                          | ❌                                                             | ❌/✅                                                          |
| MariaDB 13.1.2                               | ❌/✅                                      | ❌/✅                                          | ❌/✅                                                          | ❌                                                             | ❌/✅                                                          |
| Calcite 1.42.0                               | ✅                                         | ✅                                             | ❌                                                             | n/a                                                            | ❌                                                             |
| DataFusion 56.0.0                            | ✅                                         | ✅                                             | ❌                                                             | n/a                                                            | ❌                                                             |
| DuckDB 2.0.1                                 | ❌                                         | ❌                                             | ❌                                                             | ❌                                                             | ❌                                                             |
| PostgreSQL 19.0                              | ❌/🟡                                      | ❌/🟡                                          | ❌/✅                                                          | ❌                                                             | ❌/✅                                                          |
| Hyper 0.0.27579                              | ❌                                         | ❌                                             | ❌                                                             | n/a                                                            | ❌                                                             |
| SQLite 3.55.0                                | ❌                                         | ❌                                             | ❌                                                             | ❌                                                             | ❌                                                             |
| ClickHouse 26.11.16.15                       | ❌                                         | ❌                                             | ❌                                                             | ❌                                                             | ❌                                                             |
| Reference (online) against Z3                | ✅                                         | ✅                                             | ✅                                                             | ✅                                                             | ✅                                                             |
| Reference verdict                            | unsatisfiable                              | unsatisfiable                                  | satisfiable                                                    | unsatisfiable                                                  | satisfiable                                                    |
| Redundant leaves                             | none                                       | none                                           | 3                                                              | none                                                           | 3                                                              |

**Seed: substitution**

| Engine                                       | `NOT (NOT (x = 1) OR NOT (x <> 1))` | `(n = 1 OR id = 7) AND ((n <> 1 OR length(s) > 5) OR id = 7)` | `(w = 1) AND x = w AND x <> 1` | `(((w + 0) = 1) AND x = w AND x <> 1) AND y >= 0` | `((NOT ((w + 0) <> 1)) AND x = w AND x <> 1) OR id = 7` |
|----------------------------------------------|-------------------------------------|---------------------------------------------------------------|--------------------------------|---------------------------------------------------|---------------------------------------------------------|
| CockroachDB 26.4.2                           | ✅                                  | ❌                                                            | ✅                             | ✅                                                | ❌/✅                                                   |
| Elasticsearch 9.6.0                          | ✅                                  | n/a                                                           | 🚫                             | 🚫                                                | 🚫                                                      |
| MongoDB 9.0.9                                | ✅                                  | n/a                                                           | ❌                             | ❌                                                | ❌                                                      |
| PostgreSQL 19.0 with constraint_exclusion on | ✅                                  | ❌                                                            | ✅                             | ❌                                                | ❌                                                      |
| MySQL 26.10.0                                | ✅                                  | ❌                                                            | ✅                             | ❌                                                | ❌                                                      |
| MariaDB 13.1.2                               | ✅                                  | ❌                                                            | ✅                             | ❌                                                | ❌                                                      |
| Calcite 1.42.0                               | ✅                                  | n/a                                                           | ❌                             | ❌                                                | ❌                                                      |
| DataFusion 56.0.0                            | ✅                                  | n/a                                                           | ❌                             | ❌                                                | ❌                                                      |
| DuckDB 2.0.1                                 | ✅                                  | ❌                                                            | ✅                             | ✅                                                | ❌                                                      |
| PostgreSQL 19.0                              | ❌                                  | ❌                                                            | ❌                             | ❌                                                | ❌                                                      |
| Hyper 0.0.27579                              | ✅                                  | n/a                                                           | ❌                             | ❌                                                | ❌                                                      |
| SQLite 3.55.0                                | ❌                                  | ❌                                                            | ❌                             | ❌                                                | ❌                                                      |
| ClickHouse 26.11.16.15                       | ❌                                  | ❌                                                            | ✅                             | ❌                                                | ❌                                                      |
| Reference (online) against Z3                | ✅                                  | ✅                                                            | ✅                             | ✅                                                | ✅                                                      |
| Reference verdict                            | unsatisfiable                       | satisfiable                                                   | unsatisfiable                  | unsatisfiable                                     | satisfiable                                             |
| Redundant leaves                             | none                                | 3                                                             | none                           | none                                              | 3                                                       |

**Seed: cycle**

| Engine                                       | `(n < y AND y < n) OR id = 7` | `(x < y OR id = 7) AND (y < x OR id = 7)` | `(w < y) AND x = w AND y < x` | `(((w + 0) < y) AND x = w AND y < x) AND y >= 0` | `NOT (NOT ((NOT ((w + 0) >= y)) AND x = w) OR NOT ((y < x ...` |
|----------------------------------------------|-------------------------------|-------------------------------------------|-------------------------------|--------------------------------------------------|----------------------------------------------------------------|
| CockroachDB 26.4.2                           | ❌                            | ❌                                        | ❌                            | ❌                                               | ❌                                                             |
| Elasticsearch 9.6.0                          | 🚫                            | 🚫                                        | 🚫                            | 🚫                                               | n/a                                                            |
| MongoDB 9.0.9                                | ❌                            | ❌                                        | ❌                            | ❌                                               | n/a                                                            |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                            | ❌                                        | ❌                            | ❌                                               | ❌                                                             |
| MySQL 26.10.0                                | ❌                            | ❌                                        | ❌                            | ❌                                               | ❌                                                             |
| MariaDB 13.1.2                               | ❌                            | ❌                                        | ❌                            | ❌                                               | ❌                                                             |
| Calcite 1.42.0                               | ❌                            | ❌                                        | ❌                            | ❌                                               | n/a                                                            |
| DataFusion 56.0.0                            | ❌                            | ❌                                        | ❌                            | ❌                                               | n/a                                                            |
| DuckDB 2.0.1                                 | ❌                            | ❌                                        | ❌                            | ❌                                               | ❌                                                             |
| PostgreSQL 19.0                              | ❌                            | ❌                                        | ❌                            | ❌                                               | ❌                                                             |
| Hyper 0.0.27579                              | ❌                            | ❌                                        | ❌                            | ❌                                               | n/a                                                            |
| SQLite 3.55.0                                | ❌                            | ❌                                        | ❌                            | ❌                                               | ❌                                                             |
| ClickHouse 26.11.16.15                       | ❌                            | ❌                                        | ❌                            | ❌                                               | ❌                                                             |
| Reference (online) against Z3                | ✅                            | ✅                                        | ✅                            | ✅                                               | ✅                                                             |
| Reference verdict                            | satisfiable                   | satisfiable                               | unsatisfiable                 | unsatisfiable                                    | unsatisfiable                                                  |
| Redundant leaves                             | 2                             | 2                                         | none                          | none                                             | none                                                           |

**Seed: term-substitution**

| Engine                                       | `(n % 2 = 0 AND (n % 2 = 1 OR length(s) > 5)) AND y >= 0` | `NOT (NOT (x % 2 = 0) OR NOT (x % 2 = 1))` | `(w % 2 = 0) AND x = w AND x % 2 = 1` | `(((w + 0) % 2 = 0) AND x = w AND x % 2 = 1) OR id = 7` | `((NOT ((w + 0) % 2 <> 0)) AND x = w OR id = 7) AND (x % 2...` |
|----------------------------------------------|-----------------------------------------------------------|--------------------------------------------|---------------------------------------|---------------------------------------------------------|----------------------------------------------------------------|
| CockroachDB 26.4.2                           | ❌                                                        | ❌                                         | ❌                                    | ❌                                                      | ❌                                                             |
| Elasticsearch 9.6.0                          | n/a                                                       | ✅                                         | 🚫                                    | 🚫                                                      | 🚫                                                             |
| MongoDB 9.0.9                                | n/a                                                       | ❌                                         | ❌                                    | ❌                                                      | ❌                                                             |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                                                        | ✅                                         | ❌                                    | ❌                                                      | ❌                                                             |
| MySQL 26.10.0                                | ❌                                                        | ✅                                         | ❌                                    | ❌                                                      | ❌                                                             |
| MariaDB 13.1.2                               | ❌                                                        | ✅                                         | ❌                                    | ❌                                                      | ❌                                                             |
| Calcite 1.42.0                               | n/a                                                       | ✅                                         | ❌                                    | ❌                                                      | ❌                                                             |
| DataFusion 56.0.0                            | n/a                                                       | ✅                                         | ❌                                    | ❌                                                      | ❌                                                             |
| DuckDB 2.0.1                                 | ❌                                                        | ❌                                         | ✅                                    | ❌                                                      | ❌                                                             |
| PostgreSQL 19.0                              | ❌                                                        | ✅                                         | ❌                                    | ❌                                                      | ❌                                                             |
| Hyper 0.0.27579                              | n/a                                                       | ✅                                         | ❌                                    | ❌                                                      | ❌                                                             |
| SQLite 3.55.0                                | ❌                                                        | ❌                                         | ❌                                    | ❌                                                      | ❌                                                             |
| ClickHouse 26.11.16.15                       | ❌                                                        | ❌                                         | ❌                                    | ❌                                                      | ❌                                                             |
| Reference (online) against Z3                | ✅                                                        | ✅                                         | ✅                                    | ✅                                                      | ✅                                                             |
| Reference verdict                            | unsatisfiable                                             | unsatisfiable                              | unsatisfiable                         | satisfiable                                             | satisfiable                                                    |
| Redundant leaves                             | none                                                      | none                                       | none                                  | 3                                                       | 3                                                              |

**Seed: linear-int**

| Engine                                       | `(x + y = 1 AND x - y = 0) AND y >= 0` | `(x + y = 1 OR id = 7) AND (x - y = 0 OR id = 7)` | `((w + y = 1) AND n = w AND (n - y = 0 OR length(s) > 5)) ...` | `NOT (NOT (((w + 0) + y = 1) AND x = w) OR NOT (x - y = 0))` | `(NOT ((w + 0) + y <> 1)) AND x = w AND x - y = 0` |
|----------------------------------------------|----------------------------------------|---------------------------------------------------|----------------------------------------------------------------|--------------------------------------------------------------|----------------------------------------------------|
| CockroachDB 26.4.2                           | ❌                                     | ❌                                                | ❌                                                             | ❌                                                           | ❌                                                 |
| Elasticsearch 9.6.0                          | ❌                                     | ❌                                                | n/a                                                            | 🚫                                                           | 🚫                                                 |
| MongoDB 9.0.9                                | ❌                                     | ❌                                                | n/a                                                            | ❌                                                           | ❌                                                 |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                                     | ❌                                                | ❌                                                             | ❌                                                           | ❌                                                 |
| MySQL 26.10.0                                | ❌                                     | ❌                                                | ❌                                                             | ❌                                                           | ❌                                                 |
| MariaDB 13.1.2                               | ❌                                     | ❌                                                | ❌                                                             | ❌                                                           | ❌                                                 |
| Calcite 1.42.0                               | ❌                                     | ❌                                                | n/a                                                            | ❌                                                           | ❌                                                 |
| DataFusion 56.0.0                            | ❌                                     | ❌                                                | n/a                                                            | ❌                                                           | ❌                                                 |
| DuckDB 2.0.1                                 | ❌                                     | ❌                                                | ❌                                                             | ❌                                                           | ❌                                                 |
| PostgreSQL 19.0                              | ❌                                     | ❌                                                | ❌                                                             | ❌                                                           | ❌                                                 |
| Hyper 0.0.27579                              | ❌                                     | ❌                                                | n/a                                                            | ❌                                                           | ❌                                                 |
| SQLite 3.55.0                                | ❌                                     | ❌                                                | ❌                                                             | ❌                                                           | ❌                                                 |
| ClickHouse 26.11.16.15                       | ❌                                     | ❌                                                | ❌                                                             | ❌                                                           | ❌                                                 |
| Reference (online) against Z3                | ✅                                     | ✅                                                | ✅                                                             | ✅                                                           | ✅                                                 |
| Reference verdict                            | unsatisfiable                          | satisfiable                                       | satisfiable                                                    | unsatisfiable                                                | unsatisfiable                                      |
| Redundant leaves                             | none                                   | 2                                                 | 4                                                              | none                                                         | none                                               |

**Seed: like-prefix**

| Engine                                       | `(s LIKE '1%' AND s LIKE '2%') AND y >= 0` | `(s LIKE '1%' AND s LIKE '2%') OR id = 7` | `NOT (NOT (s LIKE '1%') OR NOT (s LIKE '2%'))` | `(s LIKE '1%' OR id = 7) AND (s LIKE '2%' OR id = 7)` | `NOT (NOT s LIKE '1%') AND (s LIKE '2%' OR length(s) > 5)` |
|----------------------------------------------|--------------------------------------------|-------------------------------------------|------------------------------------------------|-------------------------------------------------------|------------------------------------------------------------|
| CockroachDB 26.4.2                           | ✅                                         | ❌                                        | ✅                                             | ❌                                                    | ❌                                                         |
| Elasticsearch 9.6.0                          | ❌                                         | ✅                                        | ❌                                             | ✅                                                    | n/a                                                        |
| MongoDB 9.0.9                                | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | n/a                                                        |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | ❌                                                         |
| MySQL 26.10.0                                | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | ❌                                                         |
| MariaDB 13.1.2                               | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | ❌                                                         |
| Calcite 1.42.0                               | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | n/a                                                        |
| DataFusion 56.0.0                            | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | n/a                                                        |
| DuckDB 2.0.1                                 | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | ❌                                                         |
| PostgreSQL 19.0                              | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | ❌                                                         |
| Hyper 0.0.27579                              | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | n/a                                                        |
| SQLite 3.55.0                                | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | ❌                                                         |
| ClickHouse 26.11.16.15                       | ❌                                         | ❌                                        | ❌                                             | ❌                                                    | ❌                                                         |
| Reference (online) against Z3                | ✅                                         | ✅                                        | ✅                                             | ✅                                                    | ✅                                                         |
| Reference verdict                            | unsatisfiable                              | satisfiable                               | unsatisfiable                                  | satisfiable                                           | unsatisfiable                                              |
| Redundant leaves                             | none                                       | 2                                         | none                                           | 2                                                     | none                                                       |

**Seed: complement**

| Engine                                       | `p AND (NOT p OR length(s) > 5)` | `(p AND NOT p) AND y >= 0` | `(p AND NOT p) OR id = 7` | `(p OR id = 7) AND (NOT p OR id = 7)` | `NOT (NOT (NOT (NOT (p))) OR NOT (NOT p))` |
|----------------------------------------------|----------------------------------|----------------------------|---------------------------|---------------------------------------|--------------------------------------------|
| CockroachDB 26.4.2                           | ❌                               | ✅                         | ❌/✅                     | ❌/✅                                 | ✅                                         |
| Elasticsearch 9.6.0                          | n/a                              | ✅                         | ✅                        | ✅                                    | ✅                                         |
| MongoDB 9.0.9                                | n/a                              | ✅                         | ✅                        | ✅                                    | ✅                                         |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                               | ✅                         | ❌/✅                     | ❌                                    | ✅                                         |
| MySQL 26.10.0                                | ❌                               | ✅                         | ✅                        | ❌                                    | ✅                                         |
| MariaDB 13.1.2                               | ❌                               | ✅                         | ✅                        | ❌                                    | ✅                                         |
| Calcite 1.42.0                               | n/a                              | ✅                         | ❌                        | ❌                                    | ✅                                         |
| DataFusion 56.0.0                            | n/a                              | ✅                         | ❌                        | ❌                                    | ✅                                         |
| DuckDB 2.0.1                                 | ❌                               | ❌                         | ❌                        | ❌                                    | ❌                                         |
| PostgreSQL 19.0                              | ❌                               | ❌/🟡                      | ❌/✅                     | ❌                                    | ❌/🟡                                      |
| Hyper 0.0.27579                              | n/a                              | ❌                         | ❌                        | ❌                                    | ❌                                         |
| SQLite 3.55.0                                | ❌                               | ❌                         | ❌                        | ❌                                    | ❌                                         |
| ClickHouse 26.11.16.15                       | ❌                               | ❌                         | ❌                        | ❌                                    | ❌                                         |
| Reference (online) against Z3                | ✅                               | ✅                         | ✅                        | ✅                                    | ✅                                         |
| Reference verdict                            | unsatisfiable                    | unsatisfiable              | satisfiable               | satisfiable                           | unsatisfiable                              |
| Redundant leaves                             | none                             | none                       | 2                         | 2                                     | none                                       |

**Seed: implied**

| Engine                                       | `x > 5 AND x > 3` | `NOT (NOT (x > 5) OR NOT (x > 3))` | `((w > 5) AND x = w AND x > 3) OR id = 7` | `(((w + 0) > 5) AND n = w OR id = 7) AND (n > 3 OR id = 7)` | `((NOT ((w + 0) <= 5)) AND x = w AND x > 3) AND y >= 0` |
|----------------------------------------------|-------------------|------------------------------------|-------------------------------------------|-------------------------------------------------------------|---------------------------------------------------------|
| CockroachDB 26.4.2                           | ❌/✅             | ❌/✅                              | n/a                                       | ❌                                                          | ❌                                                      |
| Elasticsearch 9.6.0                          | ✅                | ✅                                 | 🚫                                        | 🚫                                                          | 🚫                                                      |
| MongoDB 9.0.9                                | ❌                | ❌                                 | n/a                                       | ❌                                                          | ❌                                                      |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                | ❌                                 | n/a                                       | ❌                                                          | ❌                                                      |
| MySQL 26.10.0                                | ❌                | ❌                                 | n/a                                       | ❌                                                          | ❌                                                      |
| MariaDB 13.1.2                               | ❌                | ❌                                 | n/a                                       | ❌                                                          | ❌                                                      |
| Calcite 1.42.0                               | ✅                | ✅                                 | n/a                                       | ❌                                                          | ❌                                                      |
| DataFusion 56.0.0                            | ✅                | ✅                                 | n/a                                       | ❌                                                          | ❌                                                      |
| DuckDB 2.0.1                                 | ✅                | ✅                                 | n/a                                       | ❌                                                          | ❌                                                      |
| PostgreSQL 19.0                              | ❌                | ❌                                 | n/a                                       | ❌                                                          | ❌                                                      |
| Hyper 0.0.27579                              | ✅                | ✅                                 | n/a                                       | ❌                                                          | ❌                                                      |
| SQLite 3.55.0                                | ❌                | ❌                                 | n/a                                       | ✅                                                          | ❌                                                      |
| ClickHouse 26.11.16.15                       | ✅                | ❌                                 | n/a                                       | ❌                                                          | ❌                                                      |
| Reference (online) against Z3                | ✅                | ✅                                 | ✅                                        | ✅                                                          | ✅                                                      |
| Reference verdict                            | satisfiable       | satisfiable                        | satisfiable                               | satisfiable                                                 | satisfiable                                             |
| Redundant leaves                             | 1                 | 1                                  | 1                                         | 2                                                           | 1                                                       |

**Seed: valid**

| Engine                                       | `n > 5 OR n <= 5` | `(x > 5 OR x <= 5) OR id = 7` | `((x + 0) > 5 OR x <= 5) AND y >= 0` | `NOT (NOT (NOT ((x + 0) <= 5)) AND NOT (x <= 5))` |
|----------------------------------------------|-------------------|-------------------------------|--------------------------------------|---------------------------------------------------|
| CockroachDB 26.4.2                           | ✅                | ❌                            | ❌                                   | ❌                                                |
| Elasticsearch 9.6.0                          | ✅                | ❌                            | ❌                                   | ❌                                                |
| MongoDB 9.0.9                                | ✅                | ❌                            | ❌                                   | ❌                                                |
| PostgreSQL 19.0 with constraint_exclusion on | ✅                | ❌                            | ❌                                   | ❌                                                |
| MySQL 26.10.0                                | ✅                | ❌                            | ❌                                   | ❌                                                |
| MariaDB 13.1.2                               | ✅                | ❌                            | ❌                                   | ❌                                                |
| Calcite 1.42.0                               | ✅                | ❌                            | ✅                                   | ❌                                                |
| DataFusion 56.0.0                            | ✅                | ❌                            | ❌                                   | ❌                                                |
| DuckDB 2.0.1                                 | ✅                | ❌                            | ❌                                   | ❌                                                |
| PostgreSQL 19.0                              | ✅                | ❌                            | ❌                                   | ❌                                                |
| Hyper 0.0.27579                              | ✅                | ❌                            | ❌                                   | ❌                                                |
| SQLite 3.55.0                                | ✅                | ❌                            | ❌                                   | ❌                                                |
| ClickHouse 26.11.16.15                       | ✅                | ❌                            | ❌                                   | ❌                                                |
| Reference (online) against Z3                | ✅                | ✅                            | ✅                                   | ✅                                                |
| Reference verdict                            | satisfiable       | valid                         | satisfiable                          | valid                                             |
| Redundant leaves                             | none              | none                          | 2                                    | none                                              |

**Optimal, of the probes judged**

| Engine                                       | Optimal         |
|----------------------------------------------|-----------------|
| CockroachDB 26.4.2                           | 21 of 53 (40%)  |
| Elasticsearch 9.6.0                          | 14 of 45 (31%)  |
| MongoDB 9.0.9                                | 13 of 44 (30%)  |
| PostgreSQL 19.0 with constraint_exclusion on | 15 of 53 (28%)  |
| MySQL 26.10.0                                | 15 of 53 (28%)  |
| MariaDB 13.1.2                               | 15 of 53 (28%)  |
| Calcite 1.42.0                               | 11 of 44 (25%)  |
| DataFusion 56.0.0                            | 10 of 44 (23%)  |
| DuckDB 2.0.1                                 | 10 of 53 (19%)  |
| PostgreSQL 19.0                              | 8 of 53 (15%)   |
| Hyper 0.0.27579                              | 6 of 44 (14%)   |
| SQLite 3.55.0                                | 4 of 53 (8%)    |
| ClickHouse 26.11.16.15                       | 4 of 53 (8%)    |
| Reference (online)                           | 54 of 54 (100%) |

**Optimal by seed**

| Engine                                       | seed=interval | seed=integer  | seed=set      | seed=substitution | seed=cycle    | seed=term-substitution | seed=linear-int | seed=like-prefix | seed=complement | seed=implied  | seed=valid    |
|----------------------------------------------|---------------|---------------|---------------|-------------------|---------------|------------------------|-----------------|------------------|-----------------|---------------|---------------|
| CockroachDB 26.4.2                           | 2 of 5 (40%)  | 2 of 5 (40%)  | 4 of 5 (80%)  | 4 of 5 (80%)      | 0 of 5 (0%)   | 0 of 5 (0%)            | 0 of 5 (0%)     | 2 of 5 (40%)     | 4 of 5 (80%)    | 2 of 4 (50%)  | 1 of 4 (25%)  |
| Elasticsearch 9.6.0                          | 2 of 4 (50%)  | 1 of 4 (25%)  | 0 of 4 (0%)   | 1 of 4 (25%)      | 0 of 4 (0%)   | 1 of 4 (25%)           | 0 of 4 (0%)     | 2 of 4 (50%)     | 4 of 4 (100%)   | 2 of 5 (40%)  | 1 of 4 (25%)  |
| MongoDB 9.0.9                                | 3 of 4 (75%)  | 1 of 4 (25%)  | 3 of 4 (75%)  | 1 of 4 (25%)      | 0 of 4 (0%)   | 0 of 4 (0%)            | 0 of 4 (0%)     | 0 of 4 (0%)      | 4 of 4 (100%)   | 0 of 4 (0%)   | 1 of 4 (25%)  |
| PostgreSQL 19.0 with constraint_exclusion on | 3 of 5 (60%)  | 1 of 5 (20%)  | 4 of 5 (80%)  | 2 of 5 (40%)      | 0 of 5 (0%)   | 1 of 5 (20%)           | 0 of 5 (0%)     | 0 of 5 (0%)      | 3 of 5 (60%)    | 0 of 4 (0%)   | 1 of 4 (25%)  |
| MySQL 26.10.0                                | 3 of 5 (60%)  | 1 of 5 (20%)  | 4 of 5 (80%)  | 2 of 5 (40%)      | 0 of 5 (0%)   | 1 of 5 (20%)           | 0 of 5 (0%)     | 0 of 5 (0%)      | 3 of 5 (60%)    | 0 of 4 (0%)   | 1 of 4 (25%)  |
| MariaDB 13.1.2                               | 3 of 5 (60%)  | 1 of 5 (20%)  | 4 of 5 (80%)  | 2 of 5 (40%)      | 0 of 5 (0%)   | 1 of 5 (20%)           | 0 of 5 (0%)     | 0 of 5 (0%)      | 3 of 5 (60%)    | 0 of 4 (0%)   | 1 of 4 (25%)  |
| Calcite 1.42.0                               | 1 of 4 (25%)  | 0 of 4 (0%)   | 2 of 4 (50%)  | 1 of 4 (25%)      | 0 of 4 (0%)   | 1 of 4 (25%)           | 0 of 4 (0%)     | 0 of 4 (0%)      | 2 of 4 (50%)    | 2 of 4 (50%)  | 2 of 4 (50%)  |
| DataFusion 56.0.0                            | 1 of 4 (25%)  | 0 of 4 (0%)   | 2 of 4 (50%)  | 1 of 4 (25%)      | 0 of 4 (0%)   | 1 of 4 (25%)           | 0 of 4 (0%)     | 0 of 4 (0%)      | 2 of 4 (50%)    | 2 of 4 (50%)  | 1 of 4 (25%)  |
| DuckDB 2.0.1                                 | 3 of 5 (60%)  | 0 of 5 (0%)   | 0 of 5 (0%)   | 3 of 5 (60%)      | 0 of 5 (0%)   | 1 of 5 (20%)           | 0 of 5 (0%)     | 0 of 5 (0%)      | 0 of 5 (0%)     | 2 of 4 (50%)  | 1 of 4 (25%)  |
| PostgreSQL 19.0                              | 2 of 5 (40%)  | 1 of 5 (20%)  | 2 of 5 (40%)  | 0 of 5 (0%)       | 0 of 5 (0%)   | 1 of 5 (20%)           | 0 of 5 (0%)     | 0 of 5 (0%)      | 1 of 5 (20%)    | 0 of 4 (0%)   | 1 of 4 (25%)  |
| Hyper 0.0.27579                              | 1 of 4 (25%)  | 0 of 4 (0%)   | 0 of 4 (0%)   | 1 of 4 (25%)      | 0 of 4 (0%)   | 1 of 4 (25%)           | 0 of 4 (0%)     | 0 of 4 (0%)      | 0 of 4 (0%)     | 2 of 4 (50%)  | 1 of 4 (25%)  |
| SQLite 3.55.0                                | 1 of 5 (20%)  | 1 of 5 (20%)  | 0 of 5 (0%)   | 0 of 5 (0%)       | 0 of 5 (0%)   | 0 of 5 (0%)            | 0 of 5 (0%)     | 0 of 5 (0%)      | 0 of 5 (0%)     | 1 of 4 (25%)  | 1 of 4 (25%)  |
| ClickHouse 26.11.16.15                       | 1 of 5 (20%)  | 0 of 5 (0%)   | 0 of 5 (0%)   | 1 of 5 (20%)      | 0 of 5 (0%)   | 0 of 5 (0%)            | 0 of 5 (0%)     | 0 of 5 (0%)      | 0 of 5 (0%)     | 1 of 4 (25%)  | 1 of 4 (25%)  |
| Reference (online)                           | 5 of 5 (100%) | 5 of 5 (100%) | 5 of 5 (100%) | 5 of 5 (100%)     | 5 of 5 (100%) | 5 of 5 (100%)          | 5 of 5 (100%)   | 5 of 5 (100%)    | 5 of 5 (100%)   | 5 of 5 (100%) | 4 of 4 (100%) |

**Optimal by form**

| Engine                                       | form=top        | form=distribute | form=conjunct   | form=demorgan   | form=or-arm     |
|----------------------------------------------|-----------------|-----------------|-----------------|-----------------|-----------------|
| CockroachDB 26.4.2                           | 5 of 11 (45%)   | 4 of 10 (40%)   | 4 of 11 (36%)   | 5 of 11 (45%)   | 3 of 10 (30%)   |
| Elasticsearch 9.6.0                          | 3 of 8 (38%)    | 4 of 9 (44%)    | 1 of 9 (11%)    | 4 of 10 (40%)   | 2 of 9 (22%)    |
| MongoDB 9.0.9                                | 2 of 8 (25%)    | 4 of 9 (44%)    | 2 of 9 (22%)    | 3 of 10 (30%)   | 2 of 8 (25%)    |
| PostgreSQL 19.0 with constraint_exclusion on | 3 of 11 (27%)   | 3 of 10 (30%)   | 2 of 11 (18%)   | 4 of 11 (36%)   | 3 of 10 (30%)   |
| MySQL 26.10.0                                | 3 of 11 (27%)   | 3 of 10 (30%)   | 2 of 11 (18%)   | 4 of 11 (36%)   | 3 of 10 (30%)   |
| MariaDB 13.1.2                               | 3 of 11 (27%)   | 3 of 10 (30%)   | 2 of 11 (18%)   | 4 of 11 (36%)   | 3 of 10 (30%)   |
| Calcite 1.42.0                               | 3 of 8 (38%)    | 0 of 9 (0%)     | 3 of 9 (33%)    | 5 of 10 (50%)   | 0 of 8 (0%)     |
| DataFusion 56.0.0                            | 3 of 8 (38%)    | 0 of 9 (0%)     | 2 of 9 (22%)    | 5 of 10 (50%)   | 0 of 8 (0%)     |
| DuckDB 2.0.1                                 | 5 of 11 (45%)   | 0 of 10 (0%)    | 2 of 11 (18%)   | 3 of 11 (27%)   | 0 of 10 (0%)    |
| PostgreSQL 19.0                              | 1 of 11 (9%)    | 3 of 10 (30%)   | 0 of 11 (0%)    | 1 of 11 (9%)    | 3 of 10 (30%)   |
| Hyper 0.0.27579                              | 3 of 8 (38%)    | 0 of 9 (0%)     | 0 of 9 (0%)     | 3 of 10 (30%)   | 0 of 8 (0%)     |
| SQLite 3.55.0                                | 1 of 11 (9%)    | 3 of 10 (30%)   | 0 of 11 (0%)    | 0 of 11 (0%)    | 0 of 10 (0%)    |
| ClickHouse 26.11.16.15                       | 4 of 11 (36%)   | 0 of 10 (0%)    | 0 of 11 (0%)    | 0 of 11 (0%)    | 0 of 10 (0%)    |
| Reference (online)                           | 11 of 11 (100%) | 10 of 10 (100%) | 11 of 11 (100%) | 11 of 11 (100%) | 11 of 11 (100%) |

**Optimal by nulls**

| Engine                                       | nulls=no        | nulls=yes     |
|----------------------------------------------|-----------------|---------------|
| CockroachDB 26.4.2                           | 20 of 44 (45%)  | 1 of 9 (11%)  |
| Elasticsearch 9.6.0                          | 13 of 41 (32%)  | 1 of 4 (25%)  |
| MongoDB 9.0.9                                | 12 of 40 (30%)  | 1 of 4 (25%)  |
| PostgreSQL 19.0 with constraint_exclusion on | 14 of 44 (32%)  | 1 of 9 (11%)  |
| MySQL 26.10.0                                | 14 of 44 (32%)  | 1 of 9 (11%)  |
| MariaDB 13.1.2                               | 14 of 44 (32%)  | 1 of 9 (11%)  |
| Calcite 1.42.0                               | 10 of 40 (25%)  | 1 of 4 (25%)  |
| DataFusion 56.0.0                            | 9 of 40 (22%)   | 1 of 4 (25%)  |
| DuckDB 2.0.1                                 | 8 of 44 (18%)   | 2 of 9 (22%)  |
| PostgreSQL 19.0                              | 7 of 44 (16%)   | 1 of 9 (11%)  |
| Hyper 0.0.27579                              | 5 of 40 (12%)   | 1 of 4 (25%)  |
| SQLite 3.55.0                                | 2 of 44 (5%)    | 2 of 9 (22%)  |
| ClickHouse 26.11.16.15                       | 3 of 44 (7%)    | 1 of 9 (11%)  |
| Reference (online)                           | 45 of 45 (100%) | 9 of 9 (100%) |

**Optimal by premise**

| Engine                                       | premise=none    | premise=check |
|----------------------------------------------|-----------------|---------------|
| CockroachDB 26.4.2                           | 21 of 44 (48%)  | 0 of 9 (0%)   |
| Elasticsearch 9.6.0                          | 14 of 45 (31%)  | none judged   |
| MongoDB 9.0.9                                | 13 of 44 (30%)  | none judged   |
| PostgreSQL 19.0 with constraint_exclusion on | 15 of 44 (34%)  | 0 of 9 (0%)   |
| MySQL 26.10.0                                | 15 of 44 (34%)  | 0 of 9 (0%)   |
| MariaDB 13.1.2                               | 15 of 44 (34%)  | 0 of 9 (0%)   |
| Calcite 1.42.0                               | 11 of 44 (25%)  | none judged   |
| DataFusion 56.0.0                            | 10 of 44 (23%)  | none judged   |
| DuckDB 2.0.1                                 | 9 of 44 (20%)   | 1 of 9 (11%)  |
| PostgreSQL 19.0                              | 8 of 44 (18%)   | 0 of 9 (0%)   |
| Hyper 0.0.27579                              | 6 of 44 (14%)   | none judged   |
| SQLite 3.55.0                                | 4 of 44 (9%)    | 0 of 9 (0%)   |
| ClickHouse 26.11.16.15                       | 4 of 44 (9%)    | 0 of 9 (0%)   |
| Reference (online)                           | 45 of 45 (100%) | 9 of 9 (100%) |

**Optimal by depth**

| Engine                                       | depth=0         | depth=1         | depth=2       | depth=3       |
|----------------------------------------------|-----------------|-----------------|---------------|---------------|
| CockroachDB 26.4.2                           | 15 of 26 (58%)  | 3 of 10 (30%)   | 1 of 9 (11%)  | 2 of 8 (25%)  |
| Elasticsearch 9.6.0                          | 13 of 23 (57%)  | 1 of 8 (12%)    | 0 of 7 (0%)   | 0 of 7 (0%)   |
| MongoDB 9.0.9                                | 10 of 23 (43%)  | 2 of 7 (29%)    | 0 of 7 (0%)   | 1 of 7 (14%)  |
| PostgreSQL 19.0 with constraint_exclusion on | 10 of 26 (38%)  | 3 of 10 (30%)   | 0 of 9 (0%)   | 2 of 8 (25%)  |
| MySQL 26.10.0                                | 10 of 26 (38%)  | 3 of 10 (30%)   | 0 of 9 (0%)   | 2 of 8 (25%)  |
| MariaDB 13.1.2                               | 10 of 26 (38%)  | 3 of 10 (30%)   | 0 of 9 (0%)   | 2 of 8 (25%)  |
| Calcite 1.42.0                               | 9 of 23 (39%)   | 2 of 7 (29%)    | 0 of 7 (0%)   | 0 of 7 (0%)   |
| DataFusion 56.0.0                            | 9 of 23 (39%)   | 1 of 7 (14%)    | 0 of 7 (0%)   | 0 of 7 (0%)   |
| DuckDB 2.0.1                                 | 5 of 26 (19%)   | 3 of 10 (30%)   | 2 of 9 (22%)  | 0 of 8 (0%)   |
| PostgreSQL 19.0                              | 5 of 26 (19%)   | 1 of 10 (10%)   | 0 of 9 (0%)   | 2 of 8 (25%)  |
| Hyper 0.0.27579                              | 6 of 23 (26%)   | 0 of 7 (0%)     | 0 of 7 (0%)   | 0 of 7 (0%)   |
| SQLite 3.55.0                                | 3 of 26 (12%)   | 0 of 10 (0%)    | 1 of 9 (11%)  | 0 of 8 (0%)   |
| ClickHouse 26.11.16.15                       | 3 of 26 (12%)   | 1 of 10 (10%)   | 0 of 9 (0%)   | 0 of 8 (0%)   |
| Reference (online)                           | 26 of 26 (100%) | 11 of 11 (100%) | 9 of 9 (100%) | 8 of 8 (100%) |

What the composed probes show:

- Every engine plans a smaller share of the composed probes optimally than
  of the single-axis ones. Calcite drops from 30 of 52 to 11 of 44, DuckDB
  from 29 of 57 to 10 of 53, Hyper from 23 of 52 to 6 of 44, and ClickHouse
  from 23 of 57 to 4 of 53. CockroachDB holds up best, from 31 of 57 to 21
  of 53.
- Rules stop chaining after one rewrite. With two rewrites in front of the
  seed no engine plans more than 2 of 9 optimally, and the few passes at
  depth 3 are probes in an `OR id = 7` arm, where an index lookup on `id` is
  the best plan anyway.
- DuckDB, SQLite, ClickHouse, Calcite, and Hyper plan none of the probes
  inside an `OR id = 7` arm or written to need distribution, although they
  catch the same contradictions at the top level.
- Writing a seed as NOT of the negated seed costs little in engines that push
  NOT down first: DataFusion and Calcite each get 5 of 10. ClickHouse and
  SQLite get none of 11.
- Of the 9 probes that need the CHECK constraint, only DuckDB plans one
  optimally.
- No engine catches a contradiction between differences (`x < y AND y < x`)
  or one in integer arithmetic in any composed probe, and only CockroachDB
  and Elasticsearch catch the LIKE contradiction, in 2 probes each.
- The composed set found a miss in the reference: `online` treated
  `(x + 0) % 2` and `x % 2` as different terms, so it called
  `(x + 0) % 2 = 0 AND x % 2 = 1` satisfiable. `python/translate.py`
  names a function's argument by the one variable or constant it equals,
  and `CompositionTest` in `python/test_reference.py` checks that `online`
  reaches Z3's verdict on every composed probe.

### Case-split results

No engine returned a wrong count on `case-split.sql`, and `online` and Z3
agree on every verdict and redundant leaf.

```
PROBES=case-split.sql DELPHI=./delphi results/run.sh results/2026-12-13/case-split duckdb sqlite \
  datafusion clickhouse postgres mysql mariadb calcite hyper mongodb cockroach elasticsearch \
  online online-nocheck z3
python results/table.py results/2026-12-13/case-split case-split.sql
```

**Columns: one**

| Engine                                       | `x IN (1, 2) AND x > 0` | `(x < 18 OR x > 65) AND x <> 30` | `x IN (1, 2) AND x NOT IN (3, 4)` | `(x = 1 OR x = 2) AND (x = 2 OR x = 3) AND x <> 2` |
|----------------------------------------------|-------------------------|----------------------------------|-----------------------------------|----------------------------------------------------|
| Calcite 1.42.0                               | ✅                      | ✅                               | ✅                                | ✅                                                 |
| DataFusion 56.0.0                            | ❌                      | ❌                               | ✅                                | ✅                                                 |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                      | ❌                               | ❌/✅                             | ✅                                                 |
| MongoDB 9.0.9                                | ❌                      | ❌                               | ❌                                | ❌/✅                                              |
| PostgreSQL 19.0                              | ❌                      | ❌                               | ❌/✅                             | ❌                                                 |
| CockroachDB 26.4.2                           | ❌/✅                   | ❌/➖                            | ❌                                | ✅                                                 |
| Elasticsearch 9.6.0                          | ❌                      | ❌                               | ❌                                | ✅                                                 |
| MySQL 26.10.0                                | ❌                      | ❌                               | ❌                                | ❌/✅                                              |
| MariaDB 13.1.2                               | ❌                      | ❌                               | ❌                                | ❌/✅                                              |
| Hyper 0.0.27579                              | ❌                      | ✅                               | ❌                                | ❌                                                 |
| DuckDB 2.0.1                                 | ❌                      | ❌                               | ❌                                | ❌                                                 |
| SQLite 3.55.0                                | ❌                      | ❌                               | ❌                                | ❌                                                 |
| ClickHouse 26.11.16.15                       | ❌                      | ❌                               | ❌                                | ❌                                                 |
| Reference (online) against Z3                | ✅                      | ✅                               | ✅                                | ✅                                                 |
| Reference verdict                            | satisfiable             | satisfiable                      | satisfiable                       | unsatisfiable                                      |
| Redundant leaves                             | 1                       | 1                                | 1                                 | none                                               |

**Columns: several**

| Engine                                       | `(p OR q) AND (p OR NOT q) AND (NOT p OR q) AND (NOT p OR ...` | `(p AND q) OR (p AND NOT q) OR (NOT p AND q) OR (NOT p AND...` | `(x > 5 OR y > 5) AND (x > 5 OR y <= 5) AND (x <= 5 OR y >...` | `(x > 5 AND y > 5) OR (x > 5 AND y <= 5) OR (x <= 5 AND y ...` | `x IN (1, 2) AND y IN (1, 2) AND z IN (1, 2) AND x < y AND...` | `((x = 1 AND y = 1) OR (x = 2 AND y = 2)) AND x <> y` | `x IN (1, 2) AND (x = 1 OR x = 2 OR y = 3)` | `(x < y OR x > y) AND x IN (1, 2) AND y IN (1, 2) AND (x =...` |
|----------------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------|-------------------------------------------------------|---------------------------------------------|----------------------------------------------------------------|
| Calcite 1.42.0                               | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ❌                                          | ❌                                                             |
| DataFusion 56.0.0                            | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ✅                                          | ❌                                                             |
| PostgreSQL 19.0 with constraint_exclusion on | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ❌/✅                                       | ❌                                                             |
| MongoDB 9.0.9                                | ✅                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ✅                                          | ❌                                                             |
| PostgreSQL 19.0                              | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ❌/✅                                       | ❌                                                             |
| CockroachDB 26.4.2                           | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ❌                                          | ❌                                                             |
| Elasticsearch 9.6.0                          | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | 🚫                                                             | 🚫                                                    | ✅                                          | 🚫                                                             |
| MySQL 26.10.0                                | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ❌                                          | ❌                                                             |
| MariaDB 13.1.2                               | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ❌                                          | ❌                                                             |
| Hyper 0.0.27579                              | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ❌                                          | ❌                                                             |
| DuckDB 2.0.1                                 | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ❌                                          | ❌                                                             |
| SQLite 3.55.0                                | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ❌                                          | ❌                                                             |
| ClickHouse 26.11.16.15                       | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                             | ❌                                                    | ❌                                          | ❌                                                             |
| Reference (online) against Z3                | ✅                                                             | ✅                                                             | ✅                                                             | ✅                                                             | ✅                                                             | ✅                                                    | ✅                                          | ✅                                                             |
| Reference verdict                            | unsatisfiable                                                  | valid                                                          | unsatisfiable                                                  | valid                                                          | unsatisfiable                                                  | unsatisfiable                                         | satisfiable                                 | satisfiable                                                    |
| Redundant leaves                             | none                                                           | none                                                           | none                                                           | none                                                           | none                                                           | none                                                  | 3                                           | 2                                                              |

**Optimal, of the probes judged**

| Engine                                       | Optimal         |
|----------------------------------------------|-----------------|
| Calcite 1.42.0                               | 4 of 12 (33%)   |
| DataFusion 56.0.0                            | 3 of 12 (25%)   |
| PostgreSQL 19.0 with constraint_exclusion on | 3 of 12 (25%)   |
| MongoDB 9.0.9                                | 3 of 12 (25%)   |
| PostgreSQL 19.0                              | 2 of 12 (17%)   |
| CockroachDB 26.4.2                           | 2 of 12 (17%)   |
| Elasticsearch 9.6.0                          | 2 of 12 (17%)   |
| MySQL 26.10.0                                | 1 of 12 (8%)    |
| MariaDB 13.1.2                               | 1 of 12 (8%)    |
| Hyper 0.0.27579                              | 1 of 12 (8%)    |
| DuckDB 2.0.1                                 | 0 of 12 (0%)    |
| SQLite 3.55.0                                | 0 of 12 (0%)    |
| ClickHouse 26.11.16.15                       | 0 of 12 (0%)    |
| Reference (online)                           | 12 of 12 (100%) |

What the case-split probes show:

- No engine decides a predicate that needs a split across columns. Seven
  probes need one, and the only optimal plan among them is MongoDB's on the
  propositional contradiction, which it folds to `$alwaysFalse`. MongoDB
  misses the same shape with `x > 5` and `x <= 5` in place of `p` and `q`,
  and the always-true form, where its plan negates `q` with a `q != null`
  guard.
- One column is a different matter. Calcite, which keeps a range set per
  term (`Sarg`), plans all four one-column probes optimally. CockroachDB
  plans `(x = 1 OR x = 2) AND (x = 2 OR x = 3) AND x <> 2` as empty values
  with no index, and turns `x IN (1, 2) AND x > 0` into the index span
  `[/1 - /2]` with one. DataFusion gets two of the four. Settling these needs
  only the union and intersection of one column's ranges.
- `x IN (1, 2) AND (x = 1 OR x = 2 OR y = 3)` spans two columns, but `x`
  alone decides it: the IN list implies the OR. DataFusion, Elasticsearch,
  and MongoDB drop the OR, and PostgreSQL does with an index on `x`.
- Elasticsearch rejects the three probes that compare one column with
  another ("Comparisons against fields are not (currently) supported").
- The always-true probes keep their whole filter on every engine.

### How the reference works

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

## Scale

Two sets of predicates grow one shape until something gives, each written
as a balanced tree, so 65,536 terms nest 16 deep. The scale families in
`probes.sql`'s generator run each shape at 16, 64, 256, and 1,024 atoms (the
two that distribute an OR run at 2 to 24 ORs), five times each, with a
20-second limit per query. The large shapes run five chains at 1,024, 4,096,
16,384, and 65,536 terms, three times each, with a 30-second limit:
`x <> k` (ne-chain), `x > k` (gt-chain), `x = k` ORed (or-eq), `id = k` ORed
(or-pk), and `(x = k AND y = k)` ORed (or-and). A shape stops growing on an
engine at the first size that fails. Each run went through
`results/memcap.sh 3000`, which kills the run once its processes pass
3,000 MB, checking once a second, so an engine growing fast can pass the
cap before the kill. Times are the median of the repeats for explain and execution
together; memory is the peak of the engine's processes, sampled every 100 ms.
Times come from one laptop with other work running and are preliminary; the
memory figures and the failures are not.

`results/scale.sh` runs both sets, `results/scale.py summarize` reduces the
runs to `results/2026-12-12/scale.json`, and `results/scale.py table` prints
this table from it:

```
WRAP="results/memcap.sh 3000" DELPHI=./delphi results/scale.sh OUT duckdb sqlite \
  datafusion clickhouse postgres mysql mariadb calcite hyper mongodb cockroach elasticsearch
python results/scale.py summarize OUT > results/2026-12-12/scale.json
python results/scale.py table results/2026-12-12/scale.json
```

Large shapes on a plain table:

| Engine | Shape | 1,024 terms | 4,096 terms | 16,384 terms | 65,536 terms |
|---|---|---|---|---|---|
| DuckDB 2.0.1 | ne-chain | 839 ms, 513 MB | ❌ killed past 6,029 MB |  |  |
|  | gt-chain | 111 ms, 59 MB | 211 ms, 89 MB | 647 ms, 200 MB | 2,326 ms, 630 MB |
|  | or-eq | 123 ms, 46 MB | 427 ms, 93 MB | 3,916 ms, 201 MB | ❌ timeout |
|  | or-pk | 164 ms, 63 MB | 535 ms, 93 MB | 5,019 ms, 208 MB | ❌ timeout |
|  | or-and | 3,366 ms, 185 MB | ❌ timeout |  |  |
| SQLite 3.55.0 | ne-chain | 105 ms, 26 MB | 116 ms, 31 MB | 838 ms, 45 MB | 25,471 ms, 85 MB |
|  | gt-chain | 49 ms, 27 MB | 90 ms, 32 MB | 681 ms, 42 MB | 10,664 ms, 84 MB |
|  | or-eq | 69 ms, 27 MB | 136 ms, 31 MB | 718 ms, 43 MB | 10,317 ms, 89 MB |
|  | or-pk | 17 ms, 24 MB | 109 ms, 29 MB | 1,573 ms, 45 MB | 16,965 ms, 87 MB |
|  | or-and | 178 ms, 30 MB | 756 ms, 37 MB | 4,844 ms, 61 MB | ❌ timeout |
| DataFusion 56.0.0 | ne-chain | 76 ms, 59 MB | 223 ms, 81 MB | 856 ms, 173 MB | ❌ crashed: stack overflow |
|  | gt-chain | 51 ms, 26 MB | 130 ms, 73 MB | 471 ms, 109 MB | 2,337 ms, 300 MB |
|  | or-eq | 85 ms, 44 MB | 560 ms, 76 MB | 7,142 ms, 139 MB | ❌ timeout |
|  | or-pk | 123 ms, 62 MB | 719 ms, 82 MB | 8,775 ms, 144 MB | ❌ timeout |
|  | or-and | 716 ms, 73 MB | ❌ crashed: stack overflow |  |  |
| Hyper 0.0.27579 | ne-chain | 15 ms, 157 MB | 64 ms, 185 MB | 274 ms, 263 MB | 1,239 ms, 446 MB |
|  | gt-chain | 10 ms, 160 MB | 38 ms, 157 MB | 157 ms, 230 MB | 752 ms, 372 MB |
|  | or-eq | 14 ms, 158 MB | 74 ms, 192 MB | 463 ms, 272 MB | 1,035 ms, 438 MB |
|  | or-pk | 13 ms, 162 MB | 47 ms, 189 MB | 203 ms, 244 MB | 903 ms, 463 MB |
|  | or-and | 47 ms, 178 MB | 222 ms, 218 MB | 1,262 ms, 377 MB | 5,491 ms, 897 MB |
| Calcite 1.42.0 | ne-chain | 165 ms, 331 MB | 🚫 generated code does not compile |  |  |
|  | gt-chain | 71 ms, 231 MB | 198 ms, 311 MB | 580 ms, 444 MB | 1,348 ms, 808 MB |
|  | or-eq | 188 ms, 329 MB | 🚫 generated code does not compile |  |  |
|  | or-pk | 175 ms, 362 MB | 🚫 generated code does not compile |  |  |
|  | or-and | 988 ms, 577 MB | 🚫 generated code does not compile |  |  |
| PostgreSQL 19.0 | ne-chain | 188 ms, 104 MB | 196 ms, 110 MB | 324 ms, 150 MB | 397 ms, 242 MB |
|  | gt-chain | 170 ms, 100 MB | 233 ms, 108 MB | 422 ms, 135 MB | 1,052 ms, 337 MB |
|  | or-eq | 182 ms, 99 MB | 218 ms, 103 MB | 291 ms, 132 MB | 360 ms, 164 MB |
|  | or-pk | 32 ms, 73 MB | 43 ms, 75 MB | 85 ms, 115 MB | 275 ms, 225 MB |
|  | or-and | 190 ms, 102 MB | 671 ms, 126 MB | 2,522 ms, 186 MB | 17,657 ms, 533 MB |
| MySQL 26.10.0 | ne-chain | 133 ms, 580 MB | 159 ms, 583 MB | not measured |  |
|  | gt-chain | 132 ms, 573 MB | 186 ms, 581 MB | not measured |  |
|  | or-eq | 136 ms, 580 MB | not measured |  |  |
|  | or-pk | 51 ms, 545 MB | not measured |  |  |
|  | or-and | 389 ms, 585 MB | not measured |  |  |
| MariaDB 13.1.2 | ne-chain | 237 ms, 159 MB | 211 ms, 163 MB | 467 ms, 197 MB | 1,062 ms, 335 MB |
|  | gt-chain | 178 ms, 154 MB | 323 ms, 165 MB | 298 ms, 192 MB | 846 ms, 285 MB |
|  | or-eq | 176 ms, 152 MB | 869 ms, 180 MB | 859 ms, 179 MB | 952 ms, 373 MB |
|  | or-pk | 92 ms, 151 MB | 1,203 ms, 176 MB | 6,824 ms, 223 MB | ❌ timeout |
|  | or-and | 415 ms, 164 MB | 2,218 ms, 119 MB | 10,414 ms, 281 MB | ❌ timeout |
| ClickHouse 26.11.16.15 | ne-chain | 4,875 ms, 459 MB | ❌ killed past 3,215 MB |  |  |
|  | gt-chain | 2,699 ms, 248 MB | 9,190 ms, 553 MB | 🚫 AST past 50,000 nodes |  |
|  | or-eq | 2,874 ms, 249 MB | 10,838 ms, 572 MB | 🚫 AST past 50,000 nodes |  |
|  | or-pk | 3,203 ms, 281 MB | 12,547 ms, 525 MB | 🚫 AST past 50,000 nodes |  |
|  | or-and | 5,638 ms, 342 MB | 24,149 ms, 809 MB | 🚫 query past the size limit |  |
| CockroachDB 26.4.2 | ne-chain | 347 ms, 848 MB | 450 ms, 926 MB | 806 ms, 1,011 MB | 2,486 ms, 1,342 MB |
|  | gt-chain | 341 ms, 869 MB | 425 ms, 849 MB | 765 ms, 992 MB | 2,238 ms, 1,354 MB |
|  | or-eq | 467 ms, 856 MB | 852 ms, 862 MB | 925 ms, 1,003 MB | 🚫 past the 256 MB SQL memory budget |
|  | or-pk | 386 ms, 886 MB | 519 ms, 940 MB | 1,251 ms, 973 MB | 4,572 ms, 1,199 MB |
|  | or-and | 1,426 ms, 912 MB | 2,097 ms, 955 MB | 🚫 past the 256 MB SQL memory budget |  |
| MongoDB 9.0.9 | ne-chain | 540 ms, 209 MB | 728 ms, 267 MB | 1,818 ms, 532 MB | 9,188 ms, 1,258 MB |
|  | gt-chain | 302 ms, 199 MB | 430 ms, 233 MB | 1,438 ms, 348 MB | 6,440 ms, 885 MB |
|  | or-eq | 62 ms, 185 MB | 179 ms, 210 MB | 750 ms, 321 MB | 5,091 ms, 613 MB |
|  | or-pk | 41 ms, 200 MB | 162 ms, 217 MB | 715 ms, 320 MB | 4,504 ms, 680 MB |
|  | or-and | 512 ms, 229 MB | 2,099 ms, 294 MB | 9,181 ms, 655 MB | ❌ timeout |
| Elasticsearch 9.6.0 | ne-chain | 181 ms, 1,121 MB | ❌ all shards failed |  |  |
|  | gt-chain | 79 ms, 1,106 MB | 267 ms, 1,121 MB | 1,403 ms, 1,201 MB | 🚫 query past the size limit |
|  | or-eq | 114 ms, 1,088 MB | 436 ms, 1,129 MB | 2,664 ms, 1,193 MB | 25,034 ms, 1,437 MB |
|  | or-pk | 99 ms, 1,092 MB | 396 ms, 1,117 MB | 2,296 ms, 1,199 MB | 🚫 query past the size limit |
|  | or-and | 289 ms, 1,131 MB | ❌ all shards failed |  |  |

What the large shapes show:

- Time grows faster than the term count on most engines. From 16,384 to
  65,536 terms SQLite takes 30x as long on ne-chain (838 ms to 25,471 ms),
  and MongoDB 4.5x to 7x on every chain. DataFusion takes 13x on or-eq from
  4,096 to 16,384, and MariaDB 13x on or-pk from 1,024 to 4,096. PostgreSQL
  and Hyper stay near linear on the four single-column chains (PostgreSQL
  runs or-eq at 65,536 terms in 360 ms), and grow 7x and 4.3x on or-and
  from 16,384 to 65,536.
- DuckDB 2.0.1's memory grows without bound on `x <> k`: 513 MB at 1,024
  terms, and past 6,000 MB at 4,096 before the cap killed it. The scale family `valid`
  (`x > k OR x <= k` pairs) shows the same growth on 2.0.1, from 48 MB at 16
  pairs to 1,356 MB at 1,024.
- ClickHouse passed the cap on `x <> k` at 4,096 terms, and refuses every
  other shape at 16,384: past the default limits of 50,000 syntax-tree
  nodes (`max_ast_elements`) and 256 KiB of query text (`max_query_size`).
- DataFusion crashes with a stack overflow on or-and at 4,096 terms and on
  ne-chain at 65,536, although the balanced tree nests only 13 and 16 deep.
- Calcite fails on four shapes at 4,096 terms: the Java it generates for the
  filter does not compile. The error does not give the compiler's reason.
- Elasticsearch answers "all shards failed" on ne-chain and or-and at 4,096
  terms, and refuses queries past 1,000,000 characters
  (`xpack.sql.max_query_length`) at 65,536.
- CockroachDB passes the 256 MB SQL memory budget delphi starts it with
  (`--max-sql-memory`) on or-eq at 65,536 terms and on or-and at 16,384.
- SQLite runs every shape up to 16,384 terms, and all but or-and at
  65,536. A balanced tree never reaches SQLite's limit on expression depth
  (1,000), but an index can. For a multi-index
  OR plan, SQLite copies every other WHERE term into a left-deep AND
  (`sqlite3ExprAnd` in `src/wherecode.c`), so the `valid` family at 1,024
  pairs is rejected on the indexed table and runs on the plain one. With an
  index on `x`, SQLite plans or-and as one index search per arm at 8,192
  arms and as a scan of the table at 16,384.
- MySQL's missing cells are a delphi failure, not MySQL's: past 4,096
  terms the optimizer trace delphi reads passes MySQL's default 1 MB and
  comes back cut short. delphi leaves `optimizer_trace_max_mem_size` at
  the default.

### Left-deep predicates

The same large shapes written as a left-deep chain, as a person or a tool
would write them: `x <> 0 AND x <> 1 AND ...`, which nests as deep as it
has terms. `SHAPE=deep results/scale.sh` runs them, and the summary is
`results/2026-12-12/scale-deep.json`. Large shapes on a plain table:

| Engine | Shape | 1,024 terms | 4,096 terms | 16,384 terms | 65,536 terms |
|---|---|---|---|---|---|
| DuckDB 2.0.1 | ne-chain | 823 ms, 512 MB | ❌ killed past 6,590 MB |  |  |
|  | gt-chain | 104 ms, 62 MB | 196 ms, 86 MB | 568 ms, 182 MB | 2,151 ms, 554 MB |
|  | or-eq | 125 ms, 61 MB | 422 ms, 84 MB | 3,834 ms, 184 MB | ❌ timeout |
|  | or-pk | 161 ms, 63 MB | 510 ms, 94 MB | 4,940 ms, 192 MB | ❌ timeout |
|  | or-and | 3,892 ms, 181 MB | ❌ timeout |  |  |
| SQLite 3.55.0 | ne-chain | 🚫 past the depth limit of 1,000 |  |  |  |
|  | gt-chain | 🚫 past the depth limit of 1,000 |  |  |  |
|  | or-eq | 🚫 past the depth limit of 1,000 |  |  |  |
|  | or-pk | 🚫 past the depth limit of 1,000 |  |  |  |
|  | or-and | 🚫 past the depth limit of 1,000 |  |  |  |
| DataFusion 56.0.0 | ne-chain | 385 ms, 62 MB | 5,514 ms, 88 MB | ❌ crashed: stack overflow |  |
|  | gt-chain | 326 ms, 62 MB | 4,637 ms, 80 MB | ❌ crashed: stack overflow |  |
|  | or-eq | 378 ms, 62 MB | 5,402 ms, 83 MB | ❌ crashed: stack overflow |  |
|  | or-pk | 390 ms, 60 MB | 5,510 ms, 84 MB | ❌ crashed: stack overflow |  |
|  | or-and | 1,187 ms, 68 MB | ❌ crashed: stack overflow |  |  |
| Hyper 0.0.27579 | ne-chain | 14 ms, 167 MB | 51 ms, 187 MB | 211 ms, 246 MB | 🚫 past the stack depth limit |
|  | gt-chain | 9 ms, 168 MB | 35 ms, 157 MB | 145 ms, 234 MB | 🚫 past the stack depth limit |
|  | or-eq | 12 ms, 168 MB | 45 ms, 185 MB | 185 ms, 246 MB | 🚫 past the stack depth limit |
|  | or-pk | 12 ms, 168 MB | 45 ms, 184 MB | 185 ms, 240 MB | 🚫 past the stack depth limit |
|  | or-and | 34 ms, 168 MB | 133 ms, 207 MB | 603 ms, 357 MB | 🚫 past the stack depth limit |
| Calcite 1.42.0 | ne-chain | 🚫 fails converting to a plan, no reason given |  |  |  |
|  | gt-chain | 🚫 fails converting to a plan, no reason given |  |  |  |
|  | or-eq | 🚫 fails converting to a plan, no reason given |  |  |  |
|  | or-pk | 🚫 fails converting to a plan, no reason given |  |  |  |
|  | or-and | 🚫 fails converting to a plan, no reason given |  |  |  |
| PostgreSQL 19.0 | ne-chain | 62 ms, 93 MB | 76 ms, 94 MB | 157 ms, 132 MB | 1,121 ms, 272 MB |
|  | gt-chain | 62 ms, 94 MB | 76 ms, 102 MB | 162 ms, 125 MB | 1,147 ms, 251 MB |
|  | or-eq | 63 ms, 80 MB | 75 ms, 100 MB | 153 ms, 123 MB | 1,089 ms, 181 MB |
|  | or-pk | 29 ms, 98 MB | 39 ms, 94 MB | 107 ms, 116 MB | 1,003 ms, 207 MB |
|  | or-and | 192 ms, 101 MB | 686 ms, 126 MB | 2,445 ms, 184 MB | 18,466 ms, 539 MB |
| MySQL 26.10.0 | ne-chain | 133 ms, 583 MB | 168 ms, 589 MB | not measured |  |
|  | gt-chain | 136 ms, 581 MB | 190 ms, 587 MB | not measured |  |
|  | or-eq | 138 ms, 583 MB | not measured |  |  |
|  | or-pk | 53 ms, 545 MB | not measured |  |  |
|  | or-and | 373 ms, 585 MB | not measured |  |  |
| MariaDB 13.1.2 | ne-chain | 128 ms, 158 MB | 166 ms, 162 MB | 205 ms, 187 MB | 630 ms, 275 MB |
|  | gt-chain | 132 ms, 157 MB | 161 ms, 162 MB | 203 ms, 186 MB | 626 ms, 270 MB |
|  | or-eq | 134 ms, 152 MB | 172 ms, 168 MB | 221 ms, 198 MB | 740 ms, 346 MB |
|  | or-pk | 66 ms, 151 MB | 762 ms, 171 MB | 2,895 ms, 203 MB | ❌ timeout |
|  | or-and | 334 ms, 163 MB | 1,178 ms, 186 MB | 5,618 ms, 261 MB | ❌ timeout |
| ClickHouse 26.11.16.15 | ne-chain | 1,860 ms, 213 MB | 5,693 ms, 437 MB | 🚫 AST past 50,000 nodes |  |
|  | gt-chain | 1,846 ms, 228 MB | 5,707 ms, 502 MB | 🚫 AST past 50,000 nodes |  |
|  | or-eq | 1,842 ms, 238 MB | 5,585 ms, 422 MB | 🚫 AST past 50,000 nodes |  |
|  | or-pk | 1,906 ms, 237 MB | 5,904 ms, 495 MB | 🚫 AST past 50,000 nodes |  |
|  | or-and | 4,422 ms, 315 MB | 18,424 ms, 861 MB | 🚫 query past the size limit |  |
| CockroachDB 26.4.2 | ne-chain | 367 ms, 813 MB | 431 ms, 930 MB | 771 ms, 1,026 MB | 2,301 ms, 1,358 MB |
|  | gt-chain | 371 ms, 855 MB | 424 ms, 925 MB | 798 ms, 965 MB | 2,176 ms, 1,286 MB |
|  | or-eq | 577 ms, 805 MB | 3,935 ms, 938 MB | ❌ timeout |  |
|  | or-pk | 365 ms, 760 MB | 460 ms, 947 MB | 940 ms, 1,007 MB | 2,985 ms, 1,322 MB |
|  | or-and | 851 ms, 883 MB | 7,394 ms, 999 MB | 🚫 past the 256 MB SQL memory budget |  |
| MongoDB 9.0.9 | ne-chain | 460 ms, 209 MB | 599 ms, 255 MB | 1,568 ms, 515 MB | 10,105 ms, 1,263 MB |
|  | gt-chain | 181 ms, 195 MB | 288 ms, 218 MB | 954 ms, 336 MB | 7,681 ms, 815 MB |
|  | or-eq | 25 ms, 184 MB | 125 ms, 196 MB | 676 ms, 290 MB | 7,047 ms, 593 MB |
|  | or-pk | 26 ms, 184 MB | 124 ms, 206 MB | 691 ms, 290 MB | 7,064 ms, 626 MB |
|  | or-and | 498 ms, 237 MB | 1,924 ms, 298 MB | 8,158 ms, 586 MB | ❌ timeout |
| Elasticsearch 9.6.0 | ne-chain | 1,617 ms, 1,123 MB | 🚫 parse tree too deep |  |  |
|  | gt-chain | 1,190 ms, 1,098 MB | 🚫 parse tree too deep |  |  |
|  | or-eq | 1,826 ms, 1,097 MB | 🚫 parse tree too deep |  |  |
|  | or-pk | 1,743 ms, 1,109 MB | 🚫 parse tree too deep |  |  |
|  | or-and | 2,089 ms, 1,179 MB | 🚫 parse tree too deep |  |  |

What changes when the predicate is left-deep:

- Four engines stop at a depth limit. SQLite rejects every shape at 1,024
  terms ("Expression tree is too large (maximum depth 1000)"). Calcite fails
  every shape at 1,024 while converting the query to a plan, with no reason
  given; the balanced tree ran there. Elasticsearch refuses every shape at
  4,096 ("SQL statement is too large, causing stack overflow when generating
  the parsing tree"), where the balanced tree reached 65,536 on or-eq. Hyper
  refuses every shape at 65,536 ("statement too complex, stack depth limit
  exceeded"), where the balanced tree ran them all.
- DataFusion is slower and crashes sooner. At 4,096 terms the four chains
  take 4.6 to 5.5 seconds, against 130 to 720 ms balanced, and each crashes
  with a stack overflow at 16,384, where the balanced tree crashed only on
  ne-chain at 65,536.
- ClickHouse uses less memory left-deep: ne-chain runs at 4,096 terms in
  437 MB, where the balanced tree passed the 3,000 MB cap. Both forms stop
  at 16,384 at the same syntax-tree and query-size limits.
- CockroachDB runs or-eq at 4,096 terms in 3,935 ms against 852 ms
  balanced, and times out at 16,384.
- DuckDB, PostgreSQL, MariaDB, MongoDB, and MySQL behave as they do on the
  balanced tree. DuckDB is still killed past 6,000 MB on ne-chain at 4,096
  terms, so DuckDB's growth does not depend on the depth.

## Scripts

A script holds setup SQL, a line of `---`, and then queries, each ending with
`;`. A query can carry assertions after the `;` that ends it, joined by ` and `:

| Form | Passes when |
|---|---|
| `-- assert result TEXT` | the query returned TEXT, rows joined by `; ` (needs `-run`) |
| `-- assert empty` | the plan reads no rows, because the engine proved the result empty; a plan that shows a scan but reads 0 rows and returns 0 is reported as `RUNTIME empty` |
| `-- assert reads <= N` | executing the query did at most N units of work (needs `-run`) |
| `-- assert has TEXT` | the printed plan contains TEXT |
| `-- assert lacks TEXT` | the printed plan does not contain TEXT |

Anything after a `#` is a note. delphi exits with 1 when an assertion
fails, when a query fails to run, or when a query returns different results in
different variants.

Setup SQL differs between engines (`generate_series`, string functions,
table engines), so a file named `<script>.sql.<engine>` replaces the setup
section for that engine. The queries always come from `<script>.sql`.

Give every query a `result` assertion computed from the data, not from an
engine. Without one, a plan that reads nothing cannot be told apart from an
engine that returned nothing by mistake. A contradiction that carries an
`OR id = 7` arm makes the right answer 1, so an engine that drops the whole
predicate fails.

## Engines

| Engine        | Runs as                                                                               | Plan                                                                                       | Rules named in CHANGED BY                                          | Work (READ)                                                                                   |
|---------------|---------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------------|--------------------------------------------------------------------|-----------------------------------------------------------------------------------------------|
| DuckDB        | `duckdb` on a file                                                                    | `EXPLAIN (FORMAT json)`                                                                    | no                                                                 | rows scanned, from the profiler                                                               |
| SQLite        | `sqlite3` on a file                                                                   | `EXPLAIN QUERY PLAN`                                                                       | with a debug build: the tree-trace rewrites                        | virtual machine steps (`.stats vmstep`)                                                       |
| DataFusion    | `datafusion-cli`, setup replayed per query                                            | final logical plan from `EXPLAIN VERBOSE`                                                  | yes: each optimizer rule that changed the plan                     | rows entering the filters above each scan                                                     |
| ClickHouse    | `clickhouse local` on a directory                                                     | the query after every analyzer pass, then `EXPLAIN indexes = 1`                            | yes: each analyzer pass that changed the query                     | `SelectedRows` profile event                                                                  |
| PostgreSQL    | throwaway cluster on a Unix socket                                                    | `EXPLAIN (COSTS OFF)`                                                                      | no                                                                 | rows each table scan returned plus rows the scan's filter removed                             |
| MySQL         | throwaway `mysqld` on a Unix socket                                                   | `EXPLAIN FORMAT=TREE`                                                                      | yes: optimizer-trace condition steps that changed the WHERE clause | rows times loops over the table scans and lookups of `EXPLAIN ANALYZE`                        |
| MariaDB       | throwaway `mariadbd` on a Unix socket                                                 | `EXPLAIN EXTENDED`, with the rewritten WHERE clause                                        | yes: optimizer-trace condition steps                               | `r_rows` times `r_loops` from `ANALYZE FORMAT=JSON`                                           |
| CockroachDB   | throwaway in-memory node                                                              | `EXPLAIN (OPT)`                                                                            | no                                                                 | rows decoded from the key-value layer                                                         |
| Calcite       | Java driver in `calcite/`, in-memory tables                                           | the chosen plan, conditions in column names                                                | rules that produced a node of the chosen plan                      | not counted: Calcite has no storage                                                           |
| Hyper         | `tableauhyperapi` through `python/driver.py`, on a file                               | `EXPLAIN (FORMAT JSON)`, with each scan's restrictions                                     | no                                                                 | `processed-rows` of each scan, from `EXPLAIN (ANALYZE)`                                       |
| MongoDB       | throwaway `mongod`, through `python/driver.py`                                        | the find filter sent, the server's normalized `parsedQuery`, and the winning plan's stages | no                                                                 | documents examined                                                                            |
| Elasticsearch | throwaway single-node cluster with a 512 MB heap, through `python/driver.py`          | the query DSL that `_sql/translate` produces and the Lucene query it rewrites to           | no                                                                 | calls that advanced the top-level Lucene query, which is one more than the matches it visited |
| online        | `reference/`, deciding the tree `python/translate.py` parses, no data                 | `satisfiable` or `unsatisfiable`, then each leaf that can become TRUE or FALSE             | the procedures that decided it                                     | theory checks                                                                                 |
| online-nocheck | `online` on the setup with every CHECK constraint removed                            | the same as online                                                                         | the same as online                                                 | theory checks                                                                                 |
| z3            | `python/oracle.py` asking Z3, no data                                                 | the same questions, decided by Z3                                                          | no                                                                 | not counted                                                                                   |

READ counts work rather than time, so it does not depend on the machine or on
what else is running. Its unit differs by engine. Within one engine, a
proven-empty query reads nothing, a primary-key lookup reads about one row,
and a missed rewrite reads the whole table. A table the optimizer reads while
planning (MySQL's "Rows fetched before execution", MariaDB's const tables)
counts as no rows. ClickHouse reads whole granules, so a lookup reads at
least one granule of rows.

Hyper, MongoDB, and Elasticsearch take the same SQL probes. MongoDB has no
SQL, so the driver translates each `SELECT count(*) FROM t WHERE ...`
operator for operator into a find filter (`NOT` becomes `$nor`, `LIKE`
becomes an anchored `$regex`, a comparison between columns becomes `$expr`)
and simplifies nothing, so the server sees the predicate as written.
Elasticsearch SQL folds a WHERE clause it proves false before building a
query, and delphi reports that as an empty plan. Elasticsearch SQL cannot
use a bare boolean column as a condition (`p AND NOT p`), so those probes
fail with the server's error. Setup for MongoDB and Elasticsearch is Python,
run by the driver with `db` or `es(method, path, body)` bound, because
neither loads rows from SQL.

`online` and `z3` hold no data, so their `result` assertions report
UNKNOWN, and `reads` assertions do not apply to theory checks.

The plan is what the planner decided. A rewrite made while the query runs
does not appear in it, and READ is how to see one. PostgreSQL, for one, finds
an empty B-tree range (`x > 5 AND x < 3` on an indexed `x`) only when the
index scan starts.

### Where the engines come from

delphi looks for each engine under `~/.cache/delphi`, then on `PATH`,
so a build pinned in the cache wins over an older one installed system-wide:

| Engine | Cache path | How to get it |
|---|---|---|
| DuckDB | `duckdb/duckdb` | release zip from github.com/duckdb/duckdb |
| SQLite | `sqlite/sqlite3` | amalgamation from sqlite.org, built with `cc -O2 -DSQLITE_ENABLE_STAT4 shell.c sqlite3.c` |
| PostgreSQL | `postgresql/bin` | a link to Homebrew's `postgresql@19` bin directory |
| MySQL | `mysql/` | release tarball from cdn.mysql.com |
| MariaDB | `mariadb/` | Homebrew bottle, unpacked; Homebrew's mariadb conflicts with Homebrew's mysql |
| CockroachDB | `cockroach/cockroach` | release tarball from binaries.cockroachdb.com |
| Calcite | `calcite-lib/`, `calcite-classes/` | `calcite/build.sh` (needs Maven and a JDK) |
| Hyper | `venv/` | `uv venv ~/.cache/delphi/venv` and `uv pip install -r python/pyproject.toml` |
| MongoDB | `mongodb/bin/mongod` | release tarball from fastdl.mongodb.org; the driver uses `venv/` |
| Elasticsearch | `elasticsearch/` | release tarball from artifacts.elastic.co; the driver uses `venv/` |

PostgreSQL needs `initdb`, `postgres`, and `psql` in one directory; MySQL
needs `mysqld` and `mysql`. A server engine uses about 200 MB to 600 MB
(CockroachDB and Elasticsearch are the largest), and only one runs at a time.

## Variants

`-variant SPEC` runs every query again on a fresh database, and the table
shows each query once per variant. SPEC is a name and options after colons:

| Option | Effect |
|---|---|
| `setup=FILE` | append FILE to the setup; `FILE.<engine>` replaces it for one engine |
| `bin=PATH` | use another build of the engine: the binary, or for PostgreSQL, MySQL, and MariaDB the directory holding the server and client, or for Calcite a directory holding `calcite-lib` and `calcite-classes`; Hyper ignores it |

```
./delphi -run -variant 1.5.2 -variant 2.0.1:bin=$HOME/.cache/delphi/duckdb-2.0.1/duckdb duckdb probes.sql
./delphi -run -variant plain -variant indexed:setup=indexes.sql mysql probes.sql
```

A SQLite built with `-DSQLITE_DEBUG -DSQLITE_ENABLE_TREETRACE` from the
amalgamation fills CHANGED BY with the parse-tree rewrites it made, such as
constant propagation.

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

## License

MIT. See [LICENSE](LICENSE).
The predicates in
[probes/boolean-minimization/harvested.sql](probes/boolean-minimization/harvested.sql)
come from the simplifier tests of Calcite, CockroachDB, DataFusion, DuckDB,
and PostgreSQL. Each one keeps the license of the engine it came from, and
the file names the source file and line of every predicate.
