# Delphi

*Disclaimer: This repo is entirely written by AI. The README is
largely written by AI. It is guided by a human. It is experimental and
may change vastly.*

Prints the plan each database chooses for a script of queries, so planners can
be compared across engines. With `-run` it also executes each query, shows the
result, and reports how much work the engine did. Each engine is driven
through the engine's own client, and delphi starts and stops a throwaway server for the engines
that need one.

```
go build
./delphi duckdb probes/probes.sql
./delphi -run -variant plain -variant indexed:setup=probes/indexes.sql \
  postgres probes/probes.sql
```

`-json` prints one JSON object per query and variant instead of the table,
each as soon as the query finishes, with `started_us` and `elapsed_us` for
the explain and execution together. `-query-timeout 20s` records a query
that has not finished by then as `FAIL timeout`, restarts the engine, and
goes on with the next query.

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

| Engine | Runs as | Plan | Rules named in CHANGED BY | Work (READ) |
|---|---|---|---|---|
| DuckDB | `duckdb` on a file | `EXPLAIN (FORMAT json)` | no | rows scanned, from the profiler |
| SQLite | `sqlite3` on a file | `EXPLAIN QUERY PLAN` | with a debug build: the tree-trace rewrites | virtual machine steps (`.stats vmstep`) |
| DataFusion | `datafusion-cli`, setup replayed per query | final logical plan from `EXPLAIN VERBOSE` | yes: each optimizer rule that changed the plan | rows entering the filters above each scan |
| ClickHouse | `clickhouse local` on a directory | the query after every analyzer pass, then `EXPLAIN indexes = 1` | yes: each analyzer pass that changed the query | `SelectedRows` profile event |
| PostgreSQL | throwaway cluster on a Unix socket | `EXPLAIN (COSTS OFF)` | no | rows each table scan returned plus rows the scan's filter removed |
| MySQL | throwaway `mysqld` on a Unix socket | `EXPLAIN FORMAT=TREE` | yes: optimizer-trace condition steps that changed the WHERE clause | rows times loops over the table scans and lookups of `EXPLAIN ANALYZE` |
| MariaDB | throwaway `mariadbd` on a Unix socket | `EXPLAIN EXTENDED`, with the rewritten WHERE clause | yes: optimizer-trace condition steps | `r_rows` times `r_loops` from `ANALYZE FORMAT=JSON` |
| CockroachDB | throwaway in-memory node | `EXPLAIN (OPT)` | no | rows decoded from the key-value layer |
| Calcite | Java driver in `calcite/`, in-memory tables | the chosen plan, conditions in column names | rules that produced a node of the chosen plan | not counted: Calcite has no storage |
| Hyper | `tableauhyperapi` through `python/driver.py`, on a file | `EXPLAIN (FORMAT JSON)`, with each scan's restrictions | no | `processed-rows` of each scan, from `EXPLAIN (ANALYZE)` |
| MongoDB | throwaway `mongod`, through `python/driver.py` | the find filter sent, the server's normalized `parsedQuery`, and the winning plan's stages | no | documents examined |
| Elasticsearch | throwaway single-node cluster with a 512 MB heap, through `python/driver.py` | the query DSL that `_sql/translate` produces and the Lucene query it rewrites to | no | calls that advanced the top-level Lucene query, which is one more than the matches it visited |
| online | `python/reference.py`, no data | `satisfiable` or `unsatisfiable`, then each leaf that can become TRUE or FALSE | the procedures that decided it | theory checks |
| online-go | `reference/`, the Go port of `online`, deciding the tree `python/reference.py` parses | the same as online | the same as online | theory checks |
| z3 | `python/oracle.py` asking Z3, no data | the same questions, decided by Z3 | no | not counted |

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

## Results, 2026-12-12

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

## Harvested cases, 2026-12-12

Every probe in `probes.sql` was designed from a class the reference already
handles, so the Results table cannot show a case an engine simplifies that the
reference cannot. `probes/harvested.sql` takes the
cases from the engines' own simplifier tests instead:

| Engine | Tests read | Source release |
|---|---|---|
| CockroachDB | `pkg/sql/opt/norm/testdata/rules/` `comp`, `bool`, `numeric`, `fold_constants`, `select`, and `scalar` | v26.2.9, the newest tag GitHub publishes (the binary run is v26.4.2) |
| Calcite | `core/src/test/java/org/apache/calcite/rex/RexProgramTest.java` | 1.42.0 |
| DataFusion | `datafusion/optimizer/src/simplify_expressions/` `expr_simplifier.rs` and `simplify_predicates.rs` | 56.0.0 |
| DuckDB | the 14 simplifier tests under `test/optimizer/` | v2.0.1 |
| PostgreSQL | `src/test/modules/test_predtest/`, which asks `predtest.c` whether one clause implies or refutes another | REL_19_0 |

Each case is written as a WHERE clause over one table whose columns keep the
test's types and nullability, and the query's note names the source file and line,
the test, and what the test expects the engine to do. The 2,143 cases give
751 distinct predicates. Each `result` comes from a three-valued evaluator
over the data definition in the script's header, not from an engine.

Each judged case falls in one class:

| Class | Meaning |
|---|---|
| (a) | the engine's test simplifies the predicate, and the reference finds the same: unsatisfiable, valid, or the dropped leaves redundant |
| (b) | the engine's test makes a leaf, or the whole predicate, TRUE or FALSE, or removes or combines leaves, and the reference does not |
| (b), term | the engine folds a construct inside one leaf (`c = TRUE` to `c`, `CASE WHEN k > 0 THEN TRUE END` to `k > 0`, `LIKE '%%a%%'` to `LIKE '%a%'`), so no leaf becomes TRUE or FALSE and the reference has nothing to report |
| (c) | the reference simplifies the predicate, and neither the engine's test nor the engine's release run does |
| (d) | the engine's semantics differ from the reference's, so a reference verdict can be wrong for that engine |
| neither | the test shows the engine leaving the predicate alone, and the reference finds nothing either |

A test of one rule can leave alone what the rest of the optimizer folds, so
a case is (c) only when the release delphi ran also keeps the predicate:
DataFusion's `k < 5 AND k >= 5` is "unchanged" in `simplify_predicates.rs`
and planned empty end to end, which makes it (a). Literal `TRUE` and `FALSE`
leaves count as (a), since the reference drops them while parsing. Rewrites
of the same size (pushing NOT down, moving constants, expanding BETWEEN) are
skipped as normalization.

| Engine | Cases | Skipped | Judged | (a) | (b) | (b), term | (c) | (d) | Neither |
|---|---|---|---|---|---|---|---|---|---|
| Calcite | 647 | 353 | 294 | 139 | 88 | 54 | 0 | 0 | 13 |
| CockroachDB | 690 | 548 | 142 | 50 | 33 | 17 | 2 | 3 | 37 |
| DataFusion | 423 | 267 | 156 | 91 | 21 | 18 | 1 | 0 | 25 |
| DuckDB | 235 | 210 | 25 | 15 | 1 | 0 | 0 | 0 | 9 |
| PostgreSQL | 148 | 58 | 90 | 33 | 5 | 0 | 1 | 0 | 51 |
| All | 2,143 | 1,436 | 707 | 328 | 148 | 89 | 4 | 3 | 135 |

PostgreSQL's 148 cases are two per `test_predtest` call: whether clause B
makes clause A redundant (strong implication), and whether A AND B is never
true (weak refutation).

| Reason a case was skipped | Cases |
|---|---|
| not a WHERE predicate (a projection or aggregate that is not boolean) | 408 |
| no standard SQL form (tuples, ILIKE, regular expressions, SIMILAR TO, casts, division, empty IN lists) | 195 |
| a function the setup lacks (substrings, list functions, test-defined operators) | 190 |
| a type the setup lacks (dates, timestamps, decimals, arrays, JSON) | 166 |
| a rewrite of the same size | 147 |
| a join or a subquery | 106 |
| a duplicate of an earlier case | 80 |
| more columns of one kind than the setup has | 69 |
| not a rewrite of a predicate (plan shape, cardinality, digests) | 62 |
| a placeholder | 12 |
| an integer compared with a string, which each engine coerces differently | 1 |

What the reference misses, class (b), by the construct it lacks:

| Construct | Cases | Example, with the engine's result |
|---|---|---|
| combining leaves into a new leaf | 36 | `i <= 1 AND i >= 1` to `i = 1`, `k IN (1, 2, 3, 4) AND k IN (4, 5, 6, 7)` to `k = 4`, and `k <> 1 OR k <> 2` to `k IS NOT NULL` (Calcite, DataFusion) |
| comparisons of constants | 25 | `'abc' < 'def'` to TRUE, `1 IS NULL` to FALSE, `'foo' IN ('a', 'b', 'c')` to FALSE, `2.0 = 2` to TRUE (Calcite, CockroachDB, DataFusion) |
| NULL literal as a condition | 22 | `k = 1 AND NULL` and `FALSE OR NULL` to FALSE, `i = 1 OR NULL` to `i = 1` (all three) |
| IS [NOT] TRUE, FALSE, and UNKNOWN | 15 | `(c) AND (c IS FALSE)` refuted by PostgreSQL's `predtest.c`, and `c OR c IS NOT TRUE` to TRUE (Calcite) |
| CASE | 12 | `CASE WHEN k > 0 THEN FALSE END` to FALSE (CockroachDB) |
| NULL propagating through a strict operator | 11 | `(i + j) IS NULL` to FALSE on NOT NULL columns, and `(k * m) IS NOT NULL` dropped beside `k * m > 10` (Calcite) |
| `LIKE '%'` matching every string | 11 | `s LIKE '%'` to TRUE, `s NOT LIKE '%'` to FALSE (Calcite, DataFusion) |
| IS [NOT] DISTINCT FROM | 6 | `k IS NOT DISTINCT FROM 10 AND k IS NOT DISTINCT FROM 20` to FALSE (Calcite) |
| a boolean column ordered against a literal | 4 | `b > TRUE` to FALSE (Calcite) |
| COALESCE | 3 | `COALESCE(+k, i) IS NOT NULL` to TRUE on a NOT NULL `i` (Calcite) |
| factoring a shared conjunct out of OR arms | 2 | `(k = 1 AND m = 1) OR (k = 1 AND n = 1)` to `k = 1 AND (m = 1 OR n = 1)` (DuckDB, CockroachDB) |
| a negative decimal literal, which the parser rejects | 1 | `f = -0.0 AND f >= 0.0` to `f = 0.0` (DataFusion) |

Class (c) holds four cases. CockroachDB keeps the duplicate in `c OR d OR d`
and both copies of `(i = 10 OR k = 20) AND (k = 20 OR i = 10)`. DataFusion
keeps `k NOT IN (1, 2, 3, 4) OR k <> 5 OR k NOT IN (6, 7, 8, 9)`, where the
reference finds each of the three leaves redundant. PostgreSQL's `predtest.c` does not
refute `(c) AND (c IS UNKNOWN)`. Class (d) holds three CockroachDB tests
whose constant `9223372036854775807 + 436256318` overflows a 64-bit integer:
CockroachDB folds the comparison to NULL, PostgreSQL stops with `bigint out
of range`, and the reference computes the sum exactly. The Go port cannot
read those three trees, because the constants overflow the port's int64 fields.

Every engine returned the evaluator's count on every query it ran, except
where collation decides the answer. PostgreSQL's cluster sorts `'Foo'` after
`'foo'`, so `u < 'foo'` counts 611 rows where byte order counts 778, and
SQLite's case-insensitive LIKE counts 445 rows for `u LIKE '%%A%%%'` where a
case-sensitive match counts 111. No reference verdict depends on either:
the reference keeps string order as an opaque atom, and none of the reference's LIKE
verdicts on these cases changes under case-insensitive matching.

The data also catches verdicts that are wrong for every engine. Replacing
each leaf the reference calls redundant by the value it claims keeps the
count in 211 of the 215 claims checked. These are wrong:

- `online` and `online-go` read `x NOT LIKE p` as `x LIKE p`. sqlglot 30.40
  parses the infix form as a LIKE node with a `negate` flag, which
  `literal()` does not read. `u NOT LIKE 'f%' AND u LIKE 'b%'` is called
  unsatisfiable, though 167 rows satisfy it, and `u NOT LIKE 'foo'` is
  called redundant beside `u LIKE 'foo'`. `probes.sql` writes `NOT s LIKE`, which
  parses as a NOT node, so the Results table is unaffected.
- A leaf on a nullable column is taken as TRUE only when the column is not
  NULL, which holds for strict leaves and fails for null-tolerant ones, and a
  comparison with a NULL literal is taken as never TRUE. So `k IS DISTINCT
  FROM NULL` (858 rows), `k IS NOT DISTINCT FROM NULL` (142 rows), and
  `k IS NULL AND k IS DISTINCT FROM 5` (142 rows) are called unsatisfiable,
  and `k IS NOT NULL` is called redundant beside `(k < m) IS NOT TRUE`, which
  raises the count from 399 to 529.
- `NULL IS NOT TRUE` is called unsatisfiable, though it holds on every row.
  `TRUE = FALSE` is called valid, and `TRUE <> FALSE` unsatisfiable.
- `z3` shares the NOT LIKE error, and it also treats NULL literals and IS
  NULL of an expression as never NULL: it calls `(k + m) IS NULL`
  unsatisfiable (220 rows) and `NULL IS NOT NULL` valid. On these constructs
  it is not a check on `online`.

The claim that the reference is more complete than the engines does not
hold as stated. It holds for the theories the probes cover: integer bounds
and differences between columns, linear integer arithmetic, string
equality, the LIKE fragment, IN lists over a column, and opaque booleans.
There, no harvested case shows an engine finding a contradiction, a valid
predicate, or a redundant leaf that the reference misses, and the (b) cases
in those theories are rewrites the reference's output cannot express: combining leaves
into a new one, and factoring. Outside them, at least one engine is more
complete: Calcite on SQL's three-valued operators (IS TRUE and the
related tests, IS DISTINCT FROM, NULL literals, and NULL propagation through
strict operators), CockroachDB on CASE, and all three of Calcite,
CockroachDB, and DataFusion on comparisons between constants and on
`LIKE '%'`. The reference is also unsound on infix NOT LIKE and on
null-tolerant operators, and either needs fixing before the comparison in
the Results section can be read as a lower bound for an engine.

To rerun, from the repository root (CockroachDB takes about four minutes
for the 751 queries):

```
./delphi -json online probes/harvested.sql
./delphi -run -json -query-timeout 20s cockroach probes/harvested.sql
```

## Scale, 2026-12-12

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

## Planning cost of the reference, 2026-12-12

`online-go` is `online` ported to Go in `reference/`. The driver still
parses each predicate with sqlglot, and `reference.py tree` hands the port
the same literal tree `online` reasons about. The port then repeats
`online`'s search step for step. Each `Reference` holds one arena of
68.2 MB, sized from the work budget of 1,000,000 literals
(`reference.Budget`), and a call allocates nothing: noalloc finds no
allocating line in the 111 functions `Online` and `Decide` reach, with no
exemptions, and a test checks for 0 allocations per call on every shape. A
working set that would pass a capacity ends the call with "unknown" and
names the cap, as the work budget does.

The search in `satisfiable()` is DPLL(T) with conflict-directed
backjumping (Prosser 1993) and learned nogoods (Marques-Silva and Sakallah
1999, the GRASP solver). A failed theory check is explained by the
decisions it needs, which QuickXplain (Junker 2004) finds with a few more
checks. No later branch repeats that combination,
and the search jumps back past the deepest decision in it. Two other
shortcuts skip work the search would otherwise do. A variable bounded only
against constants takes the `<>` points it must avoid as excluded points,
so it needs no case split: it has a value unless those points fill the
range between the variable's bounds. In the redundant-leaf pass, a leaf
whose terms a sibling bounds at least as tightly is redundant as TRUE with
no theory check, since every sibling is in the leaf's critical constraint. Tests compare
both shortcuts against the full search on every scale shape and on every
pair of operators under AND and OR.

Checked against `online`, through delphi on the 68 probes and through
`cmd/refbench -print` on the 38 distinct predicates of the scale families,
the port gives the same plan lines, the same procedures in the same order,
and the same theory-check count on every one. z3 agrees with the verdict and the redundant leaves on every
probe. On the scale families, 32 of 38 agree in full with z3. On 4, one
side gave no answer: z3 timed out after 60 s on three (`bounds-implied` and
`or-pk` at 1,024 atoms and `dead-arms` at 2,049), and the reference stopped
on the work budget on `valid` at 2,048, which z3 proved valid. On the last
2 (`dead-arms` at 129 and 513 atoms) the verdicts agree and the budget ran
out partway through the redundant-leaf pass, so the reference lists 113 of
z3's 128 redundant leaves and 13 of 512, with none that z3 does not list.

One cap can change what the port reports. Floyd-Warshall in theory
combination stops at 256 variables, so a predicate with a function term
and more than 256 variables in the difference bounds skips theory
combination. That can miss a contradiction `online` finds but never
invents one, and the plan says so in a note line. No probe or scale family
has such a predicate. The other caps (literals, open ORs, the trail,
learned nogoods, bounds, Fourier-Motzkin rows, coefficients, recursion
depth of 8,192, and 64-bit overflow) gave no unknown on any probe or scale
family.

Memory and work per atom stay flat. At 8, 32, and 128 atoms the arena a
call uses stays between 11 and 318 bytes per atom on every shape the tests
build, and the literals examined per theory check and the theory checks
that decide the verdict stay flat per atom. Bellman-Ford takes one round
per variable to prove a negative cycle, so `cycle` does that much more
work per atom. The work budget counts literals examined and nogood
entries learned. Choosing the next OR scans each open OR's arms for a
nogood that rules them out, and that scan is not counted: on `dead-arms`
at 2,049 atoms it is about a third of the call's time.

### Planning time

Each engine planned every probe 21 times in one client session, with the
first thrown away, in a fresh process and a fresh server for each run.
Seven runs rotated through the engines in a different order each time, so
load on the machine (load average 2.9 to 4.1) fell on every engine alike. A
cell is the median of the seven runs' medians, with the lowest and highest
run median in parentheses. Since every run is the same code, the spread
between runs is the noise. `delphi -plan-time N ENGINE SCRIPT` prints
these timings, one JSON line per query.

| Engine | Version | What is timed | Median spread between runs |
|---|---|---|---|
| PostgreSQL | 19.0 | `Planning Time` from `EXPLAIN (SUMMARY)` | 21% |
| DuckDB | v2.0.1 | the profiler's optimizer and physical planner phases; binding excluded | 14% |
| SQLite | 3.55.0 | user plus system CPU time of `EXPLAIN QUERY PLAN`, from `.timer` | 36% |
| ClickHouse | 26.11.16.15 | the profile events QueryAnalysisMicroseconds, QueryPlanBuildMicroseconds, and QueryPlanOptimizeMicroseconds, summed | 24% |
| CockroachDB | v26.4.2 | `planning time` from `EXPLAIN ANALYZE`, with `sql.query_cache.enabled` off; above 1 ms it prints whole milliseconds | 28% |
| MySQL | 26.10.0 | `SHOW PROFILE` stages optimizing, statistics, and preparing of `EXPLAIN FORMAT=TREE` | 21% |
| MariaDB | 13.1.2-MariaDB | `SHOW PROFILE` stages optimizing, statistics, and preparing of `EXPLAIN` | 25% |

The reference's columns come from `cmd/refbench`, which times `Online()`
(the whole call) and `Decide()` (the verdict alone, without the
redundant-leaf pass) on the loaded tree, with parsing excluded. Seven
rounds ran an A/B pair of fresh processes in alternating order, each making
200 calls per probe in 9 batches after one warm-up call of each. A cell is
the median of the 14 runs' medians, with the range in parentheses. Running
the same binary on both sides of each pair measured the noise first: the
two sides' medians differed by 6% on the median probe and 18% at the 90th
percentile, at load average 7.6 to 8.9. The arena column is the most the
arena held while deciding the probe.

| Probe | Reference arena peak | Reference, whole call | Reference, verdict only | PostgreSQL 19.0 | DuckDB 2.0.1 | SQLite 3.55.0 | ClickHouse 26.11.16.15 | CockroachDB 26.4.2 | MySQL 26.10.0 | MariaDB 13.1.2 |
|---|---|---|---|---|---|---|---|---|---|---|
| **Calibration: one row by primary key, the work a folded contradiction should cost.** | | | | | | | | | | |
| `id = 7` | 1.7 KB | 1.8 µs (1.2 µs to 2.0 µs) | 0.9 µs (0.6 µs to 1.0 µs) | 6.0 µs (5.0 µs to 6.0 µs) | 44 µs (42 µs to 48 µs) | 2.0 µs (2.0 µs to 2.0 µs) | 258 µs (226 µs to 296 µs) | 78 µs (72 µs to 94 µs) | 9.0 µs (8.5 µs to 10 µs) | 5.0 µs (4.0 µs to 5.0 µs) |
| **Base: an unsatisfiable pair of bounds on one column.** | | | | | | | | | | |
| `x > 5 AND x < 3` | 1.8 KB | 0.3 µs (0.2 µs to 0.4 µs) | 0.3 µs (0.2 µs to 0.4 µs) | 6.0 µs (5.0 µs to 7.0 µs) | 41 µs (38 µs to 42 µs) | 2.0 µs (2.0 µs to 2.0 µs) | 224 µs (218 µs to 285 µs) | 62 µs (56 µs to 86 µs) | 12 µs (11 µs to 15 µs) | 4.0 µs (3.5 µs to 4.0 µs) |
| **Goal: which question the simplifier answers.** | | | | | | | | | | |
| `x > 5 OR x <= 5` | 1.8 KB | 1.0 µs (0.7 µs to 1.1 µs) | 1.0 µs (0.7 µs to 1.1 µs) | 6.5 µs (5.5 µs to 8.0 µs) | 54 µs (53 µs to 57 µs) | 2.0 µs (2.0 µs to 2.0 µs) | 328 µs (296 µs to 540 µs) | 99 µs (86 µs to 112 µs) | 12 µs (10 µs to 15 µs) | 3.0 µs (3.0 µs to 4.0 µs) |
| `x > 5 AND x > 3` | 2.2 KB | 2.2 µs (1.5 µs to 2.3 µs) | 1.1 µs (0.8 µs to 1.2 µs) | 6.0 µs (5.0 µs to 6.0 µs) | 48 µs (45 µs to 53 µs) | 2.0 µs (2.0 µs to 2.5 µs) | 300 µs (281 µs to 320 µs) | 89 µs (86 µs to 98 µs) | 11 µs (11 µs to 12 µs) | 4.0 µs (3.0 µs to 4.0 µs) |
| `s LIKE '%123%' AND s LIKE '%12%'` | 1.9 KB | 2.3 µs (1.6 µs to 2.6 µs) | 1.1 µs (0.8 µs to 1.2 µs) | 8.0 µs (8.0 µs to 9.0 µs) | 59 µs (51 µs to 64 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 380 µs (314 µs to 396 µs) | 92 µs (84 µs to 96 µs) | 11 µs (11 µs to 12 µs) | 3.0 µs (3.0 µs to 4.0 µs) |
| `s LIKE '%12%' AND s LIKE '%12%'` | 1.8 KB | 1.6 µs (1.2 µs to 1.8 µs) | 1.1 µs (0.8 µs to 1.2 µs) | 8.0 µs (7.0 µs to 9.0 µs) | 58 µs (53 µs to 64 µs) | 2.0 µs (2.0 µs to 2.5 µs) | 316 µs (302 µs to 377 µs) | 90 µs (87 µs to 116 µs) | 11 µs (11 µs to 13 µs) | 3.0 µs (3.0 µs to 3.0 µs) |
| `s LIKE '%99%' OR s LIKE '%99%'` | 1.9 KB | 2.5 µs (1.8 µs to 2.7 µs) | 1.0 µs (0.8 µs to 1.2 µs) | 6.0 µs (6.0 µs to 7.0 µs) | 61 µs (56 µs to 73 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 292 µs (247 µs to 346 µs) | 86 µs (77 µs to 102 µs) | 11 µs (11 µs to 12 µs) | 3.0 µs (3.0 µs to 4.0 µs) |
| `x = 1 OR s LIKE '%77%' OR (x = 1 AND s LIKE '%99%')` | 2.6 KB | 6.8 µs (5.0 µs to 7.6 µs) | 1.4 µs (1.1 µs to 1.6 µs) | 9.0 µs (8.0 µs to 10 µs) | 79 µs (74 µs to 84 µs) | 3.0 µs (3.0 µs to 3.5 µs) | 468 µs (350 µs to 480 µs) | 118 µs (109 µs to 138 µs) | 14 µs (13 µs to 14 µs) | 5.0 µs (4.0 µs to 5.0 µs) |
| `x = 1 OR (x = 1 AND s LIKE '%99%')` | 2.5 KB | 4.6 µs (3.3 µs to 5.2 µs) | 1.3 µs (1.0 µs to 1.5 µs) | 5.0 µs (5.0 µs to 5.0 µs) | 64 µs (61 µs to 72 µs) | 2.5 µs (2.0 µs to 3.0 µs) | 340 µs (313 µs to 372 µs) | 88 µs (80 µs to 104 µs) | 13 µs (11 µs to 17 µs) | 4.0 µs (4.0 µs to 5.0 µs) |
| `(x = 1 AND s LIKE '%00%') OR (x = 1 AND s LIKE '%10%')` | 2.5 KB | 11 µs (8.0 µs to 12 µs) | 1.6 µs (1.2 µs to 1.7 µs) | 9.0 µs (9.0 µs to 10 µs) | 96 µs (86 µs to 100 µs) | 3.0 µs (3.0 µs to 4.0 µs) | 554 µs (496 µs to 640 µs) | 108 µs (96 µs to 117 µs) | 14 µs (12 µs to 15 µs) | 5.0 µs (4.0 µs to 5.0 µs) |
| `(x = 1 AND s LIKE '%00%') OR (x = 2 AND s LIKE '%20%')` | 2.4 KB | 8.4 µs (6.5 µs to 9.2 µs) | 1.6 µs (1.2 µs to 1.7 µs) | 9.0 µs (9.0 µs to 10 µs) | 139 µs (130 µs to 150 µs) | 3.0 µs (3.0 µs to 5.0 µs) | 518 µs (477 µs to 599 µs) | 100 µs (89 µs to 127 µs) | 14 µs (12 µs to 15 µs) | 5.0 µs (4.0 µs to 5.0 µs) |
| `(p AND q) OR (NOT p AND r) OR (q AND r)` | 3.1 KB | 15 µs (12 µs to 16 µs) | 2.1 µs (1.7 µs to 2.3 µs) | 6.0 µs (5.0 µs to 13 µs) | 50 µs (47 µs to 57 µs) | 2.5 µs (2.0 µs to 3.0 µs) | 458 µs (429 µs to 502 µs) | 103 µs (90 µs to 130 µs) | 16 µs (15 µs to 19 µs) | 5.0 µs (5.0 µs to 6.0 µs) |
| `x = 0 OR x = 6 OR x = 12 OR x = 18` | 2.6 KB | 5.2 µs (4.4 µs to 5.6 µs) | 1.1 µs (0.9 µs to 1.1 µs) | 6.0 µs (6.0 µs to 8.0 µs) | 71 µs (64 µs to 73 µs) | 3.0 µs (2.5 µs to 4.0 µs) | 338 µs (314 µs to 376 µs) | 104 µs (79 µs to 106 µs) | 13 µs (12 µs to 15 µs) | 4.0 µs (4.0 µs to 5.0 µs) |
| **Atom theory: what the atoms mean.** | | | | | | | | | | |
| `p AND NOT p` | 1.4 KB | 0.2 µs (0.1 µs to 0.2 µs) | 0.2 µs (0.1 µs to 0.2 µs) | 4.0 µs (4.0 µs to 5.0 µs) | 36 µs (33 µs to 38 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 279 µs (244 µs to 336 µs) | 58 µs (48 µs to 60 µs) | 4.0 µs (4.0 µs to 4.0 µs) | 1.0 µs (1.0 µs to 2.0 µs) |
| `x IN (1, 2) AND x IN (3, 4)` | 1.9 KB | 0.3 µs (0.2 µs to 0.3 µs) | 0.3 µs (0.2 µs to 0.3 µs) | 6.0 µs (6.0 µs to 7.0 µs) | 52 µs (49 µs to 57 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 354 µs (336 µs to 380 µs) | 54 µs (51 µs to 67 µs) | 12 µs (11 µs to 13 µs) | 4.0 µs (3.0 µs to 4.0 µs) |
| `x = 1 AND x <> 1` | 1.8 KB | 0.3 µs (0.3 µs to 0.3 µs) | 0.3 µs (0.2 µs to 0.3 µs) | 5.0 µs (5.0 µs to 5.0 µs) | 40 µs (37 µs to 43 µs) | 2.0 µs (2.0 µs to 2.5 µs) | 248 µs (215 µs to 273 µs) | 58 µs (51 µs to 142 µs) | 4.0 µs (4.0 µs to 4.5 µs) | 1.0 µs (1.0 µs to 2.0 µs) |
| `x > 1 AND x < 2` | 1.8 KB | 0.3 µs (0.2 µs to 0.3 µs) | 0.3 µs (0.2 µs to 0.3 µs) | 6.0 µs (5.0 µs to 6.0 µs) | 51 µs (46 µs to 54 µs) | 2.0 µs (2.0 µs to 2.0 µs) | 366 µs (322 µs to 440 µs) | 62 µs (58 µs to 98 µs) | 11 µs (10 µs to 12 µs) | 4.0 µs (3.0 µs to 4.0 µs) |
| `x < y AND y < x` | 1.8 KB | 0.3 µs (0.2 µs to 0.3 µs) | 0.3 µs (0.2 µs to 0.3 µs) | 5.0 µs (4.0 µs to 5.0 µs) | 47 µs (43 µs to 50 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 392 µs (346 µs to 518 µs) | 89 µs (78 µs to 98 µs) | 12 µs (10 µs to 13 µs) | 4.0 µs (3.0 µs to 4.0 µs) |
| `x <= y - 3 AND y <= x` | 1.8 KB | 0.3 µs (0.2 µs to 0.3 µs) | 0.3 µs (0.2 µs to 0.3 µs) | 4.5 µs (4.0 µs to 5.0 µs) | 47 µs (46 µs to 54 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 412 µs (357 µs to 482 µs) | 96 µs (81 µs to 102 µs) | 13 µs (12 µs to 14 µs) | 4.0 µs (3.0 µs to 4.0 µs) |
| `x IN (0, 1) AND y IN (0, 1) AND z IN (0, 1) AND x <> y AND...` | 4.8 KB | 5.7 µs (4.8 µs to 6.2 µs) | 5.6 µs (4.8 µs to 6.2 µs) | 9.0 µs (8.0 µs to 10 µs) | 91 µs (88 µs to 98 µs) | 3.0 µs (3.0 µs to 4.0 µs) | 686 µs (608 µs to 824 µs) | 116 µs (108 µs to 129 µs) | 17 µs (16 µs to 23 µs) | 5.0 µs (4.0 µs to 5.0 µs) |
| `x % 2 = 0 AND x % 2 = 1` | 1.8 KB | 0.3 µs (0.2 µs to 0.3 µs) | 0.3 µs (0.2 µs to 0.3 µs) | 5.0 µs (4.0 µs to 5.5 µs) | 44 µs (42 µs to 49 µs) | 2.5 µs (2.0 µs to 3.0 µs) | 268 µs (233 µs to 344 µs) | 84 µs (74 µs to 96 µs) | 4.0 µs (4.0 µs to 5.0 µs) | 2.0 µs (2.0 µs to 3.0 µs) |
| `s = '12' AND s = '13'` | 1.4 KB | 0.2 µs (0.1 µs to 0.2 µs) | 0.2 µs (0.1 µs to 0.2 µs) | 5.0 µs (4.0 µs to 5.0 µs) | 42 µs (38 µs to 44 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 238 µs (214 µs to 270 µs) | 64 µs (59 µs to 76 µs) | 4.0 µs (4.0 µs to 6.0 µs) | 2.0 µs (2.0 µs to 2.5 µs) |
| `lower(s) = 'ABC'` | 1.3 KB | 0.2 µs (0.1 µs to 0.2 µs) | 0.2 µs (0.1 µs to 0.2 µs) | 4.0 µs (4.0 µs to 5.0 µs) | 49 µs (46 µs to 57 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 277 µs (252 µs to 336 µs) | 90 µs (84 µs to 98 µs) | 10 µs (10 µs to 14 µs) | 3.0 µs (3.0 µs to 4.0 µs) |
| `x + y > 10 AND x < 2 AND y < 2` | 2.1 KB | 0.4 µs (0.3 µs to 0.4 µs) | 0.4 µs (0.3 µs to 0.4 µs) | 7.0 µs (6.0 µs to 7.0 µs) | 66 µs (62 µs to 78 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 582 µs (498 µs to 766 µs) | 94 µs (84 µs to 102 µs) | 13 µs (12 µs to 14 µs) | 4.0 µs (4.0 µs to 5.0 µs) |
| `2 * x = 3` | 1.4 KB | 0.2 µs (0.2 µs to 0.2 µs) | 0.2 µs (0.2 µs to 0.2 µs) | 4.0 µs (4.0 µs to 5.0 µs) | 42 µs (41 µs to 43 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 334 µs (306 µs to 396 µs) | 78 µs (72 µs to 89 µs) | 10 µs (10 µs to 11 µs) | 3.0 µs (3.0 µs to 3.5 µs) |
| `x + y = 1 AND x - y = 0` | 1.9 KB | 0.3 µs (0.3 µs to 0.3 µs) | 0.3 µs (0.3 µs to 0.3 µs) | 5.0 µs (5.0 µs to 6.5 µs) | 67 µs (62 µs to 72 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 472 µs (404 µs to 502 µs) | 90 µs (78 µs to 108 µs) | 13 µs (12 µs to 15 µs) | 4.0 µs (4.0 µs to 5.0 µs) |
| `s LIKE '%123%' AND NOT s LIKE '%12%'` | 1.4 KB | 0.2 µs (0.2 µs to 0.2 µs) | 0.2 µs (0.2 µs to 0.2 µs) | 8.0 µs (7.0 µs to 9.0 µs) | 56 µs (52 µs to 60 µs) | 2.0 µs (2.0 µs to 2.5 µs) | 353 µs (312 µs to 520 µs) | 94 µs (74 µs to 100 µs) | 12 µs (10 µs to 13 µs) | 3.0 µs (3.0 µs to 5.0 µs) |
| `s LIKE '1%' AND s LIKE '2%'` | 1.4 KB | 0.2 µs (0.2 µs to 0.2 µs) | 0.2 µs (0.2 µs to 0.2 µs) | 7.0 µs (7.0 µs to 9.0 µs) | 60 µs (59 µs to 68 µs) | 3.0 µs (2.0 µs to 4.0 µs) | 363 µs (318 µs to 448 µs) | 55 µs (52 µs to 60 µs) | 11 µs (10 µs to 12 µs) | 4.0 µs (3.0 µs to 4.0 µs) |
| `s = '12' AND s LIKE '%3%'` | 1.4 KB | 0.2 µs (0.2 µs to 0.2 µs) | 0.2 µs (0.2 µs to 0.2 µs) | 6.0 µs (6.0 µs to 7.5 µs) | 56 µs (52 µs to 61 µs) | 2.5 µs (2.0 µs to 4.0 µs) | 366 µs (334 µs to 398 µs) | 67 µs (60 µs to 70 µs) | 11 µs (10 µs to 13 µs) | 4.0 µs (4.0 µs to 5.0 µs) |
| **Theory combination: the contradiction needs facts from two theories.** | | | | | | | | | | |
| `x = 3 AND x % 2 = 0` | 2.8 KB | 0.7 µs (0.6 µs to 0.8 µs) | 0.7 µs (0.6 µs to 0.8 µs) | 5.5 µs (5.0 µs to 7.0 µs) | 63 µs (56 µs to 63 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 432 µs (411 µs to 476 µs) | 64 µs (58 µs to 75 µs) | 4.0 µs (3.0 µs to 4.0 µs) | 2.0 µs (1.0 µs to 2.0 µs) |
| `x = y AND x % 2 = 0 AND y % 2 = 1` | 3.8 KB | 1.2 µs (1.0 µs to 1.3 µs) | 1.2 µs (1.0 µs to 1.3 µs) | 7.0 µs (6.0 µs to 7.0 µs) | 57 µs (53 µs to 67 µs) | 3.0 µs (2.0 µs to 3.0 µs) | 596 µs (522 µs to 655 µs) | 102 µs (89 µs to 120 µs) | 14 µs (13 µs to 16 µs) | 5.0 µs (4.0 µs to 6.0 µs) |
| `s = '12' AND lower(s) = 'ab'` | 1.8 KB | 0.4 µs (0.4 µs to 0.5 µs) | 0.4 µs (0.4 µs to 0.5 µs) | 5.0 µs (5.0 µs to 6.0 µs) | 65 µs (59 µs to 67 µs) | 3.0 µs (2.0 µs to 3.0 µs) | 373 µs (354 µs to 388 µs) | 76 µs (65 µs to 94 µs) | 12 µs (11 µs to 13 µs) | 4.0 µs (4.0 µs to 5.0 µs) |
| **Truth values: n is NULL on every tenth row; the other columns are NOT NULL.** | | | | | | | | | | |
| `n > 5 AND n < 3` | 2.1 KB | 0.3 µs (0.3 µs to 0.3 µs) | 0.3 µs (0.3 µs to 0.3 µs) | 6.0 µs (5.0 µs to 6.5 µs) | 40 µs (37 µs to 43 µs) | 2.0 µs (2.0 µs to 2.5 µs) | 350 µs (337 µs to 408 µs) | 58 µs (53 µs to 64 µs) | 11 µs (10 µs to 11 µs) | 4.0 µs (3.0 µs to 4.0 µs) |
| `n > 5 OR n <= 5` | 2.8 KB | 6.0 µs (5.4 µs to 6.5 µs) | 1.9 µs (1.7 µs to 2.1 µs) | 6.0 µs (5.0 µs to 7.0 µs) | 54 µs (49 µs to 64 µs) | 2.0 µs (2.0 µs to 2.5 µs) | 363 µs (336 µs to 452 µs) | 86 µs (76 µs to 100 µs) | 11 µs (11 µs to 12 µs) | 3.0 µs (3.0 µs to 4.0 µs) |
| `NOT (n = 1) OR n = 1` | 2.8 KB | 5.8 µs (5.2 µs to 6.2 µs) | 1.8 µs (1.6 µs to 1.9 µs) | 5.0 µs (5.0 µs to 5.0 µs) | 62 µs (56 µs to 76 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 407 µs (384 µs to 504 µs) | 84 µs (74 µs to 98 µs) | 12 µs (10 µs to 15 µs) | 4.0 µs (3.0 µs to 4.0 µs) |
| `n IS NULL OR n IS NOT NULL` | 1.7 KB | 0.6 µs (0.6 µs to 0.7 µs) | 0.6 µs (0.6 µs to 0.7 µs) | 4.0 µs (4.0 µs to 5.0 µs) | 39 µs (34 µs to 43 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 322 µs (319 µs to 410 µs) | 84 µs (74 µs to 115 µs) | 11 µs (9.0 µs to 12 µs) | 3.5 µs (3.0 µs to 4.0 µs) |
| `n <> n` | 1.5 KB | 0.2 µs (0.2 µs to 0.2 µs) | 0.2 µs (0.2 µs to 0.2 µs) | 4.0 µs (3.0 µs to 5.0 µs) | 40 µs (37 µs to 41 µs) | 2.0 µs (2.0 µs to 2.0 µs) | 264 µs (232 µs to 325 µs) | 52 µs (48 µs to 58 µs) | 4.0 µs (3.0 µs to 4.0 µs) | 1.0 µs (1.0 µs to 1.0 µs) |
| `n = 1 AND n IS NULL` | 1.6 KB | 0.2 µs (0.1 µs to 0.2 µs) | 0.2 µs (0.1 µs to 0.2 µs) | 5.0 µs (4.0 µs to 5.5 µs) | 46 µs (42 µs to 49 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 360 µs (322 µs to 405 µs) | 57 µs (45 µs to 59 µs) | 4.0 µs (4.0 µs to 4.0 µs) | 2.0 µs (1.0 µs to 2.0 µs) |
| `x NOT IN (1, NULL)` | 1.7 KB | 0.3 µs (0.3 µs to 0.3 µs) | 0.3 µs (0.3 µs to 0.3 µs) | 4.5 µs (4.0 µs to 5.0 µs) | 41 µs (39 µs to 43 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 268 µs (230 µs to 299 µs) | 76 µs (68 µs to 90 µs) | 10 µs (9.0 µs to 13 µs) | 3.0 µs (3.0 µs to 4.0 µs) |
| **Structure: how far the contradiction sits from the top-level AND.** | | | | | | | | | | |
| `(x > 5 AND x < 3) OR id = 7` | 2.6 KB | 4.2 µs (3.8 µs to 4.4 µs) | 1.3 µs (1.2 µs to 1.4 µs) | 6.0 µs (6.0 µs to 8.0 µs) | 66 µs (62 µs to 68 µs) | 3.0 µs (2.0 µs to 3.5 µs) | 356 µs (337 µs to 398 µs) | 101 µs (87 µs to 111 µs) | 13 µs (12 µs to 16 µs) | 5.0 µs (4.0 µs to 5.0 µs) |
| `(x = 1 AND x = 2) OR id = 7` | 2.6 KB | 4.1 µs (3.8 µs to 4.4 µs) | 1.3 µs (1.2 µs to 1.4 µs) | 6.0 µs (5.0 µs to 6.0 µs) | 67 µs (63 µs to 76 µs) | 2.5 µs (2.0 µs to 3.0 µs) | 374 µs (350 µs to 428 µs) | 92 µs (82 µs to 108 µs) | 9.0 µs (8.0 µs to 11 µs) | 5.0 µs (5.0 µs to 6.0 µs) |
| `(p AND NOT p) OR id = 7` | 2.3 KB | 3.4 µs (3.2 µs to 3.6 µs) | 1.1 µs (1.1 µs to 1.2 µs) | 5.0 µs (5.0 µs to 6.0 µs) | 49 µs (48 µs to 56 µs) | 2.5 µs (2.0 µs to 3.0 µs) | 439 µs (418 µs to 472 µs) | 92 µs (80 µs to 126 µs) | 9.0 µs (8.0 µs to 11 µs) | 5.0 µs (5.0 µs to 6.0 µs) |
| `x >= 10 AND (x < 3 OR x < 7)` | 2.0 KB | 0.7 µs (0.6 µs to 0.7 µs) | 0.7 µs (0.6 µs to 0.7 µs) | 7.0 µs (6.0 µs to 9.0 µs) | 65 µs (62 µs to 68 µs) | 3.0 µs (2.5 µs to 3.0 µs) | 451 µs (426 µs to 490 µs) | 58 µs (53 µs to 64 µs) | 12 µs (11 µs to 15 µs) | 4.0 µs (3.5 µs to 5.0 µs) |
| `(x = 1 OR x = 2) AND (x = 3 OR x = 4)` | 2.8 KB | 2.7 µs (2.5 µs to 2.8 µs) | 2.7 µs (2.5 µs to 2.8 µs) | 6.0 µs (6.0 µs to 7.5 µs) | 72 µs (66 µs to 77 µs) | 3.0 µs (3.0 µs to 3.0 µs) | 560 µs (493 µs to 683 µs) | 63 µs (62 µs to 74 µs) | 13 µs (12 µs to 14 µs) | 5.0 µs (5.0 µs to 5.0 µs) |
| `(x = 1 OR y = 1) AND (x = 1 OR y <> 1) AND x <> 1` | 2.9 KB | 1.8 µs (1.6 µs to 1.9 µs) | 1.8 µs (1.6 µs to 1.8 µs) | 7.0 µs (6.0 µs to 8.0 µs) | 85 µs (78 µs to 89 µs) | 3.0 µs (3.0 µs to 3.0 µs) | 684 µs (632 µs to 862 µs) | 112 µs (100 µs to 182 µs) | 15 µs (14 µs to 18 µs) | 5.0 µs (5.0 µs to 6.0 µs) |
| **Width: how many atoms the contradiction needs together.** | | | | | | | | | | |
| `x > y AND y > 5 AND x < 3` | 2.0 KB | 0.3 µs (0.3 µs to 0.3 µs) | 0.3 µs (0.3 µs to 0.3 µs) | 6.0 µs (6.0 µs to 7.0 µs) | 42 µs (39 µs to 46 µs) | 2.5 µs (2.0 µs to 3.0 µs) | 284 µs (258 µs to 310 µs) | 100 µs (80 µs to 128 µs) | 12 µs (11 µs to 14 µs) | 4.0 µs (3.0 µs to 5.0 µs) |
| `x > y AND y > z AND z > 5 AND x < 3` | 2.2 KB | 0.3 µs (0.3 µs to 0.3 µs) | 0.3 µs (0.3 µs to 0.3 µs) | 6.5 µs (6.0 µs to 7.0 µs) | 46 µs (42 µs to 49 µs) | 3.0 µs (2.0 µs to 3.0 µs) | 315 µs (267 µs to 368 µs) | 108 µs (90 µs to 135 µs) | 14 µs (12 µs to 16 µs) | 4.0 µs (4.0 µs to 5.0 µs) |
| `x > y AND y > z AND z > w AND w > 5 AND x < 3` | 2.4 KB | 0.3 µs (0.3 µs to 0.4 µs) | 0.3 µs (0.3 µs to 0.4 µs) | 7.0 µs (6.0 µs to 8.0 µs) | 58 µs (56 µs to 60 µs) | 3.0 µs (3.0 µs to 3.5 µs) | 347 µs (320 µs to 374 µs) | 113 µs (100 µs to 168 µs) | 15 µs (13 µs to 17 µs) | 4.0 µs (4.0 µs to 5.0 µs) |
| `x < y AND y < z AND z < x` | 2.1 KB | 0.3 µs (0.3 µs to 0.3 µs) | 0.3 µs (0.3 µs to 0.3 µs) | 5.0 µs (5.0 µs to 5.5 µs) | 56 µs (53 µs to 61 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 490 µs (448 µs to 502 µs) | 91 µs (84 µs to 102 µs) | 14 µs (12 µs to 14 µs) | 4.0 µs (3.0 µs to 4.0 µs) |
| `x < y AND y < z AND z < w AND w < x` | 2.3 KB | 0.4 µs (0.3 µs to 0.4 µs) | 0.4 µs (0.3 µs to 0.4 µs) | 5.0 µs (5.0 µs to 6.0 µs) | 62 µs (57 µs to 65 µs) | 3.0 µs (2.0 µs to 3.0 µs) | 609 µs (512 µs to 636 µs) | 99 µs (92 µs to 344 µs) | 15 µs (13 µs to 16 µs) | 4.0 µs (4.0 µs to 4.0 µs) |
| **Premises: x is NOT NULL with CHECK (x >= 0), and s has CHECK (length(s) <= 5), where the engine accepts one.** | | | | | | | | | | |
| `x IS NULL` | 1.3 KB | 0.1 µs (0.1 µs to 0.1 µs) | 0.1 µs (0.1 µs to 0.1 µs) | 3.5 µs (3.0 µs to 4.0 µs) | 34 µs (31 µs to 37 µs) | 2.0 µs (1.0 µs to 3.0 µs) | 198 µs (176 µs to 226 µs) | 56 µs (45 µs to 64 µs) | 4.0 µs (3.0 µs to 4.0 µs) | 1.0 µs (1.0 µs to 1.0 µs) |
| `x < 0` | 1.5 KB | 0.2 µs (0.2 µs to 0.2 µs) | 0.2 µs (0.2 µs to 0.2 µs) | 5.0 µs (4.0 µs to 5.0 µs) | 43 µs (42 µs to 44 µs) | 2.0 µs (1.5 µs to 2.5 µs) | 242 µs (202 µs to 265 µs) | 78 µs (70 µs to 97 µs) | 10 µs (9.0 µs to 12 µs) | 3.0 µs (3.0 µs to 5.0 µs) |
| `x < 0 OR id = 7` | 2.3 KB | 2.5 µs (2.3 µs to 2.5 µs) | 1.0 µs (1.0 µs to 1.1 µs) | 5.0 µs (5.0 µs to 6.0 µs) | 56 µs (54 µs to 68 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 401 µs (372 µs to 484 µs) | 96 µs (84 µs to 110 µs) | 12 µs (12 µs to 15 µs) | 4.0 µs (4.0 µs to 4.0 µs) |
| `length(s) > 5` | 1.5 KB | 0.2 µs (0.2 µs to 0.2 µs) | 0.2 µs (0.2 µs to 0.2 µs) | 4.0 µs (4.0 µs to 4.0 µs) | 49 µs (45 µs to 54 µs) | 2.0 µs (2.0 µs to 2.5 µs) | 266 µs (240 µs to 284 µs) | 82 µs (75 µs to 102 µs) | 10 µs (9.0 µs to 11 µs) | 3.0 µs (3.0 µs to 3.0 µs) |
| `x >= 0 AND id = 7` | 2.3 KB | 2.1 µs (2.0 µs to 2.2 µs) | 1.0 µs (1.0 µs to 1.1 µs) | 7.0 µs (6.0 µs to 7.0 µs) | 56 µs (52 µs to 61 µs) | 2.0 µs (2.0 µs to 2.5 µs) | 420 µs (366 µs to 528 µs) | 85 µs (79 µs to 90 µs) | 9.0 µs (9.0 µs to 12 µs) | 5.0 µs (5.0 µs to 6.0 µs) |
| **Ordinary filters: satisfiable ranges and exclusions over four columns, the predicates a planner sees every day.** | | | | | | | | | | |
| `x >= 0 AND y >= 1` | 2.3 KB | 2.1 µs (2.0 µs to 2.2 µs) | 1.0 µs (1.0 µs to 1.1 µs) | 6.0 µs (5.0 µs to 7.0 µs) | 53 µs (52 µs to 59 µs) | 2.0 µs (2.0 µs to 3.0 µs) | 456 µs (377 µs to 574 µs) | 80 µs (70 µs to 124 µs) | 12 µs (11 µs to 13 µs) | 4.0 µs (3.0 µs to 5.0 µs) |
| `x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y ...` | 3.8 KB | 12 µs (11 µs to 12 µs) | 1.4 µs (1.3 µs to 1.4 µs) | 12 µs (10 µs to 13 µs) | 105 µs (100 µs to 111 µs) | 3.0 µs (3.0 µs to 4.0 µs) | 908 µs (824 µs to 2,627 µs) | 121 µs (109 µs to 148 µs) | 17 µs (16 µs to 18 µs) | 5.0 µs (4.0 µs to 6.0 µs) |
| `x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y ...` | 10.1 KB | 27 µs (26 µs to 28 µs) | 2.1 µs (2.1 µs to 2.2 µs) | 31 µs (28 µs to 32 µs) | 209 µs (191 µs to 219 µs) | 13 µs (12 µs to 14 µs) | 1,319 µs (1,255 µs to 1,484 µs) | 236 µs (212 µs to 338 µs) | 36 µs (33 µs to 37 µs) | 10 µs (9.0 µs to 10 µs) |
| `x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y ...` | 35.1 KB | 87 µs (86 µs to 100 µs) | 5.0 µs (4.9 µs to 5.3 µs) | 107 µs (100 µs to 121 µs) | 607 µs (560 µs to 641 µs) | 61 µs (56 µs to 79 µs) | 3,000 µs (2,780 µs to 3,260 µs) | 666 µs (632 µs to 718 µs) | 116 µs (102 µs to 124 µs) | 28 µs (25 µs to 30 µs) |
| **Scale: the same shapes with more atoms.** | | | | | | | | | | |
| `x < 1 AND x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AN...` | 2.9 KB | 0.4 µs (0.4 µs to 0.4 µs) | 0.4 µs (0.4 µs to 0.4 µs) | 10 µs (10 µs to 12 µs) | 62 µs (57 µs to 64 µs) | 3.0 µs (3.0 µs to 3.0 µs) | 375 µs (333 µs to 410 µs) | 78 µs (68 µs to 128 µs) | 16 µs (14 µs to 17 µs) | 5.0 µs (4.0 µs to 6.0 µs) |
| `x < 1 AND x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AN...` | 7.4 KB | 0.9 µs (0.8 µs to 0.9 µs) | 0.9 µs (0.9 µs to 0.9 µs) | 31 µs (30 µs to 37 µs) | 143 µs (140 µs to 161 µs) | 13 µs (12 µs to 16 µs) | 714 µs (629 µs to 922 µs) | 142 µs (118 µs to 294 µs) | 34 µs (30 µs to 37 µs) | 9.0 µs (8.0 µs to 9.5 µs) |
| `x < 1 AND x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AN...` | 25.4 KB | 2.9 µs (2.9 µs to 3.1 µs) | 2.9 µs (2.8 µs to 3.1 µs) | 110 µs (106 µs to 130 µs) | 500 µs (477 µs to 530 µs) | 60 µs (58 µs to 64 µs) | 2,166 µs (1,930 µs to 2,507 µs) | 386 µs (340 µs to 454 µs) | 109 µs (104 µs to 120 µs) | 26 µs (24 µs to 28 µs) |
| `x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 AN...` | 3.8 KB | 2.4 µs (2.3 µs to 2.5 µs) | 1.0 µs (0.9 µs to 1.0 µs) | 10 µs (10 µs to 11 µs) | 72 µs (66 µs to 77 µs) | 3.0 µs (3.0 µs to 4.0 µs) | 396 µs (380 µs to 480 µs) | 124 µs (120 µs to 136 µs) | 17 µs (16 µs to 18 µs) | 5.0 µs (4.0 µs to 5.0 µs) |
| `x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 AN...` | 10.2 KB | 6.5 µs (6.4 µs to 8.3 µs) | 1.8 µs (1.7 µs to 2.3 µs) | 30 µs (30 µs to 38 µs) | 170 µs (162 µs to 182 µs) | 13 µs (12 µs to 14 µs) | 768 µs (701 µs to 834 µs) | 217 µs (196 µs to 226 µs) | 36 µs (33 µs to 39 µs) | 9.0 µs (8.0 µs to 9.0 µs) |
| `x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 AN...` | 35.7 KB | 31 µs (31 µs to 33 µs) | 4.8 µs (4.8 µs to 5.1 µs) | 110 µs (106 µs to 125 µs) | 584 µs (521 µs to 631 µs) | 60 µs (55 µs to 70 µs) | 2,290 µs (2,068 µs to 2,454 µs) | 608 µs (521 µs to 670 µs) | 108 µs (93 µs to 132 µs) | 24 µs (24 µs to 28 µs) |
| `id = 1 OR id = 6 OR id = 11 OR id = 16 OR id = 21 OR id = ...` | 3.5 KB | 9.0 µs (8.8 µs to 12 µs) | 1.0 µs (0.9 µs to 1.2 µs) | 9.0 µs (9.0 µs to 10 µs) | 100 µs (92 µs to 107 µs) | 4.0 µs (4.0 µs to 5.5 µs) | 406 µs (367 µs to 440 µs) | 120 µs (104 µs to 140 µs) | 22 µs (18 µs to 26 µs) | 8.0 µs (7.5 µs to 9.0 µs) |
| `id = 1 OR id = 6 OR id = 11 OR id = 16 OR id = 21 OR id = ...` | 9.0 KB | 70 µs (69 µs to 78 µs) | 1.6 µs (1.5 µs to 1.6 µs) | 20 µs (20 µs to 22 µs) | 262 µs (251 µs to 281 µs) | 14 µs (14 µs to 17 µs) | 758 µs (655 µs to 790 µs) | 256 µs (228 µs to 272 µs) | 48 µs (42 µs to 55 µs) | 21 µs (18 µs to 21 µs) |
| `id = 1 OR id = 6 OR id = 11 OR id = 16 OR id = 21 OR id = ...` | 30.7 KB | 850 µs (843 µs to 970 µs) | 4.0 µs (4.0 µs to 4.1 µs) | 64 µs (63 µs to 72 µs) | 978 µs (956 µs to 1,006 µs) | 228 µs (205 µs to 282 µs) | 2,106 µs (1,940 µs to 2,332 µs) | 818 µs (739 µs to 872 µs) | 158 µs (156 µs to 177 µs) | 74 µs (65 µs to 80 µs) |

What the probe timings show:

- The reference decides a typical probe in about 0.9 µs, the median over
  all 68 for both the whole call and the verdict alone. The verdict alone
  is faster than PostgreSQL, DuckDB, ClickHouse, CockroachDB, and MySQL on
  all 68 probes, and than SQLite and MariaDB on 67. The exception is the
  three-variable `x <> y` probe over `IN (0, 1)`, at 5.6 µs against
  3.0 µs and 5.0 µs. Over all probes, the geometric mean of the verdict's
  time is 0.09 of PostgreSQL's, 0.16 of MariaDB's, and 0.21 of SQLite's.
- With the redundant-leaf pass, the whole call is faster than PostgreSQL
  on 60 probes, MariaDB on 52, and SQLite on 44, and the geometric means
  are 0.17, 0.30, and 0.41. The pass costs most on the 128-atom `or-pk`
  probe (`id = 1 OR id = 6 OR ...`), 850 µs against PostgreSQL's 65 µs,
  because each of 128 leaves takes two theory checks over the other 127
  arms. No engine does that per-leaf work.
- SQLite's `.timer` and MariaDB's profile round to whole microseconds, so
  their cells below about 10 µs are coarse.

### Scale shapes

The reference alone on every scale predicate, timed as for the probes
with 45 calls per predicate in 9 batches. The two sides of each pair
differed by 1% on the median predicate and 9% at the 90th percentile.
Shapes count atoms, and `in-unsat` counts the values in the IN lists.

| Shape | Atoms | Verdict | Theory checks | Arena peak | Whole call | Verdict only |
|---|---|---|---|---|---|---|
| `bounds-implied` | 16 | satisfiable | 5 | 5.9 KB | 6.0 µs (5.1 µs to 8.3 µs) | 2.0 µs (1.8 µs to 2.8 µs) |
| `bounds-implied` | 64 | satisfiable | 5 | 18.7 KB | 19 µs (18 µs to 31 µs) | 4.2 µs (3.8 µs to 6.3 µs) |
| `bounds-implied` | 256 | satisfiable | 5 | 69.7 KB | 123 µs (93 µs to 129 µs) | 12 µs (9.5 µs to 12 µs) |
| `bounds-implied` | 1,024 | satisfiable | 5 | 273.7 KB | 1,020 µs (997 µs to 1,472 µs) | 32 µs (31 µs to 36 µs) |
| `bounds-unsat` | 16 | unsatisfiable | 1 | 4.4 KB | 0.6 µs (0.5 µs to 0.6 µs) | 0.5 µs (0.5 µs to 0.6 µs) |
| `bounds-unsat` | 64 | unsatisfiable | 1 | 13.4 KB | 1.5 µs (1.5 µs to 1.7 µs) | 1.5 µs (1.5 µs to 1.8 µs) |
| `bounds-unsat` | 256 | unsatisfiable | 1 | 49.4 KB | 5.4 µs (5.3 µs to 6.7 µs) | 5.4 µs (5.4 µs to 6.7 µs) |
| `bounds-unsat` | 1,024 | unsatisfiable | 1 | 193.4 KB | 21 µs (20 µs to 26 µs) | 21 µs (20 µs to 26 µs) |
| `dead-arms` | 33 | satisfiable | 644 | 9.4 KB | 264 µs (260 µs to 296 µs) | 11 µs (11 µs to 13 µs) |
| `dead-arms` | 129 | satisfiable, work budget | 7,157 | 28.9 KB | 7,112 µs (7,036 µs to 12,754 µs) | 104 µs (101 µs to 109 µs) |
| `dead-arms` | 513 | satisfiable, work budget | 2,884 | 97.1 KB | 10,650 µs (10,467 µs to 12,291 µs) | 1,281 µs (1,262 µs to 1,357 µs) |
| `dead-arms` | 2,049 | unknown, work budget | 1,991 | 357.6 KB | 18,059 µs (17,440 µs to 19,818 µs) | 17,623 µs (17,126 µs to 20,440 µs) |
| `distribute` | 4 | unsatisfiable | 11 | 2.8 KB | 2.5 µs (2.4 µs to 2.6 µs) | 2.5 µs (2.4 µs to 2.5 µs) |
| `distribute` | 8 | unsatisfiable | 11 | 3.2 KB | 2.5 µs (2.5 µs to 2.6 µs) | 2.6 µs (2.5 µs to 2.6 µs) |
| `distribute` | 16 | unsatisfiable | 11 | 4.0 KB | 2.6 µs (2.6 µs to 2.7 µs) | 2.6 µs (2.6 µs to 2.9 µs) |
| `distribute` | 32 | unsatisfiable | 11 | 5.6 KB | 3.0 µs (2.9 µs to 3.4 µs) | 3.0 µs (2.9 µs to 3.2 µs) |
| `distribute` | 48 | unsatisfiable | 11 | 7.2 KB | 3.2 µs (3.2 µs to 3.3 µs) | 3.2 µs (3.2 µs to 3.3 µs) |
| `in-unsat` | 32 IN values | unsatisfiable | 1 | 2.1 KB | 0.2 µs (0.2 µs to 0.2 µs) | 0.2 µs (0.2 µs to 0.3 µs) |
| `in-unsat` | 128 IN values | unsatisfiable | 1 | 2.9 KB | 0.3 µs (0.3 µs to 0.3 µs) | 0.3 µs (0.3 µs to 0.4 µs) |
| `in-unsat` | 512 IN values | unsatisfiable | 1 | 5.9 KB | 0.5 µs (0.5 µs to 0.5 µs) | 0.5 µs (0.5 µs to 0.5 µs) |
| `in-unsat` | 2,048 IN values | unsatisfiable | 1 | 17.9 KB | 1.1 µs (1.1 µs to 1.2 µs) | 1.1 µs (1.1 µs to 1.1 µs) |
| `late-conflict` | 8 | unsatisfiable | 11 | 4.3 KB | 3.0 µs (3.0 µs to 3.1 µs) | 3.1 µs (3.0 µs to 3.1 µs) |
| `late-conflict` | 12 | unsatisfiable | 15 | 5.8 KB | 6.2 µs (6.1 µs to 6.4 µs) | 6.2 µs (6.1 µs to 6.4 µs) |
| `late-conflict` | 20 | unsatisfiable | 23 | 8.8 KB | 19 µs (19 µs to 19 µs) | 19 µs (19 µs to 19 µs) |
| `late-conflict` | 36 | unsatisfiable | 39 | 15.5 KB | 94 µs (93 µs to 201 µs) | 93 µs (91 µs to 131 µs) |
| `late-conflict` | 52 | unsatisfiable | 55 | 22.1 KB | 295 µs (290 µs to 337 µs) | 293 µs (289 µs to 341 µs) |
| `ne-unsat` | 16 | unsatisfiable | 1 | 4.3 KB | 0.6 µs (0.6 µs to 0.7 µs) | 0.6 µs (0.6 µs to 0.7 µs) |
| `ne-unsat` | 64 | unsatisfiable | 1 | 13.3 KB | 1.8 µs (1.8 µs to 1.8 µs) | 1.8 µs (1.8 µs to 1.8 µs) |
| `ne-unsat` | 256 | unsatisfiable | 1 | 49.3 KB | 6.4 µs (6.3 µs to 6.6 µs) | 6.4 µs (6.3 µs to 6.6 µs) |
| `ne-unsat` | 1,024 | unsatisfiable | 1 | 193.3 KB | 25 µs (25 µs to 32 µs) | 25 µs (24 µs to 59 µs) |
| `or-pk` | 16 | satisfiable | 35 | 5.3 KB | 23 µs (23 µs to 53 µs) | 1.2 µs (1.2 µs to 2.6 µs) |
| `or-pk` | 64 | satisfiable | 131 | 16.2 KB | 229 µs (226 µs to 265 µs) | 2.4 µs (2.3 µs to 2.7 µs) |
| `or-pk` | 256 | satisfiable | 515 | 59.7 KB | 3,112 µs (3,085 µs to 3,577 µs) | 7.0 µs (6.8 µs to 7.7 µs) |
| `or-pk` | 1,024 | satisfiable, work budget | 923 | 233.7 KB | 21,303 µs (21,086 µs to 26,153 µs) | 26 µs (25 µs to 29 µs) |
| `valid` | 32 | valid | 34 | 7.1 KB | 11 µs (11 µs to 13 µs) | 11 µs (11 µs to 13 µs) |
| `valid` | 128 | valid | 130 | 24.2 KB | 108 µs (102 µs to 115 µs) | 107 µs (102 µs to 131 µs) |
| `valid` | 512 | valid | 514 | 92.4 KB | 1,375 µs (1,322 µs to 1,497 µs) | 1,363 µs (1,317 µs to 1,495 µs) |
| `valid` | 2,048 | unknown, work budget | 697 | 297.9 KB | 8,373 µs (8,168 µs to 9,128 µs) | 8,374 µs (8,160 µs to 9,341 µs) |

The engines on the 31 scale predicates the generator builds at size 256 and
below, planned the same way as the probes with 6 plans per run, the first
dropped, and 5 rotated runs (load average 1.7 to 4.4). The median spread
between runs was 5% for DuckDB, 9% for MySQL, 13% for ClickHouse, 16% for
SQLite, 17% for PostgreSQL, 18% for MariaDB, and 25% for CockroachDB.
CockroachDB prints planning time above 1 ms in whole milliseconds, which
shows as the 1,000 µs and 2,000 µs cells.

| Shape | Atoms | Reference, whole call | Reference, verdict only | PostgreSQL 19.0 | DuckDB 2.0.1 | SQLite 3.55.0 | ClickHouse 26.11.16.15 | CockroachDB 26.4.2 | MySQL 26.10.0 | MariaDB 13.1.2 |
|---|---|---|---|---|---|---|---|---|---|---|
| `bounds-implied` | 16 | 6.0 µs (5.1 µs to 8.3 µs) | 2.0 µs (1.8 µs to 2.8 µs) | 26 µs (20 µs to 27 µs) | 99 µs (97 µs to 101 µs) | 8.0 µs (7.0 µs to 9.0 µs) | 522 µs (458 µs to 610 µs) | 169 µs (165 µs to 172 µs) | 22 µs (21 µs to 22 µs) | 8.0 µs (6.0 µs to 9.0 µs) |
| `bounds-implied` | 64 | 19 µs (18 µs to 31 µs) | 4.2 µs (3.8 µs to 6.3 µs) | 57 µs (55 µs to 60 µs) | 284 µs (281 µs to 285 µs) | 29 µs (28 µs to 32 µs) | 1,172 µs (1,138 µs to 1,417 µs) | 326 µs (299 µs to 340 µs) | 57 µs (53 µs to 59 µs) | 15 µs (14 µs to 15 µs) |
| `bounds-implied` | 256 | 123 µs (93 µs to 129 µs) | 12 µs (9.5 µs to 12 µs) | 217 µs (205 µs to 264 µs) | 991 µs (989 µs to 1,020 µs) | 152 µs (147 µs to 176 µs) | 3,805 µs (3,764 µs to 3,902 µs) | 979 µs (910 µs to 1,000 µs) | 193 µs (188 µs to 198 µs) | 48 µs (44 µs to 49 µs) |
| `bounds-unsat` | 16 | 0.6 µs (0.5 µs to 0.6 µs) | 0.5 µs (0.5 µs to 0.6 µs) | 22 µs (20 µs to 22 µs) | 87 µs (85 µs to 89 µs) | 8.0 µs (7.0 µs to 8.0 µs) | 468 µs (453 µs to 583 µs) | 118 µs (105 µs to 349 µs) | 22 µs (22 µs to 25 µs) | 7.0 µs (6.0 µs to 8.0 µs) |
| `bounds-unsat` | 64 | 1.5 µs (1.5 µs to 1.7 µs) | 1.5 µs (1.5 µs to 1.8 µs) | 59 µs (58 µs to 62 µs) | 251 µs (249 µs to 261 µs) | 30 µs (28 µs to 32 µs) | 1,097 µs (1,084 µs to 1,423 µs) | 239 µs (216 µs to 248 µs) | 54 µs (52 µs to 59 µs) | 14 µs (14 µs to 32 µs) |
| `bounds-unsat` | 256 | 5.4 µs (5.3 µs to 6.7 µs) | 5.4 µs (5.4 µs to 6.7 µs) | 216 µs (210 µs to 223 µs) | 886 µs (879 µs to 912 µs) | 140 µs (135 µs to 143 µs) | 3,732 µs (3,634 µs to 5,095 µs) | 642 µs (635 µs to 781 µs) | 192 µs (190 µs to 195 µs) | 50 µs (47 µs to 50 µs) |
| `dead-arms` | 33 | 264 µs (260 µs to 296 µs) | 11 µs (11 µs to 13 µs) | 35 µs (32 µs to 38 µs) | 261 µs (255 µs to 268 µs) | 18 µs (17 µs to 24 µs) | 1,032 µs (1,003 µs to 1,412 µs) | 222 µs (218 µs to 328 µs) | 41 µs (40 µs to 42 µs) | 13 µs (12 µs to 13 µs) |
| `dead-arms` | 129 | 7,112 µs (7,036 µs to 12,754 µs) | 104 µs (101 µs to 109 µs) | 113 µs (104 µs to 117 µs) | 1,005 µs (982 µs to 1,024 µs) | 95 µs (93 µs to 102 µs) | 2,950 µs (2,793 µs to 3,319 µs) | 493 µs (462 µs to 657 µs) | 132 µs (125 µs to 141 µs) | 34 µs (33 µs to 36 µs) |
| `dead-arms` | 513 | 10,650 µs (10,467 µs to 12,291 µs) | 1,281 µs (1,262 µs to 1,357 µs) | 421 µs (410 µs to 433 µs) | 5,860 µs (5,702 µs to 6,034 µs) | 824 µs (815 µs to 877 µs) | 10,218 µs (9,824 µs to 11,136 µs) | 2,000 µs (1,000 µs to 2,000 µs) | 506 µs (499 µs to 513 µs) | 148 µs (147 µs to 165 µs) |
| `distribute` | 4 | 2.5 µs (2.4 µs to 2.6 µs) | 2.5 µs (2.4 µs to 2.5 µs) | 8.0 µs (7.0 µs to 9.0 µs) | 70 µs (66 µs to 73 µs) | 3.0 µs (3.0 µs to 5.0 µs) | 645 µs (625 µs to 709 µs) | 95 µs (87 µs to 125 µs) | 14 µs (13 µs to 14 µs) | 6.0 µs (5.0 µs to 6.0 µs) |
| `distribute` | 8 | 2.5 µs (2.5 µs to 2.6 µs) | 2.6 µs (2.5 µs to 2.6 µs) | 13 µs (12 µs to 13 µs) | 106 µs (104 µs to 119 µs) | 6.0 µs (5.0 µs to 7.0 µs) | 936 µs (842 µs to 1,080 µs) | 98 µs (86 µs to 116 µs) | 18 µs (17 µs to 19 µs) | 7.0 µs (6.0 µs to 8.0 µs) |
| `distribute` | 16 | 2.6 µs (2.6 µs to 2.7 µs) | 2.6 µs (2.6 µs to 2.9 µs) | 16 µs (15 µs to 19 µs) | 194 µs (192 µs to 200 µs) | 10 µs (9.0 µs to 11 µs) | 1,396 µs (1,355 µs to 2,155 µs) | 116 µs (103 µs to 120 µs) | 24 µs (23 µs to 26 µs) | 10 µs (10 µs to 11 µs) |
| `distribute` | 32 | 3.0 µs (2.9 µs to 3.4 µs) | 3.0 µs (2.9 µs to 3.2 µs) | 26 µs (26 µs to 32 µs) | 439 µs (413 µs to 446 µs) | 21 µs (19 µs to 24 µs) | 2,324 µs (2,240 µs to 2,470 µs) | 155 µs (144 µs to 190 µs) | 38 µs (36 µs to 39 µs) | 15 µs (13 µs to 16 µs) |
| `distribute` | 48 | 3.2 µs (3.2 µs to 3.3 µs) | 3.2 µs (3.2 µs to 3.3 µs) | 34 µs (33 µs to 34 µs) | 742 µs (735 µs to 751 µs) | 30 µs (29 µs to 33 µs) | 3,285 µs (3,166 µs to 3,349 µs) | 196 µs (175 µs to 203 µs) | 52 µs (50 µs to 54 µs) | 20 µs (18 µs to 21 µs) |
| `in-unsat` | 32 IN values | 0.2 µs (0.2 µs to 0.2 µs) | 0.2 µs (0.2 µs to 0.3 µs) | 18 µs (16 µs to 21 µs) | 82 µs (79 µs to 82 µs) | 6.0 µs (6.0 µs to 7.0 µs) | 387 µs (375 µs to 399 µs) | 92 µs (89 µs to 102 µs) | 15 µs (14 µs to 51 µs) | 5.0 µs (5.0 µs to 6.0 µs) |
| `in-unsat` | 128 IN values | 0.3 µs (0.3 µs to 0.3 µs) | 0.3 µs (0.3 µs to 0.4 µs) | 59 µs (55 µs to 83 µs) | 188 µs (180 µs to 199 µs) | 23 µs (19 µs to 24 µs) | 435 µs (415 µs to 519 µs) | 114 µs (99 µs to 121 µs) | 25 µs (23 µs to 30 µs) | 9.0 µs (7.0 µs to 9.0 µs) |
| `in-unsat` | 512 IN values | 0.5 µs (0.5 µs to 0.5 µs) | 0.5 µs (0.5 µs to 0.5 µs) | 236 µs (215 µs to 376 µs) | 594 µs (577 µs to 596 µs) | 64 µs (62 µs to 71 µs) | 673 µs (628 µs to 749 µs) | 219 µs (197 µs to 228 µs) | 62 µs (60 µs to 68 µs) | 22 µs (19 µs to 23 µs) |
| `late-conflict` | 8 | 3.0 µs (3.0 µs to 3.1 µs) | 3.1 µs (3.0 µs to 3.1 µs) | 11 µs (9.0 µs to 18 µs) | 104 µs (99 µs to 105 µs) | 6.0 µs (5.0 µs to 7.0 µs) | 886 µs (826 µs to 926 µs) | 112 µs (84 µs to 130 µs) | 19 µs (19 µs to 25 µs) | 8.0 µs (7.0 µs to 9.0 µs) |
| `late-conflict` | 12 | 6.2 µs (6.1 µs to 6.4 µs) | 6.2 µs (6.1 µs to 6.4 µs) | 14 µs (12 µs to 15 µs) | 139 µs (135 µs to 142 µs) | 9.0 µs (8.0 µs to 10 µs) | 1,208 µs (1,141 µs to 1,279 µs) | 131 µs (124 µs to 332 µs) | 24 µs (23 µs to 27 µs) | 8.0 µs (8.0 µs to 10 µs) |
| `late-conflict` | 20 | 19 µs (19 µs to 19 µs) | 19 µs (19 µs to 19 µs) | 19 µs (16 µs to 22 µs) | 205 µs (198 µs to 209 µs) | 13 µs (13 µs to 14 µs) | 1,852 µs (1,733 µs to 1,990 µs) | 180 µs (137 µs to 305 µs) | 32 µs (32 µs to 35 µs) | 11 µs (10 µs to 12 µs) |
| `late-conflict` | 36 | 94 µs (93 µs to 201 µs) | 93 µs (91 µs to 131 µs) | 26 µs (24 µs to 28 µs) | 341 µs (334 µs to 349 µs) | 25 µs (22 µs to 26 µs) | 3,073 µs (2,990 µs to 3,153 µs) | 200 µs (172 µs to 222 µs) | 52 µs (51 µs to 55 µs) | 16 µs (13 µs to 16 µs) |
| `late-conflict` | 52 | 295 µs (290 µs to 337 µs) | 293 µs (289 µs to 341 µs) | 32 µs (32 µs to 34 µs) | 474 µs (471 µs to 503 µs) | 35 µs (32 µs to 37 µs) | 4,343 µs (4,229 µs to 4,598 µs) | 246 µs (238 µs to 265 µs) | 69 µs (69 µs to 70 µs) | 20 µs (18 µs to 22 µs) |
| `ne-unsat` | 16 | 0.6 µs (0.6 µs to 0.7 µs) | 0.6 µs (0.6 µs to 0.7 µs) | 17 µs (15 µs to 18 µs) | 180 µs (176 µs to 187 µs) | 7.0 µs (6.0 µs to 8.0 µs) | 732 µs (708 µs to 847 µs) | 124 µs (113 µs to 264 µs) | 21 µs (21 µs to 22 µs) | 7.0 µs (6.0 µs to 8.0 µs) |
| `ne-unsat` | 64 | 1.8 µs (1.8 µs to 1.8 µs) | 1.8 µs (1.8 µs to 1.8 µs) | 43 µs (41 µs to 45 µs) | 1,075 µs (1,053 µs to 1,093 µs) | 31 µs (29 µs to 35 µs) | 1,420 µs (1,390 µs to 1,480 µs) | 241 µs (230 µs to 301 µs) | 53 µs (53 µs to 55 µs) | 14 µs (12 µs to 17 µs) |
| `ne-unsat` | 256 | 6.4 µs (6.3 µs to 6.6 µs) | 6.4 µs (6.3 µs to 6.6 µs) | 169 µs (159 µs to 170 µs) | 11,845 µs (11,641 µs to 12,376 µs) | 138 µs (134 µs to 139 µs) | 4,213 µs (4,096 µs to 4,485 µs) | 718 µs (703 µs to 788 µs) | 196 µs (191 µs to 200 µs) | 48 µs (43 µs to 50 µs) |
| `or-pk` | 16 | 23 µs (23 µs to 53 µs) | 1.2 µs (1.2 µs to 2.6 µs) | 17 µs (13 µs to 18 µs) | 144 µs (139 µs to 149 µs) | 24 µs (23 µs to 28 µs) | 498 µs (477 µs to 536 µs) | 169 µs (155 µs to 214 µs) | 28 µs (28 µs to 32 µs) | 13 µs (11 µs to 16 µs) |
| `or-pk` | 64 | 229 µs (226 µs to 265 µs) | 2.4 µs (2.3 µs to 2.7 µs) | 36 µs (34 µs to 41 µs) | 450 µs (440 µs to 479 µs) | 95 µs (94 µs to 98 µs) | 1,106 µs (1,078 µs to 1,812 µs) | 415 µs (353 µs to 536 µs) | 80 µs (77 µs to 81 µs) | 36 µs (35 µs to 36 µs) |
| `or-pk` | 256 | 3,112 µs (3,085 µs to 3,577 µs) | 7.0 µs (6.8 µs to 7.7 µs) | 123 µs (119 µs to 127 µs) | 1,822 µs (1,805 µs to 1,973 µs) | 518 µs (501 µs to 568 µs) | 3,511 µs (3,318 µs to 3,787 µs) | 1,000 µs (1,000 µs to 1,000 µs) | 292 µs (280 µs to 315 µs) | 135 µs (120 µs to 135 µs) |
| `valid` | 32 | 11 µs (11 µs to 13 µs) | 11 µs (11 µs to 13 µs) | 36 µs (34 µs to 40 µs) | 380 µs (375 µs to 457 µs) | 16 µs (14 µs to 18 µs) | 1,952 µs (1,884 µs to 2,034 µs) | 261 µs (242 µs to 380 µs) | 38 µs (37 µs to 41 µs) | 11 µs (10 µs to 13 µs) |
| `valid` | 128 | 108 µs (102 µs to 115 µs) | 107 µs (102 µs to 131 µs) | 114 µs (111 µs to 123 µs) | 2,520 µs (2,483 µs to 3,119 µs) | 60 µs (58 µs to 63 µs) | 6,585 µs (6,514 µs to 6,853 µs) | 1,000 µs (963 µs to 1,000 µs) | 118 µs (115 µs to 128 µs) | 32 µs (31 µs to 32 µs) |
| `valid` | 512 | 1,375 µs (1,322 µs to 1,497 µs) | 1,363 µs (1,317 µs to 1,495 µs) | 455 µs (446 µs to 516 µs) | 29,585 µs (28,836 µs to 35,389 µs) | 309 µs (300 µs to 313 µs) | 26,969 µs (26,772 µs to 27,776 µs) | 9,000 µs (8,000 µs to 10,000 µs) | 469 µs (453 µs to 493 µs) | 148 µs (137 µs to 153 µs) |

What the scale timings show:

- Every scale predicate gets a verdict except `valid` at 2,048 atoms and
  `dead-arms` at 2,049, which run out of work budget. `late-conflict`
  takes 3 more theory checks than it has atoms, and `ne-unsat` and
  `bounds-implied` take 1 and 5 at every size.
- The verdict alone is faster than PostgreSQL on 26 of the 31 predicates
  the engines ran, ties with it on `late-conflict` at 20 atoms (19 µs),
  and is faster than MariaDB, the fastest engine, on 23. The four where
  it is slower than PostgreSQL are `late-conflict` at 36 and 52
  atoms (3.6 and 9.2 times), `valid` at 512 (3.0 times), and `dead-arms`
  at 513 (3.0 times). Each decision there rechecks every literal on the
  trail, so the time grows with the square of the atoms while the checks
  grow linearly.
- The whole call adds the redundant-leaf pass, which dominates where many
  leaves need theory checks: `or-pk` at 256 atoms takes 3.1 ms against
  7 µs for the verdict, and `dead-arms` at 513 takes 10.7 ms against
  1.3 ms. `bounds-implied` costs 5 theory checks at every size, since
  each leaf's tightest sibling settles it, and at 256 atoms the whole
  call takes 123 µs against PostgreSQL's 217 µs.
- MariaDB is the fastest engine on 27 of the 31 scale predicates, from
  5 µs to 148 µs. SQLite beats it by 1 µs to 3 µs on three small
  `distribute` and `late-conflict` predicates, and PostgreSQL by 12 µs on
  `or-pk` at 256 atoms. DuckDB's planning time grows fastest: `valid` goes
  from 380 µs at 32 atoms to 30 ms at 512, and `ne-unsat` from 180 µs to
  12 ms.

Not measured: DataFusion, Calcite, Hyper, MongoDB, and Elasticsearch.
DataFusion's client prints elapsed time to the millisecond, coarser than
most probes take to plan. Calcite runs through a Java driver, and Hyper,
MongoDB, and Elasticsearch run through `python/driver.py`, whose plan call
also executes the query. Timing planning alone needs a change to each
driver.
