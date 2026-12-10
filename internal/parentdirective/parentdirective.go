// parentdirective.go implements Directive, Ask and HandBack.
// Each turns a parent name into the parent directive an opening stencil carries.

package parentdirective

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// MarkerName is the stencil marker name every opening stencil carries for the rendered directive.
const MarkerName = "parent_directive"

// The stencil names the directive reads, one constant per name so each is written exactly once.
const (
	parentStencil      = "parent-directive-parent"
	operatorBanStencil = "parent-directive-operator-ban"
	runParentStencil   = "parent-directive-run-parent"
	noneStencil        = "parent-directive-none"
	handBackStencil    = "parent-directive-handback"
)

// The parent variant's markers that a caller's choice may leave empty.
const (
	operatorBanMarker = "operator_ban"
	runParentMarker   = "run_parent"
)

// HandBack returns the parent directive of a role whose output file is its only channel, read from stencilsDir.
// A non-empty parentName renders the hand-back variant, which names the run's parent orch;
// an empty one renders the no-parent variant.
// It returns ("", err) when a stencil read or fill fails; the error names the stencil.
func HandBack(stencilsDir, parentName string) (string, error) {
	if parentName == "" {
		return readStripped(stencilsDir, noneStencil)
	}
	template, err := stencilstore.Read(stencilsDir, handBackStencil)
	if err != nil {
		return "", fmt.Errorf("parentdirective: %w", err)
	}
	filled, err := stencil.Fill(template, map[string]string{"parent_name": parentName})
	if err != nil {
		return "", fmt.Errorf("parentdirective: fill stencil %q: %w", handBackStencil, err)
	}
	return trimTrailingNewlines(string(filled)), nil
}

// Directive returns the parent directive text read from stencilsDir, for a role that may parent a run of its own.
// An empty parentName renders the no-parent variant.
// A non-empty one renders the parent variant, with the operator-ban line filled in unless interactive is true.
// That variant ends with the run-parent block, which tells a session how to keep the decision record of a run it parents.
// It returns ("", err) when a stencil read or fill fails; the error names the stencil.
func Directive(stencilsDir, parentName string, interactive bool) (string, error) {
	return render(stencilsDir, parentName, interactive, true)
}

// Ask returns the parent directive read from stencilsDir for a non-interactive role.
// Such a role asks its parent but never parents a run.
// An empty parentName renders the no-parent variant.
// A non-empty one renders the parent variant with the operator-ban line and without the run-parent block.
// It returns ("", err) when a stencil read or fill fails; the error names the stencil.
func Ask(stencilsDir, parentName string) (string, error) {
	return render(stencilsDir, parentName, false, false)
}

// render returns the no-parent variant for an empty parentName, and otherwise the parent variant.
// The parent variant carries the operator-ban line unless interactive is true.
// It carries the run-parent block when runParent is true.
func render(stencilsDir, parentName string, interactive, runParent bool) (string, error) {
	if parentName == "" {
		return readStripped(stencilsDir, noneStencil)
	}

	operatorBan := ""
	if !interactive {
		ban, err := readStripped(stencilsDir, operatorBanStencil)
		if err != nil {
			return "", err
		}
		operatorBan = ban
	}
	block := ""
	if runParent {
		text, err := readStripped(stencilsDir, runParentStencil)
		if err != nil {
			return "", err
		}
		block = "\n\n" + text
	}

	template, err := stencilstore.Read(stencilsDir, parentStencil)
	if err != nil {
		return "", fmt.Errorf("parentdirective: %w", err)
	}
	filled, err := stencil.FillOptional(template, map[string]string{
		"parent_name":     parentName,
		operatorBanMarker: operatorBan,
		runParentMarker:   block,
	}, []string{operatorBanMarker, runParentMarker})
	if err != nil {
		return "", fmt.Errorf("parentdirective: fill stencil %q: %w", parentStencil, err)
	}
	return string(filled), nil
}

// readStripped reads the marker-free stencil name from stencilsDir.
// It returns the text without the leading banner and trailing newlines.
func readStripped(stencilsDir, name string) (string, error) {
	content, err := stencilstore.Read(stencilsDir, name)
	if err != nil {
		return "", fmt.Errorf("parentdirective: %w", err)
	}
	return trimTrailingNewlines(stencil.StripLeadingComment(string(content))), nil
}

// trimTrailingNewlines drops the newlines a stencil file ends with, so a returned line embeds cleanly.
func trimTrailingNewlines(text string) string {
	end := len(text)
	for end > 0 && (text[end-1] == '\n' || text[end-1] == '\r') {
		end--
	}
	return text[:end]
}
