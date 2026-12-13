package main

var hyperEngine = engine{
	unit:    "rows",
	open:    func(s *session) error { return pythonDriver(s, "hyper", "") },
	version: pythonPackageVersion("tableauhyperapi"),
	explain: func(s *session, q string) (plan, error) { return s.state.(*driver).explain(q, nil) },
}
