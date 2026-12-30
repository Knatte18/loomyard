// branches.go classifies the candidates of an ambiguous answer that one file declares once per branch.
// Such a branch is a Python `if` or `try` clause, a C# `#if` branch or a Rust `cfg` attribute.

package planglyph

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unsafe"

	treesitter "github.com/tree-sitter/go-tree-sitter"
	python "github.com/tree-sitter/tree-sitter-python/bindings/go"

	"github.com/Knatte18/quarry/quarry"
)

// branchRule tells which branches of one language's source a declaration stands in, and which of them exclude each other.
type branchRule struct {
	// around returns the branches of source that the declaration of symbol stands in, innermost first.
	around func(source []byte, symbol quarry.Symbol) []branch
	// exclude reports whether two different clauses of one statement never both leave their declarations in force.
	// The kind of a statement's first clause is empty.
	exclude func(statement, a, b string) bool
}

// branchGrammar tells where one language's source divides into branches.
// Every kind is a node kind of the language's grammar.
type branchGrammar struct {
	language func() unsafe.Pointer
	// statements are the kinds of the statements that divide into clauses.
	statements []string
	// clauses are the kinds of the clauses after a statement's first, each a direct child of its statement.
	clauses []string
}

var (
	pythonBranches = branchRule{
		around: branchGrammar{
			language:   python.Language,
			statements: []string{"if_statement", "try_statement"},
			clauses:    []string{"elif_clause", "else_clause", "except_clause", "finally_clause"},
		}.branchesAround,
		exclude: func(statement, a, b string) bool {
			if statement == "if_statement" {
				return true
			}
			// The body and the else clause of a try both run, and the finally clause always runs.
			return (a == "except_clause" || b == "except_clause") && a != "finally_clause" && b != "finally_clause"
		},
	}
	csharpBranches = branchRule{
		around:  csharpBranchesAround,
		exclude: func(string, string, string) bool { return true },
	}
)

// branch is one clause a declaration stands in.
type branch struct {
	// statement is the first byte of the statement the clause belongs to.
	statement     uint
	statementKind string
	// clause is the first byte of the clause, and clauseKind its kind.
	// They are zero and empty for the statement's first clause.
	clause     uint
	clauseKind string
	// header is the clause's first line and where it stands.
	header string
}

// classify describes the innermost branch each candidate's declaration stands in, in its file under worktreeRoot.
// The answer is partitioned when it has several candidates and every two stand in clauses that exclude each other.
// A property's accessors in one clause count as one declaration.
// A candidate in no branch, or in a file that cannot be read, is described as carrying no constraint.
func (r branchRule) classify(worktreeRoot string, candidates []quarry.Symbol) ambiguity {
	result := unconstrainedCandidates(worktreeRoot, candidates)
	branches := make([][]branch, len(candidates))
	for i, candidate := range candidates {
		source, err := os.ReadFile(filepath.Join(worktreeRoot, filepath.FromSlash(candidate.File)))
		if err != nil {
			continue
		}
		branches[i] = r.around(source, candidate)
		if len(branches[i]) > 0 {
			result.Candidates[i].Constraint = branches[i][0].header
		}
	}
	result.Partitioned = len(candidates) >= 2
	for i := range candidates {
		for j := range i {
			sameFile := candidates[i].File == candidates[j].File
			// Part marks an accessor of an earlier declaration of its name in its scope.
			if sameFile && candidates[i].Part && slices.Equal(branches[i], branches[j]) {
				continue
			}
			if !sameFile || !r.excludeEachOther(branches[i], branches[j]) {
				result.Partitioned = false
			}
		}
	}
	return result
}

// branchesAround returns the branches of source that the declaration of symbol stands in, innermost first.
func (g branchGrammar) branchesAround(source []byte, symbol quarry.Symbol) []branch {
	parser := treesitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(treesitter.NewLanguage(g.language())); err != nil {
		panic(fmt.Sprintf("planglyph: a linked grammar does not fit the linked tree-sitter: %v", err))
	}
	tree := parser.Parse(source, nil)
	defer tree.Close()

	var branches []branch
	child := tree.RootNode().DescendantForByteRange(uint(symbol.DeclStart), uint(symbol.DeclEnd))
	for child != nil {
		statement := child.Parent()
		if statement != nil && slices.Contains(g.statements, statement.Kind()) {
			b := branch{statement: statement.StartByte(), statementKind: statement.Kind()}
			opening := statement
			if slices.Contains(g.clauses, child.Kind()) {
				b.clause, b.clauseKind = child.StartByte(), child.Kind()
				opening = child
			}
			line, _, _ := strings.Cut(string(source[opening.StartByte():]), "\n")
			b.header = fmt.Sprintf("`%s` at line %d", strings.TrimSpace(line), opening.StartPosition().Row+1)
			branches = append(branches, b)
		}
		child = statement
	}
	return branches
}

// excludeEachOther reports whether two declarations of one file stand in clauses that exclude each other.
// a and b are the branches around them, innermost first.
func (r branchRule) excludeEachOther(a, b []branch) bool {
	for depth := 1; depth <= min(len(a), len(b)); depth++ {
		outerA, outerB := a[len(a)-depth], b[len(b)-depth]
		if outerA.statement != outerB.statement {
			return false
		}
		if outerA.clause != outerB.clause {
			return r.exclude(outerA.statementKind, outerA.clauseKind, outerB.clauseKind)
		}
	}
	return false
}

// rustCfgAttribute matches the start of a Rust `cfg` attribute, which `cfg_attr` is not.
var rustCfgAttribute = regexp.MustCompile(`^#\[\s*cfg\s*\(`)

// rustCfgCandidates describes each Rust candidate by the `cfg` attributes of its own head.
// It reports the answer partitioned when each of at least two candidates carries one.
func rustCfgCandidates(worktreeRoot string, candidates []quarry.Symbol) ambiguity {
	result := unconstrainedCandidates(worktreeRoot, candidates)
	result.Partitioned = len(candidates) >= 2
	for i, candidate := range candidates {
		attributes := rustCfgAttributes(candidate.Signature)
		if len(attributes) == 0 {
			result.Partitioned = false
			continue
		}
		result.Candidates[i].Constraint = strings.Join(attributes, " ")
	}
	return result
}

// rustCfgAttributes returns the `cfg` attributes among the leading outer attributes of head, as written.
func rustCfgAttributes(head string) []string {
	var attributes []string
	at := skipRustSpaceAndComments(head, 0)
	for strings.HasPrefix(head[at:], "#[") {
		end := skipRustAttribute(head, at+1)
		if attribute := head[at:end]; rustCfgAttribute.MatchString(attribute) {
			attributes = append(attributes, attribute)
		}
		at = skipRustSpaceAndComments(head, end)
	}
	return attributes
}
