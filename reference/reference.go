// Package reference decides WHERE predicates with the procedures the README
// lists. It reads the literal tree that python/translate.py writes for a
// predicate and the schema's premises.
//
// A Reference holds one arena sized from the work budget when it is made.
// Online allocates nothing and never grows it. When a working set would
// pass the arena's capacity, the call ends with Unknown and names the cap,
// as it does when the work budget runs out.
package reference

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
	"unsafe"
)

// Note names a procedure that decided part of a call.
type Note uint8

const (
	NoteComplementary Note = iota
	NoteLike
	NoteStringEquality
	NoteLowerRange
	NoteFiniteDomains
	NoteGCD
	NoteBellmanFord
	NoteSplit
	NoteEqualityElimination
	NoteFourierMotzkin
	NoteExchange
	NoteLeafRedundancy
	NoteLearning
	NoteExcludedPoints
	noteCount
)

var noteNames = [noteCount]string{"complementary atoms", "LIKE containment", "string equality",
	"range of lower()", "finite domains", "GCD test", "Bellman-Ford", "case split on <>",
	"equality elimination", "Fourier-Motzkin", "Nelson-Oppen exchange", "leaf redundancy",
	"conflict learning", "excluded points"}

func (n Note) String() string { return noteNames[n] }

// Verdict is what Online decided about the whole predicate.
type Verdict uint8

const (
	Satisfiable Verdict = iota
	Unsatisfiable
	Valid
	Unknown
)

// Leaf is a leaf the redundancy check can replace by TRUE or FALSE.
type Leaf struct {
	Text   string
	AsTrue bool
}

// Result is one call's answer. Its slices point into the Reference and
// hold until the next call.
type Result struct {
	Verdict Verdict
	Used    []Note // procedures in the order they were first used
	Checks  int64  // theory checks
	Steps   int64  // literals and OR arms examined, the unit of the budget
	Budget  int64  // the work budget the call ran under
	// DecideChecks and DecideSteps are the part of Checks and Steps spent
	// deciding the verdict, in each pass, before the pass's redundant-leaf search.
	DecideChecks, DecideSteps int64
	Redundant                 []Leaf
	// Stopped is set when the budget or a cap ended the redundancy search,
	// or ended the search on a predicate neither pass found unsatisfiable or
	// valid, so the leaves can be incomplete.
	Stopped bool
	// Cap names the cap that ended the call, or is empty when the work
	// budget did or nothing did.
	Cap string
	// CombinationSkipped counts theory checks that skipped theory
	// combination because the difference bounds held more than
	// MaxCombinedVariables variables.
	CombinationSkipped int64
}

// MaxCombinedVariables caps Floyd-Warshall in theory combination.
const MaxCombinedVariables = 256

// maxDepth caps the recursion of the search and the theory checks.
const maxDepth = 8192

type kind uint8

const (
	kAnd kind = iota
	kOr
	kLin
	kEq
	kLike
	kIn
	kAtom
)

type op uint8

const (
	opLT op = iota
	opLE
	opGT
	opGE
	opEQ
	opNE
)

var flip = [6]op{opGE, opGT, opLE, opLT, opNE, opEQ}
var swap = [6]op{opGT, opGE, opLT, opLE, opEQ, opNE}

var opNames = map[string]op{"<": opLT, "<=": opLE, ">": opGT, ">=": opGE, "=": opEQ, "<>": opNE}

type span struct{ start, n int32 }

func (s span) end() int32 { return s.start + s.n }

type pair struct {
	v int32
	k int64
}

// A ref is a node index shifted left once, with the low bit set when the
// node is negated.
type ref int32

func mkref(node int32, neg bool) ref {
	if neg {
		return ref(node<<1 | 1)
	}
	return ref(node << 1)
}

type node struct {
	kind  kind
	pos   bool
	op    op
	term  int32
	str   int32
	text  int32 // index into texts, or -1 for a group that is no leaf
	c     int64
	pairs span
	ints  span
	parts span // into refs
}

type lit struct {
	kind  kind
	pos   bool
	op    op
	term  int32
	str   int32
	c     int64
	pairs span
	ints  span
}

type bstate uint8

const (
	bTuple bstate = iota
	bTrue
	bFalse
)

type bound struct {
	state bstate
	op    op
	c     int64
	pairs span
}

type row struct {
	pairs span
	neg   bool
	c     int64
}

type edge struct {
	from, to int32
	w        int64
}

const (
	argTerm uint8 = iota
	argInt
	argStr
)

type arg struct {
	kind uint8
	v    int64
}

const (
	fnOther uint8 = iota
	fnMod
	fnMul
	fnLower
	fnUpper
	fnLength
)

type function struct {
	name int32 // the Python type name, interned in fnNames
	code uint8
	args span // into fargs
}

type shapeHead struct {
	name int32
	args span // into shapes
	term int32
}

type domain struct {
	term int32
	vals span
}

// openOr is an OR the search has collected: parent is the trail position of
// the decision whose arm held it, or -1.
type openOr struct {
	f      ref
	parent int32
	closed bool
}

// decision chose arm of ors[or]; lits, ors, undos, and hard are where
// those stacks stood.
type decision struct {
	or, arm          int32
	lits, ors, undos int32
	hard             int32
}

// ngKey is a decided arm of an OR node; a nogood is a set of them that no
// branch may hold at once.
type ngKey struct{ node, arm int32 }

type ngLink struct{ nogood, next int32 }

// sibling is a group part's bound, as the part's critical constraint holds it.
type sibling struct {
	b    bound
	part int32
}

// tight is the two smallest upper and two largest lower constants that one
// group's siblings put on one set of terms, with the parts they came from.
type tight struct {
	up, low       [2]int64
	upPart, lowPt [2]int32
	nUp, nLow     int8
}

type capError struct{ name string }

func (e *capError) Error() string { return e.name }

var errBudget = &capError{"work budget"}
var errDepth = &capError{"recursion depth of 8,192"}
var errOverflow = &capError{"64-bit integer overflow"}

// stack is a fixed-capacity stack; a push past capacity ends the call.
type stack[T any] struct {
	buf    []T
	n      int
	peak   int
	pushes int64 // ever, for tests that bound the arena work
	full   *capError
}

func newStack[T any](name string, capacity int) stack[T] {
	return stack[T]{buf: make([]T, capacity), full: &capError{name}}
}

func (s *stack[T]) push(x T) {
	if s.n == len(s.buf) {
		panic(s.full)
	}
	s.buf[s.n] = x
	s.n++
	s.pushes++
	if s.n > s.peak {
		s.peak = s.n
	}
}

func (s *stack[T]) bytes(n int) int64 {
	return sliceBytes(s.buf[:n])
}

// Reference decides predicates in fixed memory.
type Reference struct {
	budget int64

	// The loaded predicate.
	formula   int32
	premises  span // into refs
	trueNode  int32
	names     []string // term names in sorted order: a term's id is the name's rank
	zero      int32
	isLower   []bool  // per term: the name starts with LOWER(, case ignored
	fn        []int32 // per term: index into funcs, or -1
	funcs     []function
	fargs     []arg
	fnNames   []string
	strs      []string
	strLower  []int32
	strUpper  []int32
	strUpcase []bool // the string differs from the string in lower case
	strLen    []int64
	texts     []string

	nodes      stack[node]
	refs       stack[ref]
	pairs      stack[pair]
	ints       stack[int64]
	lits       stack[lit]
	bounds     stack[bound]
	rows       stack[row]
	edges      stack[edge]
	todo       stack[ref]
	ors        stack[openOr]
	trail      stack[decision]
	ngKeys     stack[ngKey]
	nogoods    stack[span]
	ngLinks    stack[ngLink]
	explain    stack[int32]
	sibs       stack[sibling]
	tights     stack[tight]
	tightOf    stack[int32]
	ids        stack[int32]
	shapes     stack[arg]
	shapeHeads stack[shapeHead]
	newEqs     stack[[2]int32]
	allowed    stack[domain]
	leaves     stack[Leaf]
	undos      stack[undo]

	setupNodes, setupRefs, setupPairs, setupInts int

	// Per-term scratch, valid where the term's stamp equals the epoch it was set in.
	epoch    uint32
	atomPos  []uint32
	atomNeg  []uint32
	strSeen  []uint32
	strVal   []int32
	slotSeen []uint32
	slot     []int32
	distSeen []uint32
	dist     []int64
	distAt   uint32
	fwSeen   []uint32
	fwIdx    []int32
	numSeen  []uint32
	fnSeen   []uint32
	exSeen   []uint32
	exVal    []int32
	// Per term, for excluded points.
	pairedAt, loAt, hiAt, decidedAt []uint32
	loV, hiV                        []int64
	// Per OR node, for the search: the arm decided, where on the trail, and
	// a mark for building a nogood.
	chosenAt, markAt     []uint32
	chosenArm, chosenPos []int32
	// Per arm, by the arm's slot in refs: the nogoods that name it.
	ngAt            []uint32
	ngFirst, ngLast []int32
	inCore          []uint32 // per trail position
	// Per OR node: the first arm no single-arm nogood rules out. Per arm
	// slot: stamped when a nogood naming that arm alone rules it out.
	armAt   []uint32
	armFrom []int32
	alone   []uint32

	// Incremental bounds (see assume): per term, the range and the count of
	// distinct excluded points, and an atom's truth; the excluded points
	// themselves in an open-addressing table. Valid where stamped fe.
	fe                       uint32
	fLo, fHi                 []int64
	fLoAt, fHiAt, fPos, fNeg []uint32
	fPts                     []int32
	fPtsAt                   []uint32
	special                  []bool // per term: a function term or a function's argument
	htVar                    []int32
	htVal                    []int64
	htCnt                    []int32
	htAt                     []uint32
	hard                     stack[int32] // positions in lits of the trail's literals the incremental bounds cannot decide
	hardFrom                 int          // where this search's entries in hard start
	hardOK                   int          // hard[hardFrom:hardOK] passed the full check

	fw      []int64 // MaxCombinedVariables squared
	fwNodes [MaxCombinedVariables]int32
	fwN     int
	fwAt    uint32

	checks, steps int64
	limit         int64 // the step count at which the current pass stops
	depth         int
	// noSplit runs the search without case splits, the pass that follows a
	// stopped search; gaveUp records that it met an OR it could only split.
	noSplit, gaveUp bool
	used            [noteCount]Note
	nUsed           int
	usedSet         uint32
	skipped         int64
	lookups         int64 // nogood lookups ever, for tests that bound uncounted work
	quiet           bool  // normalize without noting the GCD test
	// Tests turn the shortcuts off to compare against the full search.
	noSiblings, noExcluded, noIncremental bool
	// Tests run one pass alone: the search with case splits, or the pass without.
	noRewrite, rewriteOnly bool
}

// Budget is the work budget delphi gives the reference: the most
// literals one call may examine.
const Budget = 1_000_000

// MaxTerms caps the distinct terms, function terms, and atoms in a predicate.
const MaxTerms = 1 << 16

// New makes a Reference whose arena is sized from budget, the most literals
// one call may examine.
func New(budget int64) *Reference {
	b := int(budget)
	r := &Reference{budget: budget}
	r.nodes = newStack[node]("node arena of "+commas(b/8)+" nodes", b/8)
	r.refs = newStack[ref]("reference arena of "+commas(b/2)+" entries", b/2)
	r.pairs = newStack[pair]("term arena of "+commas(b/4)+" coefficients", b/4)
	r.ints = newStack[int64]("IN value arena of "+commas(b/4)+" values", b/4)
	r.lits = newStack[lit]("literal stack of "+commas(b/8)+" literals", b/8)
	r.bounds = newStack[bound]("bound arena of "+commas(b/8)+" bounds", b/8)
	r.rows = newStack[row]("Fourier-Motzkin arena of "+commas(b/8)+" rows", b/8)
	r.edges = newStack[edge]("edge arena of "+commas(b/8)+" edges", b/8)
	r.todo = newStack[ref]("search stack of "+commas(b/2)+" entries", b/2)
	r.ors = newStack[openOr]("open OR stack of "+commas(b/8)+" entries", b/8)
	r.trail = newStack[decision]("decision trail of "+commas(b/8)+" decisions", b/8)
	r.ngKeys = newStack[ngKey]("nogood arena of "+commas(b/4)+" arms", b/4)
	r.nogoods = newStack[span]("nogood list of "+commas(b/8)+" nogoods", b/8)
	r.ngLinks = newStack[ngLink]("nogood index of "+commas(b/4)+" entries", b/4)
	r.explain = newStack[int32]("conflict explanation stack of "+commas(b/4)+" entries", b/4)
	r.sibs = newStack[sibling]("sibling bound arena of "+commas(b/8)+" bounds", b/8)
	r.tights = newStack[tight]("tightest bound table of "+commas(b/16)+" entries", b/16)
	r.tightOf = newStack[int32]("sibling table index of "+commas(b/8)+" parts", b/8)
	r.ids = newStack[int32]("function term list of "+commas(MaxTerms)+" terms", MaxTerms)
	r.shapes = newStack[arg]("congruence arena of "+commas(b/16)+" arguments", b/16)
	r.shapeHeads = newStack[shapeHead]("congruence table of "+commas(MaxTerms)+" terms", MaxTerms)
	r.newEqs = newStack[[2]int32]("string fact list of "+commas(MaxTerms)+" facts", MaxTerms)
	r.allowed = newStack[domain]("domain list of "+commas(MaxTerms)+" terms", MaxTerms)
	r.leaves = newStack[Leaf]("leaf list of "+commas(b/8)+" leaves", b/8)
	r.undos = newStack[undo]("bound undo log of "+commas(b/4)+" entries", b/4)
	r.hard = newStack[int32]("undecided literal list of "+commas(b/8)+" literals", b/8)
	for _, a := range []*[]uint32{&r.atomPos, &r.atomNeg, &r.strSeen, &r.slotSeen, &r.distSeen, &r.fwSeen, &r.numSeen, &r.fnSeen, &r.exSeen,
		&r.pairedAt, &r.loAt, &r.hiAt, &r.decidedAt, &r.fLoAt, &r.fHiAt, &r.fPos, &r.fNeg, &r.fPtsAt} {
		*a = make([]uint32, MaxTerms)
	}
	r.loV, r.hiV = make([]int64, MaxTerms), make([]int64, MaxTerms)
	perNode := len(r.nodes.buf)
	r.chosenAt, r.markAt = make([]uint32, perNode), make([]uint32, perNode)
	r.chosenArm, r.chosenPos = make([]int32, perNode), make([]int32, perNode)
	perArm := len(r.refs.buf)
	r.ngAt, r.ngFirst, r.ngLast = make([]uint32, perArm), make([]int32, perArm), make([]int32, perArm)
	r.inCore = make([]uint32, len(r.trail.buf))
	r.armAt, r.armFrom = make([]uint32, perNode), make([]int32, perNode)
	r.alone = make([]uint32, perArm)
	r.fLo, r.fHi, r.fPts = make([]int64, MaxTerms), make([]int64, MaxTerms), make([]int32, MaxTerms)
	// At least twice the literals the stack holds, so a probe finds an empty slot.
	slots := 1
	for slots < 2*len(r.lits.buf) {
		slots <<= 1
	}
	r.htVar, r.htVal, r.htCnt, r.htAt = make([]int32, slots), make([]int64, slots), make([]int32, slots), make([]uint32, slots)
	r.strVal = make([]int32, MaxTerms)
	r.slot = make([]int32, MaxTerms)
	r.dist = make([]int64, MaxTerms)
	r.fwIdx = make([]int32, MaxTerms)
	r.exVal = make([]int32, MaxTerms)
	r.fw = make([]int64, MaxCombinedVariables*MaxCombinedVariables)
	return r
}

func commas(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// sized is an arena the Reference reports in Bytes and PeakBytes.
type sized interface {
	capBytes() int64
	peakBytes() int64
	pushed() int64
}

func (s *stack[T]) pushed() int64 { return s.pushes }

func (s *stack[T]) capBytes() int64  { return sliceBytes(s.buf) }
func (s *stack[T]) peakBytes() int64 { return s.bytes(s.peak) }

func (r *Reference) stacks() []sized {
	return []sized{&r.nodes, &r.refs, &r.pairs, &r.ints, &r.lits, &r.bounds, &r.rows, &r.edges, &r.todo, &r.ors,
		&r.trail, &r.ngKeys, &r.nogoods, &r.ngLinks, &r.explain, &r.sibs, &r.tights, &r.tightOf,
		&r.ids, &r.shapes, &r.shapeHeads, &r.newEqs, &r.allowed, &r.leaves, &r.undos, &r.hard}
}

// Bytes is the arena's whole size: what a Reference holds whatever it runs.
func (r *Reference) Bytes() int64 {
	n := int64(0)
	for _, s := range r.stacks() {
		n += s.capBytes()
	}
	for _, a := range [][]uint32{r.atomPos, r.atomNeg, r.strSeen, r.slotSeen, r.distSeen, r.fwSeen, r.numSeen, r.fnSeen, r.exSeen,
		r.pairedAt, r.loAt, r.hiAt, r.decidedAt, r.chosenAt, r.ngAt, r.markAt, r.inCore,
		r.armAt, r.alone, r.fLoAt, r.fHiAt, r.fPos, r.fNeg, r.fPtsAt, r.htAt} {
		n += sliceBytes(a)
	}
	for _, a := range [][]int32{r.strVal, r.slot, r.fwIdx, r.exVal, r.chosenArm, r.chosenPos, r.ngFirst, r.ngLast,
		r.armFrom, r.fPts, r.htVar, r.htCnt} {
		n += sliceBytes(a)
	}
	for _, a := range [][]int64{r.dist, r.fw, r.loV, r.hiV, r.fLo, r.fHi, r.htVal} {
		n += sliceBytes(a)
	}
	return n
}

func sliceBytes[T any](s []T) int64 {
	var zero T
	return int64(len(s)) * int64(unsafe.Sizeof(zero))
}

// PeakBytes is the most arena memory used since the last load, counting
// the loaded predicate.
func (r *Reference) PeakBytes() int64 {
	n := int64(0)
	for _, s := range r.stacks() {
		n += s.peakBytes()
	}
	return n
}

// resetPeak forgets the peak, back to the loaded predicate's own size.
func (r *Reference) resetPeak() {
	r.nodes.peak, r.refs.peak, r.pairs.peak, r.ints.peak = r.nodes.n, r.refs.n, r.pairs.n, r.ints.n
	r.lits.peak, r.bounds.peak, r.rows.peak, r.edges.peak, r.todo.peak, r.ors.peak = 0, 0, 0, 0, 0, 0
	r.trail.peak, r.ngKeys.peak, r.nogoods.peak, r.ngLinks.peak, r.explain.peak = 0, 0, 0, 0, 0
	r.sibs.peak, r.tights.peak, r.tightOf.peak = 0, 0, 0
	r.ids.peak, r.shapes.peak, r.shapeHeads.peak, r.newEqs.peak, r.allowed.peak, r.leaves.peak = 0, 0, 0, 0, 0, 0
}

// Tree is the literal tree translate.py writes.
type Tree struct {
	Formula  *JNode           `json:"formula"`
	Premises []*JNode         `json:"premises"`
	Terms    map[string]JTerm `json:"terms"`
}

// JNode is one node of the literal tree.
type JNode struct {
	K    string   `json:"k"`
	T    *string  `json:"t"`
	P    []*JNode `json:"p"`
	Vars []string `json:"vars"`
	Ks   []int64  `json:"ks"`
	Op   string   `json:"op"`
	C    int64    `json:"c"`
	Term string   `json:"term"`
	Pos  bool     `json:"pos"`
	V    string   `json:"v"`
	Vals []int64  `json:"vals"`
}

// JTerm is a function term: the function's type name and arguments.
type JTerm struct {
	F    string `json:"f"`
	Args []struct {
		Term *string `json:"term"`
		Str  *string `json:"str"`
		Int  *int64  `json:"int"`
	} `json:"args"`
}

// ParseTree decodes one line of translate.py tree output.
func ParseTree(data []byte) (*Tree, error) {
	var t Tree
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, err
	}
	if t.Formula == nil {
		return nil, errors.New("tree has no formula")
	}
	return &t, nil
}

// Load makes t the predicate later calls decide. It allocates; Online does not.
func (r *Reference) Load(t *Tree) (err error) {
	defer func() {
		if e := recover(); e != nil {
			c, ok := e.(*capError)
			if !ok {
				panic(e)
			}
			err = c
		}
	}()
	r.nodes.n, r.refs.n, r.pairs.n, r.ints.n = 0, 0, 0, 0
	r.texts = r.texts[:0]

	nameSet := map[string]bool{"0": true}
	strSet := map[string]bool{}
	var walk func(n *JNode)
	walk = func(n *JNode) {
		for _, p := range n.P {
			walk(p)
		}
		for _, v := range n.Vars {
			nameSet[v] = true
		}
		if n.K == "eq" || n.K == "like" || n.K == "in" || n.K == "atom" {
			nameSet[n.Term] = true
		}
		if n.K == "eq" || n.K == "like" {
			strSet[n.V] = true
		}
	}
	walk(t.Formula)
	for _, p := range t.Premises {
		walk(p)
	}
	for name, term := range t.Terms {
		nameSet[name] = true
		for _, a := range term.Args {
			if a.Term != nil {
				nameSet[*a.Term] = true
			}
			if a.Str != nil {
				strSet[*a.Str] = true
			}
		}
	}
	if len(nameSet) > MaxTerms {
		return fmt.Errorf("predicate has %d terms, past the cap of %d", len(nameSet), MaxTerms)
	}
	r.names = r.names[:0]
	for n := range nameSet {
		r.names = append(r.names, n)
	}
	slices.Sort(r.names)
	id := make(map[string]int32, len(r.names))
	for i, n := range r.names {
		id[n] = int32(i)
	}
	r.zero = id["0"]
	r.isLower = make([]bool, len(r.names))
	r.special = make([]bool, len(r.names))
	for name, term := range t.Terms {
		r.special[id[name]] = true
		for _, a := range term.Args {
			if a.Term != nil {
				r.special[id[*a.Term]] = true
			}
		}
	}
	r.fn = make([]int32, len(r.names))
	for i, n := range r.names {
		r.isLower[i] = strings.HasPrefix(strings.ToUpper(n), "LOWER(")
		r.fn[i] = -1
	}

	// Strings, closed under lower() and upper(), which evaluation can return.
	for range 4 {
		for s := range strSet {
			strSet[strings.ToLower(s)] = true
			strSet[strings.ToUpper(s)] = true
		}
	}
	r.strs = r.strs[:0]
	for s := range strSet {
		r.strs = append(r.strs, s)
	}
	slices.Sort(r.strs)
	sid := make(map[string]int32, len(r.strs))
	for i, s := range r.strs {
		sid[s] = int32(i)
	}
	r.strLower = make([]int32, len(r.strs))
	r.strUpper = make([]int32, len(r.strs))
	r.strUpcase = make([]bool, len(r.strs))
	r.strLen = make([]int64, len(r.strs))
	for i, s := range r.strs {
		lower, upper := strings.ToLower(s), strings.ToUpper(s)
		l, okl := sid[lower]
		u, oku := sid[upper]
		if !okl || !oku {
			// Past the closure: evaluating lower() or upper() here gives no fact.
			l, u = -1, -1
		}
		r.strLower[i], r.strUpper[i] = l, u
		r.strUpcase[i] = s != lower
		r.strLen[i] = int64(utf8.RuneCountInString(s))
	}

	// Function terms.
	r.funcs, r.fargs, r.fnNames = r.funcs[:0], r.fargs[:0], r.fnNames[:0]
	fnID := map[string]int32{}
	codes := map[string]uint8{"Mod": fnMod, "Mul": fnMul, "Lower": fnLower, "Upper": fnUpper, "Length": fnLength}
	for _, name := range slices.Sorted(maps.Keys(t.Terms)) {
		term := t.Terms[name]
		f, ok := fnID[term.F]
		if !ok {
			f = int32(len(r.fnNames))
			fnID[term.F] = f
			r.fnNames = append(r.fnNames, term.F)
		}
		start := int32(len(r.fargs))
		for _, a := range term.Args {
			switch {
			case a.Term != nil:
				r.fargs = append(r.fargs, arg{argTerm, int64(id[*a.Term])})
			case a.Str != nil:
				r.fargs = append(r.fargs, arg{argStr, int64(sid[*a.Str])})
			case a.Int != nil:
				r.fargs = append(r.fargs, arg{argInt, *a.Int})
			}
		}
		r.fn[id[name]] = int32(len(r.funcs))
		r.funcs = append(r.funcs, function{name: f, code: codes[term.F], args: span{start, int32(len(r.fargs)) - start}})
	}

	var build func(n *JNode) int32
	build = func(n *JNode) int32 {
		if err != nil {
			return 0
		}
		text := int32(-1)
		if n.T != nil {
			text = int32(len(r.texts))
			r.texts = append(r.texts, *n.T)
		}
		nd := node{text: text, pos: n.Pos}
		switch n.K {
		case "and", "or":
			nd.kind = kAnd
			if n.K == "or" {
				nd.kind = kOr
			}
			children := make([]int32, len(n.P))
			for i, p := range n.P {
				children[i] = build(p)
			}
			start := int32(r.refs.n)
			for _, c := range children {
				r.refs.push(mkref(c, false))
			}
			nd.parts = span{start, int32(len(children))}
		case "lin":
			nd.kind = kLin
			o, ok := opNames[n.Op]
			if !ok {
				err = fmt.Errorf("unknown operator %q", n.Op)
				return 0
			}
			nd.op, nd.c = o, n.C
			start := int32(r.pairs.n)
			for i, v := range n.Vars {
				r.pairs.push(pair{id[v], n.Ks[i]})
			}
			nd.pairs = span{start, int32(len(n.Vars))}
		case "eq", "like", "atom", "in":
			nd.kind = map[string]kind{"eq": kEq, "like": kLike, "atom": kAtom, "in": kIn}[n.K]
			nd.term = id[n.Term]
			if n.K == "eq" || n.K == "like" {
				nd.str = sid[n.V]
			}
			start := int32(r.ints.n)
			for _, v := range n.Vals {
				r.ints.push(v)
			}
			nd.ints = span{start, int32(len(n.Vals))}
		default:
			err = fmt.Errorf("unknown node kind %q", n.K)
			return 0
		}
		r.nodes.push(nd)
		return int32(r.nodes.n - 1)
	}
	r.formula = build(t.Formula)
	premises := make([]int32, len(t.Premises))
	for i, p := range t.Premises {
		premises[i] = build(p)
	}
	if err != nil {
		return err
	}
	start := int32(r.refs.n)
	for _, p := range premises {
		r.refs.push(mkref(p, false))
	}
	r.premises = span{start, int32(len(premises))}
	r.nodes.push(node{kind: kAnd, text: -1})
	r.trueNode = int32(r.nodes.n - 1)
	// A column a literal the incremental bounds cannot decide mentions is
	// special too, so each literal on the trail goes either to the
	// incremental bounds or to the full check, and the two share no column.
	for _, nd := range r.nodes.buf[:r.nodes.n] {
		switch nd.kind {
		case kLin:
			if nd.pairs.n > 1 {
				for _, q := range r.pairs.buf[nd.pairs.start:nd.pairs.end()] {
					r.special[q.v] = true
				}
			}
		case kEq, kLike, kIn:
			r.special[nd.term] = true
		}
	}
	r.setupNodes, r.setupRefs, r.setupPairs, r.setupInts = r.nodes.n, r.refs.n, r.pairs.n, r.ints.n
	r.resetPeak()
	return nil
}

// Online decides the loaded predicate: is it
// unsatisfiable, valid, or satisfiable, and which leaves can become TRUE or
// FALSE.
//
//noalloc:root
func (r *Reference) Online() Result { return r.run(true) }

// Decide is Online without the redundant-leaf search: the verdict alone.
//
//noalloc:root
func (r *Reference) Decide() Result { return r.run(false) }

// run decides the predicate with the search. When the budget or a cap stops
// it, a second pass under a separate budget runs the search without case
// splits, as classical rewriting does: it drops the arms of an OR that
// contradict what the rest asserts, and an OR left with one arm asserts that
// arm. The answer keeps the second pass's verdict where the search reached
// none, and the second pass's redundant leaves where they outnumber the ones
// the search found before it stopped.
func (r *Reference) run(leaves bool) Result {
	r.reset()
	res := Result{Verdict: Unknown, Budget: r.budget}
	r.noSplit = r.rewriteOnly
	halted := r.pass(&res, leaves)
	if !halted || r.rewriteOnly || r.noRewrite {
		r.noSplit = false
		return r.finish(res)
	}
	kept := r.leaves.n
	rewrite := Result{Verdict: Unknown, DecideChecks: res.DecideChecks, DecideSteps: res.DecideSteps}
	r.noSplit = true
	r.pass(&rewrite, leaves)
	r.noSplit = false
	if res.Verdict == Unknown {
		res.Verdict = rewrite.Verdict
	}
	if r.leaves.n-kept > kept {
		r.dropLeaves(kept)
	} else {
		r.leaves.n = kept
	}
	res.DecideChecks, res.DecideSteps = rewrite.DecideChecks, rewrite.DecideSteps
	res.Stopped = res.Verdict != Unsatisfiable && res.Verdict != Valid
	return r.finish(res)
}

// pass runs one pass into res: the verdict, then, unless it is unsatisfiable
// or valid, the redundant leaves. A pass without case splits that gave up
// on an OR has not shown the predicate satisfiable, so the pass's verdict
// is Unknown, but the leaves it proves redundant are. halted reports that the
// budget or a cap stopped the pass.
func (r *Reference) pass(res *Result, leaves bool) (halted bool) {
	r.limit, r.gaveUp = r.steps+r.budget, false
	checks, steps := r.checks, r.steps
	stopped, capName := r.decide(res)
	res.DecideChecks, res.DecideSteps = res.DecideChecks+r.checks-checks, res.DecideSteps+r.steps-steps
	if stopped {
		res.Verdict, res.Cap = Unknown, capName
		return true
	}
	if r.noSplit && r.gaveUp && res.Verdict == Satisfiable {
		res.Verdict = Unknown
	}
	if leaves && (res.Verdict == Satisfiable || res.Verdict == Unknown) {
		res.Stopped, res.Cap = r.findRedundant()
	}
	return res.Stopped
}

// dropLeaves removes the first n leaves, those of the search.
func (r *Reference) dropLeaves(n int) {
	copy(r.leaves.buf, r.leaves.buf[n:r.leaves.n])
	r.leaves.n -= n
}

func (r *Reference) finish(res Result) Result {
	res.Redundant = r.leaves.buf[:r.leaves.n]
	if res.Verdict != Unsatisfiable && res.Verdict != Valid && (r.leaves.n > 0 || res.Stopped) {
		r.note(NoteLeafRedundancy)
	}
	res.Used = r.used[:r.nUsed]
	res.Checks, res.Steps, res.CombinationSkipped = r.checks, r.steps, r.skipped
	return res
}

func (r *Reference) reset() {
	r.nodes.n, r.refs.n, r.pairs.n, r.ints.n = r.setupNodes, r.setupRefs, r.setupPairs, r.setupInts
	r.lits.n, r.bounds.n, r.rows.n, r.edges.n, r.todo.n, r.ors.n = 0, 0, 0, 0, 0, 0
	r.trail.n, r.ngKeys.n, r.nogoods.n, r.ngLinks.n, r.explain.n = 0, 0, 0, 0, 0
	r.sibs.n, r.tights.n, r.tightOf.n = 0, 0, 0
	r.ids.n, r.shapes.n, r.shapeHeads.n, r.newEqs.n, r.allowed.n, r.leaves.n = 0, 0, 0, 0, 0, 0
	r.undos.n, r.hard.n, r.hardOK = 0, 0, 0
	r.checks, r.steps, r.depth, r.nUsed, r.usedSet, r.skipped = 0, 0, 0, 0, 0, 0
	r.limit = r.budget
}

// stop turns a cap or the budget into a result in the deferred call of
// the frame that recovers it.
func (r *Reference) stop(stopped *bool, capName *string) {
	e := recover()
	if e == nil {
		return
	}
	c, ok := e.(*capError)
	if !ok {
		panic(e)
	}
	*stopped = true
	if c != errBudget {
		*capName = c.name
	}
}

func (r *Reference) decide(res *Result) (stopped bool, capName string) {
	defer r.stop(&stopped, &capName)
	if r.unsat(mkref(r.formula, false)) {
		res.Verdict = Unsatisfiable
		return
	}
	if r.unsat(mkref(r.formula, true)) {
		res.Verdict = Valid
		return
	}
	res.Verdict = Satisfiable
	return
}

func (r *Reference) findRedundant() (stopped bool, capName string) {
	defer r.stop(&stopped, &capName)
	r.redundantLeaves(r.formula, mkref(r.trueNode, false))
	return
}

func (r *Reference) note(n Note) {
	if r.usedSet&(1<<n) == 0 {
		r.usedSet |= 1 << n
		r.used[r.nUsed] = n
		r.nUsed++
	}
}

func (r *Reference) step(n int64) {
	r.steps += n
	if r.steps > r.limit {
		panic(errBudget)
	}
}

func (r *Reference) enter() {
	r.depth++
	if r.depth > maxDepth {
		panic(errDepth)
	}
}

// next returns a fresh epoch for the per-term scratch arrays.
func (r *Reference) next() uint32 {
	r.epoch++
	if r.epoch == 0 {
		for _, a := range [...][]uint32{r.atomPos, r.atomNeg, r.strSeen, r.slotSeen, r.distSeen, r.fwSeen, r.numSeen, r.fnSeen, r.exSeen,
			r.pairedAt, r.loAt, r.hiAt, r.decidedAt, r.chosenAt, r.ngAt, r.markAt, r.inCore,
			r.armAt, r.alone, r.fLoAt, r.fHiAt, r.fPos, r.fNeg, r.fPtsAt, r.htAt} {
			clear(a)
		}
		r.epoch = 1
	}
	return r.epoch
}

func (r *Reference) parts(f ref) span { return r.nodes.buf[f>>1].parts }

// groupKind is f's kind with negation applied: NOT of an AND is an OR.
func (r *Reference) groupKind(f ref) kind {
	k := r.nodes.buf[f>>1].kind
	if (k == kAnd || k == kOr) && f&1 == 1 {
		return k ^ 1
	}
	return k
}

// Leaf redundancy: a leaf's critical constraint is the leaf's AND siblings and
// negated OR siblings up to the root (Dillig, Dillig, and Aiken 2010). A
// leaf a sibling bound implies is settled before its context is built, so
// the shortcut costs no copy of the siblings.
func (r *Reference) redundantLeaves(f int32, context ref) {
	nd := r.nodes.buf[f]
	if r.isGroup(f) {
		var negate ref
		if nd.kind == kOr {
			negate = 1
		}
		if !r.noIncremental && r.flatLeaves(nd.parts, negate, context) {
			return
		}
		sibs, tights, tightOf, pairs := r.sibs.n, r.tights.n, r.tightOf.n, r.pairs.n
		r.tightest(nd.parts, negate)
		for i := nd.parts.start; i < nd.parts.end(); i++ {
			k := i - nd.parts.start
			g := int32(r.refs.buf[i] >> 1)
			if tab := r.tightOf.buf[tightOf+int(k)]; !r.isGroup(g) && tab >= 0 && !r.noSiblings && r.impliedBy(g, tab, k) {
				r.leaves.push(Leaf{Text: r.leafText(g), AsTrue: true})
				continue
			}
			if r.isGroup(g) && !r.noIncremental && r.settledAlone(g) {
				continue
			}
			nodes, refs := r.nodes.n, r.refs.n
			start := int32(r.refs.n)
			r.refs.push(context)
			for j := nd.parts.start; j < nd.parts.end(); j++ {
				if j != i {
					r.refs.push(r.refs.buf[j] ^ negate)
				}
			}
			r.nodes.push(node{kind: kAnd, text: -1, parts: span{start, int32(r.refs.n) - start}})
			r.redundantLeaves(g, mkref(int32(r.nodes.n-1), false))
			r.nodes.n, r.refs.n = nodes, refs
		}
		r.sibs.n, r.tights.n, r.tightOf.n, r.pairs.n = sibs, tights, tightOf, pairs
		return
	}
	switch {
	case r.unsat(r.and2(context, mkref(f, true))):
		r.leaves.push(Leaf{Text: r.leafText(f), AsTrue: true})
	case r.unsat(r.and2(context, mkref(f, false))):
		r.leaves.push(Leaf{Text: r.leafText(f), AsTrue: false})
	}
}

// flatLeaves decides the redundant leaves of a group whose parts are all
// literals the incremental bounds decide, under a context that collects to
// literals with no OR; those of them the bounds cannot decide share no
// column with the rest and take one full check. Leaf i's critical constraint is the context and
// every part but i, so leaveOneOut assumes the context once and each part
// once per level of halving, rather than every sibling once per leaf. It
// reports false, deciding nothing, when the group or context is not of
// that form.
func (r *Reference) flatLeaves(parts span, negate, context ref) bool {
	for j := parts.start; j < parts.end(); j++ {
		g := r.refs.buf[j]
		if r.isGroup(int32(g>>1)) || !r.decidable(r.literal(g^negate)) {
			return false
		}
	}
	lits, ors, todo := r.lits.n, r.ors.n, r.todo.n
	fe, undos := r.fe, r.undos.n
	defer func() {
		r.lits.n, r.ors.n, r.todo.n = lits, ors, todo
		r.undoTo(undos)
		r.fe = fe
	}()
	r.fe = r.next()
	for i := r.premises.start; i < r.premises.end(); i++ {
		r.todo.push(r.refs.buf[i])
	}
	r.todo.push(context)
	r.collect(todo, -1)
	if r.ors.n > ors {
		return false
	}
	top := r.lits.n
	for i := lits; i < top; i++ {
		if !r.decidable(r.lits.buf[i]) {
			r.lits.push(r.lits.buf[i])
		}
	}
	empty := r.lits.n > top && !r.consistent(top, r.lits.n)
	r.lits.n = top
	r.step(int64(top - lits))
	for i := lits; i < top; i++ {
		e, _ := r.assume(r.lits.buf[i])
		empty = empty || e
	}
	r.leaveOneOut(negate, parts.start, parts.end(), empty)
	return true
}

// decidable reports whether the incremental bounds decide l.
func (r *Reference) decidable(l lit) bool {
	switch l.kind {
	case kAtom:
		return !r.special[l.term]
	case kLin:
		return l.pairs.n == 0 || l.pairs.n == 1 && !r.special[r.pairs.buf[l.pairs.start].v]
	}
	return false
}

// leaveOneOut decides each leaf in refs[lo:hi] with every other part of
// its group assumed; empty reports that what is assumed already has no
// value. A leaf is redundant as TRUE when its negation empties the bounds,
// and as FALSE when the leaf does, as in redundantLeaves.
func (r *Reference) leaveOneOut(negate ref, lo, hi int32, empty bool) {
	if hi == lo {
		return
	}
	if hi-lo == 1 {
		g := int32(r.refs.buf[lo] >> 1)
		r.checks++
		if empty || r.emptiedBy(mkref(g, true)) {
			r.leaves.push(Leaf{Text: r.leafText(g), AsTrue: true})
			return
		}
		r.checks++
		if r.emptiedBy(mkref(g, false)) {
			r.leaves.push(Leaf{Text: r.leafText(g), AsTrue: false})
		}
		return
	}
	mid := lo + (hi-lo)/2
	u := r.undos.n
	r.leaveOneOut(negate, lo, mid, r.assumeParts(mid, hi, negate) || empty)
	r.undoTo(u)
	r.leaveOneOut(negate, mid, hi, r.assumeParts(lo, mid, negate) || empty)
	r.undoTo(u)
}

func (r *Reference) assumeParts(lo, hi int32, negate ref) bool {
	r.step(int64(hi - lo))
	empty := false
	for j := lo; j < hi; j++ {
		e, _ := r.assume(r.literal(r.refs.buf[j] ^ negate))
		empty = empty || e
	}
	return empty
}

// emptiedBy assumes f, reports whether that left no value, and takes it back.
func (r *Reference) emptiedBy(f ref) bool {
	r.step(1)
	u := r.undos.n
	e, _ := r.assume(r.literal(f))
	r.undoTo(u)
	return e
}

// settledAlone decides the leaves of g, a group whose parts are all
// leaves, when g alone settles them: every leaf of an AND that the
// premises make unsatisfiable is redundant as FALSE, and every leaf of an
// OR they make valid is redundant as TRUE. A leaf's critical constraint
// holds its group's other parts, so one check of the group stands for a
// check of each leaf in any context, which saves building each context.
func (r *Reference) settledAlone(g int32) bool {
	nd := r.nodes.buf[g]
	for j := nd.parts.start; j < nd.parts.end(); j++ {
		if r.isGroup(int32(r.refs.buf[j] >> 1)) {
			return false
		}
	}
	asTrue := nd.kind == kOr
	if !r.unsat(mkref(g, asTrue)) {
		return false
	}
	for j := nd.parts.start; j < nd.parts.end(); j++ {
		r.leaves.push(Leaf{Text: r.leafText(int32(r.refs.buf[j] >> 1)), AsTrue: asTrue})
	}
	return true
}

// isGroup reports whether f is an AND or OR the pass descends into: one
// with a text is a guarded literal and counts as one leaf.
func (r *Reference) isGroup(f int32) bool {
	nd := r.nodes.buf[f]
	return (nd.kind == kAnd || nd.kind == kOr) && nd.text < 0
}

func (r *Reference) leafText(f int32) string {
	if t := r.nodes.buf[f].text; t >= 0 {
		return r.texts[t]
	}
	return ""
}

// tightest pushes, for the parts of one group as their critical constraint
// holds them (negated under an OR), one tight entry per set of terms the
// bounds among them constrain, and to tightOf each part's entry or -1. A
// sibling bound at least as tight as a leaf implies it, and every sibling
// is in the leaf's critical constraint, so the leaf is redundant as TRUE
// with no search.
func (r *Reference) tightest(parts span, negate ref) {
	r.step(int64(parts.n))
	s0, o0 := r.sibs.n, r.tightOf.n
	r.quiet = true
	for j := int32(0); j < parts.n; j++ {
		r.tightOf.push(-1)
		f := r.refs.buf[parts.start+j] ^ negate
		if r.nodes.buf[f>>1].kind != kLin {
			continue
		}
		l := r.literal(f)
		if b := r.normalize(l.pairs, l.op, l.c); b.state == bTuple {
			r.sibs.push(sibling{b, j})
		}
	}
	r.quiet = false
	sibs := r.sibs.buf[s0:r.sibs.n]
	slices.SortFunc(sibs, func(a, b sibling) int { return r.compareTerms(a.b.pairs, b.b.pairs) })
	for i := 0; i < len(sibs); {
		t := tight{}
		run := i
		for ; i < len(sibs) && r.compareTerms(sibs[i].b.pairs, sibs[run].b.pairs) == 0; i++ {
			b, j := sibs[i].b, sibs[i].part
			if b.op == opLE || b.op == opEQ {
				t.nUp = keep2(&t.up, &t.upPart, t.nUp, b.c, j, false)
			}
			if b.op == opGE || b.op == opEQ {
				t.nLow = keep2(&t.low, &t.lowPt, t.nLow, b.c, j, true)
			}
			r.tightOf.buf[o0+int(j)] = int32(r.tights.n)
		}
		r.tights.push(t)
	}
}

// keep2 keeps the two smallest constants (the two largest when largest),
// ties to the lower part.
func keep2(cs *[2]int64, parts *[2]int32, n int8, c int64, part int32, largest bool) int8 {
	better := func(c int64, part int32, i int) bool {
		if c != cs[i] {
			return (c < cs[i]) != largest
		}
		return part < parts[i]
	}
	switch {
	case n == 0:
		cs[0], parts[0] = c, part
		return 1
	case better(c, part, 0):
		cs[1], parts[1] = cs[0], parts[0]
		cs[0], parts[0] = c, part
	case n == 1 || better(c, part, 1):
		cs[1], parts[1] = c, part
	}
	return 2
}

func (r *Reference) compareTerms(a, b span) int {
	if a.n != b.n {
		return int(a.n - b.n)
	}
	for i := int32(0); i < a.n; i++ {
		p, q := r.pairs.buf[a.start+i], r.pairs.buf[b.start+i]
		if p.v != q.v {
			return int(p.v - q.v)
		}
		if p.k != q.k {
			return cmpInt(p.k, q.k)
		}
	}
	return 0
}

// impliedBy reports whether a sibling other than the leaf at part bounds
// the leaf's terms tightly enough to imply it.
func (r *Reference) impliedBy(f, tab, part int32) bool {
	l := r.literal(mkref(f, false))
	pairs := r.pairs.n
	r.quiet = true
	b := r.normalize(l.pairs, l.op, l.c)
	r.quiet = false
	r.pairs.n = pairs
	if b.state != bTuple {
		return false
	}
	t := &r.tights.buf[tab]
	hi, hasHi := t.up[0], t.nUp > 0
	if hasHi && t.upPart[0] == part {
		hi, hasHi = t.up[1], t.nUp > 1
	}
	lo, hasLo := t.low[0], t.nLow > 0
	if hasLo && t.lowPt[0] == part {
		lo, hasLo = t.low[1], t.nLow > 1
	}
	below, above := hasHi && hi <= b.c, hasLo && lo >= b.c
	switch b.op {
	case opLE:
		return below
	case opGE:
		return above
	case opEQ:
		return below && above
	}
	return hasHi && hi < b.c || hasLo && lo > b.c
}

func (r *Reference) and2(a, b ref) ref {
	start := int32(r.refs.n)
	r.refs.push(a)
	r.refs.push(b)
	r.nodes.push(node{kind: kAnd, text: -1, parts: span{start, 2}})
	return mkref(int32(r.nodes.n-1), false)
}

// unsat asks whether the premises and g together are unsatisfiable.
func (r *Reference) unsat(g ref) bool {
	nodes, refs := r.nodes.n, r.refs.n
	start := int32(r.refs.n)
	for i := r.premises.start; i < r.premises.end(); i++ {
		r.refs.push(r.refs.buf[i])
	}
	r.refs.push(g)
	r.nodes.push(node{kind: kAnd, text: -1, parts: span{start, int32(r.refs.n) - start}})
	base := r.todo.n
	r.todo.push(mkref(int32(r.nodes.n-1), false))
	sat := r.satisfiable(base)
	r.nodes.n, r.refs.n = nodes, refs
	return !sat
}

// DPLL(T) over the ORs (Nieuwenhuis, Oliveras, and Tinelli 2006): collect
// the literals under ANDs onto a trail and check them, then decide the
// first open OR. A failed check is explained by the earlier decisions it
// needs; they form a nogood that no later branch repeats, and the search
// backjumps past the deepest of them (Prosser 1993; Marques-Silva and
// Sakallah 1999). ORs are decided in the order collected, so the closed
// ones are a prefix of the open-OR stack and a backjump reopens a suffix.
// The todo stack above base holds g.
func (r *Reference) satisfiable(base int) bool {
	e := r.next()
	lits, ors, trail, ngKeys, nogoods, ngLinks := r.lits.n, r.ors.n, r.trail.n, r.ngKeys.n, r.nogoods.n, r.ngLinks.n
	fe, undos, hard, hardFrom, hardOK := r.fe, r.undos.n, r.hard.n, r.hardFrom, r.hardOK
	defer func() {
		r.lits.n, r.ors.n, r.trail.n, r.ngKeys.n, r.nogoods.n, r.ngLinks.n = lits, ors, trail, ngKeys, nogoods, ngLinks
		r.undoTo(undos)
		r.fe, r.hard.n, r.hardFrom, r.hardOK = fe, hard, hardFrom, hardOK
	}()
	r.fe, r.hardFrom, r.hardOK = e, r.hard.n, r.hard.n
	r.collect(base, -1)
	empty := r.assumeRange(lits, r.lits.n)
	check, first := true, ors
	for {
		conflict := r.ngKeys.n
		if check && !r.trailConsistent(empty) {
			r.explainConflict(e)
		} else {
			if r.noSplit {
				switch outcome, emptied := r.propagate(ors, e); outcome {
				case propagated:
					empty, check = emptied, true
					continue
				case stuck:
					r.gaveUp = true
					return true
				case closed:
					return true
				}
				// A conflict with no decision on the trail ends the search.
				return false
			}
			if first == r.ors.n {
				return true
			}
			o := &r.ors.buf[first]
			node, p := int32(o.f>>1), r.parts(o.f)
			if arm := r.freeArm(node, p, e); arm >= 0 {
				r.trail.push(decision{int32(first), arm, int32(r.lits.n), int32(r.ors.n), int32(r.undos.n), int32(r.hard.n)})
				o.closed = true
				first++
				r.chosenAt[node], r.chosenArm[node], r.chosenPos[node] = e, arm, int32(r.trail.n-1)
				b, l0 := r.todo.n, r.lits.n
				r.todo.push(r.refs.buf[p.start+arm] ^ (o.f & 1))
				r.collect(b, int32(r.trail.n-1))
				empty = r.assumeRange(l0, r.lits.n)
				check = true
				continue
			}
			r.step(int64(p.n))
			m := r.next()
			for a := int32(0); a < p.n; a++ {
				ks := r.nogoods.buf[r.blocking(node, a, e)]
				for _, k := range r.ngKeys.buf[ks.start:ks.end()] {
					if k.node != node {
						r.addKey(k, m)
					}
				}
			}
			if o.parent >= 0 {
				r.addKey(r.keyAt(o.parent), m)
			}
		}
		if r.ngKeys.n == conflict {
			return false
		}
		r.learn(conflict, e)
		deepest := r.chosenPos[r.ngKeys.buf[r.ngKeys.n-1].node]
		for int32(r.trail.n) > deepest {
			r.trail.n--
			d := r.trail.buf[r.trail.n]
			r.lits.n, r.ors.n = int(d.lits), int(d.ors)
			r.undoTo(int(d.undos))
			r.hard.n = int(d.hard)
			r.hardOK = min(r.hardOK, r.hard.n)
			o := &r.ors.buf[d.or]
			o.closed = false
			first = int(d.or)
			r.chosenAt[o.f>>1] = 0
		}
		check = false
	}
}

// freeArm is the first arm of node, whose parts are p, that no nogood rules
// out given the trail, or -1. Arms a nogood of their own rules out stay out
// for the rest of the search, so the scan starts past them.
func (r *Reference) freeArm(node int32, p span, e uint32) int32 {
	if r.armAt[node] != e {
		r.armAt[node], r.armFrom[node] = e, 0
	}
	for r.armFrom[node] < p.n && r.alone[p.start+r.armFrom[node]] == e {
		r.step(1)
		r.armFrom[node]++
	}
	for a := r.armFrom[node]; a < p.n; a++ {
		r.step(1)
		if r.alone[p.start+a] != e && r.blocking(node, a, e) < 0 {
			return a
		}
	}
	return -1
}

// progress is what one step of the search without case splits did.
type progress uint8

const (
	propagated progress = iota // an OR left with one arm put that arm on the trail
	closed                     // every OR is closed, so the trail's model satisfies the predicate
	stuck                      // every open OR keeps two or more arms and the trail implies none
	conflict                   // an OR has no arm the trail allows
)

// propagate takes the search's next step without a case split. Each open OR
// in ors[from:] loses the arms the trail contradicts, which stay out for the
// rest of the search (stamped e in alone). An OR with an arm the trail
// implies holds already and closes; an OR left with one arm closes and puts
// that arm on the trail, and empty reports what assumeRange reports for it.
func (r *Reference) propagate(from int, e uint32) (out progress, empty bool) {
	out = closed
	for i := from; i < r.ors.n; i++ {
		o := &r.ors.buf[i]
		if o.closed {
			continue
		}
		p, neg := r.parts(o.f), o.f&1
		live, last := 0, int32(-1)
		for a := int32(0); a < p.n; a++ {
			r.step(1)
			slot := p.start + a
			if r.alone[slot] == e {
				continue
			}
			arm := r.refs.buf[slot] ^ neg
			if !r.consistentWith(arm) {
				r.alone[slot] = e
				continue
			}
			if r.armImplied(arm) {
				live = -1
				break
			}
			live, last = live+1, a
		}
		switch live {
		case -1:
			o.closed = true
		case 0:
			return conflict, false
		case 1:
			o.closed = true
			b, l0 := r.todo.n, r.lits.n
			r.todo.push(r.refs.buf[p.start+last] ^ neg)
			r.collect(b, -1)
			return propagated, r.assumeRange(l0, r.lits.n)
		default:
			out = stuck
		}
	}
	return out, false
}

// consistentWith reports whether the trail and f's literals under ANDs can
// hold together, leaving the trail as it found it. Of f's ORs, only one with
// no arm, which is FALSE, rules f out.
func (r *Reference) consistentWith(f ref) bool {
	lits, ors, undos, hard := r.lits.n, r.ors.n, r.undos.n, r.hard.n
	b := r.todo.n
	r.todo.push(f)
	r.collect(b, -1)
	ok := true
	for _, o := range r.ors.buf[ors:r.ors.n] {
		ok = ok && r.parts(o.f).n > 0
	}
	ok = ok && r.trailConsistent(r.assumeRange(lits, r.lits.n))
	r.lits.n, r.ors.n, r.hard.n = lits, ors, hard
	r.hardOK = min(r.hardOK, r.hard.n)
	r.undoTo(undos)
	return ok
}

// armImplied reports whether the trail implies f, which it does when f has
// no OR inside and the trail contradicts the negation of each literal under
// f's ANDs.
func (r *Reference) armImplied(f ref) bool {
	base := r.todo.n
	defer func() { r.todo.n = base }()
	r.todo.push(f)
	for r.todo.n > base {
		r.step(1)
		r.todo.n--
		g := r.todo.buf[r.todo.n]
		switch r.groupKind(g) {
		case kAnd:
			p, neg := r.parts(g), g&1
			for j := p.start; j < p.end(); j++ {
				r.todo.push(r.refs.buf[j] ^ neg)
			}
		case kOr:
			return false
		default:
			if r.consistentWith(g ^ 1) {
				return false
			}
		}
	}
	return true
}

// collect moves what the todo stack holds above base onto the trail: the
// literals under ANDs to the literal stack, and the ORs to the open ORs.
func (r *Reference) collect(base int, parent int32) {
	for r.todo.n > base {
		r.step(1)
		r.todo.n--
		f := r.todo.buf[r.todo.n]
		switch r.groupKind(f) {
		case kAnd:
			p, neg := r.parts(f), f&1
			for j := p.start; j < p.end(); j++ {
				r.todo.push(r.refs.buf[j] ^ neg)
			}
		case kOr:
			r.ors.push(openOr{f, parent, false})
		default:
			r.lits.push(r.literal(f))
		}
	}
}

func (r *Reference) keyAt(pos int32) ngKey {
	d := r.trail.buf[pos]
	return ngKey{int32(r.ors.buf[d.or].f >> 1), d.arm}
}

// addKey adds k to the nogood being built at the top of ngKeys, once.
func (r *Reference) addKey(k ngKey, m uint32) {
	if r.markAt[k.node] != m {
		r.markAt[k.node] = m
		r.ngKeys.push(k)
	}
}

// blocking is a learned nogood that rules out arm of node given the trail,
// or -1.
func (r *Reference) blocking(node, arm int32, e uint32) int32 {
	r.lookups++
	slot := r.nodes.buf[node].parts.start + arm
	if r.ngAt[slot] != e {
		return -1
	}
	for l := r.ngFirst[slot]; l >= 0; l = r.ngLinks.buf[l].next {
		link := r.ngLinks.buf[l]
		ks := r.nogoods.buf[link.nogood]
		held := true
		for _, k := range r.ngKeys.buf[ks.start:ks.end()] {
			if k.node != node && (r.chosenAt[k.node] != e || r.chosenArm[k.node] != k.arm) {
				held = false
				break
			}
		}
		if held {
			return link.nogood
		}
	}
	return -1
}

// learn sorts the nogood built at ngKeys[start:] by trail position and
// indexes it under each arm it names.
func (r *Reference) learn(start int, e uint32) {
	ks := r.ngKeys.buf[start:r.ngKeys.n]
	for i := 1; i < len(ks); i++ {
		for j := i; j > 0 && r.chosenPos[ks[j].node] < r.chosenPos[ks[j-1].node]; j-- {
			ks[j], ks[j-1] = ks[j-1], ks[j]
		}
	}
	r.step(int64(len(ks)))
	r.note(NoteLearning)
	n := int32(r.nogoods.n)
	r.nogoods.push(span{int32(start), int32(len(ks))})
	if len(ks) == 1 {
		r.alone[r.nodes.buf[ks[0].node].parts.start+ks[0].arm] = e
	}
	for _, k := range ks {
		slot := r.nodes.buf[k.node].parts.start + k.arm
		if r.ngAt[slot] != e {
			r.ngAt[slot], r.ngFirst[slot], r.ngLast[slot] = e, -1, -1
		}
		l := int32(r.ngLinks.n)
		r.ngLinks.push(ngLink{n, -1})
		if last := r.ngLast[slot]; last >= 0 {
			r.ngLinks.buf[last].next = l
		} else {
			r.ngFirst[slot] = l
		}
		r.ngLast[slot] = l
	}
}

// explainConflict builds at the top of ngKeys the decisions the failed
// check needs: the last one, and the earlier ones QuickXplain (Junker 2004)
// finds the check still needs with it.
func (r *Reference) explainConflict(e uint32) {
	if r.trail.n == 0 {
		return
	}
	last := int32(r.trail.n - 1)
	x := r.explain.n
	if last > 0 {
		r.explain.push(last)
		bg := r.explain.buf[x:r.explain.n]
		c0 := r.explain.n
		for j := int32(0); j < last; j++ {
			r.explain.push(j)
		}
		core := r.quickXplain(bg, r.explain.buf[c0:r.explain.n], true)
		for _, j := range core {
			r.ngKeys.push(r.keyAt(j))
		}
	}
	r.ngKeys.push(r.keyAt(last))
	r.explain.n = x
}

// quickXplain returns a smallest part of candidates that fails the check
// together with background, which alone passes it.
func (r *Reference) quickXplain(background, candidates []int32, changed bool) []int32 {
	if changed && !r.holds(background) {
		return nil
	}
	if len(candidates) <= 1 {
		return candidates
	}
	h := len(candidates) / 2
	first, second := candidates[:h], candidates[h:]
	right := r.quickXplain(r.concat(background, first), second, len(first) > 0)
	left := r.quickXplain(r.concat(background, right), first, len(right) > 0)
	return r.concat(left, right)
}

func (r *Reference) concat(a, b []int32) []int32 {
	x := r.explain.n
	for _, v := range a {
		r.explain.push(v)
	}
	for _, v := range b {
		r.explain.push(v)
	}
	return r.explain.buf[x:r.explain.n]
}

// holds checks the literals collected before the first decision with those
// of the decisions at the trail positions in js, in trail order.
func (r *Reference) holds(js []int32) bool {
	m := r.next()
	for _, j := range js {
		r.inCore[j] = m
	}
	top := r.lits.n
	for i := 0; i < int(r.trail.buf[0].lits); i++ {
		r.lits.push(r.lits.buf[i])
	}
	for j := 0; j < r.trail.n; j++ {
		if r.inCore[j] != m {
			continue
		}
		end := top
		if j+1 < r.trail.n {
			end = int(r.trail.buf[j+1].lits)
		}
		for i := int(r.trail.buf[j].lits); i < end; i++ {
			r.lits.push(r.lits.buf[i])
		}
	}
	ok := r.consistent(top, r.lits.n)
	r.lits.n = top
	return ok
}

func (r *Reference) literal(f ref) lit {
	nd := &r.nodes.buf[f>>1]
	l := lit{kind: nd.kind, pos: nd.pos, op: nd.op, term: nd.term, str: nd.str, c: nd.c, pairs: nd.pairs, ints: nd.ints}
	if f&1 == 1 {
		if l.kind == kLin {
			l.op = flip[l.op]
		} else {
			l.pos = !l.pos
		}
	}
	return l
}

// Lines gives a result as the plan lines delphi's online engine prints.
func Lines(res Result) []string {
	stopped := fmt.Sprintf("stopped: work budget of %d literals examined reached", res.Budget)
	if res.Cap != "" {
		stopped = "stopped: " + res.Cap + " reached"
	}
	switch res.Verdict {
	case Unsatisfiable:
		return skipped(res, []string{"unsatisfiable"})
	case Valid:
		return skipped(res, []string{"valid"})
	}
	lines := []string{"satisfiable"}
	if res.Verdict == Unknown {
		lines = []string{"unknown"}
	}
	for _, l := range res.Redundant {
		as := "FALSE"
		if l.AsTrue {
			as = "TRUE"
		}
		lines = append(lines, "redundant: "+l.Text+", as "+as)
	}
	if res.Stopped || res.Verdict == Unknown {
		lines = append(lines, stopped)
	}
	return skipped(res, lines)
}

// skipped notes theory combination skipped past the variable cap, which can miss a
// contradiction.
func skipped(res Result, lines []string) []string {
	if res.CombinationSkipped > 0 {
		lines = append(lines, fmt.Sprintf("note: theory combination skipped in %d checks past %d variables",
			res.CombinationSkipped, MaxCombinedVariables))
	}
	return lines
}
