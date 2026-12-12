// delphi prints the plan a database chooses for each query in a script, so
// planners can be compared across engines. It drives each engine's own
// command-line client, and starts a throwaway server for the engines that
// need one.
//
//	delphi [-run] [-json] [-query-timeout D] [-plan-time N] [-variant SPEC ...] <engine> <script.sql>
//
// A script holds setup SQL, a line of `---`, and then queries, each ending
// with `;`. When <script.sql>.<engine> exists, it replaces the setup section
// for that engine; the queries always come from <script.sql>.
//
// Without -run, delphi only plans each query. With -run it also executes
// it, shows what it returned, and reports the work done, in the unit the
// engine counts. A query whose result differs between variants fails.
// -query-timeout gives up on a query after that long, records it as timed
// out, and restarts the engine for the next one. -plan-time N prints each
// query's planning time instead, measured N times after one warm-up.
//
// Each -variant runs the queries again on a fresh database. Its SPEC is a
// name followed by options, each after a colon:
//
//	indexed:setup=indexes.sql   append indexes.sql to the setup
//	v2:bin=/path/to/duckdb      use another build of the engine
//
// A setup file FILE.<engine>, when it exists, replaces FILE for that engine.
//
// A query can end with assertions after `--` on the line holding its `;`,
// joined by ` and `:
//
//	-- assert empty        the plan reads no rows: the engine proved it empty
//	-- assert result TEXT  the query returned TEXT, rows joined by "; " (needs -run)
//	-- assert reads <= N   executing it did at most N units of work (needs -run)
//	-- assert has TEXT     the printed plan contains TEXT
//	-- assert lacks TEXT   the printed plan does not contain TEXT
//
// Anything after a `#` is a note. The exit status is 1 when an assertion fails.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type plan struct {
	lines      []string // the plan as the engine prints it, trimmed of costs
	changedBy  []string // the rules that rewrote the plan, where the engine reports them
	empty      bool     // the plan reads no rows
	emptyKnown bool     // the engine's output can show empty
	// rows is the result, for an engine whose explain also runs the query.
	rows    []string
	hasRows bool
	// work is the work done, for an engine whose explain also counts it.
	work    int64
	hasWork bool
}

// A session is one engine with one variant's database loaded.
type session struct {
	bin   string // the variant's build of the engine, or "" for the default
	dir   string // scratch directory holding the database
	setup string // the setup SQL, for engines that replay it per query
	state any    // the engine's own handle: a server address or a driver
	stops []func()
}

// onClose registers f to run when the session closes, before the directory
// goes.
func (s *session) onClose(f func()) { s.stops = append(s.stops, f) }

func (s *session) close() {
	for i := len(s.stops) - 1; i >= 0; i-- {
		s.stops[i]()
	}
	s.stops = nil
	os.RemoveAll(s.dir)
}

type engine struct {
	unit    string // what reads counts
	open    func(s *session) error
	version func(s *session) (string, error)
	explain func(s *session, query string) (plan, error)
	// reads executes the query and returns the work it did, in unit. It is
	// nil for an engine that reports none.
	reads func(s *session, query string) (int64, error)
	// result executes the query and returns its rows. It is nil for an
	// engine whose explain returns them.
	result func(s *session, query string) ([]string, error)
}

// engines maps each engine's name on the command line to its driver.
var engines = map[string]engine{
	"duckdb": duckdbEngine, "sqlite": sqliteEngine, "datafusion": datafusionEngine,
	"clickhouse": clickhouseEngine, "postgres": postgresEngine, "mysql": mysqlEngine,
	"mariadb": mariadbEngine, "cockroach": cockroachEngine, "calcite": calciteEngine,
	"hyper": hyperEngine, "mongodb": mongoEngine, "elasticsearch": elasticEngine,
	"online": referenceEngine("online"), "z3": referenceEngine("z3"), "online-go": onlineGoEngine,
}

type query struct {
	sql     string
	asserts []string
}

type variant struct {
	name, setupFile, bin string
}

type variantFlags []variant

func (v *variantFlags) String() string { return fmt.Sprint(*v) }

func (v *variantFlags) Set(spec string) error {
	parts := strings.Split(spec, ":")
	out := variant{name: parts[0]}
	if out.name == "" {
		return errors.New("a variant needs a name")
	}
	for _, opt := range parts[1:] {
		key, value, _ := strings.Cut(opt, "=")
		switch key {
		case "setup":
			out.setupFile = value
		case "bin":
			out.bin = value
		default:
			return fmt.Errorf("unknown variant option %q: want setup=FILE or bin=PATH", key)
		}
	}
	*v = append(*v, out)
	return nil
}

// cleanups stop the servers and drivers still running, on any exit.
var cleanups []func()

func cleanup() {
	for i := len(cleanups) - 1; i >= 0; i-- {
		cleanups[i]()
	}
	cleanups = nil
}

func main() {
	execute := flag.Bool("run", false, "also execute each query and report the work it did")
	asJSON := flag.Bool("json", false, "print one JSON object per query and variant instead of a table")
	planTimes := flag.Int("plan-time", 0, "instead of the table, plan each query N+1 times in one session and print the planning times, the first thrown away")
	queryTimeout := flag.Duration("query-timeout", 0, "give up on a query after this long, record it as timed out, and restart the engine for the next one")
	var variants variantFlags
	flag.Var(&variants, "variant", "NAME[:setup=FILE][:bin=PATH]: run the queries again on another database (repeatable)")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: delphi [-run] [-json] [-query-timeout D] [-plan-time N] [-variant SPEC ...] <%s> <script.sql>\n", strings.Join(slices.Sorted(maps.Keys(engines)), "|"))
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 2 {
		flag.Usage()
		os.Exit(2)
	}
	name, path := flag.Arg(0), flag.Arg(1)
	e, ok := engines[name]
	if !ok {
		fail(fmt.Errorf("unknown engine %q", name))
	}
	setup, queries, err := readScript(path, name)
	if err != nil {
		fail(err)
	}
	if *planTimes > 0 {
		runPlanTimes(e, name, setup, queries, *planTimes, variants...)
		cleanup()
		return
	}
	if len(variants) == 0 {
		variants = variantFlags{{}}
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		cleanup()
		os.Exit(2)
	}()
	defer cleanup()

	// cells[q][v] is query q's row under variant v.
	cells := make([][][]string, len(queries))
	// timings[q][v] is when query q started under variant v and how long it
	// took, plan and execution together, in microseconds.
	timings := make([][][2]int64, len(queries))
	failed := false
	for _, v := range variants {
		s, version, err := openSession(e, name, v, setup)
		if err != nil {
			fail(fmt.Errorf("%s: %w", variantLabel(v), err))
		}
		if !*asJSON {
			fmt.Printf("%s: %s %s\n", variantLabel(v), name, version)
		}
		for i, q := range queries {
			start := time.Now()
			if *asJSON {
				// JSON is printed at the end, so this says which query a
				// killed run was on.
				fmt.Fprintf(os.Stderr, "query %d of %d, %s, started_us %d\n", i+1, len(queries), variantLabel(v), start.UnixMicro())
			}
			row, bad := runQueryWithin(e, s, q, *execute, *queryTimeout)
			if row == nil {
				row, bad = []string{fmt.Sprintf("timeout: no answer within %s", *queryTimeout), "", "", "", "FAIL timeout"}, true
				// The engine may still be working on the query, so restart it.
				s.close()
				if s, _, err = openSession(e, name, v, setup); err != nil {
					fail(fmt.Errorf("%s: reopening after a timeout: %w", variantLabel(v), err))
				}
			}
			timings[i] = append(timings[i], [2]int64{start.UnixMicro(), time.Since(start).Microseconds()})
			failed = failed || bad
			if *asJSON {
				// Written as each query finishes, so a run killed partway keeps
				// what it finished.
				printJSONRow(name, version, v, q, append([]string{"", v.name}, row...), timings[i][len(timings[i])-1])
			}
			cells[i] = append(cells[i], append([]string{"", v.name}, row...))
		}
		s.close()
	}

	// A query that returns different results in different variants is wrong
	// in at least one of them. Cell 4 is RESULT, cell 6 is ASSERT.
	for i := range queries {
		for _, r := range cells[i][1:] {
			if r[4] != cells[i][0][4] {
				for _, r := range cells[i] {
					r[6] = strings.TrimPrefix(r[6]+"\nFAIL variants disagree", "\n")
				}
				failed = true
				break
			}
		}
	}

	if *asJSON {
		// Disagreement between variants is known only now, so it gets a
		// record of its own.
		for i, q := range queries {
			if strings.Contains(cells[i][0][6], "FAIL variants disagree") {
				json.NewEncoder(os.Stdout).Encode(map[string]any{"engine": name, "variant": "all", "query": q.sql,
					"assert": []string{"FAIL variants disagree"}})
			}
		}
		cleanup()
		if failed {
			os.Exit(1)
		}
		return
	}

	var rows [][]string
	for i, q := range queries {
		for j, r := range cells[i] {
			if j == 0 {
				r[0] = q.sql
			}
			rows = append(rows, r)
		}
	}
	header, widths := dropEmptyColumns(
		[]string{"QUERY", "VARIANT", "PLAN", "CHANGED BY", "RESULT", "READ (" + e.unit + ")", "ASSERT"},
		rows, []int{40, 10, 64, 26, 12, 10, 24})
	printTable(header, rows, widths)
	cleanup()
	if failed {
		os.Exit(1)
	}
}

// printJSONRow writes one query's result under one variant as a line of JSON.
func printJSONRow(engineName, version string, v variant, q query, r []string, timing [2]int64) {
	split := func(s string) []string {
		if s == "" {
			return []string{}
		}
		return strings.Split(s, "\n")
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{
		"engine": engineName, "version": version, "variant": variantLabel(v),
		"query": q.sql, "plan": split(r[2]), "changed_by": split(r[3]),
		"result": r[4], "read": r[5], "assert": split(r[6]),
		"started_us": timing[0], "elapsed_us": timing[1],
	})
}

func variantLabel(v variant) string {
	if v.name == "" {
		return "default"
	}
	return v.name
}

func openSession(e engine, engineName string, v variant, setup string) (*session, string, error) {
	if v.setupFile != "" {
		extra, err := os.ReadFile(v.setupFile + "." + engineName)
		if err != nil {
			extra, err = os.ReadFile(v.setupFile)
		}
		if err != nil {
			return nil, "", err
		}
		setup += "\n" + string(extra)
	}
	dir, err := os.MkdirTemp("", "delphi")
	if err != nil {
		return nil, "", err
	}
	s := &session{bin: v.bin, dir: dir, setup: setup}
	cleanups = append(cleanups, s.close)
	if err := e.open(s); err != nil {
		return nil, "", err
	}
	version, err := e.version(s)
	return s, version, err
}

// runQuery returns the plan, changed-by, work, and assertion cells for q, and
// whether an assertion failed.
func runQuery(e engine, s *session, q query, execute bool) ([]string, bool) {
	p, err := e.explain(s, q.sql)
	if err != nil {
		return []string{"error: " + err.Error(), "", "", "", ""}, true
	}
	result, resultOK := "", false
	// An engine that decides predicates without data has no result to check.
	runs := !(e.result == nil && !p.hasRows)
	if execute && runs {
		rows, err := p.rows, error(nil)
		if !p.hasRows {
			rows, err = e.result(s, q.sql)
		}
		if err != nil {
			result = "error: " + err.Error()
		} else {
			result, resultOK = formatRows(rows), true
		}
	}
	work, workCell := int64(-1), ""
	switch {
	case execute && p.hasWork:
		work, workCell = p.work, commas(p.work)
	case execute && e.reads == nil:
		workCell = "not counted"
	case execute:
		if work, err = e.reads(s, q.sql); err != nil {
			workCell, work = "error: "+err.Error(), -1
		} else {
			workCell = commas(work)
		}
	}
	var verdicts []string
	failed := execute && runs && !resultOK
	for _, a := range q.asserts {
		budget := work
		if e.unit == "checks" {
			// reads assertions budget rows; theory checks are another unit.
			budget = -1
		}
		v := check(a, p, budget, result, execute && resultOK)
		failed = failed || strings.HasPrefix(v, "FAIL")
		verdicts = append(verdicts, v)
	}
	return []string{strings.Join(p.lines, "\n"), strings.Join(p.changedBy, "\n"), result, workCell, strings.Join(verdicts, "\n")}, failed
}

// runQueryWithin is runQuery with a limit; it returns a nil row when the
// query did not finish within timeout, which zero disables.
func runQueryWithin(e engine, s *session, q query, execute bool, timeout time.Duration) ([]string, bool) {
	if timeout == 0 {
		return runQuery(e, s, q, execute)
	}
	type answer struct {
		row []string
		bad bool
	}
	done := make(chan answer, 1)
	go func() {
		row, bad := runQuery(e, s, q, execute)
		done <- answer{row, bad}
	}()
	select {
	case a := <-done:
		return a.row, a.bad
	case <-time.After(timeout):
		return nil, true
	}
}

// maxResultRows is how many result rows the RESULT column shows.
const maxResultRows = 5

// formatRows joins a result's rows with "; ", the form result assertions use.
func formatRows(rows []string) string {
	if len(rows) == 0 {
		return "(no rows)"
	}
	shown := rows
	if len(shown) > maxResultRows {
		shown = shown[:maxResultRows]
	}
	out := strings.Join(shown, "; ")
	if len(rows) > maxResultRows {
		out += fmt.Sprintf("; ... %d rows", len(rows))
	}
	return out
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "delphi:", err)
	cleanup()
	os.Exit(2)
}

func readScript(path, engineName string) (string, []query, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	setup, body, ok := strings.Cut(string(data), "\n---\n")
	if !ok {
		return "", nil, errors.New(path + ": no `---` line between setup and queries")
	}
	if override, err := os.ReadFile(path + "." + engineName); err == nil {
		setup = string(override)
	}
	var queries []query
	var pending []string
	for line := range strings.SplitSeq(body, "\n") {
		code, comment, _ := strings.Cut(line, "--")
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		pending = append(pending, code)
		if !strings.HasSuffix(code, ";") {
			continue
		}
		q := query{sql: strings.TrimSuffix(strings.Join(pending, " "), ";")}
		pending = nil
		if rest, ok := strings.CutPrefix(strings.TrimSpace(comment), "assert"); ok {
			rest, _, _ = strings.Cut(rest, "#")
			for a := range strings.SplitSeq(rest, " and ") {
				a = strings.TrimSpace(a)
				if !validAssert(a) {
					return "", nil, fmt.Errorf("%s: unknown assertion %q", path, a)
				}
				q.asserts = append(q.asserts, a)
			}
		}
		queries = append(queries, q)
	}
	if len(pending) > 0 {
		return "", nil, fmt.Errorf("%s: query with no closing `;`: %s", path, strings.Join(pending, " "))
	}
	return setup, queries, nil
}

var readsAssert = regexp.MustCompile(`^reads <= ([0-9,]+)$`)

func validAssert(a string) bool {
	return a == "empty" || readsAssert.MatchString(a) || strings.HasPrefix(a, "result ") ||
		strings.HasPrefix(a, "has ") || strings.HasPrefix(a, "lacks ")
}

// check reports whether one assertion holds; work is -1 when the query was
// not executed, and ran says whether result holds what it returned.
func check(assert string, p plan, work int64, result string, ran bool) string {
	text := strings.Join(p.lines, "\n")
	if want, ok := strings.CutPrefix(assert, "result "); ok {
		switch {
		case !ran && result == "":
			return "UNKNOWN " + assert + ": not run"
		case !ran:
			return "FAIL " + assert + ": query failed"
		case result == strings.TrimSpace(want):
			return "OK " + assert
		default:
			return "FAIL " + assert + ", got " + result
		}
	}
	if m := readsAssert.FindStringSubmatch(assert); m != nil {
		limit, _ := strconv.ParseInt(strings.ReplaceAll(m[1], ",", ""), 10, 64)
		switch {
		case work < 0:
			return "UNKNOWN " + assert + ": not counted"
		case work <= limit:
			return "OK " + assert
		default:
			return "FAIL " + assert
		}
	}
	switch {
	case assert == "empty" && p.emptyKnown && p.empty:
		return "OK empty"
	case assert == "empty" && work == 0 && ran && result == "0":
		// The plan shows a scan, but executing it read nothing: the engine
		// found the predicate empty when the scan started.
		return "RUNTIME empty: plan does not show it, execution read 0"
	case assert == "empty" && !p.emptyKnown:
		return "UNKNOWN empty: plan does not show it"
	case assert == "empty":
		return "FAIL empty: plan reads rows"
	case strings.HasPrefix(assert, "has "):
		if strings.Contains(text, strings.TrimPrefix(assert, "has ")) {
			return "OK " + assert
		}
		return "FAIL " + assert
	default:
		if !strings.Contains(text, strings.TrimPrefix(assert, "lacks ")) {
			return "OK " + assert
		}
		return "FAIL " + assert
	}
}

func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// parseCount reads a count that may carry thousands separators or a K or M
// suffix, as in "10,000" or "10.00 K".
func parseCount(s string) (int64, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	scale := 1.0
	switch {
	case strings.HasSuffix(s, "K"):
		scale, s = 1e3, strings.TrimSpace(strings.TrimSuffix(s, "K"))
	case strings.HasSuffix(s, "M"):
		scale, s = 1e6, strings.TrimSpace(strings.TrimSuffix(s, "M"))
	}
	f, err := strconv.ParseFloat(s, 64)
	return int64(math.Round(f * scale)), err
}

// dedupe appends rule to rules unless it repeats the last one.
func dedupe(rules []string, rule string) []string {
	if len(rules) == 0 || rules[len(rules)-1] != rule {
		rules = append(rules, rule)
	}
	return rules
}

// sortedKeys returns m's keys in order.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// dropEmptyColumns removes the columns no row fills, in place in rows.
func dropEmptyColumns(header []string, rows [][]string, widths []int) ([]string, []int) {
	var keep []int
	for c := range header {
		for _, r := range rows {
			if r[c] != "" {
				keep = append(keep, c)
				break
			}
		}
	}
	pick := func(s []string) []string {
		out := make([]string, len(keep))
		for i, c := range keep {
			out[i] = s[c]
		}
		return out
	}
	keptWidths := make([]int, len(keep))
	for i, c := range keep {
		keptWidths[i] = widths[c]
	}
	for i := range rows {
		rows[i] = pick(rows[i])
	}
	return pick(header), keptWidths
}

// printTable draws rows in a box, wrapping each cell to its column width.
func printTable(header []string, rows [][]string, widths []int) {
	rule := func(left, mid, right, fill string) {
		var b strings.Builder
		b.WriteString(left)
		for i, w := range widths {
			b.WriteString(strings.Repeat(fill, w+2))
			if i < len(widths)-1 {
				b.WriteString(mid)
			}
		}
		fmt.Println(b.String() + right)
	}
	line := func(cells []string) {
		wrapped := make([][]string, len(cells))
		height := 1
		for i, c := range cells {
			wrapped[i] = wrap(c, widths[i])
			height = max(height, len(wrapped[i]))
		}
		for row := range height {
			var b strings.Builder
			b.WriteString("│")
			for i, w := range widths {
				cell := ""
				if row < len(wrapped[i]) {
					cell = wrapped[i][row]
				}
				fmt.Fprintf(&b, " %s%s │", cell, strings.Repeat(" ", w-len([]rune(cell))))
			}
			fmt.Println(b.String())
		}
	}
	rule("┌", "┬", "┐", "─")
	line(header)
	rule("╞", "╪", "╡", "═")
	for i, r := range rows {
		line(r)
		if i < len(rows)-1 {
			rule("├", "┼", "┤", "─")
		}
	}
	rule("└", "┴", "┘", "─")
}

// wrap breaks text into lines of at most width runes, keeping its line breaks
// and the indentation that starts each line.
func wrap(text string, width int) []string {
	var out []string
	for para := range strings.SplitSeq(text, "\n") {
		indent := para[:len(para)-len(strings.TrimLeft(para, " "))]
		if len(indent) > width/2 {
			indent = indent[:width/2]
		}
		line := indent
		for _, word := range strings.Fields(para) {
			for len([]rune(line))+len([]rune(word)) > width && len([]rune(word)) > width-len(indent) {
				room := width - len([]rune(line))
				if room <= 0 {
					out, line = append(out, line), indent
					continue
				}
				out, line, word = append(out, line+string([]rune(word)[:room])), indent, string([]rune(word)[room:])
			}
			switch {
			case strings.TrimSpace(line) == "":
				line = indent + word
			case len([]rune(line))+1+len([]rune(word)) <= width:
				line += " " + word
			default:
				out, line = append(out, line), indent+word
			}
		}
		out = append(out, line)
	}
	return out
}
