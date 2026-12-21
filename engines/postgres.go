package engines

import (
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// PostgreSQL: a throwaway cluster on a Unix socket in the session directory.
// The plan is EXPLAIN (COSTS OFF); work is, over every table scan, the rows it
// returned plus the rows its filters removed.

var postgresEngine = engine{
	Unit: "rows",
	Open: postgresOpen,
	Version: func(s *session) (string, error) {
		out, err := postgresSQL(s, "SHOW server_version")
		return firstLine(out), err
	},
	Explain: postgresExplain,
	Reads:   postgresReads,
	Result: func(s *session, query string) ([]string, error) {
		out, err := postgresSQL(s, query)
		return nonEmptyLines(out), err
	},
}

// postgresEnv avoids the "postmaster became multithreaded" failure macOS
// gives a server started without a valid locale.
var postgresEnv = []string{"LC_ALL=en_US.UTF-8"}

func postgresOpen(s *session) error {
	bin := findBinDir(s, "postgres", filepath.Join("postgresql", "bin"))
	data := filepath.Join(s.Dir, "pg")
	if _, err := runEnv(postgresEnv, "", filepath.Join(bin, "initdb"), "-D", data, "-A", "trust", "-U", "postgres", "-E", "UTF8", "--no-sync"); err != nil {
		return err
	}
	log := filepath.Join(s.Dir, "pg.log")
	if err := startServer(s, log, postgresEnv, filepath.Join(bin, "postgres"), "-D", data, "-k", s.Dir, "-c", "listen_addresses=", "-c", "fsync=off", "-p", "5432"); err != nil {
		return err
	}
	s.State = bin
	if err := waitUntil(log, func() error { _, err := postgresSQL(s, "SELECT 1"); return err }); err != nil {
		return err
	}
	_, err := psql(s, s.Setup, "-q", "-v", "ON_ERROR_STOP=1")
	return err
}

// psql runs psql against the session's server with stdin and the extra flags.
func psql(s *session, stdin string, extra ...string) (string, error) {
	bin, _ := s.State.(string)
	return run(stdin, filepath.Join(bin, "psql"), append([]string{"-X", "-h", s.Dir, "-p", "5432", "-U", "postgres", "-d", "postgres"}, extra...)...)
}

func postgresSQL(s *session, sql string) (string, error) {
	return psql(s, sql, "-At", "-v", "ON_ERROR_STOP=1")
}

func postgresExplain(s *session, query string) (plan, error) {
	out, err := postgresSQL(s, "EXPLAIN (COSTS OFF) "+query)
	if err != nil {
		return plan{}, err
	}
	p := plan{EmptyKnown: true, Lines: nonEmptyLines(out)}
	for _, line := range p.Lines {
		p.Empty = p.Empty || strings.TrimSpace(line) == "One-Time Filter: false"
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
