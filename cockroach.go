package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// CockroachDB: a single in-memory node. The plan is EXPLAIN (OPT), the
// optimizer's normalized expression; work is the rows decoded from the
// key-value layer.

var cockroachEngine = engine{
	unit: "rows",
	open: cockroachOpen,
	version: func(s *session) (string, error) {
		out, err := run("", cockroachBin(s), "version", "--build-tag")
		return firstLine(out), err
	},
	explain: cockroachExplain,
	reads:   cockroachReads,
	result: func(s *session, query string) ([]string, error) {
		out, err := cockroachSQL(s, query)
		return nonEmptyLines(out), err
	},
}

func cockroachBin(s *session) string {
	return findBin(s, "cockroach", filepath.Join("cockroach", "cockroach"))
}

func cockroachOpen(s *session) error {
	port, err := freePort()
	if err != nil {
		return err
	}
	s.state = fmt.Sprintf("127.0.0.1:%d", port)
	log := filepath.Join(s.dir, "cockroach.log")
	if err := startServer(s, log, nil, cockroachBin(s), "start-single-node", "--insecure",
		"--store=type=mem,size=640MiB", "--listen-addr="+s.state.(string), "--http-addr=127.0.0.1:0",
		"--cache=64MiB", "--max-sql-memory=256MiB", "--log-dir="+filepath.Join(s.dir, "logs")); err != nil {
		return err
	}
	if err := waitUntil(log, func() error { _, err := cockroachSQL(s, "SELECT 1"); return err }); err != nil {
		return err
	}
	_, err = run(s.setup, cockroachBin(s), "sql", "--insecure", "--host="+s.state.(string))
	return err
}

func cockroachSQL(s *session, sql string) (string, error) {
	// Read from stdin, which has no length limit; a statement there needs its semicolon.
	out, err := run(strings.TrimRight(sql, "; \n")+";\n", cockroachBin(s), "sql", "--insecure", "--host="+s.state.(string), "--format=tsv")
	if err != nil {
		return "", err
	}
	// The first line names the result column.
	_, rest, _ := strings.Cut(out, "\n")
	return rest, nil
}

func cockroachExplain(s *session, query string) (plan, error) {
	out, err := cockroachSQL(s, "EXPLAIN (OPT) "+query)
	if err != nil {
		return plan{}, err
	}
	p := plan{emptyKnown: true}
	for _, line := range nonEmptyLines(out) {
		p.lines = append(p.lines, strings.Trim(line, `"`))
	}
	// An empty result is a values node with no rows beneath it.
	nameAt := func(line string) int {
		return strings.IndexFunc(line, func(r rune) bool { return r >= 'a' && r <= 'z' || r == '(' })
	}
	for i, line := range p.lines {
		at := nameAt(line)
		if at < 0 || strings.TrimSpace(line[at:]) != "values" {
			continue
		}
		if i+1 == len(p.lines) || nameAt(p.lines[i+1]) <= at {
			p.empty = true
		}
	}
	return p, nil
}

var cockroachDecoded = regexp.MustCompile(`rows decoded from KV: ([0-9,]+)`)

func cockroachReads(s *session, query string) (int64, error) {
	out, err := cockroachSQL(s, "EXPLAIN ANALYZE "+query)
	if err != nil {
		return 0, err
	}
	if m := cockroachDecoded.FindStringSubmatch(out); m != nil {
		return parseCount(m[1])
	}
	return 0, nil
}
