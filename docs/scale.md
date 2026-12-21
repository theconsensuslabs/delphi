# Scale Benchmarks

Back to [README](../README.md).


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
