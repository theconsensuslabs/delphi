package engines

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
)

// MariaDB shares MySQL's client, optimizer trace, and results in mysql.go.

var mariadbEngine = engine{
	Unit: "rows",
	Open: mariadbOpen,
	Version: func(s *session) (string, error) {
		out, err := mysqlSQL(s, "SELECT version()")
		return firstLine(out), err
	},
	Explain: mariadbExplain,
	Reads:   mariadbReads,
	Result:  mysqlResult,
}

func mariadbOpen(s *session) error {
	bin := findBinDir(s, "mariadbd", filepath.Join("mariadb", "bin"))
	base := filepath.Dir(bin)
	data, socket, log := filepath.Join(s.Dir, "data"), filepath.Join(s.Dir, "sock"), filepath.Join(s.Dir, "err.log")
	if _, err := run("", filepath.Join(base, "scripts", "mariadb-install-db"), "--no-defaults", "--basedir="+base,
		"--datadir="+data, "--auth-root-authentication-method=normal"); err != nil {
		return err
	}
	if err := startServer(s, log, nil, filepath.Join(bin, "mariadbd"), "--no-defaults", "--basedir="+base, "--datadir="+data,
		"--socket="+socket, "--skip-networking", "--log-error="+log, "--pid-file="+filepath.Join(s.Dir, "pid")); err != nil {
		return err
	}
	s.State = filepath.Join(bin, "mariadb")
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
	p := plan{EmptyKnown: true}
	for _, line := range lines[:len(lines)-1] {
		f := strings.Split(line, "\t")
		switch {
		case len(f) == 3 && f[0] == "Note":
			text := f[2]
			if i := strings.LastIndex(text, " where "); i >= 0 {
				text = "rewritten WHERE: " + text[i+len(" where "):]
			}
			p.Lines = append(p.Lines, text)
			p.Empty = p.Empty || strings.HasSuffix(f[2], " where 0")
		case len(f) >= 11:
			p.Lines = append(p.Lines, fmt.Sprintf("table %s: type %s, key %s, rows %s; %s", f[2], f[3], f[5], f[8], f[10]))
			p.Empty = p.Empty || strings.Contains(f[10], "Impossible WHERE")
		}
	}
	p.ChangedBy = mysqlTraceSteps(lines[len(lines)-1])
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
