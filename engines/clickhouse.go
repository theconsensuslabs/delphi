package engines

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ClickHouse runs as clickhouse local on a data directory. EXPLAIN QUERY TREE
// can stop after any number of its analyzer passes, so the passes that changed
// the query can be named. The plan is the query after every pass, then the
// read plan with the granules each index kept. Work is the SelectedRows
// profile event.

var clickhouseEngine = engine{
	Unit: "rows",
	Open: clickhouseOpen,
	Version: func(s *session) (string, error) {
		out, err := clickhouseRun(s, "SELECT version()")
		return firstLine(out), err
	},
	Explain: clickhouseExplain,
	Reads:   clickhouseReads,
	Result: func(s *session, query string) ([]string, error) {
		out, err := clickhouseRun(s, query+" FORMAT CSV")
		return nonEmptyLines(out), err
	},
}

func clickhouseBin(s *session) string { return findBin(s, "clickhouse", "") }

func clickhouseRun(s *session, sql string) (string, error) {
	return run(sql, clickhouseBin(s), "local", "--path", filepath.Join(s.Dir, "ch"), "--multiquery")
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
	if _, err := clickhouseRun(s, s.Setup); err != nil {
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
	s.State = passes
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
	passes, _ := s.State.([]string)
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

	p := plan{EmptyKnown: true}
	previous := clickhouseNormalize(sections["pass 0"])
	for k, name := range passes {
		current := clickhouseNormalize(sections[fmt.Sprintf("pass %d", k+1)])
		if current != previous {
			p.ChangedBy = dedupe(p.ChangedBy, name)
		}
		previous = current
	}
	for _, line := range nonEmptyLines(clickhouseNormalize(sections[fmt.Sprintf("pass %d", len(passes))])) {
		p.Lines = append(p.Lines, line)
		if t := strings.TrimSpace(line); t == "WHERE 0" || t == "WHERE false" {
			p.Empty = true
		}
	}
	for _, line := range nonEmptyLines(sections["plan"]) {
		if !clickhousePlanLines.MatchString(line) {
			continue
		}
		p.Lines = append(p.Lines, line)
		if strings.Contains(line, "ReadNothing") || clickhouseNoGranules.MatchString(line) {
			p.Empty = true
		}
	}
	return p, nil
}

var clickhouseSelectedRows = regexp.MustCompile(`SelectedRows: (\d+)`)

func clickhouseReads(s *session, query string) (int64, error) {
	out := runCombined(query+" FORMAT Null", clickhouseBin(s), "local", "--path", filepath.Join(s.Dir, "ch"),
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
