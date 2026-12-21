# Delphi

*Disclaimer: This repo is entirely written by AI. The README is
largely written by AI. It is guided by a human. It is experimental and
may change vastly.*

Delphi is a tool for asserting against query plans (and execution) in
databases. This helps us, for example, see how queries are optimized
(or not) across databases.

```
go build ./cmd/delphi
./delphi duckdb probes/boolean-minimization/probes.sql
./delphi -run -variant plain -variant indexed:setup=probes/boolean-minimization/indexes.sql \
  postgres probes/boolean-minimization/probes.sql
```

## Results overview

Twelve database engines ran three boolean-minimization probe sets on plain tables and with secondary indexes on `x` and `p`. Each cell shows how many judged probes the engine planned **optimally** (with or without an index), ranked by the single-axis set.

| Engine | Single-axis | Composed | Case-split |
|---|---:|---:|---:|
| Calcite 1.42.0 | 30/52 (58%) | 11/44 (25%) | 4/12 (33%) |
| CockroachDB 26.4.2 | 31/57 (54%) | 21/53 (40%) | 2/12 (17%) |
| DuckDB 2.0.1 | 29/57 (51%) | 10/53 (19%) | 0/12 (0%) |
| Elasticsearch 9.6.0 | 25/51 (49%) | 14/45 (31%) | 2/12 (17%) |
| DataFusion 56.0.0 | 25/52 (48%) | 10/44 (23%) | 3/12 (25%) |
| Hyper 0.0.27579 | 23/52 (44%) | 6/44 (14%) | 1/12 (8%) |
| PostgreSQL 19.0 (`constraint_exclusion = on`) | 25/57 (44%) | 15/53 (28%) | 3/12 (25%) |
| ClickHouse 26.11.16.15 | 23/57 (40%) | 4/53 (8%) | 0/12 (0%) |
| MongoDB 9.0.9 | 19/50 (38%) | 13/44 (30%) | 3/12 (25%) |
| MySQL 26.10.0 | 21/56 (38%) | 15/53 (28%) | 1/12 (8%) |
| MariaDB 13.1.2 | 20/56 (36%) | 15/53 (28%) | 1/12 (8%) |
| PostgreSQL 19.0 (default) | 14/57 (25%) | 8/53 (15%) | 2/12 (17%) |
| SQLite 3.55.0 | 7/57 (12%) | 4/53 (8%) | 0/12 (0%) |
| Reference (`online` vs Z3) | 57/57 (100%) | 54/54 (100%) | 12/12 (100%) |

Full per-probe tables (transposed with probes as rows and no truncated SQL), legend, versions, and axis breakdowns are in **[docs/results.md](docs/results.md)**.

### Key findings

- **Every engine leaves easy wins on the table.** Even on single-axis probes, the best engine reaches 58%. Most engines miss contradictions inside `OR id = 7`, drop few redundant leaves, and ignore valid (always-true) predicates (only Calcite and Hyper drop `x > 5 OR x <= 5`).
- **PostgreSQL's contradiction check is off by default** for ordinary tables. With `constraint_exclusion = on`, optimal single-axis results jump from 14/57 (25%) to 25/57 (44%)—including `x < y AND y < x` and CHECK premises—at quadratic planning cost in atom count.
- **Rules don't compose well.** On `composed.sql`, every engine drops sharply (e.g., Calcite 58% → 25%, DuckDB 51% → 19%, ClickHouse 40% → 8%); CockroachDB holds up best (54% → 40%). With two rewrites stacked in front of a seed, no engine plans more than 2/9 optimally.
- **No engine does multi-column case splits.** On `case-split.sql`, Calcite solves all 4 single-column probes via range sets (`Sarg`), while across multiple columns only MongoDB gets the propositional contradiction (`$alwaysFalse`).
- **Gaps across theories:** CockroachDB alone tightens integer bounds (`x > 1 AND x < 2`) and clashes LIKE prefixes. DuckDB 2.0.1 alone catches `x = y AND x % 2 = 0 AND y % 2 = 1`. No engine catches difference cycles of length 3 (`x < y AND y < z AND z < x`), linear systems (`x + y = 1 AND x - y = 0`), LIKE containment, or `lower(s) = 'ABC'`.
- **Some empty plans come from stats, not logic:** DuckDB and ClickHouse prove `x < 0` empty using column statistics even without a CHECK constraint.
- **Wrong counts under NULL:** Three ⛔ cells occur on documented non-SQL NULL semantics (`x NOT IN (1, NULL)` in ClickHouse and Elasticsearch; `NOT (n = 1) OR n = 1` in Elasticsearch). No wrong counts occurred on `composed.sql` or `case-split.sql`.
- **Scale limits vary sharply:** Balanced and left-deep chain benchmarks (1,024–65,536 terms) hit OOM in DuckDB (`ne-chain`), stack overflows in DataFusion, AST/size limits in ClickHouse and Elasticsearch, generated-code failures in Calcite, and expression-depth limits on left-deep queries in SQLite, Calcite, Elasticsearch, and Hyper. See **[docs/scale.md](docs/scale.md)**.

## Probe sets

Each probe is `SELECT count(*) FROM t WHERE <predicate>` over 10,000 rows, asserting both plan shape and the exact row count (computed from the data definition, not by any engine).

| File | What it tests |
|---|---|
| `probes/boolean-minimization/probes.sql` | Single-axis probes starting from `x > 5 AND x < 3`, varying one axis at a time (theory, width, form, nulls, premise, verdict, atoms) |
| `probes/boolean-minimization/composed.sql` | 54 pairwise-covering probes combining 11 seeds with form, nulls, CHECK premise, and 0–3 wrapper rewrites |
| `probes/boolean-minimization/case-split.sql` | 12 probes requiring case splits (4 single-column, 8 multi-column) |
| `probes/boolean-minimization/harvested.sql` | 751 predicates harvested from Calcite, CockroachDB, DataFusion, DuckDB, and PostgreSQL simplifier tests |

`probes/boolean-minimization/generate.py` generates `probes.sql`, `composed.sql`, `case-split.sql`, and the scale shapes.

For the full seven-axis taxonomy, uncovered dimensions, and academic references, see **[docs/probes.md](docs/probes.md)**. For how the `online` and `z3` reference solvers work, see **[docs/reference.md](docs/reference.md)**.

## Documentation

| Doc | Contents |
|---|---|
| [docs/results.md](docs/results.md) | Full per-probe results tables, cell legend, versions, and axis breakdowns |
| [docs/probes.md](docs/probes.md) | Probe taxonomy (seven axes), gaps, and references |
| [docs/scale.md](docs/scale.md) | Balanced and left-deep scale benchmarks (1,024–65,536 terms) |
| [docs/reference.md](docs/reference.md) | How the `online` (DPLL(T)) and `z3` reference solvers work |

## Using Delphi

### Scripts and assertions

A script has setup SQL, a `---` separator line, and queries ending with `;`. Assertions follow the `;`, joined by ` and ` (`#` starts a note):

| Assertion | Passes when |
|---|---|
| `-- assert result TEXT` | Returned TEXT, rows joined by `; ` (needs `-run`) |
| `-- assert empty` | Plan reads no rows (scan reading 0 rows reports `RUNTIME empty`) |
| `-- assert reads <= N` | Execution did at most N units of work (needs `-run`) |
| `-- assert has TEXT` | Printed plan contains TEXT |
| `-- assert lacks TEXT` | Printed plan does not contain TEXT |

Engine-specific setup lives in `<script>.sql.<engine>`. Delphi exits with 1 on failed assertions or variant result mismatches, and 2 on usage, script, or engine startup errors.

### Variants

`-variant SPEC` reruns all queries on a fresh database. `SPEC` is a name with optional colon-separated flags:

- `setup=FILE` — append `FILE` (or `FILE.<engine>`) to setup
- `bin=PATH` — use an alternate engine build (binary or bin directory; ignored by Hyper)

```sh
./delphi -run -variant 1.5.2 -variant 2.0.1:bin=$HOME/.cache/delphi/duckdb-2.0.1/duckdb duckdb probes/boolean-minimization/probes.sql
./delphi -run -variant plain -variant indexed:setup=probes/boolean-minimization/indexes.sql mysql probes/boolean-minimization/probes.sql
```

### Engines

Delphi checks `~/.cache/delphi` before `PATH`.

| Engine | Runs as | Plan source | Work (`READ`) |
|---|---|---|---|
| DuckDB | `duckdb` on a file | `EXPLAIN (FORMAT json)` | rows scanned |
| SQLite | `sqlite3` on a file | `EXPLAIN QUERY PLAN` | vmsteps (`.stats vmstep`) |
| DataFusion | `datafusion-cli` | `EXPLAIN VERBOSE` | rows entering filters |
| ClickHouse | `clickhouse local` | analyzer passes + `EXPLAIN indexes = 1` | `SelectedRows` |
| PostgreSQL | throwaway cluster | `EXPLAIN (COSTS OFF)` | rows returned + filtered |
| MySQL | throwaway `mysqld` | `EXPLAIN FORMAT=TREE` | rows × loops (`EXPLAIN ANALYZE`) |
| MariaDB | throwaway `mariadbd` | `EXPLAIN EXTENDED` | `r_rows` × `r_loops` |
| CockroachDB | in-memory node | `EXPLAIN (OPT)` | KV rows decoded |
| Calcite | Java driver (`calcite/`) | chosen plan | not counted |
| Hyper | `tableauhyperapi` | `EXPLAIN (FORMAT JSON)` | `processed-rows` |
| MongoDB | throwaway `mongod` | find filter, `parsedQuery`, winning plan | documents examined |
| Elasticsearch | single-node cluster | `_sql/translate` DSL + Lucene query | Lucene advances |
| `online` | Go (`reference/`) | verdict + redundant leaves | theory checks |
| `z3` | `python/oracle.py` | same questions via Z3 | not counted |

`results/run.sh` also runs `online-nocheck` (`online` with CHECK constraints stripped from setup).

Hyper, MongoDB, and Elasticsearch accept the same SQL probes via `python/driver.py` (MongoDB translates operators verbatim without simplifying; Elasticsearch SQL rejects bare booleans, column comparisons, and `lower()`).

<details>
<summary>Where to get the engines (<code>~/.cache/delphi</code>)</summary>

| Engine | Cache path | Source |
|---|---|---|
| DuckDB | `duckdb/duckdb` | release zip from `github.com/duckdb/duckdb` |
| SQLite | `sqlite/sqlite3` | amalgamation built with `cc -O2 -DSQLITE_ENABLE_STAT4 shell.c sqlite3.c` |
| DataFusion | `datafusion-cli` (or on `PATH`) | release binary from `github.com/apache/datafusion` |
| PostgreSQL | `postgresql/bin` | symlink to Homebrew's `postgresql@19` bin directory |
| MySQL | `mysql/` | release tarball from `cdn.mysql.com` |
| MariaDB | `mariadb/` | unpacked Homebrew bottle (conflicts with Homebrew mysql) |
| CockroachDB | `cockroach/cockroach` | release tarball from `binaries.cockroachdb.com` |
| Calcite | `calcite-lib/`, `calcite-classes/` | `calcite/build.sh` (Maven + JDK) |
| Hyper | `venv/` | `uv venv ~/.cache/delphi/venv && uv pip install -r python/pyproject.toml` |
| MongoDB | `mongodb/bin/mongod` | release tarball from `fastdl.mongodb.org` (uses `venv/`) |
| Elasticsearch | `elasticsearch/` | release tarball from `artifacts.elastic.co` (uses `venv/`) |

A SQLite build with `-DSQLITE_DEBUG -DSQLITE_ENABLE_TREETRACE` also populates `CHANGED BY` with parse-tree rewrites.
</details>

## License

MIT. See [LICENSE](LICENSE). The predicates in [probes/boolean-minimization/harvested.sql](probes/boolean-minimization/harvested.sql) come from the simplifier tests of Calcite, CockroachDB, DataFusion, DuckDB, and PostgreSQL and keep each engine's license.
