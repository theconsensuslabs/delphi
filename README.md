# Delphi

*Disclaimer: This repo is entirely written by AI. The README is
largely written by AI. It is guided by a human. It is experimental and
may change vastly.*

Delphi is a tool for asserting against query plans (and execution) in
databases. This helps us, for example, see how queries are optimized
(or not) across databases.

```
go build
./delphi duckdb probes/probes.sql
./delphi -run -variant plain -variant indexed:setup=probes/indexes.sql \
  postgres probes/probes.sql
```

## Boolean minimization probes

## Results

Twelve engines ran `probes/probes.sql`, whose
seven axes `probe-axes.md` defines and cites, each on a plain table and
with secondary indexes on `x` and `p`. Each engine is the latest release of
the newest major version, except MariaDB, whose 13.2 series is still a
release candidate.

Versions: DuckDB v2.0.1 (Cyanoptera) 8d78114e90, SQLite 3.55.0, DataFusion
56.0.0, ClickHouse 26.11.16.15, PostgreSQL 19.0 (Homebrew), MySQL 26.10.0,
MariaDB 13.1.2, Calcite 1.42.0, Hyper 0.0.27579, MongoDB 9.0.9, CockroachDB
v26.4.2, Elasticsearch 9.6.0, online (sqlglot) 30.40.0, and z3 (z3-solver)
5.5.0.0.

Each cell compares the engine with the best plan the reference shows is
possible for that probe:

| Cell | Meaning |
|---|---|
| ✅ optimal | the best plan possible: a contradiction planned empty, reading nothing; a contradiction under `OR id = 7` executed at the cost of a single-row lookup; a predicate TRUE on every row planned with no filter; a predicate with redundant leaves planned with them gone; or, with nothing to simplify, the right count |
| ✅ optimal (statistics) | optimal, but from the column statistics the engine keeps, not from logic: the engine plans the probe the same way on a table with no CHECK constraint |
| 🟡 run time | the plan shows a scan, but executing it read no rows, so the engine found the contradiction when the scan started. SQLite counts bytecode steps, not rows, so a SQLite cell is 🟡 when the run on the table without indexes stayed within the 50 steps a lookup takes, which no scan of 10,000 rows can. An index seek whose range holds no entries also reads no rows, so `x < 0` and `x > 1 AND x < 2` with the index on `x` are 🟡 without any proof |
| ❌ missed | the engine read rows the reference shows it need not read, or kept leaves the reference shows are redundant. A scan of the index on `x` that finds a few rows and filters them is ❌: the index narrowed the scan, and nothing proved the predicate empty |
| ➖ baseline | `id = 7`, the calibration row, which has nothing to simplify |
| ➖ not shown | the plan prints no filter to count, because the engine read the single matching row while planning: MySQL's "Rows fetched before execution" and MariaDB's const tables, which test every leaf on that row and leave WHERE as a constant |
| ⛔ wrong count | the engine returned the wrong number of rows |
| 🚫 rejected | the engine refused the query |
| n/a | the probe tests a premise the engine's setup cannot declare (Calcite, Hyper, DataFusion, MongoDB, and Elasticsearch take no CHECK constraint, and the last two have no NOT NULL), or the engine's query language has no equivalent: no MongoDB filter keeps SQL's meaning of `x IN (1, NULL)` |

When the plain table and the indexed one differ, the cell shows both, as in
"❌ plain, ✅ indexed".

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

The column for PostgreSQL with `constraint_exclusion` on uses
`-variant exclusion:setup=constraint-exclusion.sql` on the plain table and
`-variant exclusion-indexed:setup=constraint-exclusion-indexed.sql` with the
indexes. The default setting,
`partition`, skips the contradiction check on ordinary tables. The reference
verdict is the online reference's, and `z3` agrees on every row. The
redundant leaves are the ones the reference can replace by TRUE or FALSE,
and `python/check_redundant.py` confirms each against data: replacing the
leaf by the value the reference claims leaves DuckDB's count unchanged on
every probe. The last row counts the probes where an engine is optimal with
or without an index, out of the probes it was judged on. Cells marked ➖ or
n/a are left out of that count.

The table leaves out 10 of the 68 probes, each graded the same on every
engine as a row the table keeps: the four-column forms of the two width
chains, the 8-atom ordinary filter, `(x = 1 OR x = 2) AND (x = 3 OR x = 4)`
(the same as the IN lists above it), and the 8, 32, and 128-atom copies
of the base contradiction and of the OR of primary keys. All 68 still run,
and the Scale and planning-cost sections use them.

Everything in this section can be regenerated. `results/run.sh` runs the
probes on each engine and writes the JSON into `results/2026-12-12/`.
`results/table.py` grades that JSON into the table below, and
`results/redundant.py` counts the leaves left in each plan's filter.
`results/pgplan.py` measures the planning time `constraint_exclusion = on`
adds, quoted under the table. `table.py` needs the results of every engine
in the table, plus `online`, `online-nocheck`, and `z3`.

```
DELPHI=./delphi results/run.sh results/2026-12-12 duckdb sqlite datafusion clickhouse postgres \
  mysql mariadb calcite hyper mongodb cockroach elasticsearch online online-nocheck z3
python results/table.py results/2026-12-12
python results/pgplan.py results/2026-12-12
```

| Probe | DuckDB 2.0.1 | SQLite 3.55.0 | DataFusion 56.0.0 | ClickHouse 26.11.16.15 | PostgreSQL 19.0 | PostgreSQL 19.0 with constraint_exclusion on | MySQL 26.10.0 | MariaDB 13.1.2 | Calcite 1.42.0 | Hyper 0.0.27579 | MongoDB 9.0.9 | CockroachDB 26.4.2 | Elasticsearch 9.6.0 | Reference verdict | Redundant leaves |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| **Calibration: one row by primary key, the work a folded contradiction should cost.** | | | | | | | | | | | | | | | |
| `id = 7` | ➖ baseline | ➖ baseline | ➖ baseline | ➖ baseline | ➖ baseline | ➖ baseline | ➖ baseline | ➖ baseline | ➖ baseline | ➖ baseline | ➖ baseline | ➖ baseline | ➖ baseline | satisfiable | none |
| **Base: an unsatisfiable pair of bounds on one column.** | | | | | | | | | | | | | | | |
| `x > 5 AND x < 3` | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ❌ plain, 🟡 indexed | ✅ optimal | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ✅ optimal | ✅ optimal | ❌ plain, ✅ indexed | ✅ optimal | ✅ optimal | unsatisfiable | none |
| **Goal: which question the simplifier answers.** | | | | | | | | | | | | | | | |
| `x > 5 OR x <= 5` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | valid | none |
| `x > 5 AND x > 3` | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ plain, ✅ indexed | ✅ optimal | satisfiable | 1 |
| `s LIKE '%123%' AND s LIKE '%12%'` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | satisfiable | 1 |
| `s LIKE '%12%' AND s LIKE '%12%'` | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | satisfiable | 2 |
| `s LIKE '%99%' OR s LIKE '%99%'` | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | satisfiable | 2 |
| `x = 1 OR s LIKE '%77%' OR (x = 1 AND s LIKE '%99%')` | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | satisfiable | 2 |
| `x = 1 OR (x = 1 AND s LIKE '%99%')` | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ❌ plain, ✅ indexed | ❌ missed | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | satisfiable | 2 |
| `(x = 1 AND s LIKE '%00%') OR (x = 1 AND s LIKE '%10%')` | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | satisfiable | none |
| `(x = 1 AND s LIKE '%00%') OR (x = 2 AND s LIKE '%20%')` | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | satisfiable | none |
| `(p AND q) OR (NOT p AND r) OR (q AND r)` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | satisfiable | 2 |
| `x = 0 OR x = 6 OR x = 12 OR x = 18` | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | satisfiable | none |
| **Atom theory: what the atoms mean.** | | | | | | | | | | | | | | | |
| `p AND NOT p` | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ plain, 🟡 indexed | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ✅ optimal | unsatisfiable | none |
| `x IN (1, 2) AND x IN (3, 4)` | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ plain, 🟡 indexed | ✅ optimal | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ✅ optimal | ❌ missed | ❌ plain, ✅ indexed | ✅ optimal | ❌ missed | unsatisfiable | none |
| `x = 1 AND x <> 1` | ✅ optimal | 🟡 run time | ✅ optimal | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | unsatisfiable | none |
| `x > 1 AND x < 2` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ plain, 🟡 indexed | ❌ plain, 🟡 indexed | ❌ plain, 🟡 indexed | ❌ plain, 🟡 indexed | ❌ missed | ❌ missed | ❌ plain, 🟡 indexed | ✅ optimal | 🟡 run time | unsatisfiable | none |
| `x < y AND y < x` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | 🚫 rejected | unsatisfiable | none |
| `x <= y - 3 AND y <= x` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | 🚫 rejected | unsatisfiable | none |
| `x IN (0, 1) AND y IN (0, 1) AND z IN (0, 1) AND x <> y AN...` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | 🚫 rejected | unsatisfiable | none |
| `x % 2 = 0 AND x % 2 = 1` | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | unsatisfiable | none |
| `s = '12' AND s = '13'` | ✅ optimal | 🟡 run time | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | unsatisfiable | none |
| `lower(s) = 'ABC'` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | 🚫 rejected | unsatisfiable | none |
| `x + y > 10 AND x < 2 AND y < 2` | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | unsatisfiable | none |
| `2 * x = 3` | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | unsatisfiable | none |
| `x + y = 1 AND x - y = 0` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | unsatisfiable | none |
| `s LIKE '%123%' AND NOT s LIKE '%12%'` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | unsatisfiable | none |
| `s LIKE '1%' AND s LIKE '2%'` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | unsatisfiable | none |
| `s = '12' AND s LIKE '%3%'` | ❌ missed | 🟡 run time | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | unsatisfiable | none |
| **Theory combination: the contradiction needs facts from two theories.** | | | | | | | | | | | | | | | |
| `x = 3 AND x % 2 = 0` | ❌ missed | 🟡 run time | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | unsatisfiable | none |
| `x = y AND x % 2 = 0 AND y % 2 = 1` | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | 🚫 rejected | unsatisfiable | none |
| `s = '12' AND lower(s) = 'ab'` | ❌ missed | 🟡 run time | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | 🚫 rejected | unsatisfiable | none |
| **Truth values: n is NULL on every tenth row; the other columns are NOT NULL.** | | | | | | | | | | | | | | | |
| `n > 5 AND n < 3` | ✅ optimal | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | unsatisfiable | none |
| `n > 5 OR n <= 5` | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | satisfiable | none |
| `NOT (n = 1) OR n = 1` | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ⛔ wrong count | satisfiable | none |
| `n IS NULL OR n IS NOT NULL` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | valid | none |
| `n <> n` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ❌ missed | ✅ optimal | 🚫 rejected | unsatisfiable | none |
| `n = 1 AND n IS NULL` | ❌ missed | 🟡 run time | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | unsatisfiable | none |
| `x NOT IN (1, NULL)` | ❌ missed | ❌ missed | ✅ optimal | ⛔ wrong count | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | n/a | ❌ missed | ⛔ wrong count | unsatisfiable | none |
| **Structure: how far the contradiction sits from the top-level AND.** | | | | | | | | | | | | | | | |
| `(x > 5 AND x < 3) OR id = 7` | ❌ missed | ❌ plain, ✅ indexed | ❌ missed | ✅ optimal | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ❌ missed | ❌ missed | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ✅ optimal | satisfiable | 2 |
| `(x = 1 AND x = 2) OR id = 7` | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ✅ optimal | satisfiable | 2 |
| `(p AND NOT p) OR id = 7` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | ❌ plain, ✅ indexed | ✅ optimal | satisfiable | 2 |
| `x >= 10 AND (x < 3 OR x < 7)` | ✅ optimal | ❌ missed | ✅ optimal | ❌ missed | ❌ plain, 🟡 indexed | ✅ optimal | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ✅ optimal | ✅ optimal | ❌ plain, ✅ indexed | ✅ optimal | ✅ optimal | unsatisfiable | none |
| `(x = 1 OR y = 1) AND (x = 1 OR y <> 1) AND x <> 1` | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ✅ optimal | ❌ missed | ✅ optimal | unsatisfiable | none |
| **Width: how many atoms the contradiction needs together.** | | | | | | | | | | | | | | | |
| `x > y AND y > 5 AND x < 3` | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | unsatisfiable | none |
| `x > y AND y > z AND z > 5 AND x < 3` | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | 🚫 rejected | unsatisfiable | none |
| `x < y AND y < z AND z < x` | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | 🚫 rejected | unsatisfiable | none |
| **Premises: x is NOT NULL with CHECK (x >= 0), and s has CHECK (length(s) <= 5), where the engine accepts one.** | | | | | | | | | | | | | | | |
| `x IS NULL` | ✅ optimal | 🟡 run time | ✅ optimal | 🟡 run time | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | ✅ optimal | n/a | ✅ optimal | n/a | unsatisfiable | none |
| `x < 0` | ✅ optimal (statistics) | ❌ missed | n/a | ✅ optimal (statistics) | ❌ plain, 🟡 indexed | ✅ optimal | ❌ plain, 🟡 indexed | ❌ plain, 🟡 indexed | n/a | n/a | n/a | ❌ plain, 🟡 indexed | n/a | unsatisfiable | none |
| `x < 0 OR id = 7` | ❌ missed | ❌ plain, ✅ indexed | n/a | ❌ missed | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | ❌ plain, ✅ indexed | n/a | n/a | n/a | ❌ plain, ✅ indexed | n/a | satisfiable | 1 |
| `length(s) > 5` | ✅ optimal (statistics) | ❌ missed | n/a | ❌ missed | ❌ missed | ✅ optimal | ❌ missed | ❌ missed | n/a | n/a | n/a | ❌ missed | n/a | unsatisfiable | none |
| `x >= 0 AND id = 7` | ✅ optimal (statistics) | ❌ missed | n/a | ❌ missed | ❌ missed | ❌ missed | ➖ not shown | ➖ not shown | n/a | n/a | n/a | ❌ missed | n/a | satisfiable | 1 |
| **Ordinary filters: satisfiable ranges and exclusions over four columns, the predicates a planner sees every day.** | | | | | | | | | | | | | | | |
| `x >= 0 AND y >= 1` | ✅ optimal (statistics) | ❌ missed | n/a | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ❌ missed | n/a | n/a | n/a | ❌ missed | n/a | satisfiable | 1 |
| `x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y...` | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | satisfiable | 24 |
| `x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y...` | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ✅ optimal | satisfiable | 120 |
| **Scale: the same shapes with more atoms.** | | | | | | | | | | | | | | | |
| `x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 A...` | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ plain, ✅ indexed | ✅ optimal | satisfiable | 7 |
| `x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 A...` | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ plain, ✅ indexed | ✅ optimal | satisfiable | 31 |
| `x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 A...` | ✅ optimal | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ missed | ❌ missed | ❌ missed | ✅ optimal | ✅ optimal | ❌ missed | ❌ plain, ✅ indexed | ✅ optimal | satisfiable | 127 |
| **Optimal, of the probes judged** | 29 of 57 | 7 of 57 | 25 of 52 | 23 of 57 | 14 of 57 | 25 of 57 | 21 of 56 | 20 of 56 | 30 of 52 | 23 of 52 | 19 of 50 | 31 of 57 | 25 of 51 | | |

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
  and the setting's rounds spread by at most 41 µs, at 128 atoms. The
  reference's planning time on the same predicates, measured the same way
  through the Go port, is in "Planning cost of the reference" below. It
  includes redundancy work, which the setting does not do.
- Every engine grades `(x = 1 OR x = 2) AND (x = 3 OR x = 4)` the same as
  `x IN (1, 2) AND x IN (3, 4)`, so writing the IN list as ORs changes
  nothing.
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
- Wrong counts. ClickHouse returns 9,990 for `x NOT IN (1, NULL)` with
  `transform_null_in` at 0 or 1; SQL gives 0. Elasticsearch SQL gets
  `x NOT IN (1, NULL)` and `NOT (n = 1) OR n = 1` wrong; it applies a
  two-valued NOT. delphi translates SQL to MongoDB filters with SQL's
  three-valued meaning, and refuses `x NOT IN (1, NULL)`, which no MongoDB
  filter can express. That cell is n/a.
- ClickHouse also gives wrong counts with non-default settings that no probe
  enables: with `optimize_using_constraints = 1` and
  `convert_query_to_cnf = 1`, `p AND NOT p`, `x = 1 AND NOT x = 1`, and
  `x = 1 AND x <> 1` each return every row of the table.
- Elasticsearch's rejections are syntax: Elasticsearch SQL rejects column
  comparisons and `lower()`. delphi writes a bare boolean column `p` as
  `p = true`, the form Elasticsearch SQL accepts. Calcite's one rejection
  is `length()`, which Calcite does not have.

## Scale

Two sets of predicates grow one shape until something gives. The scale
families in `probes.sql`'s generator run each shape at 16, 64, 256, and
1,024 atoms (the two that distribute an OR run at 2 to 24 ORs), five times
each, with a 20-second limit per query. The large shapes run four chains at
1,024, 2,048, and 4,096 terms, three times each: `x <> k` (ne-chain),
`x > k` (gt-chain), `x = k` ORed (or-eq), and `x = k` ORed beside
`OR id = 7` (or-pk). Each engine ran under a 3,000 MB memory cap, which
a watchdog checks once a second. DuckDB grew by about 500 MB every 100 ms on
ne-chain at 4,096 terms, so it reached 5,013 MB between two checks. Times are
the median of the repeats for explain and execution together; memory is the
peak of the engine's processes, sampled every 100 ms. Times come from one
laptop and are preliminary; the memory figures and the failures are not.

Large shapes at 4,096 terms, with 1,024 terms in parentheses:

| Engine | ne-chain | gt-chain | or-eq | or-pk |
|---|---|---|---|---|
| DuckDB 2.0.1 | ❌ killed at 5,013 MB (802 ms, 519 MB; 2,048 terms took 1,870 MB) | 191 ms, 80 MB | 402 ms, 86 MB | 480 ms, 97 MB |
| SQLite 3.55.0 | 🚫 rejected: expression tree deeper than 1,000 | 🚫 rejected | 🚫 rejected | 🚫 rejected |
| DataFusion 56.0.0 | 5,414 ms, 85 MB (385 ms) | 4,610 ms, 80 MB (323 ms) | 5,390 ms, 83 MB (383 ms) | 5,454 ms, 88 MB (387 ms) |
| Hyper 0.0.27579 | 50 ms, 175 MB | 36 ms, 168 MB | 43 ms, 171 MB | 44 ms, 170 MB |
| Calcite 1.42.0 | 🚫 error at every size | 🚫 error at every size | 🚫 error at every size | 🚫 error at every size |
| PostgreSQL 19.0 | 78 ms, 108 MB | 78 ms, 98 MB | 76 ms, 107 MB | 41 ms, 80 MB |
| MySQL 26.10.0 | 164 ms, 591 MB | 191 ms, 587 MB | not measured (155 ms, 579 MB at 2,048) | not measured (98 ms, 580 MB at 2,048) |
| MariaDB 13.1.2 | 165 ms, 163 MB | 163 ms, 163 MB | 175 ms, 171 MB | 762 ms, 173 MB (65 ms) |
| ClickHouse 26.11.16.15 | 5,717 ms, 484 MB (1,827 ms, 222 MB) | 5,596 ms, 480 MB | 5,474 ms, 452 MB | 5,617 ms, 511 MB |
| CockroachDB 26.4.2 | 424 ms, 935 MB | 421 ms, 926 MB | 3,724 ms, 951 MB (570 ms) | 451 ms, 927 MB |
| MongoDB 9.0.9 | 595 ms, 262 MB | 293 ms, 247 MB | 126 ms, 225 MB | 127 ms, 223 MB |
| Elasticsearch 9.6.0 | ❌ server stopped answering (1,582 ms at 1,024; "all shards failed" at 2,048) | ❌ server stopped answering (8,407 ms at 2,048) | ❌ server stopped answering (13,889 ms at 2,048) | ❌ server stopped answering (16,455 ms at 2,048) |

What the large shapes show:

- DuckDB 2.0.1 is the only engine whose memory grows without bound with
  predicate size: a chain of `x <> k` takes 519 MB at 1,024 terms, 1,870 MB
  at 2,048, and passed 5,000 MB at 4,096 before the cap killed it. DuckDB
  1.5.2 ran the same 4,096-term chain in 512 ms and 56 MB. The scale family
  `valid` (`x > k OR x <= k` pairs) shows the same growth on 2.0.1, from
  51 MB at 16 pairs to 1,358 MB at 1,024; 1.5.2 stayed near 70 MB.
- Time grows faster than the term count on DataFusion (about 14x for 4x the
  terms), Elasticsearch (about 9x for 2x), CockroachDB on or-eq (6.5x), and
  ClickHouse (3x). PostgreSQL, MySQL, MariaDB, Hyper, and MongoDB grow by
  less than 2x from 1,024 to 4,096 terms.
- Elasticsearch fails past 2,048 terms: the first query at 4,096 left the
  server refusing connections. The cause was not separated from
  Elasticsearch's limits on boolean clauses.
- SQLite rejects every large shape at parse time: it limits expression
  depth to 1,000, and delphi's predicates are left-deep chains.
- Calcite fails at every size from 1,024 terms. The error text names only
  the query, so the cause is not yet known.
- MySQL's two missing cells are a delphi failure, not MySQL's: at 4,096
  ORed terms, the JSON plan that delphi reads row counts from comes back
  cut short, and `json_extract` rejects it.
- No engine besides DuckDB 2.0.1 came near the memory cap. CockroachDB and
  MySQL hold 900 MB and 590 MB at every size, which is the server's own
  footprint, not the predicate's.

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
| online        | `python/reference.py`, no data                                                        | `satisfiable` or `unsatisfiable`, then each leaf that can become TRUE or FALSE             | the procedures that decided it                                     | theory checks                                                                                 |
| online-go     | `reference/`, the Go port of `online`, deciding the tree `python/reference.py` parses | the same as online                                                                         | the same as online                                                 | theory checks                                                                                 |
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

`online` and `z3` are references rather than databases. `online` runs the
best known procedure for each class of predicate, each a short function in
Python: a DPLL(T) search over OR branches that learns a nogood from each
conflict and backjumps past it (Prosser 1993; Marques-Silva and Sakallah
1999), with QuickXplain (Junker 2004) finding the conflict's cause;
Bellman-Ford for difference constraints, where `<>` against a constant is
an excluded point and `<>` between two columns is split only when the
solution breaks it; the Omega
test's GCD test, equality elimination, and Fourier-Motzkin real shadow for
wider linear constraints; complementary atoms for booleans and opaque terms;
string equality, the range of `lower()`, and a fragment of LIKE containment;
and the critical-constraint redundancy check of Dillig, Dillig, and Aiken,
which skips the check for a leaf that a sibling bounds at least as tightly.
Both read the setup's CREATE TABLE, so NOT NULL and CHECK act as premises
and a nullable column gets SQL's three-valued logic. The `online` procedures
are cheap enough to run while planning. `z3` answers the same questions with
an SMT solver, which is complete for more theories but too slow for a
planner, so it marks what is decidable at all. Neither holds data, so their
`result` assertions report UNKNOWN, and `reads` assertions, which budget
rows, do not apply to theory checks.
`probes/probe-axes.md` cites each procedure.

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
