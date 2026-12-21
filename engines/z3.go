package engines

// "z3" asks Z3, through python/oracle.py, the questions online answers. Z3
// decides more but is too slow to run inside a planner, so it checks the
// reference. It needs no data, so it has no result.
var z3Engine = engine{
	Unit:    "checks",
	Open:    func(s *session) error { return pythonDriver(s, "reference", "z3") },
	Version: pythonPackageVersion("z3-solver"),
	Explain: func(s *session, q string) (plan, error) { return s.State.(*driver).explain(q, nil) },
}
