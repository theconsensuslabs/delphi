package engines

var hyperEngine = engine{
	Unit:    "rows",
	Open:    func(s *session) error { return pythonDriver(s, "hyper", "") },
	Version: pythonPackageVersion("tableauhyperapi"),
	Explain: func(s *session, q string) (plan, error) { return s.State.(*driver).explain(q, nil) },
}
