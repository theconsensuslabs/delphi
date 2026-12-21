package engines

import (
	"errors"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// SQLite: EXPLAIN QUERY PLAN shows tables and index ranges, never
// expressions. A build with SQLITE_DEBUG and SQLITE_ENABLE_TREETRACE also
// reports the rewrites the parse tree went through, which become CHANGED BY.
// Work is the shell's count of virtual machine steps, since SQLite reports no
// row count.

var sqliteEngine = engine{
	Unit: "VM steps",
	Open: func(s *session) error {
		_, err := run(s.Setup, sqliteBin(s), filepath.Join(s.Dir, "t.sqlite"))
		if err == nil {
			// A build without tree tracing accepts .treetrace and prints nothing.
			out := runCombined(".treetrace 0x1\nSELECT 1;\n", sqliteBin(s), ":memory:")
			s.State = strings.Contains(out, "begin processing")
		}
		return err
	},
	Version: func(s *session) (string, error) {
		out, err := run("", sqliteBin(s), "--version")
		v := firstLine(out)
		if fields := strings.Fields(v); len(fields) > 0 {
			v = fields[0]
		}
		if traced, _ := s.State.(bool); traced {
			v += " (debug build)"
		}
		return v, err
	},
	Explain: sqliteExplain,
	Reads:   sqliteReads,
	Result: func(s *session, query string) ([]string, error) {
		out, err := run(query+";", sqliteBin(s), "-csv", filepath.Join(s.Dir, "t.sqlite"))
		return nonEmptyLines(out), err
	},
}

func sqliteBin(s *session) string { return findBin(s, "sqlite3", "sqlite/sqlite3") }

var (
	sqliteTraceLine = regexp.MustCompile(`^\d+/\d+/[0-9A-Fa-f]+: (.*)$`)
	// sqliteRewrites names the tree-trace messages that report a rewrite.
	sqliteRewrites = []struct {
		pattern *regexp.Regexp
		name    string
	}{
		{regexp.MustCompile(`^After constant propagation:`), "constant propagation"},
		{regexp.MustCompile(`^After flattening:`), "subquery flattening"},
		{regexp.MustCompile(`^After EXISTS-to-JOIN optimization:`), "EXISTS to JOIN"},
		{regexp.MustCompile(`^After WHERE-clause push-down`), "WHERE push-down"},
		{regexp.MustCompile(`^After count-of-view optimization:`), "count-of-view"},
		{regexp.MustCompile(`^Move HAVING terms into WHERE:`), "HAVING to WHERE"},
		{regexp.MustCompile(`^Transform DISTINCT into GROUP BY:`), "DISTINCT to GROUP BY"},
		{regexp.MustCompile(`superfluous ORDER BY`), "drop ORDER BY"},
		{regexp.MustCompile(`^(LEFT|RIGHT|FULL)-JOIN simplifies`), "outer join simplification"},
		{regexp.MustCompile(`^Change unused result columns to NULL`), "unused column removal"},
	}
)

func sqliteExplain(s *session, query string) (plan, error) {
	db := filepath.Join(s.Dir, "t.sqlite")
	out, err := run("EXPLAIN QUERY PLAN "+query+";", sqliteBin(s), db)
	if err != nil {
		return plan{}, err
	}
	var p plan
	for _, line := range nonEmptyLines(out) {
		if line != "QUERY PLAN" {
			p.Lines = append(p.Lines, line)
		}
	}
	if traced, _ := s.State.(bool); traced {
		// The trace goes to standard error.
		trace := runCombined(".treetrace 0x3ffff\nEXPLAIN QUERY PLAN "+query+";\n", sqliteBin(s), db)
		for line := range strings.SplitSeq(trace, "\n") {
			m := sqliteTraceLine.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			for _, r := range sqliteRewrites {
				if r.pattern.MatchString(m[1]) {
					p.ChangedBy = dedupe(p.ChangedBy, r.name)
				}
			}
		}
	}
	return p, nil
}

func sqliteReads(s *session, query string) (int64, error) {
	out, err := run(".stats vmstep\n"+query+";\n", sqliteBin(s), filepath.Join(s.Dir, "t.sqlite"))
	if err != nil {
		return 0, err
	}
	for line := range strings.SplitSeq(out, "\n") {
		if rest, ok := strings.CutPrefix(line, "VM-steps:"); ok {
			return strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
		}
	}
	return 0, errors.New("no VM-steps line in sqlite3 output")
}
