package main

import (
	"bufio"
	"bytes"
	"embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"delphi/reference"
)

// Running clients and servers.

func run(stdin string, name string, args ...string) (string, error) {
	return runEnv(nil, stdin, name, args...)
}

// runEnv runs a command with extra environment settings and returns its
// standard output, or an error carrying its standard error.
func runEnv(env []string, stdin string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = environ(env)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

// runCombined returns standard output and standard error together, whatever
// the exit status, for clients that report on standard error.
func runCombined(stdin string, name string, args ...string) string {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, _ := cmd.CombinedOutput()
	return string(out)
}

// startServer starts a long-running process, logging to log, and stops it
// when the session closes.
func startServer(s *session, log string, env []string, name string, args ...string) error {
	f, err := os.Create(log)
	if err != nil {
		return err
	}
	cmd := exec.Command(name, args...)
	cmd.Env = environ(env)
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		f.Close()
		return err
	}
	s.onClose(func() {
		cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			cmd.Process.Kill()
			<-done
		}
		f.Close()
	})
	return nil
}

// waitUntil polls ready until it succeeds, for a server starting up. The
// bound only catches a server that never comes up.
func waitUntil(log string, ready func() error) error {
	deadline := time.Now().Add(2 * time.Minute)
	for {
		err := ready()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			tail, _ := os.ReadFile(log)
			if len(tail) > 2000 {
				tail = tail[len(tail)-2000:]
			}
			return fmt.Errorf("server did not start: %w\n%s", err, tail)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// cacheDir holds engines delphi runs from a download rather than PATH.
func cacheDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "delphi")
}

// environ is this process's environment plus env, without AI_AGENT, which
// makes DuckDB 2.0 change its output format.
func environ(env []string) []string {
	return append(slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "AI_AGENT=") }), env...)
}

// findBin returns the variant's build when it names one, else the copy
// pinned under the cache directory, else name on PATH.
func findBin(s *session, name, cached string) string {
	if s.bin != "" {
		return s.bin
	}
	if cached != "" {
		if p := filepath.Join(cacheDir(), cached); exists(p) {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return name
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// findBinDir is findBin for engines that need several programs from one
// directory: the variant names the directory.
func findBinDir(s *session, program, cached string) string {
	if s.bin != "" {
		return s.bin
	}
	if cached != "" && exists(filepath.Join(cacheDir(), cached, program)) {
		return filepath.Join(cacheDir(), cached)
	}
	if p, err := exec.LookPath(program); err == nil {
		return filepath.Dir(p)
	}
	return filepath.Join(cacheDir(), cached)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func nonEmptyLines(s string) []string {
	var out []string
	for line := range strings.SplitSeq(strings.TrimRight(s, "\n"), "\n") {
		// Some clients end CSV lines with \r\n.
		if line = strings.TrimRight(line, " \r"); strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

// DuckDB: the JSON form of EXPLAIN, one line per operator with its details;
// work is the profiler's count of rows scanned.

var duckdbEngine = engine{
	unit: "rows",
	open: func(s *session) error {
		_, err := run(s.setup, duckdbBin(s), filepath.Join(s.dir, "t.duckdb"))
		return err
	},
	version: func(s *session) (string, error) {
		out, err := run("", duckdbBin(s), "--version")
		return firstLine(out), err
	},
	explain: duckdbExplain,
	reads:   duckdbReads,
	result: func(s *session, query string) ([]string, error) {
		out, err := run(query+";", duckdbBin(s), "-csv", "-noheader", filepath.Join(s.dir, "t.duckdb"))
		return nonEmptyLines(out), err
	},
}

func duckdbBin(s *session) string { return findBin(s, "duckdb", "duckdb/duckdb") }

type duckdbNode struct {
	Name      string         `json:"name"`
	Children  []duckdbNode   `json:"children"`
	ExtraInfo map[string]any `json:"extra_info"`
}

// duckdbSkip holds operator details that describe size estimates or column
// lists rather than what the operator does.
var duckdbSkip = map[string]bool{"Estimated Cardinality": true, "Projections": true}

func duckdbExplain(s *session, query string) (plan, error) {
	out, err := run("EXPLAIN (FORMAT json) "+query+";", duckdbBin(s), "-json", filepath.Join(s.dir, "t.duckdb"))
	if err != nil {
		return plan{}, err
	}
	start := strings.Index(out, "[")
	if start < 0 {
		return plan{}, errors.New("no JSON plan in duckdb output")
	}
	var roots []duckdbNode
	if err := json.Unmarshal([]byte(out[start:]), &roots); err != nil {
		return plan{}, err
	}
	p := plan{emptyKnown: true}
	var walk func(n duckdbNode, depth int)
	walk = func(n duckdbNode, depth int) {
		p.empty = p.empty || n.Name == "EMPTY_RESULT"
		line := strings.Repeat("  ", depth) + n.Name
		for _, k := range sortedKeys(n.ExtraInfo) {
			if v := joinAny(n.ExtraInfo[k]); v != "" && !duckdbSkip[k] {
				line += "; " + k + ": " + v
			}
		}
		p.lines = append(p.lines, line)
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	return p, nil
}

func joinAny(v any) string {
	if list, ok := v.([]any); ok {
		parts := make([]string, len(list))
		for i, x := range list {
			parts[i] = fmt.Sprint(x)
		}
		return strings.Join(parts, " AND ")
	}
	return fmt.Sprint(v)
}

func duckdbReads(s *session, query string) (int64, error) {
	out, err := run("EXPLAIN (ANALYZE, FORMAT json) "+query+";", duckdbBin(s), "-json", filepath.Join(s.dir, "t.duckdb"))
	if err != nil {
		return 0, err
	}
	start := strings.Index(out, "{")
	if start < 0 {
		return 0, errors.New("no JSON profile in duckdb output")
	}
	// DuckDB 1.x reports cumulative_rows_scanned at the top; 2.x reports
	// total_rows_scanned under query.
	var profile struct {
		Rows  *int64 `json:"cumulative_rows_scanned"`
		Query struct {
			Rows *int64 `json:"total_rows_scanned"`
		} `json:"query"`
	}
	if err := json.NewDecoder(strings.NewReader(out[start:])).Decode(&profile); err != nil {
		return 0, err
	}
	switch {
	case profile.Rows != nil:
		return *profile.Rows, nil
	case profile.Query.Rows != nil:
		return *profile.Query.Rows, nil
	}
	return 0, errors.New("no rows-scanned count in duckdb profile")
}

// SQLite: EXPLAIN QUERY PLAN shows tables and index ranges, never
// expressions. A build with SQLITE_DEBUG and SQLITE_ENABLE_TREETRACE also
// reports the rewrites the parse tree went through, which become CHANGED BY.
// Work is the shell's count of virtual machine steps, since SQLite reports no
// row count.

var sqliteEngine = engine{
	unit: "VM steps",
	open: func(s *session) error {
		_, err := run(s.setup, sqliteBin(s), filepath.Join(s.dir, "t.sqlite"))
		if err == nil {
			// A build without tree tracing accepts .treetrace and prints nothing.
			out := runCombined(".treetrace 0x1\nSELECT 1;\n", sqliteBin(s), ":memory:")
			s.state = strings.Contains(out, "begin processing")
		}
		return err
	},
	version: func(s *session) (string, error) {
		out, err := run("", sqliteBin(s), "--version")
		v := firstLine(out)
		if fields := strings.Fields(v); len(fields) > 0 {
			v = fields[0]
		}
		if traced, _ := s.state.(bool); traced {
			v += " (debug build)"
		}
		return v, err
	},
	explain: sqliteExplain,
	reads:   sqliteReads,
	result: func(s *session, query string) ([]string, error) {
		out, err := run(query+";", sqliteBin(s), "-csv", filepath.Join(s.dir, "t.sqlite"))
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
	db := filepath.Join(s.dir, "t.sqlite")
	out, err := run("EXPLAIN QUERY PLAN "+query+";", sqliteBin(s), db)
	if err != nil {
		return plan{}, err
	}
	var p plan
	for _, line := range nonEmptyLines(out) {
		if line != "QUERY PLAN" {
			p.lines = append(p.lines, line)
		}
	}
	if traced, _ := s.state.(bool); traced {
		// The trace goes to standard error.
		trace := runCombined(".treetrace 0x3ffff\nEXPLAIN QUERY PLAN "+query+";\n", sqliteBin(s), db)
		for line := range strings.SplitSeq(trace, "\n") {
			m := sqliteTraceLine.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			for _, r := range sqliteRewrites {
				if r.pattern.MatchString(m[1]) {
					p.changedBy = dedupe(p.changedBy, r.name)
				}
			}
		}
	}
	return p, nil
}

func sqliteReads(s *session, query string) (int64, error) {
	out, err := run(".stats vmstep\n"+query+";\n", sqliteBin(s), filepath.Join(s.dir, "t.sqlite"))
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

// DataFusion: EXPLAIN VERBOSE prints the logical plan after every rule, so the
// rules that changed it can be named. Tables live in memory, so each query
// runs the setup again.

var datafusionEngine = engine{
	unit: "rows",
	open: func(*session) error { return nil },
	version: func(s *session) (string, error) {
		out, err := run("", datafusionBin(s), "--version")
		return strings.TrimPrefix(firstLine(out), "datafusion-cli "), err
	},
	explain: datafusionExplain,
	reads:   datafusionReads,
	result: func(s *session, query string) ([]string, error) {
		out, err := datafusionRun(s, query)
		if err != nil {
			return nil, err
		}
		// The first line is the header.
		lines := nonEmptyLines(out)
		if len(lines) == 0 {
			return nil, errors.New("no header in datafusion-cli output")
		}
		return lines[1:], nil
	},
}

func datafusionBin(s *session) string { return findBin(s, "datafusion-cli", "") }

func datafusionRun(s *session, statement string) (string, error) {
	file := filepath.Join(s.dir, "query.sql")
	if err := os.WriteFile(file, []byte(s.setup+"\n"+statement+";\n"), 0o644); err != nil {
		return "", err
	}
	return run("", datafusionBin(s), "-q", "--format", "csv", "-f", file)
}

func datafusionExplain(s *session, query string) (plan, error) {
	out, err := datafusionRun(s, "EXPLAIN VERBOSE "+query)
	if err != nil {
		return plan{}, err
	}
	start := strings.Index(out, "plan_type,plan\n")
	if start < 0 {
		return plan{}, errors.New("no plan in datafusion-cli output")
	}
	records, err := csv.NewReader(strings.NewReader(out[start:])).ReadAll()
	if err != nil {
		return plan{}, err
	}
	p := plan{emptyKnown: true}
	last, analyzed := "", false
	for _, r := range records[1:] {
		kind, text := r[0], r[1]
		switch {
		case kind == "analyzed_logical_plan":
			analyzed, last = true, text
		case kind == "logical_plan":
			p.lines = strings.Split(strings.TrimRight(text, "\n"), "\n")
			p.empty = strings.Contains(text, "EmptyRelation")
		case analyzed && strings.HasPrefix(kind, "logical_plan after ") && text != "SAME TEXT AS ABOVE" && text != last:
			p.changedBy = dedupe(p.changedBy, strings.TrimPrefix(kind, "logical_plan after "))
			last = text
		}
	}
	return p, nil
}

var (
	datafusionSelectivity = regexp.MustCompile(`selectivity=\S+ \(([^/]+)/([^)]+)\)`)
	datafusionScanRows    = regexp.MustCompile(`metrics=\[output_rows=([0-9]+)`)
)

// datafusionReads counts rows leaving the scans, from EXPLAIN ANALYZE. An
// in-memory scan reports no metrics, so its rows are the inputs of the
// filters above it.
func datafusionReads(s *session, query string) (int64, error) {
	out, err := datafusionRun(s, "EXPLAIN ANALYZE "+query)
	if err != nil {
		return 0, err
	}
	var scanned, filtered int64
	scans, scansCounted := 0, 0
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, "DataSourceExec") {
			scans++
			if m := datafusionScanRows.FindStringSubmatch(line); m != nil {
				n, _ := strconv.ParseInt(m[1], 10, 64)
				scanned += n
				scansCounted++
			}
		}
		if m := datafusionSelectivity.FindStringSubmatch(line); m != nil && strings.Contains(line, "FilterExec") {
			n, err := parseCount(m[2])
			if err != nil {
				return 0, err
			}
			filtered += n
		}
	}
	switch {
	case scans == 0:
		return 0, nil
	case scansCounted == scans:
		return scanned, nil
	case scansCounted == 0 && filtered > 0:
		return filtered, nil
	default:
		return 0, errors.New("datafusion reported no row count for a scan")
	}
}

// ClickHouse runs as clickhouse local on a data directory. EXPLAIN QUERY TREE
// can stop after any number of its analyzer passes, so the passes that changed
// the query can be named. The plan is the query after every pass, then the
// read plan with the granules each index kept. Work is the SelectedRows
// profile event.

var clickhouseEngine = engine{
	unit: "rows",
	open: clickhouseOpen,
	version: func(s *session) (string, error) {
		out, err := clickhouseRun(s, "SELECT version()")
		return firstLine(out), err
	},
	explain: clickhouseExplain,
	reads:   clickhouseReads,
	result: func(s *session, query string) ([]string, error) {
		out, err := clickhouseRun(s, query+" FORMAT CSV")
		return nonEmptyLines(out), err
	},
}

func clickhouseBin(s *session) string { return findBin(s, "clickhouse", "") }

func clickhouseRun(s *session, sql string) (string, error) {
	return run(sql, clickhouseBin(s), "local", "--path", filepath.Join(s.dir, "ch"), "--multiquery")
}

var (
	clickhousePassCount = regexp.MustCompile(`There are only (\d+) passes`)
	clickhousePassName  = regexp.MustCompile(`^Pass (\d+) (\S+) - `)
	// clickhouseNoise is what the first analyzer pass adds to every query
	// without changing what it means: qualified names, aliases, and count()
	// for count(*).
	clickhouseNoise = regexp.MustCompile("__table\\d+\\.|default\\.| AS __table\\d+| AS `[^`]*`|\\*\\)")
	// clickhousePlanLines are the read-plan lines that say what is read.
	clickhousePlanLines  = regexp.MustCompile(`Filter|ReadFromMergeTree|ReadNothing|Condition:|Granules:|^\s*(PrimaryKey|Skip)$|Name:`)
	clickhouseNoGranules = regexp.MustCompile(`Granules: 0/`)
)

func clickhouseOpen(s *session) error {
	if _, err := clickhouseRun(s, s.setup); err != nil {
		return err
	}
	out := runCombined("EXPLAIN QUERY TREE dump_passes = 1, passes = 100000 SELECT 1", clickhouseBin(s), "local")
	m := clickhousePassCount.FindStringSubmatch(out)
	if m == nil {
		return errors.New("clickhouse: cannot count analyzer passes: " + firstLine(out))
	}
	out, err := run(fmt.Sprintf("EXPLAIN QUERY TREE dump_passes = 1, passes = %s SELECT 1", m[1]), clickhouseBin(s), "local")
	if err != nil {
		return err
	}
	var passes []string
	for line := range strings.SplitSeq(out, "\n") {
		if m := clickhousePassName.FindStringSubmatch(line); m != nil {
			passes = append(passes, m[2])
		}
	}
	s.state = passes
	return nil
}

func clickhouseNormalize(query string) string {
	return clickhouseNoise.ReplaceAllStringFunc(query, func(m string) string {
		if m == "*)" {
			return ")"
		}
		return ""
	})
}

func clickhouseExplain(s *session, query string) (plan, error) {
	passes, _ := s.state.([]string)
	var b strings.Builder
	for k := 0; k <= len(passes); k++ {
		fmt.Fprintf(&b, "SELECT '@@pass %d';\nEXPLAIN QUERY TREE dump_tree = 0, dump_ast = 1, passes = %d %s;\n", k, k, query)
	}
	fmt.Fprintf(&b, "SELECT '@@plan';\nEXPLAIN indexes = 1 %s;\n", query)
	out, err := clickhouseRun(s, b.String())
	if err != nil {
		return plan{}, err
	}
	sections := map[string]string{}
	var key string
	var text strings.Builder
	for line := range strings.SplitSeq(out, "\n") {
		if name, ok := strings.CutPrefix(line, "@@"); ok {
			if key != "" {
				sections[key] = text.String()
			}
			key = name
			text.Reset()
			continue
		}
		text.WriteString(line + "\n")
	}
	sections[key] = text.String()

	p := plan{emptyKnown: true}
	previous := clickhouseNormalize(sections["pass 0"])
	for k, name := range passes {
		current := clickhouseNormalize(sections[fmt.Sprintf("pass %d", k+1)])
		if current != previous {
			p.changedBy = dedupe(p.changedBy, name)
		}
		previous = current
	}
	for _, line := range nonEmptyLines(clickhouseNormalize(sections[fmt.Sprintf("pass %d", len(passes))])) {
		p.lines = append(p.lines, line)
		if t := strings.TrimSpace(line); t == "WHERE 0" || t == "WHERE false" {
			p.empty = true
		}
	}
	for _, line := range nonEmptyLines(sections["plan"]) {
		if !clickhousePlanLines.MatchString(line) {
			continue
		}
		p.lines = append(p.lines, line)
		if strings.Contains(line, "ReadNothing") || clickhouseNoGranules.MatchString(line) {
			p.empty = true
		}
	}
	return p, nil
}

var clickhouseSelectedRows = regexp.MustCompile(`SelectedRows: (\d+)`)

func clickhouseReads(s *session, query string) (int64, error) {
	out := runCombined(query+" FORMAT Null", clickhouseBin(s), "local", "--path", filepath.Join(s.dir, "ch"),
		"--print-profile-events", "--profile-events-delay-ms=-1")
	if strings.Contains(out, "DB::Exception") {
		return 0, errors.New(firstLine(out))
	}
	var total int64
	for _, m := range clickhouseSelectedRows.FindAllStringSubmatch(out, -1) {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		total += n
	}
	return total, nil
}

// PostgreSQL: a throwaway cluster on a Unix socket in the session directory.
// The plan is EXPLAIN (COSTS OFF); work is, over every table scan, the rows it
// returned plus the rows its filters removed.

var postgresEngine = engine{
	unit: "rows",
	open: postgresOpen,
	version: func(s *session) (string, error) {
		out, err := postgresSQL(s, "SHOW server_version")
		return firstLine(out), err
	},
	explain: postgresExplain,
	reads:   postgresReads,
	result: func(s *session, query string) ([]string, error) {
		out, err := postgresSQL(s, query)
		return nonEmptyLines(out), err
	},
}

// postgresEnv avoids the "postmaster became multithreaded" failure macOS
// gives a server started without a valid locale.
var postgresEnv = []string{"LC_ALL=en_US.UTF-8"}

func postgresOpen(s *session) error {
	bin := findBinDir(s, "postgres", filepath.Join("postgresql", "bin"))
	data := filepath.Join(s.dir, "pg")
	if _, err := runEnv(postgresEnv, "", filepath.Join(bin, "initdb"), "-D", data, "-A", "trust", "-U", "postgres", "-E", "UTF8", "--no-sync"); err != nil {
		return err
	}
	log := filepath.Join(s.dir, "pg.log")
	if err := startServer(s, log, postgresEnv, filepath.Join(bin, "postgres"), "-D", data, "-k", s.dir, "-c", "listen_addresses=", "-c", "fsync=off", "-p", "5432"); err != nil {
		return err
	}
	s.state = bin
	if err := waitUntil(log, func() error { _, err := postgresSQL(s, "SELECT 1"); return err }); err != nil {
		return err
	}
	_, err := psql(s, s.setup, "-q", "-v", "ON_ERROR_STOP=1")
	return err
}

// psql runs psql against the session's server with stdin and the extra flags.
func psql(s *session, stdin string, extra ...string) (string, error) {
	bin, _ := s.state.(string)
	return run(stdin, filepath.Join(bin, "psql"), append([]string{"-X", "-h", s.dir, "-p", "5432", "-U", "postgres", "-d", "postgres"}, extra...)...)
}

func postgresSQL(s *session, sql string) (string, error) {
	return psql(s, sql, "-At", "-v", "ON_ERROR_STOP=1")
}

func postgresExplain(s *session, query string) (plan, error) {
	out, err := postgresSQL(s, "EXPLAIN (COSTS OFF) "+query)
	if err != nil {
		return plan{}, err
	}
	p := plan{emptyKnown: true, lines: nonEmptyLines(out)}
	for _, line := range p.lines {
		p.empty = p.empty || strings.TrimSpace(line) == "One-Time Filter: false"
	}
	return p, nil
}

var (
	postgresActualRows = regexp.MustCompile(`\(actual rows=([0-9.]+) loops=([0-9]+)\)`)
	postgresRemoved    = regexp.MustCompile(`^Rows Removed by (?:Filter|Index Recheck): ([0-9.]+)$`)
)

// postgresReads is, over every table scan, the rows it returned plus the rows
// its own filters removed, from EXPLAIN ANALYZE. Both are printed per loop.
func postgresReads(s *session, query string) (int64, error) {
	out, err := postgresSQL(s, "EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF, SUMMARY OFF, BUFFERS OFF) "+query)
	if err != nil {
		return 0, err
	}
	var total, loops float64
	inScan := false
	for i, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if i == 0 || strings.HasPrefix(trimmed, "->") {
			// A bitmap index scan's rows reach the bitmap heap scan above it,
			// which counts them, so counting both would double them.
			inScan = strings.Contains(trimmed, "Scan") && !strings.Contains(trimmed, "Bitmap Index Scan")
			if m := postgresActualRows.FindStringSubmatch(trimmed); inScan && m != nil {
				rows, _ := strconv.ParseFloat(m[1], 64)
				loops, _ = strconv.ParseFloat(m[2], 64)
				total += rows * loops
			}
			continue
		}
		if m := postgresRemoved.FindStringSubmatch(trimmed); inScan && m != nil {
			n, _ := strconv.ParseFloat(m[1], 64)
			total += n * loops
		}
	}
	return int64(math.Round(total)), nil
}

// MySQL and MariaDB: a throwaway server on a Unix socket. The optimizer trace
// records the WHERE clause after each condition-processing step, so the steps
// that changed it become CHANGED BY.

var mysqlEngine = engine{
	unit: "rows",
	open: mysqlOpen,
	version: func(s *session) (string, error) {
		out, err := mysqlSQL(s, "SELECT version()")
		return firstLine(out), err
	},
	explain: mysqlExplain,
	reads:   mysqlReads,
	result:  mysqlResult,
}

func mysqlResult(s *session, query string) ([]string, error) {
	out, err := mysqlSQL(s, query)
	return nonEmptyLines(out), err
}

func mysqlOpen(s *session) error {
	bin := findBinDir(s, "mysqld", filepath.Join("mysql", "bin"))
	data, socket, log := filepath.Join(s.dir, "data"), filepath.Join(s.dir, "sock"), filepath.Join(s.dir, "err.log")
	if _, err := run("", filepath.Join(bin, "mysqld"), "--no-defaults", "--initialize-insecure", "--datadir="+data, "--log-error="+log); err != nil {
		return err
	}
	if err := startServer(s, log, nil, filepath.Join(bin, "mysqld"), "--no-defaults", "--datadir="+data, "--socket="+socket,
		"--skip-networking", "--mysqlx=OFF", "--log-error="+log, "--pid-file="+filepath.Join(s.dir, "pid")); err != nil {
		return err
	}
	// The session state is the path of the client.
	s.state = filepath.Join(bin, "mysql")
	return mysqlFamilySetup(s, log)
}

func mysqlFamilySetup(s *session, log string) error {
	client := s.state.(string)
	socket := filepath.Join(s.dir, "sock")
	if err := waitUntil(log, func() error {
		_, err := run("CREATE DATABASE IF NOT EXISTS p", client, "-uroot", "-S", socket)
		return err
	}); err != nil {
		return err
	}
	_, err := run(s.setup, client, "-uroot", "-S", socket, "p")
	return err
}

func mysqlSQL(s *session, sql string) (string, error) {
	return run(sql, s.state.(string), "-uroot", "-S", filepath.Join(s.dir, "sock"), "-r", "-N", "-B", "p")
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
	p := plan{emptyKnown: true}
	for _, line := range lines[:len(lines)-1] {
		line = mysqlCost.ReplaceAllString(line, "")
		p.lines = append(p.lines, line)
		p.empty = p.empty || strings.Contains(line, "Impossible WHERE") || strings.Contains(line, "Zero rows") ||
			strings.Contains(line, "Zero input rows")
	}
	p.changedBy = mysqlTraceSteps(lines[len(lines)-1])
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

var mariadbEngine = engine{
	unit: "rows",
	open: mariadbOpen,
	version: func(s *session) (string, error) {
		out, err := mysqlSQL(s, "SELECT version()")
		return firstLine(out), err
	},
	explain: mariadbExplain,
	reads:   mariadbReads,
	result:  mysqlResult,
}

func mariadbOpen(s *session) error {
	bin := findBinDir(s, "mariadbd", filepath.Join("mariadb", "bin"))
	base := filepath.Dir(bin)
	data, socket, log := filepath.Join(s.dir, "data"), filepath.Join(s.dir, "sock"), filepath.Join(s.dir, "err.log")
	if _, err := run("", filepath.Join(base, "scripts", "mariadb-install-db"), "--no-defaults", "--basedir="+base,
		"--datadir="+data, "--auth-root-authentication-method=normal"); err != nil {
		return err
	}
	if err := startServer(s, log, nil, filepath.Join(bin, "mariadbd"), "--no-defaults", "--basedir="+base, "--datadir="+data,
		"--socket="+socket, "--skip-networking", "--log-error="+log, "--pid-file="+filepath.Join(s.dir, "pid")); err != nil {
		return err
	}
	s.state = filepath.Join(bin, "mariadb")
	return mysqlFamilySetup(s, log)
}

// mariadbExplain prints the tabular EXPLAIN, one line per table, and the
// WHERE clause as the optimizer rewrote it, from EXPLAIN EXTENDED's note.
func mariadbExplain(s *session, query string) (plan, error) {
	out, err := mysqlSQL(s, "SET optimizer_trace = 'enabled=on';\nEXPLAIN EXTENDED "+query+";\nSHOW WARNINGS;\n"+mysqlTraceQuery)
	if err != nil {
		return plan{}, err
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) == 0 {
		return plan{}, errors.New("no plan in mariadb output")
	}
	p := plan{emptyKnown: true}
	for _, line := range lines[:len(lines)-1] {
		f := strings.Split(line, "\t")
		switch {
		case len(f) == 3 && f[0] == "Note":
			text := f[2]
			if i := strings.LastIndex(text, " where "); i >= 0 {
				text = "rewritten WHERE: " + text[i+len(" where "):]
			}
			p.lines = append(p.lines, text)
			p.empty = p.empty || strings.HasSuffix(f[2], " where 0")
		case len(f) >= 11:
			p.lines = append(p.lines, fmt.Sprintf("table %s: type %s, key %s, rows %s; %s", f[2], f[3], f[5], f[8], f[10]))
			p.empty = p.empty || strings.Contains(f[10], "Impossible WHERE")
		}
	}
	p.changedBy = mysqlTraceSteps(lines[len(lines)-1])
	return p, nil
}

// mariadbReads sums r_rows times r_loops over every table in ANALYZE's JSON.
// A table the optimizer read while planning (access type const) has no r_rows,
// so it counts as no rows.
func mariadbReads(s *session, query string) (int64, error) {
	out, err := mysqlSQL(s, "ANALYZE FORMAT=JSON "+query)
	if err != nil {
		return 0, err
	}
	var doc any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return 0, err
	}
	var total float64
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if _, ok := v["table_name"]; ok {
				rows, _ := v["r_rows"].(float64)
				loops, _ := v["r_loops"].(float64)
				total += rows * loops
			}
			for _, c := range v {
				walk(c)
			}
		case []any:
			for _, c := range v {
				walk(c)
			}
		}
	}
	walk(doc)
	return int64(math.Round(total)), nil
}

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

// Calcite is a library, so a small Java driver (calcite/) plans and runs each
// query in one long-running process with in-memory tables. It has no storage
// of its own, so it reports no work.

var calciteEngine = engine{
	unit:    "rows",
	open:    calciteOpen,
	version: calciteVersion,
	explain: calciteExplain,
}

// calciteHome holds calcite-classes, the compiled driver, and calcite-lib,
// Calcite's jars; calcite/build.sh fills both.
func calciteHome(s *session) string {
	if s.bin != "" {
		return s.bin
	}
	return cacheDir()
}

func calciteOpen(s *session) error {
	home := calciteHome(s)
	classes := filepath.Join(home, "calcite-classes")
	if _, err := os.Stat(filepath.Join(classes, "delphi", "Driver.class")); err != nil {
		return errors.New("calcite driver not built: run calcite/build.sh")
	}
	return startDriver(s, exec.Command("java", "-cp", classes+string(os.PathListSeparator)+filepath.Join(home, "calcite-lib", "*"), "delphi.Driver"))
}

func calciteVersion(s *session) (string, error) {
	jars, _ := filepath.Glob(filepath.Join(calciteHome(s), "calcite-lib", "calcite-core-*.jar"))
	if len(jars) == 0 {
		return "", errors.New("no calcite-core jar")
	}
	return strings.TrimSuffix(strings.TrimPrefix(filepath.Base(jars[0]), "calcite-core-"), ".jar"), nil
}

func calciteExplain(s *session, query string) (plan, error) {
	return s.state.(*driver).explain(query, func(line string) bool { return strings.HasSuffix(line, "Values; rows: 0") })
}

// A driver is a long-running helper process that reads the setup, then one
// query per line, and answers each with the plan followed by sections:
// @@RULES, @@ROWS, @@READ (the work, when counted), @@EMPTY (the engine
// proved the result empty), and @@END, or @@ERROR and @@END.
type driver struct {
	in  io.WriteCloser
	out *bufio.Reader
}

func startDriver(s *session, cmd *exec.Cmd) error {
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	s.onClose(func() { in.Close(); cmd.Wait() })
	s.state = &driver{in: in, out: bufio.NewReader(out)}
	_, err = io.WriteString(in, s.setup+"\n@@QUERIES\n")
	return err
}

// explain sends one query; emptyLine reports whether a plan line shows an
// empty result, for a driver that does not say so itself.
func (d *driver) explain(query string, emptyLine func(string) bool) (plan, error) {
	if _, err := io.WriteString(d.in, strings.ReplaceAll(query, "\n", " ")+"\n"); err != nil {
		return plan{}, err
	}
	p := plan{emptyKnown: true}
	section := "plan"
	for {
		line, err := d.out.ReadString('\n')
		if err != nil {
			return plan{}, fmt.Errorf("driver: %w", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case line == "@@END":
			return p, nil
		case line == "@@EMPTY":
			p.empty = true
		case line == "@@RULES" || line == "@@ROWS" || line == "@@READ":
			section = line
			p.hasRows = p.hasRows || line == "@@ROWS"
		case strings.HasPrefix(line, "@@ERROR "):
			for {
				if l, err := d.out.ReadString('\n'); err != nil || l == "@@END\n" {
					break
				}
			}
			return plan{}, errors.New(strings.TrimPrefix(line, "@@ERROR "))
		case section == "@@RULES":
			p.changedBy = dedupe(p.changedBy, line)
		case section == "@@ROWS":
			p.rows = append(p.rows, line)
		case section == "@@READ":
			if p.work, err = strconv.ParseInt(line, 10, 64); err != nil {
				return plan{}, fmt.Errorf("driver: work %q: %w", line, err)
			}
			p.hasWork = true
		default:
			p.lines = append(p.lines, line)
			p.empty = p.empty || (emptyLine != nil && emptyLine(line))
		}
	}
}

// Hyper, MongoDB, and Elasticsearch run through python/driver.py, in the
// virtual environment that python/pyproject.toml describes. MongoDB and
// Elasticsearch run as servers in the session directory.

//go:embed python/driver.py python/reference.py python/oracle.py
var pythonFiles embed.FS

func pythonDriver(s *session, name, endpoint string) error {
	for _, f := range []string{"driver.py", "reference.py", "oracle.py"} {
		data, err := pythonFiles.ReadFile("python/" + f)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(s.dir, f), data, 0o644); err != nil {
			return err
		}
	}
	script := filepath.Join(s.dir, "driver.py")
	python := filepath.Join(cacheDir(), "venv", "bin", "python")
	return startDriver(s, exec.Command(python, "-I", script, name, endpoint, s.dir))
}

var hyperEngine = engine{
	unit:    "rows",
	open:    func(s *session) error { return pythonDriver(s, "hyper", "") },
	version: pythonPackageVersion("tableauhyperapi"),
	explain: func(s *session, q string) (plan, error) { return s.state.(*driver).explain(q, nil) },
}

func pythonPackageVersion(pkg string) func(s *session) (string, error) {
	return func(s *session) (string, error) {
		out, err := run("", filepath.Join(cacheDir(), "venv", "bin", "python"), "-I", "-c",
			"import importlib.metadata as m; print(m.version('"+pkg+"'))")
		return strings.TrimSpace(out), err
	}
}

var mongoEngine = engine{
	unit: "docs",
	open: func(s *session) error {
		port, err := freePort()
		if err != nil {
			return err
		}
		data := filepath.Join(s.dir, "mongo")
		if err := os.MkdirAll(data, 0o755); err != nil {
			return err
		}
		log := filepath.Join(s.dir, "mongod.log")
		if err := startServer(s, log, nil, mongoBin(s), "--dbpath", data, "--bind_ip", "127.0.0.1",
			"--port", strconv.Itoa(port), "--unixSocketPrefix", s.dir, "--wiredTigerCacheSizeGB", "0.25"); err != nil {
			return err
		}
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		if err := waitUntil(log, func() error {
			c, err := net.Dial("tcp", addr)
			if err == nil {
				c.Close()
			}
			return err
		}); err != nil {
			return err
		}
		return pythonDriver(s, "mongodb", "mongodb://"+addr)
	},
	version: func(s *session) (string, error) {
		out, err := run("", mongoBin(s), "--version")
		line, _, _ := strings.Cut(out, "\n")
		return strings.TrimPrefix(line, "db version v"), err
	},
	explain: func(s *session, q string) (plan, error) { return s.state.(*driver).explain(q, nil) },
}

func mongoBin(s *session) string { return findBin(s, "mongod", "mongodb/bin/mongod") }

var elasticEngine = engine{
	unit: "docs",
	open: func(s *session) error {
		port, err := freePort()
		if err != nil {
			return err
		}
		transport, err := freePort()
		if err != nil {
			return err
		}
		log := filepath.Join(s.dir, "elasticsearch.log")
		if err := startServer(s, log, []string{"ES_JAVA_OPTS=-Xms512m -Xmx512m"}, elasticBin(s),
			"-E", "discovery.type=single-node", "-E", "xpack.security.enabled=false", "-E", "xpack.ml.enabled=false",
			"-E", "ingest.geoip.downloader.enabled=false", "-E", "http.host=127.0.0.1", "-E", "http.port="+strconv.Itoa(port),
			"-E", "transport.port="+strconv.Itoa(transport), "-E", "path.data="+filepath.Join(s.dir, "es-data"),
			"-E", "path.logs="+filepath.Join(s.dir, "es-logs"), "-E", "cluster.name=delphi"); err != nil {
			return err
		}
		url := fmt.Sprintf("http://127.0.0.1:%d", port)
		if err := waitUntil(log, func() error {
			r, err := http.Get(url + "/_cluster/health?wait_for_status=yellow&timeout=1s")
			if err != nil {
				return err
			}
			r.Body.Close()
			if r.StatusCode != 200 {
				return fmt.Errorf("status %d", r.StatusCode)
			}
			return nil
		}); err != nil {
			return err
		}
		return pythonDriver(s, "elasticsearch", url)
	},
	version: func(s *session) (string, error) {
		out, err := runEnv([]string{"ES_JAVA_OPTS=-Xms64m -Xmx64m"}, "", elasticBin(s), "--version")
		f := strings.Fields(strings.ReplaceAll(out, ",", " "))
		for i, w := range f {
			if w == "Version:" && i+1 < len(f) {
				return f[i+1], err
			}
		}
		return strings.TrimSpace(out), err
	},
	explain: func(s *session, q string) (plan, error) { return s.state.(*driver).explain(q, nil) },
}

func elasticBin(s *session) string {
	return findBin(s, "elasticsearch", "elasticsearch/bin/elasticsearch")
}

// The reference engines decide each predicate without data, so they have no
// result: "online" runs the short procedures of python/reference.py and
// counts theory checks, and "z3" asks Z3, the oracle for what is decidable.

func referenceEngine(mode string) engine {
	return engine{
		unit:    "checks",
		open:    func(s *session) error { return pythonDriver(s, "reference", mode) },
		version: pythonPackageVersion(map[string]string{"online": "sqlglot", "z3": "z3-solver"}[mode]),
		explain: func(s *session, q string) (plan, error) { return s.state.(*driver).explain(q, nil) },
	}
}

// "online-go" is online's procedures ported to Go in reference/: the driver
// parses each predicate into reference.py's literal tree, and the port
// decides it in a fixed arena, allocating nothing per query. It reports what
// online reports, theory checks included.

type goReference struct {
	d   *driver
	ref *reference.Reference
}

// loadGo parses query in the Python driver and loads the literal tree it
// prints into the session's Reference.
func loadGo(s *session, query string) (*reference.Reference, error) {
	g := s.state.(*goReference)
	p, err := g.d.explain(query, nil)
	if err != nil {
		return nil, err
	}
	if len(p.lines) != 1 {
		return nil, fmt.Errorf("driver: want one tree line, got %d", len(p.lines))
	}
	t, err := reference.ParseTree([]byte(p.lines[0]))
	if err != nil {
		return nil, err
	}
	return g.ref, g.ref.Load(t)
}

var onlineGoEngine = engine{
	unit: "checks",
	open: func(s *session) error {
		if err := pythonDriver(s, "reference", "tree"); err != nil {
			return err
		}
		s.state = &goReference{d: s.state.(*driver), ref: reference.New(reference.Budget)}
		return nil
	},
	version: func(s *session) (string, error) {
		v, err := pythonPackageVersion("sqlglot")(s)
		return v + ", " + runtime.Version(), err
	},
	explain: func(s *session, q string) (plan, error) {
		ref, err := loadGo(s, q)
		if err != nil {
			return plan{}, err
		}
		res := ref.Online()
		out := plan{lines: reference.Lines(res), emptyKnown: true, empty: res.Verdict == reference.Unsatisfiable}
		for _, n := range res.Used {
			out.changedBy = append(out.changedBy, n.String())
		}
		if len(res.Used) > 0 {
			out.work, out.hasWork = res.Checks, true
		}
		return out, nil
	},
}
