package engines

import (
	"embed"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// PythonFiles must be set by the caller before opening a Python-backed engine
// (Hyper, MongoDB, Elasticsearch, online, or z3).
var PythonFiles embed.FS

type Plan struct {
	Lines      []string // the plan as the engine prints it, trimmed of costs
	ChangedBy  []string // the rules that rewrote the plan, where the engine reports them
	Empty      bool     // the plan reads no rows
	EmptyKnown bool     // the engine's output can show empty
	// Rows is the result, for an engine whose explain also runs the query.
	Rows    []string
	HasRows bool
	// Work is the work done, for an engine whose explain also counts it.
	Work    int64
	HasWork bool
}

// A Session is one engine with one variant's database loaded.
type Session struct {
	Bin        string // the variant's build of the engine, or "" for the default
	Dir        string // scratch directory holding the database
	Setup      string // the setup SQL, for engines that replay it per query
	State      any    // the engine's own handle: a server address or a driver
	mu         sync.Mutex
	stops      []func()
	interrupts []func()
	closed     bool
}

// onClose registers f to run when the session closes, before the directory
// goes.
func (s *Session) onClose(f func()) {
	s.mu.Lock()
	s.stops = append(s.stops, f)
	s.mu.Unlock()
}

// onInterrupt registers f to interrupt running child processes without closing
// pipes, calling cmd.Wait(), or removing s.Dir.
func (s *Session) onInterrupt(f func()) {
	s.mu.Lock()
	s.interrupts = append(s.interrupts, f)
	s.mu.Unlock()
}

// Interrupt signals any running child processes associated with s so an
// in-flight query unblocks before Close is called.
func (s *Session) Interrupt() {
	s.mu.Lock()
	fns := append([]func(){}, s.interrupts...)
	s.mu.Unlock()
	for i := len(fns) - 1; i >= 0; i-- {
		fns[i]()
	}
}

func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	stops := s.stops
	s.stops = nil
	s.interrupts = nil
	s.mu.Unlock()
	for i := len(stops) - 1; i >= 0; i-- {
		stops[i]()
	}
	os.RemoveAll(s.Dir)
}

type Engine struct {
	Unit    string // what reads counts
	Open    func(s *Session) error
	Version func(s *Session) (string, error)
	Explain func(s *Session, query string) (Plan, error)
	// Reads executes the query and returns the work it did, in Unit. It is
	// nil for an engine that reports none.
	Reads func(s *Session, query string) (int64, error)
	// Result executes the query and returns its rows. It is nil for an
	// engine whose explain returns them.
	Result func(s *Session, query string) ([]string, error)
}

// Query is a single SQL query and its attached assertions.
type Query struct {
	SQL     string
	Asserts []string
}

// Variant selects an optional setup file or alternate engine binary.
type Variant struct {
	Name, SetupFile, Bin string
}

// Registry maps each engine's name on the command line to its driver.
var Registry = map[string]Engine{
	"duckdb": duckdbEngine, "sqlite": sqliteEngine, "datafusion": datafusionEngine,
	"clickhouse": clickhouseEngine, "postgres": postgresEngine, "mysql": mysqlEngine,
	"mariadb": mariadbEngine, "cockroach": cockroachEngine, "calcite": calciteEngine,
	"hyper": hyperEngine, "mongodb": mongoEngine, "elasticsearch": elasticEngine,
	"online": onlineEngine, "z3": z3Engine,
}

// Type aliases keep the individual engine driver files concise.
type (
	plan    = Plan
	session = Session
	engine  = Engine
	query   = Query
	variant = Variant
)

// cleanups stop the servers and drivers still running, on any exit.
var (
	cleanupMu sync.Mutex
	cleanups  []*Session
)

// Cleanup closes all open sessions in LIFO order.
func Cleanup() {
	cleanupMu.Lock()
	sessions := cleanups
	cleanups = nil
	cleanupMu.Unlock()
	for i := len(sessions) - 1; i >= 0; i-- {
		sessions[i].Close()
	}
}

// OpenSession prepares a scratch directory, applies any variant setup file,
// opens the engine session, and returns the session and engine version.
func OpenSession(e Engine, engineName string, v Variant, setup string) (*Session, string, error) {
	if v.SetupFile != "" {
		extra, err := os.ReadFile(v.SetupFile + "." + engineName)
		if err != nil {
			extra, err = os.ReadFile(v.SetupFile)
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
	s := &Session{Bin: v.Bin, Dir: dir, Setup: setup}
	cleanupMu.Lock()
	cleanups = append(cleanups, s)
	cleanupMu.Unlock()
	if err := e.Open(s); err != nil {
		return nil, "", err
	}
	version, err := e.Version(s)
	return s, version, err
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "delphi: %v\n", err)
	Cleanup()
	os.Exit(2)
}

// parseCount parses a non-negative integer count that may carry commas or a
// K/M suffix, as in "10,000" or "10.00 K".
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
