// grammar.go holds the comment reader of C#, Python, TypeScript and Rust.

package rewriteengine

import (
	"fmt"
	"slices"
	"strings"
	"unsafe"

	treesitter "github.com/tree-sitter/go-tree-sitter"
	csharp "github.com/tree-sitter/tree-sitter-c-sharp/bindings/go"
	python "github.com/tree-sitter/tree-sitter-python/bindings/go"
	rust "github.com/tree-sitter/tree-sitter-rust/bindings/go"
	typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

// grammar describes one language to its comment reader;
// every string is a node kind of its grammar.
type grammar struct {
	// languages are the parsers to try in order: the first that parses a text without an error reads it, else the last.
	languages []func() unsafe.Pointer
	// comments are the kinds of a comment.
	comments []string
	// declarations are the kinds that take a docstring.
	declarations []string
	// wrappers are the kinds that stand between a declaration and the comment above it.
	wrappers []string
	// attributes are the kinds that may stand between a declaration and its comment as siblings of both.
	attributes []string
	// docstrings is true when a docstring is the first string statement of a body, and no comment.
	docstrings bool
	// docTests returns the tests a comment or docstring holds, which are code.
	// It is nil for a language whose documentation holds none.
	docTests func(w *grammarWalk, node *treesitter.Node) string
	// trailingCommas is true when a comma between the last element and the closing bracket is layout.
	// The language's formatter adds and drops it as it breaks and joins lines.
	trailingCommas bool
	// macroKinds are the kinds whose commas a macro reads, so each is code.
	macroKinds []string
	// loneCommaKinds are the kinds in which the comma after an only element is code.
	loneCommaKinds []string
}

var (
	csharpGrammar = grammar{
		languages: []func() unsafe.Pointer{csharp.Language},
		comments:  []string{"comment"},
		declarations: []string{
			"class_declaration", "struct_declaration", "interface_declaration", "enum_declaration", "record_declaration",
			"delegate_declaration", "method_declaration", "constructor_declaration", "property_declaration",
		},
	}
	pythonGrammar = grammar{
		languages:    []func() unsafe.Pointer{python.Language},
		comments:     []string{"comment"},
		declarations: []string{"class_definition", "function_definition"},
		docstrings:   true,
		docTests:     (*grammarWalk).pythonDocTests,
	}
	typescriptGrammar = grammar{
		languages: []func() unsafe.Pointer{typescript.LanguageTypescript, typescript.LanguageTSX},
		comments:  []string{"comment"},
		declarations: []string{
			"class_declaration", "abstract_class_declaration", "interface_declaration", "enum_declaration",
			"type_alias_declaration", "function_declaration", "generator_function_declaration", "method_definition",
		},
		wrappers:       []string{"export_statement", "ambient_declaration"},
		attributes:     []string{"decorator"},
		trailingCommas: true,
		// In a .tsx file `<T,>` opens a generic function, and `<T>` an element.
		loneCommaKinds: []string{"type_parameters"},
	}
	rustGrammar = grammar{
		languages: []func() unsafe.Pointer{rust.Language},
		comments:  []string{"line_comment", "block_comment"},
		declarations: []string{
			"struct_item", "enum_item", "union_item", "trait_item", "type_item",
			"function_item", "function_signature_item", "macro_definition",
		},
		attributes:     []string{"attribute_item"},
		docTests:       (*grammarWalk).rustDocTests,
		trailingCommas: true,
		macroKinds:     []string{"token_tree", "token_tree_pattern", "token_repetition", "token_repetition_pattern"},
		loneCommaKinds: []string{"tuple_expression", "tuple_type", "tuple_pattern"},
	}
)

// read reads source in the grammar's language.
func (g grammar) read(source []byte) reading {
	parser := treesitter.NewParser()
	defer parser.Close()
	for i, language := range g.languages {
		if err := parser.SetLanguage(treesitter.NewLanguage(language())); err != nil {
			panic(fmt.Sprintf("rewriteengine: a linked grammar does not fit the linked tree-sitter: %v", err))
		}
		tree := parser.Parse(source, nil)
		defer tree.Close()
		if tree.RootNode().HasError() && i < len(g.languages)-1 {
			continue
		}
		walk := grammarWalk{grammar: g, source: source}
		walk.visit(tree.RootNode())
		walk.found.code = walk.code.String()
		return walk.found
	}
	return reading{}
}

// grammarWalk gathers the reading of one parsed text.
type grammarWalk struct {
	grammar grammar
	source  []byte
	code    strings.Builder
	found   reading
}

// visit reads node and everything under it.
// The code it writes keeps the tree's nesting, so a Python line moved to another block reads as changed code.
func (w *grammarWalk) visit(node *treesitter.Node) {
	isComment := w.isComment(node)
	if text := node.Utf8Text(w.source); isComment && directivePattern.MatchString(text) {
		w.code.WriteString(text + "\n")
		// A doc comment's later lines leave its tests to the line that opens it, a directive or not.
		w.writeDocTests(node)
		return
	}
	if isComment || w.isDocstring(node) {
		first, end := int(node.StartPosition().Row), node.EndPosition()
		last := int(end.Row)
		// A comment node that takes its line break in ends at the start of the next line.
		if end.Column == 0 && last > first {
			last--
		}
		w.found.addComment(first, last)
		w.writeDocTests(node)
		return
	}
	if slices.Contains(w.grammar.declarations, node.Kind()) && !w.isDocumented(node) {
		w.found.undocumented = true
	}
	w.code.WriteString("(" + node.Kind() + "\n")
	if node.ChildCount() == 0 {
		w.code.WriteString(node.Utf8Text(w.source))
	}
	// Blank text between two nodes is layout,
	// but inside a string literal it is part of the value.
	keepBlank := strings.Contains(node.Kind(), "string") && node.Kind() != "concatenated_string"
	writeBetween := func(start, end uint) {
		if text := string(w.source[start:end]); keepBlank || strings.TrimSpace(text) != "" {
			w.code.WriteString(text + "\n")
		}
	}
	at := node.StartByte()
	for i := range node.ChildCount() {
		child := node.Child(i)
		writeBetween(at, child.StartByte())
		if !w.isLayoutComma(node, i) {
			w.visit(child)
		}
		at = child.EndByte()
	}
	if node.ChildCount() > 0 {
		writeBetween(at, node.EndByte())
	}
	w.code.WriteString(")\n")
}

// writeDocTests writes the tests that the comment or docstring node holds into the code.
func (w *grammarWalk) writeDocTests(node *treesitter.Node) {
	if w.grammar.docTests == nil {
		return
	}
	if tests := w.grammar.docTests(w, node); tests != "" {
		w.code.WriteString("(doc tests\n" + tests + ")\n")
	}
}

// isLayoutComma reports whether the child of node at index is a trailing comma that changes nothing of the code.
func (w *grammarWalk) isLayoutComma(node *treesitter.Node, index uint) bool {
	if !w.grammar.trailingCommas || node.Child(index).Kind() != "," || slices.Contains(w.grammar.macroKinds, node.Kind()) {
		return false
	}
	before := node.Child(index).PrevSibling()
	for before != nil && w.isComment(before) {
		before = before.PrevSibling()
	}
	after := node.Child(index).NextSibling()
	for after != nil && w.isComment(after) {
		after = after.NextSibling()
	}
	// A comma after another comma, or after the opening bracket, is an elision.
	if before == nil || !before.IsNamed() || after == nil || !slices.Contains([]string{")", "]", "}", ">"}, after.Kind()) {
		return false
	}
	if !slices.Contains(w.grammar.loneCommaKinds, node.Kind()) {
		return true
	}
	for i := range index {
		if node.Child(i).Kind() == "," {
			return true
		}
	}
	return false
}

// isComment reports whether node is a comment.
func (w *grammarWalk) isComment(node *treesitter.Node) bool {
	return slices.Contains(w.grammar.comments, node.Kind())
}

// isDocstring reports whether node is the string statement that documents the module, class or function it opens.
func (w *grammarWalk) isDocstring(node *treesitter.Node) bool {
	if !w.grammar.docstrings || node.Kind() != "expression_statement" ||
		node.NamedChildCount() != 1 || node.NamedChild(0).Kind() != "string" {
		return false
	}
	for before := node.PrevNamedSibling(); before != nil; before = before.PrevNamedSibling() {
		if !w.isComment(before) {
			return false
		}
	}
	parent := node.Parent()
	return parent.Kind() == "module" ||
		parent.Kind() == "block" && slices.Contains(w.grammar.declarations, parent.Parent().Kind())
}

// isDocumented reports whether the declaration node has a docstring, or a comment right above it.
func (w *grammarWalk) isDocumented(node *treesitter.Node) bool {
	if w.grammar.docstrings {
		body := node.ChildByFieldName("body")
		return body != nil && body.NamedChildCount() > 0 && w.isDocstring(body.NamedChild(0))
	}
	for parent := node.Parent(); parent != nil && slices.Contains(w.grammar.wrappers, parent.Kind()); parent = node.Parent() {
		node = parent
	}
	above := node.PrevSibling()
	for above != nil && slices.Contains(w.grammar.attributes, above.Kind()) {
		above = above.PrevSibling()
	}
	return above != nil && w.isComment(above)
}
