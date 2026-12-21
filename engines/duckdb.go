package engines

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// DuckDB: the JSON form of EXPLAIN, one line per operator with its details;
// work is the profiler's count of rows scanned.

var duckdbEngine = engine{
	Unit: "rows",
	Open: func(s *session) error {
		_, err := run(s.Setup, duckdbBin(s), filepath.Join(s.Dir, "t.duckdb"))
		return err
	},
	Version: func(s *session) (string, error) {
		out, err := run("", duckdbBin(s), "--version")
		return firstLine(out), err
	},
	Explain: duckdbExplain,
	Reads:   duckdbReads,
	Result: func(s *session, query string) ([]string, error) {
		out, err := run(query+";", duckdbBin(s), "-csv", "-noheader", filepath.Join(s.Dir, "t.duckdb"))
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
	out, err := run("EXPLAIN (FORMAT json) "+query+";", duckdbBin(s), "-json", filepath.Join(s.Dir, "t.duckdb"))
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
	p := plan{EmptyKnown: true}
	var walk func(n duckdbNode, depth int)
	walk = func(n duckdbNode, depth int) {
		p.Empty = p.Empty || n.Name == "EMPTY_RESULT"
		line := strings.Repeat("  ", depth) + n.Name
		for _, k := range sortedKeys(n.ExtraInfo) {
			if v := joinAny(n.ExtraInfo[k]); v != "" && !duckdbSkip[k] {
				line += "; " + k + ": " + v
			}
		}
		p.Lines = append(p.Lines, line)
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
	out, err := run("EXPLAIN (ANALYZE, FORMAT json) "+query+";", duckdbBin(s), "-json", filepath.Join(s.Dir, "t.duckdb"))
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
