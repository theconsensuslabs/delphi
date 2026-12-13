package main

// "z3" asks Z3, through python/oracle.py, the questions online answers. Z3
// decides more but is too slow to run inside a planner, so it checks the
// reference. It needs no data, so it has no result.
var z3Engine = engine{
	unit:    "checks",
	open:    func(s *session) error { return pythonDriver(s, "reference", "z3") },
	version: pythonPackageVersion("z3-solver"),
	explain: func(s *session, q string) (plan, error) { return s.state.(*driver).explain(q, nil) },
}
