// refbench runs the Go port of the reference procedure over trees that
// python/reference.py's tree mode wrote, one JSON object per line.
//
//	refbench -print TREES.jsonl                   one JSON line per tree: what online() returns
//	refbench -calls 200 -batches 9 TREES.jsonl    per tree: median nanoseconds per call and peak arena bytes
//
// Timing loads each tree, makes one call of Online and one of Decide that
// it throws away, then times each: it splits the timed calls into batches
// as evenly as they divide and reports the median batch's time per call.
// ns is Online, verdict_ns is Decide, the verdict without the
// redundant-leaf search.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"time"

	"delphi/reference"
)

func main() {
	print := flag.Bool("print", false, "print each tree's answer instead of timing it")
	calls := flag.Int("calls", 200, "timed calls per tree")
	batches := flag.Int("batches", 9, "batches the timed calls are split into")
	flag.Parse()
	f, err := os.Open(flag.Arg(0))
	if err != nil {
		fail(err)
	}
	in := bufio.NewScanner(f)
	in.Buffer(make([]byte, 1<<20), 1<<28)
	r := reference.New(reference.Budget)
	out := json.NewEncoder(os.Stdout)
	for i := 0; in.Scan(); i++ {
		t, err := reference.ParseTree(in.Bytes())
		if err != nil {
			fail(fmt.Errorf("tree %d: %w", i+1, err))
		}
		if err := r.Load(t); err != nil {
			out.Encode(map[string]any{"tree": i + 1, "error": err.Error()})
			continue
		}
		if *print {
			res := r.Online()
			lines, used, checks, unsat := format(res)
			out.Encode(map[string]any{"tree": i + 1, "lines": lines, "used": used, "checks": checks, "unsat": unsat,
				"steps": res.Steps, "decide_checks": res.DecideChecks, "decide_steps": res.DecideSteps})
			continue
		}
		res := r.Online()
		r.Decide()
		out.Encode(map[string]any{"tree": i + 1, "ns": median(r.Online, *calls, *batches),
			"verdict_ns": median(r.Decide, *calls, *batches), "peak_bytes": r.PeakBytes(),
			"arena_bytes": r.Bytes(), "checks": res.Checks, "steps": res.Steps})
	}
	if err := in.Err(); err != nil {
		fail(err)
	}
}

// median times calls of f split into batches as evenly as they divide, and
// returns the median batch's nanoseconds per call.
func median(f func() reference.Result, calls, batches int) float64 {
	times := make([]float64, batches)
	for b := range times {
		per := calls / batches
		if b < calls%batches {
			per++
		}
		per = max(1, per)
		start := time.Now()
		for range per {
			f()
		}
		times[b] = float64(time.Since(start).Nanoseconds()) / float64(per)
	}
	slices.Sort(times)
	return times[len(times)/2]
}

// format gives a result as reference.py's online() returns it: plan lines,
// procedures used, theory checks, and whether it is unsatisfiable.
func format(res reference.Result) ([]string, []string, int64, bool) {
	lines := reference.Lines(res)
	used := []string{}
	for _, n := range res.Used {
		used = append(used, n.String())
	}
	return lines, used, res.Checks, res.Verdict == reference.Unsatisfiable
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "refbench:", err)
	os.Exit(2)
}
