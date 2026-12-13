package main

import (
	"fmt"
	"runtime"

	"delphi/reference"
)

// "online" is the reference: python/translate.py parses each predicate into
// a literal tree, and the Go package in reference/ decides it in a fixed
// arena, allocating nothing per query. It needs no data, so it has no result,
// and its work is theory checks.

type onlineState struct {
	d   *driver
	ref *reference.Reference
}

// loadTree parses query in the Python driver and loads the literal tree it
// prints into the session's Reference.
func loadTree(s *session, query string) (*reference.Reference, error) {
	g := s.state.(*onlineState)
	p, err := g.d.explain(query, nil)
	if err != nil {
		return nil, err
	}
	if len(p.lines) != 1 {
		return nil, fmt.Errorf("driver: want one tree line, got %d", len(p.lines))
	}
	t, err := reference.ParseTree([]byte(p.lines[0]))
	if err != nil {
		return nil, err
	}
	return g.ref, g.ref.Load(t)
}

var onlineEngine = engine{
	unit: "checks",
	open: func(s *session) error {
		if err := pythonDriver(s, "reference", "tree"); err != nil {
			return err
		}
		s.state = &onlineState{d: s.state.(*driver), ref: reference.New(reference.Budget)}
		return nil
	},
	version: func(s *session) (string, error) {
		v, err := pythonPackageVersion("sqlglot")(s)
		return v + ", " + runtime.Version(), err
	},
	explain: func(s *session, q string) (plan, error) {
		ref, err := loadTree(s, q)
		if err != nil {
			return plan{}, err
		}
		res := ref.Online()
		out := plan{lines: reference.Lines(res), emptyKnown: true, empty: res.Verdict == reference.Unsatisfiable}
		for _, n := range res.Used {
			out.changedBy = append(out.changedBy, n.String())
		}
		if len(res.Used) > 0 {
			out.work, out.hasWork = res.Checks, true
		}
		return out, nil
	},
}
