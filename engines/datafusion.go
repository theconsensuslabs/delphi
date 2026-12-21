package engines

import (
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// DataFusion: EXPLAIN VERBOSE prints the logical plan after every rule, so the
// rules that changed it can be named. Tables live in memory, so each query
// runs the setup again.

var datafusionEngine = engine{
	Unit: "rows",
	Open: func(*session) error { return nil },
	Version: func(s *session) (string, error) {
		out, err := run("", datafusionBin(s), "--version")
		return strings.TrimPrefix(firstLine(out), "datafusion-cli "), err
	},
	Explain: datafusionExplain,
	Reads:   datafusionReads,
	Result: func(s *session, query string) ([]string, error) {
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
	file := filepath.Join(s.Dir, "query.sql")
	if err := os.WriteFile(file, []byte(s.Setup+"\n"+statement+";\n"), 0o644); err != nil {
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
	p := plan{EmptyKnown: true}
	last, analyzed := "", false
	for _, r := range records[1:] {
		kind, text := r[0], r[1]
		switch {
		case kind == "analyzed_logical_plan":
			analyzed, last = true, text
		case kind == "logical_plan":
			p.Lines = strings.Split(strings.TrimRight(text, "\n"), "\n")
			p.Empty = strings.Contains(text, "EmptyRelation")
		case analyzed && strings.HasPrefix(kind, "logical_plan after ") && text != "SAME TEXT AS ABOVE" && text != last:
			p.ChangedBy = dedupe(p.ChangedBy, strings.TrimPrefix(kind, "logical_plan after "))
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
