// branches.go resolves the conditional compilation of a C# file into readings.
// Each reading is the token stream of one choice of branches, and what the readings declare is joined.

package dotnetimpact

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// directiveKind is what a preprocessor line does to the branches of conditional compilation.
type directiveKind int

const (
	directiveIf directiveKind = iota
	directiveElif
	directiveElse
	directiveEndif
)

// directiveKinds are the directives that open, part or close a conditional group, by their keyword.
var directiveKinds = map[string]directiveKind{
	"if": directiveIf, "elif": directiveElif, "else": directiveElse, "endif": directiveEndif,
}

// directive is one line of conditional compilation.
type directive struct {
	kind directiveKind
	// token is the index of the first token after the line.
	token int
}

// branch is the code of one branch of a conditional group, or of a whole text.
type branch []passage

// passage is a run of tokens, or a conditional group when it has branches.
type passage struct {
	tokens   []token
	branches []branch
}

// openGroup is a conditional group whose end has not been read.
type openGroup struct {
	// before is the code of the enclosing branch up to the group.
	before   branch
	branches []branch
	hasElse  bool
}

// close returns the enclosing branch with the group in it, whose last branch is last.
// A group without an `#else` also has an empty branch.
func (g openGroup) close(last branch) branch {
	branches := append(g.branches, last)
	if !g.hasElse {
		branches = append(branches, branch{})
	}
	return append(g.before, passage{branches: branches})
}

// parseBranches returns the text of tokens as a tree of its conditional groups.
// The text may be cut from a file: it may start or end inside a group.
func parseBranches(tokens []token, directives []directive) branch {
	var current branch
	var open []openGroup
	from := 0
	for _, d := range directives {
		current = append(current, passage{tokens: tokens[from:d.token]})
		from = d.token
		switch d.kind {
		case directiveIf:
			open = append(open, openGroup{before: current})
			current = nil
		case directiveElif, directiveElse:
			if len(open) == 0 {
				open = append(open, openGroup{})
			}
			group := &open[len(open)-1]
			group.branches = append(group.branches, current)
			group.hasElse = group.hasElse || d.kind == directiveElse
			current = nil
		case directiveEndif:
			if len(open) > 0 {
				current = open[len(open)-1].close(current)
				open = open[:len(open)-1]
			}
		}
	}
	current = append(current, passage{tokens: tokens[from:]})
	for ; len(open) > 0; open = open[:len(open)-1] {
		current = open[len(open)-1].close(current)
	}
	return current
}

// readings returns token streams of b that together hold every branch, each stream holding one branch of every group.
// The first stream takes the first branch of every group.
func (b branch) readings() [][]token {
	if len(b) == 1 && len(b[0].branches) == 0 {
		return [][]token{b[0].tokens}
	}
	streams := make([][]token, b.width())
	for i := range streams {
		streams[i] = b.appendReading(nil, i)
	}
	return streams
}

// width returns how many readings it takes to hold every branch of b.
func (b branch) width() int {
	widest := 1
	for _, p := range b {
		sum := 0
		for _, inner := range p.branches {
			sum += inner.width()
		}
		widest = max(widest, sum)
	}
	return widest
}

// appendReading appends to stream the tokens of the reading of b numbered number.
// A group with fewer readings than that gives its last one.
func (b branch) appendReading(stream []token, number int) []token {
	for _, p := range b {
		stream = append(stream, p.tokens...)
		left := number
		for i, inner := range p.branches {
			width := inner.width()
			if left < width || i == len(p.branches)-1 {
				stream = inner.appendReading(stream, min(left, width-1))
				break
			}
			left -= width
		}
	}
	return stream
}

// braceDepth returns how many more braces b opens than it closes, by the first branch of every group.
// settled reports whether the branches of every group agree on that number.
func (b branch) braceDepth() (depth int, settled bool) {
	settled = true
	for _, p := range b {
		for _, t := range p.tokens {
			switch {
			case t.ident:
			case t.text == "{":
				depth++
			case t.text == "}":
				depth--
			}
		}
		first := 0
		for i, inner := range p.branches {
			innerDepth, innerSettled := inner.braceDepth()
			if i == 0 {
				first = innerDepth
			}
			settled = settled && innerSettled && innerDepth == first
		}
		depth += first
	}
	return depth, settled
}

// namesUnsettled reports whether two conditional groups of b, code of the source text src, stand apart.
// Two stand apart when neither holds the other.
// One of them must also have branches that leave different namespaces or types open.
func (b branch) namesUnsettled(src string) bool {
	total := b.groups()
	var search func(b branch, around int) bool
	search = func(b branch, around int) bool {
		var before []token
		for _, p := range b {
			if len(p.branches) == 0 {
				before = p.tokens
				continue
			}
			inside := 0
			for _, inner := range p.branches {
				inside += inner.groups()
			}
			if total > around+1+inside && p.namesDiffer(src, openHeader(before)) {
				return true
			}
			if slices.ContainsFunc(p.branches, func(inner branch) bool { return search(inner, around+1) }) {
				return true
			}
		}
		return false
	}
	return search(b, 0)
}

// openHeader returns the unfinished namespace or type header that ends tokens: its keyword and the dotted name so far.
// It returns none when tokens do not end in one.
func openHeader(tokens []token) []token {
	for i := len(tokens) - 1; i >= 0; i-- {
		switch t := tokens[i]; {
		case t.ident && (t.text == "namespace" || slices.Contains(typeKeywords, t.text)):
			return tokens[i:]
		case !t.ident && t.text != ".":
			return nil
		}
	}
	return nil
}

// groups returns the number of conditional groups in b, nested ones included.
func (b branch) groups() int {
	count := 0
	for _, p := range b {
		if len(p.branches) > 0 {
			count++
		}
		for _, inner := range p.branches {
			count += inner.groups()
		}
	}
	return count
}

// namesDiffer reports whether the branches of the conditional group p leave different names in force.
// src is the source text that holds the group, and head is the unfinished header right before it, if any.
func (p passage) namesDiffer(src string, head []token) bool {
	first := p.branches[0].namesInForce(src, head)
	return slices.ContainsFunc(p.branches[1:], func(other branch) bool { return other.namesInForce(src, head) != first })
}

// namesInForce returns the names that b, code of the source text src, leaves in force, as one string.
// They are its file-scoped namespace and the kind and name of every brace it leaves open.
// A namespace or type header that ends b counts as open, since its brace follows b.
// head is the unfinished header right before b, if any.
func (b branch) namesInForce(src string, head []token) string {
	tokens := append(b.appendReading(slices.Clone(head), 0), token{text: "{", pos: len(src)})
	p := parseTokens("", src+"{", tokens, nil)
	var names strings.Builder
	names.WriteString(p.fileNamespace)
	for _, f := range p.frames {
		fmt.Fprintf(&names, " %d:%s", f.kind, f.name)
	}
	return names.String()
}

// joinReading adds to s what other, another reading of the same file, declares.
// src is the file's source text.
func (s *sourceFile) joinReading(src string, other sourceFile) {
	s.TopLevel = s.TopLevel || other.TopLevel
	s.CustomCategories = s.CustomCategories || other.CustomCategories
	s.Binding = s.Binding || other.Binding
	s.Initializer = s.Initializer || other.Initializer
	s.Collections = append(s.Collections, other.Collections...)
	s.CollectionUses = append(s.CollectionUses, other.CollectionUses...)
	s.Served = append(s.Served, other.Served...)
	maps.Copy(s.GlobalUsings, other.GlobalUsings)
	for _, name := range other.Extensions {
		if !slices.Contains(s.Extensions, name) {
			s.Extensions = append(s.Extensions, name)
		}
	}
	for _, decl := range other.Types {
		s.joinType(src, decl)
	}
}

// joinType adds decl, a type of another reading of the file, whose source text is src.
// A declaration both readings hold with the same head stays one type.
// A method both hold in one class stays one method, whose text spans what each reading holds of it.
func (s *sourceFile) joinType(src string, decl typeDecl) {
	class := qualifiedName(decl)
	same := -1
	for i := range s.Types {
		known := &s.Types[i]
		if known.Name != decl.Name || qualifiedName(*known) != class {
			continue
		}
		decl.TestMethods = slices.DeleteFunc(decl.TestMethods, func(method testMethod) bool {
			at := slices.IndexFunc(known.TestMethods, func(other testMethod) bool { return other.Pos == method.Pos })
			if at < 0 {
				return false
			}
			known.TestMethods[at].Open = known.TestMethods[at].Open || method.Open
			known.TestMethods[at].Renamed = known.TestMethods[at].Renamed || method.Renamed
			merged := &known.TestMethods[at]
			start := min(merged.Start, method.Start)
			end := max(merged.Start+len(merged.Text), method.Start+len(method.Text))
			merged.Start, merged.Text = start, src[start:end]
			return true
		})
		if known.Pos == decl.Pos && known.Kind == decl.Kind && known.Abstract == decl.Abstract && known.Base == decl.Base {
			same = i
		}
	}
	if same < 0 {
		s.Types = append(s.Types, decl)
		return
	}
	known := &s.Types[same]
	known.Partial = known.Partial || decl.Partial
	known.TestAttributed = known.TestAttributed || decl.TestAttributed
	known.SetUpFixture = known.SetUpFixture || decl.SetUpFixture
	known.APIController = known.APIController || decl.APIController
	known.HasTestMethod = known.HasTestMethod || decl.HasTestMethod
	known.Open = known.Open || decl.Open
	known.Renamed = known.Renamed || decl.Renamed
	known.TestMethods = append(known.TestMethods, decl.TestMethods...)
}

// sortDeclarations puts the types of s, and the test methods of each, in source order.
func (s *sourceFile) sortDeclarations() {
	slices.SortStableFunc(s.Types, func(a, b typeDecl) int { return cmp.Compare(a.Pos, b.Pos) })
	for _, decl := range s.Types {
		slices.SortStableFunc(decl.TestMethods, func(a, b testMethod) int { return cmp.Compare(a.Pos, b.Pos) })
	}
}
