package lenscheck

import (
	"fmt"
	"sort"
	"strings"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/token"

	"github.com/sdboyer/thema/internal/compat"
	"github.com/sdboyer/thema/internal/cuetil"
	"github.com/sdboyer/thema/internal/cueview"
)

// patternKind is the form of a comprehension's or lacuna's condition.
type patternKind int

const (
	// opaque is a condition the checker could not classify. It never matches
	// another pattern, so coverage beneath it stays Unknown.
	opaque patternKind = iota
	// presence is p != _|_ (neg: p == _|_).
	presence
	// equality is p == c for a literal c (neg: p != c).
	equality
	// typeTest is (p & T) != _|_ for a type or literal T (neg: == _|_).
	typeTest
)

// A pattern is one condition a comprehension or lacuna applies to the input,
// classified so that the walk can refine the source beneath it and compare
// patterns to one another.
type pattern struct {
	// root names the lens field the path is beneath, for messages.
	root string
	kind patternKind
	path cue.Path // the input path tested
	neg  bool
	lit  string    // equality: the literal; typeTest: the type, as written
	val  cue.Value // the literal or type
	text string    // opaque: the condition as written
	// safe is set for an equality written as a type test, (p & c) != _|_,
	// which is false rather than an error where p is absent.
	safe bool
}

// key identifies the condition, for comparing patterns: the kind, path and
// polarity, and the literal or type by its value, so that == 1 and != 0x1 are
// a pattern and its negation.
func (g pattern) key() string {
	switch g.kind {
	case opaque:
		return "opaque|" + g.text
	case presence:
		return fmt.Sprintf("%d|%s|%v", g.kind, g.path, g.neg)
	}
	return fmt.Sprintf("%d|%s|%v|%s", g.kind, g.path, g.neg, fmtv(g.val))
}

func (g pattern) negated() pattern {
	g.neg = !g.neg
	return g
}

func (g pattern) String() string {
	p := rootRef(g.root, g.path)
	switch g.kind {
	case presence:
		if g.neg {
			return p + " == _|_"
		}
		return p + " != _|_"
	case equality:
		if g.safe {
			if g.neg {
				return "(" + p + " & " + g.lit + ") == _|_"
			}
			return "(" + p + " & " + g.lit + ") != _|_"
		}
		if g.neg {
			return p + " != " + g.lit
		}
		return p + " == " + g.lit
	case typeTest:
		if g.neg {
			return "(" + p + " & " + g.lit + ") == _|_"
		}
		return "(" + p + " & " + g.lit + ") != _|_"
	}
	return g.text
}

func patternsString(gs []pattern) string {
	if len(gs) == 0 {
		return "no condition"
	}
	var ss []string
	for _, g := range gs {
		ss = append(ss, g.String())
	}
	return strings.Join(ss, " && ")
}

func patternsKey(gs []pattern) string {
	var ss []string
	for _, g := range gs {
		ss = append(ss, g.key())
	}
	return strings.Join(ss, "&")
}

func describePatternSets(sets [][]pattern) string {
	var ss []string
	seen := map[string]bool{}
	for _, gs := range sets {
		s := patternsString(gs)
		if !seen[s] {
			seen[s] = true
			ss = append(ss, s)
		}
	}
	sort.Strings(ss)
	return strings.Join(ss, "; ")
}

// parsePattern classifies a condition: a presence test, an equality or a type
// test on an input path, a bool input path (the equality with true), the
// negation of one of these, or a conjunction (&&) of them. Operands are matched
// in either order, since export may reorder them.
func (w *walker) parsePattern(x ast.Expr) ([]pattern, bool) {
	if p, ok := w.pathOf(x); ok {
		src := w.lookupSource(p, nil)
		if !src.declared || len(src.branches) == 0 {
			return nil, false
		}
		for _, b := range src.branches {
			if b.IncompleteKind() != cue.BoolKind {
				return nil, false
			}
		}
		return []pattern{{root: w.from, kind: equality, path: p, lit: trueName, val: w.ctx.CompileString(trueName)}}, true
	}
	switch e := x.(type) {
	case *ast.ParenExpr:
		return w.parsePattern(e.X)
	case *ast.UnaryExpr:
		if e.Op == token.NOT {
			gs, ok := w.parsePattern(e.X)
			if ok && len(gs) == 1 && gs[0].kind != opaque {
				return []pattern{gs[0].negated()}, true
			}
		}
	case *ast.BinaryExpr:
		switch e.Op {
		case token.LAND:
			l, ok1 := w.parsePattern(e.X)
			r, ok2 := w.parsePattern(e.Y)
			return append(l, r...), ok1 && ok2
		case token.EQL, token.NEQ:
			if other, ok := bottomSide(e); ok {
				neg := e.Op == token.EQL
				if p, ok := w.pathOf(other); ok {
					return []pattern{{root: w.from, kind: presence, path: p, neg: neg}}, true
				}
				if be, ok := stripParens(other).(*ast.BinaryExpr); ok && be.Op == token.AND {
					for _, pair := range [][2]ast.Expr{{be.X, be.Y}, {be.Y, be.X}} {
						p, ok := w.pathOf(pair[0])
						if !ok {
							continue
						}
						// (p & c) != _|_ for a literal c is p == c: input is data,
						// so the unification succeeds exactly when p is c.
						if lv, ok := w.literalValue(pair[1]); ok {
							return []pattern{{root: w.from, kind: equality, path: p, neg: neg, lit: text(pair[1]), val: lv, safe: true}}, true
						}
						if tv, ok := w.constraintValue(pair[1]); ok {
							return []pattern{{root: w.from, kind: typeTest, path: p, neg: neg, lit: text(pair[1]), val: tv}}, true
						}
					}
				}
				return nil, false
			}
			for _, pair := range [][2]ast.Expr{{e.X, e.Y}, {e.Y, e.X}} {
				p, ok := w.pathOf(pair[0])
				if !ok {
					continue
				}
				if lv, ok := w.literalValue(pair[1]); ok {
					return []pattern{{root: w.from, kind: equality, path: p, neg: e.Op == token.NEQ, lit: text(pair[1]), val: lv}}, true
				}
			}
		}
	}
	return nil, false
}

func stripParens(x ast.Expr) ast.Expr {
	for {
		p, ok := x.(*ast.ParenExpr)
		if !ok {
			return x
		}
		x = p.X
	}
}

// bottomSide returns the operand of e that is not _|_, if one is.
func bottomSide(e *ast.BinaryExpr) (ast.Expr, bool) {
	if _, ok := stripParens(e.Y).(*ast.BottomLit); ok {
		return e.X, true
	}
	if _, ok := stripParens(e.X).(*ast.BottomLit); ok {
		return e.Y, true
	}
	return nil, false
}

// literalValue returns the value of x if it is a scalar literal.
func (w *walker) literalValue(x ast.Expr) (cue.Value, bool) {
	switch e := stripParens(x).(type) {
	case *ast.BasicLit:
		if e.Kind == token.FLOAT {
			return cue.Value{}, false
		}
	case *ast.UnaryExpr:
		if lit, ok := e.X.(*ast.BasicLit); !ok || e.Op != token.SUB || lit.Kind != token.INT {
			return cue.Value{}, false
		}
	case *ast.Ident:
		if !w.predeclared(e) || (!isBoolName(e.Name) && e.Name != "null") {
			return cue.Value{}, false
		}
	default:
		return cue.Value{}, false
	}
	v := w.ctx.BuildExpr(x)
	return v, v.Err() == nil
}

// constraintValue returns the value of x if it is a constraint written without
// references: a predeclared type (string, int32), a literal, a bound, or a
// disjunction or conjunction of these.
func (w *walker) constraintValue(x ast.Expr) (cue.Value, bool) {
	var ok func(x ast.Expr) bool
	ok = func(x ast.Expr) bool {
		switch e := x.(type) {
		case *ast.ParenExpr:
			return ok(e.X)
		case *ast.BasicLit:
			return true
		case *ast.Ident:
			return w.predeclared(e)
		case *ast.UnaryExpr:
			return ok(e.X)
		case *ast.BinaryExpr:
			return (e.Op == token.OR || e.Op == token.AND) && ok(e.X) && ok(e.Y)
		}
		return false
	}
	if !ok(x) {
		return cue.Value{}, false
	}
	v := w.ctx.BuildExpr(x)
	return v, v.Err() == nil
}

// checkPatterns checks the patterns gs, applied where outer are already true:
// an equality p == c tests a path that must be present (an absent operand is
// an error, not false; the form (p & c) != _|_ is false there), and every
// tested path must be declared.
func (w *walker) checkPatterns(gs, outer []pattern, subj string, pos token.Pos) {
	for _, g := range gs {
		if g.kind == opaque {
			continue
		}
		src := w.lookupSource(g.path, outer)
		if !src.declared {
			clause, help := w.undeclaredInput(g.path)
			w.add(Finding{Path: subj, Verdict: NotTotal, Rule: RuleSourceUndeclared,
				Detail: fmt.Sprintf("is under the pattern %s, but the source schema does not declare %s%s", g, w.inputRef(g.path), clause), Help: help, Pos: pos})
			continue
		}
		if g.kind != equality {
			continue
		}
		if !src.present && !g.safe {
			w.add(Finding{Path: subj, Verdict: NotTotal, Rule: RulePatternAbsent,
				Detail: fmt.Sprintf("is under the pattern %s, but %s may be absent (%s), and comparing an absent field is an error rather than false", g, w.inputRef(g.path), src.why), Help: fmt.Sprintf("test presence first: if %s != _|_", w.inputRef(g.path)), Pos: pos})
		}
		for _, b := range src.branches {
			if b.IncompleteKind()&cue.FloatKind != 0 {
				// CUE compares numbers by value: 5.0 == 5. The equality is true
				// for a float the path may have, and says nothing about its kind.
				w.add(Finding{Path: subj, Verdict: Unknown, Rule: RuleUnknownPattern,
					Detail: fmt.Sprintf("is under the pattern %s, but %s may be a float, and CUE compares numbers by value (5.0 == 5), so the equality does not say what %s is", g, w.inputRef(g.path), w.inputRef(g.path)), Help: fmt.Sprintf("test its type first: if (%s & int) != _|_", w.inputRef(g.path)), Pos: pos})
				break
			}
		}
	}
}

// establishes reports whether gs establish that input path p is present: a
// presence test, type test or equality (not negated) on p or a path beneath
// it. An equality that is true compared a present value (an absent one is an
// error, or false in the (p & c) != _|_ form).
func establishes(gs []pattern, p cue.Path) bool {
	for _, g := range gs {
		if g.kind != opaque && !g.neg && cuetil.PathHasPrefix(g.path, p) {
			return true
		}
	}
	return false
}

// refine narrows the alternatives of the source at p by the patterns on p and
// on paths beneath it. On p itself: an equality keeps each alternative unified
// with the literal (none, where no alternative admits it: the arm is dead), a
// negated one removes a constant alternative, a type test keeps what unifies
// with the type, a negated one drops the alternatives the type subsumes. An
// alternative that may be a float is not fixed by an equality (checkPatterns
// reports it). On a path beneath p, an alternative is kept where the pattern
// can be true within it: where it declares the path and the pattern keeps some
// alternative of the path there (a presence test, where it may be present; a
// negated one, where it may be absent), or where it does not declare the path
// and the pattern is negated. It returns the alternatives kept, each one's
// index among the alternatives given, and whether any pattern applied.
func (w *walker) refine(branches []cue.Value, p cue.Path, gs []pattern) ([]cue.Value, []int, bool) {
	idx := make([]int, len(branches))
	for i := range idx {
		idx[i] = i
	}
	refined := false
	for _, g := range gs {
		if g.kind == opaque {
			continue
		}
		var out []cue.Value
		var oidx []int
		keep := func(i int, b cue.Value) {
			out = append(out, b)
			oidx = append(oidx, idx[i])
		}
		switch {
		case g.path.String() == p.String():
			if g.kind == presence {
				continue
			}
			for i, b := range branches {
				switch {
				case g.kind == equality && !g.neg:
					if b.IncompleteKind()&cue.FloatKind != 0 {
						keep(i, b)
						continue
					}
					if u := b.Unify(g.val); u.Validate(cue.Concrete(true)) == nil {
						keep(i, u)
					}
				case g.kind == equality && g.neg:
					if compat.ConstantTarget(b) && cuetil.Equal(b, g.val) == nil {
						continue
					}
					keep(i, b)
				case g.kind == typeTest && !g.neg:
					u := b.Unify(g.val)
					if u.Validate() == nil {
						for _, a := range compat.Branches(u) {
							keep(i, a)
						}
					}
				case g.kind == typeTest && g.neg:
					if g.val.Subsume(b, cue.Raw()) == nil {
						continue
					}
					keep(i, b)
				}
			}
		case cuetil.PathHasPrefix(g.path, p):
			rel := cuetil.TrimPathPrefix(g.path, p)
			for i, b := range branches {
				alts, declared, present := w.childAlternatives(b, rel)
				switch {
				case !declared:
					// The alternative has no such path: a pattern on it cannot
					// be true (an equality is an error there, which
					// checkPatterns reports; the other forms are false), and a
					// negated one is.
					if g.neg {
						keep(i, b)
					}
				case g.kind == presence:
					if !g.neg || !present {
						keep(i, b)
					}
				default:
					if kept, _, _ := w.refine(alts, g.path, []pattern{g}); len(kept) > 0 {
						keep(i, b)
					}
				}
			}
		default:
			continue
		}
		refined = true
		branches, idx = out, oidx
	}
	return branches, idx, refined
}

// childAlternatives walks rel beneath the source alternative b: the
// alternatives the path may be within b, whether b declares it (at every
// step, in some alternative), and whether every instance of b has it.
func (w *walker) childAlternatives(b cue.Value, rel cue.Path) (alts []cue.Value, declared, present bool) {
	cur := []cue.Value{b}
	present = true
	for _, sel := range rel.Selectors() {
		var next []cue.Value
		n := 0
		for _, v := range cur {
			for _, alt := range compat.Branches(v) {
				n++
				if alt.IncompleteKind() == cue.TopKind {
					next = append(next, alt)
					present = false
					continue
				}
				child, csel, ok := cuetil.DeclaredChild(w.ctx, alt, sel)
				if !ok {
					continue
				}
				next = append(next, child)
				if _, ok := presentIn(alt, sel, csel); !ok {
					present = false
				}
			}
		}
		if len(next) == 0 {
			return nil, false, false
		}
		if len(next) < n {
			present = false
		}
		cur = next
	}
	for _, v := range cur {
		alts = append(alts, compat.Branches(v)...)
	}
	return alts, true, present
}

// guarded returns the conjuncts of x, read by subj, that are part of its
// value where the patterns gs are true. A conjunct reached through arms (a
// reference into a field written under if) is part of it only where the arms'
// patterns are true: one whose patterns cannot be true together with gs is
// dropped (unless every one is, when nothing is), and the rest must together
// be true wherever gs are, or the read may find the field absent, which is an
// error. ok is false, with the reason as a finding's detail, where that
// cannot be proven. Within a hidden field no coverage is required: an absent
// field leaves it incomplete, as an absent input path does.
func (w *walker) guarded(x ast.Expr, subj string, gs []pattern) (conjs []cueview.Conjunct, detail, help string, ok bool) {
	var cands, arms [][]pattern
	all := w.tree.Conjuncts(x)
	for _, c := range all {
		if len(c.Arms) == 0 {
			conjs, cands = append(conjs, c), append(cands, nil)
			continue
		}
		ags := w.clausePatterns(c.Arms)
		arms = append(arms, ags)
		if patternsDisjoint(ags, gs) {
			continue
		}
		var rest []pattern
		for _, g := range ags {
			if !patternsImplied(gs, []pattern{g}) {
				rest = append(rest, g)
			}
		}
		conjs, cands = append(conjs, c), append(cands, rest)
	}
	if len(conjs) == 0 {
		conjs = all
	}
	if len(arms) == 0 || w.hidden > 0 || w.covers(cands) {
		return conjs, "", "", true
	}
	return conjs, fmt.Sprintf("reads %s, which is written only under %s, and the checker cannot prove it true wherever %s is written%s", text(x), describePatternSets(arms), subj, underPatterns(gs)),
		fmt.Sprintf("write %s under the same patterns, or %s on every path", subj, text(x)), false
}

// clausePatterns returns the patterns of the clauses of arms, in order: a
// clause that is not a pattern, or a for clause, is opaque.
func (w *walker) clausePatterns(arms []*ast.Comprehension) []pattern {
	var out []pattern
	for _, a := range arms {
		for _, cl := range a.Clauses {
			switch c := cl.(type) {
			case *ast.IfClause:
				if g, ok := w.parsePattern(c.Condition); ok {
					out = append(out, g...)
					continue
				}
				out = append(out, pattern{root: w.from, kind: opaque, text: text(c.Condition)})
			case *ast.ForClause:
				out = append(out, pattern{root: w.from, kind: opaque, text: "for over " + text(c.Source)})
			default:
				out = append(out, pattern{root: w.from, kind: opaque, text: text(cl)})
			}
		}
	}
	return out
}

// patternsHavePrefix reports whether gs begins with prefix.
func patternsHavePrefix(gs, prefix []pattern) bool {
	if len(gs) < len(prefix) {
		return false
	}
	for i, g := range prefix {
		if gs[i].key() != g.key() {
			return false
		}
	}
	return true
}

// patternsImplied reports whether every pattern in gs is among have, or is a
// presence test that have establish.
func patternsImplied(have, gs []pattern) bool {
	for _, g := range gs {
		found := g.kind == presence && !g.neg && establishes(have, g.path)
		for _, h := range have {
			if h.key() == g.key() && g.kind != opaque {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// patternsDisjoint reports whether a and b can never be true together: one
// has a pattern the other negates, or each tests the same path for a value or
// type and no value satisfies both (the two unify to an error).
func patternsDisjoint(a, b []pattern) bool {
	for _, g := range a {
		if g.kind == opaque {
			continue
		}
		for _, h := range b {
			if h.key() == g.negated().key() {
				return true
			}
			if g.kind != presence && h.kind != presence && !g.neg && !h.neg &&
				g.path.String() == h.path.String() && g.val.Unify(h.val).Err() != nil {
				return true
			}
		}
	}
	return false
}

// covers reports whether the pattern sets cands, each the conditions under
// which some write gives a field its value, are together true for every
// instance. An empty set is unconditional. Otherwise the sets' first patterns
// must test one path and together cover it (coverSet), and beneath each first
// pattern the rest must cover in turn.
func (w *walker) covers(cands [][]pattern) bool {
	for _, c := range cands {
		if len(c) == 0 {
			return true
		}
	}
	if len(cands) == 0 {
		return false
	}
	var firsts []pattern
	seen := map[string]bool{}
	for _, c := range cands {
		g := c[0]
		if g.kind == opaque || g.path.String() != cands[0][0].path.String() {
			return false
		}
		if !seen[g.key()] {
			seen[g.key()] = true
			firsts = append(firsts, g)
		}
	}
	if !w.coverSet(firsts) {
		return false
	}
	for _, f := range firsts {
		var rest [][]pattern
		for _, c := range cands {
			if c[0].key() == f.key() {
				rest = append(rest, c[1:])
			}
		}
		if !w.covers(rest) {
			return false
		}
	}
	return true
}

// coverSet reports whether the patterns, all on one input path, are together
// true for every instance: a pattern and its negation; type tests one of which
// subsumes each alternative of the path; or equalities with every alternative
// of the path, each a constant, or with both true and false for a bool
// alternative. The latter two need the path present.
func (w *walker) coverSet(firsts []pattern) bool {
	for i, a := range firsts {
		for _, b := range firsts[i+1:] {
			if a.negated().key() == b.key() {
				return true
			}
		}
	}
	allTypes, allEq := true, true
	for _, g := range firsts {
		allTypes = allTypes && g.kind == typeTest && !g.neg
		allEq = allEq && g.kind == equality && !g.neg
	}
	if !allTypes && !allEq {
		return false
	}
	src := w.lookupSource(firsts[0].path, nil)
	if !src.declared || !src.present || len(src.branches) == 0 {
		return false
	}
	for _, b := range src.branches {
		ok := allEq && b.IncompleteKind() == cue.BoolKind && !compat.ConstantTarget(b) &&
			w.hasEquality(firsts, trueName) && w.hasEquality(firsts, falseName)
		for _, g := range firsts {
			if allTypes && g.val.Subsume(b, cue.Raw()) == nil {
				ok = true
				break
			}
			if allEq && compat.ConstantTarget(b) && cuetil.Equal(b, g.val) == nil {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// hasEquality reports whether one of the patterns is an equality with the
// literal lit.
func (w *walker) hasEquality(gs []pattern, lit string) bool {
	v := w.ctx.CompileString(lit)
	for _, g := range gs {
		if g.kind == equality && !g.neg && cuetil.Equal(g.val, v) == nil {
			return true
		}
	}
	return false
}
