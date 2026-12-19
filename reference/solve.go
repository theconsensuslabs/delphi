package reference

import (
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

// arenas is where every arena's top stood, to put back on return.
type arenas struct{ lits, pairs, ints, bounds, rows, edges, ids, shapes, shapeHeads, newEqs, allowed int }

func (r *Reference) mark() arenas {
	return arenas{r.lits.n, r.pairs.n, r.ints.n, r.bounds.n, r.rows.n, r.edges.n, r.ids.n, r.shapes.n, r.shapeHeads.n, r.newEqs.n, r.allowed.n}
}

func (r *Reference) release(m arenas) {
	r.lits.n, r.pairs.n, r.ints.n, r.bounds.n, r.rows.n, r.edges.n = m.lits, m.pairs, m.ints, m.bounds, m.rows, m.edges
	r.ids.n, r.shapes.n, r.shapeHeads.n, r.newEqs.n, r.allowed.n = m.ids, m.shapes, m.shapeHeads, m.newEqs, m.allowed
}

// consistent is one theory check of the literals in lits[lo:hi], which end
// at the stack's top: each theory decides the literals it owns, then theory
// combination adds what one implies for another and checks again.
func (r *Reference) consistent(lo, hi int) bool {
	r.enter()
	m := r.mark()
	ok := r.check(lo, hi)
	r.release(m)
	r.depth--
	return ok
}

func (r *Reference) check(lo, hi int) bool {
	r.checks++
	r.step(int64(hi - lo))
	ls := r.lits.buf[lo:hi]

	e := r.next()
	hasStrings, hasLikes, hasIn := false, false, false
	for i := range ls {
		l := &ls[i]
		switch l.kind {
		case kAtom:
			if l.pos {
				r.atomPos[l.term] = e
			} else {
				r.atomNeg[l.term] = e
			}
		case kEq:
			hasStrings = true
		case kLike:
			hasStrings, hasLikes = true, true
		case kIn:
			hasIn = true
		}
	}
	for i := range ls {
		if ls[i].kind == kAtom && r.atomPos[ls[i].term] == e && r.atomNeg[ls[i].term] == e {
			r.note(NoteComplementary)
			return false
		}
	}
	if hasStrings && !r.stringsConsistent(ls) {
		return false
	}
	if hasLikes && !r.likeConsistent(ls) {
		r.note(NoteLike)
		return false
	}
	if hasIn {
		return r.domainConsistent(lo, hi)
	}
	b0 := r.bounds.n
	for i := range ls {
		if ls[i].kind == kLin {
			r.bounds.push(r.normalize(ls[i].pairs, ls[i].op, ls[i].c))
		}
	}
	b1 := r.bounds.n
	if !r.linearConsistent(b0, b1) {
		return false
	}
	x0 := r.bounds.n
	for i := b0; i < b1; i++ {
		if r.bounds.buf[i].state == bTuple {
			r.bounds.push(r.bounds.buf[i])
		}
	}
	x1 := r.bounds.n
	if !r.exchange(x0, x1, lo, hi) {
		return true
	}
	r.step(1)
	r.note(NoteExchange)
	for i := x1; i < r.bounds.n; i++ {
		b := r.bounds.buf[i]
		r.lits.push(lit{kind: kLin, op: b.op, c: b.c, pairs: b.pairs})
	}
	for i := 0; i < r.newEqs.n; i++ {
		f := r.newEqs.buf[i]
		r.lits.push(lit{kind: kEq, pos: true, term: f[0], str: f[1]})
	}
	return r.consistent(lo, r.lits.n)
}

// Integer normalization from the Omega test (Pugh 1991): divide sum k*v op c
// by the coefficients' GCD. The result's terms go at the pair arena's top.
func (r *Reference) normalize(src span, o op, c int64) bound {
	start := r.pairs.n
	for i := src.start; i < src.end(); i++ {
		r.pairs.push(r.pairs.buf[i])
	}
	return r.normalizeTop(start, o, c)
}

// normalizeTop normalizes the terms in pairs[start:], which it owns.
func (r *Reference) normalizeTop(start int, o op, c int64) bound {
	ps := r.pairs.buf[start:r.pairs.n]
	w := 0
	for _, p := range ps {
		if p.k != 0 {
			ps[w] = p
			w++
		}
	}
	ps = ps[:w]
	r.pairs.n = start + w
	if w == 0 {
		r.pairs.n = start
		if evalOp(0, o, c) {
			return bound{state: bTrue}
		}
		return bound{state: bFalse}
	}
	sortPairs(ps)
	g := int64(0)
	for _, p := range ps {
		g = gcd(g, p.k)
	}
	if c%g != 0 && (o == opEQ || o == opNE) {
		if !r.quiet {
			r.note(NoteGCD)
		}
		r.pairs.n = start
		if o == opNE {
			return bound{state: bTrue}
		}
		return bound{state: bFalse}
	}
	switch o {
	case opLT:
		c, o = floorDiv(c-1, g), opLE
	case opLE:
		c = floorDiv(c, g)
	case opGT:
		c, o = -floorDiv(-c-1, g), opGE
	case opGE:
		c = -floorDiv(-c, g)
	default:
		c = floorDiv(c, g)
	}
	if ps[0].k < 0 {
		for i := range ps {
			ps[i].k = -ps[i].k
		}
		o, c = swap[o], -c
	}
	for i := range ps {
		ps[i].k /= g
	}
	return bound{state: bTuple, op: o, c: c, pairs: span{int32(start), int32(w)}}
}

func sortPairs(ps []pair) {
	for i := 1; i < len(ps); i++ {
		if ps[i].v < ps[i-1].v {
			slices.SortFunc(ps, func(a, b pair) int { return int(a.v - b.v) })
			return
		}
	}
}

func gcd(a, b int64) int64 {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func evalOp(a int64, o op, b int64) bool {
	switch o {
	case opLT:
		return a < b
	case opLE:
		return a <= b
	case opGT:
		return a > b
	case opGE:
		return a >= b
	case opEQ:
		return a == b
	}
	return a != b
}

func mul(a, b int64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	p := a * b
	if p/b != a || (a == -1 && b == math.MinInt64) || (b == -1 && a == math.MinInt64) {
		panic(errOverflow)
	}
	return p
}

func add(a, b int64) int64 {
	s := a + b
	if (s > a) != (b > 0) {
		panic(errOverflow)
	}
	return s
}

func (r *Reference) boundAt(i int) *bound { return &r.bounds.buf[i] }

// pairOf reads a bound as u - v, or u - ZERO for one unit variable.
func (r *Reference) pairOf(b *bound) (u, v int32, ok bool) {
	ps := r.pairs.buf[b.pairs.start:b.pairs.end()]
	if len(ps) == 1 && ps[0].k == 1 {
		return ps[0].v, r.zero, true
	}
	if len(ps) == 2 && ps[0].k == 1 && ps[1].k == -1 {
		return ps[0].v, ps[1].v, true
	}
	return 0, 0, false
}

func (r *Reference) sameBound(a, b *bound) bool {
	if a.state != b.state || a.op != b.op || a.c != b.c || a.pairs.n != b.pairs.n {
		return false
	}
	for i := int32(0); i < a.pairs.n; i++ {
		if r.pairs.buf[a.pairs.start+i] != r.pairs.buf[b.pairs.start+i] {
			return false
		}
	}
	return true
}

// linearConsistent decides bounds[lo:hi], leaving them as it found them.
func (r *Reference) linearConsistent(lo, hi int) bool {
	for i := lo; i < hi; i++ {
		if r.bounds.buf[i].state == bFalse {
			return false
		}
	}
	m := r.bounds.n
	for i := lo; i < hi; i++ {
		if r.bounds.buf[i].state != bTrue {
			r.bounds.push(r.bounds.buf[i])
		}
	}
	ok := r.linear(m, r.bounds.n)
	r.bounds.n = m
	return ok
}

// linear decides bounds[lo:hi], all tuples. `<>` is split into < or > only
// when the solution found without it breaks it. Differences go to
// Bellman-Ford, anything wider to omega.
func (r *Reference) linear(lo, hi int) bool {
	r.enter()
	defer func() { r.depth-- }()
	allPairs := true
	for i := lo; i < hi; i++ {
		if _, _, ok := r.pairOf(r.boundAt(i)); !ok {
			allPairs = false
			break
		}
	}
	if !allPairs {
		for i := lo; i < hi; i++ {
			if r.bounds.buf[i].op == opNE {
				return r.split(lo, hi, i)
			}
		}
		return r.omega(lo, hi)
	}
	if hi > lo {
		r.note(NoteBellmanFord)
	}
	if !r.shortestPaths(lo, hi) {
		return false
	}
	if r.firstBroken(lo, hi, 0) < 0 {
		return true
	}
	if r.noExcluded {
		return r.split(lo, hi, r.firstBroken(lo, hi, 0))
	}
	d, ok := r.excludedPoints(lo, hi)
	if !ok {
		return false
	}
	if i := r.firstBroken(lo, hi, d); i >= 0 {
		return r.split(lo, hi, i)
	}
	return true
}

// firstBroken is the first `<>` in bounds[lo:hi] that the Bellman-Ford
// solution breaks, leaving out variables stamped d in decidedAt, or -1.
func (r *Reference) firstBroken(lo, hi int, d uint32) int {
	for i := lo; i < hi; i++ {
		b := r.boundAt(i)
		if b.op != opNE {
			continue
		}
		u, v, _ := r.pairOf(b)
		if (d == 0 || r.decidedAt[u] != d) && r.model(u)-r.model(v) == b.c {
			return i
		}
	}
	return -1
}

// excludedPoints decides each variable that bounds[lo:hi] bound only
// against constants: it can take any value in the variable's range except the points
// `<>` excludes, so it needs no case split. It stamps those variables in
// decidedAt and returns the stamp, with ok false when one has no value.
func (r *Reference) excludedPoints(lo, hi int) (stamp uint32, ok bool) {
	p := r.next()
	for i := lo; i < hi; i++ {
		if ps := r.boundAt(i).pairs; ps.n == 2 {
			for _, q := range r.pairs.buf[ps.start:ps.end()] {
				r.pairedAt[q.v] = p
			}
		}
	}
	e0 := r.edges.n
	defer func() { r.edges.n = e0 }()
	for i := lo; i < hi; i++ {
		b := r.boundAt(i)
		if b.pairs.n != 1 {
			continue
		}
		u := r.pairs.buf[b.pairs.start].v
		if r.pairedAt[u] == p {
			continue
		}
		if b.op == opNE {
			r.edges.push(edge{from: u, w: b.c})
		}
		if b.op == opLE || b.op == opEQ {
			if r.hiAt[u] != p || b.c < r.hiV[u] {
				r.hiAt[u], r.hiV[u] = p, b.c
			}
		}
		if b.op == opGE || b.op == opEQ {
			if r.loAt[u] != p || b.c > r.loV[u] {
				r.loAt[u], r.loV[u] = p, b.c
			}
		}
	}
	points := r.edges.buf[e0:r.edges.n]
	if len(points) == 0 {
		return p, true
	}
	slices.SortFunc(points, func(a, b edge) int {
		if a.from != b.from {
			return int(a.from - b.from)
		}
		return cmpInt(a.w, b.w)
	})
	distinct := int64(0)
	for i := range points {
		if i == 0 || points[i] != points[i-1] {
			distinct++
		}
	}
	r.step(distinct)
	r.note(NoteExcludedPoints)
	ok = true
	for i := 0; i < len(points); {
		u, in := points[i].from, int64(0)
		for ; i < len(points) && points[i].from == u; i++ {
			c := points[i].w
			if (i == 0 || points[i] != points[i-1]) && r.loAt[u] == p && r.hiAt[u] == p && r.loV[u] <= c && c <= r.hiV[u] {
				in++
			}
		}
		r.decidedAt[u] = p
		if r.loAt[u] == p && r.hiAt[u] == p {
			if width := r.hiV[u] - r.loV[u]; width >= 0 && in > width {
				ok = false
			}
		}
	}
	return p, ok
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// split replaces bounds[i], a `<>`, by < and then by >, in place.
func (r *Reference) split(lo, hi, i int) bool {
	r.step(1)
	r.note(NoteSplit)
	saved := r.bounds.buf[i]
	copy(r.bounds.buf[i:hi-1], r.bounds.buf[i+1:hi])
	ok := false
	for _, side := range [2]op{opLT, opGT} {
		pairs := r.pairs.n
		r.bounds.buf[hi-1] = r.normalize(saved.pairs, side, saved.c)
		ok = r.linear(lo, hi)
		r.pairs.n = pairs
		if ok {
			break
		}
	}
	copy(r.bounds.buf[i+1:hi], r.bounds.buf[i:hi-1])
	r.bounds.buf[i] = saved
	return ok
}

func (r *Reference) model(u int32) int64 {
	if r.distSeen[u] == r.distAt {
		return r.dist[u]
	}
	return 0
}

// edgesOf writes the graph of the difference bounds in bounds[lo:hi]: an
// edge v -> u of weight c for each u - v <= c.
func (r *Reference) edgesOf(lo, hi int) {
	for i := lo; i < hi; i++ {
		b := r.boundAt(i)
		if b.op == opNE {
			continue
		}
		u, v, ok := r.pairOf(b)
		if !ok {
			continue
		}
		if b.op == opLE || b.op == opEQ {
			r.edges.push(edge{v, u, b.c})
		}
		if b.op == opGE || b.op == opEQ {
			r.edges.push(edge{u, v, -b.c})
		}
	}
}

// Difference logic (Cotton and Maler 2006): Bellman-Ford finds a negative
// cycle, or else a solution, which model reads.
func (r *Reference) shortestPaths(lo, hi int) bool {
	e0 := r.edges.n
	r.edgesOf(lo, hi)
	edges := r.edges.buf[e0:r.edges.n]
	e := r.next()
	r.distAt = e
	nodes := 0
	for _, ed := range edges {
		for _, n := range [2]int32{ed.from, ed.to} {
			if r.distSeen[n] != e {
				r.distSeen[n], r.dist[n] = e, 0
				nodes++
			}
		}
	}
	defer func() { r.edges.n = e0 }()
	for range nodes + 1 {
		r.step(int64(len(edges)))
		changed := false
		for _, ed := range edges {
			if d := r.dist[ed.from] + ed.w; d < r.dist[ed.to] {
				r.dist[ed.to], changed = d, true
			}
		}
		if !changed {
			return true
		}
	}
	return false
}

const inf = math.MaxInt64

// distances runs Floyd-Warshall over the difference bounds in
// bounds[lo:hi]: d(a, b) is the tightest c with b - a <= c. It returns
// false when there are more than MaxCombinedVariables variables.
func (r *Reference) distances(lo, hi int) bool {
	e0 := r.edges.n
	r.edgesOf(lo, hi)
	defer func() { r.edges.n = e0 }()
	e := r.next()
	r.fwAt = e
	r.fwN = 0
	for _, ed := range r.edges.buf[e0:r.edges.n] {
		for _, n := range [2]int32{ed.from, ed.to} {
			if r.fwSeen[n] != e {
				if r.fwN == MaxCombinedVariables {
					r.fwAt = r.next()
					return false
				}
				r.fwSeen[n], r.fwIdx[n] = e, int32(r.fwN)
				r.fwNodes[r.fwN] = n
				r.fwN++
			}
		}
	}
	n := r.fwN
	d := r.fw
	for a := range n {
		for b := range n {
			d[a*MaxCombinedVariables+b] = inf
		}
		d[a*MaxCombinedVariables+a] = 0
	}
	for _, ed := range r.edges.buf[e0:r.edges.n] {
		at := int(r.fwIdx[ed.from])*MaxCombinedVariables + int(r.fwIdx[ed.to])
		d[at] = min(d[at], ed.w)
	}
	for k := range n {
		r.step(int64(n * n))
		for a := range n {
			ak := d[a*MaxCombinedVariables+k]
			if ak == inf {
				continue
			}
			for b := range n {
				kb := d[k*MaxCombinedVariables+b]
				if kb != inf && ak+kb < d[a*MaxCombinedVariables+b] {
					d[a*MaxCombinedVariables+b] = ak + kb
				}
			}
		}
	}
	return true
}

func (r *Reference) inD(u int32) bool { return r.fwSeen[u] == r.fwAt }

func (r *Reference) d(a, b int32) int64 {
	return r.fw[int(r.fwIdx[a])*MaxCombinedVariables+int(r.fwIdx[b])]
}

// Linear integer arithmetic past differences, after the Omega test (Pugh
// 1991): eliminate an equality with a unit coefficient, else take the
// Fourier-Motzkin real shadow, which can miss a contradiction but never
// invents one.
func (r *Reference) omega(lo, hi int) bool {
	for i := lo; i < hi; i++ {
		eq := *r.boundAt(i)
		if eq.op != opEQ {
			continue
		}
		unit, k := int32(-1), int64(0)
		for _, p := range r.pairs.buf[eq.pairs.start:eq.pairs.end()] {
			if p.k == 1 || p.k == -1 {
				unit, k = p.v, p.k
				break
			}
		}
		if unit < 0 {
			continue
		}
		r.note(NoteEqualityElimination)
		m := r.mark()
		b0 := r.bounds.n
		for j := lo; j < hi; j++ {
			if j != i {
				r.bounds.push(r.substitute(r.boundAt(j), &eq, unit, k))
			}
		}
		ok := r.linearConsistent(b0, r.bounds.n)
		r.release(m)
		return ok
	}
	r.note(NoteFourierMotzkin)
	m := r.mark()
	defer r.release(m)
	rlo := r.rows.n
	for i := lo; i < hi; i++ {
		r.upper(r.boundAt(i))
	}
	for r.rows.n > rlo {
		rhi := r.rows.n
		v := r.pairs.buf[r.rows.buf[rlo].pairs.start].v
		// Rows with v positive, then negative, go above the live rows; the
		// rest close up below.
		pos0 := r.rows.n
		for i := rlo; i < rhi; i++ {
			if r.coefficient(&r.rows.buf[i], v) > 0 {
				r.rows.push(r.rows.buf[i])
			}
		}
		neg0 := r.rows.n
		for i := rlo; i < rhi; i++ {
			if r.coefficient(&r.rows.buf[i], v) < 0 {
				r.rows.push(r.rows.buf[i])
			}
		}
		neg1 := r.rows.n
		kept := rlo
		for i := rlo; i < rhi; i++ {
			if r.coefficient(&r.rows.buf[i], v) == 0 {
				r.rows.buf[kept] = r.rows.buf[i]
				kept++
			}
		}
		r.step(int64(neg0-pos0) * int64(neg1-neg0))
		new0 := r.rows.n
		for p := pos0; p < neg0; p++ {
			for n := neg0; n < neg1; n++ {
				rp, rn := r.rows.buf[p], r.rows.buf[n]
				a, b := r.coefficient(&rp, v), -r.coefficient(&rn, v)
				start := r.pairs.n
				r.combine(&rp, &rn, v, a, b)
				nb := r.normalizeTop(start, opLE, add(mul(b, rp.c), mul(a, rn.c)))
				if nb.state == bFalse {
					return false
				}
				r.step(1)
				if nb.state == bTuple {
					r.upper(&nb)
				}
			}
		}
		count := r.rows.n - new0
		copy(r.rows.buf[kept:kept+count], r.rows.buf[new0:r.rows.n])
		r.rows.n = kept + count
	}
	return true
}

// upper writes a bound as rows sum <= c.
func (r *Reference) upper(b *bound) {
	if b.op == opLE || b.op == opEQ {
		r.rows.push(row{pairs: b.pairs, c: b.c})
	}
	if b.op == opGE || b.op == opEQ {
		r.rows.push(row{pairs: b.pairs, neg: true, c: -b.c})
	}
}

func (r *Reference) coefficient(w *row, v int32) int64 {
	for _, p := range r.pairs.buf[w.pairs.start:w.pairs.end()] {
		if p.v == v {
			if w.neg {
				return -p.k
			}
			return p.k
		}
		if p.v > v {
			break
		}
	}
	return 0
}

// combine writes b*p + a*n without v at the pair arena's top.
func (r *Reference) combine(p, n *row, v int32, a, b int64) {
	ps, ns := r.pairs.buf[p.pairs.start:p.pairs.end()], r.pairs.buf[n.pairs.start:n.pairs.end()]
	sp, sn := int64(1), int64(1)
	if p.neg {
		sp = -1
	}
	if n.neg {
		sn = -1
	}
	i, j := 0, 0
	for i < len(ps) || j < len(ns) {
		var u int32
		var kp, kn int64
		switch {
		case j == len(ns) || (i < len(ps) && ps[i].v < ns[j].v):
			u, kp = ps[i].v, sp*ps[i].k
			i++
		case i == len(ps) || ns[j].v < ps[i].v:
			u, kn = ns[j].v, sn*ns[j].k
			j++
		default:
			u, kp, kn = ps[i].v, sp*ps[i].k, sn*ns[j].k
			i++
			j++
		}
		if u != v {
			r.pairs.push(pair{u, add(mul(b, kp), mul(a, kn))})
		}
	}
}

// substitute solves eq for unit (coefficient k, which is 1 or -1) and puts
// the solution into t.
func (r *Reference) substitute(t, eq *bound, unit int32, k int64) bound {
	ts, es := r.pairs.buf[t.pairs.start:t.pairs.end()], r.pairs.buf[eq.pairs.start:eq.pairs.end()]
	m := int64(0)
	for _, p := range ts {
		if p.v == unit {
			m = p.k
		}
	}
	mk := mul(m, k)
	start := r.pairs.n
	i, j := 0, 0
	for i < len(ts) || j < len(es) {
		switch {
		case j == len(es) || (i < len(ts) && ts[i].v < es[j].v):
			if ts[i].v != unit {
				r.pairs.push(ts[i])
			}
			i++
		case i == len(ts) || es[j].v < ts[i].v:
			if es[j].v != unit {
				r.pairs.push(pair{es[j].v, -mul(mk, es[j].k)})
			}
			j++
		default:
			if ts[i].v != unit {
				r.pairs.push(pair{ts[i].v, add(ts[i].k, -mul(mk, es[j].k))})
			}
			i++
			j++
		}
	}
	return r.normalizeTop(start, t.op, add(t.c, -mul(mk, eq.c)))
}

// Strings: two equalities on one term must agree, each LIKE on that term
// must match the value, and lower() never returns an uppercase letter.
func (r *Reference) stringsConsistent(ls []lit) bool {
	e := r.next()
	for i := range ls {
		l := &ls[i]
		if l.kind != kEq || !l.pos {
			continue
		}
		if r.strSeen[l.term] == e {
			if r.strVal[l.term] != l.str {
				r.note(NoteStringEquality)
				return false
			}
		} else {
			r.strSeen[l.term], r.strVal[l.term] = e, l.str
		}
	}
	for _, k := range [2]kind{kEq, kLike} {
		for i := range ls {
			l := &ls[i]
			if l.kind == k && l.pos && r.isLower[l.term] && r.strUpcase[l.str] {
				r.note(NoteLowerRange)
				return false
			}
		}
	}
	for i := range ls {
		l := &ls[i]
		if (l.kind != kEq && l.kind != kLike) || r.strSeen[l.term] != e {
			continue
		}
		v := r.strVal[l.term]
		same := v == l.str
		if l.kind == kLike {
			same = likeMatch(r.strs[l.str], r.strs[v])
		}
		if same != l.pos {
			r.note(NoteStringEquality)
			return false
		}
	}
	return true
}

// likeMatch reports whether s matches the LIKE pattern p: % matches any run
// of characters and _ any one, and neither matches a newline.
func likeMatch(p, s string) bool {
	pi, si := 0, 0
	starP, starS := -1, 0
	for si < len(s) {
		c, cw := utf8.DecodeRuneInString(s[si:])
		if pi < len(p) {
			pc, pw := utf8.DecodeRuneInString(p[pi:])
			switch {
			case pc == '%':
				starP, starS = pi+1, si
				pi++
				continue
			case (pc == '_' && c != '\n') || pc == c:
				pi += pw
				si += cw
				continue
			}
		}
		if starP < 0 {
			return false
		}
		sc, sw := utf8.DecodeRuneInString(s[starS:])
		if sc == '\n' {
			return false
		}
		starS += sw
		pi, si = starP, starS
	}
	for pi < len(p) && p[pi] == '%' {
		pi++
	}
	return pi == len(p)
}

// LIKE: a pattern with c inside one of the pattern's literal runs implies %c%; two
// prefixes a% and b% exclude each other unless one starts the other.
func (r *Reference) likeConsistent(ls []lit) bool {
	for i := range ls {
		a := &ls[i]
		if a.kind != kLike || !a.pos {
			continue
		}
		for j := range ls {
			b := &ls[j]
			if b.kind != kLike || a.term != b.term {
				continue
			}
			p, q := r.strs[a.str], r.strs[b.str]
			if !b.pos && (p == q || inRun(q, p)) {
				return false
			}
			if b.pos && len(p) > 0 && len(q) > 0 && p[len(p)-1] == '%' && q[len(q)-1] == '%' &&
				strings.IndexByte(p[:len(p)-1], '%') < 0 && strings.IndexByte(q[:len(q)-1], '%') < 0 && strings.IndexByte(p, '_') < 0 && strings.IndexByte(q, '_') < 0 {
				pp, qq := p[:len(p)-1], q[:len(q)-1]
				if !(strings.HasPrefix(pp, qq) || strings.HasPrefix(qq, pp)) {
					return false
				}
			}
		}
	}
	return true
}

// core is c for a pattern %c% whose c has no wildcard; ok is false otherwise.
func core(q string) (c string, ok bool) {
	if len(q) > 1 && q[0] == '%' && q[len(q)-1] == '%' {
		inner := q[1 : len(q)-1]
		if strings.IndexByte(inner, '%') < 0 && strings.IndexByte(inner, '_') < 0 {
			return inner, true
		}
	}
	return "", false
}

// inRun reports whether q is %c% and c lies inside one run of p between
// wildcards.
func inRun(q, p string) bool {
	c, ok := core(q)
	if !ok {
		return false
	}
	start := 0
	for i := 0; i <= len(p); i++ {
		if i == len(p) || p[i] == '%' || p[i] == '_' {
			if strings.Contains(p[start:i], c) {
				return true
			}
			start = i + 1
		}
	}
	return false
}

// Finite domains: intersect the IN sets, remove what NOT IN and the
// variable's own bounds exclude, then try each value left for the variable
// with the fewest.
func (r *Reference) domainConsistent(lo, hi int) bool {
	rlo := r.lits.n
	for i := lo; i < hi; i++ {
		if r.lits.buf[i].kind != kIn {
			r.lits.push(r.lits.buf[i])
		}
	}
	e := r.next()
	a0 := r.allowed.n
	for _, positive := range [2]bool{true, false} {
		for i := lo; i < hi; i++ {
			l := r.lits.buf[i]
			if l.kind != kIn || l.pos != positive {
				continue
			}
			has := r.slotSeen[l.term] == e
			switch {
			case positive && has:
				d := &r.allowed.buf[r.slot[l.term]]
				d.vals = r.intersect(d.vals, l.ints, false)
			case positive:
				r.slotSeen[l.term], r.slot[l.term] = e, int32(r.allowed.n)
				r.allowed.push(domain{l.term, l.ints})
			case has:
				d := &r.allowed.buf[r.slot[l.term]]
				d.vals = r.intersect(d.vals, l.ints, true)
			default:
				p := int32(r.pairs.n)
				r.pairs.push(pair{l.term, 1})
				for j := l.ints.start; j < l.ints.end(); j++ {
					r.lits.push(lit{kind: kLin, op: opNE, c: r.ints.buf[j], pairs: span{p, 1}})
				}
			}
		}
	}
	for i := rlo; i < r.lits.n; i++ {
		l := r.lits.buf[i]
		if l.kind != kLin {
			continue
		}
		pairs := r.pairs.n
		b := r.normalize(l.pairs, l.op, l.c)
		r.pairs.n = pairs
		if b.state != bTuple || b.pairs.n != 1 {
			continue
		}
		p := r.pairs.buf[b.pairs.start]
		if p.k != 1 || r.slotSeen[p.v] != e {
			continue
		}
		d := &r.allowed.buf[r.slot[p.v]]
		start := int32(r.ints.n)
		for j := d.vals.start; j < d.vals.end(); j++ {
			if evalOp(r.ints.buf[j], b.op, b.c) {
				r.ints.push(r.ints.buf[j])
			}
		}
		d.vals = span{start, int32(r.ints.n) - start}
	}
	r.note(NoteFiniteDomains)
	domains := r.allowed.buf[a0:r.allowed.n]
	for _, d := range domains {
		if d.vals.n == 0 {
			return false
		}
	}
	if len(domains) == 0 {
		return r.consistent(rlo, r.lits.n)
	}
	t := 0
	for i, d := range domains {
		if d.vals.n < domains[t].vals.n {
			t = i
		}
	}
	for i, d := range domains {
		if i != t {
			r.lits.push(lit{kind: kIn, pos: true, term: d.term, ints: d.vals})
		}
	}
	chosen := domains[t]
	p := int32(r.pairs.n)
	r.pairs.push(pair{chosen.term, 1})
	for j := chosen.vals.start; j < chosen.vals.end(); j++ {
		r.lits.push(lit{kind: kLin, op: opEQ, c: r.ints.buf[j], pairs: span{p, 1}})
		ok := r.consistent(rlo, r.lits.n)
		r.lits.n--
		if ok {
			return true
		}
	}
	return false
}

// intersect returns a's values that are in b, or with without, not in b.
func (r *Reference) intersect(a, b span, without bool) span {
	start := int32(r.ints.n)
	j := b.start
	for i := a.start; i < a.end(); i++ {
		x := r.ints.buf[i]
		for j < b.end() && r.ints.buf[j] < x {
			j++
		}
		in := j < b.end() && r.ints.buf[j] == x
		if in != without {
			r.ints.push(x)
		}
	}
	return span{start, int32(r.ints.n) - start}
}

// Theory combination (Nelson and Oppen 1979): each theory reports which
// terms equal a constant and which equal each other; congruence makes f(a)
// = f(b) when a = b, and evaluation gives f(a) a value when every argument
// has one. The facts that are new go on the bound stack above x1 and in
// newEqs; exchange reports whether there are any.
func (r *Reference) exchange(x0, x1, lo, hi int) bool {
	ls := r.lits.buf[lo:hi]
	num := r.next()
	for i := x0; i < x1; i++ {
		b := r.boundAt(i)
		for _, p := range r.pairs.buf[b.pairs.start:b.pairs.end()] {
			r.numSeen[p.v] = num
		}
	}
	seen := r.next()
	i0 := r.ids.n
	addFunction := func(t int32) {
		if r.fn[t] >= 0 && r.fnSeen[t] != seen {
			r.fnSeen[t] = seen
			r.ids.push(t)
		}
	}
	for i := x0; i < x1; i++ {
		b := r.boundAt(i)
		for _, p := range r.pairs.buf[b.pairs.start:b.pairs.end()] {
			addFunction(p.v)
		}
	}
	for i := range ls {
		if ls[i].kind == kEq || ls[i].kind == kLike {
			addFunction(ls[i].term)
		}
	}
	functions := r.ids.buf[i0:r.ids.n]
	if len(functions) == 0 {
		return false
	}
	slices.Sort(functions)
	if !r.distances(x0, x1) {
		r.skipped++
		return false
	}
	strs := r.next()
	for i := range ls {
		if ls[i].kind == kEq && ls[i].pos {
			r.exSeen[ls[i].term], r.exVal[ls[i].term] = strs, ls[i].str
		}
	}
	zeroIn := r.inD(r.zero)
	for _, t := range functions {
		fn := r.funcs[r.fn[t]]
		args := r.fargs[fn.args.start:fn.args.end()]
		if fn.code == fnMod && len(args) >= 2 && args[1].kind == argInt && args[0].kind == argTerm && args[1].v != 0 {
			a, m := int32(args[0].v), args[1].v
			if m < 0 {
				m = -m
			}
			low := func(u int32) int64 {
				if !r.inD(u) || !zeroIn || r.d(u, r.zero) == inf {
					return math.MinInt64
				}
				return -r.d(u, r.zero)
			}
			high := func(u int32) int64 {
				if !r.inD(u) || !zeroIn {
					return inf
				}
				return r.d(r.zero, u)
			}
			r.modulo(t, opLE, m-1, true, x0, x1)
			r.modulo(t, opGE, 1-m, true, x0, x1)
			r.modulo(t, opGE, 0, low(a) >= 0, x0, x1)
			r.modulo(t, opLE, 0, high(a) <= 0, x0, x1)
			r.modulo(a, opGE, 1, low(t) >= 1, x0, x1)
			r.modulo(a, opLE, -1, high(t) <= -1, x0, x1)
		}
		s0 := int32(r.shapes.n)
		for _, x := range args {
			r.shapes.push(r.resolve(x, strs, zeroIn))
		}
		shape := span{s0, int32(r.shapes.n) - s0}
		twin := t
		for h := 0; h < r.shapeHeads.n; h++ {
			head := r.shapeHeads.buf[h]
			if head.name == fn.name && r.sameArgs(head.args, shape) {
				twin = head.term
				break
			}
		}
		if twin == t {
			r.shapeHeads.push(shapeHead{fn.name, shape, t})
		}
		r.implied(t, fn, shape, twin, num, x0, x1, lo, hi)
	}
	return r.bounds.n > x1 || r.newEqs.n > 0
}

// modulo adds the bound v op c when it holds and is new: SQL's a % m has
// the sign of a and is smaller than m in magnitude.
func (r *Reference) modulo(v int32, o op, c int64, when bool, x0, x1 int) {
	if !when {
		return
	}
	start := r.pairs.n
	r.pairs.push(pair{v, 1})
	b := r.normalizeTop(start, o, c)
	for i := x0; i < r.bounds.n; i++ {
		if r.sameBound(r.boundAt(i), &b) {
			r.pairs.n = start
			return
		}
	}
	r.bounds.push(b)
}

// resolve gives a function argument as a constant when the literals fix it,
// or else as the smallest term the difference bounds make equal to it.
func (r *Reference) resolve(x arg, strs uint32, zeroIn bool) arg {
	if x.kind != argTerm {
		return x
	}
	t := int32(x.v)
	if r.exSeen[t] != strs && !r.inD(t) {
		return x
	}
	if r.exSeen[t] == strs {
		return arg{argStr, int64(r.exVal[t])}
	}
	if zeroIn {
		a, b := r.d(r.zero, t), r.d(t, r.zero)
		if a != inf && b != inf && a == -b {
			return arg{argInt, a}
		}
	}
	best := int32(-1)
	for i := 0; i < r.fwN; i++ {
		y := r.fwNodes[i]
		if (best < 0 || y < best) && r.d(t, y) == 0 && r.d(y, t) == 0 {
			best = y
		}
	}
	return arg{argTerm, int64(best)}
}

func (r *Reference) sameArgs(a, b span) bool {
	if a.n != b.n {
		return false
	}
	for i := int32(0); i < a.n; i++ {
		if r.shapes.buf[a.start+i] != r.shapes.buf[b.start+i] {
			return false
		}
	}
	return true
}

// implied adds what evaluation or congruence says about function term t.
func (r *Reference) implied(t int32, fn function, shape span, twin int32, num uint32, x0, x1, lo, hi int) {
	args := r.shapes.buf[shape.start:shape.end()]
	allConst := true
	for _, a := range args {
		allConst = allConst && a.kind != argTerm
	}
	if fn.code != fnOther && allConst {
		value, str, ok := int64(0), int32(-1), false
		switch {
		case (fn.code == fnMod || fn.code == fnMul) && len(args) == 2 && args[0].kind == argInt && args[1].kind == argInt:
			if fn.code == fnMul {
				value, ok = mul(args[0].v, args[1].v), true
			} else if args[1].v != 0 {
				value, ok = args[0].v%args[1].v, true
			}
		case (fn.code == fnLower || fn.code == fnUpper) && len(args) == 1 && args[0].kind == argStr:
			str = r.strLower[args[0].v]
			if fn.code == fnUpper {
				str = r.strUpper[args[0].v]
			}
		case fn.code == fnLength && len(args) == 1 && args[0].kind == argStr:
			value, ok = r.strLen[args[0].v], true
		}
		if ok {
			start := r.pairs.n
			r.pairs.push(pair{t, 1})
			r.addFact(r.normalizeTop(start, opEQ, value), start, x0, x1)
		}
		if str >= 0 {
			for i := lo; i < hi; i++ {
				l := &r.lits.buf[i]
				if l.kind == kEq && l.pos && l.term == t && l.str == str {
					return
				}
			}
			r.newEqs.push([2]int32{t, str})
		}
		return
	}
	if twin != t && r.numSeen[t] == num && r.numSeen[twin] == num {
		start := r.pairs.n
		r.pairs.push(pair{min(t, twin), 1})
		r.pairs.push(pair{max(t, twin), -1})
		r.addFact(r.normalizeTop(start, opEQ, 0), start, x0, x1)
	}
}

// addFact keeps b unless the bounds the check began with hold it already.
func (r *Reference) addFact(b bound, start, x0, x1 int) {
	for i := x0; i < x1; i++ {
		if r.sameBound(r.boundAt(i), &b) {
			r.pairs.n = start
			return
		}
	}
	r.bounds.push(b)
}

// Incremental bounds. While every literal on the trail bounds one variable
// against a constant or asserts an opaque atom, the trail is consistent
// exactly when each variable's integer range, less the points `<>`
// excludes, is nonempty and no atom is both true and false. assume keeps
// that state as literals join the trail and an undo log takes it back, so a
// decision costs a check of the literals it adds, not of the whole trail.
// A variable that is a function term or a function's argument takes part
// in theory combination, so a literal on one goes to the full check.

type undo struct {
	what uint8
	i    int32
	v    int64
	at   uint32
}

const (
	undoLo uint8 = iota
	undoHi
	undoPos
	undoNeg
	undoPoints
	undoSlot
)

// assume adds l to the incremental bounds. simple is false when l is not
// a literal they decide, and empty reports that l left its variable with no
// value, or its atom both true and false.
func (r *Reference) assume(l lit) (empty, simple bool) {
	switch {
	case l.kind == kAtom && !r.special[l.term]:
		own, other, what := r.fPos, r.fNeg, undoPos
		if !l.pos {
			own, other, what = r.fNeg, r.fPos, undoNeg
		}
		if own[l.term] != r.fe {
			r.undos.push(undo{what: what, i: l.term, at: own[l.term]})
			own[l.term] = r.fe
		}
		if other[l.term] == r.fe {
			r.note(NoteComplementary)
			return true, true
		}
		return false, true
	case l.kind != kLin || l.pairs.n > 1:
		return false, false
	}
	k, u := int64(0), int32(0)
	if l.pairs.n == 1 {
		p := r.pairs.buf[l.pairs.start]
		k, u = p.k, p.v
	}
	if k == 0 {
		return !evalOp(0, l.op, l.c), true
	}
	if r.special[u] {
		return false, false
	}
	o, c, g := l.op, l.c, k
	if g < 0 {
		g = -g
	}
	// The normalization of normalizeTop, for one variable.
	if c%g != 0 && (o == opEQ || o == opNE) {
		r.note(NoteGCD)
		return o == opEQ, true
	}
	switch o {
	case opLT:
		c, o = floorDiv(c-1, g), opLE
	case opLE:
		c = floorDiv(c, g)
	case opGT:
		c, o = -floorDiv(-c-1, g), opGE
	case opGE:
		c = -floorDiv(-c, g)
	default:
		c = floorDiv(c, g)
	}
	if k < 0 {
		o, c = swap[o], -c
	}
	r.note(NoteBellmanFord)
	if (o == opLE || o == opEQ) && (r.fHiAt[u] != r.fe || c < r.fHi[u]) {
		r.undos.push(undo{what: undoHi, i: u, v: r.fHi[u], at: r.fHiAt[u]})
		r.fHi[u], r.fHiAt[u] = c, r.fe
	}
	if (o == opGE || o == opEQ) && (r.fLoAt[u] != r.fe || c > r.fLo[u]) {
		r.undos.push(undo{what: undoLo, i: u, v: r.fLo[u], at: r.fLoAt[u]})
		r.fLo[u], r.fLoAt[u] = c, r.fe
	}
	if o == opNE {
		s, found := r.point(u, c)
		if !found {
			r.htVar[s], r.htVal[s], r.htCnt[s], r.htAt[s] = u, c, 0, r.fe
			n := int64(0)
			if r.fPtsAt[u] == r.fe {
				n = int64(r.fPts[u])
			}
			r.undos.push(undo{what: undoPoints, i: u, v: n, at: r.fPtsAt[u]})
			r.fPts[u], r.fPtsAt[u] = int32(n+1), r.fe
		}
		r.htCnt[s]++
		r.undos.push(undo{what: undoSlot, i: s})
	}
	return r.rangeEmpty(u), true
}

// point finds the slot of the excluded point c of u, or the empty slot
// where it would go.
func (r *Reference) point(u int32, c int64) (slot int32, found bool) {
	h := uint64(c)*0x9E3779B97F4A7C15 ^ uint64(u)*0xC2B2AE3D27D4EB4F
	h ^= h >> 29
	mask := uint64(len(r.htAt) - 1)
	for s := h & mask; ; s = (s + 1) & mask {
		if r.htAt[s] != r.fe {
			return int32(s), false
		}
		if r.htVar[s] == u && r.htVal[s] == c {
			return int32(s), true
		}
	}
}

// rangeEmpty reports whether u has no value: its range is empty, or every
// value in it is an excluded point. The points are counted only when there
// are at least as many as values in the range.
func (r *Reference) rangeEmpty(u int32) bool {
	if r.fLoAt[u] != r.fe || r.fHiAt[u] != r.fe {
		return false
	}
	lo, hi := r.fLo[u], r.fHi[u]
	if lo > hi {
		return true
	}
	pts := int64(0)
	if r.fPtsAt[u] == r.fe {
		pts = int64(r.fPts[u])
	}
	if hi-lo >= pts {
		return false
	}
	r.note(NoteExcludedPoints)
	for i := int64(0); i <= hi-lo; i++ {
		r.step(1)
		if _, found := r.point(u, lo+i); !found {
			return false
		}
	}
	return true
}

// undoTo takes the incremental bounds back to where the undo log stood at n.
// The log is last in, first out, so an excluded point leaves its slot only
// after every point that probed past the slot has left.
func (r *Reference) undoTo(n int) {
	for r.undos.n > n {
		r.undos.n--
		x := r.undos.buf[r.undos.n]
		switch x.what {
		case undoLo:
			r.fLo[x.i], r.fLoAt[x.i] = x.v, x.at
		case undoHi:
			r.fHi[x.i], r.fHiAt[x.i] = x.v, x.at
		case undoPos:
			r.fPos[x.i] = x.at
		case undoNeg:
			r.fNeg[x.i] = x.at
		case undoPoints:
			r.fPts[x.i], r.fPtsAt[x.i] = int32(x.v), x.at
		case undoSlot:
			if r.htCnt[x.i]--; r.htCnt[x.i] == 0 {
				r.htAt[x.i] = 0
			}
		}
	}
}

// assumeRange adds lits[lo:hi] to the incremental bounds, listing in hard
// the literals they cannot decide, and reports whether any left its
// variable empty.
func (r *Reference) assumeRange(lo, hi int) bool {
	r.step(int64(hi - lo))
	empty := false
	for i := lo; i < hi; i++ {
		e, simple := r.assume(r.lits.buf[i])
		if !simple {
			r.hard.push(int32(i))
		}
		empty = empty || e
	}
	return empty
}

// trailConsistent is the theory check of the whole trail. The incremental
// bounds decide their literals, which assumeRange reported as empty, and
// the full check decides the rest, which share no column with them. A set
// of literals that passed the full check still passes it, so the full check
// runs only when hard has grown past what last passed.
func (r *Reference) trailConsistent(empty bool) bool {
	if r.noIncremental {
		return r.consistent(0, r.lits.n)
	}
	if empty {
		r.checks++
		return false
	}
	if r.hard.n == r.hardFrom || r.hard.n == r.hardOK {
		r.checks++
		return true
	}
	top := r.lits.n
	for _, i := range r.hard.buf[r.hardFrom:r.hard.n] {
		r.lits.push(r.lits.buf[i])
	}
	ok := r.consistent(top, r.lits.n)
	r.lits.n = top
	if ok {
		r.hardOK = r.hard.n
	}
	return ok
}
