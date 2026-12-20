// missinglayer.go reads tenter's refusals of a start that lacks a layer:
// one its approval had, or one its grants file requires.

package tenting

import "regexp"

// missingLayerLine matches the line tenter refuses a start with when a layer enforced at the approval is missing.
var missingLayerLine = regexp.MustCompile(`tenter: ([a-z]+) was enforced when config .* was approved and is missing now`)

// requiredLayerLine matches tenter's refusal of a start over a layer its grants file requires.
// It captures the list of missing layers.
var requiredLayerLine = regexp.MustCompile("tenter: the grants file sets required: true, and a layer is missing: (.*); way forward: restore the layer, or drop required: true and approve again")

// RequiredLayerMissing answers the list of missing layers that output, a refused start's standard error, names.
// Each layer in the list carries its reason in parentheses.
// The list is read from tenter v0.17.0's line `tenter: the grants file sets required: true, and a layer is missing:`.
// It answers "" for every other output.
func RequiredLayerMissing(output string) string {
	match := requiredLayerLine.FindStringSubmatch(output)
	if match == nil {
		return ""
	}
	return match[1]
}

// MissingLayer answers the layer whose absence output, a refused start's standard error, names as the refusal's cause.
// The start's config directory is then approved, and the approval had the layer.
// It answers "" for every other output.
func MissingLayer(output string) string {
	match := missingLayerLine.FindStringSubmatch(output)
	if match == nil {
		return ""
	}
	return match[1]
}
