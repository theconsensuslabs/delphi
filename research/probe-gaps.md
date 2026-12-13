# Gaps in the boolean minimization probes

Two dimensions the probes do not cover yet, set aside on 2026-12-13. Delete
this note once each is added to `probes/boolean-minimization/generate.py` or
dropped.

## Type

Every probe runs over integer columns (`id`, `x`, `y`, `z`, `w`, `n`),
booleans (`p`, `q`, `r`), and one text column (`s`). Type changes which
rewrites are sound, not only which rules fire:

- `x > 1 AND x < 2` is empty only because `x` is an integer. On DECIMAL it is
  satisfiable, so the `integer` theory value is a type in disguise.
- Floating point: NaN fails every ordinary comparison under IEEE, so
  `f > 5 OR f <= 5` is not valid, and engines disagree on NaN (PostgreSQL
  treats NaN as equal to itself and greater than every other value).
- Collation: under a case-insensitive collation `s = 'a' AND s = 'A'` is
  satisfiable, and under PAD SPACE `'a' = 'a '` is true, so `substitution`
  and `duplicate` on strings depend on the collation.
- Dates are discrete like integers, while timestamps are close to dense.
  Time zones and date arithmetic add equalities of their own.
- `x + 1 > x` holds for unbounded integers but not for a fixed-width column
  that overflows or raises an error.
- A constant whose type differs from the column's (`x > 5.5` on an integer
  column, `d > '2024-01-01'` on a date) puts a cast in front of the
  comparison, which can stop a rewrite rule from matching.

Proposed shape: a `domain` axis beside `theory` (int, bigint near overflow,
decimal, float, date, timestamp, string under two collations, boolean) and a
`coercion` axis (the constant's type matches the column's or not). `integer`
would fold into `interval` on the int domain, with decimal as the
satisfiable control.

## Scope

Every probe filters one table. Nothing tests a bound passed across an
equi-join (`a.x = b.x AND a.x > 5 AND b.x < 3`), predicates inside subqueries
or HAVING, or placeholders in prepared statements, where the value is
unknown at plan time.

The cheapest first step is a second table and two or three join probes that
mirror the `column-equality` and `chain` probes. Planners put much of their
equality reasoning into join keys, so an engine that misses
`x = y AND x % 2 = 0 AND y % 2 = 1` within one table may catch the join
version. Outer joins add one mechanism of their own: a filter that rejects
NULL on the nullable side turns the outer join into an inner join.
