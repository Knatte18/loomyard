// Package stencil substitutes caller-supplied values into the marker fields of markdown templates,
// and lists the markers and includes a template names.
package stencil

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	tmpl "text/template"
	"text/template/parse"
)

// Fill renders a markdown template by substituting {{.X}} markers from values.
// It guarantees that a rendered result fills every top-level marker with a non-blank value.
func Fill(template []byte, values map[string]string) ([]byte, error) {
	return FillOptional(template, values, nil)
}

// FillOptional renders a template in which the names in optional are exempt from the unfilled-marker guarantee.
// Such a name renders as nothing when it is absent or blank.
func FillOptional(template []byte, values map[string]string, optional []string) ([]byte, error) {
	return FillWith(template, nil, values, optional)
}

// FillWith renders a template with the named included templates that its bare {{template "name"}} actions pull in.
// Each include renders from the same values as the main template, even inside a {{with}} or {{range}} body.
// Includes resolve one level deep.
// The unfilled-marker guarantee covers the top-level markers of the main template and of every included block.
func FillWith(template []byte, includes map[string][]byte, values map[string]string, optional []string) ([]byte, error) {
	stripped := stripLeadingComment(string(template))

	t, err := tmpl.New("stencil").Option("missingkey=error").Parse(stripped)
	if err != nil {
		return nil, fmt.Errorf("parse template: %w", err)
	}

	attached, err := attachIncludes(t, includes)
	if err != nil {
		return nil, err
	}

	optionalNames := make(map[string]bool, len(optional))
	for _, name := range optional {
		optionalNames[name] = true
	}

	offenders := unfilledTopLevelMarkers(t, values, optionalNames)
	if t.Tree != nil {
		offenders = append(offenders, presentButEmptyBranchMarkers(t.Tree.Root, values, optionalNames)...)
	}
	for _, included := range attached {
		offenders = append(offenders, unfilledTopLevelMarkers(included, values, optionalNames)...)
	}
	if len(offenders) > 0 {
		offenders = dedupSorted(offenders)
		return nil, fmt.Errorf("stencil: unfilled top-level marker(s): %s", strings.Join(offenders, ", "))
	}

	execValues := values
	if len(optionalNames) > 0 {
		execValues = make(map[string]string, len(values))
		for k, v := range values {
			execValues[k] = v
		}
		for name := range optionalNames {
			if strings.TrimSpace(execValues[name]) == "" {
				execValues[name] = ""
			}
		}
	}

	var buf bytes.Buffer
	if err := t.Execute(&buf, execValues); err != nil {
		return nil, fmt.Errorf("execute template: %w", err)
	}
	return buf.Bytes(), nil
}

// attachIncludes parses each include that t's include actions name into t's template set under that name.
// Each bare include action in t then renders its block from the values Execute is given.
// It returns the attached include templates, in name order.
func attachIncludes(t *tmpl.Template, includes map[string][]byte) ([]*tmpl.Template, error) {
	if t.Tree == nil {
		return nil, nil
	}
	actions := includeActions(t.Tree.Root)
	rootPipe, err := rootVariablePipe()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, action := range actions {
		if action.Pipe != nil {
			return nil, fmt.Errorf("stencil: include %q carries a pipeline of its own; write it as the bare {{template %q}}", action.Name, action.Name)
		}
		names = append(names, action.Name)
	}
	names = dedupSorted(names)

	attached := make([]*tmpl.Template, 0, len(names))
	for _, name := range names {
		body, ok := includes[name]
		if !ok {
			return nil, fmt.Errorf("stencil: include %q has no entry in the includes", name)
		}
		included, err := t.New(name).Parse(stripLeadingComment(string(body)))
		if err != nil {
			return nil, fmt.Errorf("parse include %q: %w", name, err)
		}
		if included.Tree != nil && len(includeNames(included.Tree.Root)) > 0 {
			return nil, fmt.Errorf("stencil: include %q declares an include of its own; includes resolve one level deep", name)
		}
		attached = append(attached, included)
	}
	for _, action := range actions {
		action.Pipe = rootPipe
	}
	return attached, nil
}

// rootVariablePipe returns the parsed pipeline of {{$}}, which evaluates to the data a template is executed with.
func rootVariablePipe() (*parse.PipeNode, error) {
	t, err := tmpl.New("root").Parse("{{$}}")
	if err != nil {
		return nil, fmt.Errorf("parse root pipeline: %w", err)
	}
	return t.Tree.Root.Nodes[0].(*parse.ActionNode).Pipe, nil
}

// includeActions returns every {{template "name"}} action under root,
// including those in {{if}}, {{with}} and {{range}} bodies and their else branches.
func includeActions(root *parse.ListNode) []*parse.TemplateNode {
	if root == nil {
		return nil
	}
	var actions []*parse.TemplateNode
	var walk func(list *parse.ListNode)
	walk = func(list *parse.ListNode) {
		if list == nil {
			return
		}
		for _, node := range list.Nodes {
			switch n := node.(type) {
			case *parse.TemplateNode:
				actions = append(actions, n)
			case *parse.IfNode:
				walk(n.List)
				walk(n.ElseList)
			case *parse.WithNode:
				walk(n.List)
				walk(n.ElseList)
			case *parse.RangeNode:
				walk(n.List)
				walk(n.ElseList)
			}
		}
	}
	walk(root)
	return actions
}

// includeNames returns the sorted, deduplicated names of the include actions under root.
func includeNames(root *parse.ListNode) []string {
	var names []string
	for _, action := range includeActions(root) {
		names = append(names, action.Name)
	}
	return dedupSorted(names)
}

// IncludeNames parses template and returns the sorted, deduplicated names of its {{template "name"}} actions.
// They name the blocks to supply when rendering template.
// An include action spelled in a leading comment is not reported.
func IncludeNames(template []byte) ([]string, error) {
	stripped := stripLeadingComment(string(template))

	t, err := tmpl.New("stencil").Option("missingkey=error").Parse(stripped)
	if err != nil {
		return nil, fmt.Errorf("parse template: %w", err)
	}
	if t.Tree == nil {
		return nil, nil
	}
	return includeNames(t.Tree.Root), nil
}

// dedupSorted returns names sorted, with each name kept once.
// It reorders and overwrites names.
func dedupSorted(names []string) []string {
	sort.Strings(names)
	deduped := names[:0]
	var prev string
	for i, name := range names {
		if i > 0 && name == prev {
			continue
		}
		deduped = append(deduped, name)
		prev = name
	}
	return deduped
}

// stripLeadingComment drops a leading `<!-- ... -->` block from text.
// It returns text unchanged when there is none.
func stripLeadingComment(text string) string {
	trimmed := strings.TrimLeft(text, " \t\r\n")
	if !strings.HasPrefix(trimmed, "<!--") {
		return text
	}
	closeIdx := strings.Index(trimmed, "-->")
	if closeIdx == -1 {
		return text
	}
	rest := trimmed[closeIdx+len("-->"):]
	return strings.TrimLeft(rest, "\r\n")
}

// StripLeadingComment drops a leading `<!-- ... -->` block from text.
// It returns text unchanged when there is none.
func StripLeadingComment(text string) string {
	return stripLeadingComment(text)
}

// TopLevelMarkers parses template and returns the sorted, deduplicated names of its top-level {{.X}} markers.
// A marker is listed regardless of whether any value would fill it.
func TopLevelMarkers(template []byte) ([]string, error) {
	stripped := stripLeadingComment(string(template))

	t, err := tmpl.New("stencil").Option("missingkey=error").Parse(stripped)
	if err != nil {
		return nil, fmt.Errorf("parse template: %w", err)
	}

	names := topLevelMarkerNames(t)
	sort.Strings(names)
	return names, nil
}

// topLevelMarkerNames returns the deduplicated names of every top-level {{.X}} marker in t's parsed tree.
// It applies no filter by value or optionality.
func topLevelMarkerNames(t *tmpl.Template) []string {
	if t.Tree == nil || t.Tree.Root == nil {
		return nil
	}

	var names []string
	seen := make(map[string]bool)
	for _, node := range t.Tree.Root.Nodes {
		actionNode, ok := node.(*parse.ActionNode)
		if !ok {
			continue
		}
		name, ok := actionFieldName(actionNode)
		if !ok || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// actionFieldName reports the single field name a bare {{.X}} ActionNode substitutes.
// It returns false for anything else, such as a pipeline with functions or args, or more than one command.
// Every marker walk uses it, so they agree on what counts as a plain marker.
func actionFieldName(n *parse.ActionNode) (string, bool) {
	if n.Pipe == nil || len(n.Pipe.Cmds) != 1 {
		return "", false
	}
	cmd := n.Pipe.Cmds[0]
	if len(cmd.Args) != 1 {
		return "", false
	}
	fieldNode, ok := cmd.Args[0].(*parse.FieldNode)
	if !ok || len(fieldNode.Ident) < 1 {
		return "", false
	}
	return fieldNode.Ident[0], true
}

// unfilledTopLevelMarkers returns the deduplicated names of every top-level marker that is absent or blank in values.
// It skips names in optional.
func unfilledTopLevelMarkers(t *tmpl.Template, values map[string]string, optional map[string]bool) []string {
	var offenders []string
	for _, name := range topLevelMarkerNames(t) {
		if optional[name] {
			continue
		}
		if strings.TrimSpace(values[name]) != "" {
			continue
		}
		offenders = append(offenders, name)
	}
	return offenders
}

// presentButEmptyBranchMarkers returns the deduplicated names of branch-internal markers that are present
// in values as an empty or blank string inside an {{if}} branch that is known to run, skipping names in optional.
// An absent marker is left to the missingkey=error failure at execution time.
// A key present as "" renders silently, so this check covers that case.
// Only {{if}} branches are walked; a marker reached only through {{range}}, {{with}} or {{template}} is not checked.
func presentButEmptyBranchMarkers(root *parse.ListNode, values map[string]string, optional map[string]bool) []string {
	if root == nil {
		return nil
	}
	var offenders []string
	seen := make(map[string]bool)
	var walk func(nodes []parse.Node)
	walk = func(nodes []parse.Node) {
		for _, node := range nodes {
			switch n := node.(type) {
			case *parse.ActionNode:
				name, ok := actionFieldName(n)
				if !ok || optional[name] || seen[name] {
					continue
				}
				value, present := values[name]
				if !present || strings.TrimSpace(value) != "" {
					continue
				}
				seen[name] = true
				offenders = append(offenders, name)
			case *parse.IfNode:
				if confidentlyTrue(n.Pipe, values) {
					walk(n.List.Nodes)
				}
				// A false or unresolvable condition is left to the missingkey=error failure at execution time.
			}
		}
	}
	walk(root.Nodes)
	return offenders
}

// confidentlyTrue reports whether a simple {{if .X}} or {{if eq .X "literal"}} condition evaluates true given values.
// An absent condition key, or any condition shape other than these two, is never reported true.
func confidentlyTrue(pipe *parse.PipeNode, values map[string]string) bool {
	if pipe == nil || len(pipe.Cmds) != 1 {
		return false
	}
	cmd := pipe.Cmds[0]
	switch len(cmd.Args) {
	case 1:
		field, ok := cmd.Args[0].(*parse.FieldNode)
		if !ok || len(field.Ident) < 1 {
			return false
		}
		value, present := values[field.Ident[0]]
		return present && strings.TrimSpace(value) != ""
	case 3:
		ident, ok := cmd.Args[0].(*parse.IdentifierNode)
		if !ok || ident.Ident != "eq" {
			return false
		}
		field, ok := cmd.Args[1].(*parse.FieldNode)
		if !ok || len(field.Ident) < 1 {
			return false
		}
		lit, ok := cmd.Args[2].(*parse.StringNode)
		if !ok {
			return false
		}
		value, present := values[field.Ident[0]]
		return present && value == lit.Text
	default:
		return false
	}
}
