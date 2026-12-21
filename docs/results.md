# Detailed Benchmark Results

Back to [README](../README.md). Each probe set below shows per-probe tables with **probes as rows** (no truncated SQL) and **engines as columns**.

## Legend

**Engine abbreviations** (each probe set orders columns by its own score):

| Abbr | Engine | Version | Abbr | Engine | Version |
|---|---|---|---|---|---|
| `Cal` | Calcite | 1.42.0 | `CH` | ClickHouse | 26.11.16.15 |
| `CRDB` | CockroachDB | v26.4.2 | `Mongo` | MongoDB | 9.0.9 |
| `Duck` | DuckDB | v2.0.1 | `My` | MySQL | 26.10.0 |
| `ES` | Elasticsearch | 9.6.0 | `Ma` | MariaDB | 13.1.2 |
| `DF` | DataFusion | 56.0.0 | `PG` | PostgreSQL | 19.0 |
| `Hyp` | Hyper | 0.0.27579 | `SQLi` | SQLite | 3.55.0 |
| `PG+` | PostgreSQL (`constraint_exclusion = on`) | 19.0 | `Ref` | Reference (`online` vs `z3`) | sqlglot 30.40.0 / z3 5.5.0.0 |

**Cell grades** (when plain and indexed tables differ, shown as `plain/indexed`):

| Cell | Meaning |
|---|---|
| ✅ | Optimal: contradiction planned empty, `OR id = 7` at single-row lookup cost, valid predicate dropped, redundant leaves removed, or control returned right count |
| ✅ stats | Optimal, but from column statistics rather than logic (same plan without CHECK constraint) |
| 🟡 | Run time: plan shows a scan, but execution read 0 rows (or ≤ 50 vmsteps in SQLite) |
| ❌ | Missed: read unnecessary rows or kept redundant leaves |
| ➖ | Baseline (`id = 7`), or no filter printed because engine fetched row during planning (MySQL const / MariaDB const) |
| ⛔ | Wrong count |
| 🚫 | Rejected by the engine |
| n/a | Premise unsupported by engine setup (no CHECK / NOT NULL) or untranslatable to query language |

In the `Ref` column, `online` is graded against Z3 (5-second timeout per check): ✅ matches Z3, ❌ Z3 proved more, 🛑 budget/cap stopped `online`. `online` is optimal on every judged probe in all sets.

## Single-axis results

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

### Calibration: one row by primary key, the work a folded contradiction should cost.

| Probe    | Verdict     | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|----------|-------------|---------|-----|------|------|----|----|-----|-----|----|-------|----|----|----|------|-----|
| `id = 7` | satisfiable | none    | ➖  | ➖   | ➖   | ➖ | ➖ | ➖  | ➖  | ➖ | ➖    | ➖ | ➖ | ➖ | ➖   | ➖  |

### Base: an unsatisfiable pair of bounds on one column.

| Probe             | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My    | Ma    | PG    | SQLi | Ref |
|-------------------|---------------|---------|-----|------|------|----|----|-----|-----|----|-------|-------|-------|-------|------|-----|
| `x > 5 AND x < 3` | unsatisfiable | none    | ✅  | ✅   | ✅   | ✅ | ✅ | ✅  | ✅  | ✅ | ❌/✅ | ❌/✅ | ❌/✅ | ❌/🟡 | ❌   | ✅  |

### Theory, syntax: decided without knowing what the columns hold.

| Probe         | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG    | SQLi | Ref |
|---------------|---------------|---------|-----|------|------|----|----|-----|-----|----|-------|----|----|-------|------|-----|
| `p AND NOT p` | unsatisfiable | none    | ✅  | ✅   | ❌   | ✅ | ✅ | ❌  | ✅  | ❌ | ✅    | ✅ | ✅ | ❌/🟡 | ❌   | ✅  |

### Theory, substitution: t = c put in place of t in the other atoms, then folded.

| Probe                          | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|--------------------------------|---------------|---------|-----|------|------|----|----|-----|-----|----|-------|----|----|----|------|-----|
| `x = 1 AND x <> 1`             | unsatisfiable | none    | ✅  | ✅   | ✅   | ✅ | ✅ | ✅  | ✅  | ✅ | ✅    | ✅ | ✅ | ❌ | 🟡   | ✅  |
| `x % 2 = 0 AND x % 2 = 1`      | unsatisfiable | none    | ✅  | ❌   | ✅   | ✅ | ✅ | ✅  | ✅  | ✅ | ❌    | ✅ | ✅ | ✅ | ❌   | ✅  |
| `s = '12' AND s = '13'`        | unsatisfiable | none    | ✅  | ✅   | ✅   | ✅ | ✅ | ✅  | ✅  | ✅ | ❌    | ✅ | ✅ | ✅ | 🟡   | ✅  |
| `s = '12' AND s LIKE '%3%'`    | unsatisfiable | none    | ❌  | ✅   | ❌   | ❌ | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | 🟡   | ✅  |
| `x = 3 AND x % 2 = 0`          | unsatisfiable | none    | ❌  | ✅   | ❌   | ❌ | ❌ | ❌  | ❌  | ❌ | ❌    | ✅ | ✅ | ❌ | 🟡   | ✅  |
| `s = '12' AND lower(s) = 'ab'` | unsatisfiable | none    | ❌  | ✅   | ❌   | 🚫 | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | 🟡   | ✅  |

### Theory, column equality: x = y lets facts about one column apply to the other.

| Probe                               | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|-------------------------------------|---------------|---------|-----|------|------|----|----|-----|-----|----|-------|----|----|----|------|-----|
| `x = y AND x % 2 = 0 AND y % 2 = 1` | unsatisfiable | none    | ❌  | ❌   | ✅   | 🚫 | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |

### Theory, one column against constants: IN lists and integers, beside the base probe's interval.

| Probe                                                                          | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+   | CH | Mongo | My    | Ma    | PG    | SQLi | Ref |
|--------------------------------------------------------------------------------|---------------|---------|-----|------|------|----|----|-----|-------|----|-------|-------|-------|-------|------|-----|
| `x IN (1, 2) AND x IN (3, 4)`                                                  | unsatisfiable | none    | ✅  | ✅   | ❌   | ❌ | ✅ | ❌  | ✅    | ❌ | ❌/✅ | ❌/✅ | ❌/✅ | ❌/🟡 | ❌   | ✅  |
| `x > 1 AND x < 2`                                                              | unsatisfiable | none    | ❌  | ✅   | ❌   | 🟡 | ❌ | ❌  | ❌/🟡 | ❌ | ❌/🟡 | ❌/🟡 | ❌/🟡 | ❌/🟡 | ❌   | ✅  |
| `x IN (0, 1) AND y IN (0, 1) AND z IN (0, 1) AND x <> y AND y <> z AND x <> z` | unsatisfiable | none    | ❌  | ❌   | ❌   | 🚫 | ❌ | ❌  | ❌    | ❌ | ❌    | ❌    | ❌    | ❌    | ❌   | ✅  |

### Theory, differences between columns, with no constant to anchor them.

| Probe                   | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|-------------------------|---------------|---------|-----|------|------|----|----|-----|-----|----|-------|----|----|----|------|-----|
| `x < y AND y < x`       | unsatisfiable | none    | ❌  | ❌   | ❌   | 🚫 | ❌ | ❌  | ✅  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `x <= y - 3 AND y <= x` | unsatisfiable | none    | ❌  | ❌   | ❌   | 🚫 | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |

### Theory, linear arithmetic: sums over several columns.

| Probe                            | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|----------------------------------|---------------|---------|-----|------|------|----|----|-----|-----|----|-------|----|----|----|------|-----|
| `x + y > 10 AND x < 2 AND y < 2` | unsatisfiable | none    | ❌  | ❌   | ✅   | ❌ | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `2 * x = 3`                      | unsatisfiable | none    | ❌  | ❌   | ✅   | ❌ | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `x + y = 1 AND x - y = 0`        | unsatisfiable | none    | ❌  | ❌   | ❌   | ❌ | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |

### Theory, strings: LIKE prefixes and substrings.

| Probe                                  | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|----------------------------------------|---------------|---------|-----|------|------|----|----|-----|-----|----|-------|----|----|----|------|-----|
| `s LIKE '1%' AND s LIKE '2%'`          | unsatisfiable | none    | ❌  | ✅   | ❌   | ❌ | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `s LIKE '%123%' AND NOT s LIKE '%12%'` | unsatisfiable | none    | ❌  | ❌   | ❌   | ❌ | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |

### Theory, functions: what a function can return.

| Probe              | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|--------------------|---------------|---------|-----|------|------|----|----|-----|-----|----|-------|----|----|----|------|-----|
| `lower(s) = 'ABC'` | unsatisfiable | none    | ❌  | ❌   | ❌   | 🚫 | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |

### Width: how many atoms the contradiction needs together.

| Probe                                 | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|---------------------------------------|---------------|---------|-----|------|------|----|----|-----|-----|----|-------|----|----|----|------|-----|
| `x > y AND y > 5 AND x < 3`           | unsatisfiable | none    | ❌  | ❌   | ✅   | ❌ | ❌ | ❌  | ❌  | ✅ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `x > y AND y > z AND z > 5 AND x < 3` | unsatisfiable | none    | ❌  | ❌   | ✅   | 🚫 | ❌ | ❌  | ❌  | ✅ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `x < y AND y < z AND z < x`           | unsatisfiable | none    | ❌  | ❌   | ❌   | 🚫 | ❌ | ❌  | ❌  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |

### Form: where the contradiction sits in the boolean structure.

| Probe                                               | Verdict       | Redund. | Cal | CRDB  | Duck | ES | DF | Hyp | PG+   | CH | Mongo | My    | Ma    | PG    | SQLi  | Ref |
|-----------------------------------------------------|---------------|---------|-----|-------|------|----|----|-----|-------|----|-------|-------|-------|-------|-------|-----|
| `(x > 5 AND x < 3) OR id = 7`                       | satisfiable   | 2       | ❌  | ❌/✅ | ❌   | ✅ | ❌ | ❌  | ❌/✅ | ✅ | ❌/✅ | ❌/✅ | ❌/✅ | ❌/✅ | ❌/✅ | ✅  |
| `(x = 1 AND x = 2) OR id = 7`                       | satisfiable   | 2       | ❌  | ❌/✅ | ❌   | ✅ | ❌ | ❌  | ❌/✅ | ✅ | ❌/✅ | ✅    | ✅    | ❌/✅ | ❌    | ✅  |
| `(p AND NOT p) OR id = 7`                           | satisfiable   | 2       | ❌  | ❌/✅ | ❌   | ✅ | ❌ | ❌  | ❌/✅ | ❌ | ✅    | ✅    | ✅    | ❌/✅ | ❌    | ✅  |
| `x >= 10 AND (x < 3 OR x < 7)`                      | unsatisfiable | none    | ✅  | ✅    | ✅   | ✅ | ✅ | ✅  | ✅    | ❌ | ❌/✅ | ❌/✅ | ❌/✅ | ❌/🟡 | ❌    | ✅  |
| `(x = 1 OR y = 1) AND (x = 1 OR y <> 1) AND x <> 1` | unsatisfiable | none    | ✅  | ❌    | ❌   | ✅ | ✅ | ❌  | ❌    | ❌ | ✅    | ❌    | ❌    | ❌    | ❌    | ✅  |

### Nulls: n is NULL on every tenth row, and the other columns are NOT NULL.

| Probe                        | Verdict       | Redund. | Cal | CRDB | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|------------------------------|---------------|---------|-----|------|------|----|----|-----|-----|----|-------|----|----|----|------|-----|
| `n > 5 AND n < 3`            | unsatisfiable | none    | ✅  | ✅   | ✅   | ✅ | ✅ | ❌  | ✅  | ❌ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `n > 5 OR n <= 5`            | satisfiable   | none    | ✅  | ✅   | ✅   | ✅ | ✅ | ✅  | ✅  | ✅ | ✅    | ✅ | ✅ | ✅ | ✅   | ✅  |
| `NOT (n = 1) OR n = 1`       | satisfiable   | none    | ✅  | ✅   | ✅   | ⛔ | ✅ | ✅  | ✅  | ✅ | ✅    | ✅ | ✅ | ✅ | ✅   | ✅  |
| `n IS NULL OR n IS NOT NULL` | valid         | none    | ✅  | ❌   | ❌   | ❌ | ❌ | ❌  | ❌  | ❌ | ✅    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `n <> n`                     | unsatisfiable | none    | ✅  | ✅   | ❌   | 🚫 | ❌ | ✅  | ❌  | ❌ | ❌    | ✅ | ✅ | ❌ | ❌   | ✅  |
| `n = 1 AND n IS NULL`        | unsatisfiable | none    | ✅  | ✅   | ❌   | ✅ | ❌ | ❌  | ✅  | ❌ | ❌    | ✅ | ✅ | ❌ | 🟡   | ✅  |
| `x NOT IN (1, NULL)`         | unsatisfiable | none    | ✅  | ❌   | ❌   | ⛔ | ✅ | ✅  | ✅  | ⛔ | n/a   | ❌ | ❌ | ❌ | ❌   | ✅  |

### Premise: x is NOT NULL with CHECK (x >= 0), and s has CHECK (length(s) <= 5), where the engine accepts one.

| Probe               | Verdict       | Redund. | Cal | CRDB  | Duck     | ES  | DF  | Hyp | PG+   | CH       | Mongo | My    | Ma    | PG    | SQLi  | Ref |
|---------------------|---------------|---------|-----|-------|----------|-----|-----|-----|-------|----------|-------|-------|-------|-------|-------|-----|
| `x IS NULL`         | unsatisfiable | none    | ✅  | ✅    | ✅       | n/a | ✅  | ✅  | ✅    | 🟡       | n/a   | ✅    | ✅    | ✅    | 🟡    | ✅  |
| `x < 0`             | unsatisfiable | none    | n/a | ❌/🟡 | ✅ stats | n/a | n/a | n/a | ✅    | ✅ stats | n/a   | ❌/🟡 | ❌/🟡 | ❌/🟡 | ❌    | ✅  |
| `x < 0 OR id = 7`   | satisfiable   | 1       | n/a | ❌/✅ | ❌       | n/a | n/a | n/a | ❌/✅ | ❌       | n/a   | ❌/✅ | ❌/✅ | ❌/✅ | ❌/✅ | ✅  |
| `length(s) > 5`     | unsatisfiable | none    | n/a | ❌    | ✅ stats | n/a | n/a | n/a | ✅    | ❌       | n/a   | ❌    | ❌    | ❌    | ❌    | ✅  |
| `x >= 0 AND id = 7` | satisfiable   | 1       | n/a | ❌    | ✅ stats | n/a | n/a | n/a | ❌    | ❌       | n/a   | ➖    | ➖    | ❌    | ❌    | ✅  |

### Verdict: what the rewrite should produce, beside the base probe's unsatisfiable.

| Probe                                                    | Verdict     | Redund. | Cal | CRDB  | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My    | Ma | PG | SQLi | Ref |
|----------------------------------------------------------|-------------|---------|-----|-------|------|----|----|-----|-----|----|-------|-------|----|----|------|-----|
| `x > 5 OR x <= 5`                                        | valid       | none    | ✅  | ❌    | ❌   | ❌ | ❌ | ✅  | ❌  | ❌ | ❌    | ❌    | ❌ | ❌ | ❌   | ✅  |
| `x > 5 AND x > 3`                                        | satisfiable | 1       | ✅  | ❌/✅ | ✅   | ✅ | ✅ | ✅  | ❌  | ✅ | ❌    | ❌    | ❌ | ❌ | ❌   | ✅  |
| `s LIKE '%123%' AND s LIKE '%12%'`                       | satisfiable | 1       | ❌  | ❌    | ❌   | ❌ | ❌ | ❌  | ❌  | ❌ | ❌    | ❌    | ❌ | ❌ | ❌   | ✅  |
| `s LIKE '%12%' AND s LIKE '%12%'`                        | satisfiable | 2       | ✅  | ✅    | ❌   | ✅ | ✅ | ✅  | ❌  | ❌ | ✅    | ❌    | ❌ | ❌ | ❌   | ✅  |
| `s LIKE '%99%' OR s LIKE '%99%'`                         | satisfiable | 2       | ✅  | ✅    | ✅   | ✅ | ✅ | ✅  | ✅  | ✅ | ✅    | ❌    | ❌ | ✅ | ❌   | ✅  |
| `x = 1 OR s LIKE '%77%' OR (x = 1 AND s LIKE '%99%')`    | satisfiable | 2       | ✅  | ❌    | ❌   | ❌ | ❌ | ❌  | ❌  | ✅ | ✅    | ❌    | ❌ | ❌ | ❌   | ✅  |
| `x = 1 OR (x = 1 AND s LIKE '%99%')`                     | satisfiable | 2       | ✅  | ✅    | ✅   | ✅ | ✅ | ✅  | ✅  | ✅ | ✅    | ❌/✅ | ❌ | ✅ | ❌   | ✅  |
| `(x = 1 AND s LIKE '%00%') OR (x = 1 AND s LIKE '%10%')` | satisfiable | none    | ✅  | ✅    | ✅   | ✅ | ✅ | ✅  | ✅  | ✅ | ✅    | ✅    | ✅ | ✅ | ✅   | ✅  |
| `(x = 1 AND s LIKE '%00%') OR (x = 2 AND s LIKE '%20%')` | satisfiable | none    | ✅  | ✅    | ✅   | ✅ | ✅ | ✅  | ✅  | ✅ | ✅    | ✅    | ✅ | ✅ | ✅   | ✅  |
| `(p AND q) OR (NOT p AND r) OR (q AND r)`                | satisfiable | 2       | ❌  | ❌    | ❌   | ❌ | ❌ | ❌  | ❌  | ❌ | ❌    | ❌    | ❌ | ❌ | ❌   | ✅  |
| `x = 0 OR x = 6 OR x = 12 OR x = 18`                     | satisfiable | none    | ✅  | ✅    | ✅   | ✅ | ✅ | ✅  | ✅  | ✅ | ✅    | ✅    | ✅ | ✅ | ✅   | ✅  |

### Controls: satisfiable ranges and exclusions over four columns, the predicates a planner sees every day.

| Probe                                          | Verdict     | Redund. | Cal | CRDB | Duck     | ES  | DF  | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|------------------------------------------------|-------------|---------|-----|------|----------|-----|-----|-----|-----|----|-------|----|----|----|------|-----|
| `x >= 0 AND y >= 1`                            | satisfiable | 1       | n/a | ❌   | ✅ stats | n/a | n/a | n/a | ❌  | ❌ | n/a   | ❌ | ❌ | ❌ | ❌   | ✅  |
| `x >= 0 AND y >= 1 AND ... (8 <> exclusions)`  | satisfiable | 24      | ✅  | ❌   | ✅       | ✅  | ✅  | ✅  | ❌  | ✅ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `x >= 0 AND y >= 1 AND ... (40 <> exclusions)` | satisfiable | 120     | ✅  | ❌   | ✅       | ✅  | ✅  | ✅  | ❌  | ✅ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |

### Atoms: the same shapes with more atoms.

| Probe                       | Verdict     | Redund. | Cal | CRDB  | Duck | ES | DF | Hyp | PG+ | CH | Mongo | My | Ma | PG | SQLi | Ref |
|-----------------------------|-------------|---------|-----|-------|------|----|----|-----|-----|----|-------|----|----|----|------|-----|
| `x > 1 AND ... AND x > 8`   | satisfiable | 7       | ✅  | ❌/✅ | ✅   | ✅ | ✅ | ✅  | ❌  | ✅ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `x > 1 AND ... AND x > 32`  | satisfiable | 31      | ✅  | ❌/✅ | ✅   | ✅ | ✅ | ✅  | ❌  | ✅ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |
| `x > 1 AND ... AND x > 128` | satisfiable | 127     | ✅  | ❌/✅ | ✅   | ✅ | ✅ | ✅  | ❌  | ✅ | ❌    | ❌ | ❌ | ❌ | ❌   | ✅  |

### Optimal, of the probes judged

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
## Composed results

No engine returned a wrong count on `composed.sql`.

```
PROBES=composed.sql DELPHI=./delphi results/run.sh results/2026-12-13/composed duckdb sqlite \
  datafusion clickhouse postgres mysql mariadb calcite hyper mongodb cockroach elasticsearch \
  online online-nocheck z3
python results/table.py results/2026-12-13/composed composed.sql
```

### Seed: interval

| Probe                                                         | Verdict       | Redund. | CRDB  | ES  | Mongo | PG+   | My    | Ma    | Cal | DF  | Duck     | PG    | Hyp | SQLi  | CH | Ref |
|---------------------------------------------------------------|---------------|---------|-------|-----|-------|-------|-------|-------|-----|-----|----------|-------|-----|-------|----|-----|
| `x > 5 AND x < 3`                                             | unsatisfiable | none    | ✅    | ✅  | ❌/✅ | ✅    | ❌/✅ | ❌/✅ | ✅  | ✅  | ✅       | ❌/🟡 | ✅  | ❌    | ✅ | ✅  |
| `(x > 5 OR id = 7) AND (x < 3 OR id = 7)`                     | satisfiable   | 2       | ❌/✅ | ✅  | ❌/✅ | ❌/✅ | ❌/✅ | ❌/✅ | ❌  | ❌  | ❌       | ❌/✅ | ❌  | ❌/✅ | ❌ | ✅  |
| `((w > 5) AND n = w AND (n < 3 OR length(s) > 5)) AND y >= 0` | unsatisfiable | none    | ❌    | n/a | n/a   | ❌    | ❌    | ❌    | n/a | n/a | ✅ stats | ❌    | n/a | ❌    | ❌ | ✅  |
| `NOT (NOT (((w + 0) > 5) AND x = w) OR NOT (x < 3))`          | unsatisfiable | none    | ❌    | 🚫  | ❌    | ❌    | ❌    | ❌/🟡 | ❌  | ❌  | ✅       | ❌    | ❌  | ❌    | ❌ | ✅  |
| `((NOT ((w + 0) <= 5)) AND x = w AND x < 3) OR id = 7`        | satisfiable   | 3       | ❌    | 🚫  | ❌/✅ | ❌/✅ | ❌/✅ | ❌/✅ | ❌  | ❌  | ❌       | ❌/✅ | ❌  | ❌    | ❌ | ✅  |

### Seed: integer

| Probe                                                              | Verdict       | Redund. | CRDB  | ES  | Mongo | PG+   | My    | Ma    | Cal | DF  | Duck | PG    | Hyp | SQLi  | CH | Ref |
|--------------------------------------------------------------------|---------------|---------|-------|-----|-------|-------|-------|-------|-----|-----|------|-------|-----|-------|----|-----|
| `x > 1 AND x < 2`                                                  | unsatisfiable | none    | ✅    | 🟡  | ❌/🟡 | ❌/🟡 | ❌/🟡 | ❌/🟡 | ❌  | ❌  | ❌   | ❌/🟡 | ❌  | ❌    | ❌ | ✅  |
| `(x > 1 OR id = 7) AND (x < 2 OR id = 7)`                          | satisfiable   | 2       | ❌/✅ | ✅  | ❌/✅ | ❌/✅ | ❌/✅ | ❌/✅ | ❌  | ❌  | ❌   | ❌/✅ | ❌  | ❌/✅ | ❌ | ✅  |
| `((w > 1) AND x = w AND x < 2) AND y >= 0`                         | unsatisfiable | none    | ❌    | 🚫  | ❌    | ❌    | ❌/🟡 | ❌/🟡 | ❌  | ❌  | ❌   | ❌    | ❌  | ❌    | ❌ | ✅  |
| `(((w + 0) > 1) AND x = w AND (x < 2 OR length(s) > 5)) OR id = 7` | satisfiable   | 4       | ❌    | n/a | n/a   | ❌    | ❌    | ❌    | n/a | n/a | ❌   | ❌    | n/a | ❌    | ❌ | ✅  |
| `NOT (NOT ((NOT ((w + 0) <= 1)) AND n = w) OR NOT (n < 2))`        | unsatisfiable | none    | ❌    | 🚫  | ❌    | ❌    | ❌    | ❌    | ❌  | ❌  | ❌   | ❌    | ❌  | ❌    | ❌ | ✅  |

### Seed: set

| Probe                                                                 | Verdict       | Redund. | CRDB  | ES  | Mongo | PG+   | My    | Ma    | Cal | DF  | Duck | PG    | Hyp | SQLi | CH | Ref |
|-----------------------------------------------------------------------|---------------|---------|-------|-----|-------|-------|-------|-------|-----|-----|------|-------|-----|------|----|-----|
| `(x IN (1, 2) AND x IN (3, 4)) AND y >= 0`                            | unsatisfiable | none    | ✅    | ❌  | ❌/✅ | ✅    | ❌/✅ | ❌/✅ | ✅  | ✅  | ❌   | ❌/🟡 | ❌  | ❌   | ❌ | ✅  |
| `NOT (NOT (x IN (1, 2)) OR NOT (x IN (3, 4)))`                        | unsatisfiable | none    | ✅    | ❌  | ❌/✅ | ✅    | ❌/✅ | ❌/✅ | ✅  | ✅  | ❌   | ❌/🟡 | ❌  | ❌   | ❌ | ✅  |
| `((w IN (1, 2)) AND x = w OR id = 7) AND (x IN (3, 4) OR id = 7)`     | satisfiable   | 3       | ❌/✅ | 🚫  | ❌/✅ | ❌/✅ | ❌/✅ | ❌/✅ | ❌  | ❌  | ❌   | ❌/✅ | ❌  | ❌   | ❌ | ✅  |
| `((w + 0) IN (1, 2)) AND n = w AND (n IN (3, 4) OR length(s) > 5)`    | unsatisfiable | none    | ❌    | n/a | n/a   | ❌    | ❌    | ❌    | n/a | n/a | ❌   | ❌    | n/a | ❌   | ❌ | ✅  |
| `((NOT (NOT (w + 0) IN (1, 2))) AND x = w AND x IN (3, 4)) OR id = 7` | satisfiable   | 3       | ❌/✅ | 🚫  | 🚫    | ❌/✅ | ❌/✅ | ❌/✅ | ❌  | ❌  | ❌   | ❌/✅ | ❌  | ❌   | ❌ | ✅  |

### Seed: substitution

| Probe                                                         | Verdict       | Redund. | CRDB  | ES  | Mongo | PG+ | My | Ma | Cal | DF  | Duck | PG | Hyp | SQLi | CH | Ref |
|---------------------------------------------------------------|---------------|---------|-------|-----|-------|-----|----|----|-----|-----|------|----|-----|------|----|-----|
| `NOT (NOT (x = 1) OR NOT (x <> 1))`                           | unsatisfiable | none    | ✅    | ✅  | ✅    | ✅  | ✅ | ✅ | ✅  | ✅  | ✅   | ❌ | ✅  | ❌   | ❌ | ✅  |
| `(n = 1 OR id = 7) AND ((n <> 1 OR length(s) > 5) OR id = 7)` | satisfiable   | 3       | ❌    | n/a | n/a   | ❌  | ❌ | ❌ | n/a | n/a | ❌   | ❌ | n/a | ❌   | ❌ | ✅  |
| `(w = 1) AND x = w AND x <> 1`                                | unsatisfiable | none    | ✅    | 🚫  | ❌    | ✅  | ✅ | ✅ | ❌  | ❌  | ✅   | ❌ | ❌  | ❌   | ✅ | ✅  |
| `(((w + 0) = 1) AND x = w AND x <> 1) AND y >= 0`             | unsatisfiable | none    | ✅    | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ✅   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `((NOT ((w + 0) <> 1)) AND x = w AND x <> 1) OR id = 7`       | satisfiable   | 3       | ❌/✅ | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |

### Seed: cycle

| Probe                                                                          | Verdict       | Redund. | CRDB | ES  | Mongo | PG+ | My | Ma | Cal | DF  | Duck | PG | Hyp | SQLi | CH | Ref |
|--------------------------------------------------------------------------------|---------------|---------|------|-----|-------|-----|----|----|-----|-----|------|----|-----|------|----|-----|
| `(n < y AND y < n) OR id = 7`                                                  | satisfiable   | 2       | ❌   | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `(x < y OR id = 7) AND (y < x OR id = 7)`                                      | satisfiable   | 2       | ❌   | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `(w < y) AND x = w AND y < x`                                                  | unsatisfiable | none    | ❌   | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `(((w + 0) < y) AND x = w AND y < x) AND y >= 0`                               | unsatisfiable | none    | ❌   | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `NOT (NOT ((NOT ((w + 0) >= y)) AND x = w) OR NOT ((y < x OR length(s) > 5)))` | unsatisfiable | none    | ❌   | n/a | n/a   | ❌  | ❌ | ❌ | n/a | n/a | ❌   | ❌ | n/a | ❌   | ❌ | ✅  |

### Seed: term-substitution

| Probe                                                                      | Verdict       | Redund. | CRDB | ES  | Mongo | PG+ | My | Ma | Cal | DF  | Duck | PG | Hyp | SQLi | CH | Ref |
|----------------------------------------------------------------------------|---------------|---------|------|-----|-------|-----|----|----|-----|-----|------|----|-----|------|----|-----|
| `(n % 2 = 0 AND (n % 2 = 1 OR length(s) > 5)) AND y >= 0`                  | unsatisfiable | none    | ❌   | n/a | n/a   | ❌  | ❌ | ❌ | n/a | n/a | ❌   | ❌ | n/a | ❌   | ❌ | ✅  |
| `NOT (NOT (x % 2 = 0) OR NOT (x % 2 = 1))`                                 | unsatisfiable | none    | ❌   | ✅  | ❌    | ✅  | ✅ | ✅ | ✅  | ✅  | ❌   | ✅ | ✅  | ❌   | ❌ | ✅  |
| `(w % 2 = 0) AND x = w AND x % 2 = 1`                                      | unsatisfiable | none    | ❌   | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ✅   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `(((w + 0) % 2 = 0) AND x = w AND x % 2 = 1) OR id = 7`                    | satisfiable   | 3       | ❌   | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `((NOT ((w + 0) % 2 <> 0)) AND x = w OR id = 7) AND (x % 2 = 1 OR id = 7)` | satisfiable   | 3       | ❌   | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |

### Seed: linear-int

| Probe                                                                | Verdict       | Redund. | CRDB | ES  | Mongo | PG+ | My | Ma | Cal | DF  | Duck | PG | Hyp | SQLi | CH | Ref |
|----------------------------------------------------------------------|---------------|---------|------|-----|-------|-----|----|----|-----|-----|------|----|-----|------|----|-----|
| `(x + y = 1 AND x - y = 0) AND y >= 0`                               | unsatisfiable | none    | ❌   | ❌  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `(x + y = 1 OR id = 7) AND (x - y = 0 OR id = 7)`                    | satisfiable   | 2       | ❌   | ❌  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `((w + y = 1) AND n = w AND (n - y = 0 OR length(s) > 5)) OR id = 7` | satisfiable   | 4       | ❌   | n/a | n/a   | ❌  | ❌ | ❌ | n/a | n/a | ❌   | ❌ | n/a | ❌   | ❌ | ✅  |
| `NOT (NOT (((w + 0) + y = 1) AND x = w) OR NOT (x - y = 0))`         | unsatisfiable | none    | ❌   | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `(NOT ((w + 0) + y <> 1)) AND x = w AND x - y = 0`                   | unsatisfiable | none    | ❌   | 🚫  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |

### Seed: like-prefix

| Probe                                                      | Verdict       | Redund. | CRDB | ES  | Mongo | PG+ | My | Ma | Cal | DF  | Duck | PG | Hyp | SQLi | CH | Ref |
|------------------------------------------------------------|---------------|---------|------|-----|-------|-----|----|----|-----|-----|------|----|-----|------|----|-----|
| `(s LIKE '1%' AND s LIKE '2%') AND y >= 0`                 | unsatisfiable | none    | ✅   | ❌  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `(s LIKE '1%' AND s LIKE '2%') OR id = 7`                  | satisfiable   | 2       | ❌   | ✅  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `NOT (NOT (s LIKE '1%') OR NOT (s LIKE '2%'))`             | unsatisfiable | none    | ✅   | ❌  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `(s LIKE '1%' OR id = 7) AND (s LIKE '2%' OR id = 7)`      | satisfiable   | 2       | ❌   | ✅  | ❌    | ❌  | ❌ | ❌ | ❌  | ❌  | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `NOT (NOT s LIKE '1%') AND (s LIKE '2%' OR length(s) > 5)` | unsatisfiable | none    | ❌   | n/a | n/a   | ❌  | ❌ | ❌ | n/a | n/a | ❌   | ❌ | n/a | ❌   | ❌ | ✅  |

### Seed: complement

| Probe                                      | Verdict       | Redund. | CRDB  | ES  | Mongo | PG+   | My | Ma | Cal | DF  | Duck | PG    | Hyp | SQLi | CH | Ref |
|--------------------------------------------|---------------|---------|-------|-----|-------|-------|----|----|-----|-----|------|-------|-----|------|----|-----|
| `p AND (NOT p OR length(s) > 5)`           | unsatisfiable | none    | ❌    | n/a | n/a   | ❌    | ❌ | ❌ | n/a | n/a | ❌   | ❌    | n/a | ❌   | ❌ | ✅  |
| `(p AND NOT p) AND y >= 0`                 | unsatisfiable | none    | ✅    | ✅  | ✅    | ✅    | ✅ | ✅ | ✅  | ✅  | ❌   | ❌/🟡 | ❌  | ❌   | ❌ | ✅  |
| `(p AND NOT p) OR id = 7`                  | satisfiable   | 2       | ❌/✅ | ✅  | ✅    | ❌/✅ | ✅ | ✅ | ❌  | ❌  | ❌   | ❌/✅ | ❌  | ❌   | ❌ | ✅  |
| `(p OR id = 7) AND (NOT p OR id = 7)`      | satisfiable   | 2       | ❌/✅ | ✅  | ✅    | ❌    | ❌ | ❌ | ❌  | ❌  | ❌   | ❌    | ❌  | ❌   | ❌ | ✅  |
| `NOT (NOT (NOT (NOT (p))) OR NOT (NOT p))` | unsatisfiable | none    | ✅    | ✅  | ✅    | ✅    | ✅ | ✅ | ✅  | ✅  | ❌   | ❌/🟡 | ❌  | ❌   | ❌ | ✅  |

### Seed: implied

| Probe                                                       | Verdict     | Redund. | CRDB  | ES | Mongo | PG+ | My  | Ma  | Cal | DF  | Duck | PG  | Hyp | SQLi | CH  | Ref |
|-------------------------------------------------------------|-------------|---------|-------|----|-------|-----|-----|-----|-----|-----|------|-----|-----|------|-----|-----|
| `x > 5 AND x > 3`                                           | satisfiable | 1       | ❌/✅ | ✅ | ❌    | ❌  | ❌  | ❌  | ✅  | ✅  | ✅   | ❌  | ✅  | ❌   | ✅  | ✅  |
| `NOT (NOT (x > 5) OR NOT (x > 3))`                          | satisfiable | 1       | ❌/✅ | ✅ | ❌    | ❌  | ❌  | ❌  | ✅  | ✅  | ✅   | ❌  | ✅  | ❌   | ❌  | ✅  |
| `((w > 5) AND x = w AND x > 3) OR id = 7`                   | satisfiable | 1       | n/a   | 🚫 | n/a   | n/a | n/a | n/a | n/a | n/a | n/a  | n/a | n/a | n/a  | n/a | ✅  |
| `(((w + 0) > 5) AND n = w OR id = 7) AND (n > 3 OR id = 7)` | satisfiable | 2       | ❌    | 🚫 | ❌    | ❌  | ❌  | ❌  | ❌  | ❌  | ❌   | ❌  | ❌  | ✅   | ❌  | ✅  |
| `((NOT ((w + 0) <= 5)) AND x = w AND x > 3) AND y >= 0`     | satisfiable | 1       | ❌    | 🚫 | ❌    | ❌  | ❌  | ❌  | ❌  | ❌  | ❌   | ❌  | ❌  | ❌   | ❌  | ✅  |

### Seed: valid

| Probe                                             | Verdict     | Redund. | CRDB | ES | Mongo | PG+ | My | Ma | Cal | DF | Duck | PG | Hyp | SQLi | CH | Ref |
|---------------------------------------------------|-------------|---------|------|----|-------|-----|----|----|-----|----|------|----|-----|------|----|-----|
| `n > 5 OR n <= 5`                                 | satisfiable | none    | ✅   | ✅ | ✅    | ✅  | ✅ | ✅ | ✅  | ✅ | ✅   | ✅ | ✅  | ✅   | ✅ | ✅  |
| `(x > 5 OR x <= 5) OR id = 7`                     | valid       | none    | ❌   | ❌ | ❌    | ❌  | ❌ | ❌ | ❌  | ❌ | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `((x + 0) > 5 OR x <= 5) AND y >= 0`              | satisfiable | 2       | ❌   | ❌ | ❌    | ❌  | ❌ | ❌ | ✅  | ❌ | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |
| `NOT (NOT (NOT ((x + 0) <= 5)) AND NOT (x <= 5))` | valid       | none    | ❌   | ❌ | ❌    | ❌  | ❌ | ❌ | ❌  | ❌ | ❌   | ❌ | ❌  | ❌   | ❌ | ✅  |

### Optimal, of the probes judged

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

### Optimal by seed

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

### Optimal by form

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

### Optimal by nulls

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

### Optimal by premise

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

### Optimal by depth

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
## Case-split results

No engine returned a wrong count on `case-split.sql`, and `online` and Z3
agree on every verdict and redundant leaf.

```
PROBES=case-split.sql DELPHI=./delphi results/run.sh results/2026-12-13/case-split duckdb sqlite \
  datafusion clickhouse postgres mysql mariadb calcite hyper mongodb cockroach elasticsearch \
  online online-nocheck z3
python results/table.py results/2026-12-13/case-split case-split.sql
```

### Columns: one

| Probe                                              | Verdict       | Redund. | Cal | DF | PG+   | Mongo | PG    | CRDB  | ES | My    | Ma    | Hyp | Duck | SQLi | CH | Ref |
|----------------------------------------------------|---------------|---------|-----|----|-------|-------|-------|-------|----|-------|-------|-----|------|------|----|-----|
| `x IN (1, 2) AND x > 0`                            | satisfiable   | 1       | ✅  | ❌ | ❌    | ❌    | ❌    | ❌/✅ | ❌ | ❌    | ❌    | ❌  | ❌   | ❌   | ❌ | ✅  |
| `(x < 18 OR x > 65) AND x <> 30`                   | satisfiable   | 1       | ✅  | ❌ | ❌    | ❌    | ❌    | ❌/➖ | ❌ | ❌    | ❌    | ✅  | ❌   | ❌   | ❌ | ✅  |
| `x IN (1, 2) AND x NOT IN (3, 4)`                  | satisfiable   | 1       | ✅  | ✅ | ❌/✅ | ❌    | ❌/✅ | ❌    | ❌ | ❌    | ❌    | ❌  | ❌   | ❌   | ❌ | ✅  |
| `(x = 1 OR x = 2) AND (x = 2 OR x = 3) AND x <> 2` | unsatisfiable | none    | ✅  | ✅ | ✅    | ❌/✅ | ❌    | ✅    | ✅ | ❌/✅ | ❌/✅ | ❌  | ❌   | ❌   | ❌ | ✅  |

### Columns: several

| Probe                                                                                  | Verdict       | Redund. | Cal | DF | PG+   | Mongo | PG    | CRDB | ES | My | Ma | Hyp | Duck | SQLi | CH | Ref |
|----------------------------------------------------------------------------------------|---------------|---------|-----|----|-------|-------|-------|------|----|----|----|-----|------|------|----|-----|
| `(p OR q) AND (p OR NOT q) AND (NOT p OR q) AND (NOT p OR NOT q)`                      | unsatisfiable | none    | ❌  | ❌ | ❌    | ✅    | ❌    | ❌   | ❌ | ❌ | ❌ | ❌  | ❌   | ❌   | ❌ | ✅  |
| `(p AND q) OR (p AND NOT q) OR (NOT p AND q) OR (NOT p AND NOT q)`                     | valid         | none    | ❌  | ❌ | ❌    | ❌    | ❌    | ❌   | ❌ | ❌ | ❌ | ❌  | ❌   | ❌   | ❌ | ✅  |
| `(x > 5 OR y > 5) AND (x > 5 OR y <= 5) AND (x <= 5 OR y > 5) AND (x <= 5 OR y <= 5)`  | unsatisfiable | none    | ❌  | ❌ | ❌    | ❌    | ❌    | ❌   | ❌ | ❌ | ❌ | ❌  | ❌   | ❌   | ❌ | ✅  |
| `(x > 5 AND y > 5) OR (x > 5 AND y <= 5) OR (x <= 5 AND y > 5) OR (x <= 5 AND y <= 5)` | valid         | none    | ❌  | ❌ | ❌    | ❌    | ❌    | ❌   | ❌ | ❌ | ❌ | ❌  | ❌   | ❌   | ❌ | ✅  |
| `x IN (1, 2) AND y IN (1, 2) AND z IN (1, 2) AND x < y AND y < z`                      | unsatisfiable | none    | ❌  | ❌ | ❌    | ❌    | ❌    | ❌   | 🚫 | ❌ | ❌ | ❌  | ❌   | ❌   | ❌ | ✅  |
| `((x = 1 AND y = 1) OR (x = 2 AND y = 2)) AND x <> y`                                  | unsatisfiable | none    | ❌  | ❌ | ❌    | ❌    | ❌    | ❌   | 🚫 | ❌ | ❌ | ❌  | ❌   | ❌   | ❌ | ✅  |
| `x IN (1, 2) AND (x = 1 OR x = 2 OR y = 3)`                                            | satisfiable   | 3       | ❌  | ✅ | ❌/✅ | ✅    | ❌/✅ | ❌   | ✅ | ❌ | ❌ | ❌  | ❌   | ❌   | ❌ | ✅  |
| `(x < y OR x > y) AND x IN (1, 2) AND y IN (1, 2) AND (x = y OR x > 1)`                | satisfiable   | 2       | ❌  | ❌ | ❌    | ❌    | ❌    | ❌   | 🚫 | ❌ | ❌ | ❌  | ❌   | ❌   | ❌ | ✅  |

### Optimal, of the probes judged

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