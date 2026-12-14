package reference

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

func str(s string) *string { return &s }

func lin(text string, vars []string, ks []int64, op string, c int64) *JNode {
	return &JNode{K: "lin", T: str(text), Vars: vars, Ks: ks, Op: op, C: c}
}

func atomBound(v, op string, c int64) *JNode {
	return lin(fmt.Sprintf("%s %s %d", v, op, c), []string{v}, []int64{1}, op, c)
}

func group(k string, parts ...*JNode) *JNode { return &JNode{K: k, P: parts} }

// shapes are scale families from generate.py, built at n atoms.
var shapes = map[string]func(n int) *JNode{
	"bounds-implied": func(n int) *JNode {
		var p []*JNode
		for k := range n {
			p = append(p, atomBound("x", ">", int64(k+1)))
		}
		return group("and", p...)
	},
	"bounds-unsat": func(n int) *JNode {
		p := []*JNode{atomBound("x", "<", 1)}
		for k := range n - 1 {
			p = append(p, atomBound("x", ">", int64(k+1)))
		}
		return group("and", p...)
	},
	"ne-unsat": func(n int) *JNode {
		p := []*JNode{atomBound("x", ">", 0)}
		for k := range n - 2 {
			p = append(p, atomBound("x", "<>", int64(k+1)))
		}
		return group("and", append(p, atomBound("x", "<", int64(n-1)))...)
	},
	"or-pk": func(n int) *JNode {
		var p []*JNode
		for k := range n {
			p = append(p, atomBound("id", "=", int64(1+5*k)))
		}
		return group("or", p...)
	},
	"in-unsat": func(n int) *JNode {
		a, b := make([]int64, n/2), make([]int64, n/2)
		for k := range n / 2 {
			a[k], b[k] = int64(k), int64(n/2+k)
		}
		return group("and", &JNode{K: "in", T: str("x IN a"), Term: "x", Pos: true, Vals: a},
			&JNode{K: "in", T: str("x IN b"), Term: "x", Pos: true, Vals: b})
	},
	"dead-arms": func(n int) *JNode {
		var p []*JNode
		for k := range n/2 - 1 {
			p = append(p, group("and", atomBound("x", ">", int64(k+5)), atomBound("x", "<", int64(3-k))))
		}
		return group("or", append(p, atomBound("id", "=", 7))...)
	},
	"valid": func(n int) *JNode {
		var p []*JNode
		for k := range n / 2 {
			p = append(p, group("or", atomBound("x", ">", int64(k)), atomBound("x", "<=", int64(k))))
		}
		return group("and", p...)
	},
	"late-conflict": func(n int) *JNode {
		p := []*JNode{atomBound("x", ">", 5)}
		for k := range (n - 4) / 2 {
			a := fmt.Sprintf("p%04d", k)
			p = append(p, group("or", &JNode{K: "atom", T: str(a), Term: a, Pos: true},
				&JNode{K: "atom", T: str("NOT " + a), Term: a, Pos: false}))
		}
		return group("and", append(p, group("or", atomBound("x", "=", 1), atomBound("x", "=", 2), atomBound("x", "=", 3)))...)
	},
	"or-and": func(n int) *JNode {
		var p []*JNode
		for k := range n / 2 {
			p = append(p, group("and", atomBound("x", "=", int64(k)), atomBound("y", "=", int64(k))))
		}
		return group("or", p...)
	},
	"cycle": func(n int) *JNode {
		var p []*JNode
		for k := range n {
			u, v := fmt.Sprintf("v%04d", k), fmt.Sprintf("v%04d", (k+1)%n)
			p = append(p, lin(u+" < "+v, []string{u, v}, []int64{1, -1}, "<", 0))
		}
		return group("and", p...)
	},
}

func load(t testing.TB, r *Reference, f *JNode, premises ...*JNode) {
	t.Helper()
	if err := r.Load(&Tree{Formula: f, Premises: premises}); err != nil {
		t.Fatal(err)
	}
}

// Online allocates nothing for any shape, including one the budget stops.
func TestOnlineAllocatesNothing(t *testing.T) {
	r := New(Budget)
	for name, build := range shapes {
		for _, n := range []int{8, 128} {
			load(t, r, build(n))
			r.Online()
			if a := testing.AllocsPerRun(3, func() { r.Online() }); a != 0 {
				t.Errorf("%s at %d atoms: %v allocations per call, want 0", name, n, a)
			}
		}
	}
}

// At 1x, 4x, and 16x atoms, the arena a call uses grows no faster than the
// predicate, and so do the theory checks deciding the verdict and the
// literals each check examines. The entries a call writes to the arena stay
// within a fixed multiple of the steps the budget counts, so no uncounted
// work grows faster than counted work. The open-OR stack holds each AND and OR
// group at most once (negation turns an AND into an OR). Bellman-Ford takes
// one round per variable to prove a negative cycle, so cycle does known
// work per atom on top.
func TestArenaAndWorkPerAtomStayFlat(t *testing.T) {
	r := New(Budget)
	for name, build := range shapes {
		var arena, work, decide, writes [3]float64
		for i, n := range []int{8, 32, 128} {
			load(t, r, build(n))
			before := r.pushes()
			res := r.Online()
			writes[i] = float64(r.pushes()-before) / float64(res.Steps)
			if res.Verdict == Unknown {
				t.Fatalf("%s at %d atoms: stopped (%s)", name, n, res.Cap)
			}
			arena[i] = float64(r.PeakBytes()) / float64(n)
			if k := countGroups(build(n)); r.ors.peak > k {
				t.Errorf("%s at %d atoms: open-OR stack held %d entries for %d groups", name, n, r.ors.peak, k)
			}
			work[i] = float64(res.Steps) / float64(res.Checks) / float64(n)
			if name == "cycle" {
				work[i] /= float64(n)
			}
			decide[i] = float64(res.DecideChecks) / float64(n)
		}
		t.Logf("%s: arena bytes per atom %.0f %.0f %.0f; steps per check per atom %.2f %.2f %.2f; deciding checks per atom %.2f %.2f %.2f",
			name, arena[0], arena[1], arena[2], work[0], work[1], work[2], decide[0], decide[1], decide[2])
		// 1.5 leaves room for the fixed part of each, which shrinks per atom.
		t.Logf("%s: arena writes per step %.2f %.2f %.2f", name, writes[0], writes[1], writes[2])
		for what, v := range map[string][3]float64{"arena per atom": arena, "work per atom": work, "deciding checks per atom": decide, "arena writes per step": writes} {
			if v[2] > 1.5*v[0]+0.5 || v[1] > 1.5*v[0]+0.5 {
				t.Errorf("%s: %s grew: %v", name, what, v)
			}
		}
	}
}

// At 1x, 4x, and 16x atoms, every shape gets an answer within the budget,
// and the total work of a call grows no faster than the predicate, up to a
// log factor: no decision rechecks the whole trail, no choice of OR scans
// every open OR, and no leaf of a flat group rebuilds a context of every
// sibling. Each shape runs bare and under the premises of the probes'
// table, whose bound on length(s) is a literal the incremental bounds
// cannot decide, on a column no shape mentions. or-and is held to this for
// the verdict alone: each leaf's critical constraint holds the negation of
// every other arm, and every one mentions the leaf's column, so each leaf's
// checks read all of them.
func TestTotalWorkPerAtomStaysFlat(t *testing.T) {
	r := New(Budget)
	premises, terms := tablePremises()
	for _, table := range []bool{false, true} {
		for name, build := range shapes {
			if name == "cycle" {
				continue // Bellman-Ford takes one round per variable on a cycle
			}
			var perAtom [3]float64
			for i, n := range []int{64, 256, 1024} {
				tree := &Tree{Formula: build(n)}
				if table {
					tree.Premises, tree.Terms = premises, terms
				}
				if err := r.Load(tree); err != nil {
					t.Fatal(err)
				}
				res := r.Online()
				steps := res.Steps
				if name == "or-and" {
					res = r.Decide()
					steps = res.DecideSteps
				}
				if res.Verdict == Unknown || res.Stopped {
					t.Errorf("%s at %d atoms, premises %v: stopped after %d steps", name, n, table, steps)
				}
				perAtom[i] = float64(steps) / float64(n)
			}
			t.Logf("%s, premises %v: steps per atom %.1f %.1f %.1f", name, table, perAtom[0], perAtom[1], perAtom[2])
			if perAtom[2] > 2.5*perAtom[0]+4 {
				t.Errorf("%s, premises %v: steps per atom grew from %.1f to %.1f", name, table, perAtom[0], perAtom[2])
			}
		}
	}
}

// tablePremises are the premises translate.py derives from the probes'
// CREATE TABLE: NOT NULL columns, CHECK (x >= 0), and CHECK (length(s) <= 5).
func tablePremises() ([]*JNode, map[string]JTerm) {
	var p []*JNode
	for _, c := range []string{"id", "p", "q", "r", "s", "w", "x", "y", "z"} {
		p = append(p, &JNode{K: "atom", T: str(c + " IS NULL"), Term: c + " IS NULL", Pos: false})
	}
	p = append(p, atomBound("x", ">=", 0), atomBound("LENGTH(s)", "<=", 5))
	s := "s"
	term := JTerm{F: "Length"}
	term.Args = append(term.Args, struct {
		Term *string `json:"term"`
		Str  *string `json:"str"`
		Int  *int64  `json:"int"`
	}{Term: &s})
	return p, map[string]JTerm{"LENGTH(s)": term}
}

// The sibling-bound shortcut and excluded points give what the full search
// gives: the same verdict and the same redundant leaves, on every shape and
// on each operator under AND and OR.
func TestShortcutsMatchFullSearch(t *testing.T) {
	cases := map[string]*JNode{}
	for name, build := range shapes {
		cases[name] = build(24)
	}
	ops := []string{"<", "<=", ">", ">=", "=", "<>"}
	for _, kind := range []string{"and", "or"} {
		for _, a := range ops {
			for _, b := range ops {
				for _, c := range []int64{4, 5, 6} {
					cases[fmt.Sprintf("x %s 5 %s x %s %d", a, kind, b, c)] = group(kind, atomBound("x", a, 5), atomBound("x", b, c),
						atomBound("y", "<>", c), lin("x - y <= 3", []string{"x", "y"}, []int64{1, -1}, "<=", 3))
				}
			}
		}
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 3000 {
		f := randomPredicate(rng, 3)
		cases[fmt.Sprintf("random %d: %s", i, describe(f))] = f
	}
	full, fast := New(Budget), New(Budget)
	full.noSiblings, full.noExcluded, full.noIncremental = true, true, true
	premise := atomBound("x", ">=", 0)
	for name, f := range cases {
		var premises []*JNode
		if len(name)%3 == 0 {
			premises = append(premises, premise)
		}
		load(t, full, f, premises...)
		load(t, fast, f, premises...)
		a, b := full.Online(), fast.Online()
		if a.Verdict != b.Verdict || !sameLeaves(a.Redundant, b.Redundant) {
			t.Errorf("%s: full search %v %v; with shortcuts %v %v", name, a.Verdict, a.Redundant, b.Verdict, b.Redundant)
		}
	}
}

// sameLeaves compares the leaves two calls found. A group settled alone
// reports its leaves as FALSE (an AND) or TRUE (an OR) where the full search
// can report the other value first, when the leaf's context alone is
// already unsatisfiable and both replacements hold.
func sameLeaves(full, fast []Leaf) bool {
	if len(full) != len(fast) {
		return false
	}
	for i := range full {
		if full[i].Text != fast[i].Text || full[i].AsTrue != fast[i].AsTrue && !full[i].AsTrue {
			return false
		}
	}
	return true
}

// randomPredicate builds a predicate of one-column bounds, a two-column
// difference, opaque atoms, and the constants TRUE and FALSE (an AND and an
// OR with no parts, as translate.py writes them), nested up to depth.
func randomPredicate(rng *rand.Rand, depth int) *JNode {
	if depth == 0 || rng.IntN(3) == 0 {
		switch rng.IntN(7) {
		case 6:
			return group([]string{"and", "or"}[rng.IntN(2)])
		case 0:
			a := []string{"p", "q"}[rng.IntN(2)]
			if rng.IntN(2) == 0 {
				return &JNode{K: "atom", T: str(a), Term: a, Pos: true}
			}
			return &JNode{K: "atom", T: str("NOT " + a), Term: a, Pos: false}
		case 1:
			c := int64(rng.IntN(5))
			return lin(fmt.Sprintf("x - y <= %d", c), []string{"x", "y"}, []int64{1, -1}, "<=", c)
		}
		v := []string{"x", "y"}[rng.IntN(2)]
		op := []string{"<", "<=", ">", ">=", "=", "<>"}[rng.IntN(6)]
		k := []int64{1, 1, 1, 2, -1}[rng.IntN(5)]
		c := int64(rng.IntN(7) - 1)
		return lin(fmt.Sprintf("%d*%s %s %d", k, v, op, c), []string{v}, []int64{k}, op, c)
	}
	kind := []string{"and", "or"}[rng.IntN(2)]
	parts := make([]*JNode, 1+rng.IntN(4))
	for i := range parts {
		parts[i] = randomPredicate(rng, depth-1)
	}
	return group(kind, parts...)
}

func describe(n *JNode) string {
	if n.T != nil {
		return *n.T
	}
	parts := make([]string, len(n.P))
	for i, p := range n.P {
		parts[i] = describe(p)
	}
	return "(" + strings.Join(parts, " "+strings.ToUpper(n.K)+" ") + ")"
}

// Each nogood lookup is paid for by a step the budget counts, so a call
// stopped by the budget has done bounded work however many ORs are open.
func TestNogoodLookupsAreCounted(t *testing.T) {
	r := New(Budget)
	cases := map[string]*JNode{}
	for name, build := range shapes {
		for _, n := range []int{8, 32, 128, 512} {
			cases[fmt.Sprintf("%s at %d atoms", name, n)] = build(n)
		}
	}
	var arms []*JNode
	for k := range 256 {
		arms = append(arms, group("and", atomBound("x", "=", int64(k)), atomBound("y", "=", int64(k))))
	}
	cases["or-and at 512 atoms"] = group("or", arms...)
	for name, f := range cases {
		load(t, r, f)
		before := r.lookups
		res := r.Online()
		if got := r.lookups - before; got > res.Steps {
			t.Errorf("%s: %d nogood lookups for %d counted steps", name, got, res.Steps)
		}
	}
}

func (r *Reference) pushes() int64 {
	n := int64(0)
	for _, s := range r.stacks() {
		n += s.pushed()
	}
	return n
}

func countGroups(n *JNode) int {
	c := 0
	if n.K == "or" || n.K == "and" {
		c = 1
	}
	for _, p := range n.P {
		c += countGroups(p)
	}
	return c
}

// A working set past the arena's capacity ends the call with Unknown and the cap's
// name, never a crash or growth.
func TestCapsGiveUnknown(t *testing.T) {
	cases := map[string]func(r *Reference){
		"literal stack": func(r *Reference) { r.lits.buf = r.lits.buf[:16] },
		"open OR stack": func(r *Reference) { r.ors.buf = r.ors.buf[:4] },
		"bound arena":   func(r *Reference) { r.bounds.buf = r.bounds.buf[:8] },
	}
	for name, shrink := range cases {
		r := New(Budget)
		r.noIncremental = true // the full check is what fills the bound arena
		load(t, r, group("and", shapes["bounds-implied"](64), shapes["valid"](16)))
		shrink(r)
		res := r.Online()
		if res.Verdict != Unknown || !strings.Contains(res.Cap, name) {
			t.Errorf("%s: got verdict %v, cap %q; want Unknown naming the cap", name, res.Verdict, res.Cap)
		}
		if a := testing.AllocsPerRun(3, func() { r.Online() }); a != 0 {
			t.Errorf("%s: %v allocations per capped call", name, a)
		}
	}
	r := New(Budget)
	load(t, r, shapes["cycle"](4))
	r.lits.buf = r.lits.buf[:3]
	if res := r.Online(); res.Verdict != Unknown {
		t.Errorf("capped cycle: got %v", res.Verdict)
	}
}

// The budget stops the search with Unknown.
func TestBudgetGivesUnknown(t *testing.T) {
	r := New(20_000)
	load(t, r, shapes["bounds-unsat"](128))
	if res := r.Online(); res.Verdict != Unsatisfiable {
		t.Fatalf("bounds-unsat at 128 atoms: got %v after %d steps (cap %q); want Unsatisfiable", res.Verdict, res.Steps, res.Cap)
	}
	load(t, r, shapes["cycle"](256))
	if res := r.Online(); res.Verdict != Unknown || res.Cap != "" {
		t.Errorf("cycle at 256 atoms: got %v, cap %q; want Unknown from the budget", res.Verdict, res.Cap)
	}
}

// Past MaxCombinedVariables, theory combination is skipped: the
// contradiction x = 3 AND x % 2 = 0 is missed, never invented, and the
// skip is counted.
func TestCombinationCapMissesButNeverInvents(t *testing.T) {
	r := New(Budget)
	mod := func(extra int) *Tree {
		parts := []*JNode{atomBound("x", "=", 3), atomBound("x % 2", "=", 0)}
		for k := range extra {
			u, v := fmt.Sprintf("v%04d", k), fmt.Sprintf("v%04d", k+1)
			parts = append(parts, lin(u+" < "+v, []string{u, v}, []int64{1, -1}, "<", 0))
		}
		x := "x"
		return &Tree{Formula: group("and", parts...), Terms: map[string]JTerm{
			"x % 2": {F: "Mod", Args: []struct {
				Term *string `json:"term"`
				Str  *string `json:"str"`
				Int  *int64  `json:"int"`
			}{{Term: &x}, {Int: new(int64(2))}}}}}
	}
	if err := r.Load(mod(10)); err != nil {
		t.Fatal(err)
	}
	if res := r.Online(); res.Verdict != Unsatisfiable || res.CombinationSkipped != 0 {
		t.Fatalf("under the cap: got %v with %d skips, want Unsatisfiable", res.Verdict, res.CombinationSkipped)
	}
	if err := r.Load(mod(MaxCombinedVariables)); err != nil {
		t.Fatal(err)
	}
	res := r.Online()
	if res.Verdict != Satisfiable || res.CombinationSkipped == 0 {
		t.Fatalf("past the cap: got %v with %d skips, want Satisfiable with skips counted", res.Verdict, res.CombinationSkipped)
	}
}
