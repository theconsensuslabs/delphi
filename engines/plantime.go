package engines

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A planTimer plans query n+1 times in one client session and returns the
// planning time of the last n, in microseconds, throwing the first away as
// a warm-up. Each measures planning alone, where the engine reports it.
type planTimer struct {
	method string
	time   func(s *session, query string, n int) ([]float64, error)
}

var planTimers = map[string]planTimer{
	"postgres": {"Planning Time from EXPLAIN (SUMMARY)", postgresPlanTime},
	"duckdb":   {"profiler: optimizer and physical planner (binding excluded)", duckdbPlanTime},
	"clickhouse": {"profile events: QueryAnalysis, QueryPlanBuild, and QueryPlanOptimize microseconds",
		clickhousePlanTime},
	"sqlite":    {"CPU time (user and system) of EXPLAIN QUERY PLAN, from .timer", sqlitePlanTime},
	"cockroach": {"planning time from EXPLAIN ANALYZE, with the query plan cache off", cockroachPlanTime},
	"mysql": {"SHOW PROFILE stages optimizing, statistics, and preparing of EXPLAIN FORMAT=TREE",
		func(s *session, q string, n int) ([]float64, error) {
			return mysqlPlanTime(s, "EXPLAIN FORMAT=TREE ", q, n)
		}},
	"mariadb": {"SHOW PROFILE stages optimizing, statistics, and preparing of EXPLAIN",
		func(s *session, q string, n int) ([]float64, error) { return mysqlPlanTime(s, "EXPLAIN ", q, n) }},
	"online": {"the reference's Online() alone, parsing excluded", onlinePlanTime},
}

// runPlanTimes prints one JSON line per query and variant with the
// planning times, in a fresh session for each variant.
func RunPlanTimes(e engine, name string, setup string, queries []query, n int, variants ...variant) {
	t, ok := planTimers[name]
	if !ok {
		fail(fmt.Errorf("no planning timer for %s", name))
	}
	if len(variants) == 0 {
		variants = []variant{{}}
	}
	out := json.NewEncoder(os.Stdout)
	for _, v := range variants {
		s, version, err := OpenSession(e, name, v, setup)
		if err != nil {
			fail(err)
		}
		for _, q := range queries {
			row := map[string]any{"engine": name, "version": version, "method": t.method, "query": q.SQL}
			if v.Name != "" {
				row["variant"] = v.Name
			}
			if times, err := t.time(s, q.SQL, n); err != nil {
				row["error"] = err.Error()
			} else {
				row["plan_us"] = times
			}
			out.Encode(row)
		}
		s.Close()
	}
}

func repeat(statement string, n int) string {
	return strings.Repeat(statement+";\n", n+1)
}

// dropWarmup checks that times holds n+1 timings, one per run of the
// statement, and drops the first.
func dropWarmup(times []float64, n int, out string) ([]float64, error) {
	if len(times) != n+1 {
		return nil, fmt.Errorf("found %d timings, want %d: %.300s", len(times), n+1, out)
	}
	return times[1:], nil
}

var postgresPlanning = regexp.MustCompile(`"Planning Time": ([0-9.]+)`)

func postgresPlanTime(s *session, query string, n int) ([]float64, error) {
	out, err := psql(s, repeat("EXPLAIN (SUMMARY, COSTS OFF, FORMAT JSON) "+query, n), "-At")
	if err != nil {
		return nil, err
	}
	var times []float64
	for _, m := range postgresPlanning.FindAllStringSubmatch(out, -1) {
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return nil, err
		}
		times = append(times, v*1000)
	}
	return dropWarmup(times, n, out)
}

func duckdbPlanTime(s *session, query string, n int) ([]float64, error) {
	var script strings.Builder
	script.WriteString("SET enable_profiling='json';\n")
	for i := range n + 1 {
		fmt.Fprintf(&script, "SET profiling_output='%s';\n%s;\n", filepath.Join(s.Dir, fmt.Sprintf("profile%d.json", i)), query)
	}
	if _, err := run(script.String(), duckdbBin(s), filepath.Join(s.Dir, "t.duckdb")); err != nil {
		return nil, err
	}
	var times []float64
	for i := 1; i <= n; i++ {
		data, err := os.ReadFile(filepath.Join(s.Dir, fmt.Sprintf("profile%d.json", i)))
		if err != nil {
			return nil, err
		}
		var p struct {
			Optimizer       map[string]float64 `json:"optimizer"`
			PhysicalPlanner map[string]float64 `json:"physical_planner"`
		}
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, err
		}
		times = append(times, (p.Optimizer["total_time"]+p.PhysicalPlanner["total_time"])*1e6)
	}
	return times, nil
}

var clickhouseEvent = regexp.MustCompile(`(QueryAnalysisMicroseconds|QueryPlanBuildMicroseconds|QueryPlanOptimizeMicroseconds): (\d+)`)

func clickhousePlanTime(s *session, query string, n int) ([]float64, error) {
	file := filepath.Join(s.Dir, "plantime.sql")
	if err := os.WriteFile(file, []byte(repeat(clickhouseNormalize(query)+" FORMAT Null", n)), 0o644); err != nil {
		return nil, err
	}
	out := runCombined("", clickhouseBin(s), "local", "--path", filepath.Join(s.Dir, "ch"), "--multiquery",
		"--print-profile-events", "--queries-file", file)
	// Each query prints the query's events, then the next query starts; a new
	// QueryAnalysis line opens a query's group.
	var times []float64
	for _, m := range clickhouseEvent.FindAllStringSubmatch(out, -1) {
		v, _ := strconv.ParseFloat(m[2], 64)
		if m[1] == "QueryAnalysisMicroseconds" {
			times = append(times, 0)
		}
		if len(times) > 0 {
			times[len(times)-1] += v
		}
	}
	return dropWarmup(times, n, out)
}

var sqliteTimer = regexp.MustCompile(`Run Time: real [0-9.]+ user ([0-9.]+) sys ([0-9.]+)`)

func sqlitePlanTime(s *session, query string, n int) ([]float64, error) {
	out, err := run(".timer on\n"+repeat("EXPLAIN QUERY PLAN "+query, n), sqliteBin(s), filepath.Join(s.Dir, "t.sqlite"))
	if err != nil {
		return nil, err
	}
	var times []float64
	for _, m := range sqliteTimer.FindAllStringSubmatch(out, -1) {
		u, _ := strconv.ParseFloat(m[1], 64)
		sy, _ := strconv.ParseFloat(m[2], 64)
		times = append(times, (u+sy)*1e6)
	}
	return dropWarmup(times, n, out)
}

var cockroachPlanning = regexp.MustCompile(`planning time: ([0-9.]+)(µs|ms|s)`)

func cockroachPlanTime(s *session, query string, n int) ([]float64, error) {
	// A cached plan would time a cache lookup, not planning.
	args := []string{"sql", "--insecure", "--host=" + s.State.(string), "--format=tsv",
		"-e", "SET CLUSTER SETTING sql.query_cache.enabled = false"}
	for range n + 1 {
		args = append(args, "-e", "EXPLAIN ANALYZE "+query)
	}
	out, err := run("", cockroachBin(s), args...)
	if err != nil {
		return nil, err
	}
	var times []float64
	for _, m := range cockroachPlanning.FindAllStringSubmatch(out, -1) {
		v, _ := strconv.ParseFloat(m[1], 64)
		times = append(times, v*map[string]float64{"µs": 1, "ms": 1e3, "s": 1e6}[m[2]])
	}
	return dropWarmup(times, n, out)
}

var mysqlStage = regexp.MustCompile(`(?m)^(\d+)\t(optimizing|statistics|preparing)\t([0-9.]+)$`)

// mysqlPlanTime profiles EXPLAIN, which plans without executing, and sums
// the stages that plan. SHOW PROFILES keeps at most 100 statements.
func mysqlPlanTime(s *session, explain, query string, n int) ([]float64, error) {
	if n > 98 {
		return nil, fmt.Errorf("at most 98 repetitions")
	}
	var script strings.Builder
	script.WriteString("SET profiling_history_size = 100;\nSET profiling = 1;\n")
	script.WriteString(repeat(explain+query, n))
	script.WriteString("SELECT QUERY_ID, LOWER(STATE), DURATION FROM information_schema.PROFILING ORDER BY QUERY_ID, SEQ;\n")
	out, err := mysqlSQL(s, script.String())
	if err != nil {
		return nil, err
	}
	byQuery := map[int]float64{}
	var order []int
	for _, m := range mysqlStage.FindAllStringSubmatch(out, -1) {
		id, _ := strconv.Atoi(m[1])
		v, _ := strconv.ParseFloat(m[3], 64)
		if _, ok := byQuery[id]; !ok {
			order = append(order, id)
		}
		byQuery[id] += v * 1e6
	}
	var times []float64
	for _, id := range order {
		times = append(times, byQuery[id])
	}
	return dropWarmup(times, n, out)
}

func onlinePlanTime(s *session, query string, n int) ([]float64, error) {
	ref, err := loadTree(s, query)
	if err != nil {
		return nil, err
	}
	ref.Online()
	times := make([]float64, n)
	for i := range times {
		start := time.Now()
		ref.Online()
		times[i] = float64(time.Since(start).Nanoseconds()) / 1e3
	}
	return times, nil
}
