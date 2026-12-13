-- Composed predicate simplification probes for delphi. Each takes one
-- opportunity from probes.sql (the seed) and changes several of
-- the README's axes at once, so it passes only when the engine's rules compose.
-- Every pair of values of the five axes below appears in at least one probe,
-- a pairwise covering array built greedily as AETG does (Cohen, Dalal,
-- Fredman, and Patton 1997).
-- The note gives each probe's coordinates:
--
--   seed     the opportunity, named by probes.sql's theory values:
--            interval, integer, set, substitution, cycle, term-substitution
--            (substitution into x % 2), linear-int, like-prefix, or
--            complement (each unsatisfiable), implied, or valid
--   verdict  what Z3 concludes about the whole predicate: unsat, valid,
--            redundant (some leaf can become TRUE or FALSE), or sat
--   form     top; conjunct (beside y >= 0); or-arm (beside OR id = 7);
--            demorgan (written as NOT of its negation); or distribute (each
--            atom ORed with id = 7, so the arm shows only after factoring)
--   nulls    no, or yes (x becomes the nullable n)
--   premise  none, or check (the second atom ORed with length(s) > 5, which
--            CHECK (length(s) <= 5) rules out)
--   depth    how many rewrites the first atom needs before the seed shows:
--            alias (x moved to w with x = w), fold (w becomes w + 0), and
--            flip (x > 5 becomes NOT (x <= 5)), in that order
--
-- Every engine loads the same 10,000 rows: id from 1 to 10,000; x, y, z, and
-- w as id, 7 * id, 13 * id, and 17 * id mod 1000; n as id mod 1000 except
-- NULL when id is a multiple of 10; p, q, and r true when id is a multiple of
-- 2, 3, and 5; and s as id written in digits. Each `result` is computed from
-- that definition by a three-valued evaluator, not by any engine, so a wrong
-- answer fails whatever the plan looks like. Contradictions under an OR carry
-- an `id = 7` arm, so the answer is 1, and an engine that folds the whole
-- predicate away by mistake returns 0.
--
-- `assert empty` marks a predicate false for every row, which a complete
-- simplifier plans as no scan; `reads <= 50` holds when executing it does
-- about the work of a single-row lookup. Run with
-- -variant indexed:setup=indexes.sql to compare a table with secondary indexes.
CREATE TABLE t (
  id INTEGER PRIMARY KEY, x INTEGER NOT NULL CHECK (x >= 0), y INTEGER NOT NULL, z INTEGER NOT NULL,
  w INTEGER NOT NULL, n INTEGER, p BOOLEAN NOT NULL, q BOOLEAN NOT NULL, r BOOLEAN NOT NULL, s VARCHAR NOT NULL CHECK (length(s) <= 5));
INSERT INTO t
  WITH RECURSIVE g(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM g WHERE i < 10000)
  SELECT i, i % 1000, i * 7 % 1000, i * 13 % 1000, i * 17 % 1000, CASE WHEN i % 10 = 0 THEN NULL ELSE i % 1000 END,
         i % 2 = 0, i % 3 = 0, i % 5 = 0, CAST(i AS VARCHAR) FROM g;
ANALYZE t;
---
SELECT count(*) FROM t WHERE x > 5 AND x < 3; -- assert result 0 and empty and reads <= 50 # seed=interval verdict=unsat form=top nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (x > 5 OR id = 7) AND (x < 3 OR id = 7); -- assert result 1 and reads <= 50 # seed=interval verdict=redundant form=distribute nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE x > 1 AND x < 2; -- assert result 0 and empty and reads <= 50 # seed=integer verdict=unsat form=top nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (x > 1 OR id = 7) AND (x < 2 OR id = 7); -- assert result 1 and reads <= 50 # seed=integer verdict=redundant form=distribute nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (x IN (1, 2) AND x IN (3, 4)) AND y >= 0; -- assert result 0 and empty and reads <= 50 # seed=set verdict=unsat form=conjunct nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE NOT (NOT (x IN (1, 2)) OR NOT (x IN (3, 4))); -- assert result 0 and empty and reads <= 50 # seed=set verdict=unsat form=demorgan nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE NOT (NOT (x = 1) OR NOT (x <> 1)); -- assert result 0 and empty and reads <= 50 # seed=substitution verdict=unsat form=demorgan nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (n = 1 OR id = 7) AND ((n <> 1 OR length(s) > 5) OR id = 7); -- assert result 1 and reads <= 50 # seed=substitution verdict=redundant form=distribute nulls=yes premise=check depth=0 steps=none
SELECT count(*) FROM t WHERE (n < y AND y < n) OR id = 7; -- assert result 1 and reads <= 50 # seed=cycle verdict=redundant form=or-arm nulls=yes premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (x < y OR id = 7) AND (y < x OR id = 7); -- assert result 1 and reads <= 50 # seed=cycle verdict=redundant form=distribute nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (n % 2 = 0 AND (n % 2 = 1 OR length(s) > 5)) AND y >= 0; -- assert result 0 and empty and reads <= 50 # seed=term-substitution verdict=unsat form=conjunct nulls=yes premise=check depth=0 steps=none
SELECT count(*) FROM t WHERE NOT (NOT (x % 2 = 0) OR NOT (x % 2 = 1)); -- assert result 0 and empty and reads <= 50 # seed=term-substitution verdict=unsat form=demorgan nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (x + y = 1 AND x - y = 0) AND y >= 0; -- assert result 0 and empty and reads <= 50 # seed=linear-int verdict=unsat form=conjunct nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (x + y = 1 OR id = 7) AND (x - y = 0 OR id = 7); -- assert result 1 and reads <= 50 # seed=linear-int verdict=redundant form=distribute nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (s LIKE '1%' AND s LIKE '2%') AND y >= 0; -- assert result 0 and empty and reads <= 50 # seed=like-prefix verdict=unsat form=conjunct nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (s LIKE '1%' AND s LIKE '2%') OR id = 7; -- assert result 1 and reads <= 50 # seed=like-prefix verdict=redundant form=or-arm nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE NOT (NOT (s LIKE '1%') OR NOT (s LIKE '2%')); -- assert result 0 and empty and reads <= 50 # seed=like-prefix verdict=unsat form=demorgan nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (s LIKE '1%' OR id = 7) AND (s LIKE '2%' OR id = 7); -- assert result 1 and reads <= 50 # seed=like-prefix verdict=redundant form=distribute nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE p AND (NOT p OR length(s) > 5); -- assert result 0 and empty and reads <= 50 # seed=complement verdict=unsat form=top nulls=no premise=check depth=0 steps=none
SELECT count(*) FROM t WHERE (p AND NOT p) AND y >= 0; -- assert result 0 and empty and reads <= 50 # seed=complement verdict=unsat form=conjunct nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (p AND NOT p) OR id = 7; -- assert result 1 and reads <= 50 # seed=complement verdict=redundant form=or-arm nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (p OR id = 7) AND (NOT p OR id = 7); -- assert result 1 and reads <= 50 # seed=complement verdict=redundant form=distribute nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE x > 5 AND x > 3; -- assert result 9940 # seed=implied verdict=redundant form=top nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE NOT (NOT (x > 5) OR NOT (x > 3)); -- assert result 9940 # seed=implied verdict=redundant form=demorgan nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE n > 5 OR n <= 5; -- assert result 9000 # seed=valid verdict=sat form=top nulls=yes premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE (x > 5 OR x <= 5) OR id = 7; -- assert result 10000 # seed=valid verdict=valid form=or-arm nulls=no premise=none depth=0 steps=none
SELECT count(*) FROM t WHERE ((w > 5) AND n = w AND (n < 3 OR length(s) > 5)) AND y >= 0; -- assert result 0 and empty and reads <= 50 # seed=interval verdict=unsat form=conjunct nulls=yes premise=check depth=1 steps=alias
SELECT count(*) FROM t WHERE ((w > 1) AND x = w AND x < 2) AND y >= 0; -- assert result 0 and empty and reads <= 50 # seed=integer verdict=unsat form=conjunct nulls=no premise=none depth=1 steps=alias
SELECT count(*) FROM t WHERE ((w IN (1, 2)) AND x = w OR id = 7) AND (x IN (3, 4) OR id = 7); -- assert result 1 and reads <= 50 # seed=set verdict=redundant form=distribute nulls=no premise=none depth=1 steps=alias
SELECT count(*) FROM t WHERE (w = 1) AND x = w AND x <> 1; -- assert result 0 and empty and reads <= 50 # seed=substitution verdict=unsat form=top nulls=no premise=none depth=1 steps=alias
SELECT count(*) FROM t WHERE (w < y) AND x = w AND y < x; -- assert result 0 and empty and reads <= 50 # seed=cycle verdict=unsat form=top nulls=no premise=none depth=1 steps=alias
SELECT count(*) FROM t WHERE (w % 2 = 0) AND x = w AND x % 2 = 1; -- assert result 0 and empty and reads <= 50 # seed=term-substitution verdict=unsat form=top nulls=no premise=none depth=1 steps=alias
SELECT count(*) FROM t WHERE ((w + y = 1) AND n = w AND (n - y = 0 OR length(s) > 5)) OR id = 7; -- assert result 1 and reads <= 50 # seed=linear-int verdict=redundant form=or-arm nulls=yes premise=check depth=1 steps=alias
SELECT count(*) FROM t WHERE NOT (NOT s LIKE '1%') AND (s LIKE '2%' OR length(s) > 5); -- assert result 0 and empty and reads <= 50 # seed=like-prefix verdict=unsat form=top nulls=no premise=check depth=1 steps=flip
SELECT count(*) FROM t WHERE NOT (NOT (NOT (NOT (p))) OR NOT (NOT p)); -- assert result 0 and empty and reads <= 50 # seed=complement verdict=unsat form=demorgan nulls=no premise=none depth=1 steps=flip
SELECT count(*) FROM t WHERE ((w > 5) AND x = w AND x > 3) OR id = 7; -- assert result 71 # seed=implied verdict=redundant form=or-arm nulls=no premise=none depth=1 steps=alias
SELECT count(*) FROM t WHERE ((x + 0) > 5 OR x <= 5) AND y >= 0; -- assert result 10000 # seed=valid verdict=redundant form=conjunct nulls=no premise=none depth=1 steps=fold
SELECT count(*) FROM t WHERE NOT (NOT (((w + 0) > 5) AND x = w) OR NOT (x < 3)); -- assert result 0 and empty and reads <= 50 # seed=interval verdict=unsat form=demorgan nulls=no premise=none depth=2 steps=alias+fold
SELECT count(*) FROM t WHERE (((w + 0) > 1) AND x = w AND (x < 2 OR length(s) > 5)) OR id = 7; -- assert result 1 and reads <= 50 # seed=integer verdict=redundant form=or-arm nulls=no premise=check depth=2 steps=alias+fold
SELECT count(*) FROM t WHERE ((w + 0) IN (1, 2)) AND n = w AND (n IN (3, 4) OR length(s) > 5); -- assert result 0 and empty and reads <= 50 # seed=set verdict=unsat form=top nulls=yes premise=check depth=2 steps=alias+fold
SELECT count(*) FROM t WHERE (((w + 0) = 1) AND x = w AND x <> 1) AND y >= 0; -- assert result 0 and empty and reads <= 50 # seed=substitution verdict=unsat form=conjunct nulls=no premise=none depth=2 steps=alias+fold
SELECT count(*) FROM t WHERE (((w + 0) < y) AND x = w AND y < x) AND y >= 0; -- assert result 0 and empty and reads <= 50 # seed=cycle verdict=unsat form=conjunct nulls=no premise=none depth=2 steps=alias+fold
SELECT count(*) FROM t WHERE (((w + 0) % 2 = 0) AND x = w AND x % 2 = 1) OR id = 7; -- assert result 1 and reads <= 50 # seed=term-substitution verdict=redundant form=or-arm nulls=no premise=none depth=2 steps=alias+fold
SELECT count(*) FROM t WHERE NOT (NOT (((w + 0) + y = 1) AND x = w) OR NOT (x - y = 0)); -- assert result 0 and empty and reads <= 50 # seed=linear-int verdict=unsat form=demorgan nulls=no premise=none depth=2 steps=alias+fold
SELECT count(*) FROM t WHERE (((w + 0) > 5) AND n = w OR id = 7) AND (n > 3 OR id = 7); -- assert result 41 # seed=implied verdict=redundant form=distribute nulls=yes premise=none depth=2 steps=alias+fold
SELECT count(*) FROM t WHERE NOT (NOT (NOT ((x + 0) <= 5)) AND NOT (x <= 5)); -- assert result 10000 # seed=valid verdict=valid form=demorgan nulls=no premise=none depth=2 steps=fold+flip
SELECT count(*) FROM t WHERE ((NOT ((w + 0) <= 5)) AND x = w AND x < 3) OR id = 7; -- assert result 1 and reads <= 50 # seed=interval verdict=redundant form=or-arm nulls=no premise=none depth=3 steps=alias+fold+flip
SELECT count(*) FROM t WHERE NOT (NOT ((NOT ((w + 0) <= 1)) AND n = w) OR NOT (n < 2)); -- assert result 0 and empty and reads <= 50 # seed=integer verdict=unsat form=demorgan nulls=yes premise=none depth=3 steps=alias+fold+flip
SELECT count(*) FROM t WHERE ((NOT (NOT (w + 0) IN (1, 2))) AND x = w AND x IN (3, 4)) OR id = 7; -- assert result 1 and reads <= 50 # seed=set verdict=redundant form=or-arm nulls=no premise=none depth=3 steps=alias+fold+flip
SELECT count(*) FROM t WHERE ((NOT ((w + 0) <> 1)) AND x = w AND x <> 1) OR id = 7; -- assert result 1 and reads <= 50 # seed=substitution verdict=redundant form=or-arm nulls=no premise=none depth=3 steps=alias+fold+flip
SELECT count(*) FROM t WHERE NOT (NOT ((NOT ((w + 0) >= y)) AND x = w) OR NOT ((y < x OR length(s) > 5))); -- assert result 0 and empty and reads <= 50 # seed=cycle verdict=unsat form=demorgan nulls=no premise=check depth=3 steps=alias+fold+flip
SELECT count(*) FROM t WHERE ((NOT ((w + 0) % 2 <> 0)) AND x = w OR id = 7) AND (x % 2 = 1 OR id = 7); -- assert result 1 and reads <= 50 # seed=term-substitution verdict=redundant form=distribute nulls=no premise=none depth=3 steps=alias+fold+flip
SELECT count(*) FROM t WHERE (NOT ((w + 0) + y <> 1)) AND x = w AND x - y = 0; -- assert result 0 and empty and reads <= 50 # seed=linear-int verdict=unsat form=top nulls=no premise=none depth=3 steps=alias+fold+flip
SELECT count(*) FROM t WHERE ((NOT ((w + 0) <= 5)) AND x = w AND x > 3) AND y >= 0; -- assert result 70 # seed=implied verdict=redundant form=conjunct nulls=no premise=none depth=3 steps=alias+fold+flip
