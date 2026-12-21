package engines

import (
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// MySQL and MariaDB: a throwaway server on a Unix socket. The optimizer trace
// records the WHERE clause after each condition-processing step, so the steps
// that changed it become CHANGED BY.

var mysqlEngine = engine{
	Unit: "rows",
	Open: mysqlOpen,
	Version: func(s *session) (string, error) {
		out, err := mysqlSQL(s, "SELECT version()")
		return firstLine(out), err
	},
	Explain: mysqlExplain,
	Reads:   mysqlReads,
	Result:  mysqlResult,
}

func mysqlResult(s *session, query string) ([]string, error) {
	out, err := mysqlSQL(s, query)
	return nonEmptyLines(out), err
}

func mysqlOpen(s *session) error {
	bin := findBinDir(s, "mysqld", filepath.Join("mysql", "bin"))
	data, socket, log := filepath.Join(s.Dir, "data"), filepath.Join(s.Dir, "sock"), filepath.Join(s.Dir, "err.log")
	if _, err := run("", filepath.Join(bin, "mysqld"), "--no-defaults", "--initialize-insecure", "--datadir="+data, "--log-error="+log); err != nil {
		return err
	}
	if err := startServer(s, log, nil, filepath.Join(bin, "mysqld"), "--no-defaults", "--datadir="+data, "--socket="+socket,
		"--skip-networking", "--mysqlx=OFF", "--log-error="+log, "--pid-file="+filepath.Join(s.Dir, "pid")); err != nil {
		return err
	}
	// The session state is the path of the client.
	s.State = filepath.Join(bin, "mysql")
	return mysqlFamilySetup(s, log)
}

func mysqlFamilySetup(s *session, log string) error {
	client := s.State.(string)
	socket := filepath.Join(s.Dir, "sock")
	if err := waitUntil(log, func() error {
		_, err := run("CREATE DATABASE IF NOT EXISTS p", client, "-uroot", "-S", socket)
		return err
	}); err != nil {
		return err
	}
	_, err := run(s.Setup, client, "-uroot", "-S", socket, "p")
	return err
}

func mysqlSQL(s *session, sql string) (string, error) {
	return run(sql, s.State.(string), "-uroot", "-S", filepath.Join(s.Dir, "sock"), "-r", "-N", "-B", "p")
}

var mysqlCost = regexp.MustCompile(`  \(cost=[^)]*\)|  \(rows=[^)]*\)`)

func mysqlExplain(s *session, query string) (plan, error) {
	out, err := mysqlSQL(s, "SET optimizer_trace = 'enabled=on';\nEXPLAIN FORMAT=TREE "+query+";\n"+mysqlTraceQuery)
	if err != nil {
		return plan{}, err
	}
	lines := nonEmptyLines(out)
	if len(lines) == 0 {
		return plan{}, errors.New("no plan in mysql output")
	}
	p := plan{EmptyKnown: true}
	for _, line := range lines[:len(lines)-1] {
		line = mysqlCost.ReplaceAllString(line, "")
		p.Lines = append(p.Lines, line)
		p.Empty = p.Empty || strings.Contains(line, "Impossible WHERE") || strings.Contains(line, "Zero rows") ||
			strings.Contains(line, "Zero input rows")
	}
	p.ChangedBy = mysqlTraceSteps(lines[len(lines)-1])
	return p, nil
}

const mysqlTraceQuery = "SELECT JSON_EXTRACT(trace, '$**.condition_processing') FROM information_schema.optimizer_trace;\n"

var (
	mysqlMultipleEqual = regexp.MustCompile(`multiple equal\(([^,()]+), ([^,()]+)\)`)
	mysqlPunctuation   = regexp.MustCompile("[`()\\s]")
)

// mysqlTraceSteps names the condition-processing steps whose result differs
// from the condition before them. A two-term "multiple equal(a, b)" is how the
// trace writes b = a, so it does not count as a change.
func mysqlTraceSteps(traceJSON string) []string {
	var groups []struct {
		Original string `json:"original_condition"`
		Steps    []struct {
			Transformation string `json:"transformation"`
			Result         string `json:"resulting_condition"`
		} `json:"steps"`
	}
	if json.Unmarshal([]byte(traceJSON), &groups) != nil {
		return nil
	}
	normalize := func(c string) string {
		return mysqlPunctuation.ReplaceAllString(mysqlMultipleEqual.ReplaceAllString(c, "$2=$1"), "")
	}
	var out []string
	for _, g := range groups {
		previous := normalize(g.Original)
		for _, step := range g.Steps {
			if current := normalize(step.Result); current != previous {
				out = dedupe(out, step.Transformation)
				previous = current
			}
		}
	}
	return out
}

var (
	mysqlActual = regexp.MustCompile(`\(actual time=\S+ rows=([0-9.e+]+) loops=([0-9]+)\)`)
	// mysqlTableAccess matches the leaves that read a table, as opposed to
	// ones such as "Zero input rows" that stand in for one.
	mysqlTableAccess = regexp.MustCompile(`(?i)(scan|lookup) on |Constant row from `)
)

// mysqlReads sums rows times loops over the leaves of EXPLAIN ANALYZE's tree
// that read a table: its scans and lookups. A table the optimizer read while
// planning, which MySQL shows as "Rows fetched before execution", counts as
// no rows.
func mysqlReads(s *session, query string) (int64, error) {
	out, err := mysqlSQL(s, "EXPLAIN ANALYZE "+query)
	if err != nil {
		return 0, err
	}
	var nodes []string
	for _, line := range nonEmptyLines(out) {
		if strings.HasPrefix(strings.TrimSpace(line), "->") {
			nodes = append(nodes, line)
		}
	}
	depth := func(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }
	var total float64
	for i, node := range nodes {
		if i+1 < len(nodes) && depth(nodes[i+1]) > depth(node) {
			continue
		}
		if m := mysqlActual.FindStringSubmatch(node); m != nil && mysqlTableAccess.MatchString(node) {
			rows, _ := strconv.ParseFloat(m[1], 64)
			loops, _ := strconv.ParseFloat(m[2], 64)
			total += rows * loops
		}
	}
	return int64(math.Round(total)), nil
}
