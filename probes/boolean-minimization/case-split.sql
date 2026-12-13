-- Case-split probes for delphi. In each predicate every OR keeps two or more
-- arms under the facts the rest of the predicate fixes, so no arm can be
-- dropped or promoted, and deciding it takes a case split (Nieuwenhuis,
-- Oliveras, and Tinelli 2006). The one-column probes are decidable by
-- intersecting and uniting each column's ranges, which needs no search; the
-- others relate two or more columns.
-- The note gives each probe's coordinates:
--
--   verdict  what Z3 concludes about the whole predicate: unsat, valid,
--            redundant (some leaf can become TRUE or FALSE), or sat
--   columns  one, or several (the ORs relate two or more columns)
--   theory   prop (opaque booleans), set (IN and NOT IN), interval (bounds
--            against constants), or difference (comparisons between columns)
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
SELECT count(*) FROM t WHERE x IN (1, 2) AND x > 0; -- assert result 20 # verdict=redundant columns=one theory=set
SELECT count(*) FROM t WHERE (x < 18 OR x > 65) AND x <> 30; -- assert result 9520 # verdict=redundant columns=one theory=interval
SELECT count(*) FROM t WHERE x IN (1, 2) AND x NOT IN (3, 4); -- assert result 20 # verdict=redundant columns=one theory=set
SELECT count(*) FROM t WHERE (x = 1 OR x = 2) AND (x = 2 OR x = 3) AND x <> 2; -- assert result 0 and empty and reads <= 50 # verdict=unsat columns=one theory=set
SELECT count(*) FROM t WHERE (p OR q) AND (p OR NOT q) AND (NOT p OR q) AND (NOT p OR NOT q); -- assert result 0 and empty and reads <= 50 # verdict=unsat columns=several theory=prop
SELECT count(*) FROM t WHERE (p AND q) OR (p AND NOT q) OR (NOT p AND q) OR (NOT p AND NOT q); -- assert result 10000 # verdict=valid columns=several theory=prop
SELECT count(*) FROM t WHERE (x > 5 OR y > 5) AND (x > 5 OR y <= 5) AND (x <= 5 OR y > 5) AND (x <= 5 OR y <= 5); -- assert result 0 and empty and reads <= 50 # verdict=unsat columns=several theory=interval
SELECT count(*) FROM t WHERE (x > 5 AND y > 5) OR (x > 5 AND y <= 5) OR (x <= 5 AND y > 5) OR (x <= 5 AND y <= 5); -- assert result 10000 # verdict=valid columns=several theory=interval
SELECT count(*) FROM t WHERE x IN (1, 2) AND y IN (1, 2) AND z IN (1, 2) AND x < y AND y < z; -- assert result 0 and empty and reads <= 50 # verdict=unsat columns=several theory=difference
SELECT count(*) FROM t WHERE ((x = 1 AND y = 1) OR (x = 2 AND y = 2)) AND x <> y; -- assert result 0 and empty and reads <= 50 # verdict=unsat columns=several theory=difference
SELECT count(*) FROM t WHERE x IN (1, 2) AND (x = 1 OR x = 2 OR y = 3); -- assert result 20 # verdict=redundant columns=several theory=set
SELECT count(*) FROM t WHERE (x < y OR x > y) AND x IN (1, 2) AND y IN (1, 2) AND (x = y OR x > 1); -- assert result 0 # verdict=redundant columns=several theory=difference
