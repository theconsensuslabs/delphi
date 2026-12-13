-- Predicate simplification probes for delphi, laid out on the seven axes
-- in the README. Each probe varies one axis from the base probe,
-- `x > 5 AND x < 3`, and its note gives every coordinate:
--
--   verdict  unsat, valid, implied (an atom the rest implies; Guo, Sun, and
--            Weiss 1996; Dillig, Dillig, and Aiken 2010), smaller (Quine
--            1955 for consensus terms), or sat (nothing to simplify)
--   theory   the mechanism that decides the probe: ground (no columns, decided by evaluating it),
--            duplicate (the same atom twice), complement (an atom and the
--            same atom negated), reflexive (a term compared with itself), prop
--            (propositional reasoning over several atoms; Nieuwenhuis,
--            Oliveras, and Tinelli 2006), substitution (t = c put in place
--            of t elsewhere, then folded), column-equality (x = y shares
--            facts between the columns; Nelson and Oppen 1980), interval
--            (a low and high bound per column; Rosenkrantz and Hunt 1980),
--            set (IN lists intersected), set-distinct (IN lists with <>
--            between columns, which needs a case split), integer (open
--            bounds rounded to integers; Guo, Sun, and Weiss 1996), chain
--            (a constant bound pushed along x > y), cycle (a closure over
--            comparisons between columns; Bellman 1958), linear (sums over
--            columns; Dantzig and Eaves 1973), linear-int (sums over the
--            integers; Pugh 1992), like-prefix (LIKE 'a%' as a range),
--            like-contain (substrings between patterns), or function (what
--            a function can return)
--   nulls    no (NOT NULL columns), yes (a nullable column), literal, or
--            tolerant (an operator that is TRUE or FALSE on NULL, such as
--            IS DISTINCT FROM, IS NOT TRUE, or IS NULL of an expression);
--            Guagliardo and Libkin 2017
--   form     top, or-arm, distribute, split, or conditional (inside a CASE
--            or COALESCE term)
--   width    the size of the smallest contradictory or implying subset
--   premise  none, not-null, or check (King 1981; Chakravarthy, Grant, and
--            Minker 1990)
--   atoms    the number of atoms
--
-- The README's References section has the full entries.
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
-- Calibration: one row by primary key, the work a folded contradiction should cost.
SELECT count(*) FROM t WHERE id = 7; -- assert result 1 and reads <= 50
-- Base: an unsatisfiable pair of bounds on one column.
SELECT count(*) FROM t WHERE x > 5 AND x < 3; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=no form=top width=2 premise=none atoms=2
-- Theory, syntax: decided without knowing what the columns hold.
SELECT count(*) FROM t WHERE '12' = '13'; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=ground nulls=no form=top width=1 premise=none atoms=1
SELECT count(*) FROM t WHERE p AND NOT p; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=complement nulls=no form=top width=2 premise=none atoms=2
-- Theory, substitution: t = c put in place of t in the other atoms, then folded.
SELECT count(*) FROM t WHERE x = 1 AND x <> 1; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=substitution nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE x % 2 = 0 AND x % 2 = 1; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=substitution nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE s = '12' AND s = '13'; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=substitution nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE s = '12' AND s LIKE '%3%'; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=substitution nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE x = 3 AND x % 2 = 0; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=substitution nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE s = '12' AND lower(s) = 'ab'; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=substitution nulls=no form=top width=2 premise=none atoms=2
-- Theory, column equality: x = y lets facts about one column apply to the other.
SELECT count(*) FROM t WHERE x = y AND x % 2 = 0 AND y % 2 = 1; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=column-equality nulls=no form=top width=3 premise=none atoms=3
-- Theory, one column against constants: IN lists and integers, beside the base probe's interval.
SELECT count(*) FROM t WHERE x IN (1, 2) AND x IN (3, 4); -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=set nulls=no form=top width=2 premise=none atoms=4
SELECT count(*) FROM t WHERE x > 1 AND x < 2; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=integer nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE x IN (0, 1) AND y IN (0, 1) AND z IN (0, 1) AND x <> y AND y <> z AND x <> z; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=set-distinct nulls=no form=top width=6 premise=none atoms=9
-- Theory, differences between columns, with no constant to anchor them.
SELECT count(*) FROM t WHERE x < y AND y < x; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=cycle nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE x <= y - 3 AND y <= x; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=cycle nulls=no form=top width=2 premise=none atoms=2
-- Theory, linear arithmetic: sums over several columns.
SELECT count(*) FROM t WHERE x + y > 10 AND x < 2 AND y < 2; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=linear nulls=no form=top width=3 premise=none atoms=3
SELECT count(*) FROM t WHERE 2 * x = 3; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=linear-int nulls=no form=top width=1 premise=none atoms=1
SELECT count(*) FROM t WHERE x + y = 1 AND x - y = 0; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=linear-int nulls=no form=top width=2 premise=none atoms=2
-- Theory, strings: LIKE prefixes and substrings.
SELECT count(*) FROM t WHERE s LIKE '1%' AND s LIKE '2%'; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=like-prefix nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE s LIKE '%123%' AND NOT s LIKE '%12%'; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=like-contain nulls=no form=top width=2 premise=none atoms=2
-- Theory, functions: what a function can return.
SELECT count(*) FROM t WHERE lower(s) = 'ABC'; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=function nulls=no form=top width=1 premise=none atoms=1
-- Width: how many atoms the contradiction needs together.
SELECT count(*) FROM t WHERE x > y AND y > 5 AND x < 3; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=chain nulls=no form=top width=3 premise=none atoms=3
SELECT count(*) FROM t WHERE x > y AND y > z AND z > 5 AND x < 3; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=chain nulls=no form=top width=4 premise=none atoms=4
SELECT count(*) FROM t WHERE x > y AND y > z AND z > w AND w > 5 AND x < 3; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=chain nulls=no form=top width=5 premise=none atoms=5
SELECT count(*) FROM t WHERE x < y AND y < z AND z < x; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=cycle nulls=no form=top width=3 premise=none atoms=3
SELECT count(*) FROM t WHERE x < y AND y < z AND z < w AND w < x; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=cycle nulls=no form=top width=4 premise=none atoms=4
-- Form: where the contradiction sits in the boolean structure.
SELECT count(*) FROM t WHERE (x > 5 AND x < 3) OR id = 7; -- assert result 1 and reads <= 50 # verdict=unsat theory=interval nulls=no form=or-arm width=2 premise=none atoms=3
SELECT count(*) FROM t WHERE (x = 1 AND x = 2) OR id = 7; -- assert result 1 and reads <= 50 # verdict=unsat theory=substitution nulls=no form=or-arm width=2 premise=none atoms=3
SELECT count(*) FROM t WHERE (p AND NOT p) OR id = 7; -- assert result 1 and reads <= 50 # verdict=unsat theory=complement nulls=no form=or-arm width=2 premise=none atoms=3
SELECT count(*) FROM t WHERE x >= 10 AND (x < 3 OR x < 7); -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=no form=distribute width=2 premise=none atoms=3
SELECT count(*) FROM t WHERE (x = 1 OR x = 2) AND (x = 3 OR x = 4); -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=set nulls=no form=distribute width=2 premise=none atoms=4
SELECT count(*) FROM t WHERE (x = 1 OR y = 1) AND (x = 1 OR y <> 1) AND x <> 1; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=substitution nulls=no form=split width=3 premise=none atoms=5
SELECT count(*) FROM t WHERE CASE WHEN x > 5 THEN x ELSE 5 END < 3; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=no form=conditional width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE COALESCE(n, 5) < 3 AND n > 5; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=tolerant form=conditional width=2 premise=none atoms=2
-- Nulls: n is NULL on every tenth row, and the other columns are NOT NULL.
SELECT count(*) FROM t WHERE n > 5 AND n < 3; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=yes form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE n > 5 OR n <= 5; -- assert result 9000 # verdict=valid theory=interval nulls=yes form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE NOT (n = 1) OR n = 1; -- assert result 9000 # verdict=valid theory=complement nulls=yes form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE n IS NULL OR n IS NOT NULL; -- assert result 10000 # verdict=valid theory=complement nulls=yes form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE n <> n; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=reflexive nulls=yes form=top width=1 premise=none atoms=1
SELECT count(*) FROM t WHERE n = 1 AND n IS NULL; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=substitution nulls=yes form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE x NOT IN (1, NULL); -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=set nulls=literal form=top width=1 premise=none atoms=2
SELECT count(*) FROM t WHERE (n > 5) IS TRUE AND (n < 3) IS TRUE; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=tolerant form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE n > 5 OR (n > 5) IS NOT TRUE; -- assert result 10000 # verdict=valid theory=complement nulls=tolerant form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE n IS NOT DISTINCT FROM 5 AND n IS DISTINCT FROM 5; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=complement nulls=tolerant form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE (n + x) IS NULL AND n IS NOT NULL; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=function nulls=tolerant form=top width=2 premise=none atoms=2
-- Premise: x is NOT NULL with CHECK (x >= 0), and s has CHECK (length(s) <= 5), where the engine accepts one.
SELECT count(*) FROM t WHERE x IS NULL; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=complement nulls=no form=top width=1 premise=not-null atoms=1
SELECT count(*) FROM t WHERE x < 0; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=no form=top width=1 premise=check atoms=1
SELECT count(*) FROM t WHERE x < 0 OR id = 7; -- assert result 1 and reads <= 50 # verdict=unsat theory=interval nulls=no form=or-arm width=1 premise=check atoms=2
SELECT count(*) FROM t WHERE length(s) > 5; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=no form=top width=1 premise=check atoms=1
SELECT count(*) FROM t WHERE x >= 0 AND id = 7; -- assert result 1 and reads <= 50 # verdict=implied theory=interval nulls=no form=top width=1 premise=check atoms=2
-- Verdict: what the rewrite should produce, beside the base probe's unsatisfiable.
SELECT count(*) FROM t WHERE x > 5 OR x <= 5; -- assert result 10000 # verdict=valid theory=interval nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE x > 5 AND x > 3; -- assert result 9940 # verdict=implied theory=interval nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE s LIKE '%123%' AND s LIKE '%12%'; -- assert result 20 # verdict=implied theory=like-contain nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE s LIKE '%12%' AND s LIKE '%12%'; -- assert result 299 # verdict=implied theory=duplicate nulls=no form=top width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE s LIKE '%99%' OR s LIKE '%99%'; -- assert result 280 # verdict=implied theory=duplicate nulls=no form=or-arm width=2 premise=none atoms=2
SELECT count(*) FROM t WHERE x = 1 OR s LIKE '%77%' OR (x = 1 AND s LIKE '%99%'); -- assert result 290 # verdict=smaller theory=prop nulls=no form=or-arm width=1 premise=none atoms=4
SELECT count(*) FROM t WHERE x = 1 OR (x = 1 AND s LIKE '%99%'); -- assert result 10 # verdict=smaller theory=prop nulls=no form=or-arm width=1 premise=none atoms=3
SELECT count(*) FROM t WHERE (x = 1 AND s LIKE '%00%') OR (x = 1 AND s LIKE '%10%'); -- assert result 9 # verdict=smaller theory=prop nulls=no form=or-arm width=1 premise=none atoms=4
SELECT count(*) FROM t WHERE (x = 1 AND s LIKE '%00%') OR (x = 2 AND s LIKE '%20%'); -- assert result 10 # verdict=smaller theory=prop nulls=no form=or-arm width=1 premise=none atoms=4
SELECT count(*) FROM t WHERE (p AND q) OR (NOT p AND r) OR (q AND r); -- assert result 2666 # verdict=smaller theory=prop nulls=no form=or-arm width=3 premise=none atoms=6
SELECT count(*) FROM t WHERE x = 0 OR x = 6 OR x = 12 OR x = 18; -- assert result 40 # verdict=smaller theory=set nulls=no form=or-arm width=1 premise=none atoms=4
-- Controls: satisfiable ranges and exclusions over four columns, the predicates a planner sees every day.
SELECT count(*) FROM t WHERE x >= 0 AND y >= 1; -- assert result 9990 # verdict=sat theory=interval nulls=no form=top width=0 premise=none atoms=2
SELECT count(*) FROM t WHERE x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y < 995 AND z < 994 AND w < 993; -- assert result 9740 # verdict=sat theory=interval nulls=no form=top width=0 premise=none atoms=8
SELECT count(*) FROM t WHERE x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y < 995 AND z < 994 AND w < 993 AND x <> 8 AND y <> 9 AND z <> 10 AND w <> 11 AND x >= 12 AND y >= 13 AND z >= 14 AND w >= 15 AND x < 984 AND y < 983 AND z < 982 AND w < 981 AND x <> 20 AND y <> 21 AND z <> 22 AND w <> 23 AND x >= 24 AND y >= 25 AND z >= 26 AND w >= 27 AND x < 972 AND y < 971 AND z < 970 AND w < 969; -- assert result 7950 # verdict=sat theory=interval nulls=no form=top width=0 premise=none atoms=32
SELECT count(*) FROM t WHERE x >= 0 AND y >= 1 AND z >= 2 AND w >= 3 AND x < 996 AND y < 995 AND z < 994 AND w < 993 AND x <> 8 AND y <> 9 AND z <> 10 AND w <> 11 AND x >= 12 AND y >= 13 AND z >= 14 AND w >= 15 AND x < 984 AND y < 983 AND z < 982 AND w < 981 AND x <> 20 AND y <> 21 AND z <> 22 AND w <> 23 AND x >= 24 AND y >= 25 AND z >= 26 AND w >= 27 AND x < 972 AND y < 971 AND z < 970 AND w < 969 AND x <> 32 AND y <> 33 AND z <> 34 AND w <> 35 AND x >= 36 AND y >= 37 AND z >= 38 AND w >= 39 AND x < 960 AND y < 959 AND z < 958 AND w < 957 AND x <> 44 AND y <> 45 AND z <> 46 AND w <> 47 AND x >= 48 AND y >= 49 AND z >= 50 AND w >= 51 AND x < 948 AND y < 947 AND z < 946 AND w < 945 AND x <> 56 AND y <> 57 AND z <> 58 AND w <> 59 AND x >= 60 AND y >= 61 AND z >= 62 AND w >= 63 AND x < 936 AND y < 935 AND z < 934 AND w < 933 AND x <> 68 AND y <> 69 AND z <> 70 AND w <> 71 AND x >= 72 AND y >= 73 AND z >= 74 AND w >= 75 AND x < 924 AND y < 923 AND z < 922 AND w < 921 AND x <> 80 AND y <> 81 AND z <> 82 AND w <> 83 AND x >= 84 AND y >= 85 AND z >= 86 AND w >= 87 AND x < 912 AND y < 911 AND z < 910 AND w < 909 AND x <> 92 AND y <> 93 AND z <> 94 AND w <> 95 AND x >= 96 AND y >= 97 AND z >= 98 AND w >= 99 AND x < 900 AND y < 899 AND z < 898 AND w < 897 AND x <> 104 AND y <> 105 AND z <> 106 AND w <> 107 AND x >= 108 AND y >= 109 AND z >= 110 AND w >= 111 AND x < 888 AND y < 887 AND z < 886 AND w < 885 AND x <> 116 AND y <> 117 AND z <> 118 AND w <> 119 AND x >= 120 AND y >= 121 AND z >= 122 AND w >= 123 AND x < 876 AND y < 875 AND z < 874 AND w < 873; -- assert result 3000 # verdict=sat theory=interval nulls=no form=top width=0 premise=none atoms=128
-- Atoms: the same shapes with more atoms.
SELECT count(*) FROM t WHERE x < 1 AND x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 AND x > 7; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=no form=top width=2 premise=none atoms=8
SELECT count(*) FROM t WHERE x < 1 AND x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 AND x > 7 AND x > 8 AND x > 9 AND x > 10 AND x > 11 AND x > 12 AND x > 13 AND x > 14 AND x > 15 AND x > 16 AND x > 17 AND x > 18 AND x > 19 AND x > 20 AND x > 21 AND x > 22 AND x > 23 AND x > 24 AND x > 25 AND x > 26 AND x > 27 AND x > 28 AND x > 29 AND x > 30 AND x > 31; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=no form=top width=2 premise=none atoms=32
SELECT count(*) FROM t WHERE x < 1 AND x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 AND x > 7 AND x > 8 AND x > 9 AND x > 10 AND x > 11 AND x > 12 AND x > 13 AND x > 14 AND x > 15 AND x > 16 AND x > 17 AND x > 18 AND x > 19 AND x > 20 AND x > 21 AND x > 22 AND x > 23 AND x > 24 AND x > 25 AND x > 26 AND x > 27 AND x > 28 AND x > 29 AND x > 30 AND x > 31 AND x > 32 AND x > 33 AND x > 34 AND x > 35 AND x > 36 AND x > 37 AND x > 38 AND x > 39 AND x > 40 AND x > 41 AND x > 42 AND x > 43 AND x > 44 AND x > 45 AND x > 46 AND x > 47 AND x > 48 AND x > 49 AND x > 50 AND x > 51 AND x > 52 AND x > 53 AND x > 54 AND x > 55 AND x > 56 AND x > 57 AND x > 58 AND x > 59 AND x > 60 AND x > 61 AND x > 62 AND x > 63 AND x > 64 AND x > 65 AND x > 66 AND x > 67 AND x > 68 AND x > 69 AND x > 70 AND x > 71 AND x > 72 AND x > 73 AND x > 74 AND x > 75 AND x > 76 AND x > 77 AND x > 78 AND x > 79 AND x > 80 AND x > 81 AND x > 82 AND x > 83 AND x > 84 AND x > 85 AND x > 86 AND x > 87 AND x > 88 AND x > 89 AND x > 90 AND x > 91 AND x > 92 AND x > 93 AND x > 94 AND x > 95 AND x > 96 AND x > 97 AND x > 98 AND x > 99 AND x > 100 AND x > 101 AND x > 102 AND x > 103 AND x > 104 AND x > 105 AND x > 106 AND x > 107 AND x > 108 AND x > 109 AND x > 110 AND x > 111 AND x > 112 AND x > 113 AND x > 114 AND x > 115 AND x > 116 AND x > 117 AND x > 118 AND x > 119 AND x > 120 AND x > 121 AND x > 122 AND x > 123 AND x > 124 AND x > 125 AND x > 126 AND x > 127; -- assert result 0 and empty and reads <= 50 # verdict=unsat theory=interval nulls=no form=top width=2 premise=none atoms=128
SELECT count(*) FROM t WHERE x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 AND x > 7 AND x > 8; -- assert result 9910 # verdict=implied theory=interval nulls=no form=top width=2 premise=none atoms=8
SELECT count(*) FROM t WHERE x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 AND x > 7 AND x > 8 AND x > 9 AND x > 10 AND x > 11 AND x > 12 AND x > 13 AND x > 14 AND x > 15 AND x > 16 AND x > 17 AND x > 18 AND x > 19 AND x > 20 AND x > 21 AND x > 22 AND x > 23 AND x > 24 AND x > 25 AND x > 26 AND x > 27 AND x > 28 AND x > 29 AND x > 30 AND x > 31 AND x > 32; -- assert result 9670 # verdict=implied theory=interval nulls=no form=top width=2 premise=none atoms=32
SELECT count(*) FROM t WHERE x > 1 AND x > 2 AND x > 3 AND x > 4 AND x > 5 AND x > 6 AND x > 7 AND x > 8 AND x > 9 AND x > 10 AND x > 11 AND x > 12 AND x > 13 AND x > 14 AND x > 15 AND x > 16 AND x > 17 AND x > 18 AND x > 19 AND x > 20 AND x > 21 AND x > 22 AND x > 23 AND x > 24 AND x > 25 AND x > 26 AND x > 27 AND x > 28 AND x > 29 AND x > 30 AND x > 31 AND x > 32 AND x > 33 AND x > 34 AND x > 35 AND x > 36 AND x > 37 AND x > 38 AND x > 39 AND x > 40 AND x > 41 AND x > 42 AND x > 43 AND x > 44 AND x > 45 AND x > 46 AND x > 47 AND x > 48 AND x > 49 AND x > 50 AND x > 51 AND x > 52 AND x > 53 AND x > 54 AND x > 55 AND x > 56 AND x > 57 AND x > 58 AND x > 59 AND x > 60 AND x > 61 AND x > 62 AND x > 63 AND x > 64 AND x > 65 AND x > 66 AND x > 67 AND x > 68 AND x > 69 AND x > 70 AND x > 71 AND x > 72 AND x > 73 AND x > 74 AND x > 75 AND x > 76 AND x > 77 AND x > 78 AND x > 79 AND x > 80 AND x > 81 AND x > 82 AND x > 83 AND x > 84 AND x > 85 AND x > 86 AND x > 87 AND x > 88 AND x > 89 AND x > 90 AND x > 91 AND x > 92 AND x > 93 AND x > 94 AND x > 95 AND x > 96 AND x > 97 AND x > 98 AND x > 99 AND x > 100 AND x > 101 AND x > 102 AND x > 103 AND x > 104 AND x > 105 AND x > 106 AND x > 107 AND x > 108 AND x > 109 AND x > 110 AND x > 111 AND x > 112 AND x > 113 AND x > 114 AND x > 115 AND x > 116 AND x > 117 AND x > 118 AND x > 119 AND x > 120 AND x > 121 AND x > 122 AND x > 123 AND x > 124 AND x > 125 AND x > 126 AND x > 127 AND x > 128; -- assert result 8710 # verdict=implied theory=interval nulls=no form=top width=2 premise=none atoms=128
SELECT count(*) FROM t WHERE id = 1 OR id = 6 OR id = 11 OR id = 16 OR id = 21 OR id = 26 OR id = 31 OR id = 36; -- assert result 8 # verdict=smaller theory=set nulls=no form=or-arm width=1 premise=none atoms=8
SELECT count(*) FROM t WHERE id = 1 OR id = 6 OR id = 11 OR id = 16 OR id = 21 OR id = 26 OR id = 31 OR id = 36 OR id = 41 OR id = 46 OR id = 51 OR id = 56 OR id = 61 OR id = 66 OR id = 71 OR id = 76 OR id = 81 OR id = 86 OR id = 91 OR id = 96 OR id = 101 OR id = 106 OR id = 111 OR id = 116 OR id = 121 OR id = 126 OR id = 131 OR id = 136 OR id = 141 OR id = 146 OR id = 151 OR id = 156; -- assert result 32 # verdict=smaller theory=set nulls=no form=or-arm width=1 premise=none atoms=32
SELECT count(*) FROM t WHERE id = 1 OR id = 6 OR id = 11 OR id = 16 OR id = 21 OR id = 26 OR id = 31 OR id = 36 OR id = 41 OR id = 46 OR id = 51 OR id = 56 OR id = 61 OR id = 66 OR id = 71 OR id = 76 OR id = 81 OR id = 86 OR id = 91 OR id = 96 OR id = 101 OR id = 106 OR id = 111 OR id = 116 OR id = 121 OR id = 126 OR id = 131 OR id = 136 OR id = 141 OR id = 146 OR id = 151 OR id = 156 OR id = 161 OR id = 166 OR id = 171 OR id = 176 OR id = 181 OR id = 186 OR id = 191 OR id = 196 OR id = 201 OR id = 206 OR id = 211 OR id = 216 OR id = 221 OR id = 226 OR id = 231 OR id = 236 OR id = 241 OR id = 246 OR id = 251 OR id = 256 OR id = 261 OR id = 266 OR id = 271 OR id = 276 OR id = 281 OR id = 286 OR id = 291 OR id = 296 OR id = 301 OR id = 306 OR id = 311 OR id = 316 OR id = 321 OR id = 326 OR id = 331 OR id = 336 OR id = 341 OR id = 346 OR id = 351 OR id = 356 OR id = 361 OR id = 366 OR id = 371 OR id = 376 OR id = 381 OR id = 386 OR id = 391 OR id = 396 OR id = 401 OR id = 406 OR id = 411 OR id = 416 OR id = 421 OR id = 426 OR id = 431 OR id = 436 OR id = 441 OR id = 446 OR id = 451 OR id = 456 OR id = 461 OR id = 466 OR id = 471 OR id = 476 OR id = 481 OR id = 486 OR id = 491 OR id = 496 OR id = 501 OR id = 506 OR id = 511 OR id = 516 OR id = 521 OR id = 526 OR id = 531 OR id = 536 OR id = 541 OR id = 546 OR id = 551 OR id = 556 OR id = 561 OR id = 566 OR id = 571 OR id = 576 OR id = 581 OR id = 586 OR id = 591 OR id = 596 OR id = 601 OR id = 606 OR id = 611 OR id = 616 OR id = 621 OR id = 626 OR id = 631 OR id = 636; -- assert result 128 # verdict=smaller theory=set nulls=no form=or-arm width=1 premise=none atoms=128
