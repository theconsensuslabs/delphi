package reference

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

func atomLeaf(name string, pos bool) *JNode {
	text := name
	if !pos {
		text = "NOT " + name
	}
	return &JNode{K: "atom", T: str(text), Term: name, Pos: pos}
}

// pigeonhole puts n+1 pigeons in n holes: every pigeon in some hole, no hole
// holding two. It is unsatisfiable, and refuting it takes the search
// exponentially many conflicts (Haken 1985), while every OR in it keeps two
// or more arms, so a pass without case splits learns nothing from it.
func pigeonhole(n int) []*JNode {
	at := func(i, j int) string { return fmt.Sprintf("p%d_%d", i, j) }
	var parts []*JNode
	for i := range n + 1 {
		var arms []*JNode
		for j := range n {
			arms = append(arms, atomLeaf(at(i, j), true))
		}
		parts = append(parts, group("or", arms...))
	}
	for j := range n {
		for i := range n + 1 {
			for k := i + 1; k < n+1; k++ {
				parts = append(parts, group("or", atomLeaf(at(i, j), false), atomLeaf(at(k, j), false)))
			}
		}
	}
	return parts
}

// When the search runs out of budget, the answer keeps what the pass without
// case splits proved: an OR whose arms all contradict a bound beside it makes
// the predicate unsatisfiable, and a bound a sibling bound implies is redundant,
// however long the search spends on the pigeonhole beside them.
func TestStoppedSearchKeepsRewrite(t *testing.T) {
	r := New(20_000)

	dead := group("or", atomBound("x", "<", 3), atomBound("x", "<", 4))
	load(t, r, group("and", append([]*JNode{dead}, append(pigeonhole(6), atomBound("x", ">", 5))...)...))
	if res := r.Online(); res.Verdict != Unsatisfiable {
		t.Errorf("dead OR beside a pigeonhole: got %v after %d steps (cap %q); want Unsatisfiable", res.Verdict, res.Steps, res.Cap)
	}

	// The pigeonhole is one guarded leaf, so the pass without case splits
	// spends two checks on it rather than two on each of the 294 atoms inside.
	hole := &JNode{K: "and", T: str("pigeonhole"), P: pigeonhole(6)}
	load(t, r, group("or", hole, group("and", atomBound("x", ">", 5), atomBound("x", ">", 3))))
	res := r.Online()
	found := false
	for _, l := range res.Redundant {
		found = found || l.Text == "x > 3" && l.AsTrue
	}
	if !found {
		t.Errorf("implied bound beside a pigeonhole: got %v with leaves %v after %d steps; want x > 3 redundant as TRUE", res.Verdict, res.Redundant, res.Steps)
	}
	if lines := strings.Join(Lines(res), "\n"); !strings.Contains(lines, "redundant: x > 3, as TRUE") {
		t.Errorf("implied bound beside a pigeonhole: delphi prints %q; want the leaf", lines)
	}
}

// floorCases are every scale shape, the pigeonhole beside a dead OR and
// beside an implied bound, and random predicates.
func floorCases() map[string]*JNode {
	cases := map[string]*JNode{}
	for name, build := range shapes {
		for _, n := range []int{8, 64} {
			cases[fmt.Sprintf("%s at %d atoms", name, n)] = build(n)
		}
	}
	for _, n := range []int{3, 5} {
		dead := group("or", atomBound("x", "<", 3), atomBound("x", "<", 4))
		cases[fmt.Sprintf("dead OR beside pigeonhole %d", n)] = group("and", append([]*JNode{dead}, append(pigeonhole(n), atomBound("x", ">", 5))...)...)
		hole := &JNode{K: "and", T: str("pigeonhole"), P: pigeonhole(n)}
		cases[fmt.Sprintf("implied bound beside pigeonhole %d", n)] = group("or", hole, group("and", atomBound("x", ">", 5), atomBound("x", ">", 3)))
	}
	rng := rand.New(rand.NewPCG(3, 4))
	for i := range 3000 {
		f := randomPredicate(rng, 3)
		cases[fmt.Sprintf("random %d: %s", i, describe(f))] = f
	}
	return cases
}

// The pass without case splits never invents: each verdict it reaches is the
// full search's, and each leaf it finds redundant the full search finds
// too. Where it never needed a split, Online's answer is the full search's
// exactly.
func TestRewritePassAgreesWithSearch(t *testing.T) {
	search, rewrite, online := New(Budget), New(Budget), New(Budget)
	search.noRewrite, rewrite.rewriteOnly = true, true
	for name, f := range floorCases() {
		load(t, search, f)
		load(t, rewrite, f)
		load(t, online, f)
		s, w, o := search.Online(), rewrite.Online(), online.Online()
		if s.Verdict == Unknown || s.Stopped {
			continue // the full search must finish to judge against
		}
		if w.Verdict != Unknown && w.Verdict != s.Verdict {
			t.Errorf("%s: without case splits %v, full search %v", name, w.Verdict, s.Verdict)
		}
		for _, l := range w.Redundant {
			if !hasLeaf(s.Redundant, l.Text) {
				t.Errorf("%s: without case splits %q is redundant, the full search does not find it: %v", name, l.Text, s.Redundant)
			}
		}
		if o.Verdict != s.Verdict || !sameLeaves(s.Redundant, o.Redundant) {
			t.Errorf("%s: full search %v %v; online %v %v", name, s.Verdict, s.Redundant, o.Verdict, o.Redundant)
		}
	}
}

// Whatever budget stops the full search, Online keeps the verdict the pass
// without case splits reached and at least as many redundant leaves.
func TestStoppedSearchNeverLosesRewrite(t *testing.T) {
	stopped := 0
	for _, budget := range []int64{2_000, 8_000, 40_000} {
		rewrite, online := New(budget), New(budget)
		rewrite.rewriteOnly = true
		for name, f := range floorCases() {
			if rewrite.Load(&Tree{Formula: f}) != nil {
				continue // the arena sized from a small budget cannot hold it
			}
			load(t, online, f)
			w, o := rewrite.Online(), online.Online()
			if o.Verdict == Unknown || o.Stopped {
				stopped++
			}
			if w.Verdict != Unknown && o.Verdict != w.Verdict {
				t.Errorf("budget %d, %s: without case splits %v, online %v", budget, name, w.Verdict, o.Verdict)
			}
			if o.Verdict != Unsatisfiable && o.Verdict != Valid && len(o.Redundant) < len(w.Redundant) {
				t.Errorf("budget %d, %s: without case splits %v, online %v", budget, name, w.Redundant, o.Redundant)
			}
		}
	}
	if stopped == 0 {
		t.Fatal("no budget stopped a call, so nothing was tested")
	}
	t.Logf("%d calls stopped", stopped)
}

func hasLeaf(ls []Leaf, text string) bool {
	for _, l := range ls {
		if l.Text == text {
			return true
		}
	}
	return false
}

// When the full search stops before any verdict, and the pass without case
// splits shows the predicate satisfiable before stopping in the leaf search,
// the answer keeps that verdict. A decision trail of no entries stops the
// full search at the first decision, which the pass without case splits never
// makes, and a leaf list of one entry stops that pass at the second leaf.
func TestStoppedSearchKeepsRewriteVerdict(t *testing.T) {
	r := New(Budget)
	// Without case splits, x > 9 AND x < 3 is dead, so x > 5 holds, and under
	// the negation x <= 5, the trail implies the arm x <= 9 of NOT (x > 9 AND x < 3).
	load(t, r, group("or", atomBound("x", ">", 5), group("and", atomBound("x", ">", 9), atomBound("x", "<", 3))))
	r.leaves.buf, r.trail.buf = r.leaves.buf[:1], r.trail.buf[:0]
	res := r.Online()
	if res.Verdict != Satisfiable || len(res.Redundant) != 1 || !res.Stopped {
		t.Errorf("got %v with leaves %v, stopped %v (cap %q); want Satisfiable with one leaf, stopped", res.Verdict, res.Redundant, res.Stopped, res.Cap)
	}
}

// The constants TRUE and FALSE need no case split wherever they sit: where
// the full search finds the predicate unsatisfiable or valid, the pass
// without case splits does too. Showing an OR of two satisfiable arms
// satisfiable takes a split, so there it can give up.
func TestRewritePassFoldsConstants(t *testing.T) {
	b, c := atomBound("x", ">", 5), atomBound("x", "<", 3)
	templates := map[string]func(k func() *JNode) *JNode{
		"K":                      func(k func() *JNode) *JNode { return k() },
		"b AND K":                func(k func() *JNode) *JNode { return group("and", b, k()) },
		"b OR K":                 func(k func() *JNode) *JNode { return group("or", b, k()) },
		"(b AND K) OR c":         func(k func() *JNode) *JNode { return group("or", group("and", b, k()), c) },
		"(K OR K) AND b":         func(k func() *JNode) *JNode { return group("and", group("or", k(), k()), b) },
		"b OR (K AND c)":         func(k func() *JNode) *JNode { return group("or", b, group("and", k(), c)) },
		"(K OR K) OR b":          func(k func() *JNode) *JNode { return group("or", group("or", k(), k()), b) },
		"b AND (c OR (K AND b))": func(k func() *JNode) *JNode { return group("and", b, group("or", c, group("and", k(), b))) },
	}
	search, rewrite := New(Budget), New(Budget)
	search.noRewrite, rewrite.rewriteOnly = true, true
	for name, build := range templates {
		for _, k := range []string{"and", "or"} {
			f := build(func() *JNode { return group(k) })
			load(t, search, f)
			load(t, rewrite, f)
			s, w := search.Decide(), rewrite.Decide()
			decided := s.Verdict == Unsatisfiable || s.Verdict == Valid
			if decided && w.Verdict != s.Verdict || w.Verdict != Unknown && w.Verdict != s.Verdict {
				t.Errorf("%s with K = empty %s: full search %v, without case splits %v", name, strings.ToUpper(k), s.Verdict, w.Verdict)
			}
		}
	}
}
